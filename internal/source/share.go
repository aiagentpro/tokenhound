package source

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
)

// BinarySniffBytes is how many leading bytes of a file are searched for a NUL byte to
// decide that the file is binary.
const BinarySniffBytes = 8 << 10

// BinaryReporter is implemented by a source that skips binary files. The engine sums
// the counts into Meta.BinarySkipped after the sources finish.
type BinaryReporter interface {
	// BinarySkipped returns how many files were skipped as binary so far. It is safe to
	// call while Scan runs.
	BinarySkipped() int
}

// SniffBinary reads up to BinarySniffBytes from r and reports whether they hold a NUL
// byte. head is what was read; the caller continues with io.MultiReader(bytes.NewReader(head), r).
func SniffBinary(r io.Reader) (head []byte, binary bool, err error) {
	head = make([]byte, BinarySniffBytes)
	n, err := io.ReadFull(r, head)
	head = head[:n]
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		err = nil
	}
	return head, bytes.IndexByte(head, 0) >= 0, err
}

// SurfaceShare is the state the surface sources of one run share, so that the machine
// and project scopes spend one walk-entry budget and read each file once.
type SurfaceShare struct {
	entries atomic.Int64

	mu    sync.Mutex
	seen  map[string]struct{}
	infos []os.FileInfo // files whose path could not be resolved, compared with os.SameFile
}

// NewSurfaceShare returns an empty SurfaceShare.
func NewSurfaceShare() *SurfaceShare { return &SurfaceShare{seen: map[string]struct{}{}} }

// Entry counts one walked directory entry and reports whether the budget of limit
// entries still holds.
func (s *SurfaceShare) Entry(limit int) bool { return s.entries.Add(1) <= int64(limit) }

// First reports whether the file at abs, opened with the given info, has not been
// claimed yet, and claims it. Files are compared by their resolved path (symbolic links
// evaluated); when the path cannot be resolved, by os.SameFile. The first reader wins.
func (s *SurfaceShare) First(abs string, info os.FileInfo) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		if _, dup := s.seen[real]; dup {
			return false
		}
		s.seen[real] = struct{}{}
		return true
	}
	for _, other := range s.infos {
		if os.SameFile(other, info) {
			return false
		}
	}
	s.infos = append(s.infos, info)
	return true
}
