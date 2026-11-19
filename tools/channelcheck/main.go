// Command channelcheck checks the Homebrew cask and the Scoop manifest of a GoReleaser
// bin/release/ directory against its checksums.txt (Story 4.4).
//
// Cask (bin/release/homebrew/Casks/tokenhound.rb): the version equals the build version;
// darwin arm64 and amd64 (and linux, when present) each have a release URL to their
// archive and the sha256 listed in checksums.txt; the binary is "tokenhound"; the only
// hook is a macOS postflight step that removes the quarantine attribute from the
// staged binary. Any other line (another hook, caveats, a dependency, Ruby code) fails.
//
// Scoop: the manifest rendered from dist/scoop/tokenhound.json.tmpl (or the file
// given by -scoop) has the version, the windows amd64 ("64bit") and arm64 URLs and
// hashes from checksums.txt and bin "tokenhound.exe", and no other data.
//
// Usage: go run ./tools/channelcheck [-version X.Y.Z] [-template file] [-scoop file] [dir]
//
// The version defaults to bin/release/metadata.json. -template and -scoop cannot be combined.
// Each problem is printed as "file:line: message". Exit codes: 0 pass, 1 at least one
// problem (a malformed checksums.txt included), 2 usage or unreadable input.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/aiagentpro/tokenhound/tools/internal/channel"
)

const (
	defaultTemplate = "dist/scoop/tokenhound.json.tmpl"
	caskPath        = "homebrew/Casks/tokenhound.rb"
	binaryLine      = `binary "tokenhound"`
	// quarantineLine is the one hook step the cask may hold (Homebrew install steps).
	quarantineLine = `run "/usr/bin/xattr", args: ["-dr", "com.apple.quarantine", "{{staged_path}}/tokenhound"]`
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

type problem struct {
	file string
	line int
	msg  string
}

func (p problem) String() string { return fmt.Sprintf("%s:%d: %s", p.file, p.line, p.msg) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("channelcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	version := fs.String("version", "", "expected version X.Y.Z (default: bin/release/metadata.json)")
	tmplPath := fs.String("template", defaultTemplate, "Scoop manifest template to render")
	scoopPath := fs.String("scoop", "", "check this rendered Scoop manifest instead of rendering one")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	templateSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "template" {
			templateSet = true
		}
	})
	if templateSet && *scoopPath != "" {
		_, _ = fmt.Fprintln(stderr, "channelcheck: -template and -scoop cannot be combined")
		return 2
	}
	if fs.NArg() > 1 {
		_, _ = fmt.Fprintln(stderr, "usage: channelcheck [-version X.Y.Z] [-template file] [-scoop file] [dir]")
		return 2
	}
	dist := "bin/release"
	if fs.NArg() == 1 {
		dist = fs.Arg(0)
	}
	read := func(name string) ([]byte, bool) {
		data, err := os.ReadFile(name)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "channelcheck: cannot read %s\n", filepath.ToSlash(name))
			return nil, false
		}
		return data, true
	}

	v := *version
	if v == "" {
		data, ok := read(filepath.Join(dist, "metadata.json"))
		if !ok {
			return 2
		}
		var meta struct {
			Version string `json:"version"`
		}
		if err := json.Unmarshal(data, &meta); err != nil || meta.Version == "" {
			_, _ = fmt.Fprintln(stderr, "channelcheck: metadata.json has no version")
			return 2
		}
		v = meta.Version
	}
	if p := channel.CheckVersion(v); p != "" {
		_, _ = fmt.Fprintf(stderr, "channelcheck: %s\n", p)
		return 2
	}

	sumData, ok := read(filepath.Join(dist, "checksums.txt"))
	if !ok {
		return 2
	}
	sums, p := channel.ParseChecksums(sumData)
	if p != "" {
		_, _ = fmt.Fprintf(stdout, "%s\n", p)
		_, _ = fmt.Fprintln(stderr, "channelcheck: 1 problem(s)")
		return 1
	}
	caskFile := filepath.Join(dist, filepath.FromSlash(caskPath))
	caskData, ok := read(caskFile)
	if !ok {
		return 2
	}
	probs := checkCask(filepath.ToSlash(caskFile), string(caskData), v, sums)

	var manifest []byte
	scoopName := *scoopPath
	if scoopName != "" {
		if manifest, ok = read(scoopName); !ok {
			return 2
		}
	} else {
		scoopName = *tmplPath
		tmplData, ok := read(scoopName)
		if !ok {
			return 2
		}
		var p string
		manifest, p = channel.RenderScoop(string(tmplData), v, sums)
		if p != "" {
			probs = append(probs, problem{file: filepath.ToSlash(scoopName), line: 1, msg: p})
		}
	}
	if manifest != nil {
		probs = append(probs, checkScoop(filepath.ToSlash(scoopName), manifest, v, sums)...)
	}

	for _, p := range probs {
		_, _ = fmt.Fprintln(stdout, p.String())
	}
	if len(probs) > 0 {
		_, _ = fmt.Fprintf(stderr, "channelcheck: %d problem(s)\n", len(probs))
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "channelcheck: cask and Scoop manifest for %s pass\n", v)
	return 0
}

var (
	quoted   = `"([^"\\]*)"`
	reCask   = regexp.MustCompile(`^cask "tokenhound" do$`)
	reVer    = regexp.MustCompile(`^version ` + quoted + `$`)
	reSha    = regexp.MustCompile(`^sha256 ` + quoted + `$`)
	reURL    = regexp.MustCompile(`^url ` + quoted + `$`)
	reMeta   = regexp.MustCompile(`^(name|desc|homepage) ` + quoted + `$`)
	reSkip   = regexp.MustCompile(`^skip ` + quoted + `$`)
	reBlock  = regexp.MustCompile(`^(on_macos|on_linux|on_arm|on_intel|livecheck|postflight_steps) do$`)
	osOfCask = map[string]string{"on_macos": "darwin", "on_linux": "linux"}
	wantMeta = map[string]string{"name": channel.Project, "desc": channel.Description, "homepage": channel.Homepage}
	archOf   = map[string]string{"on_arm": "arm64", "on_intel": "amd64"}
)

// pair is one url and sha256 of a target in the cask.
type pair struct {
	url, sha       string
	urlLine, shaLn int
}

// checkCask checks a rendered cask line by line against an allowlist.
func checkCask(name, text, version string, sums map[string]string) []problem {
	var probs []problem
	add := func(line int, format string, a ...any) {
		probs = append(probs, problem{file: name, line: line, msg: fmt.Sprintf(format, a...)})
	}
	var stack []string
	in := func(block string) bool {
		for _, b := range stack {
			if b == block {
				return true
			}
		}
		return false
	}
	targets := map[string]*pair{}
	var sawVersion, sawCask bool
	meta := map[string]bool{}
	binaries, hookSteps := 0, 0
	lines := strings.Split(text, "\n")
	for i, raw := range lines {
		n := i + 1
		line := strings.TrimSpace(raw)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case line == "end":
			if len(stack) == 0 {
				add(n, "unbalanced end")
				continue
			}
			stack = stack[:len(stack)-1]
		case reCask.MatchString(line):
			if len(stack) != 0 || sawCask {
				add(n, "unexpected cask block")
			}
			sawCask = true
			stack = append(stack, "cask")
		case len(stack) == 0:
			add(n, "line outside the cask block: %s", line)
		case reBlock.MatchString(line):
			block := reBlock.FindStringSubmatch(line)[1]
			if block == "postflight_steps" && (len(stack) != 1 || in("postflight_steps")) {
				add(n, "postflight_steps must be a top-level cask stanza")
			}
			if in("postflight_steps") && block != "on_macos" {
				add(n, "hook may only remove the macOS quarantine attribute; unexpected %s", block)
			}
			stack = append(stack, block)
		case in("postflight_steps"):
			if line != quarantineLine || !in("on_macos") {
				add(n, "hook may only remove the macOS quarantine attribute; unexpected %s", line)
				continue
			}
			hookSteps++
		case reVer.MatchString(line):
			got := reVer.FindStringSubmatch(line)[1]
			if len(stack) != 1 || sawVersion {
				add(n, "second or nested cask version line")
			}
			if got != version {
				add(n, "cask version %q, want %q", got, version)
			}
			sawVersion = true
		case reSha.MatchString(line), reURL.MatchString(line):
			goos, goarch := "", ""
			for _, b := range stack {
				if o, ok := osOfCask[b]; ok {
					goos = o
				}
				if a, ok := archOf[b]; ok {
					goarch = a
				}
			}
			if goos == "" || goarch == "" {
				add(n, "url or sha256 outside an on_macos/on_linux and on_arm/on_intel block")
				continue
			}
			key := goos + "/" + goarch
			p := targets[key]
			if p == nil {
				p = &pair{}
				targets[key] = p
			}
			if m := reSha.FindStringSubmatch(line); m != nil {
				if p.sha != "" {
					add(n, "%s has two sha256 lines", key)
				}
				p.sha, p.shaLn = m[1], n
			} else {
				if p.url != "" {
					add(n, "%s has two url lines", key)
				}
				p.url, p.urlLine = reURL.FindStringSubmatch(line)[1], n
			}
		case reMeta.MatchString(line):
			m := reMeta.FindStringSubmatch(line)
			if len(stack) != 1 || meta[m[1]] {
				add(n, "second or nested cask %s line", m[1])
			}
			meta[m[1]] = true
			if want := wantMeta[m[1]]; m[2] != want {
				add(n, "cask %s %q, want %q", m[1], m[2], want)
			}
		case reSkip.MatchString(line) && in("livecheck"):
		case line == binaryLine:
			binaries++
		case line == "zap :not_required":
		default:
			add(n, "unexpected cask line: %s", line)
		}
	}
	if len(stack) != 0 {
		add(len(lines), "cask has %d unclosed block(s)", len(stack))
	}
	if !sawVersion {
		add(1, "cask has no version")
	}
	for _, k := range []string{"name", "desc", "homepage"} {
		if !meta[k] {
			add(1, "cask has no %s", k)
		}
	}
	if (targets["linux/arm64"] == nil) != (targets["linux/amd64"] == nil) {
		add(1, "cask has only one linux target; want linux arm64 and amd64, or neither")
	}
	if binaries != 1 {
		add(1, "cask has %d %s lines, want 1", binaries, binaryLine)
	}
	if hookSteps != 1 {
		add(1, "cask has %d quarantine-removal steps, want 1", hookSteps)
	}
	for _, key := range []string{"darwin/arm64", "darwin/amd64", "linux/arm64", "linux/amd64"} {
		p := targets[key]
		if p == nil {
			if strings.HasPrefix(key, "darwin/") {
				add(1, "cask has no %s url and sha256", key)
			}
			continue
		}
		goos, goarch, _ := strings.Cut(key, "/")
		archive := channel.Archive(version, goos, goarch)
		wantURL := channel.URL(version, archive)
		gotURL := strings.ReplaceAll(p.url, "#{version}", version)
		switch {
		case p.url == "":
			add(1, "%s has no url", key)
		case gotURL != wantURL:
			add(p.urlLine, "%s url %q, want %q", key, gotURL, wantURL)
		}
		want, listed := sums[archive]
		switch {
		case !listed:
			add(1, "%s is missing from checksums.txt", archive)
		case p.sha == "":
			add(1, "%s has no sha256", key)
		case p.sha != want:
			add(p.shaLn, "%s sha256 %s does not match checksums.txt (%s)", key, p.sha, want)
		}
	}
	return probs
}

// checkScoop checks a rendered Scoop manifest.
func checkScoop(name string, data []byte, version string, sums map[string]string) []problem {
	var probs []problem
	add := func(format string, a ...any) {
		probs = append(probs, problem{file: name, line: 1, msg: fmt.Sprintf(format, a...)})
	}
	var m struct {
		Version      string `json:"version"`
		Description  string `json:"description"`
		Homepage     string `json:"homepage"`
		License      string `json:"license"`
		Bin          any    `json:"bin"`
		Architecture map[string]map[string]any
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		add("Scoop manifest is not a JSON object")
		return probs
	}
	if err := json.Unmarshal(data, &m); err != nil {
		add("Scoop manifest has an unexpected shape")
		return probs
	}
	allowed := map[string]bool{}
	for _, k := range channel.ScoopKeys {
		allowed[k] = true
	}
	for k := range keys {
		if !allowed[k] {
			add("unexpected Scoop manifest key %q", k)
		}
	}
	for _, k := range channel.ScoopKeys {
		if _, ok := keys[k]; !ok {
			add("Scoop manifest has no %q", k)
		}
	}
	for _, f := range [][3]string{
		{"description", m.Description, channel.Description},
		{"homepage", m.Homepage, channel.Homepage},
		{"license", m.License, channel.License},
	} {
		if f[1] != f[2] {
			add("Scoop %s %q, want %q", f[0], f[1], f[2])
		}
	}
	if m.Version != version {
		add("Scoop version %q, want %q", m.Version, version)
	}
	if bin, ok := m.Bin.(string); !ok || bin != "tokenhound.exe" {
		add("Scoop bin is %v, want \"tokenhound.exe\"", m.Bin)
	}
	if len(m.Architecture) != len(channel.ScoopTargets) {
		add("Scoop architecture has %d entries, want 64bit and arm64", len(m.Architecture))
	}
	for _, arch := range []string{"64bit", "arm64"} {
		entry, ok := m.Architecture[arch]
		if !ok {
			add("Scoop architecture.%s is missing", arch)
			continue
		}
		archive := channel.Archive(version, "windows", channel.ScoopTargets[arch])
		if len(entry) != 2 {
			add("Scoop architecture.%s must hold only url and hash", arch)
		}
		if u, _ := entry["url"].(string); u != channel.URL(version, archive) {
			add("Scoop architecture.%s url %q, want %q", arch, u, channel.URL(version, archive))
		}
		h, _ := entry["hash"].(string)
		want, listed := sums[archive]
		switch {
		case !listed:
			add("%s is missing from checksums.txt", archive)
		case h != want:
			add("Scoop architecture.%s hash %s does not match checksums.txt (%s)", arch, h, want)
		}
	}
	return probs
}
