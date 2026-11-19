package gitx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// HookInfo is where the git hooks of a repository live, for installing one.
type HookInfo struct {
	// TopLevel is the absolute top-level directory of the work tree.
	TopLevel string
	// CommonDir is the absolute common git directory (shared by linked worktrees);
	// its hooks/ directory holds the hooks when core.hooksPath is not set.
	CommonDir string
	// HooksPath is the effective core.hooksPath read with the user's real config
	// (system, global, repository), "~" expanded; empty when it is not set.
	HooksPath string
}

// configEnvAllow are the extra variables the hooks path read inherits, so it sees the
// config git itself would use when it runs a hook.
var configEnvAllow = []string{"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM", "XDG_CONFIG_HOME"}

// HookInfo reads the top level, the common git directory and the effective
// core.hooksPath of the repository containing dir. It runs no hook and reads config
// only. Outside a work tree it returns ErrNotRepo; without git, ErrNotFound.
func (g *Git) HookInfo(ctx context.Context, dir string) (HookInfo, error) {
	in, err := g.InRepo(ctx, dir)
	if err != nil {
		return HookInfo{}, err
	}
	if !in {
		return HookInfo{}, ErrNotRepo
	}
	top, err := g.revParsePath(ctx, dir, "--show-toplevel")
	if err != nil {
		return HookInfo{}, err
	}
	common, err := g.revParsePath(ctx, dir, "--git-common-dir")
	if err != nil {
		return HookInfo{}, err
	}
	hp, err := g.realHooksPath(ctx, top)
	if err != nil {
		return HookInfo{}, err
	}
	return HookInfo{TopLevel: top, CommonDir: common, HooksPath: hp}, nil
}

// revParsePath runs git rev-parse with one path option and returns the result as an
// absolute, cleaned path (relative output is taken against dir).
func (g *Git) revParsePath(ctx context.Context, dir, opt string) (string, error) {
	out, err := g.run(ctx, dir, 1<<14, "rev-parse", "--path-format=absolute", opt)
	if err != nil {
		if errors.Is(err, ErrNotFound) || ctx.Err() != nil {
			return "", err
		}
		// git before 2.31 has no --path-format.
		if out, err = g.run(ctx, dir, 1<<14, "rev-parse", opt); err != nil {
			return "", err
		}
	}
	p := strings.TrimRight(string(out), "\r\n")
	if p == "" || strings.ContainsAny(p, "\n\x00") {
		return "", ErrGit
	}
	p = filepath.FromSlash(p)
	if !filepath.IsAbs(p) {
		abs, err := filepath.Abs(filepath.Join(dir, p))
		if err != nil {
			return "", ErrGit
		}
		p = abs
	}
	return filepath.Clean(p), nil
}

// realHooksPath reads core.hooksPath without the hardened override of every other
// call: the hooksPath override and GIT_CONFIG_NOSYSTEM are left out, so the value is
// the one git uses when it runs a hook. An unset key is "".
func (g *Git) realHooksPath(ctx context.Context, dir string) (string, error) {
	cmd := g.command(ctx, dir, "config", "--type=path", "--get", "core.hooksPath")
	cmd.Args = append([]string{cmd.Args[0], "-c", "core.fsmonitor=false", "--no-optional-locks"},
		"config", "--type=path", "--get", "core.hooksPath")
	env := make([]string, 0, len(cmd.Env))
	inherited := map[string]bool{}
	for _, kv := range cmd.Env {
		if kv != "GIT_CONFIG_NOSYSTEM=1" {
			env = append(env, kv)
			inherited[strings.SplitN(kv, "=", 2)[0]] = true
		}
	}
	for _, k := range configEnvAllow {
		if v, ok := os.LookupEnv(k); ok && !inherited[k] {
			env = append(env, k+"="+v)
		}
	}
	cmd.Env = env
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", ErrNotFound
		}
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 1 {
			return "", nil // the key is not set
		}
		return "", startError(err)
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}
