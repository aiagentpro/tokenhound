package run

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/benchmark/internal/lock"
	"github.com/aiagentpro/tokenhound/benchmark/internal/normalize"
	"github.com/aiagentpro/tokenhound/benchmark/internal/truth"
	"github.com/aiagentpro/tokenhound/benchmark/internal/tuned"
)

// fakeDocker writes a docker stand-in that logs its arguments and prints a
// canned answer chosen by FAKE_EXIT and FAKE_OUT.
func fakeDocker(t *testing.T) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stand-in")
	}
	dir := t.TempDir()
	logf := filepath.Join(dir, "args.log")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "` + logf + `"
case "$*" in
  *"version --format json"*) printf '{"version":"x+benchmark","commit":"%s"}' "${FAKE_COMMIT:-c0ffee}"; exit 0;;
  *version*) echo "v8.30.1"; echo "trufflehog 3.99.9" >&2;;
esac
case "$1" in kill) exit 0;; esac
[ -n "$FAKE_SLEEP" ] && sleep "$FAKE_SLEEP"
[ -n "$FAKE_OUT" ] && printf '%s' "$FAKE_OUT"
echo "tool log line" >&2
exit ${FAKE_EXIT:-0}
`
	bin := filepath.Join(dir, "docker")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, logf
}

func runner(t *testing.T, docker string) *Runner {
	t.Helper()
	l, err := lock.Load(filepath.Join("..", "..", "tools.lock"))
	if err != nil {
		t.Fatal(err)
	}
	return &Runner{Lock: l, Docker: docker, Log: io.Discard, Work: t.TempDir(), Bin: "bin/tb", Truth: "bench-truth.json", Commit: "c0ffee"}
}

func TestEveryToolRunsOffline(t *testing.T) {
	docker, logf := fakeDocker(t)
	r := runner(t, docker)
	out := t.TempDir()
	for _, target := range []string{truth.TargetTree, truth.TargetRepo} {
		for _, tool := range lock.Tools {
			if err := r.Tool(context.Background(), tool, target, "corpus/"+target, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	data, _ := os.ReadFile(logf)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 6 { // tokenhound, gitleaks, trufflehog, for two targets
		t.Fatalf("%d container runs:\n%s", len(lines), data)
	}
	if !strings.Contains(lines[0], "run --name bench-") {
		t.Errorf("container run without a name: %s", lines[0])
	}
	for _, l := range lines {
		if !strings.Contains(l, "--network none") || !strings.Contains(l, ",target=/work,readonly") {
			t.Errorf("run without --network none or a read-only mount: %s", l)
		}
		if !strings.Contains(l, "@sha256:") {
			t.Errorf("image not pinned by digest: %s", l)
		}
	}
	all := string(data)
	for _, want := range []string{
		"--history", "TOKENHOUND_BENCH_TRUTH=/work/bench-truth.json", "--entrypoint /work/bin/tb",
		"dir /work/corpus/tree", "git /work/corpus/repo", "--redact",
		"filesystem /work/corpus/tree", "git file:///work/corpus/repo", "--no-verification", "--allow-verification-overlap",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("no run used %q", want)
		}
	}
	if strings.Contains(all, "--include-test-keys") || strings.Contains(all, "--results=") {
		t.Error("the marker-free corpus needs neither --include-test-keys nor a filtered TruffleHog run")
	}
	for _, f := range []string{normalize.RawFile("x", truth.TargetTree), normalize.RawFile("x", truth.TargetRepo)} {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Errorf("raw output %s not written", f)
		}
	}
}

func TestToolFailureNamesTool(t *testing.T) {
	docker, _ := fakeDocker(t)
	r := runner(t, docker)
	t.Setenv("FAKE_EXIT", "2")
	err := r.Tool(context.Background(), lock.Gitleaks, truth.TargetTree, "corpus/tree", t.TempDir())
	var te *ToolError
	if !errors.As(err, &te) || te.Tool != lock.Gitleaks || !strings.Contains(err.Error(), "gitleaks (tree): exited 2") {
		t.Fatalf("err = %v", err)
	}
	// TokenHound exits 1 when it finds live keys: not a failure.
	t.Setenv("FAKE_EXIT", "1")
	if err := r.Tool(context.Background(), lock.TokenHound, truth.TargetTree, "corpus/tree", t.TempDir()); err != nil {
		t.Fatalf("tokenhound exit 1: %v", err)
	}
}

func TestVersionsMustMatchLock(t *testing.T) {
	docker, _ := fakeDocker(t)
	r := runner(t, docker)
	v, err := r.Versions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v[lock.Gitleaks].Reported == "" || v[lock.TruffleHog].Pinned != "3.99.9" {
		t.Errorf("versions %+v", v)
	}
	// Whole-version match: v8.30 is not v8.30.1, and 0.1 is not 3.99.9's suffix.
	for _, pin := range []string{"v9.9.9", "v8.30", "v0.30.1"} {
		r.Lock.Gitleaks.Version = pin
		if _, err := r.Versions(context.Background()); err == nil || !strings.Contains(err.Error(), "pinned in tools.lock") {
			t.Fatalf("pin %s: %v", pin, err)
		}
	}
	r.Lock.Gitleaks.Version = "v8.30.1"
	t.Setenv("FAKE_COMMIT", "deadbeef")
	if _, err := r.Versions(context.Background()); err == nil || !strings.Contains(err.Error(), "binary reports commit deadbeef") {
		t.Fatalf("tokenhound commit mismatch: %v", err)
	}
}

// TestTimeoutKillsTheContainer: a run past its timeout is killed by name.
func TestTimeoutKillsTheContainer(t *testing.T) {
	docker, logf := fakeDocker(t)
	r := runner(t, docker)
	r.Timeout = 300 * time.Millisecond
	t.Setenv("FAKE_SLEEP", "2")
	err := r.Tool(context.Background(), lock.Gitleaks, truth.TargetTree, "corpus/tree", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v", err)
	}
	data, _ := os.ReadFile(logf)
	if !strings.Contains(string(data), "kill bench-gitleaks-") {
		t.Fatalf("container not killed:\n%s", data)
	}
}

// TestTunedRunsAppendTheCommittedConfig: the tuned variant runs the default
// invocation plus the committed tuned arguments, with configs read from the
// build mount; a tuned run without a loaded config fails naming the tool.
func TestTunedRunsAppendTheCommittedConfig(t *testing.T) {
	docker, logf := fakeDocker(t)
	r := runner(t, docker)
	cfgs, err := tuned.LoadAll(filepath.Join("..", "..", tuned.Dir))
	if err != nil {
		t.Fatal(err)
	}
	r.Tuned = cfgs
	out := t.TempDir()
	for _, tool := range lock.Competitors {
		if err := r.ToolRun(context.Background(), lock.RunID{Tool: tool, Variant: lock.Tuned}, truth.TargetTree, "corpus/tree", out); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(logf)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("runs:\n%s", data)
	}
	if !strings.Contains(lines[0], "--redact --config=/work/configs/gitleaks-tuned.toml --max-decode-depth=10") {
		t.Errorf("gitleaks tuned run: %s", lines[0])
	}
	if !strings.Contains(lines[1], "--no-verification --allow-verification-overlap --no-update --no-color --results=verified,unknown,unverified,filtered_unverified") {
		t.Errorf("trufflehog tuned run: %s", lines[1])
	}
	for _, l := range lines {
		if !strings.Contains(l, "--network none") {
			t.Errorf("tuned run with network: %s", l)
		}
	}
	r.Tuned = nil
	err = r.ToolRun(context.Background(), lock.RunID{Tool: lock.TruffleHog, Variant: lock.Tuned}, truth.TargetTree, "corpus/tree", out)
	var te *ToolError
	if !errors.As(err, &te) || te.Tool != lock.TruffleHog || !strings.Contains(err.Error(), "no tuned config") {
		t.Fatalf("err = %v", err)
	}
	if err := r.ToolRun(context.Background(), lock.RunID{Tool: lock.TokenHound, Variant: lock.Tuned}, truth.TargetTree, "corpus/tree", out); err == nil {
		t.Fatal("tokenhound tuned run accepted")
	}
}

func TestRunFailsWithoutTunedConfig(t *testing.T) {
	cfg := t.TempDir()
	_ = os.WriteFile(filepath.Join(cfg, tuned.ArgsFile(lock.TruffleHog)), []byte("--max-decode-depth=10\n"), 0o644)
	err := Run(context.Background(), Options{BuildDir: t.TempDir(), ConfigDir: cfg, Log: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "gitleaks: tuned config") {
		t.Fatalf("err = %v", err)
	}
}

// TestGitReadsTheCorpusRepoOfAnyOwner: on Linux runners the bind-mounted corpus
// keeps the host uid, so git in the container refuses it unless safe.directory is
// set. TokenHound passes only GIT_CONFIG_GLOBAL to git, so every run gets a global
// config file under the build directory that marks every directory safe (the first
// GitHub CI run failed with "not a git repository: /work/corpus/repo").
func TestGitReadsTheCorpusRepoOfAnyOwner(t *testing.T) {
	docker, logf := fakeDocker(t)
	r := runner(t, docker)
	out := t.TempDir()
	for _, tool := range lock.Tools {
		if err := r.Tool(context.Background(), tool, truth.TargetRepo, "corpus/"+truth.TargetRepo, out); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(logf)
	for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if !strings.Contains(l, "-e GIT_CONFIG_GLOBAL=/work/"+GitconfigFile) {
			t.Errorf("run without GIT_CONFIG_GLOBAL: %s", l)
		}
	}
	cfg, err := os.ReadFile(filepath.Join(r.Work, GitconfigFile))
	if err != nil || string(cfg) != "[safe]\n\tdirectory = *\n" {
		t.Fatalf("%s = %q, %v", GitconfigFile, cfg, err)
	}
}
