// Package run builds the TokenHound benchmark binary and runs TokenHound, gitleaks
// and TruffleHog in containers with --network none over the corpus, in directory
// mode (build/corpus/tree) and git mode (build/corpus/repo). Raw outputs go to
// build/results/<tool>/. Only the TokenHound build and image pulls use the network.
package run

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/aiagentpro/tokenhound/benchmark/internal/corpus"
	"github.com/aiagentpro/tokenhound/benchmark/internal/lock"
	"github.com/aiagentpro/tokenhound/benchmark/internal/normalize"
	"github.com/aiagentpro/tokenhound/benchmark/internal/thmod"
	"github.com/aiagentpro/tokenhound/benchmark/internal/truth"
	"github.com/aiagentpro/tokenhound/benchmark/internal/tuned"
)

// EnvDocker overrides the container CLI (default docker).
const EnvDocker = "BENCH_DOCKER"

// The build directory is the one bind mount of every container, read-only at
// normalize.ContainerRoot. (Mounting a directory that the harness deletes and
// recreates directly, such as build/corpus/tree, trips a stale-path cache in
// Docker Desktop; its parent stays valid.)
const workMount = normalize.ContainerRoot

// Options configure Run.
type Options struct {
	BuildDir string
	Lock     *lock.Lock
	Log      io.Writer
	Timeout  time.Duration // per container run; 0 for none
	// ConfigDir holds the committed tuned competitor configs (configs/).
	ConfigDir string
}

// ToolError names the tool that failed.
type ToolError struct {
	Tool   string
	Target string
	Msg    string
}

func (e *ToolError) Error() string {
	if e.Target == "" {
		return e.Tool + ": " + e.Msg
	}
	return e.Tool + " (" + e.Target + "): " + e.Msg
}

// Versions is build/results/versions.json: what each tool reports at run time.
type Versions map[string]VersionInfo

// VersionInfo is one tool's pinned and reported version.
type VersionInfo struct {
	Pinned   string `json:"pinned"`
	Reported string `json:"reported"`
	Image    string `json:"image"`
}

// VersionsFile is the versions file name under build/results.
const VersionsFile = "versions.json"

// RunRecord is build/results/versions.json: the corpus the run scanned, what
// each tool reported and the tuned configs the competitors ran with. The scorer
// refuses results of another corpus.
type RunRecord struct {
	Seed         uint64                   `json:"seed"`
	CorpusSHA256 string                   `json:"corpus_sha256"`
	Tools        Versions                 `json:"tools"`
	TunedConfigs map[string]*tuned.Config `json:"tuned_configs"`
}

// ConfigsDir is where the tuned configs are copied under the build directory,
// so containers read them from the build mount.
const ConfigsDir = "configs"

// Run runs the whole bench over an existing corpus.
func Run(ctx context.Context, o Options) error {
	// A missing or invalid tuned config fails before anything runs, naming the tool.
	cfgDir := o.ConfigDir
	if cfgDir == "" {
		cfgDir = tuned.Dir
	}
	cfgs, err := tuned.LoadAll(cfgDir)
	if err != nil {
		return err
	}
	meta, err := corpus.ReadMeta(o.BuildDir)
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(o.BuildDir)
	if err != nil {
		return err
	}
	o.BuildDir = abs
	if err := tuned.Copy(cfgDir, filepath.Join(abs, ConfigsDir), cfgs); err != nil {
		return err
	}
	r := &Runner{Lock: o.Lock, Docker: dockerCLI(), Log: o.Log, Work: abs, Timeout: o.Timeout, Tuned: cfgs}
	if err := r.Pull(ctx); err != nil {
		return err
	}
	bin, err := r.BuildTokenHound(ctx, filepath.Join(abs, "bin"))
	if err != nil {
		return err
	}
	r.Bin, r.Truth = "bin/"+filepath.Base(bin), corpus.BenchTruthFile
	resDir := filepath.Join(abs, "results")
	if err := os.RemoveAll(resDir); err != nil {
		return err
	}
	vers, err := r.Versions(ctx)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(resDir, 0o755); err != nil {
		return err
	}
	vb, _ := json.MarshalIndent(RunRecord{Seed: meta.Seed, CorpusSHA256: meta.TreeSHA256, Tools: vers, TunedConfigs: cfgs}, "", "  ")
	if err := os.WriteFile(filepath.Join(resDir, VersionsFile), append(vb, '\n'), 0o644); err != nil {
		return err
	}
	for _, target := range []string{truth.TargetTree, truth.TargetRepo} {
		for _, id := range lock.Runs {
			out := filepath.Join(resDir, id.Dir())
			if err := os.MkdirAll(out, 0o755); err != nil {
				return err
			}
			fmt.Fprintf(r.Log, "run: %s (%s config) on %s (network none)\n", id.Tool, id.Variant, target)
			if err := r.ToolRun(ctx, id, target, corpus.CorpusDir+"/"+target, out); err != nil {
				return err
			}
		}
	}
	return nil
}

func dockerCLI() string {
	if v := os.Getenv(EnvDocker); v != "" {
		return v
	}
	return "docker"
}

// Runner runs tools in containers.
type Runner struct {
	Lock   *lock.Lock
	Docker string
	Log    io.Writer
	Work   string // host build directory, mounted read-only at /work
	Bin    string // slash path of the linux TokenHound benchmark binary under Work
	Truth  string // slash path of bench-truth.json under Work
	Commit string // the commit the TokenHound binary was built from
	// Timeout bounds each container run (0: none); --tool-timeout.
	Timeout time.Duration
	// Tuned holds each competitor's tuned config (configs/), copied to
	// ConfigsDir under Work.
	Tuned map[string]*tuned.Config
	// TruffleHogFiltered adds a second TruffleHog run with
	// --results=filtered_unverified (fairness only), written to FilteredFile.
	TruffleHogFiltered bool
}

// FilteredFile is the raw output of the TruffleHog run with
// --results=filtered_unverified.
func FilteredFile(target string) string { return target + ".filtered.json" }

// NewRunner returns a runner for competitors only (no TokenHound binary).
func NewRunner(l *lock.Lock, work string, log io.Writer) (*Runner, error) {
	abs, err := filepath.Abs(work)
	if err != nil {
		return nil, err
	}
	return &Runner{Lock: l, Docker: dockerCLI(), Log: log, Work: abs}, nil
}

// ScanRoot is the container path of a directory under the build directory.
func ScanRoot(rel string) string { return workMount + "/" + rel }

// Pull fetches every pinned image that is not present yet.
func (r *Runner) Pull(ctx context.Context) error {
	for _, tool := range lock.Tools {
		img := r.Lock.Image(tool)
		if exec.CommandContext(ctx, r.Docker, "image", "inspect", img).Run() == nil {
			continue
		}
		fmt.Fprintf(r.Log, "run: pulling %s\n", img)
		cmd := exec.CommandContext(ctx, r.Docker, "pull", "-q", img)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return &ToolError{Tool: tool, Msg: "cannot pull " + img + ": " + firstLine(stderr.String())}
		}
	}
	return nil
}

// ServerArch returns the container engine's architecture as a GOARCH value.
func (r *Runner) ServerArch(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, r.Docker, "version", "--format", "{{.Server.Arch}}").Output()
	if err != nil {
		return "", &ToolError{Tool: "docker", Msg: "the container engine is not reachable"}
	}
	switch a := strings.TrimSpace(string(out)); a {
	case "amd64", "x86_64":
		return "amd64", nil
	case "arm64", "aarch64":
		return "arm64", nil
	default:
		return "", &ToolError{Tool: "docker", Msg: "unsupported engine architecture " + a}
	}
}

// BuildTokenHound builds the pinned TokenHound commit (exported from this
// checkout) with -tags benchmark for the engine's linux architecture. This is the
// only step that may use the network (TokenHound's public Go dependencies).
func (r *Runner) BuildTokenHound(ctx context.Context, binDir string) (string, error) {
	arch, err := r.ServerArch(ctx)
	if err != nil {
		return "", err
	}
	src := thmod.FromLock(r.Lock)
	dir, commit, err := src.Resolve(ctx)
	if err != nil {
		return "", &ToolError{Tool: lock.TokenHound, Msg: err.Error()}
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", err
	}
	out := filepath.Join(binDir, "tokenhound-benchmark-linux-"+arch)
	version := r.Lock.TokenHound.Commit
	semver := "0.0.0-dev." + version[:12]
	ldflags := "-X github.com/aiagentpro/tokenhound/internal/cli.Version=" + semver +
		" -X github.com/aiagentpro/tokenhound/internal/cli.Commit=" + commit
	r.Commit = commit
	fmt.Fprintf(r.Log, "run: building tokenhound %s with -tags benchmark for linux/%s\n", version, arch)
	cmd := exec.CommandContext(ctx, "go", "build", "-tags", "benchmark", "-trimpath", "-ldflags", ldflags, "-o", out, "./cmd/tokenhound")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=-mod=readonly")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", &ToolError{Tool: lock.TokenHound, Msg: "benchmark build failed: " + firstLine(stderr.String())}
	}
	return out, nil
}

// spec is one container invocation.
type spec struct {
	tool  string
	image string
	entry string
	env   []string
	args  []string
}

// GitconfigFile is a git config under the build directory that marks every
// directory safe, so git in a container reads the read-only corpus repo whatever
// its owner uid (on Linux runners the bind-mounted files keep the host uid).
const GitconfigFile = "bench.gitconfig"

const gitconfigBody = "[safe]\n\tdirectory = *\n"

// gitEnv lets git read the read-only corpus repo whatever its owner uid. The
// GIT_CONFIG_COUNT form reaches gitleaks' and TruffleHog's git; TokenHound passes
// only GIT_CONFIG_GLOBAL to git (internal/gitx envAllow), so the same setting also
// comes from GitconfigFile through GIT_CONFIG_GLOBAL.
var gitEnv = []string{
	"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=safe.directory", "GIT_CONFIG_VALUE_0=*",
	"GIT_CONFIG_GLOBAL=" + ScanRoot(GitconfigFile),
}

// writeGitconfig writes GitconfigFile under the build directory, before the
// read-only mount.
func (r *Runner) writeGitconfig() error {
	return os.WriteFile(filepath.Join(r.Work, GitconfigFile), []byte(gitconfigBody), 0o644)
}

func (r *Runner) docker(ctx context.Context, s spec, stdout, stderr io.Writer) (int, error) {
	if err := r.writeGitconfig(); err != nil {
		return 0, &ToolError{Tool: s.tool, Msg: "cannot write " + GitconfigFile + ": " + err.Error()}
	}
	args := []string{"run", "--rm", "--network", "none", "--cap-drop", "ALL", "--security-opt", "no-new-privileges"}
	host := r.Work
	if runtime.GOOS == "windows" {
		host = filepath.ToSlash(host)
	}
	args = append(args, "--mount", "type=bind,source="+host+",target="+workMount+",readonly")
	for _, e := range append(append([]string(nil), gitEnv...), s.env...) {
		args = append(args, "-e", e)
	}
	if s.entry != "" {
		args = append(args, "--entrypoint", s.entry)
	}
	args = append(args, s.image)
	args = append(args, s.args...)
	if r.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.Timeout)
		defer cancel()
	}
	// Docker Desktop's file sharing can lag behind a directory that was just
	// recreated; the engine then refuses the bind mount (exit 125). Retry briefly.
	for attempt := 0; ; attempt++ {
		// A named container can be killed on cancel or timeout: killing the docker
		// CLI alone would leave the container running.
		name := fmt.Sprintf("bench-%s-%d-%d", s.tool, os.Getpid(), containerSeq.Add(1))
		full := append([]string{args[0], "--name", name}, args[1:]...)
		var out, errb bytes.Buffer
		cmd := exec.Command(r.Docker, full...)
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := cmd.Start(); err != nil {
			return -1, &ToolError{Tool: s.tool, Msg: "cannot start the container engine"}
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		var err error
		select {
		case err = <-done:
		case <-ctx.Done():
			_ = exec.Command(r.Docker, "kill", name).Run()
			<-done
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return -1, &ToolError{Tool: s.tool, Msg: fmt.Sprintf("timed out after %s (raise --tool-timeout)", r.Timeout)}
			}
			return -1, &ToolError{Tool: s.tool, Msg: "cancelled; container " + name + " killed"}
		}
		var ee *exec.ExitError
		code := 0
		switch {
		case errors.As(err, &ee):
			code = ee.ExitCode()
		case err != nil:
			return -1, &ToolError{Tool: s.tool, Msg: "cannot start the container engine"}
		}
		if code == 125 && strings.Contains(errb.String(), "bind source path does not exist") && attempt < 10 {
			time.Sleep(time.Second)
			continue
		}
		_, _ = stdout.Write(out.Bytes())
		_, _ = stderr.Write(errb.Bytes())
		return code, nil
	}
}

// containerSeq numbers container names within one process.
var containerSeq atomic.Int64

func (r *Runner) tokenhoundSpec(args ...string) spec {
	return spec{
		tool: lock.TokenHound, image: r.Lock.TokenHound.RunnerImage, entry: ScanRoot(r.Bin),
		env:  []string{"TOKENHOUND_BENCH_TRUTH=" + ScanRoot(r.Truth), "NO_COLOR=1"},
		args: args,
	}
}

// Versions asks each tool for its version, offline, and checks it equals the pin.
func (r *Runner) Versions(ctx context.Context) (Versions, error) {
	v := Versions{}
	checks := []struct {
		tool string
		s    spec
	}{
		{lock.TokenHound, r.tokenhoundSpec("version", "--format", "json")},
		{lock.Gitleaks, spec{tool: lock.Gitleaks, image: r.Lock.Gitleaks.Image, args: []string{"version"}}},
		{lock.TruffleHog, spec{tool: lock.TruffleHog, image: r.Lock.TruffleHog.Image, args: []string{"--version"}}},
	}
	for _, c := range checks {
		var out, errb bytes.Buffer
		code, err := r.docker(ctx, c.s, &out, &errb)
		if err != nil {
			return nil, err
		}
		if code != 0 {
			return nil, &ToolError{Tool: c.tool, Msg: fmt.Sprintf("version check exited %d: %s", code, firstLine(errb.String()))}
		}
		pinned := r.Lock.Version(c.tool)
		var reported string
		if c.tool == lock.TokenHound {
			var tv struct {
				Version string `json:"version"`
				Commit  string `json:"commit"`
			}
			if err := json.Unmarshal(out.Bytes(), &tv); err != nil {
				return nil, &ToolError{Tool: c.tool, Msg: "version --format json printed no JSON"}
			}
			if r.Commit == "" || tv.Commit != r.Commit {
				return nil, &ToolError{Tool: c.tool, Msg: "binary reports commit " + tv.Commit + ", built from " + r.Commit}
			}
			reported = tv.Version + " " + tv.Commit
		} else {
			// The version line, wherever the tool prints it, matched as a whole
			// version (8.30.1 never matches 8.30.10 or 18.30.1).
			want := regexp.MustCompile(`(^|[^0-9A-Za-z.])v?` + regexp.QuoteMeta(strings.TrimPrefix(pinned, "v")) + `($|[^0-9A-Za-z.])`)
			found := false
			for _, l := range strings.Split(out.String()+"\n"+errb.String(), "\n") {
				if want.MatchString(l) {
					reported, found = truncate(strings.TrimSpace(l)), true
					break
				}
			}
			if !found {
				return nil, &ToolError{Tool: c.tool, Msg: "image does not report version " + pinned + " pinned in tools.lock"}
			}
		}
		v[c.tool] = VersionInfo{Pinned: pinned, Reported: reported, Image: r.Lock.Image(c.tool)}
	}
	return v, nil
}

// Tool runs one tool with its default config on one target (see ToolRun).
func (r *Runner) Tool(ctx context.Context, tool, target, scanRel, outDir string) error {
	return r.ToolRun(ctx, lock.RunID{Tool: tool, Variant: lock.Default}, target, scanRel, outDir)
}

// ToolRun runs one tool with one config variant on one target: the directory
// scanRel (a slash path under the build directory) in directory mode for the
// tree, in git mode for the repo. The tuned variant appends the tool's tuned
// arguments to the default invocation. outDir receives the raw output files.
func (r *Runner) ToolRun(ctx context.Context, id lock.RunID, target, scanRel, outDir string) error {
	tool := id.Tool
	if tool == lock.TokenHound && id.Variant != lock.Default {
		return fmt.Errorf("tokenhound runs with its default config only")
	}
	var extra []string
	switch id.Variant {
	case lock.Default:
	case lock.Tuned:
		c := r.Tuned[tool]
		if c == nil {
			return &ToolError{Tool: tool, Target: target, Msg: "no tuned config loaded (configs/" + tuned.ArgsFile(tool) + ")"}
		}
		extra = c.Resolved(ScanRoot(ConfigsDir))
	default:
		return fmt.Errorf("unknown config variant %s", id.Variant)
	}
	root := ScanRoot(scanRel)
	var runs []struct {
		file string
		s    spec
	}
	add := func(file string, s spec) {
		runs = append(runs, struct {
			file string
			s    spec
		}{file, s})
	}
	switch tool {
	case lock.TokenHound:
		args := []string{"scan", root, "--format", "json", "--deterministic", "--no-color"}
		if target == truth.TargetRepo {
			args = append(args, "--history")
		}
		add(normalize.RawFile(tool, target), r.tokenhoundSpec(args...))
	case lock.Gitleaks:
		mode := "dir"
		if target == truth.TargetRepo {
			mode = "git"
		}
		add(normalize.RawFile(tool, target), spec{tool: tool, image: r.Lock.Gitleaks.Image, args: append([]string{
			mode, root, "--no-banner", "--report-format", "json", "--report-path", "-", "--exit-code", "0",
			"--log-level", "warn", "--redact",
		}, extra...)})
	case lock.TruffleHog:
		src := []string{"filesystem", root}
		if target == truth.TargetRepo {
			src = []string{"git", "file://" + root}
		}
		// --allow-verification-overlap in every run, default included: without it
		// TruffleHog drops one of two results that overlapping detectors find in the
		// same chunk, picking which in Go map order, so the same corpus scores
		// differently from run to run (seed 20261113: one AzureOpenAI location). With
		// verification off the flag only keeps both results, so it cannot lower
		// TruffleHog's recall (a kept result may be an FP). See METHOD.md, Tools and
		// configs.
		base := append(append(src, "--json", "--no-verification", "--allow-verification-overlap", "--no-update", "--no-color"), extra...)
		// Default results (verified, unknown, unverified). The corpus is marker-free,
		// so TruffleHog's false-positive word filter has nothing of ours to drop.
		add(normalize.RawFile(tool, target), spec{tool: tool, image: r.Lock.TruffleHog.Image, args: base})
		if r.TruffleHogFiltered {
			add(FilteredFile(target), spec{tool: tool, image: r.Lock.TruffleHog.Image,
				args: append(append([]string(nil), base...), "--results=filtered_unverified")})
		}
	default:
		return fmt.Errorf("unknown tool %s", tool)
	}
	for _, run := range runs {
		var out, errb bytes.Buffer
		code, err := r.docker(ctx, run.s, &out, &errb)
		if err != nil {
			return err
		}
		logName := strings.TrimSuffix(run.file, ".json") + ".stderr.log"
		_ = os.WriteFile(filepath.Join(outDir, logName), errb.Bytes(), 0o644)
		// TokenHound exits 1 when a finding matches fail_on (live keys); 2 is an error.
		if code != 0 && !(tool == lock.TokenHound && code == 1) {
			return &ToolError{Tool: tool, Target: target, Msg: fmt.Sprintf("exited %d: %s", code, lastLine(errb.String()))}
		}
		if err := os.WriteFile(filepath.Join(outDir, run.file), out.Bytes(), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return truncate(s)
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return truncate(strings.TrimSpace(s))
}

func truncate(s string) string {
	if len(s) > 300 {
		return s[:300]
	}
	return s
}
