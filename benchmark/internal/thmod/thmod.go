// Package thmod reaches the pinned TokenHound: a commit of the tokenhound
// repository this benchmark lives in (under benchmark/). It exports that commit's
// tree from the same checkout, runs its tools/testkeys command, builds and runs
// its tokenhound command and reads its provider and surface registries.
// TokenHound is never imported (testkeys imports internal packages), so
// everything goes through the go command in the exported tree. No module
// download of TokenHound and no credentials are needed.
package thmod

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/aiagentpro/tokenhound/benchmark/internal/lock"
)

// EnvSrcCache names the directory pinned trees are exported to. The default is
// tokenhound-benchmark/src under the user cache directory.
const EnvSrcCache = "BENCH_SRC_CACHE"

// Source is the pinned TokenHound commit.
type Source struct {
	Commit string
	// RepoDir is any directory inside the tokenhound checkout; default ".".
	RepoDir string
	// CacheDir holds exported trees, one directory per commit; default
	// $BENCH_SRC_CACHE or the user cache directory.
	CacheDir string
}

// FromLock builds a Source from the lock.
func FromLock(l *lock.Lock) Source {
	return Source{Commit: l.TokenHound.Commit}
}

// goEnv returns the environment for go commands: workspaces off, so the
// benchmark's own go.mod never affects the pinned build.
func goEnv() []string {
	return append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=readonly")
}

// GitEnv is the environment for git subprocesses: the caller's environment
// without any GIT_* variable (GIT_DIR, GIT_INDEX_FILE and the like would point
// git at another repository), plus extra.
func GitEnv(extra ...string) []string {
	var out []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "GIT_") {
			out = append(out, kv)
		}
	}
	return append(out, extra...)
}

// isCommit reports whether v is a full commit sha.
func isCommit(v string) bool { return len(v) == 40 && strings.Trim(v, "0123456789abcdef") == "" }

// Dir returns the source directory of the pinned commit.
func (s Source) Dir(ctx context.Context) (string, error) {
	dir, _, err := s.Resolve(ctx)
	return dir, err
}

// git runs git in dir with GitEnv and returns its trimmed stdout.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = GitEnv()
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// Repo returns the top level of the tokenhound checkout that holds RepoDir.
func (s Source) Repo(ctx context.Context) (string, error) {
	dir := s.RepoDir
	if dir == "" {
		dir = "."
	}
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil || top == "" {
		return "", fmt.Errorf("%s is not inside a git checkout of tokenhound; the benchmark builds TokenHound from the checkout it lives in", filepath.ToSlash(dir))
	}
	return top, nil
}

// Resolve returns the source directory of the pinned commit and the commit. The
// commit must be in this checkout and in the history of HEAD, so the benchmark
// only ever builds TokenHound as committed in this repository. Its tree is
// exported once (git archive, LF line endings) into the cache and reused.
func (s Source) Resolve(ctx context.Context) (string, string, error) {
	if !isCommit(s.Commit) {
		return "", "", fmt.Errorf("tokenhound.commit %q is not a full commit sha", s.Commit)
	}
	top, err := s.Repo(ctx)
	if err != nil {
		return "", "", err
	}
	if _, err := git(ctx, top, "cat-file", "-e", s.Commit+"^{commit}"); err != nil {
		return "", "", fmt.Errorf("the pinned TokenHound commit %s is not in this clone (a shallow clone? run git fetch --unshallow)", s.Commit)
	}
	if _, err := git(ctx, top, "merge-base", "--is-ancestor", s.Commit, "HEAD"); err != nil {
		return "", "", fmt.Errorf("the pinned TokenHound commit %s is not in the history of HEAD", s.Commit)
	}
	cache := s.CacheDir
	if cache == "" {
		cache = os.Getenv(EnvSrcCache)
	}
	if cache == "" {
		uc, err := os.UserCacheDir()
		if err != nil {
			return "", "", fmt.Errorf("no user cache directory; set %s", EnvSrcCache)
		}
		cache = filepath.Join(uc, "tokenhound-benchmark", "src")
	}
	dir, err := export(ctx, top, s.Commit, cache)
	if err != nil {
		return "", "", err
	}
	return dir, s.Commit, nil
}

// completeFile marks a fully exported tree; a tree without it is never used.
const completeFile = ".bench-export-complete"

// export writes the tree of commit into cache/<commit> unless it is already
// there. It extracts into a temporary directory and renames it into place, so
// concurrent callers and interrupted runs never see a partial tree.
func export(ctx context.Context, repo, commit, cache string) (string, error) {
	dir := filepath.Join(cache, commit)
	if _, err := os.Stat(filepath.Join(dir, completeFile)); err == nil {
		return dir, nil
	}
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(cache, commit+".tmp-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	// core.autocrlf off: the tree is exported as committed (.gitattributes sets
	// LF), the same bytes on every OS.
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "-c", "core.autocrlf=false", "archive", "--format=tar", commit)
	cmd.Env = GitEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("cannot run git archive: %w", err)
	}
	xerr := untar(stdout, tmp)
	_, _ = io.Copy(io.Discard, stdout)
	if werr := cmd.Wait(); werr != nil {
		return "", fmt.Errorf("git archive %s failed: %s", commit, firstLine(stderr.String()))
	}
	if xerr != nil {
		return "", fmt.Errorf("cannot export %s: %w", commit, xerr)
	}
	if err := os.WriteFile(filepath.Join(tmp, completeFile), []byte(commit+"\n"), 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dir); err != nil {
		// Another run exported the same commit first.
		if _, serr := os.Stat(filepath.Join(dir, completeFile)); serr == nil {
			return dir, nil
		}
		return "", err
	}
	return dir, nil
}

// untar extracts a git archive tar stream into dir. Only regular files,
// directories and symlinks inside dir are accepted.
func untar(r io.Reader, dir string) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := path.Clean(h.Name)
		if name == "." || path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			return fmt.Errorf("archive entry %q leaves the export directory", h.Name)
		}
		dst := filepath.Join(dir, filepath.FromSlash(name))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755
			}
			f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			_, cerr := io.Copy(f, tr)
			if err := f.Close(); cerr == nil {
				cerr = err
			}
			if cerr != nil {
				return cerr
			}
		case tar.TypeSymlink:
			target := path.Clean(path.Join(path.Dir(name), h.Linkname))
			if path.IsAbs(h.Linkname) || target == ".." || strings.HasPrefix(target, "../") {
				return fmt.Errorf("archive symlink %q points outside the export directory", h.Name)
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(h.Linkname, dst); err != nil {
				return err
			}
		default:
			return fmt.Errorf("archive entry %q has unsupported type %q", h.Name, h.Typeflag)
		}
	}
}

// TestKeys expands a testkeys template at seed and returns its output. The
// template holds only {{key}} and {{keypart}} calls, never a key.
func (s Source) TestKeys(ctx context.Context, seed uint64, template []byte) ([]byte, error) {
	dir, err := os.MkdirTemp("", "bench-testkeys-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	tpl := filepath.Join(dir, "keys.tmpl")
	if err := os.WriteFile(tpl, template, 0o600); err != nil {
		return nil, err
	}
	src, err := s.Dir(ctx)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "go", "run", "./tools/testkeys", "--seed", strconv.FormatUint(seed, 10), tpl)
	cmd.Dir = src
	cmd.Env = goEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 2 {
			return nil, fmt.Errorf("%w: testkeys: %s", ErrBadInput, firstLine(stderr.String()))
		}
		return nil, fmt.Errorf("testkeys at %s failed: %s", s.Commit, firstLine(stderr.String()))
	}
	return out, nil
}

// SelfScanFlags are the flags SelfScan passes after "scan <dir>".
var SelfScanFlags = []string{"--no-verify", "--include-test-keys", "--format", "json", "--no-color",
	"--fail-on-status", "live,dead,unknown,rate-limited,not-verified"}

// SelfScan runs the pinned TokenHound (default build) over dir offline, with test
// keys kept, and returns "<detector> <path>:<line>" for every finding. A generated
// key committed by mistake is a finding.
func (s Source) SelfScan(ctx context.Context, dir string) ([]string, error) {
	src, err := s.Dir(ctx)
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	args := append([]string{"scan", abs}, SelfScanFlags...)
	cmd := exec.CommandContext(ctx, "go", append([]string{"run", "./cmd/tokenhound"}, args...)...)
	cmd.Dir = src
	cmd.Env = goEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var ee *exec.ExitError
	if err != nil && !(errors.As(err, &ee) && ee.ExitCode() == 1) {
		return nil, fmt.Errorf("tokenhound self-scan failed: %s", firstLine(stderr.String()))
	}
	var rep struct {
		Findings []struct {
			Detector  string `json:"detector"`
			Locations []struct {
				Path string `json:"path"`
				Line int    `json:"line"`
			} `json:"locations"`
		} `json:"findings"`
	}
	if err := json.Unmarshal(out, &rep); err != nil {
		return nil, fmt.Errorf("tokenhound self-scan printed no JSON report")
	}
	var found []string
	for _, f := range rep.Findings {
		for _, l := range f.Locations {
			found = append(found, fmt.Sprintf("%s %s:%d", f.Detector, l.Path, l.Line))
		}
	}
	return found, nil
}

// ErrBadInput marks errors caused by the benchmark's own input (exit 2).
var ErrBadInput = errors.New("bad input")

// firstLine keeps error output to one line. testkeys never prints keys on stderr.
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}
