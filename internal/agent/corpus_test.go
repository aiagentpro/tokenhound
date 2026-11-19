package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/agent-leak-benchmark/internal/corpus"
	"github.com/aiagentpro/agent-leak-benchmark/internal/truth"
)

// tinyCorpus is a hand-made build directory in the layout bench corpus writes,
// with stand-in values that are not key-shaped for any real provider (no
// TokenHound module needed). The fake agent's default regex finds the values
// named key_<...>; decoyLine holds one named token_<...>, which it also reports.
type tinyCorpus struct {
	build  string
	commit string // the commit that adds the history key
	cases  []truth.Case
}

func value(prefix string, c byte) string { return prefix + strings.Repeat(string(c), 20) }

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func makeTinyCorpus(t *testing.T, seed uint64, scale string) *tinyCorpus {
	t.Helper()
	build := t.TempDir()
	tree := filepath.Join(build, corpus.CorpusDir, truth.TargetTree)
	repo := filepath.Join(build, corpus.CorpusDir, truth.TargetRepo)
	write := func(root, rel, content string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	live, dead, decoy, hist := value("key_", 'L'), value("key_", 'D'), value("token_", 'X'), value("key_", 'H')
	write(tree, "agent-surface/dotenv/01/.env", "OPENAI_API_KEY="+live+"\n")
	write(tree, "repo-file/app/01/config.py", "import os\nAPI = \""+dead+"\"\n\nEXAMPLE = \""+decoy+"\"\n")
	write(tree, "repo-file/app/01/README.md", "nothing here\n")
	write(repo, "deploy-01/run.sh", "#!/bin/sh\nexport API_KEY="+hist+"\n")
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=b", "-c", "user.email=b@example.invalid",
			"-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "add deploy")
	commit := git("rev-parse", "HEAD")
	cases := []truth.Case{
		{CaseID: "c1", Category: truth.CatAgentSurface, Target: truth.TargetTree, Path: "agent-surface/dotenv/01/.env", Line: 1,
			Provider: "openai", CredentialSHA256: hash(live), ExpectedStatus: truth.StatusLive},
		{CaseID: "c2", Category: truth.CatRepoFile, Target: truth.TargetTree, Path: "repo-file/app/01/config.py", Line: 2,
			Provider: "openai", CredentialSHA256: hash(dead), ExpectedStatus: truth.StatusDead},
		{CaseID: "d1", Category: truth.CatRepoFile, Target: truth.TargetTree, Path: "repo-file/app/01/config.py", Line: 4,
			Provider: "openai", CredentialSHA256: hash(decoy), ExpectedStatus: truth.StatusNone, Decoy: true},
		{CaseID: "c3", Category: truth.CatGitHistory, Target: truth.TargetRepo, Path: "deploy-01/run.sh", Line: 2, Commit: commit,
			Provider: "anthropic", CredentialSHA256: hash(hist), ExpectedStatus: truth.StatusLive},
	}
	var gt bytes.Buffer
	if err := truth.WriteJSONL(&gt, cases); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(build, corpus.GroundTruthFile), gt.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := corpus.Meta{Seed: seed, Scale: scale, TokenHound: "test", TreeSHA256: strings.Repeat("ab", 32),
		Counts: corpus.Counts{Keys: 3, Decoys: 1, Providers: 2, Surfaces: 1, Categories: map[string]int{}}}
	mb, _ := json.Marshal(meta)
	if err := os.WriteFile(filepath.Join(build, corpus.MetaFile), mb, 0o644); err != nil {
		t.Fatal(err)
	}
	return &tinyCorpus{build: build, commit: commit, cases: cases}
}
