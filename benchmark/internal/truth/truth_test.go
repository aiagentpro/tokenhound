package truth

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/agent-leak-benchmark/internal/lock"
)

func sha(c byte) string { return strings.Repeat(string(c), 64) }

func TestBuildBenchTruthValidates(t *testing.T) {
	cases := []Case{
		{CaseID: "k1", Provider: "openai", CredentialSHA256: sha('b'), ExpectedStatus: StatusLive, Verifiable: true, Evidence: Evidence{Org: "org-bench"}},
		{CaseID: "k2", Provider: "anthropic", CredentialSHA256: sha('a'), ExpectedStatus: StatusDead, Verifiable: true},
		{CaseID: "k3", Provider: "aws", CredentialSHA256: sha('c'), ExpectedStatus: StatusRateLimited, Verifiable: true},
		{CaseID: "k4", Provider: "jina", CredentialSHA256: sha('d'), ExpectedStatus: StatusLive},
		{CaseID: "d1", Provider: "openai", CredentialSHA256: sha('e'), ExpectedStatus: StatusNone, Decoy: true},
	}
	bt, err := BuildBenchTruth(cases)
	if err != nil {
		t.Fatal(err)
	}
	b, err := MarshalBenchTruth(bt)
	if err != nil {
		t.Fatal(err)
	}
	if len(bt.Credentials) != 3 || bt.Credentials[0].CredentialSHA256 != sha('a') {
		t.Fatalf("credentials %+v", bt.Credentials)
	}
	if bytes.Contains(b, []byte(sha('d'))) || bytes.Contains(b, []byte(sha('e'))) {
		t.Error("unverifiable case or decoy listed")
	}
	if !bytes.Contains(b, []byte(`"org": "org-bench"`)) {
		t.Error("live evidence missing")
	}
	cases = append(cases, Case{CaseID: "k5", Provider: "openai", CredentialSHA256: sha('a'), ExpectedStatus: StatusLive, Verifiable: true})
	if _, err := BuildBenchTruth(cases); err == nil {
		t.Error("repeated credential accepted")
	}
}

func TestValidateRejects(t *testing.T) {
	bad := []string{
		`{"schema_version": 2, "credentials": []}`,
		`{"schema_version": 1, "credentials": [{"credential_sha256": "XYZ", "provider": "openai", "status": "live"}]}`,
		`{"schema_version": 1, "credentials": [{"credential_sha256": "` + sha('a') + `", "provider": "openai", "status": "dead", "evidence": {"org": "x"}}]}`,
		`{"schema_version": 1, "credentials": [{"credential_sha256": "` + sha('a') + `", "provider": "openai", "status": "unknown"}]}`,
		`not json`,
	}
	for _, doc := range bad {
		if err := Validate([]byte(doc)); !errors.Is(err, ErrSchema) {
			t.Errorf("accepted %s", doc)
		}
	}
}

func TestJSONLRoundTrip(t *testing.T) {
	cases := []Case{{CaseID: "k00001", Category: CatNotebook, Target: TargetTree, Path: "a/b.ipynb", Line: 7,
		Provider: "openai", CredentialSHA256: sha('f'), ExpectedStatus: StatusLive, PartLines: []int{8}, Evidence: Evidence{}}}
	var b bytes.Buffer
	if err := WriteJSONL(&b, cases); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"case_id", "category", "target", "path", "line", "commit", "provider",
		"credential_sha256", "expected_status", "decoy", "evidence"} {
		if !strings.Contains(b.String(), `"`+field+`":`) {
			t.Errorf("ground truth line lacks %s", field)
		}
	}
	f := filepath.Join(t.TempDir(), "gt.jsonl")
	if err := os.WriteFile(f, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ReadJSONL(f)
	if err != nil || len(got) != 1 || got[0].PartLines[0] != 8 {
		t.Fatalf("round trip: %v %+v", err, got)
	}
}

// TestSchemaMatchesPinnedModule compares the embedded schema with the pinned
// TokenHound copy when the module is in the local module cache.
func TestSchemaMatchesPinnedModule(t *testing.T) {
	l, err := lock.Load(filepath.Join("..", "..", "tools.lock"))
	if err != nil {
		t.Fatal(err)
	}
	dir := os.Getenv("TOKENHOUND_DIR")
	if dir == "" {
		out, err := exec.Command("go", "mod", "download", "-json", l.TokenHound.Module+"@"+l.TokenHound.Version).Output()
		if err != nil {
			t.Skip("pinned TokenHound module not reachable")
		}
		i := bytes.Index(out, []byte(`"Dir": "`))
		if i < 0 {
			t.Skip("no module dir")
		}
		rest := out[i+8:]
		dir = string(rest[:bytes.IndexByte(rest, '"')])
	}
	want, err := os.ReadFile(filepath.Join(dir, "docs", "schema", "bench-truth.v1.json"))
	if err != nil {
		t.Fatal("the pinned TokenHound has no docs/schema/bench-truth.v1.json")
	}
	if !bytes.Equal(want, SchemaJSON()) {
		t.Fatal("internal/truth/bench-truth.v1.json differs from the pinned TokenHound docs/schema/bench-truth.v1.json")
	}
}
