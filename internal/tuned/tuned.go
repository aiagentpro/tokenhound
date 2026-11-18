// Package tuned loads the committed tuned competitor configs under configs/.
//
// Each competitor has an args file, configs/<tool>-tuned.args: one argument per
// line, blank lines and lines starting with # ignored. The harness appends these
// arguments to the tool's default invocation (after the mode, target and output
// flags it always sets). The token {configs} stands for the directory the configs
// are mounted at inside the container, so an args file can point at another
// committed file, such as configs/gitleaks-tuned.toml. Every file an args file
// references must exist next to it.
//
// A tuned config may not change what the harness relies on: the output format and
// destination, redaction, the exit code, or verification (the containers have no
// network). Those flags are refused.
package tuned

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/aiagentpro/agent-leak-benchmark/internal/lock"
)

// Dir is the committed configs directory, relative to the repo root.
const Dir = "configs"

// Placeholder is replaced by the container path of the configs directory.
const Placeholder = "{configs}"

// ErrConfig marks a missing or invalid tuned config.
var ErrConfig = errors.New("tuned config")

// ArgsFile is the args file name of a tool's tuned config.
func ArgsFile(tool string) string { return tool + "-" + lock.Tuned + ".args" }

// Config is one tool's tuned config.
type Config struct {
	Tool string `json:"-"`
	// Files are the committed files that make up the config, relative to the
	// repo root with forward slashes, sorted.
	Files []string `json:"files"`
	// Args are the arguments as written, with the {configs} placeholder kept.
	Args []string `json:"args"`
	// SHA256 hashes every file name and content, in order.
	SHA256 string `json:"sha256"`
}

// Resolved returns the arguments with {configs} replaced by containerDir.
func (c *Config) Resolved(containerDir string) []string {
	out := make([]string, len(c.Args))
	for i, a := range c.Args {
		out[i] = strings.ReplaceAll(a, Placeholder, containerDir)
	}
	return out
}

// refused are flags a tuned config may not set; a flag matches as itself or
// with =value.
var refused = map[string][]string{
	lock.Gitleaks: {"-r", "--report-path", "-f", "--report-format", "--report-template", "--redact",
		"--exit-code", "-b", "--baseline-path", "-i", "--gitleaks-ignore-path", "--enable-rule"},
	lock.TruffleHog: {"-j", "--json", "--no-json", "--json-legacy", "--github-actions", "--sarif",
		"--no-verification", "--no-no-verification", "--verifier", "--custom-verifiers-only", "--fail",
		"--no-update", "--allow-verification-overlap", "--no-allow-verification-overlap"},
}

var refRe = regexp.MustCompile(regexp.QuoteMeta(Placeholder) + `/([A-Za-z0-9._-]+)`)

// Load reads the tuned config of one competitor from dir (the configs
// directory). A missing args file is an error naming the tool.
func Load(dir, tool string) (*Config, error) {
	if tool == lock.TokenHound {
		return nil, fmt.Errorf("%w: %s runs with its default config only", ErrConfig, tool)
	}
	name := ArgsFile(tool)
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return nil, fmt.Errorf("%w: %s: tuned config %s/%s is missing", ErrConfig, tool, filepath.ToSlash(dir), name)
	}
	c := &Config{Tool: tool}
	files := map[string][]byte{name: data}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		flag, _, _ := strings.Cut(line, "=")
		for _, bad := range refused[tool] {
			if flag == bad {
				return nil, fmt.Errorf("%w: %s: %s:%d: %s is set by the harness and may not be tuned", ErrConfig, tool, name, i+1, bad)
			}
		}
		for _, m := range refRe.FindAllStringSubmatch(line, -1) {
			ref := m[1]
			b, err := os.ReadFile(filepath.Join(dir, ref))
			if err != nil {
				return nil, fmt.Errorf("%w: %s: %s:%d: references %s, which is missing", ErrConfig, tool, name, i+1, ref)
			}
			files[ref] = b
		}
		if strings.Contains(strings.ReplaceAll(line, Placeholder+"/", ""), Placeholder) {
			return nil, fmt.Errorf("%w: %s: %s:%d: %s must be followed by /<file>", ErrConfig, tool, name, i+1, Placeholder)
		}
		c.Args = append(c.Args, line)
	}
	if len(c.Args) == 0 {
		return nil, fmt.Errorf("%w: %s: %s sets no argument", ErrConfig, tool, name)
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		c.Files = append(c.Files, Dir+"/"+n)
		fmt.Fprintf(h, "%s\x00%d\x00", n, len(files[n]))
		h.Write(files[n])
	}
	c.SHA256 = hex.EncodeToString(h.Sum(nil))
	return c, nil
}

// LoadAll loads the tuned config of every competitor.
func LoadAll(dir string) (map[string]*Config, error) {
	out := map[string]*Config{}
	for _, tool := range lock.Competitors {
		c, err := Load(dir, tool)
		if err != nil {
			return nil, err
		}
		out[tool] = c
	}
	return out, nil
}

// Copy copies every file of the configs into dst (created), so a container can
// read them from the build directory mount.
func Copy(dir, dst string, cfgs map[string]*Config) error {
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, c := range cfgs {
		for _, f := range c.Files {
			name := strings.TrimPrefix(f, Dir+"/")
			b, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				return fmt.Errorf("%w: %s: cannot read %s", ErrConfig, c.Tool, f)
			}
			if err := os.WriteFile(filepath.Join(dst, name), b, 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}
