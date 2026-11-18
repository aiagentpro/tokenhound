package git

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/internal/source"
	fssource "github.com/aiagentpro/tokenhound/internal/source/fs"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

var day0 = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

type result struct {
	chunks []candidate.Chunk
	warns  []model.Warning
}

func scan(t *testing.T, name string, spec source.Spec) (source.Source, result) {
	t.Helper()
	f, ok := source.Lookup(name)
	if !ok {
		t.Fatalf("adapter %s not registered", name)
	}
	s, err := f(spec)
	if err != nil {
		t.Fatal(err)
	}
	var res result
	err = s.Scan(context.Background(), func(c candidate.Chunk) bool {
		res.chunks = append(res.chunks, c)
		return true
	}, func(w model.Warning) { res.warns = append(res.warns, w) })
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	return s, res
}

func TestHistoryChunks(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("a.env", "x\nKEY=1\n")
	c1 := r.Commit("msg MSGMARKER", "Ann Lee", day0)
	r.Write("a.env", "x\n")
	r.Commit("drop", "Bob", day0.Add(time.Hour))

	s, res := scan(t, History, source.Spec{Path: r.Dir})
	if len(res.chunks) != 1 || len(res.warns) != 0 {
		t.Fatalf("chunks %d warns %v", len(res.chunks), res.warns)
	}
	c := res.chunks[0]
	want := model.Location{Target: s.Target(), Kind: model.LocationCommit, Path: "a.env", Commit: c1,
		Author: "Ann Lee", Date: model.Timestamp(day0)}
	if c.Location != want || string(c.Data) != "x\nKEY=1\n" {
		t.Errorf("chunk = %+v data %q", c.Location, c.Data)
	}
	fsTarget, err := fssource.RepoTarget(r.Dir)
	if err != nil || s.Target() != fsTarget {
		t.Errorf("target %+v differs from the fs target %+v (%v)", s.Target(), fsTarget, err)
	}
}

func TestHistorySince(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("a.env", "old\n")
	c1 := r.Commit("one", "A", day0)
	r.Write("b.env", "new\n")
	c2 := r.Commit("two", "A", day0.Add(time.Hour))
	_, res := scan(t, History, source.Spec{Path: r.Dir, Since: c1[:10]})
	if len(res.chunks) != 1 || res.chunks[0].Location.Commit != c2 {
		t.Errorf("chunks = %+v", res.chunks)
	}
}

func TestHistoryTooLarge(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("big.txt", "0123456789012345678901234567890123456789\n")
	r.Write("ok.txt", "k\n")
	r.Commit("one", "A", day0)
	_, res := scan(t, History, source.Spec{Path: r.Dir, MaxBytes: 20})
	if len(res.chunks) != 1 || res.chunks[0].Location.Path != "ok.txt" {
		t.Errorf("chunks = %+v", res.chunks)
	}
	if len(res.warns) != 1 || res.warns[0].Code != model.CodeFileTooLarge || res.warns[0].Location != "big.txt" {
		t.Errorf("warns = %+v", res.warns)
	}
}

func TestStagedChunks(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("a.txt", "a\n")
	r.Commit("base", "A", day0)
	r.Write("new.env", "p\nKEY\n")
	r.Stage("new.env")
	r.Write("untracked.env", "KEY\n")
	s, res := scan(t, Staged, source.Spec{Path: r.Dir})
	if len(res.chunks) != 1 {
		t.Fatalf("chunks = %+v", res.chunks)
	}
	want := model.Location{Target: s.Target(), Kind: model.LocationStaged, Path: "new.env"}
	if res.chunks[0].Location != want || string(res.chunks[0].Data) != "p\nKEY\n" {
		t.Errorf("chunk = %+v data %q", res.chunks[0].Location, res.chunks[0].Data)
	}
}

func TestStopEarly(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("a", "1\n")
	r.Write("b", "2\n")
	r.Commit("one", "A", day0)
	f, _ := source.Lookup(History)
	s, err := f(source.Spec{Path: r.Dir})
	if err != nil {
		t.Fatal(err)
	}
	err = s.Scan(context.Background(), func(candidate.Chunk) bool { return false }, func(model.Warning) {})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Scan err = %v, want context.Canceled", err)
	}
}

func TestFactoryErrors(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("a", "1\n")
	r.Commit("one", "A", day0)
	notRepo := t.TempDir()
	tests := []struct {
		name string
		spec source.Spec
		want error
	}{
		{History, source.Spec{}, ErrNoPath},
		{History, source.Spec{Path: notRepo}, ErrNotRepo},
		{Staged, source.Spec{Path: notRepo}, ErrNotRepo},
		{History, source.Spec{Path: r.Dir + "/a"}, ErrNotRepo},
		{History, source.Spec{Path: r.Dir, Since: "-x"}, ErrBadRef},
		{History, source.Spec{Path: r.Dir, Since: "a..b"}, ErrBadRef},
		{History, source.Spec{Path: r.Dir, Since: "nonexistent"}, ErrBadRef},
	}
	for _, tt := range tests {
		f, _ := source.Lookup(tt.name)
		if _, err := f(tt.spec); !errors.Is(err, tt.want) {
			t.Errorf("%s %+v: err = %v, want %v", tt.name, tt.spec, err, tt.want)
		}
	}
	if _, err := mustLookup(t, History)(source.Spec{Path: r.Dir + "/nope"}); err == nil {
		t.Error("missing path accepted")
	}
}

func TestFactoryWithoutGit(t *testing.T) {
	r := gitxtest.New(t)
	t.Setenv("PATH", "")
	for _, name := range []string{History, Staged} {
		if _, err := mustLookup(t, name)(source.Spec{Path: r.Dir}); !errors.Is(err, ErrGitNotFound) {
			t.Errorf("%s err = %v, want ErrGitNotFound", name, err)
		}
	}
}

func mustLookup(t *testing.T, name string) source.Factory {
	t.Helper()
	f, ok := source.Lookup(name)
	if !ok {
		t.Fatalf("adapter %s not registered", name)
	}
	return f
}

func TestHistoryUntilAndRemotes(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("a.env", "a\n")
	c1 := r.Commit("one", "A", day0)
	r.Write("b.env", "b\n")
	c2 := r.Commit("two", "A", day0.Add(time.Hour))
	r.Write("c.env", "c\n")
	r.Commit("three", "A", day0.Add(2*time.Hour))
	r.Git("update-ref", "refs/remotes/origin/main", c1)

	_, res := scan(t, History, source.Spec{Path: r.Dir, Since: c1, Until: c2[:12]})
	if len(res.chunks) != 1 || res.chunks[0].Location.Commit != c2 {
		t.Errorf("since..until chunks = %+v", res.chunks)
	}
	_, res = scan(t, History, source.Spec{Path: r.Dir, Until: c2, ExcludeRemotes: true})
	if len(res.chunks) != 1 || res.chunks[0].Location.Commit != c2 {
		t.Errorf("until minus remotes chunks = %+v", res.chunks)
	}
	for _, bad := range []string{"-x", "nonexistent", "a..b"} {
		if _, err := mustLookup(t, History)(source.Spec{Path: r.Dir, Until: bad}); !errors.Is(err, ErrBadRef) {
			t.Errorf("Until %q: err = %v, want ErrBadRef", bad, err)
		}
	}
}
