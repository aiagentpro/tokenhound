package agenthook

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	cmdA = "/usr/local/bin/tokenhound"
	cmdB = "/opt/th/tokenhound"
	args = " hook run --agent claude-code"
)

// populated is a Claude-Code-style settings file with the user's own hooks.
const populated = `{
  "env": {
    "OPENAI_BASE_URL": "https://example.invalid/v1?a=1&b=<2>",
    "RATIO": 1.50e10
  },
  "permissions": {
    "allow": [
      "Bash(ls:*)"
    ]
  },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "~/bin/audit.sh"
          }
        ]
      }
    ],
    "PostToolUse": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "say done"
          }
        ]
      }
    ]
  },
  "model": "opus"
}
`

func settingsAt(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), ".claude", "settings.json")
	if content != "" {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func kinds(res Result) []Kind {
	var out []Kind
	for _, c := range res.Changes {
		out = append(out, c.Kind)
	}
	return out
}

// preTool is the PreToolUse entry alone, for the tests of one entry's rules.
func preTool() []Entry { return ClaudeCodeEntries()[:1] }

func mustInstall(t *testing.T, p, command string) Result {
	t.Helper()
	res, err := Install(p, preTool(), command)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	return res
}

func TestOwns(t *testing.T) {
	e := ClaudeCodeEntries()[0]
	for cmd, want := range map[string]bool{
		cmdA + args:                           true,
		"npx tokenhound" + args:               true,
		"  \"/a b/tokenhound\"" + args + "  ": true,
		"hook run --agent claude-code":        false,
		" " + args:                            false,
		cmdA + " hook run --agent claude-code --event session-end": false,
		cmdA + " hook run --agent codex":                           false,
		"echo hi":                                                  false,
	} {
		if got := e.Owns(cmd); got != want {
			t.Errorf("Owns(%q) = %v, want %v", cmd, got, want)
		}
	}
}

func TestInstallMissingFile(t *testing.T) {
	p := settingsAt(t, "")
	res := mustInstall(t, p, cmdA)
	if !res.Created || !res.Wrote || kinds(res)[0] != Added {
		t.Fatalf("res %+v", res)
	}
	want := `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash|Write|Edit|MultiEdit|NotebookEdit|mcp__.*",
        "hooks": [
          {
            "type": "command",
            "command": "/usr/local/bin/tokenhound hook run --agent claude-code"
          }
        ]
      }
    ]
  }
}
`
	if got := read(t, p); got != want {
		t.Errorf("got\n%s", got)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(p)
		di, _ := os.Stat(filepath.Dir(p))
		if fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
			t.Errorf("modes %v %v", fi.Mode(), di.Mode())
		}
	}
	// Uninstall leaves an empty object: the containers TokenHound emptied go.
	if _, err := Uninstall(p, ClaudeCodeEntries()); err != nil {
		t.Fatal(err)
	}
	if got := read(t, p); got != "{}\n" {
		t.Errorf("after uninstall %q", got)
	}
}

func TestInstallEmptyFile(t *testing.T) {
	for _, in := range []string{"{}\n", "{}", "", " \n"} {
		p := settingsAt(t, "x")
		if err := os.WriteFile(p, []byte(in), 0o600); err != nil {
			t.Fatal(err)
		}
		res := mustInstall(t, p, cmdA)
		if res.Created || !res.Wrote || !strings.Contains(read(t, p), "\"command\": \""+cmdA+args+"\"") {
			t.Errorf("%q: %+v %q", in, res, read(t, p))
		}
	}
}

func TestInstallPopulatedRoundTrip(t *testing.T) {
	p := settingsAt(t, populated)
	res := mustInstall(t, p, cmdA)
	if res.Created || kinds(res)[0] != Added {
		t.Fatalf("res %+v", res)
	}
	got := read(t, p)
	wantTail := `      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "~/bin/audit.sh"
          }
        ]
      },
      {
        "matcher": "Bash|Write|Edit|MultiEdit|NotebookEdit|mcp__.*",
        "hooks": [
          {
            "type": "command",
            "command": "/usr/local/bin/tokenhound hook run --agent claude-code"
          }
        ]
      }
    ],
    "PostToolUse": [`
	if !strings.Contains(got, wantTail) || !strings.HasPrefix(got, populated[:strings.Index(populated, `"hooks"`)]) ||
		!strings.HasSuffix(got, "  \"model\": \"opus\"\n}\n") {
		t.Errorf("install output\n%s", got)
	}
	// Idempotent: no write, same bytes and mtime.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(p)
	res = mustInstall(t, p, cmdA)
	after, _ := os.Stat(p)
	if res.Wrote || kinds(res)[0] != Already || read(t, p) != got || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("reinstall %+v", res)
	}
	res, err := Uninstall(p, ClaudeCodeEntries())
	if err != nil || !res.Wrote || kinds(res)[0] != Removed {
		t.Fatalf("uninstall %+v %v", res, err)
	}
	if read(t, p) != populated {
		t.Errorf("uninstall did not restore the bytes\n%s", read(t, p))
	}
	res, err = Uninstall(p, ClaudeCodeEntries())
	if err != nil || res.Wrote || kinds(res)[0] != NotInstalled {
		t.Errorf("uninstall twice %+v %v", res, err)
	}
}

func TestRoundTripOtherLayouts(t *testing.T) {
	for name, in := range map[string]string{
		"tabs crlf no newline": "{\r\n\t\"hooks\": {\r\n\t\t\"PreToolUse\": [\r\n\t\t\t{\r\n\t\t\t\t\"hooks\": []\r\n\t\t\t}\r\n\t\t]\r\n\t},\r\n\t\"n\": 1e400\r\n}",
		"four spaces":          "{\n    \"x\": \"\\u00e9\\/\",\n    \"hooks\": {\n        \"Stop\": []\n    }\n}\n",
		"no hooks compact":     "{\"a\":[1,2]}",
	} {
		t.Run(name, func(t *testing.T) {
			p := settingsAt(t, in)
			mustInstall(t, p, cmdA)
			mid := read(t, p)
			if !strings.Contains(mid, args) {
				t.Fatalf("not installed: %q", mid)
			}
			if _, err := Uninstall(p, ClaudeCodeEntries()); err != nil {
				t.Fatal(err)
			}
			got := read(t, p)
			if name == "no hooks compact" {
				// A compact root is re-rendered in the default layout; the untouched
				// array keeps its bytes.
				if got != "{\n  \"a\": [1,2]\n}" {
					t.Errorf("got %q", got)
				}
				return
			}
			if got != in {
				t.Errorf("got %q\nwant %q", got, in)
			}
		})
	}
}

func TestInstallTabsCRLF(t *testing.T) {
	p := settingsAt(t, "{\r\n\t\"a\": 1\r\n}")
	mustInstall(t, p, cmdA)
	want := "{\r\n\t\"a\": 1,\r\n\t\"hooks\": {\r\n\t\t\"PreToolUse\": [\r\n\t\t\t{\r\n\t\t\t\t\"matcher\": \"Bash|Write|Edit|MultiEdit|NotebookEdit|mcp__.*\",\r\n" +
		"\t\t\t\t\"hooks\": [\r\n\t\t\t\t\t{\r\n\t\t\t\t\t\t\"type\": \"command\",\r\n\t\t\t\t\t\t\"command\": \"/usr/local/bin/tokenhound hook run --agent claude-code\"\r\n" +
		"\t\t\t\t\t}\r\n\t\t\t\t]\r\n\t\t\t}\r\n\t\t]\r\n\t}\r\n}"
	if got := read(t, p); got != want {
		t.Errorf("got %q", got)
	}
}

func TestInstallNoHTMLEscape(t *testing.T) {
	p := settingsAt(t, "")
	mustInstall(t, p, `"/a&b <c>/tokenhound"`)
	if got := read(t, p); !strings.Contains(got, `"command": "\"/a&b <c>/tokenhound\" hook run`) {
		t.Errorf("got %s", got)
	}
}

func TestStaleCommand(t *testing.T) {
	p := settingsAt(t, populated)
	mustInstall(t, p, cmdB)
	res := mustInstall(t, p, cmdA)
	if !res.Wrote || res.Changes[0].Kind != Updated || res.Changes[0].Field != FieldCommand {
		t.Fatalf("res %+v", res)
	}
	got := read(t, p)
	if strings.Contains(got, cmdB) || strings.Count(got, args) != 1 {
		t.Errorf("got\n%s", got)
	}
	// Same place as a fresh install, so uninstall still restores the bytes.
	if _, err := Uninstall(p, ClaudeCodeEntries()); err != nil || read(t, p) != populated {
		t.Errorf("uninstall %v\n%s", err, read(t, p))
	}
}

func TestStaleMatcher(t *testing.T) {
	own := `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "` + cmdA + args + `",
            "timeout": 30
          }
        ]
      }
    ]
  }
}
`
	p := settingsAt(t, own)
	res := mustInstall(t, p, cmdA)
	if res.Changes[0].Kind != Updated || res.Changes[0].Field != FieldMatcher {
		t.Fatalf("res %+v", res)
	}
	got := read(t, p)
	if !strings.Contains(got, `"matcher": "Bash|Write|Edit|MultiEdit|NotebookEdit|mcp__.*"`) || !strings.Contains(got, `"timeout": 30`) {
		t.Errorf("got\n%s", got)
	}

	// In a group shared with the user's hook, the user's matcher stays and TokenHound
	// moves to a group of its own.
	shared := `{"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "mine"}, {"type": "command", "command": "` + cmdA + args + `"}]}]}}`
	p = settingsAt(t, shared)
	res = mustInstall(t, p, cmdA)
	if res.Changes[0].Field != FieldMatcher {
		t.Fatalf("res %+v", res)
	}
	got = read(t, p)
	if !strings.Contains(got, `"matcher": "Bash",`) || !strings.Contains(got, `"command": "mine"`) || strings.Count(got, args) != 1 ||
		!strings.Contains(got, `"matcher": "Bash|Write`) {
		t.Errorf("got\n%s", got)
	}
}

func TestDuplicates(t *testing.T) {
	dup := `{"hooks": {"PreToolUse": [
  {"matcher": "Bash|Write|Edit|MultiEdit|NotebookEdit|mcp__.*", "hooks": [{"type": "command", "command": "` + cmdA + args + `"}]},
  {"matcher": "Bash", "hooks": [{"type": "command", "command": "mine"}, {"type": "command", "command": "` + cmdB + args + `"}]},
  {"hooks": [{"type": "command", "command": "npx tokenhound` + args + `"}]}
]}}`
	p := settingsAt(t, dup)
	res := mustInstall(t, p, cmdA)
	if res.Changes[0].Kind != Updated || res.Changes[0].Field != FieldDuplicate {
		t.Fatalf("res %+v", res)
	}
	got := read(t, p)
	if strings.Count(got, args) != 1 || !strings.Contains(got, `"command": "mine"`) || strings.Contains(got, "npx") {
		t.Errorf("got\n%s", got)
	}
	if res := mustInstall(t, p, cmdA); res.Wrote {
		t.Error("second install wrote")
	}
}

func TestSharedGroupUninstall(t *testing.T) {
	in := `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "mine"
          },
          {
            "type": "command",
            "command": "` + cmdA + args + `"
          }
        ]
      }
    ]
  }
}
`
	p := settingsAt(t, in)
	res, err := Uninstall(p, ClaudeCodeEntries())
	if err != nil || kinds(res)[0] != Removed {
		t.Fatalf("%+v %v", res, err)
	}
	want := `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "mine"
          }
        ]
      }
    ]
  }
}
`
	if got := read(t, p); got != want {
		t.Errorf("got\n%s", got)
	}
}

func TestAlreadyEmptyContainersKept(t *testing.T) {
	in := "{\n  \"hooks\": {\n    \"PostToolUse\": [],\n    \"PreToolUse\": [\n      {\n        \"hooks\": []\n      }\n    ]\n  }\n}\n"
	p := settingsAt(t, in)
	mustInstall(t, p, cmdA)
	if _, err := Uninstall(p, ClaudeCodeEntries()); err != nil {
		t.Fatal(err)
	}
	if got := read(t, p); got != in {
		t.Errorf("got %q", got)
	}
}

func TestForeignShapesSkipped(t *testing.T) {
	in := `{"hooks": {"PreToolUse": [1, "x", {"hooks": "nope"}, {"hooks": [2, {"command": 3}, {"type": "command"}]}]}}`
	p := settingsAt(t, in)
	res, err := Uninstall(p, ClaudeCodeEntries())
	if err != nil || res.Wrote || read(t, p) != in {
		t.Fatalf("%+v %v", res, err)
	}
	if res := mustInstall(t, p, cmdA); kinds(res)[0] != Added {
		t.Errorf("%+v", res)
	}
}

func TestMalformed(t *testing.T) {
	tests := []struct {
		name, in string
		want     MalformedError
	}{
		{"invalid json", "{\n  \"a\": 1,\n    x\n}", MalformedError{Line: 3, Col: 5}},
		{"top level array", "[]", MalformedError{Problem: "the top level is not an object"}},
		{"top level string", "\"x\"", MalformedError{Problem: "the top level is not an object"}},
		{"hooks not object", `{"hooks": []}`, MalformedError{Problem: "hooks is not an object"}},
		{"event not list", `{"hooks": {"PreToolUse": {}}}`, MalformedError{Problem: "hooks.PreToolUse is not a list"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := settingsAt(t, tt.in)
			for op, run := range map[string]func() error{
				"install":   func() error { _, err := Install(p, ClaudeCodeEntries(), cmdA); return err },
				"uninstall": func() error { _, err := Uninstall(p, ClaudeCodeEntries()); return err },
			} {
				err := run()
				var bad *MalformedError
				if !errors.As(err, &bad) || *bad != tt.want {
					t.Errorf("%s: %v, want %+v", op, err, tt.want)
				}
				if read(t, p) != tt.in {
					t.Errorf("%s changed the file", op)
				}
			}
		})
	}
}

func TestUninstallMissingFile(t *testing.T) {
	p := settingsAt(t, "")
	res, err := Uninstall(p, ClaudeCodeEntries())
	if err != nil || res.Wrote || kinds(res)[0] != NotInstalled {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Error("uninstall created the file")
	}
}

func TestSymlinkAndMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks and POSIX modes")
	}
	dir := t.TempDir()
	real := filepath.Join(dir, "dotfiles", "settings.json")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte(populated), 0o640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	mustInstall(t, link, cmdA)
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the symlink was replaced")
	}
	if fi, _ := os.Stat(real); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", fi.Mode())
	}
	if !strings.Contains(read(t, real), args) {
		t.Error("the link target was not written")
	}
	entries, _ := os.ReadDir(filepath.Dir(real))
	if len(entries) != 1 {
		t.Errorf("temp files left: %v", entries)
	}
	// A dangling link cannot be written.
	if err := os.Remove(real); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(link, ClaudeCodeEntries(), cmdA); !errors.Is(err, ErrWrite) {
		t.Errorf("dangling: %v", err)
	}
}

func TestWriteFailure(t *testing.T) {
	p := settingsAt(t, populated)
	failWrite = func() error { return ErrWrite }
	t.Cleanup(func() { failWrite = nil })
	if _, err := Install(p, ClaudeCodeEntries(), cmdA); !errors.Is(err, ErrWrite) {
		t.Errorf("install: %v", err)
	}
	if read(t, p) != populated {
		t.Error("file changed")
	}
	failWrite = nil
	mustInstall(t, p, cmdA)
	failWrite = func() error { return ErrWrite }
	if _, err := Uninstall(p, ClaudeCodeEntries()); !errors.Is(err, ErrWrite) {
		t.Errorf("uninstall: %v", err)
	}
}

func TestReadOnlyDir(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("POSIX permissions as a normal user")
	}
	p := settingsAt(t, populated)
	dir := filepath.Dir(p)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := Install(p, ClaudeCodeEntries(), cmdA); !errors.Is(err, ErrWrite) {
		t.Errorf("install: %v", err)
	}
	if read(t, p) != populated {
		t.Error("file changed")
	}
	// A new file in a directory that cannot be created.
	if _, err := Install(filepath.Join(dir, "sub", "settings.json"), ClaudeCodeEntries(), cmdA); !errors.Is(err, ErrWrite) {
		t.Errorf("mkdir: %v", err)
	}
	// An unreadable file.
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(p, ClaudeCodeEntries(), cmdA); !errors.Is(err, ErrRead) {
		t.Errorf("read: %v", err)
	}
}

func TestEntryWithoutMatcher(t *testing.T) {
	// The SessionEnd entry has no matcher: its group has no matcher key, and its
	// command is not mistaken for the PreToolUse one.
	entries := ClaudeCodeEntries()
	p := settingsAt(t, "")
	res, err := Install(p, entries, cmdA)
	if err != nil || len(res.Changes) != 2 || res.Changes[1].Kind != Added {
		t.Fatalf("%+v %v", res, err)
	}
	got := read(t, p)
	if strings.Count(got, `"matcher"`) != 1 || !strings.Contains(got, "\"SessionEnd\": [\n      {\n        \"hooks\": [") {
		t.Errorf("got\n%s", got)
	}
	if res, _ := Install(p, entries, cmdA); res.Wrote {
		t.Error("reinstall wrote")
	}
	// A stray matcher on the session-end group is removed.
	data := strings.Replace(got, "\"SessionEnd\": [\n      {\n", "\"SessionEnd\": [\n      {\n        \"matcher\": \"x\",\n", 1)
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	res, _ = Install(p, entries, cmdA)
	if res.Changes[1].Field != FieldMatcher || read(t, p) != got {
		t.Errorf("%+v\n%s", res, read(t, p))
	}
	res, _ = Uninstall(p, preTool())
	if !strings.Contains(read(t, p), "session-end") || strings.Contains(read(t, p), "PreToolUse") || len(res.Changes) != 1 {
		t.Errorf("uninstall of one entry\n%s", read(t, p))
	}
}

func TestInstallBothEntries(t *testing.T) {
	p := settingsAt(t, populated)
	res, err := Install(p, ClaudeCodeEntries(), cmdA)
	if err != nil || !res.Wrote || len(res.Changes) != 2 || res.Changes[0].Kind != Added || res.Changes[1].Kind != Added {
		t.Fatalf("%+v %v", res, err)
	}
	got := read(t, p)
	want := `    "SessionEnd": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/usr/local/bin/tokenhound hook run --agent claude-code --event session-end",
            "timeout": 10
          }
        ]
      }
    ]`
	if !strings.Contains(got, want) {
		t.Errorf("got\n%s", got)
	}
	lines := InstallLines(Target{File: "~/.claude/settings.json", Undo: "u"}, res)
	if len(lines) != 2 || lines[0] != "Updated ~/.claude/settings.json: added the PreToolUse hook that checks Bash, Write, Edit, "+
		"MultiEdit, NotebookEdit and MCP calls for AI keys; added the SessionEnd hook that scans Claude Code settings and this "+
		"session's transcript for new AI keys when a session ends." {
		t.Errorf("lines %q", lines)
	}
	res, err = Install(p, ClaudeCodeEntries(), cmdA)
	if err != nil || res.Wrote || len(InstallLines(Target{File: "f"}, res)) != 2 {
		t.Errorf("reinstall %+v %v", res, err)
	}
	res, err = Uninstall(p, ClaudeCodeEntries())
	if err != nil || read(t, p) != populated || len(UninstallLines(Target{File: "f"}, res)) != 2 {
		t.Errorf("uninstall %+v %v\n%s", res, err, read(t, p))
	}
	// Without the session scan only PreToolUse is added; an existing SessionEnd hook
	// is left as it is.
	only := WithoutEvent(ClaudeCodeEntries(), EventSessionEnd)
	if len(only) != 1 || only[0].Event != EventPreToolUse {
		t.Fatalf("WithoutEvent %+v", only)
	}
	custom := `{"hooks": {"SessionEnd": [{"hooks": [{"type": "command", "command": "` + cmdB + ` hook run --agent claude-code --event session-end", "timeout": 3}]}]}}`
	p = settingsAt(t, custom)
	if _, err := Install(p, only, cmdA); err != nil {
		t.Fatal(err)
	}
	if got := read(t, p); !strings.Contains(got, `"timeout": 3}`) || !strings.Contains(got, cmdB) {
		t.Errorf("SessionEnd touched\n%s", got)
	}
}

func TestSessionEndTimeout(t *testing.T) {
	end := ClaudeCodeEntries()[1:]
	for name, in := range map[string]string{
		"other":   `"timeout": 30`,
		"string":  `"timeout": "10"`,
		"missing": ``,
	} {
		t.Run(name, func(t *testing.T) {
			hook := `{"type": "command", "command": "` + cmdA + ` hook run --agent claude-code --event session-end"`
			if in != "" {
				hook += ", " + in
			}
			p := settingsAt(t, `{"hooks": {"SessionEnd": [{"hooks": [`+hook+`}]}]}}`)
			res, err := Install(p, end, cmdA)
			if err != nil || res.Changes[0].Kind != Updated || res.Changes[0].Field != FieldTimeout {
				t.Fatalf("%+v %v", res, err)
			}
			if got := read(t, p); !strings.Contains(got, `"timeout": 10`) || strings.Count(got, "timeout") != 1 {
				t.Errorf("got\n%s", got)
			}
			if l := InstallLines(Target{File: "f"}, res); l[0] != "Updated f: updated the SessionEnd hook timeout." {
				t.Errorf("lines %q", l)
			}
			if res, _ := Install(p, end, cmdA); res.Wrote {
				t.Error("second install wrote")
			}
		})
	}
	// The same timeout as a float is equal.
	p := settingsAt(t, `{"hooks": {"SessionEnd": [{"hooks": [{"type": "command", "command": "`+cmdA+` hook run --agent claude-code --event session-end", "timeout": 10.0}]}]}}`)
	if res, err := Install(p, end, cmdA); err != nil || res.Wrote {
		t.Errorf("10.0: %+v %v", res, err)
	}
}

func TestOwnsDistinct(t *testing.T) {
	pre, end := ClaudeCodeEntries()[0], ClaudeCodeEntries()[1]
	if pre.Owns(cmdA+" "+end.Args) || end.Owns(cmdA+" "+pre.Args) || !end.Owns(cmdA+" "+end.Args) {
		t.Error("PreToolUse and SessionEnd commands are not distinct")
	}
}
