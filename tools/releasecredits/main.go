// Command releasecredits prints the "Registry contributors" block of the release
// notes from GitHub pull request JSON.
//
// The input is what `gh api` returns for the merged pull requests that touched
// registry/ since the previous tag: one or more JSON arrays of pull request objects
// (as `gh api --paginate` or several concatenated calls produce), or single objects.
// Unmerged pull requests (no merged_at), the dev-to-main integration PR and
// release-please PRs (head ref "dev" or "release-please--*"), bots (user type "Bot" or
// a login ending in "[bot]") and logins that are not valid GitHub handles are skipped. Handles are
// deduplicated case-insensitively and sorted. With no contributor it prints nothing.
//
// Usage: go run ./tools/releasecredits [file]   (reads stdin without a file)
//
// Exit codes: 0 done, 2 the input cannot be read or is not pull request JSON.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
)

// handle matches a GitHub login, so nothing else can reach the release notes.
var handle = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9]|-[A-Za-z0-9]){0,38}$`)

// pull is the part of a GitHub pull request object the credits need.
type pull struct {
	Number   int     `json:"number"`
	MergedAt *string `json:"merged_at"`
	User     *struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"user"`
	Head struct {
		Ref string `json:"ref"`
	} `json:"head"`
}

// releaseBranch reports whether a head ref is the dev-to-main integration PR or a
// release-please PR, which carry other people's work and credit nobody.
func releaseBranch(ref string) bool {
	return ref == "dev" || strings.HasPrefix(ref, "release-please--")
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	in := stdin
	switch len(args) {
	case 0:
	case 1:
		f, err := os.Open(args[0])
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "releasecredits: cannot read %s\n", args[0])
			return 2
		}
		defer func() { _ = f.Close() }()
		in = f
	default:
		_, _ = fmt.Fprintln(stderr, "usage: releasecredits [pulls.json]")
		return 2
	}
	pulls, err := decode(in)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "releasecredits: input is not GitHub pull request JSON")
		return 2
	}
	_, _ = fmt.Fprint(stdout, render(contributors(pulls)))
	return 0
}

// decode reads a stream of JSON values, each an array of pull requests or one pull
// request.
func decode(r io.Reader) ([]pull, error) {
	dec := json.NewDecoder(r)
	var all []pull
	for {
		var raw json.RawMessage
		err := dec.Decode(&raw)
		if errors.Is(err, io.EOF) {
			return all, nil
		}
		if err != nil {
			return nil, err
		}
		raw = bytes.TrimSpace(raw)
		switch {
		case len(raw) > 0 && raw[0] == '[':
			var ps []pull
			if err := json.Unmarshal(raw, &ps); err != nil {
				return nil, err
			}
			all = append(all, ps...)
		case len(raw) > 0 && raw[0] == '{':
			var p pull
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			all = append(all, p)
		default:
			return nil, errors.New("unexpected JSON value")
		}
	}
}

// contributors returns the sorted, deduplicated handles of the human authors of
// merged pull requests.
func contributors(pulls []pull) []string {
	seen := map[string]string{}
	for _, p := range pulls {
		if p.MergedAt == nil || *p.MergedAt == "" || p.User == nil || releaseBranch(p.Head.Ref) {
			continue
		}
		login := p.User.Login
		if strings.EqualFold(p.User.Type, "Bot") || strings.HasSuffix(login, "[bot]") || !handle.MatchString(login) {
			continue
		}
		key := strings.ToLower(login)
		if _, ok := seen[key]; !ok {
			seen[key] = login
		}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = seen[k]
	}
	return out
}

// render returns the Markdown block, or "" with no contributor.
func render(handles []string) string {
	if len(handles) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("### Registry contributors\n\n")
	b.WriteString("Thanks to everyone who improved the provider registry in this release:\n\n")
	for _, h := range handles {
		b.WriteString("- @" + h + "\n")
	}
	return b.String()
}
