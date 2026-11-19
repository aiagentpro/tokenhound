package corpus

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/aiagentpro/agent-leak-benchmark/internal/thmod"
	"github.com/aiagentpro/agent-leak-benchmark/internal/truth"
)

// Output file names under the build directory.
const (
	CorpusDir       = "corpus"
	GroundTruthFile = "ground_truth.jsonl"
	BenchTruthFile  = "bench-truth.json"
	HashFile        = "corpus.sha256"
	ManifestFile    = "corpus.manifest"
	MetaFile        = "corpus.json"
)

// Meta records how a corpus was made; the scorer copies it into summary.json.
type Meta struct {
	Seed       uint64 `json:"seed"`
	Scale      string `json:"scale"`
	TokenHound string `json:"tokenhound"`
	TreeSHA256 string `json:"corpus_sha256"`
	Counts     Counts `json:"counts"`
}

// Write renders the plan into buildDir/corpus (removed first), commits the git
// history, and writes the ground truth, bench truth, manifest and tree hash.
func (p *Plan) Write(ctx context.Context, buildDir, tokenhoundVersion string) (*Meta, error) {
	corpusDir := filepath.Join(buildDir, CorpusDir)
	if err := os.RemoveAll(corpusDir); err != nil {
		return nil, err
	}
	for _, f := range []string{GroundTruthFile, BenchTruthFile, HashFile, ManifestFile, MetaFile} {
		_ = os.Remove(filepath.Join(buildDir, f))
	}
	treeDir := filepath.Join(corpusDir, truth.TargetTree)
	repoDir := filepath.Join(corpusDir, truth.TargetRepo)
	for _, d := range []string{treeDir, repoDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	g, err := newGit(ctx, repoDir, buildDir, p.Seed)
	if err != nil {
		return nil, err
	}
	defer g.close()

	for _, in := range p.Instances {
		root := treeDir
		if in.Target == truth.TargetRepo {
			root = repoDir
		}
		for fi, f := range in.Template.Files {
			rel := path.Join(in.Base, f.RelPath)
			content, slots := p.renderFile(in, fi, false)
			if err := writeFile(root, rel, content); err != nil {
				return nil, err
			}
			for _, s := range slots {
				c := p.caseOf(s)
				c.Path, c.Line = rel, s.line
				c.PartLines = s.partLines
			}
		}
		if in.Target != truth.TargetRepo {
			continue
		}
		sha, err := g.commit("add "+in.Base, in.Base)
		if err != nil {
			return nil, err
		}
		p.setCommit(in, sha)
		if in.Rotate {
			for fi, f := range in.Template.Files {
				content, _ := p.renderFile(in, fi, true)
				if err := writeFile(root, path.Join(in.Base, f.RelPath), content); err != nil {
					return nil, err
				}
			}
			if _, err := g.commit("rotate keys in "+in.Base, in.Base); err != nil {
				return nil, err
			}
		}
	}

	cases := p.Cases()
	var gt bytes.Buffer
	if err := truth.WriteJSONL(&gt, cases); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(buildDir, GroundTruthFile), gt.Bytes(), 0o644); err != nil {
		return nil, err
	}
	bt, err := truth.BuildBenchTruth(cases)
	if err != nil {
		return nil, err
	}
	btJSON, err := truth.MarshalBenchTruth(bt)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(buildDir, BenchTruthFile), btJSON, 0o644); err != nil {
		return nil, err
	}
	manifest, _, err := TreeHash(ctx, corpusDir)
	if err != nil {
		return nil, err
	}
	// The truth files are part of the corpus: the same seed must give the same
	// ground truth and bench truth too.
	for _, f := range []string{GroundTruthFile, BenchTruthFile} {
		data, err := os.ReadFile(filepath.Join(buildDir, f))
		if err != nil {
			return nil, err
		}
		fs := sha256.Sum256(data)
		manifest = append(manifest, []byte(hex.EncodeToString(fs[:])+"  ../"+f+"\n")...)
	}
	ms := sha256.Sum256(manifest)
	sum := hex.EncodeToString(ms[:])
	if err := os.WriteFile(filepath.Join(buildDir, ManifestFile), manifest, 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(buildDir, HashFile), []byte(sum+"  corpus\n"), 0o644); err != nil {
		return nil, err
	}
	meta := &Meta{Seed: p.Seed, Scale: p.Scale, TokenHound: tokenhoundVersion, TreeSHA256: sum, Counts: p.Counts()}
	mb, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(filepath.Join(buildDir, MetaFile), append(mb, '\n'), 0o644); err != nil {
		return nil, err
	}
	return meta, nil
}

func (p *Plan) caseOf(s slotLine) *truth.Case {
	if s.planted >= 0 {
		return &p.Planted[s.planted].Case
	}
	return &p.Decoys[s.decoy].Case
}

func (p *Plan) setCommit(in *Instance, sha string) {
	for fi := range in.Template.Files {
		for li := range in.keySlots[fi] {
			if i := in.keySlots[fi][li]; i >= 0 {
				p.Planted[i].Case.Commit = sha
			}
			if i := in.decoySlots[fi][li]; i >= 0 {
				p.Decoys[i].Case.Commit = sha
			}
		}
	}
}

func writeFile(root, rel, content string) error {
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return os.WriteFile(full, []byte(content), 0o644)
}

// git commits with a fixed identity, no user or system config, and seed-derived
// dates, so commit ids are the same on every OS.
type git struct {
	ctx  context.Context
	dir  string
	home string
	rng  *rand.Rand
	when int64
}

func newGit(ctx context.Context, repoDir, buildDir string, seed uint64) (*git, error) {
	home, err := os.MkdirTemp(buildDir, ".githome-")
	if err != nil {
		return nil, err
	}
	rng := rand.New(rand.NewPCG(seed, streamDates))
	// 2025-01-01T00:00:00Z plus up to a year.
	g := &git{ctx: ctx, dir: repoDir, home: home, rng: rng, when: 1735689600 + rng.Int64N(365*24*3600)}
	if _, err := g.run("init", "-q"); err != nil {
		return nil, err
	}
	return g, nil
}

func (g *git) close() { _ = os.RemoveAll(g.home) }

func (g *git) run(args ...string) (string, error) {
	base := []string{
		"-c", "core.autocrlf=false", "-c", "core.safecrlf=false", "-c", "core.fileMode=false",
		"-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main",
		"-c", "core.hooksPath=" + filepath.ToSlash(filepath.Join(g.home, "no-hooks")),
		"-c", "core.precomposeunicode=true", "-c", "gc.auto=0",
	}
	cmd := exec.CommandContext(g.ctx, "git", append(base, args...)...)
	cmd.Dir = g.dir
	date := strconv.FormatInt(g.when, 10) + " +0000"
	cmd.Env = thmod.GitEnv(
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "HOME="+g.home, "XDG_CONFIG_HOME="+g.home,
		"GIT_AUTHOR_NAME=Bench Author", "GIT_AUTHOR_EMAIL=author@bench.invalid", "GIT_AUTHOR_DATE="+date,
		"GIT_COMMITTER_NAME=Bench Author", "GIT_COMMITTER_EMAIL=author@bench.invalid", "GIT_COMMITTER_DATE="+date,
		"TZ=UTC", "LC_ALL=C",
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s failed: %s", args[0], strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

func (g *git) commit(msg, pathspec string) (string, error) {
	g.when += 3600 + g.rng.Int64N(71*3600)
	if _, err := g.run("add", "--", pathspec); err != nil {
		return "", err
	}
	if _, err := g.run("commit", "-q", "--no-verify", "-m", msg); err != nil {
		return "", err
	}
	return g.run("rev-parse", "HEAD")
}

// TreeHash hashes a corpus: every file outside .git as "<sha256>  <path>", and
// each git repository as "git <HEAD>  <path>" (the commit id covers the whole
// history; the .git directory's own bytes vary with git and zlib versions). It
// returns the manifest, in lexical walk order, and the SHA-256 of the manifest.
func TreeHash(ctx context.Context, dir string) ([]byte, string, error) {
	var lines []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Name() == ".git" {
				cmd := exec.CommandContext(ctx, "git", "-C", filepath.Dir(p), "rev-parse", "HEAD")
				cmd.Env = thmod.GitEnv("GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
				out, err := cmd.Output()
				if err != nil {
					return fmt.Errorf("cannot read HEAD of %s", path.Dir(rel))
				}
				lines = append(lines, "git "+strings.TrimSpace(string(out))+"  "+path.Dir(rel))
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("corpus holds a non-regular file %s", rel)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		lines = append(lines, hex.EncodeToString(sum[:])+"  "+rel)
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	manifest := []byte(strings.Join(lines, "\n") + "\n")
	sum := sha256.Sum256(manifest)
	return manifest, hex.EncodeToString(sum[:]), nil
}
