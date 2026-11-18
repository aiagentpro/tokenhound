// Package thmod reaches the pinned TokenHound module: it resolves its source
// directory, runs its tools/testkeys command and reads its provider and surface
// registries. TokenHound is never imported (testkeys imports internal packages), so
// everything goes through the go command at the pinned commit.
package thmod

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/aiagentpro/agent-leak-benchmark/internal/lock"
)

// EnvLocalDir names a local TokenHound checkout used instead of the module cache.
// The checkout's tree must equal the tree of the pinned commit.
const EnvLocalDir = "TOKENHOUND_DIR"

// Source is the pinned TokenHound module.
type Source struct {
	Module   string
	Version  string
	Sum      string
	LocalDir string // from TOKENHOUND_DIR; empty uses the module cache
}

// FromLock builds a Source from the lock and the environment.
func FromLock(l *lock.Lock) Source {
	return Source{
		Module:   l.TokenHound.Module,
		Version:  l.TokenHound.Version,
		Sum:      l.TokenHound.Sum,
		LocalDir: os.Getenv(EnvLocalDir),
	}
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

// isCommit reports whether v is a full commit sha (a commit pin).
func isCommit(v string) bool { return len(v) == 40 && strings.Trim(v, "0123456789abcdef") == "" }

// Dir returns the source directory of the pinned module.
func (s Source) Dir(ctx context.Context) (string, error) {
	dir, _, err := s.Resolve(ctx)
	return dir, err
}

// Resolve returns the source directory of the pinned module and the commit it
// was built from. A commit pin must resolve to that commit (the module proxy's
// Origin.Hash); its h1 sum is not stable, because the pseudo-version changes when
// a tag lands below the commit. A tag pin must carry an h1 sum in tools.lock
// (lock.Parse enforces it), which is checked here.
func (s Source) Resolve(ctx context.Context) (string, string, error) {
	if s.LocalDir != "" {
		if err := s.checkLocalTree(ctx); err != nil {
			return "", "", err
		}
		cmd := exec.CommandContext(ctx, "git", "-C", s.LocalDir, "rev-parse", s.Version+"^{commit}")
		cmd.Env = GitEnv()
		out, err := cmd.Output()
		if err != nil {
			return "", "", fmt.Errorf("%s=%s cannot resolve %s", EnvLocalDir, s.LocalDir, s.Version)
		}
		return s.LocalDir, strings.TrimSpace(string(out)), nil
	}
	cmd := exec.CommandContext(ctx, "go", "mod", "download", "-json", s.Module+"@"+s.Version)
	cmd.Env = goEnv()
	cmd.Dir = os.TempDir()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", "", fmt.Errorf("go mod download %s@%s failed (private module? set GOPRIVATE=github.com/aiagentpro/* and git credentials): %s",
			s.Module, s.Version, firstLine(stderr.String()))
	}
	var info struct {
		Dir    string
		Sum    string
		Origin struct {
			Hash string
		}
	}
	if err := json.Unmarshal(out, &info); err != nil || info.Dir == "" {
		return "", "", fmt.Errorf("go mod download %s@%s returned no directory", s.Module, s.Version)
	}
	if err := checkModule(s, info.Sum, info.Origin.Hash); err != nil {
		return "", "", err
	}
	return info.Dir, info.Origin.Hash, nil
}

// checkModule applies the integrity rules of Resolve to a download result.
func checkModule(s Source, sum, origin string) error {
	switch {
	case isCommit(s.Version):
		if origin == "" {
			return fmt.Errorf("go mod download %s@%s reported no origin commit; cannot prove the pin", s.Module, s.Version)
		}
		if origin != s.Version {
			return fmt.Errorf("go mod download %s@%s resolved to commit %s", s.Module, s.Version, origin)
		}
	case s.Sum == "":
		return fmt.Errorf("tools.lock pins tag %s without a sum; a tag pin needs its h1 module hash", s.Version)
	}
	if s.Sum != "" && sum != s.Sum {
		return fmt.Errorf("module hash of %s@%s is %s, tools.lock pins %s", s.Module, s.Version, sum, s.Sum)
	}
	if origin == "" {
		return fmt.Errorf("go mod download %s@%s reported no origin commit", s.Module, s.Version)
	}
	return nil
}

// checkLocalTree proves a local checkout has the pinned commit's tree.
func (s Source) checkLocalTree(ctx context.Context) error {
	tree := func(rev string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", "-C", s.LocalDir, "rev-parse", rev+"^{tree}")
		cmd.Env = GitEnv()
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	want, err := tree(s.Version)
	if err != nil {
		return fmt.Errorf("%s=%s does not contain the pinned commit %s", EnvLocalDir, s.LocalDir, s.Version)
	}
	got, err := tree("HEAD")
	if err != nil || got != want {
		return fmt.Errorf("%s=%s: HEAD tree differs from the pinned commit %s", EnvLocalDir, s.LocalDir, s.Version)
	}
	cmd := exec.CommandContext(ctx, "git", "-C", s.LocalDir, "status", "--porcelain", "--untracked-files=normal")
	cmd.Env = GitEnv()
	out, err := cmd.Output()
	if err != nil || len(bytes.TrimSpace(out)) > 0 {
		return fmt.Errorf("%s=%s has uncommitted changes or untracked files", EnvLocalDir, s.LocalDir)
	}
	return nil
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
	var cmd *exec.Cmd
	if s.LocalDir != "" {
		if err := s.checkLocalTree(ctx); err != nil {
			return nil, err
		}
		cmd = exec.CommandContext(ctx, "go", "run", "./tools/testkeys", "--seed", strconv.FormatUint(seed, 10), tpl)
		cmd.Dir = s.LocalDir
	} else {
		cmd = exec.CommandContext(ctx, "go", "run", s.Module+"/tools/testkeys@"+s.Version, "--seed", strconv.FormatUint(seed, 10), tpl)
		cmd.Dir = dir
	}
	cmd.Env = goEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 2 {
			return nil, fmt.Errorf("%w: testkeys: %s", ErrBadInput, firstLine(stderr.String()))
		}
		return nil, fmt.Errorf("testkeys at %s failed: %s", s.Version, firstLine(stderr.String()))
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
	args := append([]string{"scan", dir}, SelfScanFlags...)
	var cmd *exec.Cmd
	if s.LocalDir != "" {
		if err := s.checkLocalTree(ctx); err != nil {
			return nil, err
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		args[1] = abs
		cmd = exec.CommandContext(ctx, "go", append([]string{"run", "./cmd/tokenhound"}, args...)...)
		cmd.Dir = s.LocalDir
	} else {
		cmd = exec.CommandContext(ctx, "go", append([]string{"run", s.Module + "/cmd/tokenhound@" + s.Version}, args...)...)
	}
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
