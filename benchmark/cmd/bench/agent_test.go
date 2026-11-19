package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/benchmark/internal/publish"
)

// recorder is a docker stand-in that records every call.
func recorder(t *testing.T) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stand-in")
	}
	dir := t.TempDir()
	logf := filepath.Join(dir, "calls.log")
	bin := filepath.Join(dir, "docker")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> \""+logf+"\"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, logf
}

// TestAgentBaselineNeedsTheKey: without the agent's API key the command exits 2
// naming the variable, before any container engine call.
func TestAgentBaselineNeedsTheKey(t *testing.T) {
	docker, logf := recorder(t)
	t.Setenv("BENCH_DOCKER", docker)
	for agent, env := range map[string]string{"claude-code": "ANTHROPIC_API_KEY", "codex": "OPENAI_API_KEY"} {
		t.Setenv(env, "")
		got, out := code(t, "agent-baseline", "--agent", agent, "--build", t.TempDir())
		if got != 2 || !strings.Contains(out, env+" is not set") {
			t.Errorf("%s: exit %d: %s", agent, got, out)
		}
	}
	if _, err := os.Stat(logf); err == nil {
		t.Fatal("the container engine was called without a key")
	}
	if got, out := code(t, "agent-baseline", "--agent", "cursor"); got != 2 || !strings.Contains(out, "unknown agent") {
		t.Errorf("unknown agent: exit %d: %s", got, out)
	}
	if got, _ := code(t, "agent-baseline"); got != 2 {
		t.Errorf("no --agent: exit %d", got)
	}
	t.Setenv("ANTHROPIC_API_KEY", "set-for-the-preflight-only")
	if got, out := code(t, "agent-baseline", "--agent", "claude-code", "--preflight"); got != 0 || strings.Contains(out, "set-for-the-preflight-only") {
		t.Errorf("preflight: exit %d: %s", got, out)
	}
	if got, out := code(t, "publish-baseline", "--agent", "fake", "--build", t.TempDir(), "--repo", t.TempDir()); got != 2 {
		t.Errorf("publish the fake agent: exit %d: %s", got, out)
	}
}

// TestMakeAgentBaselineExitsTwoWithoutKey runs the make target itself.
func TestMakeAgentBaselineExitsTwoWithoutKey(t *testing.T) {
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("no make")
	}
	docker, logf := recorder(t)
	cmd := exec.Command("make", "-s", "agent-baseline", "AGENT=claude-code")
	cmd.Dir = filepath.Join("..", "..")
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "ANTHROPIC_API_KEY=") {
			env = append(env, e)
		}
	}
	cmd.Env = append(env, "BENCH_DOCKER="+docker)
	out, err := cmd.CombinedOutput()
	ee, ok := err.(*exec.ExitError)
	if !ok || ee.ExitCode() != 2 || !strings.Contains(string(out), "ANTHROPIC_API_KEY is not set") {
		t.Fatalf("make agent-baseline: %v\n%s", err, out)
	}
	if _, err := os.Stat(logf); err == nil {
		t.Fatal("make agent-baseline called the container engine without a key")
	}
}

// TestCompareSaysBaselinesAreSkipped: make reproduce says the baselines are not
// rerun.
func TestCompareSaysBaselinesAreSkipped(t *testing.T) {
	build, res := t.TempDir(), t.TempDir()
	same := `{"schema_version":2,"seed":1,"scale":"full","corpus_sha256":"aa","results":{}}`
	_ = os.MkdirAll(filepath.Join(res, "2026-11-18"), 0o755)
	_ = os.WriteFile(filepath.Join(res, "2026-11-18", "summary.json"), []byte(same), 0o644)
	_ = os.WriteFile(filepath.Join(build, "summary.json"), []byte(same), 0o644)
	if got, out := code(t, "compare", "--build", build, "--results", res); got != 0 || !strings.Contains(out, publish.ReproduceSkipsBaselines) {
		t.Fatalf("exit %d: %s", got, out)
	}
}

// TestNoProviderKeyInCI: CI runs the baseline pipeline with the fake agent only;
// no workflow of the tokenhound repository (the benchmark's CI jobs live there)
// names a model provider's API key or secret.
func TestNoProviderKeyInCI(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("..", "..", "..", ".github", "workflows", "*.yml"))
	if len(files) == 0 {
		t.Fatal("no workflows")
	}
	for _, f := range files {
		data, _ := os.ReadFile(f)
		for _, bad := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "CODEX_API_KEY"} {
			if strings.Contains(string(data), bad) {
				t.Errorf("%s names %s", filepath.Base(f), bad)
			}
		}
	}
}
