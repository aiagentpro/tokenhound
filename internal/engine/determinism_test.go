package engine_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/aiagentpro/tokenhound/docs/schema"
	"github.com/aiagentpro/tokenhound/internal/engine"
	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/model"
	"github.com/aiagentpro/tokenhound/pkg/report"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// corpusSeed is the keygen seed of the determinism corpus; the golden depends on it.
const corpusSeed = 41

var corpusDay0 = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func corpusKey(t *testing.T, provider string) string {
	t.Helper()
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	k, err := keygen.Key(reg, provider, corpusSeed)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func corpusWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// corpus is a generated fixture covering every v1.0 source.
type corpus struct {
	root, home string
	stdin      string
	keys       []string
}

const corpusMaxFileBytes = 64 << 10

// buildCorpus writes a git repository (history with a deleted key, a staged key, a
// working tree with a notebook, a corrupt notebook, a .env, a CRLF file, a binary blob
// and an oversize file) and a fake home with agent surfaces. Keys are generated.
func buildCorpus(t *testing.T) corpus {
	t.Helper()
	r := gitxtest.New(t)
	openai, anthropic, groq := corpusKey(t, "openai"), corpusKey(t, "anthropic"), corpusKey(t, "groq")
	xai, hf, deepseek := corpusKey(t, "xai"), corpusKey(t, "huggingface"), corpusKey(t, "deepseek")
	perplexity, openrouter := corpusKey(t, "perplexity"), corpusKey(t, "openrouter")
	c := corpus{root: r.Dir, home: t.TempDir(), keys: []string{openai, anthropic, groq, xai, hf, deepseek, perplexity, openrouter}}

	r.Write("README.md", "# corpus\n")
	r.Write("old/secret.txt", "token = "+openai+"\n")
	r.Git("add", "README.md", "old/secret.txt")
	r.GitAs("Alice Example", corpusDay0, "commit", "-q", "-m", "add")
	r.Git("rm", "-q", "old/secret.txt")
	r.GitAs("Bob Example", corpusDay0.Add(24*time.Hour), "commit", "-q", "-m", "remove")
	r.Git("remote", "add", "origin", "https://example.invalid/acme/corpus.git")

	// Working tree: ordering traps (upper case before lower case), CRLF, a notebook, a
	// corrupt notebook, a .env that the project surface also reads, a binary blob, an
	// oversize file.
	r.Write("B.txt", "key: "+anthropic+"\n")
	r.Write("a.txt", "key: "+anthropic+"\n")
	r.Write("sub/dir/z.txt", "x\r\ny = "+groq+"\r\n")
	r.Write(".env", "OPENAI_API_KEY="+openai+"\n")
	nb, err := json.Marshal(map[string]any{"nbformat": 4, "cells": []any{
		map[string]any{"cell_type": "code", "source": []string{"x = 1\n", "k = '" + xai + "'\n"}, "outputs": []any{
			map[string]any{"output_type": "stream", "text": []string{"\x1b[31m" + hf + "\x1b[0m\n"}},
			map[string]any{"output_type": "display_data", "data": map[string]any{"image/png": strings.Repeat("iVBOR", 40)}},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	r.Write("nb/analysis.ipynb", string(nb))
	r.Write("nb/broken.ipynb", `{"cells": [{"source": "broken `+deepseek)
	r.Write("big.txt", strings.Repeat("filler line\n", 10000)+"k="+perplexity+"\n")
	corpusWrite(t, filepath.Join(r.Dir, "bin", "blob.bin"), append([]byte("MZ\x00\x01"), bytes.Repeat([]byte{0xff, 0x00}, 100)...))
	r.Write("staged.txt", "staged = "+openrouter+"\n")
	r.Git("add", "staged.txt")

	// Surfaces: machine (home) and project (root).
	corpusWrite(t, filepath.Join(c.home, ".zsh_history"), []byte(": 1700000000:0;export OPENAI_API_KEY="+openai+"\n"))
	corpusWrite(t, filepath.Join(c.home, ".claude", "settings.json"), []byte(`{"env": {"ANTHROPIC_API_KEY": "`+anthropic+`"}}`))
	corpusWrite(t, filepath.Join(r.Dir, ".claude", "settings.local.json"), []byte(`{"env": {"GROQ_API_KEY": "`+groq+`"}}`))
	c.stdin = "from stdin: " + hf + "\n"
	return c
}

// corpusConfig is the scan of the whole corpus: working tree, stdin, history, staged,
// machine and project surfaces.
func (c corpus) config(workers int, reverse bool) engine.Config {
	specs := []engine.SourceSpec{
		{Adapter: engine.SourceFS, Path: c.root},
		{Adapter: engine.SourceStdin, Name: "-", Reader: strings.NewReader(c.stdin)},
		{Adapter: engine.SourceGitHistory, Path: c.root},
		{Adapter: engine.SourceGitStaged, Path: c.root},
		{Adapter: engine.SourceSurface, Scope: engine.ScopeMachine, Home: c.home},
		{Adapter: engine.SourceSurface, Scope: engine.ScopeProject, Root: c.root, Home: c.home},
	}
	if reverse {
		slices.Reverse(specs)
	}
	return engine.Config{
		Sources: specs, IncludeTestKeys: true, Deterministic: true, Workers: workers,
		Now: corpusDay0.Add(10 * 24 * time.Hour), MaxFileBytes: corpusMaxFileBytes,
	}
}

func runCorpus(t *testing.T, cfg engine.Config) (*model.Report, []string) {
	t.Helper()
	run, err := engine.Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for e := range run.Events() {
		events = append(events, fmt.Sprintf("%+v", e))
	}
	return run.Wait(), events
}

func renderJSON(t *testing.T, rep *model.Report) string {
	t.Helper()
	var b bytes.Buffer
	if err := report.Render(&b, "json", rep); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func reportSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema.ReportV1))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	if err := c.AddResource(schema.ReportV1ID, doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile(schema.ReportV1ID)
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

// TestDeterministicCorpusGolden scans the generated corpus twice with --deterministic
// (and once more with one worker and the sources in the opposite order) and requires
// byte-identical JSON, equal to the committed golden. Paths in the output are forward
// slash, relative or home-relative; no temporary directory leaks into it; output is LF
// only. The golden is rewritten with -update.
func TestDeterministicCorpusGolden(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a git repository")
	}
	c := buildCorpus(t)
	first, _ := runCorpus(t, c.config(0, false))
	got := renderJSON(t, first)

	// A second run needs fresh readers; the files are unchanged.
	second, _ := runCorpus(t, c.config(0, false))
	if again := renderJSON(t, second); again != got {
		t.Errorf("two runs differ:\n%s\n---\n%s", got, again)
	}
	third, _ := runCorpus(t, c.config(1, true))
	if other := renderJSON(t, third); other != got {
		t.Errorf("one worker with reversed sources differs:\n%s\n---\n%s", got, other)
	}

	inst, err := jsonschema.UnmarshalJSON(strings.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	if err := reportSchema(t).Validate(inst); err != nil {
		t.Errorf("corpus report does not validate: %v", err)
	}
	// Fix plan purge lines are regexes and hold backslashes by design; every other
	// part of the report must not.
	noPlans := *first
	noPlans.Findings = slices.Clone(first.Findings)
	for i := range noPlans.Findings {
		noPlans.Findings[i].FixPlan = nil
	}
	if strings.Contains(got, "\r") || strings.Contains(renderJSON(t, &noPlans), `\\`) {
		t.Error("the report holds a carriage return or a backslash path")
	}
	for _, f := range first.Findings {
		if f.FixPlan == nil {
			t.Errorf("%s has no fix plan", f.ID)
			continue
		}
		for _, s := range f.FixPlan.Steps {
			for _, l := range s.Locations {
				if strings.Contains(l.Path, `\`) {
					t.Errorf("%s: fix step location path %q holds a backslash", f.ID, l.Path)
				}
			}
		}
	}
	for _, dir := range []string{c.root, c.home, filepath.ToSlash(c.root), filepath.ToSlash(c.home)} {
		if strings.Contains(got, dir) {
			t.Errorf("the report leaks the temporary directory %q", dir)
		}
	}
	for _, k := range c.keys {
		if strings.Contains(got, k) {
			t.Errorf("the report holds a full key")
		}
	}
	// Every source of the corpus contributed.
	for _, want := range []string{`"kind": "file"`, `"kind": "stdin"`, `"kind": "commit"`, `"kind": "staged"`, `"kind": "surface"`,
		`"kind": "notebook"`, `"binary_skipped": 1`, `"code": "file_too_large"`, `"code": "notebook_parse_failed"`, `"surfaces_checked"`} {
		if !strings.Contains(got, want) {
			t.Errorf("the corpus report lacks %s", want)
		}
	}

	golden := filepath.Join("testdata", "determinism", "report.golden.json")
	if f := flag.Lookup("update"); f != nil && f.Value.String() == "true" {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("missing golden %s; run go test ./internal/engine/ -run TestDeterministicCorpusGolden -update", golden)
	}
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("report differs from %s (run with -update if the change is intended):\n%s", golden, got)
	}
}
