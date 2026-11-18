package engine_test

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/engine"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/report"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

// TestLeakSurfaceScan scans a fake home with generated keys in every Claude Code file
// type (including a corrupt transcript line, which gives a warning) and requires that
// no key substring of more than 10 characters, and no file content, reaches the JSON
// Report, the terminal summary, the warnings, the events or a debug log.
func TestLeakSurfaceScan(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	const seed = 17
	home := t.TempDir()
	src := filepath.Join("testdata", "surfaces", "home")
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".tmpl") {
			return err
		}
		tmpl, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		text, err := keygen.Expand(reg, string(tmpl), seed)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		out := filepath.Join(home, strings.TrimSuffix(rel, ".tmpl"))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, []byte(text), 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, id := range []string{"openai", "anthropic", "groq", "openrouter", "xai", "huggingface", "deepseek", "perplexity"} {
		k, err := keygen.Key(reg, id, seed)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}
	for _, part := range []string{"access_key_id", "secret_access_key"} {
		k, err := keygen.KeyPart(reg, "aws", part, seed)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}

	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	run, err := engine.Start(context.Background(), engine.Config{
		Sources:         []engine.SourceSpec{{Adapter: engine.SourceSurface, Scope: engine.ScopeMachine, Home: home}},
		IncludeTestKeys: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for e := range run.Events() {
		events = append(events, fmt.Sprintf("%+v", e))
	}
	rep := run.Wait()
	if len(rep.Findings) < 8 || len(rep.Warnings) == 0 {
		t.Fatalf("corpus gave %d findings and %d warnings", len(rep.Findings), len(rep.Warnings))
	}
	outputs := map[string]string{"events": strings.Join(events, "\n"), "log": logs.String(), "warnings": fmt.Sprintf("%+v", rep.Warnings)}
	for _, format := range []string{"json", "terminal"} {
		var b bytes.Buffer
		if err := report.Render(&b, format, rep); err != nil {
			t.Fatal(err)
		}
		outputs[format] = b.String()
	}
	if !strings.Contains(outputs["terminal"], "claude-code") && !strings.Contains(outputs["terminal"], "~/.claude") {
		t.Errorf("terminal summary does not show the surface location:\n%s", outputs["terminal"])
	}
	assertNoKeyLeak(t, outputs, keys)
	for where, s := range outputs {
		for _, content := range []string{"set up the project please", "Reading the env file", "bedrock-mcp", "numStartups", "this line is not json"} {
			if strings.Contains(s, content) {
				t.Errorf("%s shows file content %q", where, content)
			}
		}
	}
}

// assertNoKeyLeak fails once per place an output holds more of a key than its
// redacted form (raw or encoded); the message names the output, offset and encoding,
// never the key text.
func assertNoKeyLeak(t *testing.T, outputs map[string]string, keys []string) {
	t.Helper()
	ks := leakcheck.Keys(keys...)
	for _, where := range slices.Sorted(maps.Keys(outputs)) {
		for _, h := range leakcheck.Check("engine", where, []byte(outputs[where]), ks) {
			t.Errorf("%s", h)
		}
	}
}

// expandTree expands every *.tmpl below dir into out without the suffix.
func expandTree(t *testing.T, reg *registry.Registry, src, out string, seed uint64) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".tmpl") {
			return err
		}
		tmpl, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		text, err := keygen.Expand(reg, string(tmpl), seed)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		dst := filepath.Join(out, strings.TrimSuffix(rel, ".tmpl"))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, []byte(text), 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestLeakNotebookAndMCPScan scans MCP configs (Gemini CLI, Windsurf, Jupyter config)
// under a fake home and a notebook checkpoint (plus a corrupt one, which warns) under a
// project root, and requires that no key substring of more than 10 characters, and no
// notebook or config text, reaches the JSON Report, the terminal summary, the warnings,
// the events or a debug log.
func TestLeakNotebookAndMCPScan(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	const seed = 17
	home, root := t.TempDir(), t.TempDir()
	expandTree(t, reg, filepath.Join("testdata", "surfaces", "desktop"), home, seed)
	expandTree(t, reg, filepath.Join("testdata", "surfaces", "desktopproject"), root, seed)
	corrupt := filepath.Join(root, "bad", ".ipynb_checkpoints", "bad-checkpoint.ipynb")
	if err := os.MkdirAll(filepath.Dir(corrupt), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(corrupt, []byte(`{"cells": [{"source": "corrupt notebook text`), 0o600); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, id := range []string{"openai", "anthropic", "groq", "openrouter", "xai", "huggingface", "deepseek", "perplexity", "together"} {
		k, err := keygen.Key(reg, id, seed)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}

	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	run, err := engine.Start(context.Background(), engine.Config{
		Sources: []engine.SourceSpec{
			{Adapter: engine.SourceSurface, Scope: engine.ScopeMachine, Home: home},
			{Adapter: engine.SourceSurface, Scope: engine.ScopeProject, Root: root, Home: home},
		},
		IncludeTestKeys: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for e := range run.Events() {
		events = append(events, fmt.Sprintf("%+v", e))
	}
	rep := run.Wait()
	if len(rep.Findings) < 5 || len(rep.Warnings) != 1 {
		t.Fatalf("corpus gave %d findings and %d warnings", len(rep.Findings), len(rep.Warnings))
	}
	outputs := map[string]string{"events": strings.Join(events, "\n"), "log": logs.String(), "warnings": fmt.Sprintf("%+v", rep.Warnings)}
	for _, format := range []string{"json", "terminal"} {
		var b bytes.Buffer
		if err := report.Render(&b, format, rep); err != nil {
			t.Fatal(err)
		}
		outputs[format] = b.String()
	}
	if !strings.Contains(outputs["json"], `"cell": 3`) {
		t.Errorf("the JSON report lacks the notebook cell:\n%s", outputs["json"])
	}
	assertNoKeyLeak(t, outputs, keys)
	for where, s := range outputs {
		for _, content := range []string{"client_key", "first line", "corrupt notebook text", "mcp.example.invalid"} {
			if strings.Contains(s, content) {
				t.Errorf("%s shows file content %q", where, content)
			}
		}
	}
}
