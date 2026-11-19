//go:build unix

package config

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

// TestFIFOConfig: a FIFO named tokenhound.yaml (with no writer) is a config error,
// never a hang.
func TestFIFOConfig(t *testing.T) {
	root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(root, ProjectFile), 0o600); err != nil {
		t.Skip("mkfifo unsupported")
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := Resolve(Input{Root: root, Cwd: root, LookupEnv: env{}.lookup,
			UserConfigDir: func() (string, error) { return "", nil }})
		done <- err
	}()
	select {
	case err := <-done:
		o := outcome{err: err}
		if got := o.issues(t); !slices.Equal(got, []string{`config file "tokenhound.yaml" cannot be read`}) {
			t.Errorf("issues = %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Resolve blocked on a FIFO")
	}
	_ = os.Remove(filepath.Join(root, ProjectFile))
}
