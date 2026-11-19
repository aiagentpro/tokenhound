package gitx

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

// Errors returned by gitx. They carry no git output (AD-3).
var (
	// ErrNotFound: the git binary is not on PATH.
	ErrNotFound = errors.New("gitx: git not found")
	// ErrNotRepo: the directory is not inside a git work tree.
	ErrNotRepo = errors.New("gitx: not a git repository")
	// ErrBadRef: a ref is not acceptable or does not resolve to a commit.
	ErrBadRef = errors.New("gitx: invalid ref")
	// ErrGit: git ran and failed.
	ErrGit = errors.New("gitx: git failed")
)

// Config is the network configuration handed to git, mapped from the public network
// options. Empty fields set nothing.
type Config struct {
	// HTTPSProxy becomes https_proxy.
	HTTPSProxy string
	// NoProxy becomes no_proxy.
	NoProxy string
	// CAFile is a PEM file path that becomes GIT_SSL_CAINFO.
	CAFile string
}

// Git runs hardened git commands. The zero value is not usable; call New.
type Git struct {
	cfg Config
}

// New returns a runner with cfg.
func New(cfg Config) *Git { return &Git{cfg: cfg} }

// Available reports whether a git binary is on PATH.
func Available() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// maxListBytes bounds the output read from git ls-files.
const maxListBytes = 256 << 20

// envAllow lists the environment variables inherited by git, each only when it is set.
// Everything else (GIT_DIR, GIT_EXTERNAL_DIFF, GIT_PAGER and similar) is dropped.
// GIT_CONFIG_GLOBAL names the global config file in place of ~/.gitconfig; the
// container image sets it to a read-only file that trusts mounted repositories
// (safe.directory), because runtimes such as GitHub Actions container jobs override
// HOME. The system config stays off (GIT_CONFIG_NOSYSTEM=1) and the -c overrides in
// globalArgs and diffArgs win over any global config.
var envAllow = []string{"PATH", "HOME", "SYSTEMROOT", "TMPDIR", "TEMP", "USERPROFILE", "LANG", "LC_ALL", "GIT_CONFIG_GLOBAL"}

// env builds the environment of a git process: the allowlisted variables plus the
// hardened values and the proxy and CA configuration.
func (g *Git) env() []string {
	var env []string
	for _, k := range envAllow {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat", "GIT_OPTIONAL_LOCKS=0")
	if g.cfg.HTTPSProxy != "" {
		env = append(env, "https_proxy="+g.cfg.HTTPSProxy)
	}
	if g.cfg.NoProxy != "" {
		env = append(env, "no_proxy="+g.cfg.NoProxy)
	}
	if g.cfg.CAFile != "" {
		env = append(env, "GIT_SSL_CAINFO="+g.cfg.CAFile)
	}
	return env
}

// globalArgs come before the git subcommand of every call.
func globalArgs() []string {
	return []string{
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.quotePath=false",
		"--no-optional-locks",
	}
}

// diffArgs follow the subcommand of every diff-producing call (log and diff). The
// prefixes are pinned so user config (diff.noprefix, diff.mnemonicPrefix) cannot
// change the paths git prints.
func diffArgs() []string {
	return []string{
		"--no-ext-diff", "--no-textconv", "--no-color", "--text", "--inter-hunk-context=0",
		"--src-prefix=a/", "--dst-prefix=b/", "--ignore-submodules=all", "--relative",
	}
}

// command builds one git process in dir. The caller owns starting it.
func (g *Git) command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append(globalArgs(), args...)...)
	cmd.Dir = dir
	cmd.Env = g.env()
	cmd.Stdin = nil
	cmd.Stderr = nil // discarded: git's error text never reaches output
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// run runs git to completion and returns its stdout, bounded by limit.
func (g *Git) run(ctx context.Context, dir string, limit int64, args ...string) ([]byte, error) {
	cmd := g.command(ctx, dir, args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, ErrGit
	}
	if err := cmd.Start(); err != nil {
		return nil, startError(err)
	}
	data, rerr := io.ReadAll(io.LimitReader(out, limit+1))
	if rerr != nil || int64(len(data)) > limit {
		_, _ = io.Copy(io.Discard, out)
	}
	werr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if werr != nil {
		return nil, ErrGit
	}
	if rerr != nil || int64(len(data)) > limit {
		return nil, ErrGit
	}
	return data, nil
}

func startError(err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return ErrNotFound
	}
	return ErrGit
}

// InRepo reports whether dir is inside a git work tree. A directory that is not, or
// that git refuses to read (for example because of its owner), reports false.
func (g *Git) InRepo(ctx context.Context, dir string) (bool, error) {
	out, err := g.run(ctx, dir, 64, "rev-parse", "--is-inside-work-tree")
	if err != nil {
		if errors.Is(err, ErrNotFound) || ctx.Err() != nil {
			return false, err
		}
		return false, nil
	}
	return strings.TrimSpace(string(out)) == "true", nil
}

// ValidateRef checks ref for --since and resolves it to a full commit id. The ref must
// be non-empty, must not start with "-" or hold NUL, whitespace or control characters,
// and must be 4 to 64 hex characters or pass git check-ref-format --allow-onelevel.
// It then must resolve to a commit. Any failure is ErrBadRef.
func (g *Git) ValidateRef(ctx context.Context, dir, ref string) (string, error) {
	if !refSyntaxOK(ref) {
		return "", ErrBadRef
	}
	if !isHex(ref, 4, 64) {
		if _, err := g.run(ctx, dir, 1<<10, "check-ref-format", "--allow-onelevel", ref); err != nil {
			if errors.Is(err, ErrNotFound) || ctx.Err() != nil {
				return "", err
			}
			return "", ErrBadRef
		}
	}
	out, err := g.run(ctx, dir, 1<<10, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		if errors.Is(err, ErrNotFound) || ctx.Err() != nil {
			return "", err
		}
		return "", ErrBadRef
	}
	id := strings.TrimSpace(string(out))
	if !isHex(id, 40, 64) {
		return "", ErrBadRef
	}
	return id, nil
}

// refSyntaxOK is the cheap part of ref validation, with no process.
func refSyntaxOK(ref string) bool {
	if ref == "" || strings.HasPrefix(ref, "-") {
		return false
	}
	for _, r := range ref {
		if r == 0 || r == unicode.ReplacementChar || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func isHex(s string, lo, hi int) bool {
	if len(s) < lo || len(s) > hi {
		return false
	}
	for _, c := range []byte(s) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// ListFiles lists what git would commit from dir: tracked files plus untracked files
// that are not ignored, relative to dir with forward slashes, without duplicates. A
// path that is absolute or climbs out of dir is dropped.
func (g *Git) ListFiles(ctx context.Context, dir string) ([]string, error) {
	out, err := g.run(ctx, dir, maxListBytes, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--deduplicate")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, p := range bytes.Split(out, []byte{0}) {
		s := string(p)
		if s == "" || strings.HasPrefix(s, "/") || s == ".." || strings.HasPrefix(s, "../") ||
			strings.Contains(s, "/../") || strings.HasSuffix(s, "/") {
			continue
		}
		files = append(files, s)
	}
	return files, nil
}

// LogOptions configures StreamLog.
type LogOptions struct {
	// Since is a full commit id (from ValidateRef): history is limited to commits
	// reachable from Until but not from it. Empty means every ref (--all), unless
	// Until or ExcludeRemotes is set.
	Since string
	// Until is a full commit id (from ValidateRef), the tip the history ends at.
	// Empty means HEAD when Since or ExcludeRemotes is set, else every ref.
	Until string
	// ExcludeRemotes also leaves out every commit reachable from a remote-tracking
	// ref (refs/remotes/*). With an empty Since the walk is Until (or HEAD) minus
	// the remotes, instead of every ref.
	ExcludeRemotes bool
	// MaxBytes is the largest post-image one file of one commit may take; larger
	// ones come back with TooLarge set. 0 or less means 10 MiB.
	MaxBytes int64
	// OnCommit, when set, is called once per commit the log walks, including commits
	// that add no lines (and so give no Entry).
	OnCommit func()
}

// StreamLog streams the added lines of the whole history of dir, one Entry per file
// per commit, through fn, which returns false to stop. It reads git's output through
// a bufio.Reader and never holds more than one file of one commit.
func (g *Git) StreamLog(ctx context.Context, dir string, opt LogOptions, fn func(Entry) bool) error {
	rev, err := logRevs(opt)
	if err != nil {
		return err
	}
	args := []string{"log", "-p", "-U0", "--full-history", "--diff-merges=first-parent", "--no-show-signature",
		"--format=" + logFormat}
	args = append(args, diffArgs()...)
	args = append(args, rev...)
	args = append(args, "--")
	return g.stream(ctx, dir, nil, args, func(r io.Reader) error {
		return parseDiffCommits(r, opt.MaxBytes, true, opt.OnCommit, fn)
	})
}

// logRevs returns the revision arguments of StreamLog for opt.
func logRevs(opt LogOptions) ([]string, error) {
	for _, id := range []string{opt.Since, opt.Until} {
		if id != "" && !isHex(id, 40, 64) {
			return nil, ErrBadRef
		}
	}
	if opt.Since == "" && opt.Until == "" && !opt.ExcludeRemotes {
		return []string{"--all"}, nil
	}
	until := opt.Until
	if until == "" {
		until = "HEAD"
	}
	rev := []string{until}
	if opt.Since != "" {
		rev = []string{opt.Since + ".." + until}
	}
	if opt.ExcludeRemotes {
		rev = append(rev, "--not", "--remotes")
	}
	return rev, nil
}

// indexEnv is the environment variable git sets for a hook when the commit uses a
// temporary index (commit -a, commit <paths>). StreamStaged passes it through, so a
// pre-commit hook reads the index that is being committed.
const indexEnv = "GIT_INDEX_FILE"

// StreamStaged streams the added lines of the index against HEAD, one Entry per file,
// through fn, which returns false to stop. Deleted and binary files give no Entry.
// GIT_INDEX_FILE, when set, selects the index (as git sets it for a hook).
func (g *Git) StreamStaged(ctx context.Context, dir string, maxBytes int64, fn func(Entry) bool) error {
	args := []string{"diff", "--cached", "-U0", "--no-renames"}
	args = append(args, diffArgs()...)
	args = append(args, "--")
	var extra []string
	if v, ok := os.LookupEnv(indexEnv); ok && v != "" {
		extra = append(extra, indexEnv+"="+v)
	}
	return g.stream(ctx, dir, extra, args, func(r io.Reader) error {
		return parseDiff(r, maxBytes, false, fn)
	})
}

// stream runs git and hands its stdout to consume. When consume returns (it stops
// early or fails), git is killed and reaped.
// extra is added to the environment of git.
func (g *Git) stream(ctx context.Context, dir string, extra, args []string, consume func(io.Reader) error) error {
	ictx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := g.command(ictx, dir, args...)
	cmd.Env = append(cmd.Env, extra...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return ErrGit
	}
	if err := cmd.Start(); err != nil {
		return startError(err)
	}
	br := bufio.NewReaderSize(out, 64<<10)
	cerr := consume(br)
	if cerr == nil {
		// Drain what the parser left, so a normal finish reports git's own status.
		_, _ = io.Copy(io.Discard, br)
	} else {
		cancel()
	}
	werr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(cerr, errStopped) {
		return nil
	}
	if cerr != nil {
		return ErrGit
	}
	if werr != nil {
		return ErrGit
	}
	return nil
}
