// Command labelsync creates or updates every label of .github/labels.yml on GitHub
// with `gh label create --color <c> --description <d> --force -- <name>` (Story 4.14).
// It never deletes a label. The file is validated first (tools/internal/labels); a
// problem stops the sync before any call.
//
// The repository is gh's default: $GH_REPO, else the git remote of the current
// directory. $LABELSYNC_GH overrides the gh binary (tests).
//
// Usage: go run ./tools/labelsync [-dry-run] [-file .github/labels.yml]
//
// Exit codes: 0 synced (or printed with -dry-run), 1 the file is invalid or a gh call
// failed, 2 usage error or the file cannot be read.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/aiagentpro/tokenhound/tools/internal/labels"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, execGH))
}

// ghFunc runs gh with args and returns whether it succeeded.
type ghFunc func(args []string, stdout, stderr io.Writer) bool

func execGH(args []string, stdout, stderr io.Writer) bool {
	bin := os.Getenv("LABELSYNC_GH")
	if bin == "" {
		bin = "gh"
	}
	cmd := exec.Command(bin, args...)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	return cmd.Run() == nil
}

func run(args []string, stdout, stderr io.Writer, gh ghFunc) int {
	fs := flag.NewFlagSet("labelsync", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dry := fs.Bool("dry-run", false, "print the gh commands instead of running them")
	file := fs.String("file", labels.Path, "the labels file")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, "usage: labelsync [-dry-run] [-file .github/labels.yml]")
		return 2
	}
	data, err := os.ReadFile(*file)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "labelsync: cannot read %s\n", *file)
		return 2
	}
	f, probs := labels.Parse(data)
	if probs == nil {
		probs = labels.Check(f)
	}
	if len(probs) > 0 {
		for _, p := range probs {
			_, _ = fmt.Fprintln(stderr, p.String())
		}
		_, _ = fmt.Fprintf(stderr, "labelsync: %d problem(s); nothing synced\n", len(probs))
		return 1
	}
	failed := 0
	for _, l := range f.Labels {
		// The name goes after "--", so gh never reads it as a flag.
		call := []string{"label", "create", "--color", l.Color, "--description", l.Description, "--force", "--", l.Name}
		if *dry {
			_, _ = fmt.Fprintln(stdout, "gh "+quote(call))
			continue
		}
		if !gh(call, stdout, stderr) {
			_, _ = fmt.Fprintf(stderr, "labelsync: gh label create %q failed\n", l.Name)
			failed++
		}
	}
	if failed > 0 {
		return 1
	}
	verb := "synced"
	if *dry {
		verb = "would sync"
	}
	_, _ = fmt.Fprintf(stdout, "labelsync: %s %d label(s)\n", verb, len(f.Labels))
	return 0
}

// quote renders args as a copy-pasteable shell command line.
func quote(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		if a != "" && strings.IndexFunc(a, func(r rune) bool {
			return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("-_./=", r)
		}) < 0 {
			out[i] = a
			continue
		}
		out[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(out, " ")
}
