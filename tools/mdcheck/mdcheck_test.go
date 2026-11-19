package mdcheck

import (
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

func TestUnitsSplitsListsTablesAndFences(t *testing.T) {
	page := "# T\n\nPara one\ncontinues.\n\n1. first\n2. second\n- bullet\n| a | b |\n\n```\nfenced line\n```\n"
	var got []string
	for _, u := range Units(page) {
		got = append(got, u.Text)
	}
	want := []string{"Para one continues.", "1. first", "2. second", "- bullet", "| a | b |", "fenced line"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("units %q, want %q", got, want)
	}
}

func TestHookClaims(t *testing.T) {
	page := "The hook blocks keys.\n\nThe Claude Code hook blocks live and high-confidence keys.\n\nIt does not prevent pasted keys.\n\n```\nblocks all keys\n```\n"
	errs := HookClaims("f.md", page, nil)
	if len(errs) != 2 || !strings.HasPrefix(errs[0], "f.md:1: ") || !strings.HasPrefix(errs[1], "f.md:8: ") {
		t.Fatalf("errs %v", errs)
	}
	if errs := HookClaims("f.md", page, func(line int) bool { return line == 1 || line == 8 }); len(errs) != 0 {
		t.Fatalf("skipped lines flagged: %v", errs)
	}
}

// TestHookClaimsAllowlist: a blocking claim must say the policy wording and name
// the Claude Code hook; git hooks, the Action, CI, hook managers and generic
// "hooks" fail on fail_on and may not block or prevent (Story 4.24).
func TestHookClaimsAllowlist(t *testing.T) {
	for text, want := range map[string]string{
		// Overclaims.
		"Hooks block live and high-confidence keys before Claude Code writes or runs them or git commits them.": "gives git hooks",
		"Hooks block live and high-confidence keys before they are written, run or committed.":                  "gives git hooks",
		"Hooks block live and high-confidence keys before they are written or run.":                             "gives generic hooks",
		"The GitHub Action blocks live and high-confidence keys in pull requests.":                              "gives git hooks",
		"The Action blocks live and high-confidence keys in PRs.":                                               "gives git hooks",
		"It blocks live and high-confidence keys in PRs.":                                                       "gives git hooks",
		"The husky hook blocks live and high-confidence keys.":                                                  "gives git hooks",
		"lefthook blocks live and high-confidence keys.":                                                        "gives git hooks",
		"It blocks live and high-confidence keys.":                                                              "without naming the Claude Code hook",
		"The pre-commit hook runs on every commit. It blocks live and high-confidence keys.":                    "gives git hooks",
		"The Claude Code hook blocks live and high-confidence keys; git hooks block every key.":                 "say fail or fails",
		"The Claude Code hook blocks live and high-confidence keys, and the Action blocks live keys.":           "say fail or fails",
		"Git hooks prevent leaks of live keys.":                                                                 "say fail or fails",
		"| New leaks | Hooks block live and high-confidence keys before they are written | x |":                 "gives generic hooks",
		// Allowed.
		"The Claude Code hook blocks live and high-confidence keys before they are written or run.":                                             "",
		"The Claude Code hook blocks live and high-confidence keys; git hooks fail on live keys by default.":                                    "",
		"The Claude Code hook is installed. It blocks live and high-confidence keys.":                                                           "",
		"The Claude Code hook blocks live and high-confidence keys, and keeps a blocked command out of the allowlist.":                          "",
		"The Claude Code hook blocks live and high-confidence keys before the action runs.":                                                     "",
		"The Claude Code hook blocks live and high-confidence keys (`tokenhound hook install --pre-commit` is separate).":                       "",
		"| Blocks live and high-confidence keys in agent tool calls before they run | Claude Code hook | Not built in |":                        "",
		"| New leaks | The Claude Code hook blocks live and high-confidence keys before they are written or run; git hooks fail commits. | x |": "",
		"Git hooks do not block anything; they fail.":                                                                                           "",
	} {
		errs := strings.Join(HookClaims("f.md", text+"\n", nil), "\n")
		switch {
		case want == "" && errs != "":
			t.Errorf("%q flagged: %s", text, errs)
		case want != "" && !strings.Contains(errs, want):
			t.Errorf("%q: want %q in %q", text, want, errs)
		}
	}
}

func TestLeaks(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	key, err := keygen.Key(reg, "anthropic.api-key", 3)
	if err != nil {
		t.Fatal(err)
	}
	errs := Leaks(map[string][]byte{"b.md": []byte("ok sk-ant...H-AA (108)\n"), "a.md": []byte("x\n" + key + "\n")})
	if len(errs) != 1 || !strings.HasPrefix(errs[0], "a.md:2: key-shaped string (anthropic.api-key)") || strings.Contains(errs[0], key) {
		t.Fatalf("errs %v", errs)
	}
}
