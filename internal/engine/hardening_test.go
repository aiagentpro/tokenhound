package engine_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/engine"
	"github.com/aiagentpro/tokenhound/model"
	"github.com/aiagentpro/tokenhound/report"
)

// TestLeakCorpusHardening scans hostile inputs: truncated UTF-8, a long single line, a
// single line over the limit, a binary blob, a corrupt notebook, an oversize file and a
// transcript with a 2 MiB line and a corrupt line. Each is a counted warning or skip
// (or, for the first two, scanned), nothing panics, and no key substring of more than
// 10 characters reaches the JSON Report, the terminal summary, the warnings, the events
// or a debug log.
func TestLeakCorpusHardening(t *testing.T) {
	const limit = 1 << 20
	k := map[string]string{}
	var keys []string
	for _, id := range []string{"openai", "anthropic", "groq", "xai", "huggingface", "deepseek"} {
		k[id] = corpusKey(t, id)
		keys = append(keys, k[id])
	}
	root, home := t.TempDir(), t.TempDir()
	w := func(base, rel string, data []byte) {
		corpusWrite(t, filepath.Join(base, filepath.FromSlash(rel)), data)
	}
	w(root, "trunc.txt", []byte("prefix "+k["openai"]+" tail \xe2\x82"))
	w(root, "longline.txt", []byte(strings.Repeat("x", 600<<10)+" "+k["anthropic"]+" "+strings.Repeat("y", 100)))
	w(root, "hugeline.txt", []byte(strings.Repeat("z", 2<<20)+" "+k["groq"]))
	w(root, "blob.bin", append([]byte{0x7f, 'E', 'L', 'F', 0}, []byte(k["xai"])...))
	w(root, "bad.ipynb", []byte(`{"cells": [{"source": "unfinished `+k["huggingface"]))
	w(home, ".bash_history", append([]byte("ls\x00\n"), []byte("export K="+k["xai"]+"\n")...))
	w(home, ".codex/sessions/2026/s.jsonl", []byte(strings.Repeat("a", 2<<20)+"\n"+`{"payload": {"truncated": "`+k["deepseek"]))

	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	rep, events := runCorpus(t, engine.Config{
		Sources: []engine.SourceSpec{
			{Adapter: engine.SourceFS, Path: root},
			{Adapter: engine.SourceSurface, Scope: engine.ScopeMachine, Home: home},
		},
		IncludeTestKeys: true, MaxFileBytes: limit,
	})
	var got []string
	for _, wn := range rep.Warnings {
		got = append(got, wn.Code+" "+wn.Location+" "+wn.DetailCode)
	}
	want := []string{
		"file_too_large hugeline.txt size_limit",
		"file_too_large ~/.codex/sessions/2026/s.jsonl size_limit",
		"notebook_parse_failed bad.ipynb parse_error",
		"surface_parse_failed ~/.codex/sessions/2026/s.jsonl parse_error",
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("warnings = %v\nwant       %v", got, want)
	}
	if rep.Meta.BinarySkipped != 2 {
		t.Errorf("binary_skipped = %d, want 2 (blob.bin and the NUL history)", rep.Meta.BinarySkipped)
	}
	found := map[string]bool{}
	for _, f := range rep.Findings {
		found[f.Provider] = true
	}
	for _, p := range []string{"openai", "anthropic", "huggingface"} { // truncated UTF-8, long line, raw scan of the corrupt notebook
		if !found[p] {
			t.Errorf("no %s finding; found %v", p, found)
		}
	}
	for _, p := range []string{"groq", "xai"} { // skipped: oversize and binary
		if found[p] {
			t.Errorf("a %s key from a skipped file was found", p)
		}
	}

	outputs := map[string]string{"events": strings.Join(events, "\n"), "log": logs.String(), "warnings": fmt.Sprintf("%+v", rep.Warnings)}
	for _, format := range []string{"json", "terminal"} {
		var b bytes.Buffer
		if err := report.Render(&b, format, rep); err != nil {
			t.Fatal(err)
		}
		outputs[format] = b.String()
	}
	for where, s := range outputs {
		for _, key := range keys {
			for i := 0; i+11 <= len(key); i++ {
				if strings.Contains(s, key[i:i+11]) {
					t.Errorf("%s leaks key substring %q", where, key[i:i+11])
					break
				}
			}
		}
	}
}

// TestEarlyStopSurfacesAreNotVisited cancels the context before the surface source
// walks: the statuses are not_visited, not not_installed. A completed scan leaves none.
func TestEarlyStopSurfacesAreNotVisited(t *testing.T) {
	home := t.TempDir()
	cfg := engine.Config{Sources: []engine.SourceSpec{{Adapter: engine.SourceSurface, Scope: engine.ScopeMachine, Home: home}}, Deterministic: true}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	run, err := engine.Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	rep := run.Wait()
	if len(rep.SurfacesChecked) == 0 {
		t.Fatal("no surfaces reported")
	}
	for _, st := range rep.SurfacesChecked {
		if st.Status != model.SurfaceNotVisited {
			t.Errorf("%s = %s, want not_visited", st.SurfaceID, st.Status)
		}
	}
	done, _ := runCorpus(t, cfg)
	for _, st := range done.SurfacesChecked {
		if st.Status == model.SurfaceNotVisited {
			t.Errorf("%s not_visited after a completed scan", st.SurfaceID)
		}
	}
}

// TestSurfaceHomeAsRootReadsOnce: a project scope rooted at the home directory next to
// the machine scope reads each file once.
func TestSurfaceHomeAsRootReadsOnce(t *testing.T) {
	home := t.TempDir()
	key := corpusKey(t, "openai")
	corpusWrite(t, filepath.Join(home, ".npmrc"), []byte("//registry.example.invalid/:_authToken="+key+"\n"))
	corpusWrite(t, filepath.Join(home, ".zsh_history"), []byte("export OPENAI_API_KEY="+key+"\n"))
	rep, _ := runCorpus(t, engine.Config{
		Sources: []engine.SourceSpec{
			{Adapter: engine.SourceSurface, Scope: engine.ScopeMachine, Home: home},
			{Adapter: engine.SourceSurface, Scope: engine.ScopeProject, Root: home, Home: home},
		},
		IncludeTestKeys: true, Deterministic: true,
	})
	if len(rep.Findings) != 1 {
		t.Fatalf("findings = %d", len(rep.Findings))
	}
	locs := map[string]int{}
	for _, l := range rep.Findings[0].Locations {
		locs[l.Path]++
	}
	if len(locs) != 2 || locs["~/.npmrc"] != 1 || locs["~/.zsh_history"] != 1 {
		t.Errorf("locations = %v, want ~/.npmrc and ~/.zsh_history once each", locs)
	}
	if rep.Meta.FilesScanned != 2 {
		t.Errorf("files_scanned = %d, want 2 (each file read once)", rep.Meta.FilesScanned)
	}
}
