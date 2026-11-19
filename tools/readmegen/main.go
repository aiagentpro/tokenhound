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
//
// Exit codes: 0 done or clean, 1 a check failed, 2 bad input (unreadable or invalid
// data file, missing markers, bad flags); on exit 2 nothing is written. Messages
// never carry error text or key material (AD-3).
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "readmegen: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	code, msgs := generate(*root, *check, stdout)
	for _, m := range msgs {
		_, _ = fmt.Fprintln(stderr, "readmegen: "+m)
	}
	return code
}

const readmeFile = "README.md"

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
