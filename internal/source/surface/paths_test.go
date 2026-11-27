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
	moved := env("linux", "/home/dev", map[string]string{"CLAUDE_CONFIG_DIR": "/x/claude"})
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
		{"config dir moves settings", moved, "~/.claude/settings.json",
			surface.Pattern{Tier: surface.TierMachine, Prefix: "/x/claude/settings.json", Base: "/x/claude", Label: "$CLAUDE_CONFIG_DIR"}, true},
		{"config dir moves .claude.json into it", moved, "~/.claude.json",
			surface.Pattern{Tier: surface.TierMachine, Prefix: "/x/claude/.claude.json", Base: "/x/claude", Label: "$CLAUDE_CONFIG_DIR"}, true},
		{"config dir moves transcripts", moved, "~/.claude/projects/**/*.jsonl",
			surface.Pattern{Tier: surface.TierMachine, Prefix: "/x/claude/projects", Rest: []string{"**", "*.jsonl"}, Base: "/x/claude", Label: "$CLAUDE_CONFIG_DIR"}, true},
		{"config dir leaves other agents", moved, "~/.codex/auth.json",
			surface.Pattern{Tier: surface.TierMachine, Prefix: "/home/dev/.codex/auth.json"}, true},
		{"config dir leaves a lookalike", moved, "~/.claudex/settings.json",
			surface.Pattern{Tier: surface.TierMachine, Prefix: "/home/dev/.claudex/settings.json"}, true},
		{"config dir leaves project files", moved, "**/.claude/settings.local.json",
			surface.Pattern{Tier: surface.TierProject, Rest: []string{"**", ".claude", "settings.local.json"}}, true},
		{"relative config dir is ignored", env("linux", "/home/dev", map[string]string{"CLAUDE_CONFIG_DIR": "x/claude"}), "~/.claude.json",
			surface.Pattern{Tier: surface.TierMachine, Prefix: "/home/dev/.claude.json"}, true},
		{"config dir with dot dot is cleaned", env("linux", "/home/dev", map[string]string{"CLAUDE_CONFIG_DIR": "/x/y/../claude"}), "~/.claude.json",
			surface.Pattern{Tier: surface.TierMachine, Prefix: "/x/claude/.claude.json", Base: "/x/claude", Label: "$CLAUDE_CONFIG_DIR"}, true},
		{"config dir trailing slash", env("linux", "/home/dev", map[string]string{"CLAUDE_CONFIG_DIR": "/x/claude/"}), "~/.claude/settings.json",
			surface.Pattern{Tier: surface.TierMachine, Prefix: "/x/claude/settings.json", Base: "/x/claude", Label: "$CLAUDE_CONFIG_DIR"}, true},
		{"windows config dir", env("windows", `C:\Users\dev`, map[string]string{"CLAUDE_CONFIG_DIR": `D:\cfg\claude`}), `%USERPROFILE%\.claude\settings.json`,
			surface.Pattern{Tier: surface.TierMachine, Prefix: "D:/cfg/claude/settings.json", Base: "D:/cfg/claude", Label: "$CLAUDE_CONFIG_DIR"}, true},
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
		"claude-desktop": {
			"darwin":  "/Users/dev/Library/Application Support/Claude/claude_desktop_config.json",
			"linux":   "/home/dev/.config/Claude/claude_desktop_config.json",
			"windows": "C:/Users/dev/AppData/Roaming/Claude/claude_desktop_config.json",
		},
		"vscode-mcp": {
			"darwin":  "/Users/dev/Library/Application Support/Code/User/mcp.json",
			"linux":   "/home/dev/.config/Code/User/mcp.json",
			"windows": "C:/Users/dev/AppData/Roaming/Code/User/mcp.json",
		},
		"gemini-cli":     {"darwin": "/Users/dev/.gemini/settings.json", "linux": "/home/dev/.gemini/settings.json", "windows": "C:/Users/dev/.gemini/settings.json"},
		"gemini-cli-env": {"darwin": "/Users/dev/.gemini/.env", "linux": "/home/dev/.gemini/.env", "windows": "C:/Users/dev/.gemini/.env"},
		"windsurf": {
			"darwin":  "/Users/dev/.codeium/windsurf/mcp_config.json",
			"linux":   "/home/dev/.codeium/windsurf/mcp_config.json",
			"windows": "C:/Users/dev/.codeium/windsurf/mcp_config.json",
		},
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

// TestResolveJupyterGlobs: the file globs of the Jupyter entries resolve per OS to a
// literal directory plus one file pattern, and the project patterns match checkpoints
// and config files at any depth, including hidden directories.
func TestResolveJupyterGlobs(t *testing.T) {
	for goos, c := range map[string]struct {
		env    surface.Env
		raw    string
		prefix string
	}{
		"darwin":  {env("darwin", "/Users/dev", nil), "~/.jupyter/*.json", "/Users/dev/.jupyter"},
		"linux":   {env("linux", "/home/dev", nil), "~/.jupyter/*.json", "/home/dev/.jupyter"},
		"windows": {env("windows", `C:\Users\dev`, nil), `%USERPROFILE%\.jupyter\*.json`, "C:/Users/dev/.jupyter"},
	} {
		p, ok := surface.Resolve(c.raw, c.env)
		if !ok || p.Tier != surface.TierMachine || p.Prefix != c.prefix || !reflect.DeepEqual(p.Rest, []string{"*.json"}) {
			t.Errorf("%s: Resolve(%q) = %+v, %v", goos, c.raw, p, ok)
		}
		if !surface.MatchComponents(p.Rest, []string{"jupyter_server_config.json"}, goos == "windows") ||
			surface.MatchComponents(p.Rest, []string{"notes.txt"}, goos == "windows") ||
			surface.MatchComponents(p.Rest, []string{"sub", "x.json"}, goos == "windows") {
			t.Errorf("%s: *.json matches wrongly", goos)
		}
	}
	p, ok := surface.Resolve("**/.ipynb_checkpoints/*.ipynb", env("linux", "/home/dev", nil))
	if !ok || p.Tier != surface.TierProject {
		t.Fatalf("project pattern = %+v, %v", p, ok)
	}
	for name, want := range map[string]bool{
		".ipynb_checkpoints/a-checkpoint.ipynb":          true,
		"proj/sub/.ipynb_checkpoints/a-checkpoint.ipynb": true,
		"proj/a-checkpoint.ipynb":                        false,
		".ipynb_checkpoints/sub/a.ipynb":                 false,
		".ipynb_checkpoints/a.json":                      false,
	} {
		if got := surface.MatchComponents(p.Rest, strings.Split(name, "/"), false); got != want {
			t.Errorf("MatchComponents(%q) = %v, want %v", name, got, want)
		}
	}
}
