package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCommittedPreviewUpToDate is the drift check: the committed PNG is exactly what
// the renderer produces.
func TestCommittedPreviewUpToDate(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"-check", "-o", filepath.Join("..", "..", Path)}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
}

func TestWriteThenCheck(t *testing.T) {
	p := filepath.Join(t.TempDir(), "media", "preview.png")
	var out, errb bytes.Buffer
	if code := run([]string{"-check", "-o", p}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "is missing") {
		t.Fatalf("missing file: exit %d stderr %q", code, errb.String())
	}
	if code := run([]string{"-o", p}, &out, &errb); code != 0 || !strings.Contains(out.String(), "(1280x640, ") {
		t.Fatalf("write: exit %d stdout %q stderr %q", code, out.String(), errb.String())
	}
	if code := run([]string{"-check", "-o", p}, &out, &errb); code != 0 {
		t.Fatalf("check after write: exit %d stderr %q", code, errb.String())
	}
	if err := os.WriteFile(p, []byte("not the preview"), 0o600); err != nil {
		t.Fatal(err)
	}
	errb.Reset()
	if code := run([]string{"-check", "-o", p}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "differs") {
		t.Fatalf("changed file: exit %d stderr %q", code, errb.String())
	}
	if code := run([]string{"extra"}, &out, &errb); code != 2 {
		t.Errorf("usage: exit %d, want 2", code)
	}
}

func TestHeadlineHasNoNumbers(t *testing.T) {
	if strings.ContainsAny(Headline+Footer, "0123456789") {
		t.Error("the headline or footer holds a number; they are fixed text, never a claim or key material")
	}
}
