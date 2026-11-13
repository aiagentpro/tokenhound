package source

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSurfaceShareFirst(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "l")
	if err := os.Symlink(p, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	sh := NewSurfaceShare()
	if !sh.First(p, info) || sh.First(link, info) || sh.First(p, info) {
		t.Error("First did not dedupe by resolved path")
	}
	// An unresolvable path falls back to os.SameFile.
	gone := filepath.Join(dir, "gone")
	if !sh.First(gone, info) {
		t.Error("an unresolvable path was treated as seen")
	}
	if sh.First(filepath.Join(dir, "gone2"), info) {
		t.Error("os.SameFile fallback did not dedupe")
	}
	for i, want := range []bool{true, true, false, false} {
		if got := sh.Entry(2); got != want {
			t.Errorf("Entry call %d = %v, want %v", i+1, got, want)
		}
	}
}

func TestSniffBinary(t *testing.T) {
	head, bin, err := SniffBinary(strings.NewReader("abc"))
	if err != nil || bin || string(head) != "abc" {
		t.Errorf("short text: %q %v %v", head, bin, err)
	}
	if _, bin, _ := SniffBinary(bytes.NewReader(append(bytes.Repeat([]byte("a"), 8191), 0))); !bin {
		t.Error("NUL at the last sniffed byte is binary")
	}
	if _, bin, _ := SniffBinary(bytes.NewReader(append(bytes.Repeat([]byte("a"), 8192), 0))); bin {
		t.Error("NUL after 8 KiB is not binary")
	}
}
