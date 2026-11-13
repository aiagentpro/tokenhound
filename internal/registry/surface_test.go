package registry

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	regdata "github.com/aiagentpro/tokenhound/registry"
)

const surfaceOK = `id: foo-agent
name: Foo Agent
paths:
  macos: ["~/.foo/settings.json"]
  linux: ["~/.foo/settings.json", "**/.foo/local.json"]
  windows: ['%USERPROFILE%\.foo\settings.json']
parse: json
fields:
  - "env.*"
  - "permissions.allow[]"
  - "message.content.**"
docs_url: https://foo.example.com/docs
note: A note.
tested_version: "1.0"
`

func surfaceFS(t *testing.T, files map[string]string) fstest.MapFS {
	t.Helper()
	m := baseFS(t, nil)
	data, err := fs.ReadFile(regdata.FS, surfaceSchemaFile)
	if err != nil {
		t.Fatal(err)
	}
	m[surfaceSchemaFile] = &fstest.MapFile{Data: data}
	m[surfaceDir] = &fstest.MapFile{Mode: fs.ModeDir}
	for name, c := range files {
		m[name] = &fstest.MapFile{Data: []byte(c)}
	}
	return m
}

func TestSurfaceLoadsAndAccessors(t *testing.T) {
	r, warns, err := Load(surfaceFS(t, map[string]string{"surfaces/foo-agent.yaml": surfaceOK}))
	if err != nil || len(warns) != 0 {
		t.Fatalf("err = %v, warnings = %v", err, warns)
	}
	s, ok := r.Surface("foo-agent")
	if !ok || s.Name != "Foo Agent" || s.Parse != ParseJSON || len(s.Fields) != 3 || s.TestedVersion != "1.0" ||
		s.Source != "registry/surfaces/foo-agent.yaml" {
		t.Fatalf("surface = %+v ok=%v", s, ok)
	}
	if got := s.Paths.For("windows"); len(got) != 1 || got[0] != `%USERPROFILE%\.foo\settings.json` {
		t.Errorf("windows paths = %v", got)
	}
	if got := s.Paths.For("darwin"); len(got) != 1 || len(s.Paths.For("linux")) != 2 || len(s.Paths.For("plan9")) != 2 {
		t.Errorf("darwin = %v", got)
	}
	// Returned values are copies.
	s.Fields[0] = "mutated"
	s.Paths.Linux[0] = "mutated"
	again, _ := r.Surface("foo-agent")
	if again.Fields[0] != "env.*" || again.Paths.Linux[0] != "~/.foo/settings.json" {
		t.Error("Surface returns shared storage")
	}
	if all := r.Surfaces(); len(all) != 1 || all[0].ID != "foo-agent" {
		t.Errorf("Surfaces = %+v", all)
	}
	if _, ok := r.Surface("nope"); ok {
		t.Error("unknown surface found")
	}
}

func TestSurfaceValidationErrors(t *testing.T) {
	bad := func(edit func(string) string) string { return edit(surfaceOK) }
	cases := []struct {
		name, file, want string
	}{
		{"missing docs_url", bad(func(s string) string { return strings.Replace(s, "docs_url: https://foo.example.com/docs\n", "", 1) }),
			"registry/surfaces/foo-agent.yaml:1: docs_url: required field is missing"},
		{"missing paths key", bad(func(s string) string { return strings.Replace(s, "  macos: [\"~/.foo/settings.json\"]\n", "", 1) }),
			"registry/surfaces/foo-agent.yaml:3: paths.macos: required field is missing"},
		{"empty path list", bad(func(s string) string { return strings.Replace(s, `macos: ["~/.foo/settings.json"]`, "macos: []", 1) }),
			"registry/surfaces/foo-agent.yaml:4: paths.macos:"},
		{"bad selector", bad(func(s string) string { return strings.Replace(s, `"env.*"`, `"env..*"`, 1) }),
			"registry/surfaces/foo-agent.yaml:9: fields[0]:"},
		{"** in the middle", bad(func(s string) string { return strings.Replace(s, `"message.content.**"`, `"a.**.b"`, 1) }),
			"registry/surfaces/foo-agent.yaml:11: fields[2]:"},
		{"parse is not a string", bad(func(s string) string { return strings.Replace(s, "parse: json", "parse: 5", 1) }),
			"registry/surfaces/foo-agent.yaml:7: parse:"},
		{"extra key", surfaceOK + "extra: 1\n", "registry/surfaces/foo-agent.yaml:"},
		{"http docs_url", bad(func(s string) string { return strings.Replace(s, "https://foo", "http://foo", 1) }),
			"registry/surfaces/foo-agent.yaml:12: docs_url:"},
		{"id not the file name", bad(func(s string) string { return strings.Replace(s, "id: foo-agent", "id: other", 1) }),
			`registry/surfaces/foo-agent.yaml:1: id: id "other" must equal the file name "foo-agent"`},
		{"id not kebab", bad(func(s string) string { return strings.Replace(s, "id: foo-agent", "id: Foo_Agent", 1) }),
			"registry/surfaces/foo-agent.yaml:1: id:"},
		{"no fields for json", bad(func(s string) string {
			a := strings.Index(s, "fields:")
			b := strings.Index(s, "docs_url")
			return s[:a] + "fields: []\n" + s[b:]
		}), `registry/surfaces/foo-agent.yaml:8: fields: fields must name at least one selector for parse "json"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := Load(surfaceFS(t, map[string]string{"surfaces/foo-agent.yaml": tc.file}))
			var le *LoadError
			if !errors.As(err, &le) {
				t.Fatalf("err = %v, want a LoadError", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error:\n%s\nwant it to contain:\n%s", err, tc.want)
			}
		})
	}
}

func TestSurfaceSchemaAcceptsEveryParseFormat(t *testing.T) {
	for _, f := range ParseFormats() {
		file := strings.Replace(surfaceOK, "parse: json", "parse: "+f, 1)
		if _, _, err := Load(surfaceFS(t, map[string]string{"surfaces/foo-agent.yaml": file})); err != nil {
			t.Errorf("parse %s: %v", f, err)
		}
	}
	want := []string{"dotenv", "ini", "ipynb", "json", "jsonc", "jsonl", "shell-history", "toml", "yaml"}
	if got := ParseFormats(); !slices.Equal(got, want) {
		t.Errorf("ParseFormats = %v, want %v", got, want)
	}
}

func TestSurfaceUnknownParseFormatIsSkippedWithWarning(t *testing.T) {
	bad := strings.Replace(surfaceOK, "parse: json", "parse: xml", 1)
	r, warns, err := Load(surfaceFS(t, map[string]string{
		"surfaces/foo-agent.yaml": bad,
		"surfaces/bar-agent.yaml": strings.Replace(surfaceOK, "id: foo-agent", "id: bar-agent", 1),
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := Warning{Code: CodeEntrySkipped, Location: "registry/surfaces/foo-agent.yaml", DetailCode: DetailUnknownParseFormat}
	if len(warns) != 1 || warns[0] != want {
		t.Errorf("warnings = %+v, want %+v", warns, want)
	}
	if _, ok := r.Surface("foo-agent"); ok {
		t.Error("the skipped surface loaded")
	}
	if _, ok := r.Surface("bar-agent"); !ok {
		t.Error("the other surface did not load")
	}
}

func TestSurfaceDuplicateAndTemplateFiles(t *testing.T) {
	_, _, err := Load(surfaceFS(t, map[string]string{
		"surfaces/foo-agent.yaml": surfaceOK,
		"surfaces/foo-agent.yml":  surfaceOK,
		"surfaces/_template.yaml": "not: valid",
		"surfaces/.hidden.yaml":   "not: valid",
		"surfaces/readme.txt":     "x",
	}))
	if err == nil || !strings.Contains(err.Error(), `duplicate surface id "foo-agent"`) {
		t.Errorf("err = %v, want a duplicate id error", err)
	}
	if strings.Contains(err.Error(), "_template") || strings.Contains(err.Error(), ".hidden") {
		t.Errorf("ignored files were loaded: %v", err)
	}
}

func TestLoadWithoutSurfacesDirectory(t *testing.T) {
	r, _, err := Load(baseFS(t, nil))
	if err != nil || len(r.Surfaces()) != 0 {
		t.Errorf("err = %v, surfaces = %v", err, r.Surfaces())
	}
}

func TestEmbeddedSurfaces(t *testing.T) {
	r, warns, err := Default()
	if err != nil || len(warns) != 0 {
		t.Fatalf("err = %v, warnings = %v", err, warns)
	}
	var ids []string
	for _, s := range r.Surfaces() {
		ids = append(ids, s.ID)
		if s.TestedVersion == "" || s.Name == "" {
			t.Errorf("%s: name %q tested_version %q", s.ID, s.Name, s.TestedVersion)
		}
	}
	want := []string{"claude-code", "claude-code-transcripts", "claude-desktop", "codex", "codex-auth", "codex-transcripts", "cursor",
		"cursor-settings", "dotenv", "gemini-cli", "gemini-cli-env", "jupyter", "jupyter-config", "npmrc", "shell-history-bash",
		"shell-history-fish", "shell-history-powershell", "shell-history-zsh", "vscode-mcp", "windsurf"}
	if !slices.Equal(ids, want) {
		t.Errorf("surface ids = %v", ids)
	}
	for _, s := range r.Surfaces() {
		if !strings.HasPrefix(s.DocsURL, "https://") || s.TestedVersion == "" || len(s.Fields) == 0 {
			t.Errorf("%s: docs_url %q tested_version %q fields %v", s.ID, s.DocsURL, s.TestedVersion, s.Fields)
		}
	}
	parseOf := map[string]string{
		"codex": ParseTOML, "codex-auth": ParseJSON, "codex-transcripts": ParseJSONL, "cursor": ParseJSON, "cursor-settings": ParseJSONC,
		"dotenv": ParseDotenv, "npmrc": ParseINI, "shell-history-bash": ParseShellHistory, "shell-history-fish": ParseShellHistory,
		"shell-history-powershell": ParseShellHistory, "shell-history-zsh": ParseShellHistory,
		"claude-desktop": ParseJSON, "vscode-mcp": ParseJSONC, "gemini-cli": ParseJSONC, "gemini-cli-env": ParseDotenv,
		"windsurf": ParseJSON, "jupyter": ParseIPYNB, "jupyter-config": ParseJSON,
	}
	for id, parse := range parseOf {
		if s, ok := r.Surface(id); !ok || s.Parse != parse {
			t.Errorf("%s parse = %q, want %q", id, s.Parse, parse)
		}
	}
	fieldsOf := map[string][]string{
		"codex":             {"mcp_servers.*.env.*", "mcp_servers.*.args[]", "mcp_servers.*.http_headers.*", "mcp_servers.*.bearer_token"},
		"codex-auth":        {"OPENAI_API_KEY", "tokens.**"},
		"codex-transcripts": {"payload.**"},
		"cursor":            {"mcpServers.*.env.*", "mcpServers.*.headers.*", "mcpServers.*.args[]"},
		"cursor-settings":   {"**"},
		"dotenv":            {"*"},
		"npmrc":             {"*", "*.*"},
		"claude-desktop":    {"mcpServers.*.env.*", "mcpServers.*.headers.*", "mcpServers.*.args[]"},
		"gemini-cli":        {"mcpServers.*.env.*", "mcpServers.*.headers.*", "mcpServers.*.args[]"},
		"gemini-cli-env":    {"*"},
		"windsurf":          {"mcpServers.*.env.*", "mcpServers.*.headers.*", "mcpServers.*.args[]"},
		"jupyter":           {"source[]", "outputs[]"},
		"jupyter-config":    {"**"},
		"vscode-mcp": {"servers.*.env.*", "servers.*.headers.*", "servers.*.args[]",
			"mcp.servers.*.env.*", "mcp.servers.*.headers.*", "mcp.servers.*.args[]"},
	}
	for id, fields := range fieldsOf {
		if s, _ := r.Surface(id); !slices.Equal(s.Fields, fields) {
			t.Errorf("%s fields = %v, want %v", id, s.Fields, fields)
		}
	}
	// Per-OS paths named by the entries.
	paths := func(id, goos string) []string { s, _ := r.Surface(id); return s.Paths.For(goos) }
	check := func(id, goos string, want ...string) {
		t.Helper()
		if got := paths(id, goos); !slices.Equal(got, want) {
			t.Errorf("%s %s paths = %v, want %v", id, goos, got, want)
		}
	}
	check("cursor-settings", "darwin", "~/Library/Application Support/Cursor/User/settings.json")
	check("cursor-settings", "linux", "~/.config/Cursor/User/settings.json")
	check("cursor-settings", "windows", `%APPDATA%\Cursor\User\settings.json`)
	check("shell-history-powershell", "windows", `%APPDATA%\Microsoft\Windows\PowerShell\PSReadLine\ConsoleHost_history.txt`)
	check("shell-history-powershell", "linux", "~/.local/share/powershell/PSReadLine/ConsoleHost_history.txt")
	check("shell-history-zsh", "darwin", "~/.zsh_history", "~/.zhistory")
	check("shell-history-zsh", "windows", `%USERPROFILE%\.zsh_history`, `%USERPROFILE%\.zhistory`)
	check("shell-history-bash", "windows", `%USERPROFILE%\.bash_history`)
	check("shell-history-fish", "linux", "~/.local/share/fish/fish_history")
	check("codex", "windows", `%USERPROFILE%\.codex\config.toml`)
	check("dotenv", "windows", "**/.env", "**/.env.*")
	check("claude-desktop", "darwin", "~/Library/Application Support/Claude/claude_desktop_config.json")
	check("claude-desktop", "linux", "~/.config/Claude/claude_desktop_config.json")
	check("claude-desktop", "windows", `%APPDATA%\Claude\claude_desktop_config.json`)
	check("vscode-mcp", "darwin", "~/Library/Application Support/Code/User/mcp.json", "~/Library/Application Support/Code/User/settings.json",
		"**/.vscode/mcp.json", "**/.vscode/settings.json")
	check("vscode-mcp", "linux", "~/.config/Code/User/mcp.json", "~/.config/Code/User/settings.json", "**/.vscode/mcp.json", "**/.vscode/settings.json")
	check("vscode-mcp", "windows", `%APPDATA%\Code\User\mcp.json`, `%APPDATA%\Code\User\settings.json`, "**/.vscode/mcp.json", "**/.vscode/settings.json")
	check("gemini-cli", "windows", `%USERPROFILE%\.gemini\settings.json`, "**/.gemini/settings.json")
	check("gemini-cli-env", "linux", "~/.gemini/.env", "**/.gemini/.env")
	check("gemini-cli-env", "windows", `%USERPROFILE%\.gemini\.env`, "**/.gemini/.env")
	check("windsurf", "windows", `%USERPROFILE%\.codeium\windsurf\mcp_config.json`)
	check("windsurf", "macos", "~/.codeium/windsurf/mcp_config.json")
	check("jupyter", "windows", "**/.ipynb_checkpoints/*.ipynb")
	check("jupyter-config", "linux", "~/.jupyter/*.json", "**/.jupyter/*.json")
	check("jupyter-config", "windows", `%USERPROFILE%\.jupyter\*.json`, "**/.jupyter/*.json")
	cc, _ := r.Surface("claude-code")
	tr, _ := r.Surface("claude-code-transcripts")
	if cc.Name != "Claude Code" || tr.Name != "Claude Code" || cc.Parse != ParseJSON || tr.Parse != ParseJSONL {
		t.Errorf("claude-code = %+v, transcripts = %+v", cc, tr)
	}
	for _, want := range []string{"permissions.allow[]", "env.*", "apiKeyHelper", "mcpServers.*.env.*", "projects.*.mcpServers.*.args[]"} {
		if !slices.Contains(cc.Fields, want) {
			t.Errorf("claude-code lacks field %s", want)
		}
	}
	for _, goos := range []string{"darwin", "linux", "windows"} {
		if len(cc.Paths.For(goos)) != 4 || len(tr.Paths.For(goos)) != 1 {
			t.Errorf("%s paths: %v / %v", goos, cc.Paths.For(goos), tr.Paths.For(goos))
		}
	}
}
