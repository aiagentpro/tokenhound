package engine_test

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/engine"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/report"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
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
	for where, s := range outputs {
		for _, k := range keys {
			for i := 0; i+11 <= len(k); i++ {
				if strings.Contains(s, k[i:i+11]) {
					t.Errorf("%s leaks key substring %q", where, k[i:i+11])
					break
				}
			}
		}
		for _, content := range []string{"set up the project please", "Reading the env file", "bedrock-mcp", "numStartups", "this line is not json"} {
			if strings.Contains(s, content) {
				t.Errorf("%s shows file content %q", where, content)
			}
		}
	}
}
