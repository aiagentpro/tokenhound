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

	"github.com/aiagentpro/agent-leak-benchmark/internal/lock"
	"github.com/aiagentpro/agent-leak-benchmark/internal/normalize"
	"github.com/aiagentpro/agent-leak-benchmark/internal/truth"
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
		"filesystem /work/corpus/tree", "git file:///work/corpus/repo", "--no-verification",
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
