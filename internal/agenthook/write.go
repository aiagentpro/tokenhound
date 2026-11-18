package agenthook

import (
	"os"
	"path/filepath"
)

// newFileMode and newDirMode are the modes of a settings file and directory
// TokenHound creates: settings can hold an agent's credentials.
const (
	newFileMode os.FileMode = 0o600
	newDirMode  os.FileMode = 0o700
)

// writeSettings writes data to path through a temporary file in the target's
// directory and a rename. When path is a symlink the file it resolves to is written,
// so the link stays. An existing file keeps its mode; a new one is 0600 in a
// directory created 0700 when missing.
func writeSettings(path string, data []byte) error {
	if failWrite != nil {
		return failWrite()
	}
	target := path
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return ErrWrite
		}
		target = resolved
	}
	mode := newFileMode
	if fi, err := os.Stat(target); err == nil {
		mode = fi.Mode().Perm()
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, newDirMode); err != nil {
		return ErrWrite
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(target)+".tokenhound-*")
	if err != nil {
		return ErrWrite
	}
	tmp := f.Name()
	fail := func() error {
		_ = f.Close()
		_ = os.Remove(tmp)
		return ErrWrite
	}
	if _, err := f.Write(data); err != nil {
		return fail()
	}
	if err := f.Chmod(mode); err != nil {
		return fail()
	}
	if err := f.Sync(); err != nil {
		return fail()
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return ErrWrite
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return ErrWrite
	}
	return nil
}
