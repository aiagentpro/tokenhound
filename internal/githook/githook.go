package githook

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Repo is the layout of a repository, as internal/gitx reads it.
type Repo struct {
	// TopLevel is the absolute top-level directory of the work tree.
	TopLevel string
	// CommonDir is the absolute common git directory; hooks live in its hooks/.
	CommonDir string
	// HooksPath is the effective core.hooksPath ("" when unset).
	HooksPath string
	// Program is the absolute path of the tokenhound binary that runs the install,
	// recorded in the script and used when tokenhound is not on PATH (a GUI git
	// client's short PATH); "" records none.
	Program string
}

// ChangeKind is what happened to one file.
type ChangeKind int

// The change kinds.
const (
	// Wrote: a new managed hook was written.
	Wrote ChangeKind = iota + 1
	// Updated: an older managed hook was rewritten.
	Updated
	// Moved: a foreign hook was moved to its chained name.
	Moved
	// Removed: the managed hook was deleted.
	Removed
	// Restored: the chained hook was moved back to its own name.
	Restored
)

// Change is one file changed by Install or Uninstall. Paths are for display: relative
// to the top level with forward slashes when inside it, else absolute.
type Change struct {
	Kind ChangeKind
	// Path is the file changed (for Moved and Restored, the source).
	Path string
	// To is the destination of Moved and Restored.
	To string
	// Chained says the managed hook runs a chained hook first (Wrote, Updated).
	Chained bool
	// Outdated says Updated replaced a hook of an earlier marker version (one that
	// let the commit or push through when tokenhound was not on PATH).
	Outdated bool
}

// Result is the outcome of Install or Uninstall for one target.
type Result struct {
	Target Target
	// Changes lists the files changed, in order.
	Changes []Change
	// Hook is the display path of the hook file.
	Hook string
	// AlreadyInstalled: the managed hook is current; nothing was written.
	AlreadyInstalled bool
	// NotInstalled: Uninstall found no managed hook; nothing was changed.
	NotInstalled bool
	// Manager, when set, owns the hooks: nothing was written.
	Manager *Manager
}

// ChainedTakenError is returned by Install when a foreign hook and its chained name
// both exist, so the hook cannot be chained. Nothing was written.
type ChainedTakenError struct {
	// Hook and Chained are display paths.
	Hook, Chained string
}

func (e *ChainedTakenError) Error() string {
	return "githook: " + e.Hook + " and " + e.Chained + " both exist"
}

// ErrWrite: a hook file could not be read, written, moved or removed.
var ErrWrite = errors.New("githook: hook file operation failed")

// scriptMode is the mode of a written hook.
const scriptMode = 0o755

// paths returns the absolute hook and chained paths of t.
func (r Repo) paths(t Target) (hook, chained string) {
	hook = filepath.Join(r.CommonDir, "hooks", string(t))
	return hook, hook + ChainedSuffix
}

// display is p relative to the top level with forward slashes, or p absolute when it
// lies outside the top level (a linked worktree's common dir).
func (r Repo) display(p string) string {
	if rel, err := filepath.Rel(r.TopLevel, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(p)
}

// Install installs the hook of t in r, unless a manager owns the hooks. A current
// managed hook is left alone, an older one is rewritten, and a foreign hook is moved
// to its chained name first. It returns *ChainedTakenError when the chained name is
// taken, and an error matching ErrWrite when a file operation fails.
func Install(r Repo, t Target) (Result, error) {
	res := Result{Target: t}
	if m := Detect(r.TopLevel, r.HooksPath, t); m != nil {
		res.Manager = m
		return res, nil
	}
	hook, chained := r.paths(t)
	res.Hook = r.display(hook)
	script := ScriptFor(t, r.Program)
	current, exists, err := readHook(hook)
	if err != nil {
		return res, err
	}
	hasChained := exists && !managed(current) || pathExists(chained)
	switch {
	case exists && managed(current) && bytes.Equal(current, script):
		res.AlreadyInstalled = true
		return res, nil
	case exists && managed(current):
		if err := writeAtomic(hook, script); err != nil {
			return res, err
		}
		res.Changes = append(res.Changes, Change{Kind: Updated, Path: res.Hook, Chained: hasChained, Outdated: !currentVersion(current)})
		return res, nil
	case exists:
		if pathExists(chained) {
			return res, &ChainedTakenError{Hook: res.Hook, Chained: r.display(chained)}
		}
		if err := os.Rename(hook, chained); err != nil {
			return res, ErrWrite
		}
		// The user's hook is back under its own name if the write below fails.
		if err := writeHook(hook, script); err != nil {
			_ = os.Rename(chained, hook)
			return Result{Target: t, Hook: res.Hook}, err
		}
		res.Changes = append(res.Changes,
			Change{Kind: Moved, Path: res.Hook, To: r.display(chained)},
			Change{Kind: Wrote, Path: res.Hook, Chained: true})
		return res, nil
	}
	if err := writeHook(hook, script); err != nil {
		return res, err
	}
	res.Changes = append(res.Changes, Change{Kind: Wrote, Path: res.Hook, Chained: hasChained})
	return res, nil
}

// Uninstall removes the managed hook of t from r and moves a chained hook back, byte
// for byte with its mode. A missing or foreign hook is left alone (NotInstalled).
func Uninstall(r Repo, t Target) (Result, error) {
	res := Result{Target: t}
	hook, chained := r.paths(t)
	res.Hook = r.display(hook)
	current, exists, err := readHook(hook)
	if err != nil {
		return res, err
	}
	if !exists || !managed(current) {
		res.NotInstalled = true
		return res, nil
	}
	if pathExists(chained) {
		// Whatever Install moved there (a file, a symlink or a directory) goes back.
		// The rename replaces the managed hook in one step; a directory cannot replace
		// a file that way, so the managed hook is removed first and rewritten if the
		// move still fails.
		if err := os.Rename(chained, hook); err != nil {
			if err := os.Remove(hook); err != nil {
				return res, ErrWrite
			}
			if err := os.Rename(chained, hook); err != nil {
				_ = writeAtomic(hook, current)
				return res, ErrWrite
			}
		}
		res.Changes = append(res.Changes,
			Change{Kind: Removed, Path: res.Hook},
			Change{Kind: Restored, Path: r.display(chained), To: res.Hook})
		return res, nil
	}
	if err := os.Remove(hook); err != nil {
		return res, ErrWrite
	}
	res.Changes = append(res.Changes, Change{Kind: Removed, Path: res.Hook})
	return res, nil
}

// maxHookBytes bounds the hook file read to compare it.
const maxHookBytes = 1 << 20

// readHook reads the hook at p. A missing hook is (nil, false, nil). A symlink or
// any other non-regular file counts as a foreign hook and is not read.
func readHook(p string) ([]byte, bool, error) {
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, ErrWrite
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxHookBytes {
		return nil, true, nil
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, false, ErrWrite
	}
	return data, true, nil
}

func pathExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// failWrite, when set, makes writeHook fail (tests only).
var failWrite func() error

// writeHook creates the hooks directory if needed and writes the script to hook.
func writeHook(hook string, script []byte) error {
	if failWrite != nil {
		return failWrite()
	}
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		return ErrWrite
	}
	return writeAtomic(hook, script)
}

// writeAtomic writes data to p with mode 0755 through a temporary file in the same
// directory and a rename.
func writeAtomic(p string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".tokenhound-*")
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
	if err := f.Chmod(scriptMode); err != nil {
		return fail()
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return ErrWrite
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return ErrWrite
	}
	return nil
}
