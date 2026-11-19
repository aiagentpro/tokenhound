// Package action_test runs the GitHub Action scripts in dist/github-action/scripts as a black
// box: bash and jq are real, and cosign, gh, curl and the tokenhound binary are stubs
// on PATH (the tokenhound stub delegates to a binary built from this module, with
// verification off, so no test touches the network).
package action_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/report"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files under testdata")

const prodIdentity = "https://github.com/aiagentpro/tokenhound/.github/workflows/release.yml@refs/heads/main"

// requireTools skips the test when bash or jq is missing.
func requireTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
}

// scriptsDir is the absolute path of dist/github-action/scripts.
func scriptsDir(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "..", "dist", "github-action", "scripts"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// buildEnv is the environment at package start, before any test points HOME at a
// temporary directory, so the build uses the real module and build caches.
var buildEnv = os.Environ()

var (
	realOnce sync.Once
	realDir  string
	realBin  string
	realErr  error
)

func TestMain(m *testing.M) {
	flag.Parse()
	code := m.Run()
	if realDir != "" {
		_ = os.RemoveAll(realDir)
	}
	os.Exit(code)
}

// realBinary builds cmd/tokenhound once per test binary.
func realBinary(t *testing.T) string {
	t.Helper()
	realOnce.Do(func() {
		dir, err := os.MkdirTemp("", "tokenhound-action-test")
		if err != nil {
			realErr = err
			return
		}
		realDir = dir
		realBin = filepath.Join(dir, "tokenhound-real"+exeSuffix())
		cmd := exec.Command("go", "build", "-o", realBin, "github.com/aiagentpro/tokenhound/cmd/tokenhound")
		cmd.Env = buildEnv
		if out, err := cmd.CombinedOutput(); err != nil {
			realErr = fmt.Errorf("go build: %v\n%s", err, out)
		}
	})
	if realErr != nil {
		t.Fatal(realErr)
	}
	return realBin
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// slash is a path as bash on every OS (Git Bash included) accepts it.
func slash(p string) string { return filepath.ToSlash(p) }

// Stubs. Each logs its arguments under $STUB_LOG.
const (
	stubTokenhound = `#!/usr/bin/env bash
printf '%s\n' "$*" >>"$STUB_LOG/tokenhound.args"
if [ "$1" = scan ]; then
	out=
	prev=
	for a in "$@"; do
		[ "$prev" = -o ] && out="$a"
		prev="$a"
	done
	if [ -n "${STUB_SCAN_JSON:-}" ]; then
		mkdir -p "$out"
		cp "$STUB_SCAN_JSON" "$out/tokenhound.json"
		"$REAL_TOKENHOUND" report --from "$out/tokenhound.json" --format sarif -o "$out/tokenhound.sarif" --quiet --config "$STUB_EMPTY_CONFIG" >/dev/null 2>&1
		exit "${STUB_SCAN_EXIT:-0}"
	fi
	[ -n "${STUB_SCAN_EXIT:-}" ] && exit "$STUB_SCAN_EXIT"
	exec "$REAL_TOKENHOUND" "$@" --include-test-keys --no-verify --deterministic
fi
exec "$REAL_TOKENHOUND" "$@"
`
	stubCosign = `#!/usr/bin/env bash
printf '%s\n' "$*" >>"$STUB_LOG/cosign.args"
id=
prev=
for a in "$@"; do
	[ "$prev" = --certificate-identity ] && id="$a"
	prev="$a"
done
[ -n "${STUB_COSIGN_IDENTITY:-}" ] && [ "$id" != "$STUB_COSIGN_IDENTITY" ] && exit 1
exit "${STUB_COSIGN_EXIT:-0}"
`
	stubCurl = `#!/usr/bin/env bash
out=
url=
prev=
for a in "$@"; do
	[ "$prev" = -o ] && out="$a"
	prev="$a"
	url="$a"
done
printf '%s\n' "$url" >>"$STUB_LOG/curl.args"
src="$STUB_RELEASE_DIR/${url##*/}"
[ -f "$src" ] || exit 22
cp "$src" "$out"
`
	stubGh = `#!/usr/bin/env bash
printf '%s\n' "$*" >>"$STUB_LOG/gh.args"
input=
prev=
for a in "$@"; do
	[ "$prev" = --input ] && input="$a"
	prev="$a"
done
[ -n "$input" ] && cat "$input" >>"$STUB_LOG/gh.payloads"
if [ -n "${STUB_GH_FAIL:-}" ]; then
	printf 'gh: %s\n' "$STUB_GH_FAIL" >&2
	exit 1
fi
case "$*" in
*--paginate*) cat "${STUB_GH_COMMENTS:-/dev/null}" ;;
*) printf '{}\n' ;;
esac
`
)

// actionEnv is one sandbox: stubs on PATH, a runner temp directory and the files
// GitHub hands a step.
type actionEnv struct {
	t                    *testing.T
	root, stubs, logs    string
	runnerTemp           string
	output, summary      string
	event                string
	dir                  string // working directory of the scripts
	vars                 map[string]string
	realBin, emptyConfig string
}

func newActionEnv(t *testing.T, dir string) *actionEnv {
	t.Helper()
	requireTools(t)
	root := t.TempDir()
	e := &actionEnv{
		t: t, root: root,
		stubs:      filepath.Join(root, "stubs"),
		logs:       filepath.Join(root, "logs"),
		runnerTemp: filepath.Join(root, "runner"),
		output:     filepath.Join(root, "github_output"),
		summary:    filepath.Join(root, "step_summary"),
		event:      filepath.Join(root, "event.json"),
		dir:        dir,
		vars:       map[string]string{},
		realBin:    realBinary(t),
	}
	for _, d := range []string{e.stubs, e.logs, e.runnerTemp} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{"tokenhound": stubTokenhound, "cosign": stubCosign, "curl": stubCurl, "gh": stubGh} {
		writeFile(t, filepath.Join(e.stubs, name), body, 0o755)
	}
	e.emptyConfig = filepath.Join(root, "empty.yaml")
	writeFile(t, e.emptyConfig, "", 0o600)
	return e
}

func writeFile(t *testing.T, p, s string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), mode); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

type scriptResult struct {
	stdout, stderr string
	code           int
}

// run runs one script with the sandbox environment plus vars.
func (e *actionEnv) run(script string, args ...string) scriptResult {
	e.t.Helper()
	cmd := exec.Command("bash", append([]string{slash(filepath.Join(scriptsDir(e.t), script))}, args...)...)
	cmd.Dir = e.dir
	cmd.Env = e.environ()
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			e.t.Fatalf("%s: %v", script, err)
		}
		code = ee.ExitCode()
	}
	return scriptResult{stdout: out.String(), stderr: errOut.String(), code: code}
}

// environ is the environment a step sees in the sandbox: the host's, without any
// GitHub, runner, TokenHound or CI variable of the job running the tests, plus the
// sandbox's own (GITHUB_ACTIONS=true among them) and vars.
func (e *actionEnv) environ() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case strings.HasPrefix(k, "GITHUB_"), strings.HasPrefix(k, "RUNNER_"), strings.HasPrefix(k, "TOKENHOUND_"),
			strings.HasPrefix(k, "TH_"), strings.HasPrefix(k, "STUB_"), k == "CI", k == "GH_TOKEN", k == "PATH":
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"PATH="+e.stubs+string(os.PathListSeparator)+os.Getenv("PATH"),
		"STUB_LOG="+slash(e.logs),
		"REAL_TOKENHOUND="+slash(e.realBin),
		"STUB_EMPTY_CONFIG="+slash(e.emptyConfig),
		"RUNNER_TEMP="+slash(e.runnerTemp),
		"GITHUB_OUTPUT="+slash(e.output),
		"GITHUB_STEP_SUMMARY="+slash(e.summary),
		"GITHUB_EVENT_PATH="+slash(e.event),
		"GITHUB_REPOSITORY=o/r",
		"GITHUB_SERVER_URL=https://github.com",
		"GITHUB_ACTIONS=true",
		"TH_BIN="+slash(filepath.Join(e.stubs, "tokenhound")),
	)
	for _, k := range slices.Sorted(func(yield func(string) bool) {
		for k := range e.vars {
			if !yield(k) {
				return
			}
		}
	}) {
		env = append(env, k+"="+e.vars[k])
	}
	return env
}

// outputs parses GITHUB_OUTPUT (the last value of each key wins).
func (e *actionEnv) outputs() map[string]string {
	e.t.Helper()
	out := map[string]string{}
	for line := range strings.Lines(readFile(e.t, e.output)) {
		k, v, ok := strings.Cut(strings.TrimRight(line, "\r\n"), "=")
		if ok {
			out[k] = v
		}
	}
	return out
}

func (e *actionEnv) log(name string) string { return readFile(e.t, filepath.Join(e.logs, name)) }

// writeEvent writes a pull_request event payload.
func (e *actionEnv) writeEvent(base string, pr int, headRepo string) {
	e.t.Helper()
	ev := map[string]any{"pull_request": map[string]any{
		"number": pr,
		"base":   map[string]any{"sha": base, "repo": map[string]any{"full_name": "o/r"}},
		"head":   map[string]any{"repo": map[string]any{"full_name": headRepo}},
	}}
	b, err := json.Marshal(ev)
	if err != nil {
		e.t.Fatal(err)
	}
	writeFile(e.t, e.event, string(b), 0o600)
}

// ---------------------------------------------------------------- install.sh

// release builds the release files for version under dir: an archive holding a fake
// tokenhound that records any execution, checksums.txt and a bundle.
func release(t *testing.T, dir, version, osName string) (archive string) {
	t.Helper()
	exe, ext := "", "tar.gz"
	if osName == "windows" {
		exe, ext = ".exe", "zip"
	}
	archive = "tokenhound_" + version + "_" + osName + "_amd64." + ext
	payload := []byte("#!/usr/bin/env bash\ntouch \"$STUB_LOG/executed\"\n")
	var buf bytes.Buffer
	if ext == "zip" {
		zw := zip.NewWriter(&buf)
		w, err := zw.Create("tokenhound" + exe)
		if err == nil {
			_, err = w.Write(payload)
		}
		if err == nil {
			_, err = zw.Create("LICENSE")
		}
		if err == nil {
			err = zw.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
	} else {
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for name, body := range map[string][]byte{"LICENSE": []byte("license\n"), "tokenhound": payload} {
			if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))}); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write(body); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(dir, archive), buf.String(), 0o644)
	sum := sha256.Sum256(buf.Bytes())
	writeFile(t, filepath.Join(dir, "checksums.txt"),
		strings.Repeat("0", 64)+"  tokenhound_"+version+"_other.tar.gz\n"+hex.EncodeToString(sum[:])+"  "+archive+"\n", 0o644)
	writeFile(t, filepath.Join(dir, "checksums.txt.sigstore.json"), `{"mediaType": "application/vnd.dev.sigstore.bundle+json;version=0.3"}`, 0o644)
	return archive
}

const failPrefix = "TokenHound binary verification failed: "

func TestInstall(t *testing.T) {
	const version = "1.2.3"
	setup := func(t *testing.T, osName string) *actionEnv {
		e := newActionEnv(t, t.TempDir())
		rel := filepath.Join(e.root, "release")
		release(t, rel, version, osName)
		e.vars["STUB_RELEASE_DIR"] = slash(rel)
		e.vars["TH_VERSION"] = "v" + version
		e.vars["RUNNER_OS"] = map[string]string{"linux": "Linux", "windows": "Windows"}[osName]
		e.vars["RUNNER_ARCH"] = "X64"
		e.vars["STUB_COSIGN_IDENTITY"] = prodIdentity
		return e
	}
	notExecuted := func(t *testing.T, e *actionEnv) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(e.logs, "executed")); err == nil {
			t.Error("the downloaded binary was executed")
		}
	}

	// A Windows RUNNER_TEMP (D:\a\_temp) holds backslashes; sha256sum given such a
	// path prefixes the hash with "\" (first GitHub CI run: every Windows install
	// failed the checksum). A POSIX directory name with a backslash reproduces it.
	t.Run("runner temp with a backslash", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("a backslash is the path separator here")
		}
		e := setup(t, "linux")
		temp := filepath.Join(e.root, `run\ner`)
		if err := os.MkdirAll(temp, 0o755); err != nil {
			t.Fatal(err)
		}
		e.vars["RUNNER_TEMP"] = temp
		if r := e.run("install.sh"); r.code != 0 {
			t.Fatalf("code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
		}
		if _, err := os.Stat(filepath.Join(temp, "tokenhound-bin", version, "tokenhound")); err != nil {
			t.Errorf("binary not unpacked: %v", err)
		}
	})

	// Under Git Bash RUNNER_TEMP reads C:/Users/...; GNU tar takes an archive name
	// with a colon before its first slash for host:path (first GitHub CI run: every
	// tar.gz install on the Windows job failed to unpack). The relative directory
	// "C:/runner" gives GNU tar the same name on Linux.
	t.Run("runner temp with a drive colon", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("C: is a drive here; the verified case covers it")
		}
		e := setup(t, "linux")
		if err := os.MkdirAll(filepath.Join(e.dir, "C:", "runner"), 0o755); err != nil {
			t.Fatal(err)
		}
		e.vars["RUNNER_TEMP"] = "C:/runner"
		if r := e.run("install.sh"); r.code != 0 {
			t.Fatalf("code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
		}
		if _, err := os.Stat(filepath.Join(e.dir, "C:", "runner", "tokenhound-bin", version, "tokenhound")); err != nil {
			t.Errorf("binary not unpacked: %v", err)
		}
	})

	t.Run("verified", func(t *testing.T) {
		e := setup(t, "linux")
		r := e.run("install.sh")
		if r.code != 0 || r.stdout != "" || r.stderr != "" {
			t.Fatalf("code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
		}
		bin := e.outputs()["bin"]
		if !strings.HasSuffix(bin, "/tokenhound-bin/"+version+"/tokenhound") {
			t.Errorf("bin = %q", bin)
		}
		if _, err := os.Stat(filepath.Join(e.runnerTemp, "tokenhound-bin", version, "tokenhound")); err != nil {
			t.Errorf("binary not unpacked: %v", err)
		}
		cos := e.log("cosign.args")
		for _, want := range []string{"verify-blob", "--bundle", "checksums.txt.sigstore.json", "--certificate-identity " + prodIdentity,
			"--certificate-oidc-issuer https://token.actions.githubusercontent.com"} {
			if !strings.Contains(cos, want) {
				t.Errorf("cosign args %q lack %q", cos, want)
			}
		}
		urls := e.log("curl.args")
		base := "https://github.com/aiagentpro/tokenhound/releases/download/v" + version + "/"
		want := base + "checksums.txt\n" + base + "checksums.txt.sigstore.json\n" + base + "tokenhound_" + version + "_linux_amd64.tar.gz\n"
		if urls != want {
			t.Errorf("downloads = %q, want %q", urls, want)
		}
		notExecuted(t, e)
	})

	t.Run("windows zip", func(t *testing.T) {
		if _, err := exec.LookPath("unzip"); err != nil && runtime.GOOS != "windows" {
			t.Skip("unzip is not installed")
		}
		e := setup(t, "windows")
		r := e.run("install.sh")
		if r.code != 0 || !strings.HasSuffix(e.outputs()["bin"], "/tokenhound.exe") {
			t.Fatalf("code=%d stderr=%q outputs=%v", r.code, r.stderr, e.outputs())
		}
		notExecuted(t, e)
	})

	for _, tc := range []struct {
		name   string
		mutate func(e *actionEnv)
		reason string
	}{
		{"tampered checksum", func(e *actionEnv) {
			p := filepath.Join(e.root, "release", "checksums.txt")
			lines := strings.SplitAfter(readFile(t, p), "\n")
			lines[1] = strings.Repeat("f", 64) + lines[1][64:]
			writeFile(t, p, strings.Join(lines, ""), 0o644)
		}, "the sha256 of tokenhound_1.2.3_linux_amd64.tar.gz does not match checksums.txt"},
		{"tampered archive", func(e *actionEnv) {
			p := filepath.Join(e.root, "release", "tokenhound_1.2.3_linux_amd64.tar.gz")
			writeFile(t, p, readFile(t, p)+"x", 0o644)
		}, "the sha256 of tokenhound_1.2.3_linux_amd64.tar.gz does not match checksums.txt"},
		{"archive not listed", func(e *actionEnv) {
			writeFile(t, filepath.Join(e.root, "release", "checksums.txt"), strings.Repeat("0", 64)+"  other.tar.gz\n", 0o644)
		}, "tokenhound_1.2.3_linux_amd64.tar.gz is not listed in checksums.txt"},
		{"missing bundle", func(e *actionEnv) {
			if err := os.Remove(filepath.Join(e.root, "release", "checksums.txt.sigstore.json")); err != nil {
				t.Fatal(err)
			}
		}, "could not download checksums.txt.sigstore.json"},
		{"identity mismatch", func(e *actionEnv) {
			e.vars["STUB_COSIGN_IDENTITY"] = "https://github.com/someone/else/.github/workflows/release.yml@refs/heads/main"
		}, "the checksums.txt signature does not match the release workflow identity"},
		{"bad signature", func(e *actionEnv) { e.vars["STUB_COSIGN_EXIT"] = "1" },
			"the checksums.txt signature does not match the release workflow identity"},
		{"bad version", func(e *actionEnv) { e.vars["TH_VERSION"] = "latest" }, "invalid version input"},
		{"unsupported os", func(e *actionEnv) { e.vars["RUNNER_OS"] = "Plan9" }, "unsupported runner OS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t, "linux")
			tc.mutate(e)
			r := e.run("install.sh")
			if r.code != 1 || r.stdout != "" || r.stderr != failPrefix+tc.reason+"\n" {
				t.Errorf("code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
			}
			if _, ok := e.outputs()["bin"]; ok {
				t.Error("bin output set after a failed verification")
			}
			if _, err := os.Stat(filepath.Join(e.runnerTemp, "tokenhound-bin", version, "tokenhound")); err == nil {
				t.Error("binary unpacked after a failed verification")
			}
			notExecuted(t, e)
		})
	}

	t.Run("test-only signer identity", func(t *testing.T) {
		e := setup(t, "linux")
		const id = "https://github.com/aiagentpro/tokenhound/.github/workflows/ci.yml@refs/pull/7/merge"
		e.vars["TH_SIGNER_IDENTITY"] = id
		e.vars["STUB_COSIGN_IDENTITY"] = id
		if r := e.run("install.sh"); r.code != 0 {
			t.Errorf("code=%d stderr=%q", r.code, r.stderr)
		}
	})
}

// ---------------------------------------------------------------- comment.sh

func usd(v float64) *tokenhound.USD { u := tokenhound.USD(v); return &u }
func boolp(v bool) *bool            { return &v }

var repoTarget = tokenhound.Target{Kind: tokenhound.TargetRepo, ID: "o/r", Visibility: tokenhound.VisibilityUnknown}

func fileFinding(id, redacted, path string, line int, status tokenhound.Status, dollars float64, isNew *bool) tokenhound.Finding {
	f := tokenhound.Finding{
		ID: id, Provider: "openai", Detector: "openai.project-key", Confidence: tokenhound.ConfidenceHigh,
		Redacted: redacted, Status: status, NewVsBaseline: isNew,
		Locations: []tokenhound.Location{{Target: repoTarget, Kind: tokenhound.LocationFile, Path: path, Line: line}},
	}
	if status == tokenhound.StatusLive {
		f.DollarsAtRiskPerDay = usd(dollars)
	} else {
		f.PotentialDollarsAtRiskPerDay = usd(dollars)
	}
	return f
}

// fixtureReport is a deterministic Report rendered through the public reporter.
func fixtureReport(t *testing.T, prefix string, fs ...tokenhound.Finding) []byte {
	t.Helper()
	r := &tokenhound.Report{
		Meta: tokenhound.Meta{SchemaVersion: tokenhound.SchemaVersion, ToolVersion: "1.0.0", RegistrySnapshot: "2026.11.13",
			FilesScanned: 3, Verification: tokenhound.VerificationOn, PathPrefix: prefix},
		Targets:   []tokenhound.Target{repoTarget},
		Providers: map[string]tokenhound.ProviderInfo{"openai": {Name: "OpenAI"}},
		Detectors: map[string]tokenhound.DetectorInfo{"openai.project-key": {Provider: "openai", Name: "Project key"}},
		Findings:  fs,
		Grade:     tokenhound.GradeF,
	}
	var b bytes.Buffer
	if err := report.Render(&b, report.FormatJSON, r); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if *updateGolden {
		writeFile(t, p, got, 0o644)
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("missing %s; run go test ./tests/action/ -update", p)
	}
	if got != string(want) {
		t.Errorf("%s mismatch\n got:\n%s\nwant:\n%s", p, got, want)
	}
}

// quietHeadline is the binary's own --quiet headline of a saved Report, taken as
// finish.sh takes it: in the step environment (GITHUB_ACTIONS=true, so the workflow
// commands follow the headline on stdout) and only the first line.
func quietHeadline(t *testing.T, e *actionEnv, jsonPath string) string {
	t.Helper()
	cmd := exec.Command(e.realBin, "report", "--from", jsonPath, "--format", "terminal", "--quiet", "--no-color", "--plain", "--config", e.emptyConfig)
	cmd.Env = e.environ()
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if !asExit(err, &ee) {
			t.Fatal(err)
		}
	}
	head, _, _ := strings.Cut(string(out), "\n")
	return head
}

func asExit(err error, target **exec.ExitError) bool {
	ee, ok := err.(*exec.ExitError)
	if ok {
		*target = ee
	}
	return ok
}

func TestCommentGoldens(t *testing.T) {
	e := newActionEnv(t, t.TempDir())
	newLive := fileFinding("th_00000000000000a1", "sk-pro...a1b2 (51)", "a.env", 3, tokenhound.StatusLive, 310, boolp(true))
	oldLive := fileFinding("th_00000000000000a2", "sk-pro...c3d4 (51)", "b.env", 1, tokenhound.StatusLive, 2880, boolp(false))
	oldDead := fileFinding("th_00000000000000a3", "sk-pro...e5f6 (51)", "c.env", 9, tokenhound.StatusDead, 0, boolp(false))
	newUnver := fileFinding("th_00000000000000a4", "sk-pro...g7h8 (51)", "d|e.env", 2, tokenhound.StatusNotVerified, 95, nil)
	suppressed := fileFinding("th_00000000000000a5", "sk-pro...i9j0 (51)", "e.env", 1, tokenhound.StatusLive, 10, boolp(true))
	suppressed.Suppressed, suppressed.SuppressionReason = true, "ignore_file"

	for _, tc := range []struct {
		name    string
		prefix  string
		changed string
		pr      string
		fs      []tokenhound.Finding
	}{
		{"new-key", "", "", "7", []tokenhound.Finding{newLive, suppressed}},
		{"none-new", "", "", "7", []tokenhound.Finding{oldLive, oldDead}},
		{"config-changed", "sub/dir", "sub/dir/tokenhound.yaml\nsub/dir/.tokenhound-baseline.json\n", "7", []tokenhound.Finding{newLive, newUnver}},
		{"baselined", "", "", "", []tokenhound.Finding{oldLive, newUnver, oldDead}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			js := filepath.Join(e.root, tc.name+".json")
			writeFile(t, js, string(fixtureReport(t, tc.prefix, tc.fs...)), 0o600)
			changed := filepath.Join(e.root, tc.name+".changed")
			writeFile(t, changed, tc.changed, 0o600)
			head := quietHeadline(t, e, js)
			r := e.run("comment.sh", "render", "--report", slash(js), "--headline", head, "--changed", slash(changed),
				"--server", "https://github.com", "--repo", "o/r", "--pr", tc.pr)
			if r.code != 0 || r.stderr != "" {
				t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
			}
			golden(t, "comment-"+tc.name+".md.golden", r.stdout)
			lines := strings.Split(r.stdout, "\n")
			if lines[0] != "<!-- tokenhound-action:summary -->" || lines[3] != head {
				t.Errorf("marker or headline line wrong: %q / %q, want %q", lines[0], lines[3], head)
			}
			assertASCII(t, r.stdout)
		})
	}
}

func assertASCII(t *testing.T, s string) {
	t.Helper()
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 0x80 || (c < 0x20 && c != '\n') {
			t.Fatalf("non-ASCII byte %#x at %d", c, i)
		}
	}
}

// ---------------------------------------------------------------- run.sh + finish.sh

// testKey is a generated test key (AD-16) for a detector or provider id.
func testKey(t *testing.T, id string, seed uint64) string {
	t.Helper()
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	k, err := keygen.Key(reg, id, seed)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// prRepo is a repository whose base commit has a strict tokenhound.yaml and an empty
// baseline, and whose head commit adds a key, loosens the config and baselines the
// key. It returns the repo, the base sha and the key.
func prRepo(t *testing.T) (*gitxtest.Repo, string) {
	t.Helper()
	repo := gitxtest.New(t)
	repo.Write("tokenhound.yaml", "version: 1\nfail_on:\n  status: [live, not-verified]\n")
	repo.Write(".tokenhound-baseline.json", `{"schema_version": 1, "tool_version": "1", "registry_snapshot": "s", "findings": []}`+"\n")
	repo.Write("README.md", "hello\n")
	repo.Git("add", "-A")
	repo.Git("commit", "-q", "-m", "base")
	base := repo.Git("rev-parse", "HEAD")

	key := testKey(t, "openai", 61)
	repo.Write("app.env", "# app\nOPENAI_API_KEY="+key+"\n")
	// The head baseline lists the new key, as a PR trying to silence it would.
	scan := exec.Command(realBinary(t), "scan", repo.Dir, "--include-test-keys", "--no-verify", "--format", "json", "--config", filepath.Join(repo.Dir, "tokenhound.yaml"))
	out, _ := scan.Output()
	var rep tokenhound.Report
	if err := json.Unmarshal(out, &rep); err != nil || len(rep.Findings) != 1 {
		t.Fatalf("head scan: %v findings=%d", err, len(rep.Findings))
	}
	f := rep.Findings[0]
	bl, _ := json.Marshal(map[string]any{"schema_version": 1, "tool_version": "1", "registry_snapshot": "s",
		"findings": []any{map[string]string{"id": f.ID, "provider": f.Provider, "detector": f.Detector, "redacted": f.Redacted}}})
	repo.Write(".tokenhound-baseline.json", string(bl)+"\n")
	repo.Write("tokenhound.yaml", "version: 1\n")
	repo.Git("add", "-A")
	repo.Git("commit", "-q", "-m", "head")
	return repo, base
}

func TestRunAndFinishPullRequest(t *testing.T) {
	repo, base := prRepo(t)
	e := newActionEnv(t, repo.Dir)
	e.writeEvent(base, 7, "o/r")
	e.vars["TH_NEW_ONLY"] = "true"

	r := e.run("run.sh")
	if r.code != 0 {
		t.Fatalf("run.sh code=%d stderr=%q", r.code, r.stderr)
	}
	out := e.outputs()
	want := map[string]string{"scan-exit": "1", "new-count": "1", "live-count": "0", "dollars-at-risk-per-day": "0.00",
		"pr": "7", "fork": "false", "report-dir": slash(filepath.Join(e.runnerTemp, "tokenhound-report"))}
	for k, v := range want {
		if out[k] != v {
			t.Errorf("output %s = %q, want %q", k, out[k], v)
		}
	}
	if out["grade"] == "" {
		t.Error("no grade output")
	}
	// The scan got the base-ref files, never the head-ref ones.
	args := e.log("tokenhound.args")
	state := slash(filepath.Join(e.runnerTemp, "tokenhound-action"))
	for _, w := range []string{"scan . --since " + base + " --format sarif,json -o ", "--project-config " + state + "/tokenhound.yaml",
		"--ignore-file " + state + "/ignore", "--baseline " + state + "/baseline.json", "--new-only"} {
		if !strings.Contains(args, w) {
			t.Errorf("binary args %q lack %q", args, w)
		}
	}
	if got := readFile(t, filepath.Join(e.runnerTemp, "tokenhound-action", "tokenhound.yaml")); !strings.Contains(got, "not-verified") {
		t.Errorf("base config = %q", got)
	}
	if !strings.Contains(r.stdout, "::warning file=app.env,line=2,col=16,title=Unverified OpenAI key") {
		t.Errorf("annotations = %q", r.stdout)
	}

	// Comment: created on the first run.
	e.vars["TH_SCAN_EXIT"] = out["scan-exit"]
	e.vars["STUB_GH_COMMENTS"] = slash(filepath.Join(e.root, "comments.json"))
	writeFile(t, filepath.Join(e.root, "comments.json"), `[{"id": 5, "body": "hello"}]`, 0o600)
	f := e.run("finish.sh")
	if f.code != 1 {
		t.Fatalf("finish.sh code=%d stdout=%q stderr=%q", f.code, f.stdout, f.stderr)
	}
	gh := e.log("gh.args")
	if !strings.Contains(gh, "api --paginate repos/o/r/issues/7/comments?per_page=100") || !strings.Contains(gh, "api -X POST repos/o/r/issues/7/comments --input") ||
		strings.Contains(gh, "PATCH") {
		t.Errorf("gh calls = %q", gh)
	}
	var payload struct{ Body string }
	if err := json.Unmarshal([]byte(e.log("gh.payloads")), &payload); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"<!-- tokenhound-action:summary -->\n### 1 new AI key, none live.\n",
		"tokenhound.yaml changed in this PR; the base branch version was used.",
		".tokenhound-baseline.json changed in this PR; the base branch version was used.",
		"| Unverified | OpenAI | `sk-pro...", "`app.env:2`", "pr%3A7"} {
		if !strings.Contains(payload.Body, w) {
			t.Errorf("comment lacks %q:\n%s", w, payload.Body)
		}
	}
	if readFile(t, e.summary) != "" {
		t.Error("step summary written although the comment was posted")
	}

	// Second run: the marker comment is PATCHed, no new one is created.
	if err := os.Remove(filepath.Join(e.logs, "gh.args")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(e.root, "comments.json"),
		`[{"id": 5, "body": "hello"}]`+"\n"+`[{"id": 42, "body": "<!-- tokenhound-action:summary -->\nold"}]`, 0o600)
	f = e.run("finish.sh")
	gh = e.log("gh.args")
	if f.code != 1 || !strings.Contains(gh, "api -X PATCH repos/o/r/issues/comments/42 --input") || strings.Contains(gh, "POST") {
		t.Errorf("second run: code=%d gh=%q", f.code, gh)
	}

	// The head-ref files alone would have passed: the result comes from the base ref.
	head := exec.Command(e.realBin, "scan", repo.Dir, "--include-test-keys", "--no-verify", "--new-only", "--format", "json")
	head.Dir = repo.Dir
	if err := head.Run(); err != nil {
		t.Errorf("head-ref scan failed (%v); the test no longer shows the base-ref result differs", err)
	}
}

func TestFinishFallbacks(t *testing.T) {
	repo, base := prRepo(t)
	for _, tc := range []struct {
		name     string
		headRepo string
		vars     map[string]string
		warning  string
		ghCalls  bool
	}{
		{"fork", "fork/r", nil, "pull-requests: write or security-events: write", false},
		{"no permission", "o/r", map[string]string{"STUB_GH_FAIL": "HTTP 403: Resource not accessible by integration"}, "grant the job pull-requests: write", true},
		{"api error", "o/r", map[string]string{"STUB_GH_FAIL": "HTTP 502"}, "GitHub API error", true},
		{"comment off", "o/r", map[string]string{"TH_COMMENT": "false"}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newActionEnv(t, repo.Dir)
			e.writeEvent(base, 7, tc.headRepo)
			if r := e.run("run.sh"); r.code != 0 {
				t.Fatalf("run.sh code=%d stderr=%q", r.code, r.stderr)
			}
			e.vars["TH_SCAN_EXIT"] = e.outputs()["scan-exit"]
			for k, v := range tc.vars {
				e.vars[k] = v
			}
			f := e.run("finish.sh")
			if f.code != 1 {
				t.Errorf("code=%d, want the scan's 1", f.code)
			}
			if sum := readFile(t, e.summary); !strings.HasPrefix(sum, "<!-- tokenhound-action:summary -->\n") {
				t.Errorf("step summary = %q", sum)
			}
			warnings := strings.Count(f.stdout, "::warning")
			if tc.warning == "" && warnings != 0 || tc.warning != "" && (warnings != 1 || !strings.Contains(f.stdout, tc.warning)) {
				t.Errorf("stdout = %q", f.stdout)
			}
			if got := e.log("gh.args") != ""; got != tc.ghCalls {
				t.Errorf("gh called = %v, want %v", got, tc.ghCalls)
			}
			if strings.Contains(f.stdout+f.stderr, "Resource not accessible") {
				t.Error("gh error text reached the log")
			}
		})
	}
	t.Run("sarif upload failed", func(t *testing.T) {
		e := newActionEnv(t, repo.Dir)
		e.writeEvent(base, 7, "o/r")
		e.run("run.sh")
		e.vars["TH_SCAN_EXIT"] = e.outputs()["scan-exit"]
		e.vars["TH_SARIF_OUTCOME"] = "failure"
		f := e.run("finish.sh")
		if f.code != 1 || strings.Count(f.stdout, "::warning") != 1 || !strings.Contains(f.stdout, "security-events: write") {
			t.Errorf("code=%d stdout=%q", f.code, f.stdout)
		}
	})
}

// stubCRLFJq stands in for a native jq.exe, which ends its output lines with CRLF
// unless -b comes first (first GitHub CI run: the Windows job summary had CRLF).
const stubCRLFJq = `#!/usr/bin/env bash
set -o pipefail
if [ "${1:-}" = -b ]; then
	exec "$STUB_REAL_JQ" "$@"
fi
"$STUB_REAL_JQ" "$@" | sed 's/$/\r/'
`

// TestScriptsWriteLF: with a jq that writes CRLF unless told -b, the step outputs,
// the job summary and the comment payload still end their lines with LF only.
func TestScriptsWriteLF(t *testing.T) {
	repo, base := prRepo(t)
	realJq, err := exec.LookPath("jq")
	if err != nil {
		t.Skip("jq is not installed")
	}
	for _, comment := range []string{"false", "true"} {
		t.Run("comment "+comment, func(t *testing.T) {
			e := newActionEnv(t, repo.Dir)
			writeFile(t, filepath.Join(e.stubs, "jq"), stubCRLFJq, 0o755)
			e.vars["STUB_REAL_JQ"] = slash(realJq)
			e.writeEvent(base, 7, "o/r")
			if r := e.run("run.sh"); r.code != 0 {
				t.Fatalf("run.sh code=%d stderr=%q", r.code, r.stderr)
			}
			e.vars["TH_SCAN_EXIT"] = e.outputs()["scan-exit"]
			e.vars["TH_COMMENT"] = comment
			if f := e.run("finish.sh"); f.code != 1 {
				t.Fatalf("finish.sh code=%d stdout=%q stderr=%q", f.code, f.stdout, f.stderr)
			}
			files := map[string]string{"step outputs": readFile(t, e.output), "job summary": readFile(t, e.summary), "comment payload": e.log("gh.payloads")}
			if comment == "false" && files["job summary"] == "" || comment == "true" && files["comment payload"] == "" {
				t.Fatalf("nothing written: %q", files)
			}
			for name, s := range files {
				if strings.Contains(s, "\r") {
					t.Errorf("%s holds a CR: %q", name, s)
				}
			}
		})
	}
}

func TestCouldNotRun(t *testing.T) {
	repo, base := prRepo(t)
	for _, tc := range []struct {
		name, json, code, path string
	}{
		{"no report", "", "run_failed", ""},
		{"warning code", `{"warnings": [{"code": "git_not_found", "location": "-"}]}`, "git_not_found", ""},
		{"path not found", "", "path_not_found", "no/such/dir"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newActionEnv(t, repo.Dir)
			e.writeEvent(base, 7, "o/r")
			e.vars["STUB_SCAN_EXIT"] = "2"
			if tc.path != "" {
				e.vars["TH_PATH"] = tc.path
			}
			if tc.json != "" {
				p := filepath.Join(e.root, "partial.json")
				writeFile(t, p, tc.json, 0o600)
				e.vars["STUB_SCAN_JSON"] = slash(p)
			}
			r := e.run("run.sh")
			if r.code != 0 || e.outputs()["scan-exit"] != "2" {
				t.Fatalf("run.sh code=%d outputs=%v stderr=%q", r.code, e.outputs(), r.stderr)
			}
			e.vars["TH_SCAN_EXIT"] = "2"
			f := e.run("finish.sh")
			if f.code != 2 || f.stdout != "TokenHound could not run: "+tc.code+"\n" {
				t.Errorf("code=%d stdout=%q stderr=%q", f.code, f.stdout, f.stderr)
			}
			if e.log("gh.args") != "" {
				t.Error("gh called after a failed run")
			}
		})
	}
}

// TestRunOutputsAndCap: outputs come from the JSON Report; annotations are capped at 10
// per level with one summary notice; a subdirectory scan annotates repository paths.
func TestRunOutputsAndCap(t *testing.T) {
	repo, base := prRepo(t)
	var fs []tokenhound.Finding
	fs = append(fs, fileFinding("th_00000000000000b0", "sk-pro...a1b2 (51)", "a.env", 3, tokenhound.StatusLive, 310.5, boolp(true)))
	for i := 1; i < 25; i++ {
		fs = append(fs, fileFinding(fmt.Sprintf("th_00000000000000%02x", 0xb0+i), "sk-pro...zzzz (51)", fmt.Sprintf("f%02d.env", i), 1,
			tokenhound.StatusLive, 1000, boolp(false)))
	}
	e := newActionEnv(t, repo.Dir)
	e.writeEvent(base, 7, "o/r")
	p := filepath.Join(e.root, "big.json")
	writeFile(t, p, string(fixtureReport(t, "sub/dir", fs...)), 0o600)
	e.vars["STUB_SCAN_JSON"] = slash(p)
	e.vars["STUB_SCAN_EXIT"] = "1"
	r := e.run("run.sh")
	if r.code != 0 {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	out := e.outputs()
	if out["live-count"] != "25" || out["new-count"] != "1" || out["dollars-at-risk-per-day"] != "24310.50" || out["grade"] != "F" || out["scan-exit"] != "1" {
		t.Errorf("outputs = %v", out)
	}
	if n := strings.Count(r.stdout, "::error "); n != 10 {
		t.Errorf("%d error annotations, want 10:\n%s", n, r.stdout)
	}
	if !strings.Contains(r.stdout, "::error file=sub/dir/a.env,line=3,") ||
		!strings.Contains(r.stdout, "::notice title=TokenHound::15 more annotations not shown (GitHub shows 10 per level per step); see tokenhound.sarif or the code scanning results.\n") {
		t.Errorf("annotations:\n%s", r.stdout)
	}
	sarif := readFile(t, filepath.Join(e.runnerTemp, "tokenhound-report", "tokenhound.sarif"))
	if !strings.Contains(sarif, `"uri": "sub/dir/a.env"`) {
		t.Error("SARIF lacks the repository path")
	}
}

// TestRunPushAndConfigStandIns: without a pull request the checked out commit is the
// base; files the base lacks get stand-ins (empty config and ignore file, no
// baseline); a configured ignore_file and baseline are read from the base too.
func TestRunPushAndConfigStandIns(t *testing.T) {
	repo := gitxtest.New(t)
	repo.Write("README.md", "hi\n")
	repo.Git("add", "-A")
	repo.Git("commit", "-q", "-m", "one")
	e := newActionEnv(t, repo.Dir)
	writeFile(t, e.event, `{"before": "0000000000000000000000000000000000000000"}`, 0o600)
	if r := e.run("run.sh"); r.code != 0 || e.outputs()["scan-exit"] != "0" || e.outputs()["pr"] != "" {
		t.Fatalf("code=%d outputs=%v stderr=%q", r.code, e.outputs(), r.stderr)
	}
	state := filepath.Join(e.runnerTemp, "tokenhound-action")
	if readFile(t, filepath.Join(state, "tokenhound.yaml")) != "" || readFile(t, filepath.Join(state, "ignore")) != "" {
		t.Error("stand-ins are not empty")
	}
	if _, err := os.Stat(filepath.Join(state, "baseline.json")); err == nil {
		t.Error("a baseline stand-in file exists")
	}
	if !strings.Contains(e.log("tokenhound.args"), "--since "+repo.Git("rev-parse", "HEAD")) {
		t.Errorf("args = %q", e.log("tokenhound.args"))
	}

	// A rejected path value: one warning naming the key, the default file is used.
	repo.Write("tokenhound.yaml", "version: 1\nignore_file: ../outside.ignore\n")
	repo.Write(".tokenhound-ignore", "path:docs/**\n")
	repo.Git("add", "-A")
	repo.Git("commit", "-q", "-m", "rejected")
	r := e.run("run.sh")
	if r.code != 0 || strings.Count(r.stdout, "::warning") != 1 ||
		!strings.Contains(r.stdout, "::warning title=TokenHound::ignore_file in the base tokenhound.yaml is not a relative path inside the scan root; the default file was used.") {
		t.Errorf("rejected ignore_file: code=%d stdout=%q", r.code, r.stdout)
	}
	if got := readFile(t, filepath.Join(state, "ignore")); got != "path:docs/**\n" {
		t.Errorf("default ignore = %q", got)
	}

	repo.Write("tokenhound.yaml", "version: 1\nignore_file: \"ci/th.ignore\"  # quoted\nbaseline: ci/b.json\n")
	repo.Write("ci/th.ignore", "path:vendor/**\n")
	repo.Write("ci/b.json", `{"schema_version": 1, "tool_version": "1", "registry_snapshot": "s", "findings": []}`+"\n")
	repo.Git("add", "-A")
	repo.Git("commit", "-q", "-m", "two")
	if r := e.run("run.sh"); r.code != 0 || e.outputs()["scan-exit"] != "0" {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	if got := readFile(t, filepath.Join(state, "ignore")); got != "path:vendor/**\n" {
		t.Errorf("ignore = %q", got)
	}
	if got := readFile(t, filepath.Join(state, "baseline.json")); !strings.Contains(got, `"findings": []`) {
		t.Errorf("baseline = %q", got)
	}
}

// TestRunPushUnreachableBase: a push whose before commit cannot be fetched (a force
// push) scans from the checked out commit with one warning.
func TestRunPushUnreachableBase(t *testing.T) {
	repo := gitxtest.New(t)
	repo.Write("README.md", "hi\n")
	repo.Git("add", "-A")
	repo.Git("commit", "-q", "-m", "one")
	e := newActionEnv(t, repo.Dir)
	writeFile(t, e.event, `{"before": "1234567890abcdef1234567890abcdef12345678"}`, 0o600)
	r := e.run("run.sh")
	if r.code != 0 || e.outputs()["scan-exit"] != "0" {
		t.Fatalf("code=%d outputs=%v stderr=%q", r.code, e.outputs(), r.stderr)
	}
	if strings.Count(r.stdout, "::warning") != 1 || !strings.Contains(r.stdout, "push base commit cannot be fetched") {
		t.Errorf("stdout = %q", r.stdout)
	}
	if !strings.Contains(e.log("tokenhound.args"), "--since "+repo.Git("rev-parse", "HEAD")) {
		t.Errorf("args = %q", e.log("tokenhound.args"))
	}
	// A pull request base that cannot be fetched still fails.
	e2 := newActionEnv(t, repo.Dir)
	e2.writeEvent("1234567890abcdef1234567890abcdef12345678", 7, "o/r")
	if r := e2.run("run.sh"); r.code != 0 || e2.outputs()["scan-exit"] != "2" ||
		readFile(t, filepath.Join(e2.runnerTemp, "tokenhound-action", "error-code")) != "invalid_ref\n" {
		t.Errorf("pr base: code=%d outputs=%v", r.code, e2.outputs())
	}
}

// TestActionPins: every remote uses: in action.yml is pinned to a full commit SHA with
// the tag in a comment. The self-test job in ci.yml is covered by tools/workflowcheck.
func TestActionPins(t *testing.T) {
	for _, f := range []string{"action.yml"} {
		data := readFile(t, filepath.Join("..", "..", "dist", "github-action", f))
		if data == "" {
			t.Fatalf("%s is empty or missing", f)
		}
		n := 0
		for line := range strings.Lines(data) {
			_, ref, ok := strings.Cut(line, "uses: ")
			if !ok || strings.HasPrefix(strings.TrimSpace(ref), "./") {
				continue
			}
			n++
			at := strings.Index(ref, "@")
			sha, comment, _ := strings.Cut(ref[at+1:], " # v")
			if at < 0 || len(strings.TrimSpace(sha)) != 40 || strings.Trim(strings.TrimSpace(sha), "0123456789abcdef") != "" || comment == "" {
				t.Errorf("%s: unpinned %q", f, strings.TrimSpace(line))
			}
		}
		if n == 0 {
			t.Errorf("%s: no remote uses found", f)
		}
	}
}

// TestSelfTestInRepoWorkflows: the Action is used by path from this repository, so its
// self-test runs from .github/workflows/ci.yml with uses: ./dist/github-action, there is
// no nested workflow under dist/github-action/.github, and no workflow refers to the old
// separate Action repository (oldActionRepo).
// oldActionRepo is the separate Action repository that was never created; it is spelled
// in two parts so a grep for it finds only CHANGELOG history.
const oldActionRepo = "aiagentpro/tokenhound" + "-action"

func TestSelfTestInRepoWorkflows(t *testing.T) {
	if _, err := os.Stat(filepath.Join("..", "..", "dist", "github-action", ".github")); !os.IsNotExist(err) {
		t.Errorf("dist/github-action/.github exists (err=%v); the self-test belongs in .github/workflows", err)
	}
	dir := filepath.Join("..", "..", ".github", "workflows")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	selftest := 0
	for _, e := range entries {
		data := readFile(t, filepath.Join(dir, e.Name()))
		if strings.Contains(data, oldActionRepo) {
			t.Errorf("%s refers to the old %s repository", e.Name(), oldActionRepo)
		}
		if e.Name() == "ci.yml" {
			for line := range strings.Lines(data) {
				if strings.TrimSpace(line) == "uses: ./dist/github-action" {
					selftest++
				}
			}
		}
	}
	// One run with the self-test identity and one with the production identity.
	if selftest != 2 {
		t.Errorf("ci.yml runs uses: ./dist/github-action %d times, want 2", selftest)
	}
}
