package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

var cliDay0 = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func cliKey(t *testing.T, id string, seed uint64) string {
	t.Helper()
	k, err := keygen.Key(embeddedRegistry(t), id, seed)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestScanHistoryEndToEnd(t *testing.T) {
	const msgMarker, diffMarker = "CLIMSGMARK-31", "CLIDIFFMARK-77"
	key := cliKey(t, "openai", 3)
	repo := gitxtest.New(t)
	repo.Write("app.env", "# "+diffMarker+"\nK="+key+"\n")
	first := repo.Commit("add "+msgMarker, "Ann Lee", cliDay0)
	repo.Write("app.env", "# "+diffMarker+"\n")
	repo.Commit("remove "+msgMarker, "Bob Ray", cliDay0.Add(time.Hour))

	r := runWith(t, scanDeps(t), "scan", repo.Dir, "--history", "--no-verify", "--format", "json", "--include-test-keys")
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	rep := decodeReport(t, r.stdout)
	if len(rep.Findings) != 1 {
		t.Fatalf("findings = %d", len(rep.Findings))
	}
	f := rep.Findings[0]
	if len(f.Locations) != 1 || f.Locations[0].Kind != "commit" || f.Locations[0].Commit != first || f.Locations[0].Line != 2 ||
		f.Locations[0].Author != "Ann Lee" {
		t.Errorf("locations = %+v", f.Locations)
	}
	if f.FirstSeen == nil || f.FirstSeen.Commit != first || f.AgeDays == nil {
		t.Errorf("first_seen = %+v age_days = %v", f.FirstSeen, f.AgeDays)
	}
	for _, leak := range []string{msgMarker, diffMarker, "example.invalid", key} {
		if strings.Contains(r.stdout, leak) || strings.Contains(r.stderr, leak) {
			t.Errorf("output contains %q", leak)
		}
	}
	// Without --history the removed key is not found.
	r = runWith(t, scanDeps(t), "scan", repo.Dir, "--no-verify", "--format", "json", "--include-test-keys")
	if rep := decodeReport(t, r.stdout); len(rep.Findings) != 0 {
		t.Errorf("a plain scan found the deleted key: %+v", rep.Findings)
	}
}

func TestScanSinceAndStaged(t *testing.T) {
	oldKey, newKey, stagedKey := cliKey(t, "openai", 4), cliKey(t, "anthropic", 5), cliKey(t, "groq", 6)
	repo := gitxtest.New(t)
	repo.Write("old.env", "K="+oldKey+"\n")
	base := repo.Commit("old", "A", cliDay0)
	repo.Write("old.env", "gone\n")
	repo.Write("new.env", "K="+newKey+"\n")
	repo.Commit("new", "B", cliDay0.Add(time.Hour))
	repo.Write("new.env", "gone\n")
	repo.Commit("clean", "B", cliDay0.Add(2*time.Hour))
	repo.Write("staged.env", "K="+stagedKey+"\n")
	repo.Stage("staged.env")
	repo.Write("staged.env", "gone\n")

	r := runWith(t, scanDeps(t), "scan", repo.Dir, "--since", base, "--staged", "--no-verify", "--format", "json", "--include-test-keys")
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	kinds := map[string]string{}
	for _, f := range decodeReport(t, r.stdout).Findings {
		for _, l := range f.Locations {
			kinds[l.Path] = string(l.Kind)
		}
	}
	if len(kinds) != 2 || kinds["new.env"] != "commit" || kinds["staged.env"] != "staged" {
		t.Errorf("locations by path = %v (old.env is before --since and must be absent)", kinds)
	}
}

func TestScanGitFlagErrors(t *testing.T) {
	repo := gitxtest.New(t)
	repo.Write("a", "1\n")
	repo.Commit("one", "A", cliDay0)
	plain := t.TempDir()
	d := scanDeps(t)
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"scan", repo.Dir, "--since", "-x"}, "Error: invalid --since ref \"-x\": use a commit id, branch or tag that exists\nUsage: tokenhound scan [path|-] [flags]\n"},
		{[]string{"scan", repo.Dir, "--since", "a..b"}, "Error: invalid --since ref \"a..b\": use a commit id, branch or tag that exists\nUsage: tokenhound scan [path|-] [flags]\n"},
		{[]string{"scan", repo.Dir, "--since", "nonexistent"}, "Error: invalid --since ref \"nonexistent\": use a commit id, branch or tag that exists\nUsage: tokenhound scan [path|-] [flags]\n"},
		{[]string{"scan", repo.Dir, "--since="}, "Error: --since needs a commit, branch or tag\nUsage: tokenhound scan [path|-] [flags]\n"},
		{[]string{"scan", "-", "--history"}, "Error: --history, --since and --staged read a git repository, not standard input\nUsage: tokenhound scan [path|-] [flags]\n"},
		{[]string{"scan", "-", "--staged"}, "Error: --history, --since and --staged read a git repository, not standard input\nUsage: tokenhound scan [path|-] [flags]\n"},
		{[]string{"scan", "-", "--since", "main"}, "Error: --history, --since and --staged read a git repository, not standard input\nUsage: tokenhound scan [path|-] [flags]\n"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			r := runWith(t, d, tt.args...)
			if r.code != ExitUsage || r.stderr != tt.want || r.stdout != "" {
				t.Errorf("code=%d stdout=%q stderr=%q, want %q", r.code, r.stdout, r.stderr, tt.want)
			}
		})
	}
	for _, flag := range []string{"--history", "--staged"} {
		r := runWith(t, d, "scan", plain, flag, "--no-verify")
		want := "Error: not a git repository: " + strings.ReplaceAll(plain, "\\", "/") + "\n"
		if r.code != ExitUsage || r.stderr != want {
			t.Errorf("%s outside a repo: code=%d stderr=%q, want %q", flag, r.code, r.stderr, want)
		}
	}
}

func TestScanGitFlagsWithoutGit(t *testing.T) {
	repo := gitxtest.New(t)
	repo.Write("a", "1\n")
	repo.Commit("one", "A", cliDay0)
	d := scanDeps(t)
	t.Setenv("PATH", "")
	const want = "Error: git not found: install git or drop --history/--since/--staged/--pre-push\n"
	for _, flag := range [][]string{{"--history"}, {"--since", "main"}, {"--staged"}} {
		r := runWith(t, d, append([]string{"scan", repo.Dir, "--no-verify"}, flag...)...)
		if r.code != ExitUsage || r.stderr != want || r.stdout != "" {
			t.Errorf("%v: code=%d stdout=%q stderr=%q", flag, r.code, r.stdout, r.stderr)
		}
	}
}

func TestScanIgnoredFilesAndIncludeIgnored(t *testing.T) {
	key := cliKey(t, "openai", 8)
	repo := gitxtest.New(t)
	repo.Write(".gitignore", "secret.env\n")
	repo.Commit("base", "A", cliDay0)
	repo.Write("secret.env", "K="+key+"\n")
	d := scanDeps(t)
	count := func(extra ...string) int {
		t.Helper()
		r := runWith(t, d, append([]string{"scan", repo.Dir, "--no-verify", "--format", "json", "--include-test-keys"}, extra...)...)
		return len(decodeReport(t, r.stdout).Findings)
	}
	if n := count(); n != 0 {
		t.Errorf("ignored key found without --include-ignored: %d", n)
	}
	if n := count("--include-ignored"); n != 1 {
		t.Errorf("--include-ignored findings = %d, want 1", n)
	}
}

func TestScanWithoutGitWarnsForImplicitRepo(t *testing.T) {
	key := cliKey(t, "openai", 9)
	repo := gitxtest.New(t)
	repo.Write("a.env", "K="+key+"\n")
	repo.Commit("base", "A", cliDay0)
	d := scanDeps(t)
	t.Setenv("PATH", "")
	r := runWith(t, d, "scan", repo.Dir, "--no-verify", "--format", "json", "--include-test-keys")
	rep := decodeReport(t, r.stdout)
	if len(rep.Findings) != 1 {
		t.Errorf("findings = %d", len(rep.Findings))
	}
	warned := false
	for _, w := range rep.Warnings {
		warned = warned || w.Code == "git_not_found"
	}
	if !warned {
		t.Errorf("warnings = %+v", rep.Warnings)
	}
}
