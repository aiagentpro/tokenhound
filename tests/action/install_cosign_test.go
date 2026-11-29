package action_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// ---------------------------------------------------------------- install-cosign.sh

const cosignURL = "https://github.com/sigstore/cosign/releases/download/v3.1.4/cosign-windows-amd64.exe"

var (
	scriptVersionRe = regexp.MustCompile(`(?m)^readonly COSIGN_VERSION='(v[0-9.]+)'$`)
	scriptSHARe     = regexp.MustCompile(`(?m)^readonly COSIGN_SHA256='([0-9a-f]{64})'$`)
)

// runScriptAt runs the bash script at path in the sandbox (run uses scriptsDir).
func (e *actionEnv) runScriptAt(path string) scriptResult {
	e.t.Helper()
	cmd := exec.Command("bash", slash(path))
	cmd.Dir = e.dir
	cmd.Env = e.environ()
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			e.t.Fatalf("%s: %v", path, err)
		}
		code = ee.ExitCode()
	}
	return scriptResult{stdout: out.String(), stderr: errOut.String(), code: code}
}

func TestInstallCosign(t *testing.T) {
	script := filepath.Join(scriptsDir(t), "install-cosign.sh")
	orig := readFile(t, script)
	pinned := scriptSHARe.FindStringSubmatch(orig)
	if pinned == nil {
		t.Fatal("install-cosign.sh has no COSIGN_SHA256 line")
	}

	// The fake cosign is the real tokenhound binary: `version` runs on every OS.
	setup := func(t *testing.T) (*actionEnv, []byte) {
		e := newActionEnv(t, t.TempDir())
		fake, err := os.ReadFile(e.realBin)
		if err != nil {
			t.Fatal(err)
		}
		rel := filepath.Join(e.root, "release")
		writeFile(t, filepath.Join(rel, "cosign-windows-amd64.exe"), string(fake), 0o755)
		e.vars["STUB_RELEASE_DIR"] = slash(rel)
		e.vars["RUNNER_OS"] = "Windows"
		e.vars["RUNNER_ARCH"] = "ARM64"
		e.vars["GITHUB_PATH"] = slash(filepath.Join(e.root, "github_path"))
		return e, fake
	}
	// withPin is a copy of the script pinned to the sha256 of b.
	withPin := func(t *testing.T, e *actionEnv, b []byte) string {
		sum := sha256.Sum256(b)
		p := filepath.Join(e.root, "install-cosign.sh")
		writeFile(t, p, strings.Replace(orig, pinned[1], hex.EncodeToString(sum[:]), 1), 0o755)
		return p
	}
	notInstalled := func(t *testing.T, e *actionEnv, r scriptResult) {
		t.Helper()
		if r.code != 1 || !strings.HasPrefix(r.stderr, "cosign install failed: ") {
			t.Errorf("code=%d stderr=%q, want exit 1 with one failure line", r.code, r.stderr)
		}
		if got := readFile(t, filepath.Join(e.root, "github_path")); got != "" {
			t.Errorf("GITHUB_PATH = %q, want nothing added", got)
		}
		for _, f := range []string{filepath.Join("cosign-bin", "cosign.exe"), "cosign-download.part"} {
			if _, err := os.Stat(filepath.Join(e.runnerTemp, f)); err == nil {
				t.Errorf("%s left in RUNNER_TEMP", f)
			}
		}
	}

	t.Run("pinned sha256 matches: installed, on PATH, version runs", func(t *testing.T) {
		e, fake := setup(t)
		r := e.runScriptAt(withPin(t, e, fake))
		if r.code != 0 {
			t.Fatalf("code=%d stderr=%s", r.code, r.stderr)
		}
		if got := strings.TrimSpace(e.log("curl.args")); got != cosignURL {
			t.Errorf("downloaded %q, want %q", got, cosignURL)
		}
		got, err := os.ReadFile(filepath.Join(e.runnerTemp, "cosign-bin", "cosign.exe"))
		if err != nil || !bytes.Equal(got, fake) {
			t.Errorf("cosign.exe not installed as downloaded (err=%v)", err)
		}
		if !strings.Contains(r.stdout, "tokenhound") {
			t.Errorf("stdout %q does not hold the cosign version output", r.stdout)
		}
		lines := strings.Split(strings.TrimRight(readFile(t, filepath.Join(e.root, "github_path")), "\r\n"), "\n")
		if len(lines) != 1 || filepath.Base(filepath.FromSlash(strings.ReplaceAll(lines[0], `\`, "/"))) != "cosign-bin" {
			t.Errorf("GITHUB_PATH = %q, want one cosign-bin line", lines)
		}
	})

	t.Run("sha256 mismatch fails closed", func(t *testing.T) {
		e, _ := setup(t)
		r := e.runScriptAt(script)
		notInstalled(t, e, r)
		if !strings.Contains(r.stderr, ", not the pinned ") {
			t.Errorf("stderr = %q", r.stderr)
		}
	})

	t.Run("download failure", func(t *testing.T) {
		e, fake := setup(t)
		p := withPin(t, e, fake)
		if err := os.Remove(filepath.Join(e.root, "release", "cosign-windows-amd64.exe")); err != nil {
			t.Fatal(err)
		}
		r := e.runScriptAt(p)
		notInstalled(t, e, r)
		if !strings.Contains(r.stderr, "could not download") {
			t.Errorf("stderr = %q", r.stderr)
		}
	})

	for _, rc := range []struct{ os, arch string }{{"Windows", "X64"}, {"Linux", "ARM64"}, {"macOS", "ARM64"}} {
		t.Run("refuses "+rc.os+" "+rc.arch, func(t *testing.T) {
			e, fake := setup(t)
			e.vars["RUNNER_OS"], e.vars["RUNNER_ARCH"] = rc.os, rc.arch
			r := e.runScriptAt(withPin(t, e, fake))
			notInstalled(t, e, r)
			if e.log("curl.args") != "" {
				t.Error("downloaded on a runner cosign-installer covers")
			}
		})
	}
}

// TestCosignPinsAgree: the cosign version and the cosign-windows-amd64.exe sha256 in
// install-cosign.sh equal the ones post-publish.yml pins, COSIGN_VERSION is the one
// release.yml uses, and action.yml runs cosign-installer everywhere except Windows
// ARM64 and install-cosign.sh only there.
func TestCosignPinsAgree(t *testing.T) {
	root := filepath.Join("..", "..")
	script := readFile(t, filepath.Join(scriptsDir(t), "install-cosign.sh"))
	sv, ss := scriptVersionRe.FindStringSubmatch(script), scriptSHARe.FindStringSubmatch(script)
	if sv == nil || ss == nil {
		t.Fatal("install-cosign.sh: COSIGN_VERSION or COSIGN_SHA256 line missing")
	}
	envValue := func(file, key string) string {
		t.Helper()
		m := regexp.MustCompile(`(?m)^  ` + key + `: (\S+)$`).FindStringSubmatch(readFile(t, filepath.Join(root, ".github", "workflows", file)))
		if m == nil {
			t.Fatalf("%s: no top-level env %s", file, key)
		}
		return m[1]
	}
	if got := envValue("post-publish.yml", "COSIGN_VERSION"); got != sv[1] {
		t.Errorf("post-publish.yml COSIGN_VERSION %s, install-cosign.sh %s", got, sv[1])
	}
	if got := envValue("release.yml", "COSIGN_VERSION"); got != sv[1] {
		t.Errorf("release.yml COSIGN_VERSION %s, install-cosign.sh %s", got, sv[1])
	}
	if got := envValue("post-publish.yml", "COSIGN_WINDOWS_AMD64_SHA256"); got != ss[1] {
		t.Errorf("post-publish.yml COSIGN_WINDOWS_AMD64_SHA256 %s, install-cosign.sh %s", got, ss[1])
	}

	action := readFile(t, filepath.Join(root, "dist", "github-action", "action.yml"))
	for _, want := range []string{
		"      if: runner.os != 'Windows' || runner.arch != 'ARM64'\n      uses: sigstore/cosign-installer@",
		"      if: runner.os == 'Windows' && runner.arch == 'ARM64'\n      shell: bash\n      run: bash \"$GITHUB_ACTION_PATH/scripts/install-cosign.sh\"\n",
	} {
		if !strings.Contains(action, want) {
			t.Errorf("action.yml lacks %q", want)
		}
	}
	if n := strings.Count(action, "sigstore/cosign-installer@"); n != 1 {
		t.Errorf("action.yml uses cosign-installer %d times, want 1", n)
	}
	nightly := readFile(t, filepath.Join(root, ".github", "workflows", "nightly.yml"))
	if !strings.Contains(nightly, "os: [macos-latest, windows-11-arm]") {
		t.Error("nightly.yml action-selftest has no windows-11-arm leg")
	}
}

// TestPostPublishBrewUpdate: the post-publish Homebrew rows update brew before the
// install step, as a user's auto-updating brew does (the v1.0.0 macos-15-intel row
// failed on the image's old brew), with analytics off.
func TestPostPublishBrewUpdate(t *testing.T) {
	wf := readFile(t, filepath.Join("..", "..", ".github", "workflows", "post-publish.yml"))
	update := strings.Index(wf, "- name: Update Homebrew")
	install := strings.Index(wf, "- name: Install exactly the release")
	if update < 0 || install < 0 || update > install {
		t.Fatalf("no Update Homebrew step before the install step (update=%d install=%d)", update, install)
	}
	step := wf[update:]
	step = step[:strings.Index(step[1:], "- name: ")+1]
	for _, want := range []string{"if: ${{ matrix.channel == 'homebrew' }}", `HOMEBREW_NO_ANALYTICS: "1"`, "brew update"} {
		if !strings.Contains(step, want) {
			t.Errorf("Update Homebrew step lacks %q:\n%s", want, step)
		}
	}
	if strings.Contains(step, "HOMEBREW_NO_AUTO_UPDATE") {
		t.Error("Update Homebrew step sets HOMEBREW_NO_AUTO_UPDATE")
	}
}
