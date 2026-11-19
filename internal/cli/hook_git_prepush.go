package cli

import (
	"bufio"
	"errors"
	"io"
	"strings"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// flagPrePush is the scan flag the git pre-push hook runs.
const flagPrePush = "pre-push"

// The pre-commit framework's pre-push range. When set, standard input is not read.
const (
	envPreCommitFrom = "PRE_COMMIT_FROM_REF"
	envPreCommitTo   = "PRE_COMMIT_TO_REF"
)

// maxPrePushInput bounds the pre-push lines read from standard input (a mirror or
// tag-heavy push sends one line per ref).
const maxPrePushInput = 64 << 20

// maxPrePushLine bounds one pre-push line.
const maxPrePushLine = 1 << 20

// errNothingPushed: --pre-push found no commit to scan (no input, or deletions only).
// `scan` treats it as a clean run with no output; baseline and fix report it.
var errNothingPushed = &usageError{msg: "--pre-push found no pushed commits to scan"}

// Usage errors of --pre-push. They never echo the input lines.
var (
	errPrePushLine = &usageError{msg: "--pre-push: each input line must be <local ref> <local sha> <remote ref> <remote sha>"}
	errPrePushEnv  = &usageError{msg: "--pre-push: set both " + envPreCommitFrom + " and " + envPreCommitTo + ", or neither"}
)

// pushRange is one pushed ref: the commits of local not reachable from remote. An
// empty remote is a new branch (local minus refs/remotes/*).
type pushRange struct {
	local, remote string
}

// prePushSources builds the History sources of the pushed ranges of the repository
// at path, from PRE_COMMIT_FROM_REF/PRE_COMMIT_TO_REF or from git's pre-push lines on
// standard input. It also records the fallback sources scanOnly reruns once when a
// remote commit is unknown here.
func (a *app) prePushSources(path string) ([]tokenhound.Source, error) {
	a.scan.prePushFallback = nil
	from, _ := a.deps.lookupEnv(envPreCommitFrom)
	to, _ := a.deps.lookupEnv(envPreCommitTo)
	if from != "" || to != "" {
		if from == "" || to == "" {
			return nil, errPrePushEnv
		}
		return []tokenhound.Source{tokenhound.History(path, tokenhound.HistoryOptions{Since: from, Until: to})}, nil
	}
	ranges, err := parsePrePush(a.deps.stdin)
	if err != nil {
		return nil, err
	}
	if len(ranges) == 0 {
		return nil, errNothingPushed
	}
	var sources, fallback []tokenhound.Source
	update := false
	for _, r := range ranges {
		newBranch := tokenhound.History(path, tokenhound.HistoryOptions{Until: r.local, ExcludeRemotes: true})
		fallback = append(fallback, newBranch)
		if r.remote == "" {
			sources = append(sources, newBranch)
			continue
		}
		update = true
		sources = append(sources, tokenhound.History(path, tokenhound.HistoryOptions{Since: r.remote, Until: r.local}))
	}
	if update {
		a.scan.prePushFallback = fallback
	}
	return sources, nil
}

// parsePrePush reads git's pre-push lines from r: "<local ref> <local sha> <remote
// ref> <remote sha>", each sha 40 or 64 hex characters. A deletion (local sha all
// zeros) gives no range; a new branch (remote sha all zeros) gives an empty remote.
// Empty lines are skipped; anything else is errPrePushLine.
func parsePrePush(r io.Reader) ([]pushRange, error) {
	if r == nil {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(r, maxPrePushInput+1))
	if err != nil || len(data) > maxPrePushInput {
		return nil, errPrePushLine
	}
	var out []pushRange
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	sc.Buffer(make([]byte, 0, 4096), maxPrePushLine)
	for sc.Scan() {
		line := strings.TrimSuffix(sc.Text(), "\r")
		if line == "" {
			continue
		}
		f := strings.Split(line, " ")
		if len(f) != 4 || f[0] == "" || f[2] == "" || !isSHA(f[1]) || !isSHA(f[3]) {
			return nil, errPrePushLine
		}
		local, remote := f[1], f[3]
		if zeroSHA(local) {
			continue // a deletion pushes no commit
		}
		if zeroSHA(remote) {
			remote = ""
		}
		out = append(out, pushRange{local: local, remote: remote})
	}
	if sc.Err() != nil {
		return nil, errPrePushLine
	}
	return out, nil
}

// isSHA reports whether s is a full object id: 40 (SHA-1) or 64 (SHA-256) hex.
func isSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range []byte(s) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func zeroSHA(s string) bool { return strings.Trim(s, "0") == "" }

// prePushRefError is the usage error of a pushed range that does not resolve.
func (a *app) prePushRefError() error {
	if v, _ := a.deps.lookupEnv(envPreCommitFrom); v != "" {
		return &usageError{msg: "--pre-push: " + envPreCommitFrom + " or " + envPreCommitTo + " is not a commit in this repository"}
	}
	return &usageError{msg: "--pre-push: a pushed commit is not in this repository"}
}

// isInvalidRef reports whether err is the public invalid ref error.
func isInvalidRef(err error) bool { return errors.Is(err, tokenhound.ErrInvalidRef) }
