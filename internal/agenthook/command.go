package agenthook

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/source/surface"
)

// Program is the bare program name used when no lasting tokenhound binary is found.
const Program = "tokenhound"

// EphemeralMarkers are the path fragments (forward slashes, lower case) of package
// runner caches. A binary under one of them can be deleted at any time, so a hook must
// not point at it.
var EphemeralMarkers = []string{
	"/_npx/",        // npx
	"/pipx/.cache/", // pipx run
	"/.cache/uv/",   // uvx on Linux and macOS
	"/uv/cache/",    // uvx on Windows (LOCALAPPDATA)
	"/uv/archive-v", // uv's unpacked archives
	"/go-build",     // go run
}

// Ephemeral reports whether p lies in a package runner cache.
func Ephemeral(p string) bool {
	norm := strings.ToLower(strings.ReplaceAll(p, `\`, "/"))
	for _, m := range EphemeralMarkers {
		if strings.Contains(norm, m) {
			return true
		}
	}
	return false
}

// ResolveCommand chooses the program a hook runs: exe (the running binary, symlinks
// resolved) unless it is in a package runner cache, else the first of onPath (the
// absolute tokenhound paths found on PATH, in order) outside a cache, else the bare
// Program. missing reports the last case, where the caller warns that tokenhound is
// not on PATH. A path is quoted for the shell when it needs it.
func ResolveCommand(exe string, onPath []string) (command string, missing bool) {
	if exe != "" && !Ephemeral(exe) {
		return Quote(exe), false
	}
	for _, p := range onPath {
		if p != "" && !Ephemeral(p) {
			return Quote(p), false
		}
	}
	return Program, true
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

// ClaudeCodeFound reports whether Claude Code is installed for the user at home:
// ~/.claude is a directory or one of paths (from ClaudeCodePaths) exists.
func ClaudeCodeFound(home string, paths []string) bool {
	if fi, err := os.Stat(filepath.Join(home, ".claude")); err == nil && fi.IsDir() {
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
