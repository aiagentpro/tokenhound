// Command testkeys prints synthetic test keys generated from the embedded registry.
//
// With no file arguments it prints "<detector-id> <key>" for every detector, sorted
// by id. With file arguments it expands each file as a fixture template
// ({{key "openai"}}, {{key "openai.project-key"}}) to stdout. Every key carries the
// TOKENHOUNDTEST marker; the same --seed yields byte-identical output on every OS.
//
// Usage: go run ./tools/testkeys [--seed N] [template-file ...]
//
// Exit codes: 0 success, 1 a file or the registry could not be read, 2 usage error
// or unknown detector id.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

const usage = "usage: testkeys [--seed N] [template-file ...]"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.ReadFile))
}

func run(args []string, stdout, stderr io.Writer, readFile func(string) ([]byte, error)) int {
	fl := flag.NewFlagSet("testkeys", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	seed := fl.Uint64("seed", 1, "PRNG seed")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprintln(stdout, usage)
			return 0
		}
		_, _ = fmt.Fprintln(stderr, "testkeys: invalid arguments; "+usage)
		return 2
	}
	reg, _, err := registry.Default()
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "testkeys: the embedded registry is invalid; run make registry-test")
		return 1
	}
	if fl.NArg() == 0 {
		for _, d := range reg.Detectors() {
			key, err := keygen.Key(reg, d.ID, *seed)
			if err != nil {
				return fail(stderr, d.ID, err)
			}
			_, _ = fmt.Fprintln(stdout, d.ID+" "+key)
		}
		return 0
	}
	for _, name := range fl.Args() {
		data, err := readFile(name)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "testkeys: "+filepath.ToSlash(name)+": cannot read file")
			return 1
		}
		out, err := keygen.Expand(reg, string(data), *seed)
		if err != nil {
			return fail(stderr, filepath.ToSlash(name), err)
		}
		_, _ = io.WriteString(stdout, out)
	}
	return 0
}

// fail prints one line for a keygen error, without reading error text (AD-3).
func fail(stderr io.Writer, where string, err error) int {
	var ue *keygen.UnknownDetectorError
	switch {
	case errors.As(err, &ue):
		_, _ = fmt.Fprintf(stderr, "testkeys: %s: unknown detector id %q; run go run ./tools/testkeys to list ids\n", where, ue.ID)
		return 2
	case errors.Is(err, keygen.ErrTemplate):
		_, _ = fmt.Fprintln(stderr, "testkeys: "+where+": invalid template; use {{key \"<provider>\"}} or {{key \"<provider>.<pattern>\"}}")
		return 2
	case errors.Is(err, keygen.ErrNoMarkerSlot):
		_, _ = fmt.Fprintln(stderr, "testkeys: "+where+": no character-class repeat can hold the marker; check test_marker")
	case errors.Is(err, keygen.ErrNoMatch):
		_, _ = fmt.Fprintln(stderr, "testkeys: "+where+": generated key does not match its regex")
	default:
		_, _ = fmt.Fprintln(stderr, "testkeys: "+where+": unsupported regex construct")
	}
	return 1
}
