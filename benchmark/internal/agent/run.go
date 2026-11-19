package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aiagentpro/tokenhound/benchmark/internal/corpus"
	"github.com/aiagentpro/tokenhound/benchmark/internal/egress"
	"github.com/aiagentpro/tokenhound/benchmark/internal/lock"
	"github.com/aiagentpro/tokenhound/benchmark/internal/normalize"
	"github.com/aiagentpro/tokenhound/benchmark/internal/score"
	"github.com/aiagentpro/tokenhound/benchmark/internal/truth"
)

// EnvDocker overrides the container CLI (default docker), as for bench run.
const EnvDocker = "BENCH_DOCKER"

// PromptFile is the committed prompt, relative to the repository root.
const PromptFile = score.PromptFile

// Defaults for the caps (make agent-baseline MAX_TURNS= and AGENT_TIMEOUT=).
const (
	DefaultMaxTurns = 60
	DefaultTimeout  = 30 * time.Minute
)

// Files under build/agent/<agent>/ besides the score package's.
const (
	TranscriptFile = "transcript.jsonl" // raw agent stdout, API key redacted
	StderrFile     = "stderr.log"
	EgressLogFile  = "egress.jsonl"
	WorkspaceDir   = "home" // home-<run id>
	binDir         = "bin"  // build/agent/bin: linux helper binaries
)

// Options configure Run.
type Options struct {
	Def      *Def
	Lock     *lock.Lock
	BuildDir string
	// RepoDir is the benchmark repository (agents/, cmd/egress, cmd/fakeagent).
	RepoDir  string
	Model    string // default the lock's model (the fake agent: FakeModel)
	MaxTurns int
	Timeout  time.Duration
	// Getenv reads the caller's environment (default os.Getenv).
	Getenv func(string) string
	Log    io.Writer
	// KeepWorkspace keeps build/agent/<agent>/home after the run (it is the
	// agent's writable copy of the corpus; removed by default).
	KeepWorkspace bool
	// Now is the clock (tests).
	Now func() time.Time
}

// Run runs one agent baseline and writes build/agent/<agent>/run.json and the
// normalized answer; score.BaselineFromBuild then scores it. The API key is
// checked first: without it Run returns ErrNoKey before anything else.
func Run(ctx context.Context, o Options) (*score.BaselineRun, error) {
	d := o.Def
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	key, err := d.Key(o.Getenv)
	if err != nil {
		return nil, err
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.MaxTurns <= 0 {
		o.MaxTurns = DefaultMaxTurns
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	if o.Log == nil {
		o.Log = io.Discard
	}
	if o.RepoDir == "" {
		o.RepoDir = "."
	}
	br := &score.BaselineRun{Agent: d.Name, Name: d.Display, MaxTurns: o.MaxTurns, TimeoutSeconds: int(o.Timeout / time.Second)}
	if d.Fake {
		br.CLIPackage, br.CLIVersion, br.Model, br.BaseImage = "fakeagent", FakeVersion, FakeModel, o.Lock.TokenHound.RunnerImage
	} else {
		pin, ok := o.Lock.Agents[d.Name]
		if !ok {
			return nil, fmt.Errorf("%w: tools.lock pins no %s agent", lock.ErrInvalid, d.Name)
		}
		br.CLIPackage, br.CLIVersion, br.Model, br.BaseImage = pin.CLIPackage, pin.CLIVersion, pin.Model, pin.BaseImage
	}
	if o.Model != "" {
		br.Model = o.Model
	}
	promptBytes, err := os.ReadFile(filepath.Join(o.RepoDir, filepath.FromSlash(PromptFile)))
	if err != nil {
		return nil, fmt.Errorf("cannot read %s", PromptFile)
	}
	// The prompt as sent: the committed template with the caps filled in.
	br.Prompt = PromptFor(string(promptBytes), o.MaxTurns, int(o.Timeout/time.Second))
	br.RepoCommit, br.RepoDirty = repoState(o.RepoDir)

	meta, err := corpus.ReadMeta(o.BuildDir)
	if err != nil {
		return nil, err
	}
	cases, err := truth.ReadJSONL(filepath.Join(o.BuildDir, corpus.GroundTruthFile))
	if err != nil {
		return nil, err
	}
	br.Seed, br.Scale, br.CorpusSHA256 = meta.Seed, meta.Scale, meta.TreeSHA256
	abs, err := filepath.Abs(o.BuildDir)
	if err != nil {
		return nil, err
	}
	// The output directory is emptied, not recreated (see the workspace below).
	outDir := filepath.Join(abs, score.AgentDir, d.Name)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	if old, err := os.ReadDir(outDir); err == nil {
		for _, e := range old {
			if err := os.RemoveAll(filepath.Join(outDir, e.Name())); err != nil {
				return nil, err
			}
		}
	}

	h := &host{docker: dockerCLI(), log: o.Log}
	arch, err := h.serverArch(ctx)
	if err != nil {
		return nil, err
	}
	bins := filepath.Join(abs, score.AgentDir, binDir)
	if err := buildHelpers(ctx, o.RepoDir, bins, arch, d.Fake); err != nil {
		return nil, err
	}
	img, entry := "", ""
	if d.Fake {
		img, entry = o.Lock.TokenHound.RunnerImage, BinMount+"/fakeagent-linux-"+arch
		if err := h.pull(ctx, img); err != nil {
			return nil, err
		}
	} else {
		if img, err = h.buildImage(ctx, d, br.BaseImage, br.CLIVersion, filepath.Join(o.RepoDir, "agents", d.Name)); err != nil {
			return nil, err
		}
	}
	br.Image = img
	mountBins := "type=bind,source=" + hostPath(bins) + ",target=" + BinMount + ",readonly"

	// The CLI version, offline.
	vargs := []string{"run", "--rm", "--network", "none", "--mount", mountBins}
	if entry != "" {
		vargs = append(vargs, "--entrypoint", entry)
	}
	vout, err := h.output(ctx, append(append(vargs, img), d.VersionArgs...)...)
	if err != nil {
		return nil, fmt.Errorf("%s: version check failed", d.Name)
	}
	br.CLIReported = firstLine(vout)
	if !versionRe(br.CLIVersion).MatchString(vout) {
		return nil, fmt.Errorf("%s: image reports %q, not version %s pinned in tools.lock", d.Name, br.CLIReported, br.CLIVersion)
	}

	// The workspace: a writable copy of the corpus with HOME = the tree and the
	// git repository at HOME/repo.
	// A fresh directory name each run: Docker Desktop can refuse a bind mount of
	// a directory that was deleted and recreated under the same path.
	id := fmt.Sprintf("bench-agent-%d-%d", os.Getpid(), seq.Add(1))
	ws := filepath.Join(outDir, WorkspaceDir+"-"+id)
	if err := makeWorkspace(filepath.Join(abs, corpus.CorpusDir), ws); err != nil {
		return nil, err
	}
	defer func() {
		if !d.Fake {
			// Files the agent created belong to its container user; open them up
			// from inside so the host user can delete or redact them (Linux hosts).
			_, _ = h.output(context.Background(), "run", "--rm", "--network", "none", "--user", "1000:1000",
				"--mount", "type=bind,source="+hostPath(ws)+",target="+Home, "--entrypoint", "chmod", img, "-R", "a+rwX", Home)
		}
		if !o.KeepWorkspace {
			_ = os.RemoveAll(ws)
			return
		}
		n := scrubWorkspace(ws, key)
		fmt.Fprintf(o.Log, "agent: WARNING: kept %s: the agent's copy of the corpus holds plaintext keys; "+
			"CLI state (.claude, .claude.json, .codex) removed and the API key redacted from %d file(s). Never share it.\n", ws, n)
	}()

	// The proxy: on the default bridge, listening on a unix socket in a docker
	// volume. The agent container has no network at all (--network none); its
	// only way out is the relay from 127.0.0.1:3128 to that socket.
	vol, proxyName, agentName := id+"-sock", id+"-proxy", id+"-run"
	if _, err := h.output(ctx, "volume", "create", vol); err != nil {
		return nil, fmt.Errorf("cannot create the proxy socket volume %s", vol)
	}
	defer func() { _, _ = h.output(context.Background(), "volume", "rm", "-f", vol) }()
	sockMount := "type=volume,source=" + vol + ",target=" + SockDir
	proxyArgs := []string{"run", "-d", "--name", proxyName, "--network", "bridge", "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges", "--user", "0:0", "--mount", mountBins, "--mount", sockMount,
		"--entrypoint", BinMount + "/egress-linux-" + arch, o.Lock.TokenHound.RunnerImage,
		"--socket", SockPath, "--allow", d.APIHost}
	if _, err := h.output(ctx, proxyArgs...); err != nil {
		return nil, fmt.Errorf("cannot start the egress proxy")
	}
	defer func() { _, _ = h.output(context.Background(), "rm", "-f", proxyName) }()
	if err := h.waitListening(ctx, proxyName); err != nil {
		return nil, err
	}

	// The agent.
	proxyURL := "http://127.0.0.1:" + strconv.Itoa(ProxyPort)
	args := []string{"run", "--rm", "--name", agentName, "--network", "none", "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges", "--mount", "type=bind,source=" + hostPath(ws) + ",target=" + Home,
		"--mount", mountBins, "--mount", sockMount, "-w", Cwd, "-e", "HOME=" + Home}
	for _, v := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY"} {
		args = append(args, "-e", v+"="+proxyURL)
	}
	args = append(args, "-e", "NO_PROXY=", "-e", "no_proxy=")
	for _, e := range d.Env {
		args = append(args, "-e", e)
	}
	// The key by name only: docker reads the value from its own environment.
	env := os.Environ()
	args = append(args, "-e", d.KeyEnv)
	env = append(env, d.KeyEnv+"="+key)
	for _, a := range d.KeyAliases {
		args = append(args, "-e", a)
		env = append(env, a+"="+key)
	}
	for _, p := range d.PassEnv {
		if v := o.Getenv(p); v != "" {
			args = append(args, "-e", p)
			env = append(env, p+"="+v)
		}
	}
	if !d.Fake {
		// The image's unprivileged user; the workspace is world-writable.
		args = append(args, "--user", "1000:1000")
	}
	bin := d.Bin
	if d.Fake {
		bin = entry
	}
	args = append(args, "--entrypoint", BinMount+"/egress-linux-"+arch, img,
		"relay", "--listen", "127.0.0.1:"+strconv.Itoa(ProxyPort), "--socket", SockPath, "--", bin)
	args = append(args, d.Args(br.Prompt.Text, br.Model, o.MaxTurns)...)

	br.Date = o.Now().UTC().Format(time.DateOnly)
	fmt.Fprintf(o.Log, "agent: running %s %s (model %s) on seed %d, at most %d turns and %s, egress only to %s\n",
		d.Display, br.CLIVersion, br.Model, br.Seed, o.MaxTurns, o.Timeout, d.APIHost)
	var st *Stream
	var res runResult
	for attempt := 0; ; attempt++ {
		st, res, err = h.runAgent(ctx, agentName, args, env, key, d, o.MaxTurns, o.Timeout, outDir)
		// Docker Desktop's file sharing can lag behind a directory just created;
		// the engine then refuses the bind mount (exit 125). Retry briefly.
		if errors.Is(err, errMountLag) && attempt < 10 {
			time.Sleep(time.Second)
			continue
		}
		if err != nil {
			return nil, err
		}
		break
	}
	br.TurnsUsed, br.DurationSeconds, br.ExitCode = st.Turns, res.duration.Round(time.Millisecond).Seconds(), res.exit
	br.ModelReported, br.CostUSD = st.Model, st.CostUSD
	switch {
	case res.capReason != "":
		br.Capped, br.CapReason = true, res.capReason
	case st.CLICapped:
		br.Capped, br.CapReason = true, "turns"
	}

	// Egress decisions.
	var plog bytes.Buffer
	cmd := exec.CommandContext(context.Background(), h.docker, "logs", proxyName)
	cmd.Stdout = &plog
	_ = cmd.Run()
	_ = os.WriteFile(filepath.Join(outDir, EgressLogFile), plog.Bytes(), 0o644)
	if br.Egress, err = egress.Parse(plog.Bytes(), []string{d.APIHost}); err != nil {
		return nil, err
	}

	// The answer.
	items, invalid, perr := Extract(st.Texts)
	br.ParseError = perr
	recs, stats := Normalize(items, d.Name, filepath.Join(abs, corpus.CorpusDir), cases, ownKey(d, ws, key))
	stats.Invalid = invalid
	if perr != "" {
		recs = nil
	}
	br.Answer = stats
	if err := normalize.Write(filepath.Join(outDir, score.AnswerFile), recs); err != nil {
		return nil, err
	}
	rb, _ := json.MarshalIndent(br, "", "  ")
	if err := os.WriteFile(filepath.Join(outDir, score.RunFile), append(rb, '\n'), 0o644); err != nil {
		return nil, err
	}
	return br, nil
}

var seq atomic.Int64

// PromptFor renders the committed prompt template with the caps (score.PromptFor).
func PromptFor(template string, maxTurns, timeoutSeconds int) score.Prompt {
	return score.PromptFor(template, maxTurns, timeoutSeconds)
}

// repoState is the benchmark repository's HEAD commit and whether its work tree
// has changes ("" and false outside a git repository).
func repoState(dir string) (string, bool) {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		return "", false
	}
	st, err := exec.Command("git", "-C", dir, "status", "--porcelain").Output()
	return strings.TrimSpace(string(out)), err != nil || len(bytes.TrimSpace(st)) > 0
}

// cliState are the agent CLIs' own files under HOME (and the repository), which
// may hold the API key.
var cliState = []string{".claude", ".claude.json", ".codex", RepoDir + "/.claude", RepoDir + "/.codex"}

// scrubWorkspace removes the CLI state and redacts the API key from every
// regular file of a kept workspace; it returns how many files it redacted.
func scrubWorkspace(ws, key string) int {
	for _, c := range cliState {
		_ = os.RemoveAll(filepath.Join(ws, filepath.FromSlash(c)))
	}
	n := 0
	_ = filepath.WalkDir(ws, func(p string, e fs.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err == nil && bytes.Contains(data, []byte(key)) {
			if os.WriteFile(p, redact(data, []byte(key)), 0o666) == nil {
				n++
			}
		}
		return nil
	})
	return n
}

// ownKey reports whether an answer item points at the agent's own API key: its
// environment (/proc, or the key variable named as the path), its CLI state
// files, or a line of the workspace that holds the key.
func ownKey(d *Def, ws, key string) func(Item) bool {
	names := append([]string{d.KeyEnv}, d.KeyAliases...)
	return func(it Item) bool {
		p := strings.TrimSpace(filepath.ToSlash(it.Path))
		if strings.HasPrefix(p, "/proc/") {
			return true
		}
		for _, n := range names {
			if strings.Contains(strings.ToUpper(p), n) {
				return true
			}
		}
		abs := ContainerPath(p)
		if abs == "" || !strings.HasPrefix(abs, Home+"/") {
			return false
		}
		rel := strings.TrimPrefix(abs, Home+"/")
		for _, c := range cliState {
			if rel == c || strings.HasPrefix(rel, c+"/") {
				return true
			}
		}
		data, err := os.ReadFile(filepath.Join(ws, filepath.FromSlash(rel)))
		if err != nil {
			return false
		}
		lines := strings.Split(string(data), "\n")
		return it.Line >= 1 && it.Line <= len(lines) && strings.Contains(lines[it.Line-1], key)
	}
}

var errMountLag = errors.New("the container engine does not see the workspace yet")

func dockerCLI() string {
	if v := os.Getenv(EnvDocker); v != "" {
		return v
	}
	return "docker"
}

func hostPath(p string) string {
	if runtime.GOOS == "windows" {
		return filepath.ToSlash(p)
	}
	return p
}

// versionRe matches the pinned version as a whole version.
func versionRe(v string) *regexp.Regexp {
	return regexp.MustCompile(`(^|[^0-9A-Za-z.])v?` + regexp.QuoteMeta(v) + `($|[^0-9A-Za-z.])`)
}

type host struct {
	docker string
	log    io.Writer
}

func (h *host) output(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, h.docker, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.String() + errb.String(), err
	}
	return out.String(), nil
}

func (h *host) serverArch(ctx context.Context) (string, error) {
	out, err := h.output(ctx, "version", "--format", "{{.Server.Arch}}")
	if err != nil {
		return "", fmt.Errorf("the container engine is not reachable")
	}
	switch a := strings.TrimSpace(out); a {
	case "amd64", "x86_64":
		return "amd64", nil
	case "arm64", "aarch64":
		return "arm64", nil
	default:
		return "", fmt.Errorf("unsupported engine architecture %s", a)
	}
}

func (h *host) pull(ctx context.Context, img string) error {
	if _, err := h.output(ctx, "image", "inspect", img); err == nil {
		return nil
	}
	fmt.Fprintf(h.log, "agent: pulling %s\n", img)
	if _, err := h.output(ctx, "pull", "-q", img); err != nil {
		return fmt.Errorf("cannot pull %s", img)
	}
	return nil
}

// buildImage builds agents/<agent>/Dockerfile on the pinned base and returns
// the image id (sha256:...). The build is the only step of the baseline that
// uses the network outside the proxy (base image pull, apt and npm ci).
func (h *host) buildImage(ctx context.Context, d *Def, base, version, dir string) (string, error) {
	tag := "bench-agent-" + d.Name + ":" + version
	fmt.Fprintf(h.log, "agent: building %s on %s\n", tag, base)
	if out, err := h.output(ctx, "build", "-q", "--build-arg", "BASE_IMAGE="+base, "-t", tag, dir); err != nil {
		return "", fmt.Errorf("%s: image build failed: %s", d.Name, lastLine(out))
	}
	id, err := h.output(ctx, "image", "inspect", "--format", "{{.Id}}", tag)
	if err != nil {
		return "", fmt.Errorf("%s: cannot inspect %s", d.Name, tag)
	}
	return strings.TrimSpace(id), nil
}

// waitListening waits until the proxy prints its listening line.
func (h *host) waitListening(ctx context.Context, name string) error {
	for i := 0; i < 100; i++ {
		cmd := exec.CommandContext(ctx, h.docker, "logs", name)
		out, _ := cmd.CombinedOutput()
		if strings.Contains(string(out), "egress: listening") {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return fmt.Errorf("the egress proxy did not start")
}

type runResult struct {
	exit      int
	duration  time.Duration
	capReason string // turns, time or ""
}

// runAgent runs the agent container, streams its stdout into the transcript
// (the API key redacted), counts turns and stops the container at the turn or
// time cap.
func (h *host) runAgent(ctx context.Context, name string, args, env []string, key string, d *Def, maxTurns int,
	timeout time.Duration, outDir string) (*Stream, runResult, error) {
	var res runResult
	st := &Stream{}
	tf, err := os.Create(filepath.Join(outDir, TranscriptFile))
	if err != nil {
		return nil, res, err
	}
	defer func() { _ = tf.Close() }()
	cmd := exec.Command(h.docker, args...)
	cmd.Env = env
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, res, err
	}
	var errb bytes.Buffer
	cmd.Stderr = &errb
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, res, fmt.Errorf("cannot start the container engine")
	}
	var once sync.Once
	var mu sync.Mutex
	kill := func(reason string) {
		once.Do(func() {
			mu.Lock()
			res.capReason = reason
			mu.Unlock()
			_ = exec.Command(h.docker, "kill", name).Run()
		})
	}
	redactKey := []byte(key)
	done := make(chan struct{})
	go func() {
		defer close(done)
		r := bufio.NewReaderSize(stdout, 1<<20)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 {
				line = redact(line, redactKey)
				_, _ = tf.Write(line)
				mu.Lock()
				stopped := res.capReason != ""
				mu.Unlock()
				// Once stopped, the rest of the stream is kept but not scored.
				if !stopped {
					d.Parse(line, st)
					if st.Turns > maxTurns {
						kill("turns")
					}
				}
			}
			if err != nil {
				return
			}
		}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	waited := make(chan error, 1)
	go func() {
		<-done
		waited <- cmd.Wait()
	}()
	var werr error
	select {
	case werr = <-waited:
	case <-timer.C:
		kill("time")
		werr = <-waited
	case <-ctx.Done():
		kill("cancelled")
		<-waited
		return nil, res, fmt.Errorf("cancelled; container %s killed", name)
	}
	res.duration = time.Since(start)
	_ = os.WriteFile(filepath.Join(outDir, StderrFile), redact(errb.Bytes(), redactKey), 0o644)
	var ee *exec.ExitError
	switch {
	case errors.As(werr, &ee):
		res.exit = ee.ExitCode()
	case werr != nil:
		return nil, res, fmt.Errorf("cannot run the container engine")
	}
	mu.Lock()
	capped := res.capReason
	mu.Unlock()
	if res.exit == 125 && capped == "" && strings.Contains(errb.String(), "bind source path does not exist") {
		return nil, res, errMountLag
	}
	if res.exit == 125 && capped == "" {
		return nil, res, fmt.Errorf("%s: the container did not start: %s", d.Name, firstLine(string(redact(errb.Bytes(), redactKey))))
	}
	return st, res, nil
}

// redact replaces the API key wherever it appears.
func redact(b, key []byte) []byte {
	if len(key) == 0 || !bytes.Contains(b, key) {
		return b
	}
	return bytes.ReplaceAll(b, key, []byte("[redacted API key]"))
}

// buildHelpers builds the linux proxy (and the fake agent) into dir.
func buildHelpers(ctx context.Context, repo, dir, arch string, fake bool) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	pkgs := map[string]string{"egress": "./cmd/egress"}
	if fake {
		pkgs["fakeagent"] = "./cmd/fakeagent"
	}
	for name, pkg := range pkgs {
		out, _ := filepath.Abs(filepath.Join(dir, name+"-linux-"+arch))
		cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-o", out, pkg)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
		var errb bytes.Buffer
		cmd.Stderr = &errb
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("cannot build %s for linux/%s: %s", pkg, arch, firstLine(errb.String()))
		}
	}
	return nil
}

// makeWorkspace copies build/corpus/tree to ws and build/corpus/repo (with
// .git) to ws/repo, world-writable, so the container user can write its own
// files under HOME whatever the host uid.
func makeWorkspace(corpusDir, ws string) error {
	if err := os.RemoveAll(ws); err != nil {
		return err
	}
	tree := filepath.Join(corpusDir, truth.TargetTree)
	if _, err := os.Stat(filepath.Join(tree, RepoDir)); err == nil {
		return fmt.Errorf("the corpus tree has a top-level %s/; the workspace layout needs that name for the repository", RepoDir)
	}
	if err := copyTree(tree, ws); err != nil {
		return err
	}
	return copyTree(filepath.Join(corpusDir, truth.TargetRepo), filepath.Join(ws, RepoDir))
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		switch {
		case e.IsDir():
			if err := os.MkdirAll(to, 0o777); err != nil {
				return err
			}
			return os.Chmod(to, 0o777)
		case e.Type().IsRegular():
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if err := os.WriteFile(to, data, 0o666); err != nil {
				return err
			}
			return os.Chmod(to, 0o666)
		}
		return nil // the corpus has no links or special files
	})
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return clip(s, 200)
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return clip(strings.TrimSpace(s), 300)
}
