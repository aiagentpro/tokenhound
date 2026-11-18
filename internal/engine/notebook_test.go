package engine

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

// notebookJSON builds nbformat JSON from cells.
func notebookJSON(t *testing.T, cells ...any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"nbformat": 4, "metadata": map[string]any{}, "cells": cells})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func codeCell(source any, outputs ...any) map[string]any {
	return map[string]any{"cell_type": "code", "source": source, "outputs": outputs}
}

func streamOut(lines ...string) map[string]any {
	return map[string]any{"output_type": "stream", "name": "stdout", "text": lines}
}

func fsSpec(dir string) SourceSpec { return SourceSpec{Adapter: SourceFS, Path: dir} }

func nbLocs(rep *model.Report) []string {
	var out []string
	for _, f := range rep.Findings {
		for _, l := range f.Locations {
			out = append(out, fmt.Sprintf("%s kind=%s path=%s cell=%d line=%d", f.Provider, l.Kind, l.Path, l.Cell, l.Line))
		}
	}
	for _, w := range rep.Warnings {
		out = append(out, fmt.Sprintf("warning %s %s %s", w.Code, w.Location, w.DetailCode))
	}
	sort.Strings(out)
	return out
}

// TestNotebookWorkingTreeGolden scans a notebook with keys in a cell source (array and
// string forms), in a stream output, in an ANSI coloured traceback and in a text/plain
// result, next to odd cells that keep their index. Every finding is a notebook location
// with the 1-based cell and the line within the source or the outputs.
func TestNotebookWorkingTreeGolden(t *testing.T) {
	openai, hf, groq, xai := genKey(t, "openai", 31), genKey(t, "huggingface", 31), genKey(t, "groq", 31), genKey(t, "xai", 31)
	nb := notebookJSON(t,
		codeCell([]string{"import os\n"}),
		42,
		codeCell([]string{"import os\n", "client = '" + openai + "'\n", "print(1)"}),
		map[string]any{"cell_type": "markdown", "source": "just text\nstill text"},
		codeCell("x = 1", streamOut("first\n", "token: "+hf+"\n")),
		codeCell("y = 2", map[string]any{"output_type": "error", "traceback": []string{"Trace", "\x1b[0;31m" + groq + "\x1b[0m"}}),
		codeCell("z = 3\nw = '"+xai+"'"),
	)
	dir := writeTree(t, map[string]string{"nb/work.ipynb": nb, "other.txt": "nothing\n"})
	rep, events := run(t, Config{Sources: []SourceSpec{fsSpec(dir)}, IncludeTestKeys: true, Deterministic: true})
	data := validate(t, rep)
	got := strings.Join(nbLocs(rep), "\n") + "\n"
	for _, out := range []string{got, string(data), fmt.Sprint(events)} {
		if w, ok := leaked(out, []string{openai, hf, groq, xai}); ok {
			t.Fatalf("output holds key substring %q", w)
		}
	}
	checkGolden(t, "notebook-tree.golden", got)
	for _, f := range rep.Findings {
		for _, l := range f.Locations {
			if l.Kind != model.LocationNotebook {
				t.Errorf("%s has a %s location", f.Provider, l.Kind)
			}
		}
	}
}

// TestNotebookCorruptFallsBack: a truncated notebook is scanned as plain text, the key
// is a file location and exactly one notebook_parse_failed warning names the file.
func TestNotebookCorruptFallsBack(t *testing.T) {
	key := genKey(t, "openai", 32)
	dir := writeTree(t, map[string]string{"bad.ipynb": `{"cells": [{"source": ["k = '` + key + `'\n"], "outputs": [`})
	rep, _ := run(t, Config{Sources: []SourceSpec{fsSpec(dir)}, IncludeTestKeys: true, Deterministic: true})
	validate(t, rep)
	got := nbLocs(rep)
	want := []string{"openai kind=file path=bad.ipynb cell=0 line=1", "warning notebook_parse_failed bad.ipynb parse_error"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestNotebookImageHeavy: an image payload far over the file limit costs nothing: the
// key elsewhere is found and no file_too_large warning appears. The same notebook as a
// jupyter checkpoint is read by the surface the same way. A raw file over 8 times the
// limit is skipped.
func TestNotebookImageHeavy(t *testing.T) {
	key := genKey(t, "openai", 33)
	const limit = 4096
	img := strings.Repeat("QUFB", 3*limit/4) // 3x the limit of image data
	nb := notebookJSON(t,
		codeCell("a = 1", map[string]any{"output_type": "display_data", "data": map[string]any{"image/png": img, "text/plain": "<Figure>"}}),
		codeCell("k = '"+key+"'"))
	dir := writeTree(t, map[string]string{
		"img.ipynb": nb,
		"p/.ipynb_checkpoints/img-checkpoint.ipynb": nb,
	})
	rep, _ := run(t, Config{Sources: []SourceSpec{fsSpec(dir), {Adapter: SourceSurface, Scope: ScopeProject, Root: dir}}, IncludeTestKeys: true, Deterministic: true, MaxFileBytes: limit})
	validate(t, rep)
	got := strings.Join(nbLocs(rep), "\n")
	want := "openai kind=notebook path=img.ipynb cell=2 line=1\nopenai kind=surface path=p/.ipynb_checkpoints/img-checkpoint.ipynb cell=2 line=1"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	huge := notebookJSON(t, codeCell("k = '"+key+"'"), map[string]any{"pad": strings.Repeat("A", 8*limit)})
	dir = writeTree(t, map[string]string{"huge.ipynb": huge})
	rep, _ = run(t, Config{Sources: []SourceSpec{fsSpec(dir)}, IncludeTestKeys: true, Deterministic: true, MaxFileBytes: limit})
	if got := strings.Join(nbLocs(rep), "\n"); got != "warning file_too_large huge.ipynb size_limit" {
		t.Errorf("over the raw cap: %s", got)
	}
}

// TestNotebookMergesWithSurface: a checkpoint notebook read by both the working tree
// and the jupyter surface gives one location per cell and line, of kind surface.
func TestNotebookMergesWithSurface(t *testing.T) {
	key := genKey(t, "openai", 34)
	nb := notebookJSON(t, codeCell("a"), codeCell([]string{"x = 1\n", "k = '" + key + "'\n"}))
	dir := writeTree(t, map[string]string{"a/.ipynb_checkpoints/x-checkpoint.ipynb": nb})
	specs := [][]SourceSpec{
		{fsSpec(dir), {Adapter: SourceSurface, Scope: ScopeProject, Root: dir}},
		{{Adapter: SourceSurface, Scope: ScopeProject, Root: dir}, fsSpec(dir)},
	}
	for i, s := range specs {
		rep, _ := run(t, Config{Sources: s, IncludeTestKeys: true, Deterministic: true})
		validate(t, rep)
		if got := strings.Join(nbLocs(rep), "\n"); got != "openai kind=surface path=a/.ipynb_checkpoints/x-checkpoint.ipynb cell=2 line=2" {
			t.Errorf("order %d: %s", i, got)
		}
	}
}
