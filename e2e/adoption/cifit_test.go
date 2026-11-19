//go:build e2e

package adoption_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

const blockerCIFit = "It does not fit our CI or OS"

// blocked asserts a scan run failed on the live key and showed only its redacted form.
func blocked(t *testing.T, label string, r gitxtest.Result, key string) {
	t.Helper()
	out := r.Stdout + r.Stderr
	if r.Code == 0 {
		t.Errorf("%s: exit 0, want the live key to block\n%s", label, out)
	}
	if !strings.Contains(out, leakcheck.Redacted(key)) || !strings.Contains(out, "LIVE") {
		t.Errorf("%s: output does not name the live key in redacted form\n%s", label, out)
	}
}

// entryArgs turns a hook framework's fixed command ("tokenhound scan --staged") into
// the binary's arguments, plus the hidden --include-test-keys for generated keys.
func entryArgs(t *testing.T, entry string) []string {
	t.Helper()
	words := strings.Fields(entry)
	if len(words) < 2 || words[0] != "tokenhound" {
		t.Fatalf("entry %q does not run tokenhound", entry)
	}
	return append(words[1:], "--include-test-keys")
}

// stagedLeak is a repository with a clean first commit and a staged live key.
func stagedLeak(e *env, seed uint64) (r *gitxtest.Repo, key, truth string) {
	key = e.key("openai", seed)
	truth = e.truth(truthEntry{key: key, provider: "openai", status: "live", tier: "tier-2"})
	r = e.repo()
	r.Write("app.env", "OPENAI_API_KEY="+key+"\n")
	r.Stage("app.env")
	return r, key, truth
}

// pushInput is the pre-push hook's standard input for pushing HEAD of main as a new
// branch.
func pushInput(r *gitxtest.Repo) string {
	return "refs/heads/main " + r.Git("rev-parse", "HEAD") + " refs/heads/main " + strings.Repeat("0", 40) + "\n"
}

// TestCIFitGitHubAction: the in-repo Action's scan step, run as GitHub runs it on a
// pull request, scans what the pull request adds, sets the outputs, writes SARIF and
// annotations, and its final step fails the job on a live key.
func TestCIFitGitHubAction(t *testing.T) {
	e := row(t, blockerCIFit, "the GitHub Action scans a pull request and fails on a live key")
	bash := e.lookTool("bash")
	e.lookTool("jq")
	key := e.key("openai", 221)
	truth := e.truth(truthEntry{key: key, provider: "openai", status: "live", tier: "tier-2"})
	r := e.repo()
	base := r.Git("rev-parse", "HEAD")
	r.Write("src/client.env", "OPENAI_API_KEY="+key+"\n")
	r.Commit("add client config", "Pat Doe", day0)

	runner := t.TempDir()
	// The verified binary the install step would hand over, as a wrapper that keeps the
	// generated key unsuppressed and answers verification from ground truth.
	wrapper := write(t, runner, "bin/tokenhound",
		"#!/usr/bin/env bash\nexport TOKENHOUND_BENCH_TRUTH='"+filepath.ToSlash(truth)+"'\n"+
			"if [ \"$1\" = scan ]; then exec '"+filepath.ToSlash(benchBin)+"' \"$@\" --include-test-keys; fi\n"+
			"exec '"+filepath.ToSlash(benchBin)+"' \"$@\"\n")
	if err := os.Chmod(wrapper, 0o755); err != nil { //nolint:gosec // an executable test wrapper
		t.Fatal(err)
	}
	event := write(t, runner, "event.json", `{"pull_request":{"number":7,"base":{"sha":"`+base+`","repo":{"full_name":"acme/app"}},"head":{"repo":{"full_name":"acme/app"}}}}`)
	output := write(t, runner, "output.txt", "")
	summary := write(t, runner, "summary.md", "")
	scripts := filepath.ToSlash(filepath.Join(repoRoot, "dist", "github-action", "scripts"))
	vars := e.with("RUNNER_TEMP="+filepath.ToSlash(runner), "GITHUB_OUTPUT="+filepath.ToSlash(output),
		"GITHUB_STEP_SUMMARY="+filepath.ToSlash(summary), "GITHUB_EVENT_PATH="+filepath.ToSlash(event),
		"GITHUB_REPOSITORY=acme/app", "GITHUB_ACTIONS=true",
		"TH_BIN="+filepath.ToSlash(wrapper), "TH_PATH=.", "TH_NEW_ONLY=false")

	res := e.exec("action scan step", r.Dir, vars, "", bash, scripts+"/run.sh")
	if res.Code != 0 {
		t.Fatalf("scan step: exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	outs := map[string]string{}
	for _, l := range strings.Split(string(e.recordFile("action outputs", output)), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			outs[k] = v
		}
	}
	for k, want := range map[string]string{"scan-exit": "1", "live-count": "1", "new-count": "1", "pr": "7", "fork": "false"} {
		if outs[k] != want {
			t.Errorf("output %s=%q, want %q (all outputs %v)", k, outs[k], want, outs)
		}
	}
	if outs["grade"] == "" || outs["grade"] == "A" {
		t.Errorf("output grade=%q, want a failing grade", outs["grade"])
	}
	report := filepath.Join(runner, "tokenhound-report")
	e.recordFile("action sarif", filepath.Join(report, "tokenhound.sarif"))
	e.recordFile("action json", filepath.Join(report, "tokenhound.json"))
	if !strings.Contains(res.Stdout, "::error file=src/client.env,line=1,") {
		t.Errorf("the scan step printed no annotation for the pull request line:\n%s", res.Stdout)
	}

	fin := e.exec("action report step", r.Dir, e.with(
		"RUNNER_TEMP="+filepath.ToSlash(runner), "GITHUB_STEP_SUMMARY="+filepath.ToSlash(summary),
		"GITHUB_REPOSITORY=acme/app", "TH_BIN="+filepath.ToSlash(wrapper),
		"TH_SCAN_EXIT="+outs["scan-exit"], "TH_COMMENT=false", "TH_UPLOAD_SARIF=false"), "", bash, scripts+"/finish.sh")
	if fin.Code != 1 {
		t.Errorf("report step: exit %d, want 1 so the job fails\n%s%s", fin.Code, fin.Stdout, fin.Stderr)
	}
	if s := string(e.recordFile("action summary", summary)); !strings.Contains(s, "1 live key") || !strings.Contains(s, leakcheck.Redacted(key)) {
		t.Errorf("job summary lacks the headline and the redacted key:\n%s", s)
	}
}

// TestCIFitPreCommitFramework: the hooks this repository publishes for the pre-commit
// framework run fixed TokenHound commands that block a staged live key and a pushed
// one, and `hook install` in a framework repository writes nothing and prints the
// config block instead.
func TestCIFitPreCommitFramework(t *testing.T) {
	e := row(t, blockerCIFit, "pre-commit framework hooks block a leak at commit and push")
	var hooks []struct {
		ID       string   `yaml:"id"`
		Entry    string   `yaml:"entry"`
		Stages   []string `yaml:"stages"`
		PassArgs *bool    `yaml:"pass_filenames"`
	}
	if err := yaml.Unmarshal(mustRead(t, filepath.Join(repoRoot, ".pre-commit-hooks.yaml")), &hooks); err != nil {
		t.Fatal(err)
	}
	entries := map[string]string{}
	for _, h := range hooks {
		if h.PassArgs == nil || *h.PassArgs {
			t.Errorf("hook %s passes file names; TokenHound reads git itself", h.ID)
		}
		entries[h.ID] = h.Entry
	}
	if entries["tokenhound"] == "" || entries["tokenhound-pre-push"] == "" {
		t.Fatalf(".pre-commit-hooks.yaml lacks the tokenhound or tokenhound-pre-push hook: %v", entries)
	}

	r, key, truth := stagedLeak(e, 231)
	write(t, r.Dir, ".pre-commit-config.yaml", "repos: []\n")
	res := e.release("install", r.Dir, nil, "hook", "install", "--pre-commit")
	if res.Code != 0 || !strings.Contains(res.Stdout, "id: tokenhound") {
		t.Errorf("hook install in a pre-commit repository: exit %d\n%s", res.Code, res.Stdout)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, ".git", "hooks", "pre-commit")); err == nil {
		t.Error("hook install wrote .git/hooks/pre-commit although the framework owns the hooks")
	}

	blocked(t, "pre-commit stage", e.bench("pre-commit stage", r.Dir, truth, nil, entryArgs(t, entries["tokenhound"])...), key)
	r.Git("reset", "-q")
	r.Remove("app.env")
	if res := e.bench("pre-commit clean", r.Dir, truth, nil, entryArgs(t, entries["tokenhound"])...); res.Code != 0 {
		t.Errorf("a clean commit is blocked: exit %d\n%s", res.Code, res.Stdout)
	}

	// pre-push: the framework passes the pushed range in PRE_COMMIT_FROM_REF/TO_REF.
	from := r.Git("rev-parse", "HEAD")
	r.Write("app.env", "OPENAI_API_KEY="+key+"\n")
	r.Commit("add key", "Test Author", day0)
	to := r.Git("rev-parse", "HEAD")
	blocked(t, "pre-push stage", e.bench("pre-push stage", r.Dir, truth, []string{"PRE_COMMIT_FROM_REF=" + from, "PRE_COMMIT_TO_REF=" + to},
		entryArgs(t, entries["tokenhound-pre-push"])...), key)
}

// TestCIFitHusky: in a Husky repository `hook install` prints the one line to add, and
// that line in .husky/pre-commit blocks a commit of a live key through git itself.
func TestCIFitHusky(t *testing.T) {
	e := row(t, blockerCIFit, "Husky runs the printed line and blocks the commit")
	r, key, truth := stagedLeak(e, 241)
	if err := os.MkdirAll(filepath.Join(r.Dir, ".husky"), 0o755); err != nil {
		t.Fatal(err)
	}
	res := e.release("install", r.Dir, nil, "hook", "install", "--pre-commit")
	lines := strings.Split(strings.TrimSpace(res.Stdout), "\n")
	if res.Code != 0 || len(lines) != 2 || !strings.Contains(lines[0], ".husky/pre-commit") {
		t.Fatalf("hook install in a Husky repository: exit %d\n%s", res.Code, res.Stdout)
	}
	line := lines[1]
	blocked(t, "husky line", e.bench("husky line", r.Dir, truth, nil, entryArgs(t, line)...), key)

	if runtime.GOOS == "windows" {
		return // the git-driven run below needs a POSIX shim on PATH; the line itself ran above
	}
	hook := write(t, r.Dir, ".husky/pre-commit", line+"\n")
	if err := os.Chmod(hook, 0o755); err != nil { //nolint:gosec // a git hook must be executable
		t.Fatal(err)
	}
	r.Git("config", "core.hooksPath", ".husky")
	blocked(t, "git commit through husky", e.gitCommit("git commit through husky", r.Dir, []string{e.pathWith(shimDir(t, benchBin, truth))}, "-m", "add key"), key)
}

// TestCIFitLefthook: in a lefthook repository `hook install` prints the YAML block to
// add, and its commands block a staged live key (pre-commit) and a pushed one
// (pre-push, with git's refs on standard input as use_stdin hands them over).
func TestCIFitLefthook(t *testing.T) {
	e := row(t, blockerCIFit, "lefthook runs the printed commands and blocks the leak")
	r, key, truth := stagedLeak(e, 251)
	write(t, r.Dir, "lefthook.yml", "# lefthook config\n")
	type block map[string]struct {
		Commands map[string]struct {
			Run      string `yaml:"run"`
			UseStdin bool   `yaml:"use_stdin"`
		} `yaml:"commands"`
	}
	snippet := func(flag, hook string) (string, bool) {
		res := e.release("install "+flag, r.Dir, nil, "hook", "install", flag)
		_, yml, ok := strings.Cut(res.Stdout, "lefthook.yml:\n")
		var b block
		if res.Code != 0 || !ok || yaml.Unmarshal([]byte(yml), &b) != nil {
			t.Fatalf("hook install %s in a lefthook repository: exit %d\n%s", flag, res.Code, res.Stdout)
		}
		c := b[hook].Commands["tokenhound"]
		if c.Run == "" {
			t.Fatalf("the %s block has no tokenhound command:\n%s", hook, yml)
		}
		return c.Run, c.UseStdin
	}
	preCommit, _ := snippet("--pre-commit", "pre-commit")
	blocked(t, "lefthook pre-commit", e.bench("lefthook pre-commit", r.Dir, truth, nil, entryArgs(t, preCommit)...), key)

	r.Commit("add key", "Test Author", day0)
	prePush, stdin := snippet("--pre-push", "pre-push")
	if !stdin {
		t.Error("the pre-push block does not set use_stdin, so the scan would see no refs")
	}
	res := e.exec("lefthook pre-push", r.Dir, e.with("TOKENHOUND_BENCH_TRUTH="+truth), pushInput(r), benchBin, entryArgs(t, prePush)...)
	blocked(t, "lefthook pre-push", res, key)
	if _, err := os.Stat(filepath.Join(r.Dir, ".git", "hooks", "pre-commit")); err == nil {
		t.Error("hook install wrote .git/hooks/pre-commit although lefthook owns the hooks")
	}
}
