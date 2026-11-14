package surface

import (
	"path"
	"strings"
)

// Tier says where a surface path pattern is read.
type Tier int

// Path tiers.
const (
	// TierMachine patterns start with ~ or % and name per-user files.
	TierMachine Tier = iota + 1
	// TierProject patterns start with **/ and match files below the scan root.
	TierProject
)

// Env is what path resolution needs from the machine, injected so tests cover every
// operating system.
type Env struct {
	// GOOS is "darwin", "linux" or "windows".
	GOOS string
	// Home is the home directory of the user.
	Home string
	// Getenv reads an environment variable (Windows entries use USERPROFILE, APPDATA
	// and LOCALAPPDATA).
	Getenv func(string) string
}

// Pattern is a resolved path pattern. Components use forward slashes on every OS.
type Pattern struct {
	Tier Tier
	// Prefix is the literal directory or file a machine pattern starts at: an
	// absolute path for the OS, for example "/home/u/.claude/projects" or
	// "C:/Users/u/.claude.json". Empty for the project tier.
	Prefix string
	// Rest are the pattern components below Prefix; empty when Prefix is the file.
	// A "**" component matches any number of directories.
	Rest []string
}

// Glob reports whether the pattern names more than one possible file.
func (p Pattern) Glob() bool { return len(p.Rest) > 0 }

// Resolve resolves one registry path pattern for env. It returns false, and the caller
// skips the pattern silently, when the pattern does not resolve to an absolute path
// for the OS (an unset variable, a variable that is not allowed, a relative result),
// when it has a ".." component or when it belongs to neither tier.
//
// A pattern starting with ~ (the home directory) or % (a Windows variable) is machine
// tier. A pattern starting with **/ is project tier, matched below the scan root. ** only
// expands below the literal prefix of its pattern, never up or outside it.
func Resolve(pattern string, env Env) (Pattern, bool) {
	windows := env.GOOS == "windows"
	if windows {
		pattern = strings.ReplaceAll(pattern, `\`, "/")
	}
	if pattern == "" || hasDotDot(pattern) {
		return Pattern{}, false
	}
	switch {
	case strings.HasPrefix(pattern, "**/") && len(pattern) > 3:
		comps := splitClean(pattern)
		if len(comps) == 0 || comps[len(comps)-1] == "**" {
			return Pattern{}, false
		}
		return Pattern{Tier: TierProject, Rest: comps}, true
	case pattern[0] == '~' || pattern[0] == '%':
		abs, ok := expandMachine(pattern, env)
		if !ok {
			return Pattern{}, false
		}
		return splitPrefix(abs, windows), true
	}
	return Pattern{}, false
}

func hasDotDot(p string) bool {
	for _, c := range strings.Split(strings.ReplaceAll(p, `\`, "/"), "/") {
		if c == ".." {
			return true
		}
	}
	return false
}

// splitClean splits a slash path into non-empty components.
func splitClean(p string) []string {
	var out []string
	for _, c := range strings.Split(p, "/") {
		if c != "" && c != "." {
			out = append(out, c)
		}
	}
	return out
}

func expandMachine(pattern string, env Env) (string, bool) {
	windows := env.GOOS == "windows"
	var base, rest string
	if pattern[0] == '~' {
		base, rest = env.Home, pattern[1:]
	} else {
		if !windows {
			return "", false
		}
		end := strings.IndexByte(pattern[1:], '%')
		if end < 0 {
			return "", false
		}
		name := pattern[1 : 1+end]
		rest = pattern[end+2:]
		switch name {
		case "USERPROFILE":
			base = env.Home
		case "APPDATA", "LOCALAPPDATA":
			if env.Getenv != nil {
				base = env.Getenv(name)
			}
		default:
			return "", false
		}
	}
	if rest != "" && rest[0] != '/' {
		return "", false
	}
	base = cleanBase(base, windows)
	if !absolute(base, windows) {
		return "", false
	}
	return base + strings.Join(append([]string{""}, splitClean(rest)...), "/"), true
}

// cleanBase normalises a directory to forward slashes without a trailing slash.
func cleanBase(p string, windows bool) string {
	if windows {
		p = strings.ReplaceAll(p, `\`, "/")
	}
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
	}
	return p
}

// absolute reports whether p, with forward slashes, is an absolute path for the OS.
func absolute(p string, windows bool) bool {
	if windows {
		return len(p) >= 3 && p[1] == ':' && p[2] == '/' &&
			(p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z') ||
			strings.HasPrefix(p, "//") && len(strings.Trim(p, "/")) > 0
	}
	return strings.HasPrefix(p, "/")
}

// splitPrefix splits an absolute pattern at its first component with a glob.
func splitPrefix(abs string, windows bool) Pattern {
	comps := strings.Split(abs, "/")
	n := len(comps)
	for i, c := range comps {
		if strings.ContainsAny(c, "*?[") {
			n = i
			break
		}
	}
	prefix := strings.Join(comps[:n], "/")
	if prefix == "" {
		prefix = "/"
	}
	var rest []string
	for _, c := range comps[n:] {
		if c != "" {
			rest = append(rest, c)
		}
	}
	return Pattern{Tier: TierMachine, Prefix: prefix, Rest: rest}
}

// MatchComponents reports whether the name components match the pattern components:
// "**" matches any number of components (also none) and other components are
// path.Match patterns. On Windows matching ignores case.
func MatchComponents(pat, name []string, foldCase bool) bool {
	if len(pat) == 0 {
		return len(name) == 0
	}
	if pat[0] == "**" {
		for i := 0; i <= len(name); i++ {
			if MatchComponents(pat[1:], name[i:], foldCase) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 {
		return false
	}
	p, n := pat[0], name[0]
	if foldCase {
		p, n = strings.ToLower(p), strings.ToLower(n)
	}
	if ok, err := path.Match(p, n); err != nil || !ok {
		return false
	}
	return MatchComponents(pat[1:], name[1:], foldCase)
}

// DisplayPath returns the "~/"-prefixed, forward-slash path of abs (an absolute path
// with forward slashes) relative to home, or false when abs is not below home.
func DisplayPath(abs, home string, windows bool) (string, bool) {
	home = cleanBase(home, windows)
	a, h := abs, home
	if windows {
		a, h = strings.ToLower(a), strings.ToLower(h)
	}
	if h == "" || !strings.HasPrefix(a, h+"/") || len(abs) <= len(home)+1 {
		return "", false
	}
	return "~/" + abs[len(home)+1:], true
}
