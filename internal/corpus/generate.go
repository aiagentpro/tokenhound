package corpus

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/aiagentpro/agent-leak-benchmark/internal/lock"
	"github.com/aiagentpro/agent-leak-benchmark/internal/thmod"
)

// GenerateOptions configure Generate.
type GenerateOptions struct {
	Seed         uint64
	Scale        string
	BuildDir     string
	TemplatesDir string
	LockPath     string
	Keys         KeySource // nil: the pinned tools/testkeys
	Registry     *thmod.Registry
}

// Load resolves the lock, the pinned module, its registry and the templates, and
// plans the corpus for seed and scale (keys in memory, nothing written).
func Load(ctx context.Context, o GenerateOptions) (*Plan, *lock.Lock, error) {
	if o.Seed == 0 {
		return nil, nil, fmt.Errorf("%w: seed must be a positive integer", ErrSeed)
	}
	l, err := lock.Load(o.LockPath)
	if err != nil {
		return nil, nil, err
	}
	tpls, err := LoadTemplates(o.TemplatesDir)
	if err != nil {
		return nil, nil, err
	}
	reg, keys := o.Registry, o.Keys
	if reg == nil || keys == nil {
		src := thmod.FromLock(l)
		dir, err := src.Dir(ctx)
		if err != nil {
			return nil, nil, err
		}
		if reg == nil {
			if reg, err = thmod.LoadRegistry(dir); err != nil {
				return nil, nil, err
			}
		}
		if keys == nil {
			keys = TestKeys{Src: src}
		}
	}
	p, err := NewPlan(ctx, Options{Seed: o.Seed, Scale: o.Scale, Templates: tpls, Registry: reg, Keys: keys})
	if err != nil {
		return nil, nil, err
	}
	return p, l, nil
}

// Generate plans and writes the corpus, and checks a full corpus meets the counts.
func Generate(ctx context.Context, o GenerateOptions) (*Meta, error) {
	p, l, err := Load(ctx, o)
	if err != nil {
		return nil, err
	}
	if o.Scale == ScaleFull {
		c := p.Counts()
		if c.Keys < MinKeys || c.Decoys < MinDecoys {
			return nil, fmt.Errorf("%w: full corpus has %d keys and %d decoys, needs %d and %d", ErrTemplate, c.Keys, c.Decoys, MinKeys, MinDecoys)
		}
	}
	if err := os.MkdirAll(o.BuildDir, 0o755); err != nil {
		return nil, err
	}
	if err := checkIgnored(ctx, o.BuildDir); err != nil {
		return nil, err
	}
	return p.Write(ctx, o.BuildDir, l.TokenHound.Version)
}

// buildProbes are paths under the build directory that hold keys or tool output:
// each must be gitignored when the build directory is inside a git work tree.
var buildProbes = []string{
	"probe", CorpusDir + "/tree/probe", CorpusDir + "/repo/probe", "results/probe", "fairness/probe", "bin/probe",
	GroundTruthFile, BenchTruthFile, HashFile, ManifestFile, MetaFile, "summary.json", "fairness.json",
}

// checkIgnored refuses to write the marker-free corpus into a git work tree
// unless git ignores the whole build directory there, so nothing it holds can be
// committed by accident. Only git's "not a git repository" answer counts as
// outside a work tree; any other git failure refuses (fails closed).
func checkIgnored(ctx context.Context, buildDir string) error {
	abs, err := filepath.Abs(buildDir)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "git", "-C", abs, "rev-parse", "--show-toplevel")
	cmd.Env = thmod.GitEnv("LC_ALL=C")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	top, err := cmd.Output()
	if err != nil {
		if strings.Contains(stderr.String(), "not a git repository") {
			return nil
		}
		return fmt.Errorf("cannot tell whether %s is gitignored: git failed", filepath.ToSlash(buildDir))
	}
	for _, p := range buildProbes {
		probe := filepath.Join(abs, filepath.FromSlash(p))
		cmd := exec.CommandContext(ctx, "git", "-C", strings.TrimSpace(string(top)), "check-ignore", "-q", "--no-index", probe)
		cmd.Env = thmod.GitEnv()
		if cmd.Run() != nil {
			return fmt.Errorf("%w: %s is inside a git work tree and %s is not ignored; the build directory holds keys without the marker and must never be committed",
				ErrTemplate, filepath.ToSlash(buildDir), p)
		}
	}
	return nil
}

// ReadMeta reads build/corpus.json.
func ReadMeta(buildDir string) (*Meta, error) {
	data, err := os.ReadFile(filepath.Join(buildDir, MetaFile))
	if err != nil {
		return nil, fmt.Errorf("no corpus in %s: run make corpus first", buildDir)
	}
	var m Meta
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%s does not parse", MetaFile)
	}
	return &m, nil
}
