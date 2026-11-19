// Command readmegen generates the README blocks between <!-- name:start --> and
// <!-- name:end --> markers from the registry and the data files, and checks the
// README (Story 4.16):
//
//   - badges: the badge row, a fixed list plus docs/data/badges.yaml (a badge whose
//     status is pending is not shown);
//   - demo: docs/media/demo.gif with the headline of its tape output log
//     (docs/media/demo.txt) as alt text once recorded, synthetic text output before;
//   - surfaces: the agent surfaces of the surface registry;
//   - providers: verified providers (a registry verify block) and detected ones;
//   - install-matrix: docs/data/install-matrix.yaml.
//
// The benchmark block belongs to tools/benchsync and is left alone.
//
// With -check it writes nothing and fails on: a generated block that differs from
// what the inputs generate (drift), the README order (readme-order), the quickstart
// commands, a prevention claim that docs/hooks/policy.md does not list, a
// key-shaped string in the README or the tape output log (AD-3), and a recorded
// GIF of 5 MB or more or longer than 15 seconds.
//
// Usage:
//
//	go run ./tools/readmegen           regenerate the blocks (make readme-gen)
//	go run ./tools/readmegen -check    drift and README checks (make readme-check)
//	go run ./tools/readmegen -install-table -version X.Y.Z
//	                                   print the install-matrix block (the release notes)
//
// -install-table prints the content of the install-matrix block, rendered from
// docs/data/install-matrix.yaml, for the GitHub Release notes of release X.Y.Z (Story
// 4.19): every command pinned to a release (`@vA.B.C`, such as the GitHub Action row)
// is pinned to vX.Y.Z instead, so a fix release never tells users to pin the version
// it replaces. It writes nothing and fails with exit 2, printing nothing, when the
// matrix is missing or invalid or -version is not X.Y.Z.
//
// Exit codes: 0 done or clean, 1 a check failed, 2 bad input (unreadable or invalid
// data file, missing markers, bad flags); on exit 2 nothing is written. Messages
// never carry error text or key material (AD-3).
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("readmegen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "repository root")
	check := fs.Bool("check", false, "write nothing; fail on drift or a README check")
	installTable := fs.Bool("install-table", false, "print the install-matrix block for the release notes; write nothing")
	version := fs.String("version", "", "with -install-table: the release version X.Y.Z that version-pinned commands are pinned to")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "readmegen: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if *installTable {
		if *check {
			_, _ = fmt.Fprintln(stderr, "readmegen: -install-table and -check are separate modes")
			return 2
		}
		if !releaseVersion.MatchString(*version) {
			_, _ = fmt.Fprintf(stderr, "readmegen: -install-table needs -version X.Y.Z, got %q\n", *version)
			return 2
		}
		channels, msg := loadInstall(filepath.Join(*root, installMatrixFile))
		if msg != "" {
			_, _ = fmt.Fprintln(stderr, "readmegen: "+msg)
			return 2
		}
		_, _ = fmt.Fprint(stdout, renderInstall(pinTo(channels, *version)))
		return 0
	}
	if *version != "" {
		_, _ = fmt.Fprintln(stderr, "readmegen: -version is only for -install-table")
		return 2
	}
	code, msgs := generate(*root, *check, stdout)
	for _, m := range msgs {
		_, _ = fmt.Fprintln(stderr, "readmegen: "+m)
	}
	return code
}

const readmeFile = "README.md"

var (
	// releaseVersion is a release version without the v.
	releaseVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)
	// pinnedVersion is a command's pin to one release, such as @v1.0.0.
	pinnedVersion = regexp.MustCompile(`@v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?\b`)
)

// pinTo returns channels with every command pinned to a release (@vA.B.C) pinned to
// version instead. Unpinned commands (@latest, npx tokenhound) are unchanged.
func pinTo(channels []Channel, version string) []Channel {
	out := make([]Channel, len(channels))
	for i, c := range channels {
		c.Commands = append([]string(nil), c.Commands...)
		for j, cmd := range c.Commands {
			c.Commands[j] = pinnedVersion.ReplaceAllString(cmd, "@v"+version)
		}
		out[i] = c
	}
	return out
}

func generate(root string, check bool, stdout io.Writer) (int, []string) {
	path := filepath.Join(root, readmeFile)
	page, err := os.ReadFile(path)
	if err != nil {
		return 2, []string{"cannot read " + readmeFile}
	}
	in, msg := loadInputs(root)
	if msg != "" {
		return 2, []string{msg}
	}
	out, changed, msg := replaceBlocks(page, Render(in))
	if msg != "" {
		return 2, []string{readmeFile + ": " + msg}
	}
	verified, _ := splitProviders(in.Reg)
	if fixed := fixProviderCounts(out, len(verified)); !bytes.Equal(fixed, out) {
		out = fixed
		if !check {
			changed = append(changed, "provider count")
		}
	}
	if !check {
		if len(changed) == 0 {
			_, _ = fmt.Fprintln(stdout, "readmegen: README.md is up to date")
			return 0, nil
		}
		if os.WriteFile(path, out, 0o644) != nil {
			return 2, []string{"cannot write " + readmeFile}
		}
		_, _ = fmt.Fprintf(stdout, "readmegen: regenerated %s in README.md\n", strings.Join(changed, ", "))
		return 0, nil
	}
	var errs []string
	for _, name := range changed {
		errs = append(errs, fmt.Sprintf("README.md: the %s block differs from what its inputs generate; run make readme-gen", name))
	}
	errs = append(errs, checkPage(string(page))...)
	policy, err := os.ReadFile(filepath.Join(root, policyFile))
	if err != nil {
		return 2, append(errs, "cannot read "+policyFile)
	}
	errs = append(errs, checkClaims(string(page), string(policy))...)
	errs = append(errs, checkHookClaims(string(page))...)
	errs = append(errs, checkProviderCounts(string(page), len(verified))...)
	files, msg := leakFiles(root, readmeFile, page)
	if msg != "" {
		return 2, append(errs, msg)
	}
	errs = append(errs, leakCheck(files)...)
	errs = append(errs, checkGIF(root)...)
	if len(errs) > 0 {
		return 1, errs
	}
	_, _ = fmt.Fprintln(stdout, "readmegen: README.md blocks, order, quickstart, prevention claims, leak check and demo media are clean")
	return 0, nil
}

// checkPage runs the checks on the README text alone: order and quickstart.
func checkPage(page string) []string {
	var errs []string
	for _, e := range checkOrder(page) {
		errs = append(errs, "README.md: "+e)
	}
	for _, e := range checkQuickstart(page) {
		errs = append(errs, "README.md: "+e)
	}
	return errs
}
