package tuned

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/benchmark/internal/lock"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestCommittedConfigs: every competitor has a committed tuned config that
// loads, cites the documentation it follows, and changes the invocation.
func TestCommittedConfigs(t *testing.T) {
	dir := filepath.Join("..", "..", Dir)
	cfgs, err := LoadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range lock.Competitors {
		c := cfgs[tool]
		if c == nil || len(c.Args) == 0 || len(c.SHA256) != 64 {
			t.Fatalf("%s: %+v", tool, c)
		}
		for _, f := range c.Files {
			b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(f)))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), "https://github.com/") {
				t.Errorf("%s does not cite the documentation it follows", f)
			}
		}
	}
	if got := cfgs[lock.Gitleaks].Files; len(got) != 2 || got[1] != "configs/gitleaks-tuned.toml" {
		t.Errorf("gitleaks tuned files %v", got)
	}
	if got := cfgs[lock.Gitleaks].Resolved("/work/configs"); got[0] != "--config=/work/configs/gitleaks-tuned.toml" {
		t.Errorf("resolved %v", got)
	}
}

func TestMissingConfigNamesTool(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, ArgsFile(lock.Gitleaks), "--max-decode-depth=10\n")
	_, err := LoadAll(dir)
	if !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), "trufflehog: tuned config") || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("err = %v", err)
	}
	if _, err := Load(dir, lock.TokenHound); err == nil {
		t.Fatal("tokenhound tuned config accepted")
	}
}

func TestRejects(t *testing.T) {
	for name, tc := range map[string]struct{ tool, body, want string }{
		"empty":        {lock.Gitleaks, "# only a comment\n\n", "sets no argument"},
		"report path":  {lock.Gitleaks, "--report-path=/tmp/x\n", "--report-path is set by the harness"},
		"redact":       {lock.Gitleaks, "--redact\n", "--redact is set by the harness"},
		"verification": {lock.TruffleHog, "--no-no-verification\n", "--no-no-verification is set by the harness"},
		"missing ref":  {lock.Gitleaks, "--config={configs}/nope.toml\n", "references nope.toml, which is missing"},
		"bare ref":     {lock.Gitleaks, "--config={configs}\n", "must be followed by /<file>"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, ArgsFile(tc.tool), tc.body)
			_, err := Load(dir, tc.tool)
			if !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), tc.tool+":") {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestHashCoversReferencedFiles(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, ArgsFile(lock.Gitleaks), "--config={configs}/g.toml\n")
	write(t, dir, "g.toml", "[extend]\nuseDefault = true\n")
	a, err := Load(dir, lock.Gitleaks)
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, "g.toml", "[extend]\nuseDefault = false\n")
	b, err := Load(dir, lock.Gitleaks)
	if err != nil {
		t.Fatal(err)
	}
	if a.SHA256 == b.SHA256 {
		t.Fatal("a referenced file change kept the config hash")
	}
	dst := filepath.Join(t.TempDir(), "configs")
	if err := Copy(dir, dst, map[string]*Config{lock.Gitleaks: b}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{ArgsFile(lock.Gitleaks), "g.toml"} {
		if _, err := os.Stat(filepath.Join(dst, f)); err != nil {
			t.Errorf("%s not copied", f)
		}
	}
}
