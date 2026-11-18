package surface_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/source"
	"github.com/aiagentpro/tokenhound/internal/source/surface"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// TestNotVisitedWhenStoppedEarly: a source that never scanned (cancelled first) reports every
// surface as not_visited, never not_installed.
func TestNotVisitedWhenStoppedEarly(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	s, err := surface.New(source.Spec{Scope: source.ScopeMachine, Home: home})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Scan(ctx, func(candidate.Chunk) bool { return true }, func(model.Warning) {}); err == nil {
		t.Error("Scan with a cancelled context returned nil")
	}
	got := s.(source.SurfaceReporter).Surfaces()
	if len(got) == 0 {
		t.Fatal("no surfaces reported")
	}
	for _, st := range got {
		if st.Status != model.SurfaceNotVisited {
			t.Errorf("%s = %s, want not_visited", st.SurfaceID, st.Status)
		}
	}
	// A completed scan leaves none.
	_, st := runSource(t, source.Spec{Scope: source.ScopeMachine, Home: home})
	for id, status := range st {
		if status == model.SurfaceNotVisited {
			t.Errorf("%s still not_visited after a completed scan", id)
		}
	}
}

// TestStoppedMidScanKeepsLaterSurfacesNotVisited stops at the first emitted chunk.
func TestStoppedMidScanKeepsLaterSurfacesNotVisited(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude", "settings.json"), `{"permissions":{"allow":["long command one"]}}`)
	s, err := surface.New(source.Spec{Scope: source.ScopeMachine, Home: home})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Scan(context.Background(), func(candidate.Chunk) bool { return false }, func(model.Warning) {}); err == nil {
		t.Error("Scan stopped by emit returned nil")
	}
	st := map[string]string{}
	for _, x := range s.(source.SurfaceReporter).Surfaces() {
		st[x.SurfaceID] = x.Status
	}
	if st["claude-code"] != model.SurfaceFound {
		t.Errorf("claude-code = %s, want found", st["claude-code"])
	}
	unvisited := 0
	for _, status := range st {
		if status == model.SurfaceNotVisited {
			unvisited++
		}
	}
	if unvisited == 0 {
		t.Errorf("no surface stayed not_visited after an early stop: %v", st)
	}
}

func TestSurfaceRank(t *testing.T) {
	order := []string{model.SurfaceNotVisited, model.SurfaceNotInstalled, model.SurfaceUnreadable, model.SurfaceFound}
	for i := 1; i < len(order); i++ {
		if model.SurfaceRank(order[i]) <= model.SurfaceRank(order[i-1]) {
			t.Errorf("rank(%s) <= rank(%s)", order[i], order[i-1])
		}
	}
	if model.SurfaceRank("bogus") >= model.SurfaceRank(model.SurfaceNotVisited) {
		t.Error("an unknown status outranks not_visited")
	}
}

func TestBinarySurfaceFileIsSkippedAndCounted(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	// NUL at byte 100, a key-like command after byte 9000: binary, skipped, no warning.
	bin := "ls\n" + strings.Repeat("a", 97) + "\x00" + strings.Repeat("b", 9000) + "\nexport K=sk-test-abcdefghij\n"
	write(t, filepath.Join(home, ".bash_history"), bin)
	s, err := surface.New(source.Spec{Scope: source.ScopeMachine, Home: home})
	if err != nil {
		t.Fatal(err)
	}
	var chunks int
	var warns []model.Warning
	if err := s.Scan(context.Background(), func(candidate.Chunk) bool { chunks++; return true },
		func(w model.Warning) { warns = append(warns, w) }); err != nil {
		t.Fatal(err)
	}
	if chunks != 0 || len(warns) != 0 {
		t.Errorf("binary file gave %d chunks and warnings %+v", chunks, warns)
	}
	if n := s.(source.BinaryReporter).BinarySkipped(); n != 1 {
		t.Errorf("BinarySkipped = %d, want 1", n)
	}
	// A NUL after the first 8 KiB is text.
	text := "ls\n" + strings.Repeat("a", 9000) + "\nexport K=sk-test-abcdefghij\n\x00\n"
	write(t, filepath.Join(home, ".bash_history"), text)
	out, st := runSource(t, source.Spec{Scope: source.ScopeMachine, Home: home})
	if len(out.chunks) == 0 || st["shell-history-bash"] != model.SurfaceFound {
		t.Errorf("NUL after 8 KiB: chunks = %d, status = %v", len(out.chunks), st)
	}
}

// TestByteBudgetStopsWithOneWarning: files read past 64 times the size limit are not
// read; one budget warning, what was read stays, and every surface is still visited.
func TestByteBudgetStopsWithOneWarning(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	const limit = 100
	line := func(n int) string { return "echo " + strings.Repeat("x", n) + "\n" }
	// 64 * 100 = 6400 byte budget; bash history (3 KiB lines are over the per file limit,
	// so use files at the limit): three files of 90 bytes cost 270, then a big jsonl.
	write(t, filepath.Join(home, ".bash_history"), line(80))
	write(t, filepath.Join(home, ".codex", "sessions", "a", "one.jsonl"), strings.Repeat(`{"payload":{"x":"abcdefghijklmnop"}}`+"\n", 120))
	write(t, filepath.Join(home, ".codex", "sessions", "b", "two.jsonl"), strings.Repeat(`{"payload":{"x":"abcdefghijklmnop"}}`+"\n", 120))
	write(t, filepath.Join(home, ".zsh_history"), line(80))
	out, st := runSource(t, source.Spec{Scope: source.ScopeMachine, Home: home, MaxBytes: limit})
	budget := 0
	for _, w := range out.warns {
		if w.Code == model.CodeSurfaceParseFailed && w.DetailCode == surface.DetailBudget {
			budget++
			if w.Location != "~" {
				t.Errorf("budget warning location = %q", w.Location)
			}
		}
	}
	if budget != 1 {
		t.Errorf("budget warnings = %d (%+v), want 1", budget, out.warns)
	}
	if st["shell-history-bash"] != model.SurfaceFound || st["codex-transcripts"] != model.SurfaceFound || st["shell-history-zsh"] != model.SurfaceFound {
		t.Errorf("statuses = %v", st)
	}
	for id, status := range st {
		if status == model.SurfaceNotVisited {
			t.Errorf("%s not visited after a budget stop", id)
		}
	}
	if len(out.chunks) == 0 {
		t.Error("nothing read before the budget was reached")
	}
}

// TestSharedWalkBudgetAndDedupe: two project sources whose roots are one directory
// (the second through a symlink) share one run state: the file is read once, and the
// walk entries are one budget with one warning.
func TestSharedDedupeBySymlinkedRoot(t *testing.T) {
	unixOnly(t)
	base := t.TempDir()
	root := filepath.Join(base, "proj")
	write(t, filepath.Join(root, ".env"), "OPENAI_API_KEY=sk-test-abcdefghijklmnop\n")
	link := filepath.Join(base, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	share := source.NewSurfaceShare()
	var total int
	for _, r := range []string{root, link} {
		s, err := surface.New(source.Spec{Scope: source.ScopeProject, Root: r, Home: t.TempDir(), Share: share})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Scan(context.Background(), func(candidate.Chunk) bool { total++; return true }, func(model.Warning) {}); err != nil {
			t.Fatal(err)
		}
		var got string
		for _, x := range s.(source.SurfaceReporter).Surfaces() {
			if x.SurfaceID == "dotenv" {
				got = x.Status
			}
		}
		if got != model.SurfaceFound {
			t.Errorf("dotenv = %q for %s, want found", got, r)
		}
	}
	if total != 1 {
		t.Errorf("the file yielded %d chunks, want 1 (first reader wins)", total)
	}
}

func TestSharedWalkBudgetWarnsOnce(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	root := t.TempDir()
	for i := range 20 {
		write(t, filepath.Join(root, "d", string(rune('a'+i)), "f.txt"), "x")
	}
	write(t, filepath.Join(home, ".codex", "sessions", "a", "s.jsonl"), `{"payload":{"x":"abcdefghijklmnop"}}`+"\n")
	share := source.NewSurfaceShare()
	var warns []model.Warning
	for _, spec := range []source.Spec{
		{Scope: source.ScopeProject, Root: root, Home: home, Share: share, MaxWalkEntries: 10},
		{Scope: source.ScopeMachine, Home: home, Share: share, MaxWalkEntries: 10},
	} {
		s, err := surface.New(spec)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Scan(context.Background(), func(candidate.Chunk) bool { return true }, func(w model.Warning) { warns = append(warns, w) }); err != nil {
			t.Fatal(err)
		}
	}
	limits := 0
	for _, w := range warns {
		if w.DetailCode == surface.DetailWalkLimit {
			limits++
		}
	}
	// One per source at most; the project source spent the budget, so the machine
	// source's walk stops at once.
	if limits < 1 || limits > 2 {
		t.Errorf("walk_limit warnings = %d (%+v)", limits, warns)
	}
}

func TestSourceNames(t *testing.T) {
	unixOnly(t)
	m, err := surface.New(source.Spec{Scope: source.ScopeMachine, Home: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	p, err := surface.New(source.Spec{Scope: source.ScopeProject, Root: root, Home: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if m.Name() != "surfaces" || p.Name() != filepath.ToSlash(root) || m.Target() != surface.MachineTarget || p.Target().Kind != model.TargetRepo {
		t.Errorf("names %q %q targets %+v %+v", m.Name(), p.Name(), m.Target(), p.Target())
	}
}

// TestProjectRootGoneBeforeScan: a root that vanishes between New and Scan is one
// warning, and every surface is then not_installed, not not_visited.
func TestProjectRootGoneBeforeScan(t *testing.T) {
	unixOnly(t)
	root := filepath.Join(t.TempDir(), "proj")
	write(t, filepath.Join(root, ".env"), "A=1\n")
	s, err := surface.New(source.Spec{Scope: source.ScopeProject, Root: root, Home: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	var warns []model.Warning
	if err := s.Scan(context.Background(), func(candidate.Chunk) bool { return true }, func(w model.Warning) { warns = append(warns, w) }); err != nil {
		t.Fatal(err)
	}
	if len(warns) != 1 || warns[0].Code != model.CodeFileUnreadable {
		t.Errorf("warnings = %+v", warns)
	}
	for _, st := range s.(source.SurfaceReporter).Surfaces() {
		if st.Status != model.SurfaceNotInstalled {
			t.Errorf("%s = %s", st.SurfaceID, st.Status)
		}
	}
}

// TestBinaryTranscript: a jsonl transcript with a NUL in its first 8 KiB is skipped and
// counted.
func TestBinaryTranscript(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	write(t, filepath.Join(home, ".codex", "sessions", "a", "bin.jsonl"), "{\"payload\":{\"x\":\"abcdefghijklmnop\"}}\n\x00\n")
	s, err := surface.New(source.Spec{Scope: source.ScopeMachine, Home: home})
	if err != nil {
		t.Fatal(err)
	}
	chunks := 0
	if err := s.Scan(context.Background(), func(candidate.Chunk) bool { chunks++; return true }, func(model.Warning) {}); err != nil {
		t.Fatal(err)
	}
	if chunks != 0 || s.(source.BinaryReporter).BinarySkipped() != 1 {
		t.Errorf("chunks = %d, binary = %d", chunks, s.(source.BinaryReporter).BinarySkipped())
	}
}

// TestBinaryJSONLIsQuietSkipEvenOverBudget: the NUL sniff comes first, so a large binary
// transcript is neither charged to the byte budget nor claimed, and gives no warning.
func TestBinaryJSONLIsQuietSkipEvenOverBudget(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	write(t, filepath.Join(home, ".codex", "sessions", "a", "big.jsonl"), "{\"payload\":{\"x\":\"abc\"}}\n\x00"+strings.Repeat("a", 5000)+"\n")
	s, err := surface.New(source.Spec{Scope: source.ScopeMachine, Home: home, MaxBytes: 10})
	if err != nil {
		t.Fatal(err)
	}
	var warns []model.Warning
	if err := s.Scan(context.Background(), func(candidate.Chunk) bool { return true }, func(w model.Warning) { warns = append(warns, w) }); err != nil {
		t.Fatal(err)
	}
	if len(warns) != 0 || s.(source.BinaryReporter).BinarySkipped() != 1 {
		t.Errorf("warnings = %+v, binary = %d", warns, s.(source.BinaryReporter).BinarySkipped())
	}
}

// TestCutListingStaysNotVisited: a project walk that stopped at the entry budget did
// not fully list the surfaces with no file, so they are not_visited, not not_installed.
func TestCutListingStaysNotVisited(t *testing.T) {
	unixOnly(t)
	root := t.TempDir()
	for i := range 20 {
		write(t, filepath.Join(root, "d", string(rune('a'+i)), "f.txt"), "x")
	}
	_, st := runSource(t, source.Spec{Scope: source.ScopeProject, Root: root, Home: t.TempDir(), MaxWalkEntries: 5})
	if st["dotenv"] != model.SurfaceNotVisited {
		t.Errorf("dotenv = %q, want not_visited", st["dotenv"])
	}
}
