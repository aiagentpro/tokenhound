// Command scoopmanifest renders the Scoop manifest tokenhound.json from the template
// in packaging/scoop and a release's signed checksums.txt (Story 4.4). The manifest
// holds the version, description, homepage, license, the windows amd64 ("64bit") and
// arm64 download URLs and sha256 hashes, and the binary path; nothing else.
//
// Usage:
//
//	go run ./tools/scoopmanifest -checksums dist/checksums.txt -version X.Y.Z \
//	  [-template packaging/scoop/tokenhound.json.tmpl] [-o tokenhound.json]
//
// Without -o the manifest goes to stdout. Exit codes: 0 rendered, 1 bad version, a
// malformed checksums.txt or a windows archive missing from it (named), or a template
// that does not render the allowed manifest, 2 usage or unreadable input.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/aiagentpro/tokenhound/tools/internal/channel"
)

// DefaultTemplate is the Scoop manifest template, relative to the repository root.
const DefaultTemplate = "packaging/scoop/tokenhound.json.tmpl"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("scoopmanifest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	checksums := fs.String("checksums", "", "path to the release checksums.txt")
	version := fs.String("version", "", "release version X.Y.Z (no leading v)")
	tmplPath := fs.String("template", DefaultTemplate, "Scoop manifest template")
	out := fs.String("o", "", "output file (default stdout)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *checksums == "" || *version == "" || fs.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, "usage: scoopmanifest -checksums <checksums.txt> -version X.Y.Z [-template file] [-o file]")
		return 2
	}
	sumData, err := os.ReadFile(*checksums)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "scoopmanifest: cannot read %s\n", *checksums)
		return 2
	}
	tmplData, err := os.ReadFile(*tmplPath)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "scoopmanifest: cannot read %s\n", *tmplPath)
		return 2
	}
	sums, p := channel.ParseChecksums(sumData)
	if p != "" {
		_, _ = fmt.Fprintf(stderr, "scoopmanifest: %s\n", p)
		return 1
	}
	manifest, p := channel.RenderScoop(string(tmplData), *version, sums)
	if p != "" {
		_, _ = fmt.Fprintf(stderr, "scoopmanifest: %s\n", p)
		return 1
	}
	if *out == "" {
		if _, err := stdout.Write(manifest); err != nil {
			return 2
		}
		return 0
	}
	if err := os.WriteFile(*out, manifest, 0o644); err != nil { //nolint:gosec // a public manifest
		_, _ = fmt.Fprintf(stderr, "scoopmanifest: cannot write %s\n", *out)
		return 2
	}
	return 0
}
