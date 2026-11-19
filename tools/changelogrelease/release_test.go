package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// releaseFixture writes the notes inputs and returns the run arguments before the
// version.
func releaseFixture(t *testing.T, bench, install, credits string) []string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{"bench.md": bench, "install.md": install, "credits.md": credits}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"notes", "-file", copyFixture(t, "second.want.md"), "-repo", "acme/tokenhound",
		"-benchmark", filepath.Join(dir, "bench.md"), "-install", filepath.Join(dir, "install.md"), "-credits", filepath.Join(dir, "credits.md")}
}

const (
	benchTable   = "Results of the open benchmark.\n\n| Tool | Precision | Recall |\n| --- | --- | --- |\n| TokenHound | 96.41% | 100.00% |\n"
	installTable = "| Channel | Command | Platforms |\n| --- | --- | --- |\n| npm (no install) | `npx tokenhound` | macOS, Linux and Windows; amd64 and arm64 |\n"
	credits      = "### Registry contributors\n\nThanks to everyone who improved the provider registry in this release:\n\n- @octo\n"
)

// TestReleaseNotes: the notes hold the CHANGELOG section, the benchmark table, the
// verification commands for the repository's release identity, the install matrix and
// the registry credits, in that order.
func TestReleaseNotes(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(append(releaseFixture(t, benchTable, installTable, credits), "0.1.1"), &out, &errOut); code != 0 {
		t.Fatalf("code %d stderr %q", code, errOut.String())
	}
	got := out.String()
	identity := "--certificate-identity https://github.com/acme/tokenhound/.github/workflows/release.yml@refs/heads/main --certificate-oidc-issuer https://token.actions.githubusercontent.com"
	order := []string{
		"### Fixed\n\n- A bug.\n",
		"## Benchmark\n\n" + strings.TrimSpace(benchTable) + "\n",
		"## Verify this release\n",
		"cosign verify-blob --bundle checksums.txt.sigstore.json " + identity + " checksums.txt\n",
		"sha256sum --ignore-missing -c checksums.txt\n",
		"cosign verify ghcr.io/acme/tokenhound:0.1.1 " + identity + "\n",
		"## Install\n\n" + strings.TrimSpace(installTable) + "\n",
		"## Contributors\n\n### Registry contributors\n",
		"- @octo\n",
	}
	at := 0
	for _, want := range order {
		i := strings.Index(got[at:], want)
		if i < 0 {
			t.Fatalf("notes lack %q after offset %d:\n%s", want, at, got)
		}
		at += i + len(want)
	}
	if !strings.HasPrefix(got, "### Fixed") {
		t.Errorf("notes do not start with the CHANGELOG section:\n%s", got)
	}
}

// TestReleaseNotesWithoutCredits: an empty credits file (no registry pull request in
// the release) leaves the Contributors section out.
func TestReleaseNotesWithoutCredits(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(append(releaseFixture(t, benchTable, installTable, ""), "0.1.1"), &out, &errOut); code != 0 {
		t.Fatalf("code %d stderr %q", code, errOut.String())
	}
	if strings.Contains(out.String(), "Contributors") || !strings.HasSuffix(out.String(), strings.TrimSpace(installTable)+"\n") {
		t.Errorf("notes without credits:\n%s", out.String())
	}
}

// TestReleaseNotesMissingData: a missing or empty benchmark or install input, an
// unreadable credits file or a missing CHANGELOG section fails before printing any
// notes, so the release job stops before publishing them.
func TestReleaseNotesMissingData(t *testing.T) {
	for _, c := range []struct {
		name string
		args func(t *testing.T) []string
		code int
		want string
	}{
		{"empty benchmark", func(t *testing.T) []string { return append(releaseFixture(t, " \n", installTable, credits), "0.1.1") }, 1, "-benchmark"},
		{"empty install", func(t *testing.T) []string { return append(releaseFixture(t, benchTable, "", credits), "0.1.1") }, 1, "-install"},
		{"missing benchmark file", func(t *testing.T) []string {
			a := releaseFixture(t, benchTable, installTable, credits)
			a[6] = filepath.Join(t.TempDir(), "none.md")
			return append(a, "0.1.1")
		}, 1, "-benchmark"},
		{"missing credits file", func(t *testing.T) []string {
			a := releaseFixture(t, benchTable, installTable, credits)
			a[10] = filepath.Join(t.TempDir(), "none.md")
			return append(a, "0.1.1")
		}, 1, "-credits"},
		{"no install flag", func(t *testing.T) []string {
			a := releaseFixture(t, benchTable, installTable, credits)
			return append(append(a[:7:7], a[9:]...), "0.1.1")
		}, 1, "need -install"},
		{"missing changelog section", func(t *testing.T) []string {
			return append(releaseFixture(t, benchTable, installTable, credits), "9.9.9")
		}, 1, "no \"## [9.9.9]\" section"},
		{"bad repo", func(t *testing.T) []string {
			a := releaseFixture(t, benchTable, installTable, credits)
			a[4] = "not a repo"
			return append(a, "0.1.1")
		}, 2, "is not owner/name"},
		{"bad version", func(t *testing.T) []string { return append(releaseFixture(t, benchTable, installTable, credits), "v1") }, 2, "is not X.Y.Z"},
		{"inputs without -repo", func(t *testing.T) []string {
			a := releaseFixture(t, benchTable, installTable, credits)
			return append(append(a[:3:3], a[5:]...), "0.1.1")
		}, 2, "usage"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := run(c.args(t), &out, &errOut)
			if code != c.code || out.Len() != 0 || !strings.Contains(errOut.String(), c.want) {
				t.Errorf("code %d (want %d), stdout %q, stderr %q (want %q)", code, c.code, out.String(), errOut.String(), c.want)
			}
		})
	}
}
