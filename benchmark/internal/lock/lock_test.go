package lock

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommittedLockIsValid(t *testing.T) {
	l, err := Load(filepath.Join("..", "..", "tools.lock"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range Tools {
		if l.Version(tool) == "" || !strings.Contains(l.Image(tool), "@sha256:") {
			t.Errorf("%s: version %q image %q", tool, l.Version(tool), l.Image(tool))
		}
	}
}

// TestCommittedLockPinsAgents: both baseline agents are pinned, and each pin
// matches the agent's committed package.json.
func TestCommittedLockPinsAgents(t *testing.T) {
	l, err := Load(filepath.Join("..", "..", "tools.lock"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude-code", "codex"} {
		a, ok := l.Agents[name]
		if !ok {
			t.Fatalf("tools.lock pins no %s agent", name)
		}
		pkg, err := os.ReadFile(filepath.Join("..", "..", "agents", name, "package.json"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(pkg), `"`+a.CLIPackage+`": "`+a.CLIVersion+`"`) {
			t.Errorf("agents/%s/package.json does not depend on %s %s exactly", name, a.CLIPackage, a.CLIVersion)
		}
		lockfile, err := os.ReadFile(filepath.Join("..", "..", "agents", name, "package-lock.json"))
		if err != nil || !strings.Contains(string(lockfile), `"integrity": "sha512-`) {
			t.Errorf("agents/%s/package-lock.json is missing or pins no integrity", name)
		}
	}
}

func TestParseRejects(t *testing.T) {
	good := `{"schema_version":1,"tokenhound":{"commit":"` + strings.Repeat("a", 40) +
		`","runner_image":"r@sha256:` + strings.Repeat("0", 64) + `"},` +
		`"gitleaks":{"version":"v1","image":"g@sha256:` + strings.Repeat("1", 64) + `"},` +
		`"trufflehog":{"version":"1","image":"t@sha256:` + strings.Repeat("2", 64) + `"}}`
	if _, err := Parse([]byte(good)); err != nil {
		t.Fatalf("good lock rejected: %v", err)
	}
	bad := map[string]string{
		"tag not digest":      strings.Replace(good, "g@sha256:"+strings.Repeat("1", 64), "g:latest", 1),
		"short commit":        strings.Replace(good, strings.Repeat("a", 40), "abc123", 1),
		"unknown field":       strings.Replace(good, `"schema_version":1`, `"schema_version":1,"x":1`, 1),
		"schema version":      strings.Replace(good, `"schema_version":1`, `"schema_version":2`, 1),
		"missing version":     strings.Replace(good, `"version":"v1"`, `"version":""`, 1),
		"not json":            "{",
		"tag not commit":      strings.Replace(good, strings.Repeat("a", 40), "v1.2.3", 1),
		"upper-case commit":   strings.Replace(good, strings.Repeat("a", 40), strings.Repeat("A", 40), 1),
		"module pin":          strings.Replace(good, `"commit":`, `"module":"m","version":`, 1),
		"agent base by tag":   strings.TrimSuffix(good, "}") + `,"agents":{"claude-code":{"base_image":"node:22","cli_package":"p","cli_version":"1.2.3","model":"m"}}}`,
		"agent range version": strings.TrimSuffix(good, "}") + `,"agents":{"claude-code":{"base_image":"n@sha256:` + strings.Repeat("3", 64) + `","cli_package":"p","cli_version":"^1.2.3","model":"m"}}}`,
		"agent no model":      strings.TrimSuffix(good, "}") + `,"agents":{"claude-code":{"base_image":"n@sha256:` + strings.Repeat("3", 64) + `","cli_package":"p","cli_version":"1.2.3","model":""}}}`,
		"agent bad name":      strings.TrimSuffix(good, "}") + `,"agents":{"Claude Code":{"base_image":"n@sha256:` + strings.Repeat("3", 64) + `","cli_package":"p","cli_version":"1.2.3","model":"m"}}}`,
	}
	for name, doc := range bad {
		if _, err := Parse([]byte(doc)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
