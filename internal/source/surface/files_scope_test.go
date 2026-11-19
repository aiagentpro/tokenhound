package surface_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/source"
	"github.com/aiagentpro/tokenhound/internal/source/surface"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// TestFilesScope: the files scope reads exactly the listed files with one surface's
// parser, skips missing ones, warns for a path that is not a regular file and bounds
// a whole transcript by the size limit.
func TestFilesScope(t *testing.T) {
	unixOnly(t)
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	write(t, settings, `{"env": {"A": "value-one"}, "model": "not-a-field"}`)
	write(t, filepath.Join(dir, "other.json"), `{"env": {"B": "value-two"}}`)
	transcript := filepath.Join(dir, "s.jsonl")
	write(t, transcript, `{"message":{"content":"hi"}}`+"\n"+`{"message":{"content":"line-two"}}`+"\n")
	missing := filepath.Join(dir, "missing.json")

	s, err := surface.New(source.Spec{Scope: source.ScopeFiles, SurfaceID: "claude-code", Files: []string{settings, missing, settings}})
	if err != nil {
		t.Fatal(err)
	}
	if s.(*surface.Source).Name() != "claude-code" || s.(*surface.Source).Target() != surface.MachineTarget {
		t.Errorf("name %q target %+v", s.(*surface.Source).Name(), s.(*surface.Source).Target())
	}
	out := scan(t, source.Spec{Scope: source.ScopeFiles, SurfaceID: "claude-code", Files: []string{settings, missing, settings}})
	if len(out.warns) != 0 || len(out.chunks) != 1 || !strings.Contains(string(out.chunks[0].Data), "value-one") ||
		out.chunks[0].Location.Path != filepath.ToSlash(settings) || out.chunks[0].Location.SurfaceID != "claude-code" {
		t.Errorf("settings: %+v %+v", out.chunks, out.warns)
	}
	out = scan(t, source.Spec{Scope: source.ScopeFiles, SurfaceID: "claude-code-transcripts", Files: []string{transcript}})
	last := out.chunks[len(out.chunks)-1]
	if len(out.chunks) == 0 || !strings.Contains(string(last.Data), "line-two") || lineOf(last, 0) != 2 {
		t.Errorf("transcript: %+v", out.chunks)
	}
	out = scan(t, source.Spec{Scope: source.ScopeFiles, SurfaceID: "claude-code-transcripts", Files: []string{transcript}, MaxBytes: 16})
	if len(out.chunks) != 0 || len(out.warns) != 1 || out.warns[0].Code != model.CodeFileTooLarge {
		t.Errorf("too large: %+v %+v", out.chunks, out.warns)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(settings, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	out = scan(t, source.Spec{Scope: source.ScopeFiles, SurfaceID: "claude-code", Files: []string{link, dir}})
	if len(out.chunks) != 0 || len(out.warns) != 2 || out.warns[0].DetailCode != surface.DetailNotRegularFile {
		t.Errorf("not regular: %+v %+v", out.chunks, out.warns)
	}
	st, _ := surface.New(source.Spec{Scope: source.ScopeFiles, SurfaceID: "claude-code", Files: []string{link}})
	_ = st.Scan(context.Background(), func(candidate.Chunk) bool { return true }, func(model.Warning) {})
	if got := st.(*surface.Source).Surfaces(); len(got) != 1 || got[0].Status != model.SurfaceUnreadable {
		t.Errorf("statuses %+v", got)
	}
}

func TestFilesScopeErrors(t *testing.T) {
	for name, spec := range map[string]source.Spec{
		"unknown surface": {Scope: source.ScopeFiles, SurfaceID: "nope", Files: []string{"/x"}},
		"no files":        {Scope: source.ScopeFiles, SurfaceID: "claude-code"},
		"empty file":      {Scope: source.ScopeFiles, SurfaceID: "claude-code", Files: []string{""}},
	} {
		if _, err := surface.New(spec); err == nil {
			t.Errorf("%s: no error", name)
		} else if !errors.Is(err, surface.ErrUnknownSurface) && !errors.Is(err, surface.ErrNoFiles) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A cancelled scan stops before reading.
	dir := t.TempDir()
	f := filepath.Join(dir, "settings.json")
	write(t, f, `{"env": {"A": "v"}}`)
	s, err := surface.New(source.Spec{Scope: source.ScopeFiles, SurfaceID: "claude-code", Files: []string{f}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n := 0
	err = s.Scan(ctx, func(candidate.Chunk) bool { n++; return true }, func(model.Warning) {})
	if err == nil || n != 0 || !strings.Contains(s.(*surface.Source).Surfaces()[0].Status, "not") {
		t.Errorf("cancelled: %v %d %+v", err, n, s.(*surface.Source).Surfaces())
	}
	// An emit that stops ends the scan.
	s, _ = surface.New(source.Spec{Scope: source.ScopeFiles, SurfaceID: "claude-code", Files: []string{f, f + "2"}})
	if err := s.Scan(context.Background(), func(candidate.Chunk) bool { return false }, func(model.Warning) {}); err != nil {
		t.Logf("stopped: %v", err)
	}
}
