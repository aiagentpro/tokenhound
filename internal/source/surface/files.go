package surface

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// file is one surface file found by a walk or a literal path.
type file struct {
	// display is the Location path: "~/..." for the machine tier, relative to the scan
	// root for the project tier. Both use forward slashes.
	display string
	// err is why a literal path could not be examined (errs of machineFiles only).
	err error
	// abs is the absolute OS path of a machine file; rel is the slash path of a
	// project file below the root.
	abs, rel string
}

// missing reports an error that means "the agent is not installed here".
func missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// regularLstat reports whether abs is a regular file, without following a symlink.
// A missing path is not an error: ok is false and err is nil.
func regularLstat(abs string) (ok bool, err error) {
	info, err := os.Lstat(abs)
	if err != nil {
		if missing(err) {
			return false, nil
		}
		return false, err
	}
	return info.Mode().IsRegular(), nil
}

// machineFiles lists the files of one resolved machine pattern, in lexical order.
// Files outside home are dropped. Entries that cannot be read are returned in errs
// with their display path.
func (s *Source) machineFiles(ctx context.Context, p Pattern) (files []file, errs []file) {
	windows := s.env.GOOS == "windows"
	add := func(abs string) {
		disp, ok := DisplayPath(abs, s.env.Home, windows)
		if !ok {
			return
		}
		files = append(files, file{display: disp, abs: filepath.FromSlash(abs)})
	}
	if !p.Glob() {
		ok, err := regularLstat(filepath.FromSlash(p.Prefix))
		if err != nil {
			if disp, in := DisplayPath(p.Prefix, s.env.Home, windows); in {
				errs = append(errs, file{display: disp, err: err})
			}
			return nil, errs
		}
		if ok {
			add(p.Prefix)
		}
		return files, nil
	}
	root := filepath.FromSlash(p.Prefix)
	if real, err := filepath.EvalSymlinks(root); err == nil {
		// A prefix that is a symlink must still lead to a place under home.
		home := filepath.FromSlash(s.env.Home)
		if realHome, herr := filepath.EvalSymlinks(home); herr == nil {
			home = realHome
		}
		if _, in := DisplayPath(filepath.ToSlash(real+string(filepath.Separator)+"x"), filepath.ToSlash(home), windows); !in {
			return nil, nil
		}
		root = real
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return nil, nil
	}
	maxDepth := -1 // no limit when the pattern has **
	if !slices.Contains(p.Rest, "**") {
		maxDepth = len(p.Rest)
	}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if d != nil && d.IsDir() && path != root {
				return fs.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil || rel == "." {
			return nil
		}
		comps := strings.Split(filepath.ToSlash(rel), "/")
		if d.IsDir() {
			if maxDepth >= 0 && len(comps) >= maxDepth {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil // symlinks, devices, sockets and pipes
		}
		if MatchComponents(p.Rest, comps, windows) {
			add(p.Prefix + "/" + strings.Join(comps, "/"))
		}
		return nil
	})
	return files, nil
}

// projectFiles lists the files below root that match the project pattern, opened only
// through root so that a symlink or ".." cannot leave it. It skips .git and symlinks.
func (s *Source) projectFiles(ctx context.Context, root *os.Root, p Pattern) []file {
	var files []file
	_ = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if d != nil && d.IsDir() && path != "." {
				return fs.SkipDir
			}
			return nil
		}
		if d.Name() == ".git" && path != "." {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil // directories are walked; symlinks and special files are not read
		}
		if MatchComponents(p.Rest, strings.Split(path, "/"), s.env.GOOS == "windows") {
			files = append(files, file{display: path, rel: path})
		}
		return nil
	})
	return files
}

// open opens a surface file for reading and returns it with its size. Machine files
// are opened by absolute path after an Lstat regular-file check; project files only
// through root. A path that is no longer a regular file gives (nil, 0, nil).
func (s *Source) open(f file, root *os.Root) (io.ReadCloser, int64, error) {
	var (
		fh  *os.File
		err error
	)
	if root != nil {
		var info fs.FileInfo
		if info, err = root.Lstat(f.rel); err != nil || !info.Mode().IsRegular() {
			return nil, 0, nilIf(err)
		}
		fh, err = root.Open(f.rel)
	} else {
		var ok bool
		if ok, err = regularLstat(f.abs); err != nil || !ok {
			return nil, 0, err
		}
		fh, err = os.Open(f.abs)
	}
	if err != nil {
		return nil, 0, nilIf(err)
	}
	info, err := fh.Stat()
	if err != nil {
		_ = fh.Close()
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		_ = fh.Close()
		return nil, 0, nil
	}
	return fh, info.Size(), nil
}

// nilIf hides "not found" errors: the file went away between listing and opening.
func nilIf(err error) error {
	if err != nil && missing(err) {
		return nil
	}
	return err
}
