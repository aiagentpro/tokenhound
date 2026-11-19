package corpus

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/benchmark/internal/thmod"
	"github.com/aiagentpro/tokenhound/benchmark/internal/truth"
)

// fakeKeys emits keys of the fake registry format zzfake[A-Z0-9]{30}: 16 digits
// then the marker. They match no real key format, so tests never hold a realistic
// key (AD-16).
type fakeKeys struct{ calls int }

func (f *fakeKeys) Keys(_ context.Context, seed uint64, reqs []KeyReq) ([]string, error) {
	f.calls++
	out := make([]string, len(reqs))
	for i, r := range reqs {
		id := r.Detector
		if r.Part != "" {
			id = r.Provider + "." + r.Part
		}
		// Variant 1 of fake.short collides with variant 0 to exercise redraws.
		v := r.Variant
		if id == "short.key" && v == 1 {
			v = 0
		}
		h := fnv.New64a()
		fmt.Fprintf(h, "%s/%d/%d", id, seed, v)
		out[i] = fmt.Sprintf("zzfake%016d%s", h.Sum64()%10000000000000000, Marker)
	}
	return out, nil
}

// fakeRegistry has a single-key provider, a keyword-gated provider, a paired
// provider and a provider whose keys collide, plus the template surfaces.
func fakeRegistry(t *testing.T) *thmod.Registry {
	t.Helper()
	tpls, err := LoadTemplates(filepath.Join("..", "..", "templates"))
	if err != nil {
		t.Fatal(err)
	}
	reg := &thmod.Registry{}
	for _, tp := range tpls {
		if tp.Category == truth.CatAgentSurface {
			reg.Surfaces = append(reg.Surfaces, tp.Group)
		}
	}
	re := regexp.MustCompile(`\bzzfake[A-Z0-9]{30}\b`)
	reg.Providers = []thmod.Provider{
		{ID: "alpha", EnvVars: []string{"ALPHA_API_KEY"}, Patterns: []thmod.Pattern{{Name: "api-key", Regex: re}},
			Verify: &thmod.Verify{Extract: []string{"org"}}},
		{ID: "beta", EnvVars: []string{"BETA_KEY"}, Patterns: []thmod.Pattern{{Name: "key", Regex: re, RequiresKeywords: true}}},
		{ID: "gamma", EnvVars: []string{"GAMMA_ID", "GAMMA_SECRET"},
			Parts:    []thmod.Part{{Name: "id", Pattern: "id"}, {Name: "secret", Pattern: "secret"}},
			Patterns: []thmod.Pattern{{Name: "id", Regex: re}, {Name: "secret", Regex: re, RequiresKeywords: true}},
			Verify:   &thmod.Verify{}},
		{ID: "short", EnvVars: []string{"SHORT_KEY"}, Patterns: []thmod.Pattern{{Name: "key", Regex: re}}},
	}
	return reg
}

func generate(t *testing.T, seed uint64, scale string) (string, *Meta, *fakeKeys) {
	t.Helper()
	dir := t.TempDir()
	keys := &fakeKeys{}
	meta, err := Generate(context.Background(), GenerateOptions{
		Seed: seed, Scale: scale, BuildDir: dir, TemplatesDir: filepath.Join("..", "..", "templates"),
		LockPath: filepath.Join("..", "..", "tools.lock"), Keys: keys, Registry: fakeRegistry(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	return dir, meta, keys
}

func TestGenerateIsDeterministic(t *testing.T) {
	a, ma, _ := generate(t, 20261113, ScaleSmall)
	b, mb, _ := generate(t, 20261113, ScaleSmall)
	if ma.TreeSHA256 != mb.TreeSHA256 {
		t.Fatalf("same seed, different tree hash: %s vs %s", ma.TreeSHA256, mb.TreeSHA256)
	}
	for _, f := range []string{HashFile, ManifestFile, GroundTruthFile, BenchTruthFile, MetaFile} {
		x, _ := os.ReadFile(filepath.Join(a, f))
		y, _ := os.ReadFile(filepath.Join(b, f))
		if !bytes.Equal(x, y) {
			t.Errorf("%s differs between runs with the same seed", f)
		}
	}
	// Byte-identical tree, file by file.
	err := filepath.WalkDir(filepath.Join(a, CorpusDir), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return err
		}
		rel, _ := filepath.Rel(a, p)
		x, _ := os.ReadFile(p)
		y, err := os.ReadFile(filepath.Join(b, rel))
		if err != nil || !bytes.Equal(x, y) {
			t.Errorf("%s differs", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, mc, _ := generate(t, 7, ScaleSmall)
	if mc.TreeSHA256 == ma.TreeSHA256 {
		t.Fatal("different seeds gave the same tree hash")
	}
}

func TestFullCorpusMeetsCounts(t *testing.T) {
	dir, meta, _ := generate(t, 20261113, ScaleFull)
	c := meta.Counts
	if c.Keys < MinKeys || c.Decoys < MinDecoys {
		t.Fatalf("counts %d keys, %d decoys", c.Keys, c.Decoys)
	}
	if c.Providers != 4 {
		t.Errorf("providers covered %d, want every fake provider", c.Providers)
	}
	if c.Surfaces != len(fakeRegistry(t).Surfaces) {
		t.Errorf("surfaces covered %d", c.Surfaces)
	}
	for _, cat := range truth.Categories {
		if c.Categories[cat] == 0 {
			t.Errorf("category %s has no planted key", cat)
		}
	}
	got, _ := os.ReadFile(filepath.Join(dir, HashFile))
	if !strings.HasPrefix(string(got), meta.TreeSHA256+"  corpus\n") {
		t.Errorf("corpus.sha256 = %q", got)
	}
}

// TestGroundTruthLocatesEveryCase reads each planted line back from the corpus.
func TestGroundTruthLocatesEveryCase(t *testing.T) {
	dir, _, _ := generate(t, 99, ScaleSmall)
	cases, err := truth.ReadJSONL(filepath.Join(dir, GroundTruthFile))
	if err != nil {
		t.Fatal(err)
	}
	commits := map[string]bool{}
	for _, c := range cases {
		if c.CaseID == "" || c.Path == "" || c.Line < 1 || len(c.CredentialSHA256) != 64 {
			t.Fatalf("incomplete case %+v", c)
		}
		var data []byte
		if c.Target == truth.TargetRepo {
			if c.Category != truth.CatGitHistory || len(c.Commit) != 40 {
				t.Fatalf("git case without commit: %+v", c)
			}
			commits[c.Commit] = true
			// The file as the commit that planted the case left it.
			cmd := exec.Command("git", "-C", filepath.Join(dir, CorpusDir, truth.TargetRepo), "show", c.Commit+":"+c.Path)
			cmd.Env = thmod.GitEnv()
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("%s: git show %s:%s failed", c.CaseID, c.Commit, c.Path)
			}
			data = out
		} else {
			var err error
			data, err = os.ReadFile(filepath.Join(dir, CorpusDir, c.Target, filepath.FromSlash(c.Path)))
			if err != nil {
				t.Fatal(err)
			}
		}
		lines := strings.Split(string(data), "\n")
		line := lines[c.Line-1]
		if c.Decoy {
			if strings.Contains(line, "{{") {
				t.Errorf("%s: placeholder left on decoy line", c.CaseID)
			}
			continue
		}
		if c.Encoding == EncPlain && !strings.Contains(line, "zzfake") {
			t.Errorf("%s: planted line %s:%d holds no key", c.CaseID, c.Path, c.Line)
		}
		if HasMarker(line) {
			t.Errorf("%s: planted line %s:%d carries the marker", c.CaseID, c.Path, c.Line)
		}
		if c.Provider == "gamma" && len(c.PartLines) != 1 {
			t.Errorf("%s: paired credential without its second part", c.CaseID)
		}
	}
	if len(commits) == 0 {
		t.Fatal("no git history cases")
	}
}

// TestNoRawKeyInBuildOutputs: ground truth, bench truth, manifest and meta hold
// hashes only.
func TestNoRawKeyInBuildOutputs(t *testing.T) {
	dir, _, _ := generate(t, 5, ScaleSmall)
	for _, f := range []string{GroundTruthFile, BenchTruthFile, ManifestFile, MetaFile, HashFile} {
		data, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if HasMarker(string(data)) || bytes.Contains(data, []byte("zzfake")) {
			t.Errorf("%s holds a planted key", f)
		}
	}
}

func TestBenchTruthListsVerifiableOnly(t *testing.T) {
	dir, _, _ := generate(t, 11, ScaleSmall)
	cases, _ := truth.ReadJSONL(filepath.Join(dir, GroundTruthFile))
	data, _ := os.ReadFile(filepath.Join(dir, BenchTruthFile))
	if err := truth.Validate(data); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		listed := bytes.Contains(data, []byte(c.CredentialSHA256))
		want := !c.Decoy && (c.Provider == "alpha" || c.Provider == "gamma")
		if listed != want {
			t.Errorf("%s (%s): listed %t, want %t", c.CaseID, c.Provider, listed, want)
		}
		if want != c.Verifiable && !c.Decoy {
			t.Errorf("%s: verifiable %t", c.CaseID, c.Verifiable)
		}
		if c.Provider == "alpha" && c.ExpectedStatus == truth.StatusLive && c.Evidence.Org == "" {
			t.Errorf("%s: live alpha case without the extracted org evidence", c.CaseID)
		}
	}
}

func TestUniqueKeysAfterCollision(t *testing.T) {
	dir, _, keys := generate(t, 3, ScaleFull)
	if keys.calls < 2 {
		t.Fatal("the colliding variant was never redrawn")
	}
	cases, _ := truth.ReadJSONL(filepath.Join(dir, GroundTruthFile))
	seen := map[string]bool{}
	for _, c := range cases {
		if c.Decoy {
			continue
		}
		if seen[c.CredentialSHA256] {
			t.Fatalf("credential of %s planted twice", c.CaseID)
		}
		seen[c.CredentialSHA256] = true
	}
}

func TestGitHistoryRotation(t *testing.T) {
	dir, _, _ := generate(t, 13, ScaleFull)
	repo := filepath.Join(dir, CorpusDir, truth.TargetRepo)
	g := &git{ctx: context.Background(), dir: repo, home: t.TempDir()}
	log, err := g.run("log", "--format=%an %ae %s")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log, "rotate keys in") || !strings.Contains(log, "Bench Author author@bench.invalid") {
		t.Fatalf("unexpected history:\n%s", log)
	}
	// A rotated copy holds no key at HEAD; a kept copy (every third) still does.
	rotated, _ := os.ReadFile(filepath.Join(repo, "service-01", "config", "settings.yaml"))
	kept, _ := os.ReadFile(filepath.Join(repo, "service-03", "config", "settings.yaml"))
	if strings.Contains(string(rotated), "zzfake") || !strings.Contains(string(rotated), "REDACTED") {
		t.Error("rotated copy still holds a key at HEAD")
	}
	if !strings.Contains(string(kept), "zzfake") {
		t.Error("kept copy lost its key")
	}
}

func TestBadSeedAndScale(t *testing.T) {
	ctx := context.Background()
	o := GenerateOptions{Seed: 0, Scale: ScaleSmall, TemplatesDir: "../../templates", LockPath: "../../tools.lock"}
	if _, err := Generate(ctx, o); err == nil || !strings.Contains(err.Error(), "seed") {
		t.Fatalf("seed 0: %v", err)
	}
	o.Seed, o.Scale, o.Registry, o.Keys, o.BuildDir = 1, "huge", fakeRegistry(t), &fakeKeys{}, t.TempDir()
	if _, err := Generate(ctx, o); err == nil {
		t.Fatal("unknown scale accepted")
	}
}

func TestMissingSurfaceTemplate(t *testing.T) {
	reg := fakeRegistry(t)
	reg.Surfaces = append(reg.Surfaces, "new-agent")
	_, err := Generate(context.Background(), GenerateOptions{Seed: 1, Scale: ScaleSmall, BuildDir: t.TempDir(),
		TemplatesDir: "../../templates", LockPath: "../../tools.lock", Registry: reg, Keys: &fakeKeys{}})
	if err == nil || !strings.Contains(err.Error(), "new-agent") {
		t.Fatalf("missing surface template: %v", err)
	}
}

func TestEncode(t *testing.T) {
	cases := map[string]string{
		EncPlain:   "ab-c_d/e",
		EncB64:     "YWItY19kL2U=",
		EncB64URL:  "YWItY19kL2U",
		EncPct:     "%61%62%2D%63%5F%64%2F%65",
		EncJSONEsc: `\u0061b\u002dc\u005fd\/e`,
	}
	for enc, want := range cases {
		if got := Encode("ab-c_d/e", enc); got != want {
			t.Errorf("%s: got %q want %q", enc, got, want)
		}
	}
}

func TestRefusesUnignoredBuildDir(t *testing.T) {
	repo := t.TempDir()
	if exec.Command("git", "-C", repo, "init", "-q").Run() != nil {
		t.Skip("git init failed")
	}
	o := GenerateOptions{Seed: 1, Scale: ScaleSmall, BuildDir: filepath.Join(repo, "out"),
		TemplatesDir: "../../templates", LockPath: "../../tools.lock", Registry: fakeRegistry(t), Keys: &fakeKeys{}}
	if _, err := Generate(context.Background(), o); err == nil || !strings.Contains(err.Error(), "not ignored") {
		t.Fatalf("unignored build dir: %v", err)
	}
	// Ignoring only the corpus is not enough: results and truth files hold keys too.
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("/out/corpus/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(context.Background(), o); err == nil || !strings.Contains(err.Error(), "not ignored") {
		t.Fatalf("partly ignored build dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("/out/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(context.Background(), o); err != nil {
		t.Fatalf("ignored build dir refused: %v", err)
	}
}

func TestJSONEscChangesEveryKey(t *testing.T) {
	for _, k := range []string{"a", "AKIAVG7Q", "abcdefABCDEF0123456789"} {
		got := Encode(k, EncJSONEsc)
		if got == k {
			t.Errorf("jsonesc left %q unchanged", k)
		}
		var back string
		if err := json.Unmarshal([]byte(`"`+got+`"`), &back); err != nil || back != k {
			t.Errorf("jsonesc %q decodes to %q (%v)", got, back, err)
		}
	}
}

type shortKeys struct{}

func (shortKeys) Keys(_ context.Context, _ uint64, reqs []KeyReq) ([]string, error) {
	return make([]string, len(reqs)/2), nil
}

func TestShortKeySourceIsAnError(t *testing.T) {
	_, err := Generate(context.Background(), GenerateOptions{Seed: 1, Scale: ScaleSmall, BuildDir: t.TempDir(),
		TemplatesDir: "../../templates", LockPath: "../../tools.lock", Registry: fakeRegistry(t), Keys: shortKeys{}})
	if err == nil || !strings.Contains(err.Error(), "keys for") {
		t.Fatalf("err = %v", err)
	}
}

func TestHashCoversTruthFiles(t *testing.T) {
	dir, meta, _ := generate(t, 21, ScaleSmall)
	m, _ := os.ReadFile(filepath.Join(dir, ManifestFile))
	for _, f := range []string{GroundTruthFile, BenchTruthFile} {
		if !strings.Contains(string(m), "  ../"+f+"\n") {
			t.Errorf("manifest does not hash %s", f)
		}
	}
	sum := sha256.Sum256(m)
	if hex.EncodeToString(sum[:]) != meta.TreeSHA256 {
		t.Error("corpus hash is not the hash of the manifest")
	}
}

func TestGitEnvLeakDoesNotRedirectHistory(t *testing.T) {
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "elsewhere.git"))
	dir, _, _ := generate(t, 5, ScaleSmall)
	if _, err := os.Stat(filepath.Join(dir, CorpusDir, truth.TargetRepo, ".git")); err != nil {
		t.Fatal("history was not written into the corpus repo")
	}
}
