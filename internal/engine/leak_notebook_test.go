package engine_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

// TestLeakNotebookWorkingTree scans a notebook (keys in a source, a stream output and
// an ANSI traceback) and a corrupt notebook in the working tree and requires that no
// key substring of more than 10 characters, and no notebook text, reaches the JSON
// Report, the terminal summary, the warnings, the events or a debug log.
func TestLeakNotebookWorkingTree(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, id := range []string{"openai", "huggingface", "groq", "anthropic"} {
		k, err := keygen.Key(reg, id, 23)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}
	nb, err := json.Marshal(map[string]any{"cells": []any{
		map[string]any{"source": []string{"intro line\n", "client = '" + keys[0] + "'\n"}},
		map[string]any{"source": "x", "outputs": []any{map[string]any{"text": []string{"visible words\n", keys[1] + "\n"}}}},
		map[string]any{"source": "y", "outputs": []any{map[string]any{"traceback": []string{"\x1b[31m" + keys[2] + "\x1b[0m"}}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, content := range map[string]string{
		"good.ipynb": string(nb),
		"bad.ipynb":  `{"cells": [{"source": "corrupt words ` + keys[3],
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	run, err := engine.Start(context.Background(), engine.Config{
		Sources:         []engine.SourceSpec{{Adapter: engine.SourceFS, Path: dir}},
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
	if len(rep.Findings) != 4 || len(rep.Warnings) != 1 || rep.Warnings[0].Code != "notebook_parse_failed" {
		t.Fatalf("corpus gave %d findings and warnings %+v", len(rep.Findings), rep.Warnings)
	}
	outputs := map[string]string{"events": strings.Join(events, "\n"), "log": logs.String(), "warnings": fmt.Sprintf("%+v", rep.Warnings)}
	for _, format := range []string{"json", "terminal"} {
		var b bytes.Buffer
		if err := report.Render(&b, format, rep); err != nil {
			t.Fatal(err)
		}
		outputs[format] = b.String()
	}
	if !strings.Contains(outputs["json"], `"kind": "notebook"`) {
		t.Errorf("the JSON report lacks the notebook location:\n%s", outputs["json"])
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
		for _, content := range []string{"intro line", "visible words", "corrupt words"} {
			if strings.Contains(s, content) {
				t.Errorf("%s shows notebook text %q", where, content)
			}
		}
	}
}
