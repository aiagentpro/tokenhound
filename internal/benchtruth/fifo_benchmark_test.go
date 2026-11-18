//go:build benchmark && !windows

package benchtruth

import (
	"path/filepath"
	"syscall"
	"testing"
)

// TestLoadFIFO: a FIFO is refused from its file type before it is opened, so the load
// never blocks waiting for a writer.
func TestLoadFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "truth.fifo")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	_, err := Load(path, defaultReg(t))
	wantMsg(t, "fifo", err, "not a regular file")
}
