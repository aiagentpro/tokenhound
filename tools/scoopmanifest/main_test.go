package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var repoTemplate = filepath.Join("..", "..", "packaging", "scoop", "tokenhound.json.tmpl")

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func checksums(version string, skip string) string {
	var sb strings.Builder
	for _, t := range []string{"darwin_amd64.tar.gz", "darwin_arm64.tar.gz", "linux_amd64.tar.gz", "linux_arm64.tar.gz", "windows_amd64.zip", "windows_arm64.zip"} {
		name := "tokenhound_" + version + "_" + t
		if t == skip {
			continue
		}
		sb.WriteString(digest(name) + "  " + name + "\n")
	}
	return sb.String()
}

func write(t *testing.T, name, content string) string {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestRender(t *testing.T) {
	dir := t.TempDir()
	sums := write(t, filepath.Join(dir, "checksums.txt"), checksums("1.2.3", ""))
	out := filepath.Join(dir, "tokenhound.json")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-checksums", sums, "-version", "1.2.3", "-template", repoTemplate, "-o", out}, &stdout, &stderr); code != 0 {
		t.Fatalf("run = %d, stderr=%q", code, stderr.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Version      string                       `json:"version"`
		Bin          string                       `json:"bin"`
		Architecture map[string]map[string]string `json:"architecture"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("manifest is not JSON: %v\n%s", err, data)
	}
	if m.Version != "1.2.3" || m.Bin != "tokenhound.exe" {
		t.Errorf("version=%q bin=%q", m.Version, m.Bin)
	}
	for arch, goarch := range map[string]string{"64bit": "amd64", "arm64": "arm64"} {
		name := "tokenhound_1.2.3_windows_" + goarch + ".zip"
		e := m.Architecture[arch]
		if e["url"] != "https://github.com/aiagentpro/tokenhound/releases/download/v1.2.3/"+name {
			t.Errorf("%s url = %q", arch, e["url"])
		}
		if e["hash"] != digest(name) {
			t.Errorf("%s hash = %q", arch, e["hash"])
		}
	}

	// Without -o the manifest goes to stdout and is the same.
	stdout.Reset()
	if code := run([]string{"-checksums", sums, "-version", "1.2.3", "-template", repoTemplate}, &stdout, &stderr); code != 0 {
		t.Fatalf("run (stdout) = %d", code)
	}
	if stdout.String() != string(data) {
		t.Error("stdout manifest differs from the -o file")
	}
}

func TestMissingArchive(t *testing.T) {
	dir := t.TempDir()
	sums := write(t, filepath.Join(dir, "checksums.txt"), checksums("1.2.3", "windows_arm64.zip"))
	var stdout, stderr bytes.Buffer
	code := run([]string{"-checksums", sums, "-version", "1.2.3", "-template", repoTemplate}, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "tokenhound_1.2.3_windows_arm64.zip is missing from checksums.txt") {
		t.Errorf("run = %d, stderr=%q", code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("partial manifest written: %q", stdout.String())
	}
}

func TestBadVersion(t *testing.T) {
	dir := t.TempDir()
	sums := write(t, filepath.Join(dir, "checksums.txt"), checksums("1.2.3", ""))
	for _, v := range []string{"v1.2.3", "1.2", "1.2.3\"", "latest"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"-checksums", sums, "-version", v, "-template", repoTemplate}, &stdout, &stderr); code != 1 {
			t.Errorf("version %q: run = %d, want 1 (stderr=%q)", v, code, stderr.String())
		}
	}
}

func TestBadTemplate(t *testing.T) {
	dir := t.TempDir()
	sums := write(t, filepath.Join(dir, "checksums.txt"), checksums("1.2.3", ""))
	cases := map[string]string{
		"not json":      `{"version": "{{ .Version }}"`,
		"extra key":     strings.Replace(readTemplate(t), `"bin":`, `"post_install": ["x"], "bin":`, 1),
		"unknown field": `{"version": "{{ .Nope }}"}`,
	}
	for name, tmpl := range cases {
		t.Run(name, func(t *testing.T) {
			tp := write(t, filepath.Join(dir, "t.tmpl"), tmpl)
			var stdout, stderr bytes.Buffer
			if code := run([]string{"-checksums", sums, "-version", "1.2.3", "-template", tp}, &stdout, &stderr); code != 1 {
				t.Errorf("run = %d, want 1 (stderr=%q)", code, stderr.String())
			}
		})
	}
}

func TestUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 2 {
		t.Errorf("no flags: run = %d, want 2", code)
	}
	if code := run([]string{"-checksums", "missing.txt", "-version", "1.2.3"}, &stdout, &stderr); code != 2 {
		t.Errorf("missing checksums: run = %d, want 2", code)
	}
	dir := t.TempDir()
	bad := write(t, filepath.Join(dir, "checksums.txt"), "not a checksum line\n")
	if code := run([]string{"-checksums", bad, "-version", "1.2.3", "-template", repoTemplate}, &stdout, &stderr); code != 1 {
		t.Errorf("malformed checksums: run = %d, want 1", code)
	}
}

func readTemplate(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(repoTemplate)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
