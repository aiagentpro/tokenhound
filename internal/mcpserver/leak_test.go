package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

// leakCorpus writes a key of every registry detector (three seeds each) into a new git
// repository, plus a key committed then removed (history) and a staged key that was
// overwritten in the working tree, and a home directory with a Claude Code settings
// file holding a key. It returns the repository, the home directory and the secret
// part of every key.
func leakCorpus(t *testing.T) (repo, home string, keys []string) {
	t.Helper()
	r := reg(t)
	g := gitxtest.New(t)
	day := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	add := func(id string, seed uint64) string {
		k := testKey(t, id, seed)
		keys = append(keys, k)
		return k
	}
	g.Write("history/old.env", "OPENAI_API_KEY="+add("openai", 201)+"\n")
	g.Commit("add config", "Ann Lee", day)
	g.Remove("history/old.env")
	g.Commit("remove config", "Ann Lee", day.Add(time.Hour))
	g.Write("staged.env", "ANTHROPIC_API_KEY="+add("anthropic", 202)+"\n")
	g.Stage("staged.env")
	g.Write("staged.env", "removed after staging\n")

	var all strings.Builder
	for _, d := range r.Detectors() {
		for seed := uint64(1); seed <= 3; seed++ {
			k, err := keygen.Key(r, d.ID, seed)
			if err != nil {
				t.Fatalf("%s seed %d: %v", d.ID, seed, err)
			}
			keys = append(keys, k)
			name := strings.NewReplacer(".", "_", "-", "_").Replace(d.ID) + "_" + strconv.FormatUint(seed, 10)
			writeFile(t, g.Dir, "keys/"+name+".env", "# "+name+"\nAPI_KEY="+k+"\n")
			all.WriteString(`{"token": "` + k + `"}` + "\n")
		}
	}
	writeFile(t, g.Dir, "keys/all.json", all.String())
	writeFile(t, g.Dir, ".tokenhound-ignore", "path:suppressed/**\n")
	writeFile(t, g.Dir, "suppressed/k.env", "OPENAI_API_KEY="+add("openai", 205)+"\n")
	writeFile(t, g.Dir, "src/inline.py", "K = \""+add("anthropic", 206)+"\"  # tokenhound:allow\n")

	home = t.TempDir()
	writeFile(t, home, ".claude/settings.json", `{"env": {"OPENAI_API_KEY": "`+add("openai", 207)+`"}}`)
	return g.Dir, home, secretParts(t, keys)
}

// secretParts reduces each key to its secret capture group when its detector has one
// (the part a redacted form is built from).
func secretParts(t *testing.T, keys []string) []string {
	t.Helper()
	dets := reg(t).Detectors()
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		s := k
		for _, d := range dets {
			sg := d.Pattern.SecretGroup
			if sg == 0 {
				continue
			}
			if m := d.FindAllSubmatchIndex([]byte(k), 1); len(m) == 1 && 2*sg+1 < len(m[0]) && m[0][2*sg] >= 0 {
				s = k[m[0][2*sg]:m[0][2*sg+1]]
				break
			}
		}
		out = append(out, s)
	}
	return out
}

// syncBuffer is a goroutine-safe log sink.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) Bytes() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Clone(s.b.Bytes())
}

// TestLeakMCP is the AD-3 gate of the MCP server: over a corpus with a key of every
// registry detector, every tool's whole result (text, image and structured content),
// every progress notification and the debug log hold no more of any key than its
// redacted form, raw or encoded.
func TestLeakMCP(t *testing.T) {
	needsRealTransport(t)
	repo, home, secrets := leakCorpus(t)
	t.Setenv("HOME", home)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
	}
	e := newEnv(t)
	e.interval = time.Millisecond
	var logs syncBuffer
	cfg := e.config()
	cfg.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	var mu sync.Mutex
	var progress []string
	cs := connect(t, New(cfg), clientOpts{roots: []string{repo}, progress: func(p *mcp.ProgressNotificationParams) {
		b, _ := json.Marshal(p)
		mu.Lock()
		progress = append(progress, string(b))
		mu.Unlock()
	}})

	keys := leakcheck.Keys(secrets...)
	var hits []string
	checked := map[string]int{}
	check := func(label string, res *mcp.CallToolResult) {
		t.Helper()
		if res.IsError {
			t.Fatalf("%s: error result %q", label, text(res))
		}
		b, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range leakcheck.CheckOutput("mcp", label, b, keys) {
			hits = append(hits, h.String())
		}
		for _, c := range res.Content {
			if img, ok := c.(*mcp.ImageContent); ok {
				for _, h := range leakcheck.CheckOutput("card", label+" image", img.Data, keys) {
					hits = append(hits, h.String())
				}
			}
		}
		checked[strings.Fields(label)[0]]++
	}
	run := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		b, _ := json.Marshal(args)
		label := name + " " + string(b)
		p := &mcp.CallToolParams{Name: name, Arguments: args}
		p.SetProgressToken(label)
		res, err := cs.CallTool(context.Background(), p)
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		check(label, res)
		return res
	}
	// tools exercises every read tool over the session's last Report.
	tools := func(ids []string) {
		run(toolVerifyStatus, map[string]any{})
		run(toolVerifyStatus, map[string]any{"ids": ids})
		for _, id := range ids {
			run(toolFixPlan, map[string]any{"id": id})
		}
		for _, f := range []string{"json", "sarif", "badge", "card"} {
			run(toolReport, map[string]any{"format": f})
		}
	}

	// The verified scan with history, staged changes and agent surfaces.
	res := run(toolScan, map[string]any{"history": true, "staged": true, "agents": true})
	var sr ScanResult
	structured(t, res, &sr)
	if sr.Live == 0 || sr.Dead == 0 || sr.Unverified == 0 || sr.Suppressed == 0 {
		t.Fatalf("corpus covers live=%d dead=%d unverified=%d suppressed=%d", sr.Live, sr.Dead, sr.Unverified, sr.Suppressed)
	}
	// Every finding, suppressed ones included, gets its fix plan.
	rep := run(toolReport, map[string]any{"format": "json"})
	keys = leakcheck.IDsFromReport([]byte(text(rep)), secrets)
	var full struct {
		Findings []struct {
			ID string `json:"id"`
		} `json:"findings"`
	}
	if err := json.Unmarshal([]byte(text(rep)), &full); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, f := range full.Findings {
		ids = append(ids, f.ID)
	}
	tools(ids)
	run(toolVerifyStatus, map[string]any{"refresh": true})

	// Offline and new-only scans.
	for _, args := range []map[string]any{{"verify": false}, {"new_only": true, "verify": false}} {
		run(toolScan, args)
		tools(ids[:min(3, len(ids))])
	}

	mu.Lock()
	defer mu.Unlock()
	for i, p := range progress {
		for _, h := range leakcheck.CheckOutput("mcp-progress", strconv.Itoa(i), []byte(p), keys) {
			hits = append(hits, h.String())
		}
	}
	for _, h := range leakcheck.CheckOutput("mcp-log", "stderr", logs.Bytes(), keys) {
		hits = append(hits, h.String())
	}
	for _, h := range hits {
		t.Error(h)
	}
	for _, tool := range []string{toolScan, toolVerifyStatus, toolFixPlan, toolReport} {
		if checked[tool] == 0 {
			t.Errorf("tool %s was not checked", tool)
		}
	}
	if len(progress) == 0 {
		t.Error("no progress notification was captured")
	}
	if len(logs.Bytes()) == 0 {
		t.Error("no debug log was captured")
	}
	if _, err := os.Stat(filepath.Join(repo, "tokenhound.json")); err == nil {
		t.Error("a report file was written to the repository")
	}
}
