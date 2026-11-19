// Command library is the Go library example (examples/README.md): it scans a
// directory with github.com/aiagentpro/tokenhound/pkg/tokenhound, prints one line per
// finding with the redacted key and the first fix step, then the grade, and exits 1
// when it found a key.
//
//	go run ./examples/library [-offline] [-include-test-keys] [dir]
//
// -offline skips verification (no network call). -include-test-keys keeps findings
// from generated test keys, which CI uses to run the example on generated fixtures.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("library", flag.ContinueOnError)
	fs.SetOutput(stderr)
	offline := fs.Bool("offline", false, "do not verify keys (no network call)")
	testKeys := fs.Bool("include-test-keys", false, "keep findings from generated test keys")
	if err := fs.Parse(args); err != nil || fs.NArg() > 1 {
		_, _ = fmt.Fprintln(stderr, "usage: library [-offline] [-include-test-keys] [dir]")
		return 2
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	results, err := tokenhound.Scan(ctx, tokenhound.Options{
		Sources:         []tokenhound.Source{tokenhound.Path(dir)},
		Verify:          tokenhound.VerifyOptions{Disabled: *offline},
		IncludeTestKeys: *testKeys,
	})
	if err != nil {
		// Errors are matched with errors.Is; their text is never printed, because an
		// error can carry input the library read.
		if errors.Is(err, tokenhound.ErrInvalidOptions) {
			_, _ = fmt.Fprintln(stderr, "library: invalid scan options")
		} else {
			_, _ = fmt.Fprintln(stderr, "library: the scan could not start")
		}
		return 2
	}

	found := 0
	for f := range results.Findings {
		if f.Suppressed {
			continue
		}
		found++
		// f.Redacted is the only form of the key the library hands out.
		first := "-"
		if plan := tokenhound.FixPlan(f); len(plan.Steps) > 0 {
			first = plan.Steps[0].Title
		}
		_, _ = fmt.Fprintf(stdout, "%s  %s  %s  %s\n", f.Detector, f.Status, f.Redacted, first)
	}
	report := results.Wait()
	_, _ = fmt.Fprintf(stdout, "%d finding(s), grade %s\n", found, report.Grade)
	if found > 0 {
		return 1
	}
	return 0
}
