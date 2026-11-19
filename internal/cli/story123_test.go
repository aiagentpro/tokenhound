package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// TestScanTimeoutPartialResults scans a large generated repository (many files and a
// history) with a timeout that cannot be met: the report is partial, the terminal says
// so, and the exit code follows fail_on.warnings (1 under CI, 0 otherwise).
func TestScanTimeoutPartialResults(t *testing.T) {
	if testing.Short() {
		t.Skip("generates a large tree")
	}
	r := gitxtest.New(t)
	for i := range 3000 {
		r.Write(fmt.Sprintf("d%02d/f%04d.txt", i%60, i), "just a line of plain text\n")
	}
	r.Git("add", ".")
	r.Git("commit", "-q", "-m", "tree")
	for i := range 20 {
		r.Write(fmt.Sprintf("h%02d.txt", i), "history line\n")
		r.Git("add", ".")
		r.Git("commit", "-q", "-m", fmt.Sprintf("c%d", i))
	}
	d := scanDeps(t)
	args := []string{"scan", r.Dir, "--history", "--timeout", "1ms", "--no-color"}
	res := runWith(t, d, args...)
	if res.code != ExitOK {
		t.Errorf("without CI: code=%d stderr=%q", res.code, res.stderr)
	}
	all := res.stdout + res.stderr
	if !strings.Contains(all, "Partial results: scan stopped at ") || !strings.Contains(all, " incomplete.") {
		t.Errorf("no Partial results line:\n%s", all)
	}
	res = runWith(t, withEnv(d, map[string]string{"CI": "true"}), args...)
	if res.code != ExitFindings {
		t.Errorf("CI=true: code=%d (fail_on.warnings includes timeout)", res.code)
	}
	res = runWith(t, withEnv(d, map[string]string{"CI": "true"}), append(args, "--format", "json")...)
	var out struct {
		Warnings []struct{ Code string } `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(res.stdout), &out); err != nil {
		t.Fatalf("json: %v\n%s", err, res.stdout)
	}
	timeouts := 0
	for _, w := range out.Warnings {
		if w.Code == "timeout" {
			timeouts++
		}
	}
	if timeouts == 0 {
		t.Errorf("no timeout warning in the partial report: %+v", out.Warnings)
	}
}

// TestScanOversizeAndBinaryFiles: a file over limits.max_file_bytes with a key is
// skipped with file_too_large (exit 1 under CI by default, 0 elsewhere); a file with a
// NUL byte in its first 8 KiB is skipped quietly and counted in the meta line.
func TestScanOversizeAndBinaryFiles(t *testing.T) {
	key, err := keygen.Key(embeddedRegistry(t), "openai", 7)
	if err != nil {
		t.Fatal(err)
	}
	big := "padding padding padding padding\n" + strings.Repeat("filler\n", 300) + "k=" + key + "\n"
	dir := t.TempDir()
	for name, data := range map[string][]byte{
		"big.txt":    []byte(big),
		"blob.dat":   append(append([]byte("MZ"), 0), bytes.Repeat([]byte("k="+key+"\n"), 5)...),
		"plain.txt":  []byte("nothing here\n"),
		"nested/x.c": []byte("int x;\n"),
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{"TOKENHOUND_LIMITS_MAX_FILE_BYTES": "1024"}
	d := withEnv(scanDeps(t), env)
	res := runWith(t, d, "scan", dir, "--no-color", "--include-test-keys")
	if res.code != ExitOK {
		t.Errorf("default: code=%d stderr=%q", res.code, res.stderr)
	}
	all := res.stdout + res.stderr
	if !strings.Contains(all, "1 binary file skipped") {
		t.Errorf("the meta line does not count the binary file:\n%s", all)
	}
	res = runWith(t, d, "scan", dir, "--format", "json", "--include-test-keys")
	var rep struct {
		Findings []json.RawMessage `json:"findings"`
		Warnings []struct{ Code, Location string }
		Meta     struct {
			BinarySkipped int `json:"binary_skipped"`
		} `json:"meta"`
	}
	if err := json.Unmarshal([]byte(res.stdout), &rep); err != nil {
		t.Fatalf("json: %v\n%s", err, res.stdout)
	}
	if len(rep.Findings) != 0 || rep.Meta.BinarySkipped != 1 || len(rep.Warnings) != 1 ||
		rep.Warnings[0].Code != "file_too_large" || rep.Warnings[0].Location != "big.txt" {
		t.Errorf("findings=%d binary_skipped=%d warnings=%+v", len(rep.Findings), rep.Meta.BinarySkipped, rep.Warnings)
	}
	env["CI"] = "true"
	res = runWith(t, withEnv(scanDeps(t), env), "scan", dir, "--no-color", "--include-test-keys")
	if res.code != ExitFindings {
		t.Errorf("CI=true: code=%d, want 1 for file_too_large", res.code)
	}
}

func TestAgentsTableNotVisited(t *testing.T) {
	out := agentsTable([]tokenhound.SurfaceStatus{
		{SurfaceID: "codex", Status: tokenhound.SurfaceNotVisited},
		{SurfaceID: "cursor", Status: tokenhound.SurfaceNotInstalled},
	}, map[string]string{"codex": "Codex", "cursor": "Cursor"})
	if !strings.Contains(out, "Codex   not visited") || !strings.Contains(out, "not installed") {
		t.Errorf("table:\n%s", out)
	}
}
