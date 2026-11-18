// Package channel holds what the Homebrew and Scoop channel tools share (Story 4.4):
// release version rules, archive names and download URLs, checksums.txt parsing and
// the Scoop manifest renderer. Hashes always come from the signed checksums.txt.
//
// Problems are returned as plain message strings ("" means none), not errors, so the
// tools never print error text (AD-3).
package channel

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"text/template"
)

// ReleaseBase is the GitHub Releases download prefix; the tag is "v" + version. It
// matches the homebrew_casks url template in .goreleaser.yaml.
const ReleaseBase = "https://github.com/aiagentpro/tokenhound/releases/download"

// Project is the GoReleaser project name and archive prefix.
const Project = "tokenhound"

// Metadata both channels must carry; .goreleaser.yaml (homebrew_casks) and
// packaging/scoop/tokenhound.json.tmpl hold the same values.
const (
	Description = "Find the AI keys your coding agents have spread and see which are live"
	Homepage    = "https://github.com/aiagentpro/tokenhound"
	License     = "Apache-2.0"
)

// semver is X.Y.Z with optional pre-release and build metadata and no leading v.
var (
	semver = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)
	hexSum = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// CheckVersion returns a problem unless v is a release version X.Y.Z (optionally with
// a pre-release or build suffix) without a leading "v".
func CheckVersion(v string) string {
	if strings.HasPrefix(v, "v") {
		return fmt.Sprintf("version %q must not start with v; want X.Y.Z", v)
	}
	if !semver.MatchString(v) {
		return fmt.Sprintf("version %q is not X.Y.Z", v)
	}
	return ""
}

// Archive returns the GoReleaser archive name for one target.
func Archive(version, goos, goarch string) string {
	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	return fmt.Sprintf("%s_%s_%s_%s%s", Project, version, goos, goarch, ext)
}

// URL returns the release download URL of an archive.
func URL(version, archive string) string {
	return ReleaseBase + "/v" + version + "/" + archive
}

// ParseChecksums reads a GoReleaser checksums.txt ("<sha256>  <name>" per line).
func ParseChecksums(data []byte) (map[string]string, string) {
	sums := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 || !hexSum.MatchString(fields[0]) {
			return nil, fmt.Sprintf("checksums.txt:%d: want \"<sha256>  <file>\"", n)
		}
		name := strings.TrimPrefix(fields[1], "*")
		if _, dup := sums[name]; dup {
			return nil, fmt.Sprintf("checksums.txt:%d: %s listed twice", n, name)
		}
		sums[name] = fields[0]
	}
	if sc.Err() != nil {
		return nil, "checksums.txt has a line that is too long"
	}
	if len(sums) == 0 {
		return nil, "checksums.txt is empty"
	}
	return sums, ""
}

// Target is one Scoop architecture entry.
type Target struct {
	URL  string
	Hash string
}

// ScoopData is what packaging/scoop/tokenhound.json.tmpl receives.
type ScoopData struct {
	Version string
	AMD64   Target
	ARM64   Target
}

// ScoopTargets maps the Scoop architecture keys to Go architectures.
var ScoopTargets = map[string]string{"64bit": "amd64", "arm64": "arm64"}

// ScoopKeys are the only top-level keys a Scoop manifest may hold.
var ScoopKeys = []string{"architecture", "bin", "description", "homepage", "license", "version"}

// RenderScoop renders the Scoop manifest template for version from the checksums.
// It fails naming the archive when a windows archive is missing from checksums, and
// when the result is not a JSON object with exactly the allowed keys.
func RenderScoop(tmplText, version string, sums map[string]string) ([]byte, string) {
	if p := CheckVersion(version); p != "" {
		return nil, p
	}
	target := func(goarch string) (Target, string) {
		name := Archive(version, "windows", goarch)
		h, ok := sums[name]
		if !ok {
			return Target{}, name + " is missing from checksums.txt"
		}
		return Target{URL: URL(version, name), Hash: h}, ""
	}
	amd, p := target("amd64")
	if p != "" {
		return nil, p
	}
	arm, p := target("arm64")
	if p != "" {
		return nil, p
	}
	t, err := template.New("scoop").Option("missingkey=error").Parse(tmplText)
	if err != nil {
		return nil, "scoop template does not parse"
	}
	var buf bytes.Buffer
	if t.Execute(&buf, ScoopData{Version: version, AMD64: amd, ARM64: arm}) != nil {
		return nil, "scoop template does not render (unknown field?)"
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(buf.Bytes(), &obj) != nil {
		return nil, "scoop template does not render a JSON object"
	}
	var keys []string
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if strings.Join(keys, ",") != strings.Join(ScoopKeys, ",") {
		return nil, fmt.Sprintf("scoop manifest keys are %v, want %v", keys, ScoopKeys)
	}
	return buf.Bytes(), ""
}
