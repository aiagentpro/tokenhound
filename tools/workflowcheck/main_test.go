package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/goccy/go-yaml/parser"
)

const sha = "3d3c42e5aac5ba805825da76410c181273ba90b1"

const goodWorkflow = `name: ok
on: [push]
permissions:
  contents: read
jobs:
  build:
    runs-on: ubuntu-latest
    permissions:
      contents: write
      id-token: write
    steps:
      - uses: actions/checkout@` + sha + ` # v7.0.1
      - uses: ./.github/actions/local
      - uses: docker://alpine@sha256:` + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" + `
      - run: echo hi
  reuse:
    uses: org/repo/.github/workflows/x.yml@` + sha + `
`

func TestCheck(t *testing.T) {
	cases := []struct {
		name string
		yml  string
		want []string // substrings of each expected problem, in order
	}{
		{"pass", goodWorkflow, nil},
		{"unpinned step", strings.Replace(goodWorkflow, "actions/checkout@"+sha, "foo/bar@v1", 1),
			[]string{"w.yml:12: job \"build\": foo/bar@v1 is not pinned to a full 40-hex commit SHA"}},
		{"short sha", strings.Replace(goodWorkflow, "actions/checkout@"+sha, "foo/bar@3d3c42e", 1),
			[]string{"w.yml:12: job \"build\": foo/bar@3d3c42e is not pinned"}},
		{"unpinned reusable workflow", strings.Replace(goodWorkflow, "x.yml@"+sha, "x.yml@main", 1),
			[]string{"w.yml:17: job \"reuse\": org/repo/.github/workflows/x.yml@main is not pinned"}},
		{"docker by tag", strings.Replace(goodWorkflow, "docker://alpine@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "docker://alpine:3", 1),
			[]string{"w.yml:14: job \"build\": docker://alpine:3 is not pinned by @sha256: digest"}},
		{"broad top-level write", strings.Replace(goodWorkflow, "permissions:\n  contents: read\n", "permissions:\n  contents: write\n", 1),
			[]string{"w.yml:4: top-level permissions must be exactly contents: read"}},
		{"extra top-level scope", strings.Replace(goodWorkflow, "permissions:\n  contents: read\n", "permissions:\n  contents: read\n  id-token: write\n", 1),
			[]string{"top-level permissions must be exactly contents: read"}},
		{"top-level write-all", strings.Replace(goodWorkflow, "permissions:\n  contents: read\n", "permissions: write-all\n", 1),
			[]string{"w.yml:3: top-level permissions must be exactly contents: read"}},
		{"top-level empty", strings.Replace(goodWorkflow, "permissions:\n  contents: read\n", "permissions: {}\n", 1),
			[]string{"top-level permissions must be exactly contents: read"}},
		{"top-level missing", strings.Replace(goodWorkflow, "permissions:\n  contents: read\n", "", 1),
			[]string{"top-level permissions missing"}},
		{"job write-all", strings.Replace(goodWorkflow, "    permissions:\n      contents: write\n      id-token: write\n", "    permissions: write-all\n", 1),
			[]string{"w.yml:8: job \"build\": permissions write-all is too broad"}},
		{"flow style top-level", strings.Replace(goodWorkflow, "permissions:\n  contents: read\n", "permissions: {contents: read}\n", 1), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probs, err := check("w.yml", []byte(tc.yml))
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			if len(probs) != len(tc.want) {
				t.Fatalf("got %d problems %v, want %d", len(probs), probs, len(tc.want))
			}
			for i, w := range tc.want {
				if !strings.Contains(probs[i].String(), w) {
					t.Errorf("problem %d = %q, want it to contain %q", i, probs[i].String(), w)
				}
			}
		})
	}
}

func TestCheckNPMToken(t *testing.T) {
	withToken := strings.Replace(goodWorkflow, "      - run: echo hi\n",
		"      - run: npm publish\n        env:\n          TOKEN: ${{ secrets.NPM_TOKEN }}\n", 1)
	withBootstrap := strings.Replace(goodWorkflow, "      - run: echo hi\n",
		"      # NPM_BOOTSTRAP_TOKEN is only for npm-bootstrap.yml\n      - run: echo hi\n", 1)
	cases := []struct {
		name, file, yml string
		want            []string
	}{
		{"release.yml with NPM_TOKEN", ".github/workflows/release.yml", withToken,
			[]string{".github/workflows/release.yml:17: NPM_TOKEN is referenced; npm publishes with OIDC trusted publishing and only npm-bootstrap.yml may use a token"}},
		{"other workflow with NPM_TOKEN", "ci.yml", withToken, []string{"ci.yml:17: NPM_TOKEN is referenced"}},
		{"bootstrap token in a comment", "release.yml", withBootstrap, []string{"release.yml:15: NPM_BOOTSTRAP_TOKEN is referenced"}},
		{"npm-bootstrap.yml may use a token", ".github/workflows/npm-bootstrap.yml", withToken, nil},
		{"no token", "release.yml", goodWorkflow, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probs, err := check(tc.file, []byte(tc.yml))
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			if len(probs) != len(tc.want) {
				t.Fatalf("got %d problems %v, want %d", len(probs), probs, len(tc.want))
			}
			for i, w := range tc.want {
				if !strings.Contains(probs[i].String(), w) {
					t.Errorf("problem %d = %q, want it to contain %q", i, probs[i].String(), w)
				}
			}
		})
	}
}

func TestCheckNPMAuth(t *testing.T) {
	const nodeSHA = "949feb2413d6458794dcd2491c4babbbce0c15c1"
	step := func(body string) string {
		return strings.Replace(goodWorkflow, "      - run: echo hi\n", body, 1)
	}
	cases := []struct {
		name, file, yml string
		want            []string
	}{
		{"NODE_AUTH_TOKEN", "release.yml",
			step("      - run: npm publish\n        env:\n          NODE_AUTH_TOKEN: ${{ github.token }}\n"),
			[]string{"release.yml:17: NODE_AUTH_TOKEN is referenced"}},
		{"setup-node registry-url", "release.yml",
			step("      - uses: actions/setup-node@" + nodeSHA + "\n        with:\n          registry-url: https://registry.npmjs.org\n"),
			[]string{"release.yml:17: job \"build\": setup-node registry-url writes a token .npmrc"}},
		{"bootstrap may use registry-url and NODE_AUTH_TOKEN", "npm-bootstrap.yml",
			step("      - uses: actions/setup-node@" + nodeSHA + "\n        with:\n          registry-url: https://registry.npmjs.org\n      - run: npm publish\n        env:\n          NODE_AUTH_TOKEN: x\n"),
			nil},
		{"near miss: setup-node without registry-url", "release.yml",
			step("      - uses: actions/setup-node@" + nodeSHA + "\n        with:\n          node-version: 22\n"), nil},
		{"near miss: registry-url on another action", "release.yml",
			step("      - uses: actions/setup-python@" + nodeSHA + "\n        with:\n          registry-url: https://example.test\n"), nil},
		{"near miss: NODE_AUTH without TOKEN", "release.yml",
			step("      - run: echo hi\n        env:\n          NODE_AUTH: x\n"), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probs, err := check(tc.file, []byte(tc.yml))
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			if len(probs) != len(tc.want) {
				t.Fatalf("got %d problems %v, want %d", len(probs), probs, len(tc.want))
			}
			for i, w := range tc.want {
				if !strings.Contains(probs[i].String(), w) {
					t.Errorf("problem %d = %q, want it to contain %q", i, probs[i].String(), w)
				}
			}
		})
	}
}

// TestRunNPMTokenFixture proves the command fails on a release.yml fixture that
// references NPM_TOKEN.
func TestRunNPMTokenFixture(t *testing.T) {
	dir := t.TempDir()
	release := filepath.Join(dir, "release.yml")
	write(t, release, goodWorkflow+"env:\n  NODE_AUTH_TOKEN: ${{ secrets.NPM_TOKEN }}\n")
	var out, errOut bytes.Buffer
	if code := run([]string{release}, &out, &errOut); code != 1 {
		t.Fatalf("run(release.yml with NPM_TOKEN) = %d, want 1; out=%q", code, out.String())
	}
	if !strings.Contains(out.String(), "release.yml:19: NODE_AUTH_TOKEN is referenced") || !strings.Contains(out.String(), "release.yml:19: NPM_TOKEN is referenced") {
		t.Errorf("output %q does not name the NPM_TOKEN line", out.String())
	}
}

func TestCheckPyPIToken(t *testing.T) {
	const pypiSHA = "7245906fb61fa33a13554f9d5fb856fe61758086"
	step := func(body string) string {
		return strings.Replace(goodWorkflow, "      - run: echo hi\n", body, 1)
	}
	publish := "      - uses: pypa/gh-action-pypi-publish@" + pypiSHA + "\n        with:\n"
	cases := []struct {
		name, file, yml string
		want            []string
	}{
		{"PYPI_API_TOKEN as password", "release.yml",
			step(publish + "          password: ${{ secrets.PYPI_API_TOKEN }}\n"),
			[]string{
				"release.yml:17: PYPI_API_TOKEN is referenced; PyPI publishes with OIDC trusted publishing and no token",
				"release.yml:17: job \"build\": pypa/gh-action-pypi-publish has a password",
			}},
		{"PYPI_TOKEN in env", "ci.yml",
			step("      - run: twine upload dist/*\n        env:\n          TWINE_PASSWORD: ${{ secrets.PYPI_TOKEN }}\n"),
			[]string{"ci.yml:17: PYPI_TOKEN is referenced", "ci.yml:17: env key TWINE_PASSWORD sets a PyPI upload password"}},
		{"TEST_PYPI_API_TOKEN in a comment", "release.yml",
			step("      # TEST_PYPI_API_TOKEN\n      - run: echo hi\n"),
			[]string{"release.yml:15: PYPI_API_TOKEN is referenced"}},
		{"password from another secret", "release.yml",
			step(publish + "          password: ${{ secrets.UPLOAD }}\n"),
			[]string{"release.yml:17: job \"build\": pypa/gh-action-pypi-publish has a password"}},
		{"npm-bootstrap.yml gets no PyPI exemption", "npm-bootstrap.yml",
			step("      - run: echo ${{ secrets.PYPI_API_TOKEN }}\n"),
			[]string{"npm-bootstrap.yml:15: PYPI_API_TOKEN is referenced"}},
		{"lower-case pypi_api_token", "release.yml",
			step("      - run: echo ${{ secrets.pypi_api_token }}\n"),
			[]string{"release.yml:15: pypi_api_token is referenced"}},
		{"mixed-case action ref with password", "release.yml",
			step("      - uses: PyPA/gh-action-pypi-publish@" + pypiSHA + "\n        with:\n          password: ${{ secrets.UPLOAD }}\n"),
			[]string{"release.yml:17: job \"build\": pypa/gh-action-pypi-publish has a password"}},
		{"TWINE_PASSWORD step env", "ci.yml",
			step("      - run: twine upload dist/*\n        env:\n          TWINE_PASSWORD: ${{ secrets.UPLOAD }}\n"),
			[]string{"ci.yml:17: env key TWINE_PASSWORD sets a PyPI upload password"}},
		{"INPUT_PASSWORD workflow env", "release.yml",
			goodWorkflow + "env:\n  INPUT_PASSWORD: x\n",
			[]string{"release.yml:19: env key INPUT_PASSWORD sets a PyPI upload password"}},
		{"near miss: TWINE_PASSWORD_FILE and TWINE_USERNAME", "release.yml",
			step("      - run: echo hi\n        env:\n          TWINE_USERNAME: __token__\n          TWINE_PASSWORD_FILE: x\n"), nil},
		{"near miss: OIDC publish", "release.yml",
			step(publish + "          packages-dir: bin/pypi/\n          skip-existing: true\n"), nil},
		{"near miss: password on another action", "release.yml",
			step("      - uses: docker/login-action@" + pypiSHA + "\n        with:\n          password: x\n"), nil},
		{"near miss: PYPI without TOKEN", "release.yml",
			step("      - run: echo hi\n        env:\n          PYPI_URL: x\n"), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probs, err := check(tc.file, []byte(tc.yml))
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			if len(probs) != len(tc.want) {
				t.Fatalf("got %d problems %v, want %d", len(probs), probs, len(tc.want))
			}
			for i, w := range tc.want {
				if !strings.Contains(probs[i].String(), w) {
					t.Errorf("problem %d = %q, want it to contain %q", i, probs[i].String(), w)
				}
			}
		})
	}
}

// TestRunPyPITokenFixture proves the command fails on a release.yml fixture that
// passes a stored PyPI token to the publish action.
func TestRunPyPITokenFixture(t *testing.T) {
	dir := t.TempDir()
	release := filepath.Join(dir, "release.yml")
	write(t, release, strings.Replace(goodWorkflow, "      - run: echo hi\n",
		"      - uses: pypa/gh-action-pypi-publish@7245906fb61fa33a13554f9d5fb856fe61758086\n        with:\n          password: ${{ secrets.PYPI_API_TOKEN }}\n", 1))
	var out, errOut bytes.Buffer
	if code := run([]string{release}, &out, &errOut); code != 1 {
		t.Fatalf("run(release.yml with PYPI_API_TOKEN) = %d, want 1; out=%q", code, out.String())
	}
	for _, want := range []string{"release.yml:17: PYPI_API_TOKEN is referenced", "release.yml:17: job \"build\": pypa/gh-action-pypi-publish has a password"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output %q does not contain %q", out.String(), want)
		}
	}
}

func TestCheckTapTokens(t *testing.T) {
	tap := goodWorkflow + `  tap-publish:
    runs-on: ubuntu-latest
    permissions:
      contents: read
    steps:
      - run: git push
        env:
          TOKEN: ${{ secrets.HOMEBREW_TAP_TOKEN }}
      - run: git push
        env:
          TOKEN: ${{ secrets.SCOOP_BUCKET_TOKEN }}
`
	afterTap := tap + `  later:
    runs-on: ubuntu-latest
    steps:
      - run: echo ${{ secrets.SCOOP_BUCKET_TOKEN }}
`
	inBuild := strings.Replace(goodWorkflow, "      - run: echo hi\n",
		"      - run: echo ${{ secrets.HOMEBREW_TAP_TOKEN }}\n", 1)
	// Story 4.28: each push step gets its repo's deploy key and the fallback token.
	tapDK := strings.Replace(strings.Replace(tap,
		"          TOKEN: ${{ secrets.HOMEBREW_TAP_TOKEN }}\n",
		"          DEPLOY_KEY: ${{ secrets.HOMEBREW_TAP_DEPLOY_KEY }}\n          TOKEN: ${{ secrets.HOMEBREW_TAP_TOKEN }}\n", 1),
		"          TOKEN: ${{ secrets.SCOOP_BUCKET_TOKEN }}\n",
		"          DEPLOY_KEY: ${{ secrets.SCOOP_BUCKET_DEPLOY_KEY }}\n          TOKEN: ${{ secrets.SCOOP_BUCKET_TOKEN }}\n", 1)
	keyInBuild := strings.Replace(goodWorkflow, "      - run: echo hi\n",
		"      - run: echo ${{ secrets.HOMEBREW_TAP_DEPLOY_KEY }}\n", 1)
	cases := []struct {
		name, file, yml string
		want            []string
	}{
		{"tap-publish in release.yml", ".github/workflows/release.yml", tap, nil},
		{"deploy keys and tokens in tap-publish", ".github/workflows/release.yml", tapDK, nil},
		{"deploy key in another job of release.yml", "release.yml", keyInBuild,
			[]string{"release.yml:15: HOMEBREW_TAP_DEPLOY_KEY is referenced outside the tap-publish job of release.yml"}},
		{"deploy keys in another workflow", "ci.yml", tapDK,
			[]string{"ci.yml:25: HOMEBREW_TAP_DEPLOY_KEY is referenced", "ci.yml:26: HOMEBREW_TAP_TOKEN is referenced",
				"ci.yml:29: SCOOP_BUCKET_DEPLOY_KEY is referenced", "ci.yml:30: SCOOP_BUCKET_TOKEN is referenced"}},
		{"deploy key in top-level env after a final tap-publish job", "release.yml",
			tapDK + "env:\n  K: ${{ secrets.scoop_bucket_deploy_key }}\n",
			[]string{"release.yml:32: scoop_bucket_deploy_key is referenced outside the tap-publish job"}},
		{"near miss: DEPLOY_KEY of another repo", "ci.yml",
			strings.Replace(goodWorkflow, "      - run: echo hi\n", "      - run: echo ${{ secrets.DOCS_DEPLOY_KEY }}\n", 1), nil},
		{"token in another job of release.yml", "release.yml", inBuild,
			[]string{"release.yml:15: HOMEBREW_TAP_TOKEN is referenced outside the tap-publish job of release.yml"}},
		{"token in a job after tap-publish", "release.yml", afterTap,
			[]string{"release.yml:32: SCOOP_BUCKET_TOKEN is referenced outside the tap-publish job"}},
		{"tap-publish in another workflow", "ci.yml", tap,
			[]string{"ci.yml:25: HOMEBREW_TAP_TOKEN is referenced", "ci.yml:28: SCOOP_BUCKET_TOKEN is referenced"}},
		{"top-level env", "release.yml", goodWorkflow + "env:\n  T: ${{ secrets.homebrew_tap_token }}\n",
			[]string{"release.yml:19: homebrew_tap_token is referenced outside"}},
		{"tap-publish with id-token", "release.yml",
			strings.Replace(tap, "    permissions:\n      contents: read\n    steps:\n      - run: git push",
				"    permissions:\n      contents: read\n      id-token: write\n    steps:\n      - run: git push", 1),
			[]string{"release.yml:21: job \"tap-publish\": holds the tap and bucket credentials and must not ask for id-token"}},
		{"top-level env after a final tap-publish job", "release.yml",
			tap + "env:\n  T: ${{ secrets.SCOOP_BUCKET_TOKEN }}\n",
			[]string{"release.yml:30: SCOOP_BUCKET_TOKEN is referenced outside the tap-publish job"}},
		{"comment at column 0 inside tap-publish stays inside", "release.yml",
			strings.Replace(tap, "      - run: git push\n        env:\n          TOKEN: ${{ secrets.SCOOP",
				"# note\n      - run: git push\n        env:\n          TOKEN: ${{ secrets.SCOOP", 1), nil},
		{"toJSON(secrets)", "ci.yml",
			strings.Replace(goodWorkflow, "      - run: echo hi\n", "      - run: echo '${{ toJSON(secrets) }}'\n", 1),
			[]string{"ci.yml:15: toJSON(secrets) passes every secret"}},
		{"toJSON(secrets) inside tap-publish", "release.yml",
			strings.Replace(tap, "          TOKEN: ${{ secrets.HOMEBREW_TAP_TOKEN }}", "          ALL: ${{ toJson( secrets ) }}", 1),
			[]string{"release.yml:25: toJson( secrets ) passes every secret"}},
		{"secrets: inherit", "release.yml",
			goodWorkflow + "  call:\n    uses: org/repo/.github/workflows/x.yml@" + sha + "\n    secrets: inherit\n",
			[]string{"release.yml:20: secrets: inherit passes every secret"}},
		{"near miss: HOMEBREW_TAP without TOKEN", "ci.yml",
			strings.Replace(goodWorkflow, "      - run: echo hi\n", "      - run: echo $HOMEBREW_TAP\n", 1), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probs, err := check(tc.file, []byte(tc.yml))
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			if len(probs) != len(tc.want) {
				t.Fatalf("got %d problems %v, want %d", len(probs), probs, len(tc.want))
			}
			for i, w := range tc.want {
				if !strings.Contains(probs[i].String(), w) {
					t.Errorf("problem %d = %q, want it to contain %q", i, probs[i].String(), w)
				}
			}
		})
	}
}

// TestCheckPackagesWrite: packages: write (push to ghcr.io) only in the docker-publish
// job of release.yml.
func TestCheckPackagesWrite(t *testing.T) {
	docker := goodWorkflow + `  docker-publish:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      packages: write
      id-token: write
    steps:
      - run: docker push
`
	inBuild := strings.Replace(goodWorkflow, "      id-token: write\n", "      id-token: write\n      packages: write\n", 1)
	cases := []struct {
		name, file, yml string
		want            []string
	}{
		{"docker-publish in release.yml", ".github/workflows/release.yml", docker, nil},
		{"packages read anywhere", "ci.yml", strings.Replace(goodWorkflow, "      id-token: write\n", "      packages: read\n", 1), nil},
		{"another job of release.yml", "release.yml", inBuild,
			[]string{`release.yml:11: job "build": packages: write is allowed only in the docker-publish job of release.yml`}},
		{"docker-publish in another workflow", "ci.yml", docker,
			[]string{`ci.yml:22: job "docker-publish": packages: write is allowed only in the docker-publish job`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probs, err := check(tc.file, []byte(tc.yml))
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			if len(probs) != len(tc.want) {
				t.Fatalf("got %d problems %v, want %d", len(probs), probs, len(tc.want))
			}
			for i, w := range tc.want {
				if !strings.Contains(probs[i].String(), w) {
					t.Errorf("problem %d = %q, want it to contain %q", i, probs[i].String(), w)
				}
			}
		})
	}
}

// TestCheckGateWorkflowScopes: release-gates.yml gets no write scope,
// post-publish.yml only issues: write (Story 4.18) and nightly.yml only issues: write
// and id-token: write (Story 4.29).
func TestCheckGateWorkflowScopes(t *testing.T) {
	issues := strings.Replace(goodWorkflow, "      contents: write\n      id-token: write\n", "      issues: write\n", 1)
	cases := []struct {
		name, file, yml string
		want            []string
	}{
		{"post-publish issues write", "post-publish.yml", issues, nil},
		{"post-publish contents write", ".github/workflows/post-publish.yml", goodWorkflow, []string{
			`post-publish.yml:9: job "build": post-publish.yml may not ask for contents: write`,
			`post-publish.yml:10: job "build": post-publish.yml may not ask for id-token: write`,
		}},
		{"release-gates issues write", "release-gates.yml", issues, []string{
			`release-gates.yml:9: job "build": release-gates.yml may not ask for issues: write`,
		}},
		{"release-gates read only", "release-gates.yml", strings.Replace(issues, "issues: write", "issues: read", 1), nil},
		{"nightly issues write", "nightly.yml", issues, nil},
		{"nightly id-token write", "nightly.yml", strings.Replace(goodWorkflow, "      contents: write\n", "", 1), nil},
		{"nightly contents write", ".github/workflows/nightly.yml", goodWorkflow, []string{
			`nightly.yml:9: job "build": nightly.yml may not ask for contents: write`,
		}},
		{"nightly pull-requests write", "nightly.yml", strings.Replace(issues, "issues: write", "pull-requests: write", 1), []string{
			`nightly.yml:9: job "build": nightly.yml may not ask for pull-requests: write`,
		}},
		{"other workflows unchanged", "ci.yml", issues, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probs, err := check(tc.file, []byte(tc.yml))
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			if len(probs) != len(tc.want) {
				t.Fatalf("got %d problems %v, want %d", len(probs), probs, len(tc.want))
			}
			for i, w := range tc.want {
				if !strings.Contains(probs[i].String(), w) {
					t.Errorf("problem %d = %q, want it to contain %q", i, probs[i].String(), w)
				}
			}
		})
	}
}

func TestCheckEmpty(t *testing.T) {
	for _, yml := range []string{"", "\n\n", "# only a comment\n", "---\n# comment\n"} {
		probs, err := check("w.yml", []byte(yml))
		if err != nil {
			t.Fatalf("check(%q): %v", yml, err)
		}
		if len(probs) != 1 || probs[0].String() != "w.yml:1: workflow is empty" {
			t.Errorf("check(%q) = %v, want one \"workflow is empty\"", yml, probs)
		}
	}
}

func TestRunFiles(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.yml")
	bad := filepath.Join(dir, "bad.yml")
	broken := filepath.Join(dir, "broken.yml")
	write(t, good, goodWorkflow)
	write(t, bad, strings.Replace(goodWorkflow, "actions/checkout@"+sha, "foo/bar@v1", 1))
	write(t, broken, "jobs: [\n")

	var out, errOut bytes.Buffer
	if code := run([]string{good}, &out, &errOut); code != 0 {
		t.Fatalf("run(good) = %d, want 0; out=%q err=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{good, bad}, &out, &errOut); code != 1 {
		t.Fatalf("run(bad) = %d, want 1", code)
	}
	want := filepath.ToSlash(bad) + ":12: job \"build\": foo/bar@v1 is not pinned"
	if !strings.Contains(out.String(), want) {
		t.Errorf("output %q does not name %q", out.String(), want)
	}
	if code := run([]string{broken}, &out, &errOut); code != 2 {
		t.Errorf("run(broken) = %d, want 2", code)
	}
	if code := run([]string{filepath.Join(dir, "missing.yml")}, &out, &errOut); code != 2 {
		t.Errorf("run(missing) = %d, want 2", code)
	}
}

// TestRepoWorkflows proves the repository's own workflows, release.yml included, pass.
func TestRepoWorkflows(t *testing.T) {
	files, err := workflowFiles(filepath.Join("..", "..", workflowsDir))
	if err != nil {
		t.Fatalf("list workflows: %v", err)
	}
	var sawRelease bool
	for _, f := range files {
		if filepath.Base(f) == "release.yml" {
			sawRelease = true
		}
	}
	if !sawRelease {
		t.Fatalf("release.yml not found among %v", files)
	}
	var out, errOut bytes.Buffer
	if code := run(files, &out, &errOut); code != 0 {
		t.Fatalf("repo workflows fail the check (exit %d):\n%s%s", code, out.String(), errOut.String())
	}
}

func write(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestTagSignatureGate: in the real release.yml every build and publish job waits for
// tag-signature; reverting goreleaser's needs, or dropping the job, names each job
// that would no longer wait.
func TestTagSignatureGate(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", workflowsDir, "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	gate := "    needs: [release-please, tag-signature]\n"
	if !strings.Contains(src, gate) {
		t.Fatalf("release.yml: goreleaser needs line %q not found", gate)
	}
	cases := []struct {
		name string
		yml  string
		want []string
	}{
		{"real release.yml", src, nil},
		{"goreleaser needs reverted", strings.Replace(src, gate, "    needs: release-please\n", 1),
			[]string{`job "goreleaser": does not depend on tag-signature`}},
		{"tag-signature job renamed", strings.ReplaceAll(src, "tag-signature", "tag-check"),
			[]string{`job "tag-check": does not depend on tag-signature`, `job "goreleaser"`, `job "npm-publish"`, `job "pypi-publish"`, `job "tap-gate"`, `job "tap-publish"`, `job "docker-publish"`, `job "mcp-registry"`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probs, err := check(".github/workflows/release.yml", []byte(tc.yml))
			if err != nil {
				t.Fatal(err)
			}
			var got []problem
			for _, p := range probs {
				if strings.Contains(p.msg, "does not depend on") {
					got = append(got, p)
				}
			}
			if len(got) != len(probs) {
				t.Errorf("unrelated problems: %v", probs)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %d problems %v, want %d", len(got), got, len(tc.want))
			}
			for i, w := range tc.want {
				if !strings.Contains(got[i].String(), w) {
					t.Errorf("problem %d = %q, want it to contain %q", i, got[i].String(), w)
				}
			}
		})
	}
}

// TestDependabotDocker: Dependabot watches dist/docker (Story 4.7), whose Dockerfile
// pins every base image by digest, so a base image update arrives as a reviewed pull
// request and never through a moving tag.
func TestDependabotDocker(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", ".github", "dependabot.yml"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := parser.ParseBytes(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	updates, _ := lookup(f.Docs[0].Body, "updates")
	var dirs []string
	for _, u := range items(updates) {
		eco, _ := lookup(u, "package-ecosystem")
		dir, _ := lookup(u, "directory")
		e, _ := scalar(eco)
		d, _ := scalar(dir)
		if e == "docker" {
			dirs = append(dirs, d)
		}
	}
	if len(dirs) != 1 || dirs[0] != "/dist/docker" {
		t.Fatalf("dependabot docker entries = %v, want one for /dist/docker", dirs)
	}
	df, err := os.ReadFile(filepath.Join("..", "..", "dist", "docker", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	var froms int
	for _, line := range strings.Split(string(df), "\n") {
		if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(line)), "FROM ") {
			continue
		}
		froms++
		if !regexp.MustCompile(`^FROM cgr\.dev/chainguard/git(:[a-z0-9.-]+)?@sha256:[0-9a-f]{64}(\s|$)`).MatchString(strings.TrimSpace(line)) {
			t.Errorf("dist/docker/Dockerfile: %q is not the Chainguard git image pinned by digest", line)
		}
	}
	if froms != 1 {
		t.Errorf("dist/docker/Dockerfile has %d FROM lines, want 1", froms)
	}
}

// TestCheckBenchmark: no workflow names the old private-module token or setup or
// a model provider key, and a job that runs in benchmark/ checks out the full
// history (Story 4.22).
func TestCheckBenchmark(t *testing.T) {
	job := func(with string) string {
		return goodWorkflow + `  bench:
    runs-on: ubuntu-latest
    defaults:
      run:
        working-directory: benchmark
    steps:
      - uses: actions/checkout@` + sha + ` # v7.0.1
` + with + `      - run: make test
`
	}
	full := "        with:\n          fetch-depth: 0\n          persist-credentials: false\n"
	cases := []struct {
		name, yml string
		want      []string
	}{
		{"full history", job(full), nil},
		{"shallow", job("        with:\n          persist-credentials: false\n"),
			[]string{`w.yml:22: job "bench": runs in benchmark/ but does not check out the full history`}},
		{"depth 1", job("        with:\n          fetch-depth: 1\n"),
			[]string{`job "bench": runs in benchmark/ but does not check out the full history`}},
		{"other directory", strings.Replace(job(""), "working-directory: benchmark", "working-directory: docs", 1), nil},
		{"dot-slash benchmark", strings.Replace(job(""), "working-directory: benchmark", "working-directory: ./benchmark/", 1),
			[]string{`job "bench": runs in benchmark/`}},
		{"read token", job(full) + "      - run: echo ${{ secrets.TOKENHOUND_READ_TOKEN }}\n",
			[]string{`w.yml:29: TOKENHOUND_READ_TOKEN is referenced`}},
		{"goprivate", strings.Replace(goodWorkflow, "on: [push]\n", "on: [push]\nenv:\n  GOPRIVATE: github.com/x/*\n", 1),
			[]string{`w.yml:4: GOPRIVATE is referenced`}},
		{"provider key", job(full) + "        env:\n          ANTHROPIC_API_KEY: ${{ secrets.K }}\n",
			[]string{`ANTHROPIC_API_KEY is referenced`}},
		{"lower-case secret name", job(full) + "      - run: echo ${{ secrets.anthropic_api_key }}\n",
			[]string{`anthropic_api_key is referenced`}},
		{"auth token", job(full) + "        env:\n          ANTHROPIC_AUTH_TOKEN: x\n",
			[]string{`ANTHROPIC_AUTH_TOKEN is referenced`}},
		{"oauth token", job(full) + "        env:\n          Claude_Code_OAuth_Token: x\n",
			[]string{`Claude_Code_OAuth_Token is referenced`}},
		{"step working-directory", goodWorkflow + `  bench:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@` + sha + ` # v7.0.1
      - run: make test
        working-directory: benchmark
`,
			[]string{`job "bench": runs in benchmark/ but does not check out the full history`}},
		{"make -C benchmark", goodWorkflow + `  bench:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@` + sha + ` # v7.0.1
      - run: make -C benchmark test
`,
			[]string{`job "bench": runs in benchmark/`}},
		{"cd benchmark", goodWorkflow + `  bench:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@` + sha + ` # v7.0.1
      - run: |
          cd benchmark && go test ./...
`,
			[]string{`job "bench": runs in benchmark/`}},
		{"make -C benchmark with full history", goodWorkflow + `  bench:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@` + sha + ` # v7.0.1
        with:
          fetch-depth: 0
      - run: make -C benchmark reproduce
`, nil},
		{"other -C path", goodWorkflow + `  bench:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@` + sha + ` # v7.0.1
      - run: make -C benchmarks test && cd docs/benchmark
`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probs, err := check("w.yml", []byte(tc.yml))
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			if len(probs) != len(tc.want) {
				t.Fatalf("got %d problems %v, want %d", len(probs), probs, len(tc.want))
			}
			for i, w := range tc.want {
				if !strings.Contains(probs[i].String(), w) {
					t.Errorf("problem %d = %q, want it to contain %q", i, probs[i].String(), w)
				}
			}
		})
	}
}

// TestDependabotOneWeeklyPullRequest: every ecosystem joins the one multi-ecosystem
// group "weekly" with every dependency, into dev, so Dependabot opens a single pull
// request a week instead of one per ecosystem.
func TestDependabotOneWeeklyPullRequest(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", ".github", "dependabot.yml"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := parser.ParseBytes(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	body := f.Docs[0].Body
	groups, ok := lookup(body, "multi-ecosystem-groups")
	if !ok {
		t.Fatal("no multi-ecosystem-groups")
	}
	weekly, ok := lookup(groups, "weekly")
	if !ok {
		t.Fatal("no multi-ecosystem group weekly")
	}
	sched, _ := lookup(weekly, "schedule")
	iv, _ := lookup(sched, "interval")
	if s, _ := scalar(iv); s != "weekly" {
		t.Fatalf("weekly group interval = %q", s)
	}
	updates, _ := lookup(body, "updates")
	n := 0
	for _, u := range items(updates) {
		n++
		eco, _ := lookup(u, "package-ecosystem")
		e, _ := scalar(eco)
		g, _ := lookup(u, "multi-ecosystem-group")
		if s, _ := scalar(g); s != "weekly" {
			t.Errorf("%s: multi-ecosystem-group = %q, want weekly", e, s)
		}
		tb, _ := lookup(u, "target-branch")
		if s, _ := scalar(tb); s != "dev" {
			t.Errorf("%s: target-branch = %q, want dev", e, s)
		}
		p, _ := lookup(u, "patterns")
		var pats []string
		for _, it := range items(p) {
			s, _ := scalar(it)
			pats = append(pats, s)
		}
		if len(pats) != 1 || pats[0] != "*" {
			t.Errorf("%s: patterns = %v, want [*]", e, pats)
		}
		if _, ok := lookup(u, "groups"); ok {
			t.Errorf("%s: a per-ecosystem group would open its own pull request", e)
		}
	}
	if n != 5 {
		t.Fatalf("%d update entries, want 5 (gomod, github-actions, npm, pip, docker)", n)
	}
}
