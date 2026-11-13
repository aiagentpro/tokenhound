package surface_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/source/surface"
)

func env(goos, home string, vars map[string]string) surface.Env {
	return surface.Env{GOOS: goos, Home: home, Getenv: func(k string) string { return vars[k] }}
}

func TestResolve(t *testing.T) {
	win := env("windows", `C:\Users\dev`, map[string]string{
		"APPDATA": `C:\Users\dev\AppData\Roaming`, "LOCALAPPDATA": `C:\Users\dev\AppData\Local`,
	})
	cases := []struct {
		name    string
		env     surface.Env
		pattern string
		want    surface.Pattern
		ok      bool
	}{
		{"macos file", env("darwin", "/Users/dev", nil), "~/.claude/settings.json",
			surface.Pattern{Tier: surface.TierMachine, Prefix: "/Users/dev/.claude/settings.json"}, true},
		{"linux home trailing slash", env("linux", "/home/dev/", nil), "~/.claude.json",
			surface.Pattern{Tier: surface.TierMachine, Prefix: "/home/dev/.claude.json"}, true},
		{"linux glob stays under its prefix", env("linux", "/home/dev", nil), "~/.claude/projects/**/*.jsonl",
			surface.Pattern{Tier: surface.TierMachine, Prefix: "/home/dev/.claude/projects", Rest: []string{"**", "*.jsonl"}}, true},
		{"windows userprofile", win, `%USERPROFILE%\.claude\settings.json`,
			surface.Pattern{Tier: surface.TierMachine, Prefix: "C:/Users/dev/.claude/settings.json"}, true},
		{"windows userprofile glob", win, `%USERPROFILE%\.claude\projects\**\*.jsonl`,
			surface.Pattern{Tier: surface.TierMachine, Prefix: "C:/Users/dev/.claude/projects", Rest: []string{"**", "*.jsonl"}}, true},
		{"windows appdata", win, `%APPDATA%\Code\User\mcp.json`,
			surface.Pattern{Tier: surface.TierMachine, Prefix: "C:/Users/dev/AppData/Roaming/Code/User/mcp.json"}, true},
		{"windows localappdata", win, `%LOCALAPPDATA%\x\y.json`,
			surface.Pattern{Tier: surface.TierMachine, Prefix: "C:/Users/dev/AppData/Local/x/y.json"}, true},
		{"windows tilde", win, `~\.claude.json`,
			surface.Pattern{Tier: surface.TierMachine, Prefix: "C:/Users/dev/.claude.json"}, true},
		{"windows appdata unset", env("windows", `C:\Users\dev`, nil), `%APPDATA%\Code\User\mcp.json`, surface.Pattern{}, false},
		{"windows variable not allowed", win, `%PATH%\x`, surface.Pattern{}, false},
		{"windows variable on linux", env("linux", "/home/dev", nil), `%APPDATA%/x`, surface.Pattern{}, false},
		{"relative home", env("linux", "home/dev", nil), "~/.claude.json", surface.Pattern{}, false},
		{"empty home", env("linux", "", nil), "~/.claude.json", surface.Pattern{}, false},
		{"windows relative home", env("windows", `/Users/dev`, nil), `~\.claude.json`, surface.Pattern{}, false},
		{"other user", env("linux", "/home/dev", nil), "~root/.ssh/x", surface.Pattern{}, false},
		{"dot dot", env("linux", "/home/dev", nil), "~/../etc/passwd", surface.Pattern{}, false},
		{"dot dot project", env("linux", "/home/dev", nil), "**/../x", surface.Pattern{}, false},
		{"project", env("linux", "/home/dev", nil), "**/.claude/settings.local.json",
			surface.Pattern{Tier: surface.TierProject, Rest: []string{"**", ".claude", "settings.local.json"}}, true},
		{"project windows", win, "**/.claude/settings.local.json",
			surface.Pattern{Tier: surface.TierProject, Rest: []string{"**", ".claude", "settings.local.json"}}, true},
		{"neither tier", env("linux", "/home/dev", nil), ".claude/settings.json", surface.Pattern{}, false},
		{"absolute path is neither tier", env("linux", "/home/dev", nil), "/etc/x", surface.Pattern{}, false},
		{"empty", env("linux", "/home/dev", nil), "", surface.Pattern{}, false},
		{"project ends in **", env("linux", "/home/dev", nil), "**/**", surface.Pattern{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := surface.Resolve(tc.pattern, tc.env)
			if ok != tc.ok || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Resolve(%q) = %+v, %v; want %+v, %v", tc.pattern, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestMatchComponents(t *testing.T) {
	cases := []struct {
		pat, name string
		want      bool
		fold      bool
	}{
		{"**/.claude/settings.local.json", ".claude/settings.local.json", true, false},
		{"**/.claude/settings.local.json", "a/b/.claude/settings.local.json", true, false},
		{"**/.claude/settings.local.json", "a/.claude/other.json", false, false},
		{"**/.claude/settings.local.json", ".claude/x/settings.local.json", false, false},
		{"**/*.jsonl", "a.jsonl", true, false},
		{"**/*.jsonl", "a/b/c.jsonl", true, false},
		{"**/*.jsonl", "a/b/c.json", false, false},
		{"*/x", "a/b/x", false, false},
		{"**/**/x", "x", true, false},
		{"A/*.JSON", "a/b.json", true, true},
		{"A/*.JSON", "a/b.json", false, false},
		{"[", "a", false, false},
	}
	for _, tc := range cases {
		got := surface.MatchComponents(split(tc.pat), split(tc.name), tc.fold)
		if got != tc.want {
			t.Errorf("MatchComponents(%q, %q, fold=%v) = %v", tc.pat, tc.name, tc.fold, got)
		}
	}
}

func split(s string) []string {
	var out []string
	cur := ""
	for _, c := range s {
		if c == '/' {
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(c)
	}
	return append(out, cur)
}

func TestDisplayPath(t *testing.T) {
	cases := []struct {
		abs, home string
		windows   bool
		want      string
		ok        bool
	}{
		{"/Users/dev/.claude.json", "/Users/dev", false, "~/.claude.json", true},
		{"/Users/dev/a/b.json", "/Users/dev/", false, "~/a/b.json", true},
		{"/Users/developer/x", "/Users/dev", false, "", false},
		{"/Users/dev", "/Users/dev", false, "", false},
		{"/etc/x", "/Users/dev", false, "", false},
		{"C:/Users/dev/AppData/Roaming/x.json", `C:\Users\dev`, true, "~/AppData/Roaming/x.json", true},
		{"c:/users/dev/x.json", `C:\Users\dev`, true, "~/x.json", true},
		{"D:/other/x.json", `C:\Users\dev`, true, "", false},
	}
	for _, tc := range cases {
		got, ok := surface.DisplayPath(tc.abs, tc.home, tc.windows)
		if got != tc.want || ok != tc.ok {
			t.Errorf("DisplayPath(%q, %q) = %q, %v; want %q, %v", tc.abs, tc.home, got, ok, tc.want, tc.ok)
		}
	}
}

// TestResolveRegistrySurfaces resolves every path of every embedded surface for all
// three operating systems: each one is a machine or project pattern that resolves to an
// absolute path (or a **/ pattern), and a machine path stays under the home directory.
func TestResolveRegistrySurfaces(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	envs := map[string]surface.Env{
		"darwin":  env("darwin", "/Users/dev", nil),
		"linux":   env("linux", "/home/dev", nil),
		"windows": env("windows", `C:\Users\dev`, map[string]string{"APPDATA": `C:\Users\dev\AppData\Roaming`, "LOCALAPPDATA": `C:\Users\dev\AppData\Local`}),
	}
	home := map[string]string{"darwin": "/Users/dev", "linux": "/home/dev", "windows": "C:/Users/dev"}
	want := map[string]map[string]string{
		"cursor-settings": {
			"darwin":  "/Users/dev/Library/Application Support/Cursor/User/settings.json",
			"linux":   "/home/dev/.config/Cursor/User/settings.json",
			"windows": "C:/Users/dev/AppData/Roaming/Cursor/User/settings.json",
		},
		"shell-history-powershell": {
			"darwin":  "/Users/dev/.local/share/powershell/PSReadLine/ConsoleHost_history.txt",
			"linux":   "/home/dev/.local/share/powershell/PSReadLine/ConsoleHost_history.txt",
			"windows": "C:/Users/dev/AppData/Roaming/Microsoft/Windows/PowerShell/PSReadLine/ConsoleHost_history.txt",
		},
		"shell-history-zsh": {"darwin": "/Users/dev/.zsh_history", "linux": "/home/dev/.zsh_history", "windows": "C:/Users/dev/.zsh_history"},
		"codex-auth":        {"darwin": "/Users/dev/.codex/auth.json", "linux": "/home/dev/.codex/auth.json", "windows": "C:/Users/dev/.codex/auth.json"},
	}
	for _, s := range reg.Surfaces() {
		for goos, e := range envs {
			machine, project := 0, 0
			for _, raw := range s.Paths.For(goos) {
				p, ok := surface.Resolve(raw, e)
				if !ok {
					t.Errorf("%s %s: %q does not resolve", s.ID, goos, raw)
					continue
				}
				switch p.Tier {
				case surface.TierMachine:
					machine++
					if !strings.HasPrefix(p.Prefix, home[goos]+"/") {
						t.Errorf("%s %s: %q resolved to %q, outside home", s.ID, goos, raw, p.Prefix)
					}
					if exp, ok := want[s.ID][goos]; ok && machine == 1 && p.Prefix != exp {
						t.Errorf("%s %s: %q resolved to %q, want %q", s.ID, goos, raw, p.Prefix, exp)
					}
				case surface.TierProject:
					project++
				}
			}
			if machine+project == 0 {
				t.Errorf("%s %s: no usable path", s.ID, goos)
			}
		}
	}
}
