// Command issueguard decides whether a new or edited issue, or issue comment, holds
// what looks like a key (Story 4.14). The issue-guard workflow runs it on the `issues`
// and `issue_comment` events and, when it says so, adds the possible-secret label and
// posts the fixed rotation comment.
//
// It reads the event payload (-event, default $GITHUB_EVENT_PATH), takes the comment
// body for a comment event and the issue title and body otherwise, and pipes it to
// `<tokenhound> scan - --no-verify --include-test-keys --format json --quiet`, run in
// an empty directory so no project config or ignore file applies. Generated test keys
// (AD-16) count: a key-shaped value in a public issue is flagged whatever it is.
// Suppressed findings count too, so an inline `tokenhound:allow` pasted with a key
// does not hide it. Comments on pull requests arrive as issue_comment events and are
// scanned like any other comment.
//
// The body, the scan output and every finding (redacted form included) stay inside
// this process: it prints only the decision and the issue number, and writes
// `possible-secret=true|false` and `number=<n>` to $GITHUB_OUTPUT when set. With
// -comment-file it writes the fixed comment there when the decision is true. The
// comment never depends on the body.
//
// Usage: go run ./tools/issueguard -tokenhound <binary> [-event <file>] [-comment-file <file>]
//
// Exit codes: 0 decided (either way), 2 the event or the scan could not be read.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
)

// Label is the label added to an issue that holds a possible key.
const Label = "possible-secret"

// Comment is the fixed comment posted on an issue that holds a possible key. It never
// quotes or describes the matched value.
const Comment = `**This issue or comment appears to contain an API key or token.**

TokenHound's issue guard found what looks like a credential in the text just posted or
edited. If it is a real key, treat it as leaked:

1. **Revoke and rotate the key now** at the provider, even if you edit or delete the
   text. Public text is copied and indexed within minutes, and edits stay in the
   history.
2. Then edit the issue or comment to remove it.

Maintainers never need a full key. Reports only need the finding id (` + "`th_`" + ` followed
by 16 hex characters), the detector id and the redacted form TokenHound prints, such as
` + "`sk-pro...a1b2 (51)`" + `. ` + "`npx tokenhound fix <finding-id>`" + ` shows the revoke and
rotate steps for a key.

This comment was posted automatically and does not repeat what was found. The
` + "`possible-secret`" + ` label stays until a maintainer has checked the issue.
`

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

// event is the part of an issues or issue_comment payload issueguard reads.
type event struct {
	Issue *struct {
		Number int     `json:"number"`
		Title  string  `json:"title"`
		Body   *string `json:"body"`
	} `json:"issue"`
	Comment *struct {
		Body *string `json:"body"`
	} `json:"comment"`
}

func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("issueguard", flag.ContinueOnError)
	fs.SetOutput(stderr)
	eventPath := fs.String("event", getenv("GITHUB_EVENT_PATH"), "the event payload (default $GITHUB_EVENT_PATH)")
	bin := fs.String("tokenhound", "", "the tokenhound binary")
	commentFile := fs.String("comment-file", "", "write the fixed comment here when a key is found")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *bin == "" || *eventPath == "" {
		_, _ = fmt.Fprintln(stderr, "usage: issueguard -tokenhound <binary> [-event <file>] [-comment-file <file>]")
		return 2
	}
	data, err := os.ReadFile(*eventPath)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "issue-guard: cannot read the event payload")
		return 2
	}
	var ev event
	if json.Unmarshal(data, &ev) != nil || ev.Issue == nil || ev.Issue.Number <= 0 {
		_, _ = fmt.Fprintln(stderr, "issue-guard: the event payload has no issue number")
		return 2
	}
	what := "issue"
	body := ""
	if ev.Comment != nil {
		what = "comment"
		if ev.Comment.Body != nil {
			body = *ev.Comment.Body
		}
	} else {
		// An issue event: the title is public text too.
		body = ev.Issue.Title + "\n"
		if ev.Issue.Body != nil {
			body += *ev.Issue.Body
		}
	}
	n, ok := scan(*bin, body, stderr)
	if !ok {
		return 2
	}
	found := n > 0
	if found && *commentFile != "" {
		if os.WriteFile(*commentFile, []byte(Comment), 0o600) != nil {
			_, _ = fmt.Fprintln(stderr, "issue-guard: cannot write the comment file")
			return 2
		}
	}
	if out := getenv("GITHUB_OUTPUT"); out != "" {
		f, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "issue-guard: cannot open $GITHUB_OUTPUT")
			return 2
		}
		_, werr := fmt.Fprintf(f, "%s=%t\nnumber=%d\n", Label, found, ev.Issue.Number)
		if cerr := f.Close(); werr != nil || cerr != nil {
			_, _ = fmt.Fprintln(stderr, "issue-guard: cannot write $GITHUB_OUTPUT")
			return 2
		}
	}
	if found {
		_, _ = fmt.Fprintf(stdout, "issue-guard: %s on #%d holds %s; decision: add the %s label and post the rotation comment\n",
			what, ev.Issue.Number, plural(n), Label)
	} else {
		_, _ = fmt.Fprintf(stdout, "issue-guard: %s on #%d holds no key; decision: no label, no comment\n", what, ev.Issue.Number)
	}
	return 0
}

func plural(n int) string {
	if n == 1 {
		return "1 possible key"
	}
	return strconv.Itoa(n) + " possible keys"
}

// scan pipes body to tokenhound and returns the number of findings, suppressed ones
// included. The
// scan's output is parsed here and never printed; on failure only its exit code is.
func scan(bin, body string, stderr io.Writer) (int, bool) {
	dir, err := os.MkdirTemp("", "issue-guard")
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "issue-guard: cannot create a scratch directory")
		return 0, false
	}
	defer func() { _ = os.RemoveAll(dir) }()
	cmd := exec.Command(bin, "scan", "-", "--no-verify", "--include-test-keys", "--format", "json", "--quiet")
	cmd.Dir = dir
	cmd.Stdin = bytes.NewBufferString(body)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	runErr := cmd.Run()
	code := 0
	if runErr != nil {
		var ee *exec.ExitError
		if !errors.As(runErr, &ee) {
			_, _ = fmt.Fprintln(stderr, "issue-guard: cannot run tokenhound")
			return 0, false
		}
		code = ee.ExitCode()
	}
	// 0: nothing matched fail_on, 1: something did; both carry a report.
	if code != 0 && code != 1 {
		_, _ = fmt.Fprintf(stderr, "issue-guard: tokenhound scan exited %d\n", code)
		return 0, false
	}
	// Every finding counts, suppressed or not: an inline tokenhound:allow pasted
	// with the key must not hide it.
	var rep struct {
		Findings []json.RawMessage `json:"findings"`
	}
	if json.Unmarshal(out.Bytes(), &rep) != nil {
		_, _ = fmt.Fprintln(stderr, "issue-guard: tokenhound printed no JSON report")
		return 0, false
	}
	return len(rep.Findings), true
}
