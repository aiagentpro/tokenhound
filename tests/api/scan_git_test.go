package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

var gitDay0 = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func gitKey(t *testing.T, id string, seed uint64) string {
	t.Helper()
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	k, err := keygen.Key(reg, id, seed)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func scanGit(t *testing.T, opts tokenhound.Options) *tokenhound.Report {
	t.Helper()
	opts.Verify.Disabled = true
	opts.IncludeTestKeys = true
	opts.Deterministic = true
	if opts.Now.IsZero() {
		opts.Now = gitDay0.Add(10 * 24 * time.Hour)
	}
	res, err := tokenhound.Scan(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return res.Wait()
}

func TestHistoryFindsDeletedKeyWithFirstSeenAndAge(t *testing.T) {
	const msgMarker, diffMarker, email = "MSGMARKER-7f3a", "DIFFMARKER-91bc", "author@example.invalid"
	key := gitKey(t, "openai", 5)
	r := gitxtest.New(t)
	r.Write("app/.env", "# "+diffMarker+"\nOPENAI_API_KEY="+key+"\n")
	first := r.Commit("add config "+msgMarker, "Ann Lee", gitDay0)
	r.Write("app/.env", "# "+diffMarker+"\n")
	r.Commit("remove key "+msgMarker, "Bob Ray", gitDay0.Add(2*24*time.Hour))

	rep := scanGit(t, tokenhound.Options{Sources: []tokenhound.Source{
		tokenhound.Path(r.Dir), tokenhound.History(r.Dir, tokenhound.HistoryOptions{}),
	}})
	if len(rep.Findings) != 1 {
		t.Fatalf("findings = %d, want 1", len(rep.Findings))
	}
	f := rep.Findings[0]
	if len(f.Locations) != 1 {
		t.Fatalf("locations = %+v", f.Locations)
	}
	l := f.Locations[0]
	if l.Kind != tokenhound.LocationCommit || l.Path != "app/.env" || l.Line != 2 || l.Commit != first ||
		l.Author != "Ann Lee" || !l.Date.Time().Equal(gitDay0) {
		t.Errorf("location = %+v", l)
	}
	if f.FirstSeen == nil || f.FirstSeen.Commit != first || f.FirstSeen.Author != "Ann Lee" || !f.FirstSeen.Date.Time().Equal(gitDay0) {
		t.Errorf("first_seen = %+v", f.FirstSeen)
	}
	if f.AgeDays == nil || *f.AgeDays != 10 {
		t.Errorf("age_days = %v, want 10", f.AgeDays)
	}
	if !rep.Meta.GeneratedAt.Time().Equal(gitDay0.Add(10 * 24 * time.Hour)) {
		t.Errorf("generated_at = %v", rep.Meta.GeneratedAt.Time())
	}
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{msgMarker, diffMarker, email, key, "Bob Ray"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("report contains %q", leak)
		}
	}
	if len(rep.Targets) != 1 {
		t.Errorf("targets = %+v, want the fs and git sources to share one", rep.Targets)
	}
}

func TestHistoryEarliestCommitWinsAcrossBranchesAndMerge(t *testing.T) {
	key := gitKey(t, "anthropic", 6)
	r := gitxtest.New(t)
	r.Write("README", "hi\n")
	r.Commit("base", "Root", gitDay0)
	r.Git("checkout", "-q", "-b", "side")
	r.Write("side.env", "K="+key+"\n")
	sideCommit := r.Commit("side add", "Side Dev", gitDay0.Add(24*time.Hour))
	r.Git("checkout", "-q", "main")
	r.Write("main.env", "K="+key+"\n")
	r.Commit("main add", "Main Dev", gitDay0.Add(48*time.Hour))
	r.GitAs("Merger", gitDay0.Add(72*time.Hour), "merge", "-q", "--no-ff", "-m", "merge", "side")

	rep := scanGit(t, tokenhound.Options{Sources: []tokenhound.Source{tokenhound.History(r.Dir, tokenhound.HistoryOptions{})}})
	if len(rep.Findings) != 1 {
		t.Fatalf("findings = %d", len(rep.Findings))
	}
	f := rep.Findings[0]
	if f.FirstSeen == nil || f.FirstSeen.Commit != sideCommit || f.FirstSeen.Author != "Side Dev" {
		t.Errorf("first_seen = %+v, want the side branch commit %s", f.FirstSeen, sideCommit)
	}
	if f.AgeDays == nil || *f.AgeDays != 9 {
		t.Errorf("age_days = %v, want 9", f.AgeDays)
	}
	// side.env at the side commit and at the merge, main.env at the main commit.
	if len(f.Locations) != 3 {
		t.Errorf("locations = %+v", f.Locations)
	}
}

func TestHistorySince(t *testing.T) {
	oldKey, newKey := gitKey(t, "openai", 11), gitKey(t, "anthropic", 12)
	r := gitxtest.New(t)
	r.Write("old.env", "K="+oldKey+"\n")
	base := r.Commit("old", "A", gitDay0)
	r.Write("new.env", "K="+newKey+"\n")
	newCommit := r.Commit("new", "B", gitDay0.Add(time.Hour))
	r.Write("old.env", "gone\n")
	r.Write("new.env", "gone\n")
	r.Commit("clean", "B", gitDay0.Add(2*time.Hour))

	rep := scanGit(t, tokenhound.Options{Sources: []tokenhound.Source{
		tokenhound.History(r.Dir, tokenhound.HistoryOptions{Since: base}),
	}})
	if len(rep.Findings) != 1 || rep.Findings[0].FirstSeen == nil || rep.Findings[0].FirstSeen.Commit != newCommit {
		t.Fatalf("findings = %+v", rep.Findings)
	}
}

func TestStagedFindsIndexOnlyKey(t *testing.T) {
	key := gitKey(t, "openai", 21)
	r := gitxtest.New(t)
	r.Write("a.txt", "a\n")
	r.Commit("base", "A", gitDay0)
	r.Write("cfg/new.env", "x\nK="+key+"\n")
	r.Stage("cfg/new.env")
	r.Write("cfg/new.env", "x\n") // the working tree copy no longer holds the key

	rep := scanGit(t, tokenhound.Options{Sources: []tokenhound.Source{tokenhound.Path(r.Dir), tokenhound.Staged(r.Dir)}})
	if len(rep.Findings) != 1 || len(rep.Findings[0].Locations) != 1 {
		t.Fatalf("findings = %+v", rep.Findings)
	}
	l := rep.Findings[0].Locations[0]
	if l.Kind != tokenhound.LocationStaged || l.Path != "cfg/new.env" || l.Line != 2 || l.Commit != "" {
		t.Errorf("location = %+v", l)
	}
	if rep.Findings[0].FirstSeen != nil || rep.Findings[0].AgeDays != nil {
		t.Errorf("a staged-only finding has first_seen %+v age %v", rep.Findings[0].FirstSeen, rep.Findings[0].AgeDays)
	}
}

func TestWorkTreeFindingKeepsNilFirstSeen(t *testing.T) {
	key := gitKey(t, "openai", 31)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("K="+key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rep := scanGit(t, tokenhound.Options{Sources: []tokenhound.Source{tokenhound.Path(dir)}})
	if len(rep.Findings) != 1 || rep.Findings[0].FirstSeen != nil || rep.Findings[0].AgeDays != nil {
		t.Errorf("findings = %+v", rep.Findings)
	}
}

func TestIgnoredFileNeedsIncludeIgnored(t *testing.T) {
	key := gitKey(t, "openai", 41)
	r := gitxtest.New(t)
	r.Write(".gitignore", "secret.env\n")
	r.Commit("base", "A", gitDay0)
	r.Write("secret.env", "K="+key+"\n")
	srcs := []tokenhound.Source{tokenhound.Path(r.Dir)}
	if rep := scanGit(t, tokenhound.Options{Sources: srcs}); len(rep.Findings) != 0 {
		t.Errorf("ignored key found by default: %+v", rep.Findings)
	}
	if rep := scanGit(t, tokenhound.Options{Sources: srcs, IncludeIgnored: true}); len(rep.Findings) != 1 {
		t.Errorf("--include-ignored findings = %d, want 1", len(rep.Findings))
	}
	// An untracked file that is not ignored is scanned.
	r.Write("new.env", "K="+key+"\n")
	if rep := scanGit(t, tokenhound.Options{Sources: srcs}); len(rep.Findings) != 1 {
		t.Errorf("untracked key findings = %d, want 1", len(rep.Findings))
	}
}

func TestGitSourceErrors(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("a", "1\n")
	r.Commit("one", "A", gitDay0)
	plain := t.TempDir()
	scan := func(s tokenhound.Source) error {
		_, err := tokenhound.Scan(context.Background(), tokenhound.Options{Sources: []tokenhound.Source{s}})
		return err
	}
	if err := scan(tokenhound.History(plain, tokenhound.HistoryOptions{})); !errors.Is(err, tokenhound.ErrNotGitRepo) {
		t.Errorf("History outside a repo: %v", err)
	}
	if err := scan(tokenhound.Staged(plain)); !errors.Is(err, tokenhound.ErrNotGitRepo) {
		t.Errorf("Staged outside a repo: %v", err)
	}
	for _, ref := range []string{"-x", "a..b", "nonexistent", "a b"} {
		if err := scan(tokenhound.History(r.Dir, tokenhound.HistoryOptions{Since: ref})); !errors.Is(err, tokenhound.ErrInvalidRef) {
			t.Errorf("Since %q: %v", ref, err)
		}
	}
	if err := scan(tokenhound.History("", tokenhound.HistoryOptions{})); !errors.Is(err, tokenhound.ErrInvalidSource) {
		t.Errorf("History with no repo: %v", err)
	}
	t.Setenv("PATH", "")
	if err := scan(tokenhound.History(r.Dir, tokenhound.HistoryOptions{})); !errors.Is(err, tokenhound.ErrGitNotFound) {
		t.Errorf("History without git: %v", err)
	}
	if err := scan(tokenhound.Staged(r.Dir)); !errors.Is(err, tokenhound.ErrGitNotFound) {
		t.Errorf("Staged without git: %v", err)
	}
}

func TestImplicitRepoWithoutGitWarns(t *testing.T) {
	key := gitKey(t, "openai", 51)
	r := gitxtest.New(t)
	r.Write("a.env", "K="+key+"\n")
	r.Commit("one", "A", gitDay0)
	t.Setenv("PATH", "")
	rep := scanGit(t, tokenhound.Options{Sources: []tokenhound.Source{tokenhound.Path(r.Dir)}})
	if len(rep.Findings) != 1 {
		t.Errorf("findings = %d, want 1 (walk fallback)", len(rep.Findings))
	}
	found := false
	for _, w := range rep.Warnings {
		found = found || w.Code == tokenhound.CodeGitNotFound
	}
	if !found {
		t.Errorf("warnings = %+v, want git_not_found", rep.Warnings)
	}
}

func TestCAFileRemovedAfterScan(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TEMP", tmp)
	r := gitxtest.New(t)
	r.Write("a", "1\n")
	r.Commit("one", "A", gitDay0)
	scanGit(t, tokenhound.Options{
		Sources: []tokenhound.Source{tokenhound.History(r.Dir, tokenhound.HistoryOptions{})},
		Network: tokenhound.NetworkOptions{CABundle: netxtest.NewCA(t).PEM()},
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		m, _ := filepath.Glob(filepath.Join(tmp, "tokenhound-ca-*"))
		if len(m) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("CA file left behind: %v", m)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHistoryMetaCommitsScanned(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("a.env", "K="+gitKey(t, "openai", 9)+"\n")
	r.Commit("add", "Ann Lee", gitDay0)
	r.Write("a.env", "clean\n")
	r.Commit("edit", "Ann Lee", gitDay0.Add(time.Hour))
	r.Git("commit", "-q", "--allow-empty", "-m", "empty") // adds no lines, still a commit
	want, err := strconv.Atoi(r.Git("rev-list", "--all", "--count"))
	if err != nil || want != 3 {
		t.Fatalf("rev-list count = %d, %v", want, err)
	}

	hist := scanGit(t, tokenhound.Options{Sources: []tokenhound.Source{
		tokenhound.Path(r.Dir), tokenhound.History(r.Dir, tokenhound.HistoryOptions{}),
	}})
	if !hist.Meta.HistoryScanned || hist.Meta.CommitsScanned != want {
		t.Errorf("history meta = scanned %v commits %d, want true %d", hist.Meta.HistoryScanned, hist.Meta.CommitsScanned, want)
	}

	plain := scanGit(t, tokenhound.Options{Sources: []tokenhound.Source{tokenhound.Path(r.Dir)}})
	if plain.Meta.HistoryScanned || plain.Meta.CommitsScanned != 0 {
		t.Errorf("plain meta = scanned %v commits %d, want false 0", plain.Meta.HistoryScanned, plain.Meta.CommitsScanned)
	}

	staged := scanGit(t, tokenhound.Options{Sources: []tokenhound.Source{tokenhound.Staged(r.Dir)}})
	if staged.Meta.HistoryScanned || staged.Meta.CommitsScanned != 0 {
		t.Errorf("staged meta = scanned %v commits %d, want false 0", staged.Meta.HistoryScanned, staged.Meta.CommitsScanned)
	}

	since := scanGit(t, tokenhound.Options{Sources: []tokenhound.Source{
		tokenhound.History(r.Dir, tokenhound.HistoryOptions{Since: r.Git("rev-parse", "HEAD~2")}),
	}})
	if !since.Meta.HistoryScanned || since.Meta.CommitsScanned != 2 {
		t.Errorf("since meta = scanned %v commits %d, want true 2", since.Meta.HistoryScanned, since.Meta.CommitsScanned)
	}
}

// TestHistoryUntilAndExcludeRemotes: Until ends the range at a tip commit, and
// ExcludeRemotes leaves out what a remote-tracking ref already has (a pre-push of a
// new branch). Overlapping ranges report each location once.
func TestHistoryUntilAndExcludeRemotes(t *testing.T) {
	pushedKey, newKey, laterKey := gitKey(t, "openai", 31), gitKey(t, "anthropic", 32), gitKey(t, "groq", 33)
	r := gitxtest.New(t)
	r.Write("pushed.env", "K="+pushedKey+"\n")
	pushed := r.Commit("pushed", "A", gitDay0)
	r.Write("new.env", "K="+newKey+"\n")
	tip := r.Commit("new", "A", gitDay0.Add(time.Hour))
	r.Write("later.env", "K="+laterKey+"\n")
	r.Commit("later", "A", gitDay0.Add(2*time.Hour))
	r.Git("update-ref", "refs/remotes/origin/main", pushed)

	paths := func(rep *tokenhound.Report) []string {
		var out []string
		for _, f := range rep.Findings {
			for _, l := range f.Locations {
				out = append(out, l.Path)
			}
		}
		return out
	}
	for name, srcs := range map[string][]tokenhound.Source{
		"since until": {tokenhound.History(r.Dir, tokenhound.HistoryOptions{Since: pushed, Until: tip})},
		"remotes":     {tokenhound.History(r.Dir, tokenhound.HistoryOptions{Until: tip, ExcludeRemotes: true})},
		"overlap": {
			tokenhound.History(r.Dir, tokenhound.HistoryOptions{Since: pushed, Until: tip}),
			tokenhound.History(r.Dir, tokenhound.HistoryOptions{Until: tip, ExcludeRemotes: true}),
		},
	} {
		rep := scanGit(t, tokenhound.Options{Sources: srcs})
		if got := paths(rep); len(got) != 1 || got[0] != "new.env" {
			t.Errorf("%s: locations = %v, want only new.env", name, got)
		}
	}
	if got := paths(scanGit(t, tokenhound.Options{Sources: []tokenhound.Source{
		tokenhound.History(r.Dir, tokenhound.HistoryOptions{Until: tip}),
	}})); len(got) != 2 {
		t.Errorf("until alone: locations = %v, want pushed.env and new.env", got)
	}
	for _, ref := range []string{"-x", "nonexistent"} {
		_, err := tokenhound.Scan(context.Background(), tokenhound.Options{Sources: []tokenhound.Source{
			tokenhound.History(r.Dir, tokenhound.HistoryOptions{Until: ref}),
		}})
		if !errors.Is(err, tokenhound.ErrInvalidRef) {
			t.Errorf("Until %q: %v", ref, err)
		}
	}
}
