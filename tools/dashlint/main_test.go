package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestScan(t *testing.T) {
	tests := []struct {
		name     string
		in       string
		wantHits int
		wantOut  string
	}{
		{"clean", "plain ASCII - with -- dashes and ... dots\n", 0, ""},
		{"em dash", "a\nb \u2014 c\n", 1, "f.md:2: forbidden character U+2014\n"},
		{"en dash", "1\u20132\n", 1, "f.md:1: forbidden character U+2013\n"},
		{"ellipsis", "x\n\ny\u2026", 1, "f.md:3: forbidden character U+2026\n"},
		{"several on one line", "\u2014\u2013\u2026\n", 3,
			"f.md:1: forbidden character U+2014\nf.md:1: forbidden character U+2013\nf.md:1: forbidden character U+2026\n"},
		{"other unicode is fine", "caf\u00e9 \u2192 \u201cquoted\u201d\n", 0, ""},
		{"crlf line counting", "a\r\nb\r\nc\u2014\r\n", 1, "f.md:3: forbidden character U+2014\n"},
		{"bare cr line counting", "a\rb\rc\u2014\r", 1, "f.md:3: forbidden character U+2014\n"},
		{"mixed line endings", "a\r\nb\nc\rd\u2026\n", 1, "f.md:4: forbidden character U+2026\n"},
		{"binary skipped", "\x00\x01bin \u2014\n", 0, ""},
		{"empty", "", 0, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			n, err := scan("f.md", strings.NewReader(tt.in), &out)
			if err != nil {
				t.Fatalf("scan: unexpected error %v", err)
			}
			if n != tt.wantHits {
				t.Errorf("hits = %d, want %d", n, tt.wantHits)
			}
			if out.String() != tt.wantOut {
				t.Errorf("output = %q, want %q", out.String(), tt.wantOut)
			}
		})
	}
}

func TestScanLongFirstLine(t *testing.T) {
	// A hit beyond the binary sniff window must still be found.
	in := strings.Repeat("a", 3*sniffLen) + "\u2014\n"
	var out bytes.Buffer
	n, err := scan("long.txt", strings.NewReader(in), &out)
	if err != nil || n != 1 {
		t.Fatalf("scan = %d, %v; want 1, nil", n, err)
	}
}

func TestRunWithFiles(t *testing.T) {
	dir := t.TempDir()
	clean := filepath.Join(dir, "clean.txt")
	dirty := filepath.Join(dir, "dirty.txt")
	if err := os.WriteFile(clean, []byte("ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dirty, []byte("ok\nbad \u2014 here\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if code := run([]string{clean}, &out, &errOut); code != 0 {
		t.Fatalf("run(clean) = %d, want 0; stderr=%q", code, errOut.String())
	}

	out.Reset()
	errOut.Reset()
	if code := run([]string{clean, dirty}, &out, &errOut); code != 1 {
		t.Fatalf("run(dirty) = %d, want 1", code)
	}
	want := filepath.ToSlash(dirty) + ":2: forbidden character U+2014\n"
	if out.String() != want {
		t.Errorf("stdout = %q, want %q", out.String(), want)
	}

	// A missing file (tracked but deleted in the working tree) is skipped.
	out.Reset()
	if code := run([]string{filepath.Join(dir, "gone.txt")}, &out, &errOut); code != 0 {
		t.Errorf("run(missing) = %d, want 0", code)
	}
}

func TestRunSkipsDirectories(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{t.TempDir()}, &out, &errOut); code != 0 {
		t.Fatalf("run(dir) = %d, want 0; stderr=%q", code, errOut.String())
	}
}

func TestRunDefaultScansTrackedFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "bad.md"), []byte("ok\nem \u2014 dash\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "clean.txt"), []byte("clean\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Untracked files are not scanned.
	if err := os.WriteFile(filepath.Join(dir, "untracked.md"), []byte("\u2014\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "docs/bad.md", "clean.txt")
	t.Chdir(dir)

	var out, errOut bytes.Buffer
	if code := run(nil, &out, &errOut); code != 1 {
		t.Fatalf("run(nil) = %d, want 1; stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
	if want := "docs/bad.md:2: forbidden character U+2014\n"; out.String() != want {
		t.Errorf("stdout = %q, want %q", out.String(), want)
	}
}

func FuzzScan(f *testing.F) {
	f.Add([]byte("plain\n"))
	f.Add([]byte("a \u2014 b\n"))
	f.Add([]byte("\x00binary"))
	f.Fuzz(func(t *testing.T, data []byte) {
		var out bytes.Buffer
		n, err := scan("fuzz", bytes.NewReader(data), &out)
		if err != nil {
			t.Fatalf("scan error on in-memory reader: %v", err)
		}
		if got := strings.Count(out.String(), "\n"); got != n {
			t.Fatalf("reported %d hits but wrote %d lines", n, got)
		}
		if n > 0 && bytes.IndexByte(data[:min(len(data), sniffLen)], 0) >= 0 {
			t.Fatalf("binary input produced %d hits", n)
		}
	})
}
