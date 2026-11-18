package lock

import (
	"errors"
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

func TestParseRejects(t *testing.T) {
	good := `{"schema_version":1,"tokenhound":{"module":"m","version":"` + strings.Repeat("a", 40) +
		`","sum":"","runner_image":"r@sha256:` + strings.Repeat("0", 64) + `"},` +
		`"gitleaks":{"version":"v1","image":"g@sha256:` + strings.Repeat("1", 64) + `"},` +
		`"trufflehog":{"version":"1","image":"t@sha256:` + strings.Repeat("2", 64) + `"}}`
	if _, err := Parse([]byte(good)); err != nil {
		t.Fatalf("good lock rejected: %v", err)
	}
	bad := map[string]string{
		"tag not digest":  strings.Replace(good, "g@sha256:"+strings.Repeat("1", 64), "g:latest", 1),
		"short commit":    strings.Replace(good, strings.Repeat("a", 40), "abc123", 1),
		"unknown field":   strings.Replace(good, `"schema_version":1`, `"schema_version":1,"x":1`, 1),
		"schema version":  strings.Replace(good, `"schema_version":1`, `"schema_version":2`, 1),
		"missing version": strings.Replace(good, `"version":"v1"`, `"version":""`, 1),
		"not json":        "{",
		"tag without sum": strings.Replace(good, strings.Repeat("a", 40), "v1.2.3", 1),
	}
	for name, doc := range bad {
		if _, err := Parse([]byte(doc)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
