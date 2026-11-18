// Package ignore holds the parts of the ignore grammar (docs/schema/ignore.v1.md)
// that both the config resolver and the suppress stage need: rule validation and the
// forward-slash glob matcher. It imports only the standard library and model.
package ignore

import (
	"errors"
	"path"
	"regexp"
	"strings"
	"unicode"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Validation messages. They never contain the rule value.
const (
	MsgEmpty       = "value is empty"
	MsgBadID       = "id must be th_ followed by 16 lowercase hex characters"
	MsgBadDetector = "detector id must not contain whitespace"
	MsgBadLine     = "line must be a positive decimal integer"
	MsgAbsolute    = "path must be relative"
	MsgParent      = "path must not contain a .. segment"
	MsgBadGlob     = "invalid glob"
	MsgBadKind     = "unknown rule kind"
	MsgBadScope    = "unknown rule scope"
	MsgBadMachine  = "machine path must start with ~/"
	MsgBackslash   = "path must use forward slashes"
	MsgBadSegment  = "path must not contain empty or . segments"
)

// Validation errors.
var (
	ErrEmpty       = errors.New(MsgEmpty)
	ErrBadID       = errors.New(MsgBadID)
	ErrBadDetector = errors.New(MsgBadDetector)
	ErrBadLine     = errors.New(MsgBadLine)
	ErrAbsolute    = errors.New(MsgAbsolute)
	ErrParent      = errors.New(MsgParent)
	ErrBadGlob     = errors.New(MsgBadGlob)
	ErrBadKind     = errors.New(MsgBadKind)
	ErrBadScope    = errors.New(MsgBadScope)
	ErrBadMachine  = errors.New(MsgBadMachine)
	ErrBackslash   = errors.New(MsgBackslash)
	ErrBadSegment  = errors.New(MsgBadSegment)
)

// messages maps each validation error to its message.
var messages = []struct {
	err error
	msg string
}{
	{ErrEmpty, MsgEmpty}, {ErrBadID, MsgBadID}, {ErrBadDetector, MsgBadDetector}, {ErrBadLine, MsgBadLine},
	{ErrAbsolute, MsgAbsolute}, {ErrParent, MsgParent}, {ErrBadGlob, MsgBadGlob}, {ErrBadKind, MsgBadKind},
	{ErrBadScope, MsgBadScope}, {ErrBadMachine, MsgBadMachine}, {ErrBackslash, MsgBackslash},
	{ErrBadSegment, MsgBadSegment},
}

// Message returns the fixed message of a validation error without reading error
// text (AD-3), or "invalid rule" for any other error.
func Message(err error) string {
	for _, m := range messages {
		if errors.Is(err, m.err) {
			return m.msg
		}
	}
	return "invalid rule"
}

var idRe = regexp.MustCompile(`^th_[0-9a-f]{16}$`)

// ValidID reports whether id is a finding id.
func ValidID(id string) bool { return idRe.MatchString(id) }

// CheckPath checks the forward-slash path or glob p of a path or loc rule: not empty,
// relative (no leading "/" and no drive letter), no ".." segment, and (for a glob)
// every segment a valid path.Match pattern. A backslash is rejected: on every OS
// patterns use forward slashes, and a backslash would be read as a glob escape.
func CheckPath(p string, glob bool) error {
	switch {
	case p == "":
		return ErrEmpty
	case strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) || hasDrive(p):
		return ErrAbsolute
	case strings.Contains(p, `\`):
		return ErrBackslash
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return ErrParent
		}
		if glob && seg != "**" {
			if _, err := path.Match(seg, ""); err != nil {
				return ErrBadGlob
			}
		}
	}
	return nil
}

// checkSegments rejects empty and "." segments, which a rule pattern never matches
// (Location paths are clean). Only a path glob may end in one "/", which Compile
// turns into "/**". Parsed files clean their patterns before this check.
func checkSegments(p string, glob bool) error {
	segs := strings.Split(p, "/")
	for i, seg := range segs {
		if seg == "." || (seg == "" && (!glob || i != len(segs)-1 || i == 0)) {
			return ErrBadSegment
		}
	}
	return nil
}

func hasDrive(p string) bool {
	return len(p) >= 2 && p[1] == ':' && (p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z')
}

// Check validates a rule built by a parser or a library caller.
func Check(r model.IgnoreRule) error {
	if !r.Scope.Valid() {
		return ErrBadScope
	}
	switch r.Kind {
	case model.IgnoreID:
		if !ValidID(r.Pattern) {
			return ErrBadID
		}
	case model.IgnoreDetector:
		if r.Pattern == "" {
			return ErrEmpty
		}
		if strings.ContainsFunc(r.Pattern, unicode.IsSpace) {
			return ErrBadDetector
		}
	case model.IgnorePath, model.IgnoreLoc:
		glob := r.Kind == model.IgnorePath
		p := r.Pattern
		if r.Scope == model.IgnoreScopeMachine {
			rest, ok := strings.CutPrefix(p, "~/")
			if !ok {
				return ErrBadMachine
			}
			p = rest
		}
		if err := CheckPath(p, glob); err != nil {
			return err
		}
		if err := checkSegments(p, glob); err != nil {
			return err
		}
		if !glob && r.Line <= 0 {
			return ErrBadLine
		}
	default:
		return ErrBadKind
	}
	return nil
}

// Glob is a compiled forward-slash glob: "**" is zero or more segments, other
// segments are path.Match patterns. Matching is case-sensitive on every OS.
type Glob struct{ segs []string }

// Compile compiles a glob checked by CheckPath. A trailing "/" means "/**".
func Compile(p string) (Glob, error) {
	if strings.HasSuffix(p, "/") {
		p += "**"
	}
	if err := CheckPath(p, true); err != nil {
		return Glob{}, err
	}
	return Glob{segs: strings.Split(p, "/")}, nil
}

// Match reports whether the forward-slash path name matches the glob. It runs in
// O(len(pattern) * len(name)) time: every (pattern, name) position is tried once, so
// many "**" segments from an untrusted ignore file cannot backtrack exponentially.
func (g Glob) Match(name string) bool {
	m := matcher{pat: g.segs, name: strings.Split(name, "/")}
	m.seen = make([]bool, (len(m.pat)+1)*(len(m.name)+1))
	return m.match(0, 0)
}

type matcher struct {
	pat, name []string
	seen      []bool // (pi, ni) pairs already tried and failed
}

func (m *matcher) match(pi, ni int) bool {
	k := pi*(len(m.name)+1) + ni
	if m.seen[k] {
		return false
	}
	m.seen[k] = true
	if pi == len(m.pat) {
		return ni == len(m.name)
	}
	if m.pat[pi] == "**" {
		for j := ni; j <= len(m.name); j++ {
			if m.match(pi+1, j) {
				return true
			}
		}
		return false
	}
	if ni == len(m.name) {
		return false
	}
	if ok, err := path.Match(m.pat[pi], m.name[ni]); err != nil || !ok {
		return false
	}
	return m.match(pi+1, ni+1)
}
