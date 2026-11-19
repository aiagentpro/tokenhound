// Command bench runs the agent-leak benchmark.
//
//	bench corpus    --seed N [--scale full|small]   generate build/corpus and the ground truth
//	bench run                                        run TokenHound, gitleaks and TruffleHog in containers
//	bench normalize                                  map raw tool outputs to {tool, path, line, commit, provider}
//	bench fairness  [--discover]                     check competitor rules on one-key fixtures
//	bench score                                      write build/summary.json
//	bench selfscan  [--dir .]                        TokenHound scan of the repo itself: zero findings
//	bench publish   [--date YYYY-MM-DD]              write results/<date>/summary.json and RESULTS.md (full run, published seed)
//	bench published [--field path|seed|scale]        print the newest published summary's path, seed or scale
//	bench compare   [--published FILE]               build/summary.json must equal the newest published summary
//	bench agent-baseline --agent claude-code|codex   run a coding agent on the corpus in a container and score it
//	                     [--model M] [--max-turns N] [--timeout D] [--preflight]
//	bench publish-baseline --agent A [--date D]       write results/<date>/baseline-<agent>.json and RESULTS.md
//
// Exit codes: 0 success, 1 a tool, fairness or I/O failure, 2 bad usage, seed,
// template or lock file, or a missing agent API key.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/aiagentpro/tokenhound/benchmark/internal/agent"
	"github.com/aiagentpro/tokenhound/benchmark/internal/corpus"
	"github.com/aiagentpro/tokenhound/benchmark/internal/fairness"
	"github.com/aiagentpro/tokenhound/benchmark/internal/lock"
	"github.com/aiagentpro/tokenhound/benchmark/internal/normalize"
	"github.com/aiagentpro/tokenhound/benchmark/internal/publish"
	"github.com/aiagentpro/tokenhound/benchmark/internal/run"
	"github.com/aiagentpro/tokenhound/benchmark/internal/score"
	"github.com/aiagentpro/tokenhound/benchmark/internal/thmod"
	"github.com/aiagentpro/tokenhound/benchmark/internal/tuned"
)

// defaultToolTimeout bounds one container run: a full corpus takes well under a
// minute per tool, so 20 minutes only stops a hung tool.
const defaultToolTimeout = 20 * time.Minute

const usage = `usage: bench <corpus|run|normalize|fairness|score|selfscan|publish|published|compare|agent-baseline|publish-baseline> [flags]`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := mainCode(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// errUsage marks bad command lines and inputs (exit 2).
var errUsage = errors.New("usage")

func mainCode(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	// The pinned TokenHound tree is exported per run and removed at its end.
	defer thmod.Cleanup()
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "corpus":
		err = cmdCorpus(ctx, args[1:], stdout)
	case "run":
		err = cmdRun(ctx, args[1:], stdout)
	case "normalize":
		err = cmdNormalize(args[1:], stdout)
	case "fairness":
		err = cmdFairness(ctx, args[1:], stdout)
	case "score":
		err = cmdScore(args[1:], stdout)
	case "selfscan":
		err = cmdSelfScan(ctx, args[1:], stdout)
	case "publish":
		err = cmdPublish(args[1:], stdout)
	case "published":
		err = cmdPublished(args[1:], stdout)
	case "compare":
		err = cmdCompare(args[1:], stdout)
	case "agent-baseline":
		err = cmdAgentBaseline(ctx, args[1:], stdout)
	case "publish-baseline":
		err = cmdPublishBaseline(args[1:], stdout)
	case "-h", "--help", "help":
		_, _ = fmt.Fprintln(stdout, usage)
		return 0
	default:
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	if err == nil {
		return 0
	}
	_, _ = fmt.Fprintln(stderr, "bench "+args[0]+": "+err.Error())
	switch {
	case errors.Is(err, errUsage), errors.Is(err, corpus.ErrTemplate), errors.Is(err, corpus.ErrSeed),
		errors.Is(err, lock.ErrInvalid), errors.Is(err, thmod.ErrBadInput), errors.Is(err, fairness.ErrRules),
		errors.Is(err, publish.ErrInput), errors.Is(err, agent.ErrNoKey), errors.Is(err, agent.ErrUnknown):
		return 2
	}
	return 1
}

type common struct {
	build     string
	lockPath  string
	templates string
}

func (c *common) register(fs *flag.FlagSet) {
	fs.StringVar(&c.build, "build", "build", "build directory")
	fs.StringVar(&c.lockPath, "lock", "tools.lock", "tools.lock path")
	fs.StringVar(&c.templates, "templates", "templates", "templates directory")
}

func parse(fs *flag.FlagSet, args []string) error {
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected argument %q", errUsage, fs.Arg(0))
	}
	return nil
}

// parseSeed accepts a positive decimal integer.
func parseSeed(s string) (uint64, error) {
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil || v == 0 {
		return 0, fmt.Errorf("%w: --seed must be a positive integer, got %q", corpus.ErrSeed, s)
	}
	return v, nil
}

func cmdCorpus(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("corpus", flag.ContinueOnError)
	var c common
	c.register(fs)
	seedStr := fs.String("seed", "", "corpus seed (positive integer)")
	scale := fs.String("scale", corpus.ScaleFull, "corpus scale: full or small")
	if err := parse(fs, args); err != nil {
		return err
	}
	seed, err := parseSeed(*seedStr)
	if err != nil {
		return err
	}
	meta, err := corpus.Generate(ctx, corpus.GenerateOptions{
		Seed: seed, Scale: *scale, BuildDir: c.build, TemplatesDir: c.templates, LockPath: c.lockPath,
	})
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "corpus: seed %d, %d keys over %d providers and %d surfaces, %d decoys, sha256 %s\n",
		meta.Seed, meta.Counts.Keys, meta.Counts.Providers, meta.Counts.Surfaces, meta.Counts.Decoys, meta.TreeSHA256)
	return nil
}

func cmdRun(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	var c common
	c.register(fs)
	timeout := fs.Duration("tool-timeout", defaultToolTimeout, "longest a single container run may take (0 for no limit)")
	configs := fs.String("configs", tuned.Dir, "directory of the committed tuned competitor configs")
	if err := parse(fs, args); err != nil {
		return err
	}
	l, err := lock.Load(c.lockPath)
	if err != nil {
		return err
	}
	return run.Run(ctx, run.Options{BuildDir: c.build, Lock: l, Log: stdout, Timeout: *timeout, ConfigDir: *configs})
}

func cmdNormalize(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("normalize", flag.ContinueOnError)
	var c common
	c.register(fs)
	rules := fs.String("rules", "fairness/rules.json", "competitor rule map")
	if err := parse(fs, args); err != nil {
		return err
	}
	rm, err := fairness.LoadRules(*rules)
	if err != nil {
		return err
	}
	n, err := normalize.All(c.build, rm.ProviderOf)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "normalize: %d records\n", n)
	return nil
}

func cmdFairness(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("fairness", flag.ContinueOnError)
	var c common
	c.register(fs)
	rules := fs.String("rules", "fairness/rules.json", "competitor rule map")
	discover := fs.Bool("discover", false, "print the rules each tool fires on every detector instead of checking")
	timeout := fs.Duration("tool-timeout", defaultToolTimeout, "longest a single container run may take (0 for no limit)")
	if err := parse(fs, args); err != nil {
		return err
	}
	l, err := lock.Load(c.lockPath)
	if err != nil {
		return err
	}
	return fairness.Run(ctx, fairness.Options{
		BuildDir: c.build, TemplatesDir: c.templates, Lock: l, LockPath: c.lockPath, RulesPath: *rules, Discover: *discover, Log: stdout, Timeout: *timeout,
	})
}

func cmdScore(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("score", flag.ContinueOnError)
	var c common
	c.register(fs)
	if err := parse(fs, args); err != nil {
		return err
	}
	l, err := lock.Load(c.lockPath)
	if err != nil {
		return err
	}
	s, err := score.FromBuild(c.build, l)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "score: nfr1.pass=%t precision_verified=%s tokenhound recall=%s union recall=%s\n",
		s.NFR1.Pass, fmtRatio(s.NFR1.PrecisionVerified), fmtRatio(s.NFR1.TokenHoundRecall), fmtRatio(s.NFR1.UnionRecall))
	return nil
}

func fmtRatio(p *float64) string {
	if p == nil {
		return "n/a"
	}
	return strconv.FormatFloat(*p, 'f', 4, 64)
}

func cmdSelfScan(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("selfscan", flag.ContinueOnError)
	var c common
	c.register(fs)
	dir := fs.String("dir", ".", "directory to scan")
	if err := parse(fs, args); err != nil {
		return err
	}
	l, err := lock.Load(c.lockPath)
	if err != nil {
		return err
	}
	found, err := thmod.FromLock(l).SelfScan(ctx, *dir)
	if err != nil {
		return err
	}
	if len(found) > 0 {
		return fmt.Errorf("tokenhound found %d keys in the repository:\n  %s", len(found), strings.Join(found, "\n  "))
	}
	_, _ = fmt.Fprintln(stdout, "selfscan: tokenhound scan "+*dir+" "+strings.Join(thmod.SelfScanFlags, " ")+" reports zero findings")
	return nil
}

func cmdPublish(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("publish", flag.ContinueOnError)
	var c common
	c.register(fs)
	date := fs.String("date", "", "run date YYYY-MM-DD (default today, UTC)")
	results := fs.String("results", publish.ResultsDir, "published results directory")
	md := fs.String("results-md", publish.ResultsMD, "results page to write")
	seed := fs.Uint64("seed", publish.PublishedSeed, "the published seed the run must use")
	repo := fs.String("repo", ".", "benchmark repository whose run inputs must be committed")
	if err := parse(fs, args); err != nil {
		return err
	}
	path, err := publish.Publish(publish.Options{BuildDir: c.build, ResultsDir: *results, ResultsMD: *md, Date: *date, Seed: *seed, RepoDir: *repo})
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "publish: wrote %s and %s (leak-checked)\n", filepathSlash(path), *md)
	return nil
}

func cmdPublished(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("published", flag.ContinueOnError)
	results := fs.String("results", publish.ResultsDir, "published results directory")
	field := fs.String("field", "path", "what to print: path, seed or scale")
	if err := parse(fs, args); err != nil {
		return err
	}
	path, err := publish.Newest(*results)
	if err != nil {
		return err
	}
	if *field == "path" {
		_, _ = fmt.Fprintln(stdout, filepathSlash(path))
		return nil
	}
	s, err := publish.ReadSummary(path)
	if err != nil {
		return err
	}
	switch *field {
	case "seed":
		_, _ = fmt.Fprintln(stdout, s.Seed)
	case "scale":
		_, _ = fmt.Fprintln(stdout, s.Scale)
	default:
		return fmt.Errorf("%w: --field must be path, seed or scale", errUsage)
	}
	return nil
}

func cmdCompare(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	var c common
	c.register(fs)
	results := fs.String("results", publish.ResultsDir, "published results directory")
	pub := fs.String("published", "", "published summary to compare against (default the newest under --results)")
	if err := parse(fs, args); err != nil {
		return err
	}
	path := *pub
	if path == "" {
		var err error
		if path, err = publish.Newest(*results); err != nil {
			return err
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%w: cannot read %s", publish.ErrInput, filepathSlash(path))
	}
	got, err := os.ReadFile(filepath.Join(c.build, score.SummaryFile))
	if err != nil {
		return fmt.Errorf("%w: no %s; run the bench first", publish.ErrInput, score.SummaryFile)
	}
	if err := publish.Compare(want, got); err != nil {
		var d *publish.DiffError
		if errors.As(err, &d) {
			return fmt.Errorf("does not reproduce %s: %w", filepathSlash(path), err)
		}
		return err
	}
	_, _ = fmt.Fprintf(stdout, "compare: build/summary.json reproduces %s exactly (corpus hash and every number)\n", filepathSlash(path))
	_, _ = fmt.Fprintln(stdout, publish.ReproduceSkipsBaselines)
	return nil
}

func filepathSlash(p string) string { return filepath.ToSlash(p) }

func cmdAgentBaseline(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("agent-baseline", flag.ContinueOnError)
	var c common
	c.register(fs)
	name := fs.String("agent", "", "agent to run: "+strings.Join(agent.Names(), ", "))
	model := fs.String("model", "", "model id (default the one pinned in tools.lock)")
	maxTurns := fs.Int("max-turns", agent.DefaultMaxTurns, "turn cap: the agent is stopped after this many model steps")
	timeout := fs.Duration("timeout", agent.DefaultTimeout, "wall-clock cap of the agent run")
	preflight := fs.Bool("preflight", false, "only check the agent name and its API key, then exit")
	keep := fs.Bool("keep-workspace", false, "keep build/agent/<agent>/home (the agent's copy of the corpus)")
	repo := fs.String("repo", ".", "benchmark repository (agents/, cmd/egress, cmd/fakeagent)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *name == "" {
		return fmt.Errorf("%w: --agent is required (%s)", errUsage, strings.Join(agent.Names(), ", "))
	}
	d, err := agent.Lookup(*name)
	if err != nil {
		return err
	}
	// The key first: without it nothing is built, started or written.
	key, err := d.Key(os.Getenv)
	if err != nil {
		return err
	}
	if *preflight {
		_, _ = fmt.Fprintf(stdout, "agent-baseline: %s set, %s baseline can run\n", d.KeyEnv, d.Display)
		return nil
	}
	if *maxTurns <= 0 || *timeout <= 0 {
		return fmt.Errorf("%w: --max-turns and --timeout must be positive", errUsage)
	}
	l, err := lock.Load(c.lockPath)
	if err != nil {
		return err
	}
	br, err := agent.Run(ctx, agent.Options{Def: d, Lock: l, BuildDir: c.build, RepoDir: *repo, Model: *model,
		MaxTurns: *maxTurns, Timeout: *timeout, Log: stdout, KeepWorkspace: *keep})
	if err != nil {
		return err
	}
	s, err := score.BaselineFromBuild(c.build, d.Name, l, []string{key})
	if err != nil {
		return err
	}
	b := s.Baselines[d.Name]
	capped := ""
	if br.Capped {
		capped = " (capped: " + br.CapReason + ")"
	}
	perr := ""
	if br.ParseError != "" {
		perr = ", parse_error: " + br.ParseError
	}
	_, _ = fmt.Fprintf(stdout, "agent-baseline: %s %s, model %s: %d turns in %.0fs%s; precision %s recall %s live-call accuracy %s; egress refused %d%s\n",
		d.Display, br.CLIVersion, br.Model, br.TurnsUsed, br.DurationSeconds, capped, fmtRatio(b.Score.Overall.Precision),
		fmtRatio(b.Score.Overall.Recall), fmtRatio(b.LiveCallAccuracy.Value), br.Egress.Refused, perr)
	_, _ = fmt.Fprintf(stdout, "agent-baseline: wrote %s (raw transcript under build/agent/%s, never committed)\n",
		filepathSlash(filepath.Join(c.build, score.AgentDir, d.Name, score.BaselineFile)), d.Name)
	return nil
}

func cmdPublishBaseline(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("publish-baseline", flag.ContinueOnError)
	var c common
	c.register(fs)
	name := fs.String("agent", "", "agent whose build/agent/<agent>/baseline.json to publish")
	date := fs.String("date", "", "results date YYYY-MM-DD (default the run's date)")
	results := fs.String("results", publish.ResultsDir, "published results directory")
	md := fs.String("results-md", publish.ResultsMD, "results page to write")
	seed := fs.Uint64("seed", publish.PublishedSeed, "the published seed the run must use")
	repo := fs.String("repo", ".", "benchmark repository whose run inputs must be committed")
	allowFailed := fs.Bool("allow-failed", false, "publish a failed run (parse error, no turn, non-zero exit without a cap), marked as failed")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *name == "" {
		return fmt.Errorf("%w: --agent is required", errUsage)
	}
	if _, err := agent.Lookup(*name); err != nil {
		return err
	}
	path, err := publish.PublishBaseline(publish.BaselineOptions{BuildDir: c.build, Agent: *name, ResultsDir: *results,
		ResultsMD: *md, Date: *date, Seed: *seed, RepoDir: *repo, LockPath: c.lockPath, AllowFailed: *allowFailed})
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "publish-baseline: wrote %s and %s (leak-checked)\n", filepathSlash(path), *md)
	return nil
}
