package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	tokenhound "github.com/aiagentpro/tokenhound"
)

// ignoreTree writes files (slash paths) under a new directory named repo.
func ignoreTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "repo")
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestIgnoreRuleKindsCLI: one finding per rule kind and inline form, each suppressed
// with its reason; a key whose inline marker names another id stays active.
func TestIgnoreRuleKindsCLI(t *testing.T) {
	files := map[string]string{
		"config/a.env":  "OPENAI_API_KEY=" + cliKey(t, "openai", 41) + "\n",
		"src/id.txt":    cliKey(t, "openai", 42) + "\n",
		"src/det.txt":   cliKey(t, "anthropic", 43) + "\n",
		"src/b.go":      strings.Repeat("\n", 11) + "var k = \"" + cliKey(t, "openai", 44) + "\"\n",
		"src/inline.py": "K = \"" + cliKey(t, "openai", 45) + "\"  # tokenhound:allow\n",
		"src/other.py":  "# tokenhound:allow th_1111111111111111\nK = \"" + cliKey(t, "openai", 46) + "\"\n",
		"src/active.py": "K = \"" + cliKey(t, "openai", 47) + "\"\n",
	}
	dir := ignoreTree(t, files)
	// The id rule names the id the first scan reports for src/id.txt.
	byPath := func(out string) map[string]tokenhound.Finding {
		m := map[string]tokenhound.Finding{}
		for _, f := range decodeReport(t, out).Findings {
			m[f.Locations[0].Path] = f
		}
		return m
	}
	r := runWith(t, scanDeps(t), "scan", dir, "--include-test-keys", "--format", "json")
	idID := byPath(r.stdout)["src/id.txt"].ID
	if err := os.WriteFile(filepath.Join(dir, ".tokenhound-ignore"),
		[]byte("# accepted\npath:config/**\nid:"+idID+"\ndetector:anthropic.api-key\nloc:src/b.go:12\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r = runWith(t, scanDeps(t), "scan", dir, "--include-test-keys", "--format", "json")
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	got := byPath(r.stdout)
	want := map[string]string{
		"config/a.env": "ignore_path", "src/id.txt": "ignore_id", "src/det.txt": "ignore_detector",
		"src/b.go": "ignore_loc", "src/inline.py": "inline_allow", "src/other.py": "", "src/active.py": "",
	}
	for path, reason := range want {
		f, ok := got[path]
		if !ok || f.SuppressionReason != reason || f.Suppressed != (reason != "") {
			t.Errorf("%s: found %v reason %q, want %q", path, ok, f.SuppressionReason, reason)
		}
		if f.Suppressed && (f.Status != "not-verified" || f.StatusReason != "suppressed") {
			t.Errorf("%s: suppressed finding status %s/%s", path, f.Status, f.StatusReason)
		}
	}
	rep := decodeReport(t, r.stdout)
	// Suppressed findings sort after every unsuppressed one.
	seen := false
	for _, f := range rep.Findings {
		if f.Suppressed {
			seen = true
		} else if seen {
			t.Error("an unsuppressed finding sorts after a suppressed one")
		}
	}
	// The terminal shows them only as one count line.
	r = runWith(t, scanDeps(t), "scan", dir, "--include-test-keys", "--plain")
	if !strings.Contains(r.stderr+r.stdout, "\n5 suppressed (see --format json)\n") {
		t.Errorf("terminal lacks the count line:\n%s%s", r.stdout, r.stderr)
	}
}

// TestIgnorePrecedenceOverTestMarker: a generated test key under a path rule, without
// --include-test-keys, reports ignore_path (first in enum order).
func TestIgnorePrecedenceOverTestMarker(t *testing.T) {
	dir := ignoreTree(t, map[string]string{
		".tokenhound-ignore": "path:config/**\n",
		"config/a.env":       "OPENAI_API_KEY=" + cliKey(t, "openai", 48) + "\n",
		"b.env":              "OPENAI_API_KEY=" + cliKey(t, "openai", 49) + "\n",
	})
	r := runWith(t, scanDeps(t), "scan", dir, "--format", "json")
	var got []string
	for _, f := range decodeReport(t, r.stdout).Findings {
		got = append(got, f.Locations[0].Path+"="+f.SuppressionReason)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"b.env=test_marker", "config/a.env=ignore_path"}) {
		t.Errorf("reasons = %v", got)
	}
}

// TestIgnoreFailOnLive: the only live finding (verified through httptest) is ignored
// by a path rule: exit 1 becomes 0 and the verifier receives no request. A key also
// present in an unignored file is verified and keeps both locations.
func TestIgnoreFailOnLive(t *testing.T) {
	k := cliKey(t, "openai", 50)
	files := map[string]string{"config/a.env": "OPENAI_API_KEY=" + k + "\n"}
	env, d := newLiveEnv(t, "api.openai.com")
	r := runWith(t, d, "scan", ignoreTree(t, files), "--include-test-keys", "--format", "json")
	if r.code != ExitFindings || env.calls.Load() != 1 {
		t.Fatalf("without ignore: code=%d calls=%d", r.code, env.calls.Load())
	}

	files[".tokenhound-ignore"] = "path:config/**\n"
	env, d = newLiveEnv(t, "api.openai.com")
	r = runWith(t, d, "scan", ignoreTree(t, files), "--include-test-keys", "--format", "json")
	if r.code != ExitOK || env.calls.Load() != 0 {
		t.Fatalf("ignored: code=%d calls=%d stderr=%q", r.code, env.calls.Load(), r.stderr)
	}
	f := decodeReport(t, r.stdout).Findings[0]
	if !f.Suppressed || f.SuppressionReason != "ignore_path" || f.Status != "not-verified" || f.DollarsAtRiskPerDay != nil {
		t.Errorf("finding = %+v", f)
	}

	files["src/b.go"] = "var k = \"" + k + "\"\n"
	env, d = newLiveEnv(t, "api.openai.com")
	r = runWith(t, d, "scan", ignoreTree(t, files), "--include-test-keys", "--format", "json")
	if r.code != ExitFindings || env.calls.Load() != 1 {
		t.Fatalf("mixed: code=%d calls=%d", r.code, env.calls.Load())
	}
	f = decodeReport(t, r.stdout).Findings[0]
	if f.Suppressed || f.Status != "live" || !f.Verified || len(f.Locations) != 2 {
		t.Errorf("mixed finding = %+v", f)
	}
}

func TestIgnoreFileErrors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"unknown kind", map[string]string{".tokenhound-ignore": "path:a\n# c\nfoo:bar\n"},
			"Error: .tokenhound-ignore:3: unknown rule kind (want path:, id:, detector: or loc:)\n"},
		{"bad id", map[string]string{".tokenhound-ignore": "\n\nid:th_xyz\n"},
			"Error: .tokenhound-ignore:3: id: id must be th_ followed by 16 lowercase hex characters\n"},
		{"bad line", map[string]string{".tokenhound-ignore": "\n\nloc:a.go:x\n"},
			"Error: .tokenhound-ignore:3: loc: line must be a positive decimal integer\n"},
		{"path outside root", map[string]string{".tokenhound-ignore": "path:../x/**\n"},
			"Error: .tokenhound-ignore:1: path: path must not contain a .. segment\n"},
		{"explicit missing", map[string]string{"tokenhound.yaml": "ignore_file: nope.ignore\n"},
			"Error: ignore file \"nope.ignore\" cannot be read\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.files["a.env"] = "OPENAI_API_KEY=" + cliKey(t, "openai", 51) + "\n"
			r := runWith(t, scanDeps(t), "scan", ignoreTree(t, tc.files), "--format", "json")
			if r.code != ExitUsage || r.stderr != tc.want || r.stdout != "" {
				t.Errorf("code=%d stderr=%q stdout=%q", r.code, r.stderr, r.stdout)
			}
		})
	}
	// The default file being absent is silent.
	r := runWith(t, scanDeps(t), "scan", ignoreTree(t, map[string]string{"a.txt": "x\n"}), "--format", "json")
	if r.code != ExitOK || strings.Contains(r.stderr, "Error") {
		t.Errorf("absent default: code=%d stderr=%q", r.code, r.stderr)
	}
}

// TestIgnoreCRLFDeterministic: the same rules saved with LF, and with CRLF and a BOM,
// give byte-identical JSON Reports under --deterministic, twice.
func TestIgnoreCRLFDeterministic(t *testing.T) {
	rules := "# fixtures\npath:config/**\nloc:src/b.go:2\n"
	dir := ignoreTree(t, map[string]string{
		"config/a.env": "OPENAI_API_KEY=" + cliKey(t, "openai", 52) + "\n",
		"src/b.go":     "\nvar k = \"" + cliKey(t, "anthropic", 52) + "\"\n",
		"src/c.go":     "var k = \"" + cliKey(t, "openai", 53) + "\"\n",
	})
	var outs []string
	for _, content := range []string{rules, rules, "\xEF\xBB\xBF" + strings.ReplaceAll(rules, "\n", "\r\n")} {
		if err := os.WriteFile(filepath.Join(dir, ".tokenhound-ignore"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		r := runWith(t, scanDeps(t), "scan", dir, "--include-test-keys", "--deterministic", "--format", "json")
		if r.code != ExitOK {
			t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
		}
		outs = append(outs, r.stdout)
	}
	if outs[0] != outs[1] || outs[0] != outs[2] {
		t.Errorf("reports differ:\n%s\n%s", outs[0], outs[2])
	}
	if n := strings.Count(outs[0], `"suppressed": true`); n != 2 {
		t.Errorf("%d suppressed findings, want 2", n)
	}
}

// TestLeakSuppressedFindings: suppressed findings (every rule kind) never put more of
// a key than its redacted form into the JSON Report, the terminal summary or the
// debug log.
func TestLeakSuppressedFindings(t *testing.T) {
	var keys []string
	files := map[string]string{".tokenhound-ignore": "path:config/**\ndetector:anthropic.api-key\n"}
	for i := range 5 {
		k, a := cliKey(t, "openai", uint64(60+i)), cliKey(t, "anthropic", uint64(60+i))
		keys = append(keys, k, a)
		files["config/k"+strconv.Itoa(i)+".env"] = "OPENAI_API_KEY=" + k + "\n"
		files["src/a"+strconv.Itoa(i)+".py"] = "A = \"" + a + "\"\n# tokenhound:allow\nB = \"" + cliKey(t, "openai", uint64(70+i)) + "\"\n"
		keys = append(keys, cliKey(t, "openai", uint64(70+i)))
	}
	dir := ignoreTree(t, files)
	for _, args := range [][]string{
		{"scan", dir, "--format", "json", "-v"},
		{"scan", dir, "--format", "json", "--include-test-keys", "-v"},
		{"scan", dir, "--plain", "-v"},
		{"scan", dir, "--all"},
	} {
		r := runWith(t, scanDeps(t), args...)
		if w, ok := leaks(r.stdout+r.stderr, keys); ok {
			t.Fatalf("%q: output holds a key substring of %d chars", args, len(w))
		}
	}
}
