package agenthook

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/source/surface"
)

// Program is the bare program name used when no lasting tokenhound binary is found.
const Program = "tokenhound"

// EphemeralMarkers match the paths (forward slashes, lower case) of package runner
// caches. A binary under one of them can be deleted at any time, so a hook must not
// point at it.
var EphemeralMarkers = []*regexp.Regexp{
	regexp.MustCompile(`/_npx/`),           // npx
	regexp.MustCompile(`/pipx/\.cache/`),   // pipx run
	regexp.MustCompile(`/\.cache/uv/`),     // uvx on Linux and macOS
	regexp.MustCompile(`/uv/cache/`),       // uvx on Windows (LOCALAPPDATA)
	regexp.MustCompile(`/uv/archive-v`),    // uv's unpacked archives
	regexp.MustCompile(`/pnpm/dlx/`),       // pnpm dlx
	regexp.MustCompile(`/bunx-`),           // bunx
	regexp.MustCompile(`/go-build[0-9]+/`), // go run's temporary build directory
}

// Ephemeral reports whether p lies in a package runner cache.
func Ephemeral(p string) bool {
	norm := strings.ToLower(strings.ReplaceAll(p, `\`, "/"))
	for _, m := range EphemeralMarkers {
		if m.MatchString(norm) {
			return true
		}
	}
	return false
}

// runners map the package runner caches a hook can be run through again to the
// command that does it: npx keeps its packages under _npx, uvx under uv's cache.
var runners = []struct {
	marker  *regexp.Regexp
	command string
}{
	{regexp.MustCompile(`/_npx/`), "npx tokenhound"},
	{regexp.MustCompile(`/\.cache/uv/|/uv/cache/|/uv/archive-v`), "uvx tokenhound"},
}

// RunnerCommand returns the command that runs tokenhound through the package
// runner whose cache holds exe ("npx tokenhound" for an npx cache, "uvx tokenhound"
// for a uv cache), or "" when exe is in no such cache. Windows paths work too.
func RunnerCommand(exe string) string {
	norm := strings.ToLower(strings.ReplaceAll(exe, `\`, "/"))
	for _, r := range runners {
		if r.marker.MatchString(norm) {
			return r.command
		}
	}
	return ""
}

// ResolveCommand chooses the program a hook runs: exe (the running binary, symlinks
// resolved) unless it is in a package runner cache, else the first of onPath (the
// absolute tokenhound paths found on PATH, in order) outside a cache, else the bare
// Program. missing reports the last case, where the caller warns that tokenhound is
// not on PATH. When an entry of onPath outside a cache is the same file as exe (a
// Homebrew, asdf, mise or nix link into a versioned directory), that entry is used,
// so the hook survives an upgrade. A path is quoted for the shell when it needs it.
func ResolveCommand(exe string, onPath []string) (command string, missing bool) {
	p := ResolveProgram(exe, onPath)
	if p == "" {
		return Program, true
	}
	return Quote(p), false
}

// ResolveProgram is the unquoted path ResolveCommand chooses, or "" when it falls
// back to the bare Program.
func ResolveProgram(exe string, onPath []string) string {
	if exe != "" && !Ephemeral(exe) {
		if exeInfo, err := os.Stat(exe); err == nil {
			for _, p := range onPath {
				if p == "" || Ephemeral(p) {
					continue
				}
				if fi, err := os.Stat(p); err == nil && os.SameFile(fi, exeInfo) {
					return p
				}
			}
		}
		return exe
	}
	for _, p := range onPath {
		if p != "" && !Ephemeral(p) {
			return p
		}
	}
	return ""
}

// shellSpecial are the characters that make a path need quoting in a hook command.
const shellSpecial = " \t\n\r\"'\\$`|&;<>()*?[]{}#~=%!^"

// Quote returns p as it is when the shell reads it as one plain word, else in double
// quotes with ", \, $ and backtick escaped.
func Quote(p string) string {
	if p != "" && !strings.ContainsAny(p, shellSpecial) {
		return p
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range p {
		switch r {
		case '"', '\\', '$', '`':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return b.String()
}

// Surfaces whose machine paths show Claude Code is installed.
var claudeCodeSurfaces = []string{"claude-code", "claude-code-transcripts"}

// ClaudeCodePaths resolves the machine-tier paths of the Claude Code surfaces in reg
// for goos and home (the literal file or directory each pattern starts at).
func ClaudeCodePaths(reg *registry.Registry, goos, home string, getenv func(string) string) []string {
	env := surface.Env{GOOS: goos, Home: home, Getenv: getenv}
	var out []string
	for _, id := range claudeCodeSurfaces {
		s, ok := reg.Surface(id)
		if !ok {
			continue
		}
		for _, pat := range s.Paths.For(goos) {
			if p, ok := surface.Resolve(pat, env); ok && p.Tier == surface.TierMachine {
				out = append(out, filepath.FromSlash(p.Prefix))
			}
		}
	}
	return out
}

// ClaudeCodeSettingsSurface and ClaudeCodeTranscriptSurface are the registry surface
// ids the SessionEnd scan reads its files with.
const (
	ClaudeCodeSettingsSurface   = "claude-code"
	ClaudeCodeTranscriptSurface = "claude-code-transcripts"
)

// ClaudeCodeFiles resolves the literal (non-glob) machine-tier paths of the
// claude-code surface in reg for goos and home: ~/.claude/settings.json,
// ~/.claude/settings.local.json and ~/.claude.json on every OS today, or those files
// under CLAUDE_CONFIG_DIR when getenv sets it.
func ClaudeCodeFiles(reg *registry.Registry, goos, home string, getenv func(string) string) []string {
	s, ok := reg.Surface(ClaudeCodeSettingsSurface)
	if !ok {
		return nil
	}
	env := surface.Env{GOOS: goos, Home: home, Getenv: getenv}
	var out []string
	for _, pat := range s.Paths.For(goos) {
		if p, ok := surface.Resolve(pat, env); ok && p.Tier == surface.TierMachine && !p.Glob() {
			out = append(out, filepath.FromSlash(p.Prefix))
		}
	}
	return out
}

// ClaudeConfigDirEnv is the variable that moves Claude Code's user configuration
// (see surface.ClaudeConfigDirEnv).
const ClaudeConfigDirEnv = surface.ClaudeConfigDirEnv

// DisplayFile names the OS path abs for output: "~/..." when it lies below home, else
// abs with forward slashes.
func DisplayFile(abs, home, goos string) string {
	slash := filepath.ToSlash(abs)
	if d, ok := surface.DisplayPath(slash, filepath.ToSlash(home), goos == "windows"); ok {
		return d
	}
	return slash
}

// ClaudeDir returns Claude Code's user configuration directory as an OS path: the
// directory CLAUDE_CONFIG_DIR names when it is set to an absolute path (see
// surface.ClaudeConfigDirEnv for how Claude Code resolves it), else <home>/.claude.
// moved reports the first case.
func ClaudeDir(goos, home string, getenv func(string) string) (dir string, moved bool) {
	if d, ok := surface.ClaudeConfigDir(surface.Env{GOOS: goos, Home: home, Getenv: getenv}); ok {
		return filepath.FromSlash(d), true
	}
	return filepath.Join(home, ".claude"), false
}

// ClaudeCodeFound reports whether Claude Code is installed for the user: claudeDir
// (from ClaudeDir) is a directory or one of paths (from ClaudeCodePaths) exists.
func ClaudeCodeFound(claudeDir string, paths []string) bool {
	if fi, err := os.Stat(claudeDir); err == nil && fi.IsDir() {
		return true
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// FindOnPath returns every executable called name in the directories of pathList (a
// PATH value), as absolute paths in PATH order. Relative and empty entries are
// skipped, so the current directory is never searched.
func FindOnPath(pathList, name string) []string {
	var out []string
	for _, dir := range filepath.SplitList(pathList) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		if p, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			out = append(out, p)
		}
	}
	return out
}
