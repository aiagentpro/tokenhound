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
	page := "The hook blocks keys.\n\nThe hook blocks live and high-confidence keys.\n\nIt does not prevent pasted keys.\n\n```\nblocks all keys\n```\n"
	errs := HookClaims("f.md", page, nil)
	if len(errs) != 2 || !strings.HasPrefix(errs[0], "f.md:1: ") || !strings.HasPrefix(errs[1], "f.md:8: ") {
		t.Fatalf("errs %v", errs)
	}
	if errs := HookClaims("f.md", page, func(line int) bool { return line == 1 || line == 8 }); len(errs) != 0 {
		t.Fatalf("skipped lines flagged: %v", errs)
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
