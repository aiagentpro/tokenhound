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

	"github.com/aiagentpro/tokenhound/internal/warnx"
	"github.com/aiagentpro/tokenhound/pkg/model"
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

// errNotRegular marks a surface path that exists but is not a regular file (a symlink,
// a directory, a device). Such a path is never followed or read.
var errNotRegular = errors.New("surface: not a regular file")

// regularLstat reports whether abs is a regular file, without following a symlink.
// A missing path is not an error: ok is false and err is nil. A path that exists but is
// no regular file gives errNotRegular.
func regularLstat(abs string) (ok bool, err error) {
	info, err := os.Lstat(abs)
	if err != nil {
		if missing(err) {
			return false, nil
		}
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errNotRegular
	}
	return true, nil
}

// listing is the result of listing one machine pattern.
type listing struct {
	files []file
	// errs are literal paths that exist but cannot be read.
	errs []file
	// limited is true when the walk stopped at its entry budget.
	limited bool
}

// underAllowed reports whether abs (forward slashes, symlinks resolved) lies below the
// home directory or below p.Base, each also with its own symlinks resolved.
func (s *Source) underAllowed(abs string, p Pattern, windows bool) bool {
	for _, dir := range []string{s.env.Home, p.Base} {
		if dir == "" {
			continue
		}
		d := filepath.FromSlash(dir)
		if real, err := filepath.EvalSymlinks(d); err == nil {
			d = real
		}
		if _, in := DisplayPath(abs, filepath.ToSlash(d), windows); in {
			return true
		}
	}
	return false
}

// machineFiles lists the files of one resolved machine pattern, in lexical order.
// Files outside home (and outside the config directory that moved p) are dropped. Entries that cannot be read are returned in errs
// with their display path.
func (s *Source) machineFiles(ctx context.Context, p Pattern) (lst listing) {
	files, errs := &lst.files, &lst.errs
	windows := s.env.GOOS == "windows"
	add := func(abs string) {
		disp, ok := displayPath(abs, p, s.env.Home, windows)
		if !ok {
			return
		}
		*files = append(*files, file{display: disp, abs: filepath.FromSlash(abs)})
	}
	if !p.Glob() {
		ok, err := regularLstat(filepath.FromSlash(p.Prefix))
		if err != nil {
			if disp, in := displayPath(p.Prefix, p, s.env.Home, windows); in {
				*errs = append(*errs, file{display: disp, err: err})
			}
			return lst
		}
		if ok {
			add(p.Prefix)
		}
		return lst
	}
	root := filepath.FromSlash(p.Prefix)
	if real, err := filepath.EvalSymlinks(root); err == nil {
		// A prefix that is a symlink must still lead to a place under home (or under
		// the config directory that moved the pattern).
		if !s.underAllowed(filepath.ToSlash(real+string(filepath.Separator)+"x"), p, windows) {
			return lst
		}
		root = real
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return lst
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
		if !s.share.Entry(s.walkLimit) {
			lst.limited = true
			return filepath.SkipAll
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
	return lst
}

// skipDirs are directory names the project walk never enters.
var skipDirs = map[string]bool{".git": true, "node_modules": true, ".venv": true, "vendor": true, "target": true}

// projectIndex walks the scan root once, through root so that a symlink or ".." cannot
// leave it, and returns the regular files that match a project pattern of each
// surface, by surface id. The walk skips .git and node_modules and symlinks, and
// stops once the run's shared entry budget (s.walkLimit) is spent, with one walk_limit
// warning.
func (s *Source) projectIndex(ctx context.Context, root *os.Root, warn func(model.Warning)) map[string][]file {
	type target struct {
		id   string
		pats []Pattern
	}
	var targets []target
	for _, surf := range s.surfaces {
		if pats := s.patterns(surf); len(pats) > 0 {
			targets = append(targets, target{surf.ID, pats})
		}
	}
	index := map[string][]file{}
	if len(targets) == 0 {
		return index
	}
	windows := s.env.GOOS == "windows"
	_ = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if path != "." {
			if !s.share.Entry(s.walkLimit) {
				if s.firstLimit() {
					warn(warnx.From(warnx.WithDetail(model.CodeSurfaceParseFailed, ".", DetailWalkLimit, nil)))
				}
				return fs.SkipAll
			}
		}
		if err != nil {
			if d != nil && d.IsDir() && path != "." {
				return fs.SkipDir
			}
			return nil
		}
		if skipDirs[d.Name()] && path != "." {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil // directories are walked; symlinks and special files are not read
		}
		comps := strings.Split(path, "/")
		for _, t := range targets {
			for _, p := range t.pats {
				if MatchComponents(p.Rest, comps, windows) {
					index[t.id] = append(index[t.id], file{display: path, rel: path})
					break
				}
			}
		}
		return nil
	})
	return index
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
