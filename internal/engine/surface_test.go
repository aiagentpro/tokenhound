package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/model"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// surfaceSeed is the keygen seed of the surface fixtures; the golden depends on it.
const surfaceSeed = 17

// expandSurfaceTree expands every *.tmpl below testdata/surfaces/<name> into a new
// directory (without the .tmpl suffix) and returns it with every raw key and key part
// the templates produce.
func expandSurfaceTree(t *testing.T, name string) (dir string, keys []string) {
	t.Helper()
	reg := defaultRegistry(t)
	src := filepath.Join("testdata", "surfaces", name)
	dir = t.TempDir()
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".tmpl") {
			return err
		}
		tmpl, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		text, err := keygen.Expand(reg, string(tmpl), surfaceSeed)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		rel, _ := filepath.Rel(src, p)
		out := filepath.Join(dir, strings.TrimSuffix(rel, ".tmpl"))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, []byte(text), 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	keys = surfaceKeys(t)
	return dir, keys
}

// surfaceKeys returns every key the surface fixtures use.
func surfaceKeys(t *testing.T) []string {
	t.Helper()
	reg := defaultRegistry(t)
	var keys []string
	for _, id := range []string{"openai", "anthropic", "groq", "openrouter", "xai", "huggingface", "deepseek", "perplexity", "together"} {
		k, err := keygen.Key(reg, id, surfaceSeed)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}
	for _, part := range []string{"access_key_id", "secret_access_key"} {
		k, err := keygen.KeyPart(reg, "aws", part, surfaceSeed)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}
	return keys
}

func machineSpec(home string) SourceSpec {
	return SourceSpec{Adapter: SourceSurface, Scope: ScopeMachine, Home: home}
}

func skipUnlessUnix(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the golden fixtures use the macOS and Linux path lists; Windows resolution is covered by the pure path tests")
	}
}

// surfaceLines renders findings and warnings without any key material, sorted.
func surfaceLines(rep *model.Report) string {
	var lines []string
	for _, f := range rep.Findings {
		for _, l := range f.Locations {
			lines = append(lines, fmt.Sprintf("%s %s conf=%s reason=%s | target=%s:%s:%s kind=%s path=%s line=%d surface=%s field=%s",
				f.Provider, f.Detector, f.Confidence, f.StatusReason,
				l.Target.Kind, l.Target.ID, l.Target.Visibility, l.Kind, l.Path, l.Line, l.SurfaceID, l.Field))
		}
	}
	for _, w := range rep.Warnings {
		lines = append(lines, fmt.Sprintf("warning %s %s %s", w.Code, w.Location, w.DetailCode))
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n") + "\n"
}

func checkGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s; run go test ./internal/engine/ -run %s -update", path, t.Name())
	}
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("%s mismatch:\ngot:\n%s\nwant:\n%s", path, got, want)
	}
}

// TestSurfaceMachineGolden scans a fake home with every Claude Code file type and
// pins, per finding, the surface Location: target, path, line and field.
func TestSurfaceMachineGolden(t *testing.T) {
	skipUnlessUnix(t)
	home, keys := expandSurfaceTree(t, "home")
	rep, events := run(t, Config{Sources: []SourceSpec{machineSpec(home)}, IncludeTestKeys: true, Deterministic: true})
	data := validate(t, rep)
	got := surfaceLines(rep)
	for _, out := range []string{got, string(data), fmt.Sprint(events)} {
		if w, ok := leaked(out, keys); ok {
			t.Fatalf("output holds key substring %q", w)
		}
	}
	checkGolden(t, "surfaces-machine.golden", got)
	if strings.Contains(string(data), home) {
		t.Error("the report holds the absolute home path")
	}
}

// TestSurfaceAllowlistIsScannedWhole: a key inside a permissions.allow[] command string
// is found with the concrete array index as its field.
func TestSurfaceAllowlistIsScannedWhole(t *testing.T) {
	home, _ := expandSurfaceTree(t, "home")
	rep, _ := run(t, Config{Sources: []SourceSpec{machineSpec(home)}, IncludeTestKeys: true})
	for _, f := range rep.Findings {
		for _, l := range f.Locations {
			if l.Field == "permissions.allow[2]" {
				if f.Provider != "openai" || l.Line != 6 || l.SurfaceID != "claude-code" || l.Path != "~/.claude/settings.json" {
					t.Errorf("allowlist location = %+v on %s", l, f.Provider)
				}
				return
			}
		}
	}
	t.Error("no finding at permissions.allow[2]")
}

// TestSurfacePairing: both parts of a credential in one MCP env block pair; parts
// split across two servers do not.
func TestSurfacePairing(t *testing.T) {
	home, _ := expandSurfaceTree(t, "home")
	rep, _ := run(t, Config{Sources: []SourceSpec{machineSpec(home)}, IncludeTestKeys: true, Adapters: Adapters{Verify: "test-parts"}})
	var paired *model.Finding
	for i, f := range rep.Findings {
		if f.Detector == "aws.access-key-id" {
			paired = &rep.Findings[i]
		}
	}
	if paired == nil {
		t.Fatal("no aws finding in the env block")
	}
	if paired.Confidence == model.ConfidenceLow || paired.StatusReason == "unpaired" {
		t.Errorf("same-block parts did not pair: confidence=%s reason=%s", paired.Confidence, paired.StatusReason)
	}
	if l := paired.Locations[0]; l.Field != "mcpServers.bedrock.env" || l.Line != 8 {
		t.Errorf("paired location = %+v", l)
	}

	split, _ := expandSurfaceTree(t, "splithome")
	rep, _ = run(t, Config{Sources: []SourceSpec{machineSpec(split)}, IncludeTestKeys: true})
	n := 0
	for _, f := range rep.Findings {
		if f.Provider != "aws" {
			continue
		}
		n++
		if f.Confidence != model.ConfidenceLow || f.StatusReason != "unpaired" {
			t.Errorf("split parts paired: confidence=%s reason=%s", f.Confidence, f.StatusReason)
		}
	}
	if n != 1 {
		t.Errorf("split fixture gave %d aws findings, want the unpaired primary only", n)
	}
}

func TestSurfaceProjectScope(t *testing.T) {
	root, keys := expandSurfaceTree(t, "project")
	mustWrite(t, filepath.Join(root, ".git", "config"), "[remote \"origin\"]\n\turl = git@github.com:acme/app.git\n")
	rep, _ := run(t, Config{Sources: []SourceSpec{{Adapter: SourceSurface, Scope: ScopeProject, Root: root}}, IncludeTestKeys: true, Deterministic: true})
	data := validate(t, rep)
	if len(rep.Findings) != 1 {
		t.Fatalf("findings = %d, want 1: %s", len(rep.Findings), surfaceLines(rep))
	}
	l := rep.Findings[0].Locations[0]
	l.Column = 0 // detect reports the column inside the chunk, which is not the file column
	want := model.Location{
		Target: model.Target{Kind: model.TargetRepo, ID: "github.com/acme/app", Visibility: model.VisibilityUnknown},
		Kind:   model.LocationSurface, Path: "sub/.claude/settings.local.json", Line: 3,
		SurfaceID: "claude-code", Field: "env",
	}
	if l != want {
		t.Errorf("location = %+v, want %+v", l, want)
	}
	if w, ok := leaked(string(data), keys); ok {
		t.Errorf("report holds key substring %q", w)
	}
	// The fs source names the same repo target.
	fsRep, _ := run(t, Config{Sources: []SourceSpec{{Adapter: SourceFS, Path: root}}, IncludeTestKeys: true})
	if fsRep.Findings[0].Locations[0].Target != l.Target {
		t.Errorf("fs target %+v differs from surface target %+v", fsRep.Findings[0].Locations[0].Target, l.Target)
	}
}

// TestSurfaceProjectSymlinkEscape: a .claude directory or settings file that is a
// symlink out of the scan root is not read.
func TestSurfaceProjectSymlinkEscape(t *testing.T) {
	root, _ := expandSurfaceTree(t, "project")
	outside, _ := expandSurfaceTree(t, "project") // holds sub/.claude/settings.local.json
	link := func(target, name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, name); err != nil {
			t.Skipf("symlinks are not available: %v", err)
		}
	}
	link(filepath.Join(outside, "sub", ".claude"), filepath.Join(root, "dirlink", ".claude"))
	link(filepath.Join(outside, "sub"), filepath.Join(root, "sublink"))
	link(filepath.Join(outside, "sub", ".claude", "settings.local.json"), filepath.Join(root, "filelink", ".claude", "settings.local.json"))
	link("../../../../../../../../..", filepath.Join(root, "up", ".claude"))
	rep, _ := run(t, Config{Sources: []SourceSpec{{Adapter: SourceSurface, Scope: ScopeProject, Root: root}}, IncludeTestKeys: true})
	if len(rep.Findings) != 1 || rep.Findings[0].Locations[0].Path != "sub/.claude/settings.local.json" || len(rep.Findings[0].Locations) != 1 {
		t.Errorf("findings = %s", surfaceLines(rep))
	}
	if len(rep.Warnings) != 0 {
		t.Errorf("warnings = %+v, want none for skipped symlinks", rep.Warnings)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSurfaceCorruptOversizedAndMissing(t *testing.T) {
	skipUnlessUnix(t)
	home := t.TempDir()
	mustWrite(t, filepath.Join(home, ".claude", "settings.json"), `{"env": {"A": "x"`)
	mustWrite(t, filepath.Join(home, ".claude", "settings.local.json"), `{"env": {"K": "`+strings.Repeat("v", 600)+`"}}`)
	mustWrite(t, filepath.Join(home, ".claude.json"), `{"mcpServers": {"s": {"env": {"OK": "fine-value"}}}}`)
	rep, _ := run(t, Config{Sources: []SourceSpec{machineSpec(home)}, MaxFileBytes: 512})
	validate(t, rep)
	got := surfaceLines(rep)
	want := "warning file_too_large ~/.claude/settings.local.json size_limit\n" +
		"warning surface_parse_failed ~/.claude/settings.json parse_error\n"
	if got != want {
		t.Errorf("warnings:\n%s\nwant:\n%s", got, want)
	}

	empty := t.TempDir()
	rep, _ = run(t, Config{Sources: []SourceSpec{machineSpec(empty)}})
	if len(rep.Findings) != 0 || len(rep.Warnings) != 0 {
		t.Errorf("missing agent gave findings %d, warnings %+v", len(rep.Findings), rep.Warnings)
	}
}

func TestSurfaceTranscriptWarnings(t *testing.T) {
	skipUnlessUnix(t)
	home, _ := expandSurfaceTree(t, "home")
	rep, _ := run(t, Config{Sources: []SourceSpec{machineSpec(home)}, IncludeTestKeys: true})
	var w []string
	for _, x := range rep.Warnings {
		w = append(w, x.Code+" "+x.Location+" "+x.DetailCode)
	}
	if want := []string{"surface_parse_failed ~/.claude/projects/-work-app/session.jsonl parse_error"}; strings.Join(w, ";") != strings.Join(want, ";") {
		t.Errorf("warnings = %v, want %v", w, want)
	}
	for _, f := range rep.Findings {
		if f.Provider == "perplexity" {
			l := f.Locations[0]
			if l.Line != 3 || l.Field != "message.content[0].content" || l.SurfaceID != "claude-code-transcripts" {
				t.Errorf("transcript location = %+v", l)
			}
			return
		}
	}
	t.Error("no finding in the transcript")
}

func TestSurfaceLongTranscriptLineKeepsExactLines(t *testing.T) {
	skipUnlessUnix(t)
	home := t.TempDir()
	reg := defaultRegistry(t)
	key, err := keygen.Key(reg, "openai", 5)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	const n = 20000
	for i := 1; i <= n; i++ {
		if i == n-5 {
			fmt.Fprintf(&b, `{"message":{"content":"OPENAI_API_KEY=%s"}}`+"\n", key)
			continue
		}
		fmt.Fprintf(&b, `{"message":{"content":"line %d of the transcript"}}`+"\n", i)
	}
	mustWrite(t, filepath.Join(home, ".claude", "projects", "p", "big.jsonl"), b.String())
	rep, _ := run(t, Config{Sources: []SourceSpec{machineSpec(home)}, IncludeTestKeys: true})
	if len(rep.Findings) != 1 || rep.Findings[0].Locations[0].Line != n-5 {
		t.Fatalf("findings = %s, want one at line %d", surfaceLines(rep), n-5)
	}
}

func TestSurfaceUnknownScope(t *testing.T) {
	if _, err := Start(t.Context(), Config{Sources: []SourceSpec{{Adapter: SourceSurface, Scope: "galaxy"}}}); err == nil {
		t.Error("unknown scope was accepted")
	}
	if _, err := Start(t.Context(), Config{Sources: []SourceSpec{{Adapter: SourceSurface, Scope: ScopeProject}}}); err == nil {
		t.Error("project scope without a root was accepted")
	}
}
