// Command selfscan checks a TokenHound JSON Report for unsuppressed findings, so the
// CI self-scan needs no jq (AD-16).
//
// Usage: go run ./scripts/selfscan <report.json>
//
// It prints "self-scan: N unsuppressed findings". Exit codes: 0 none, 1 at least one
// or no file scanned at all (meta.files_scanned is 0, a broken walk), 2 the report is
// missing, unreadable or not a Report.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// reportFindings is the part of a Report the check reads.
type reportFindings struct {
	Meta struct {
		FilesScanned int `json:"files_scanned"`
	} `json:"meta"`
	Findings *[]struct {
		ID         string `json:"id"`
		Suppressed bool   `json:"suppressed"`
	} `json:"findings"`
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		_, _ = fmt.Fprintln(stderr, "usage: selfscan <report.json>")
		return 2
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "self-scan: cannot read %q\n", args[0])
		return 2
	}
	var rep reportFindings
	if json.Unmarshal(data, &rep) != nil || rep.Findings == nil {
		_, _ = fmt.Fprintf(stderr, "self-scan: %q is not a TokenHound JSON Report\n", args[0])
		return 2
	}
	if rep.Meta.FilesScanned == 0 {
		_, _ = fmt.Fprintln(stdout, "self-scan: 0 files scanned; the scan did not read the repository")
		return 1
	}
	n := 0
	for _, f := range *rep.Findings {
		if !f.Suppressed {
			n++
			_, _ = fmt.Fprintf(stdout, "unsuppressed finding %s\n", f.ID)
		}
	}
	_, _ = fmt.Fprintf(stdout, "self-scan: %d unsuppressed findings\n", n)
	if n > 0 {
		return 1
	}
	return 0
}
