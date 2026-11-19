package main

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

// releaseInputs are the files the full release notes are assembled from.
type releaseInputs struct {
	repo, benchmark, install, credits string
}

var repoName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)

// runRelease prints the full release notes of version, or fails before printing
// anything when an input is missing.
func runRelease(file, version string, in releaseInputs, stdout, stderr io.Writer) int {
	if !semver.MatchString(version) {
		_, _ = fmt.Fprintf(stderr, "changelogrelease: version %q is not X.Y.Z\n", version)
		return 2
	}
	if !repoName.MatchString(in.repo) {
		_, _ = fmt.Fprintf(stderr, "changelogrelease: -repo %q is not owner/name\n", in.repo)
		return 2
	}
	data, err := os.ReadFile(file)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "changelogrelease: cannot read %s\n", file)
		return 2
	}
	body, reason := notes(string(data), version)
	if reason != "" {
		_, _ = fmt.Fprintf(stderr, "changelogrelease: %s: %s\n", file, reason)
		return 1
	}
	parts := map[string]string{}
	for _, f := range []struct{ flag, path string }{{"benchmark", in.benchmark}, {"install", in.install}, {"credits", in.credits}} {
		if f.path == "" {
			_, _ = fmt.Fprintf(stderr, "changelogrelease: the release notes need -%s\n", f.flag)
			return 1
		}
		b, err := os.ReadFile(f.path)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "changelogrelease: -%s %s: cannot read\n", f.flag, f.path)
			return 1
		}
		text := strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
		if text == "" && f.flag != "credits" {
			_, _ = fmt.Fprintf(stderr, "changelogrelease: -%s %s: empty; the release notes need it\n", f.flag, f.path)
			return 1
		}
		parts[f.flag] = text
	}
	_, _ = fmt.Fprint(stdout, releaseNotes(body, version, in.repo, parts))
	return 0
}

// releaseNotes assembles the notes from the CHANGELOG section body and the parts.
func releaseNotes(body, version, repo string, parts map[string]string) string {
	owner, _, _ := strings.Cut(repo, "/")
	identity := "https://github.com/" + repo + "/.github/workflows/release.yml@refs/heads/main"
	image := "ghcr.io/" + strings.ToLower(owner) + "/tokenhound:" + version
	var b strings.Builder
	b.WriteString(strings.TrimSpace(body) + "\n\n")
	b.WriteString("## Benchmark\n\n" + parts["benchmark"] + "\n\n")
	b.WriteString("## Verify this release\n\n")
	b.WriteString("Download `checksums.txt`, `checksums.txt.sigstore.json` and the archives you want, then check the signature and the digests:\n\n")
	b.WriteString("```sh\n")
	fmt.Fprintf(&b, "cosign verify-blob --bundle checksums.txt.sigstore.json --certificate-identity %s --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt\n", identity)
	b.WriteString("sha256sum --ignore-missing -c checksums.txt\n```\n\n")
	b.WriteString("(`shasum -a 256 --ignore-missing -c checksums.txt` on macOS.) Every archive has an SPDX JSON SBOM named `<archive>.spdx.json`, also listed in `checksums.txt`. The container image is signed too:\n\n")
	b.WriteString("```sh\n")
	fmt.Fprintf(&b, "cosign verify %s --certificate-identity %s --certificate-oidc-issuer https://token.actions.githubusercontent.com\n", image, identity)
	b.WriteString("```\n\n")
	b.WriteString("## Install\n\n" + parts["install"] + "\n")
	if parts["credits"] != "" {
		b.WriteString("\n## Contributors\n\n" + parts["credits"] + "\n")
	}
	return b.String()
}
