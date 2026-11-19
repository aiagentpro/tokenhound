package hook

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"unicode/utf16"
	"unicode/utf8"

	iconfig "github.com/aiagentpro/tokenhound/internal/config"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// State files of the Claude Code session-end scan. They live in the user tier,
// <user config dir>/tokenhound/state/, never in a repository.
const (
	// BaselineStateFile is the baseline v1 file (docs/schema/baseline.v1.json) of the
	// keys the session-end scan already reported.
	BaselineStateFile = "claude-code-baseline.json"
	// LastSessionFile holds the redacted new findings of the session-end scans and the
	// warning codes of the last run; it drives the reminder on the meta line of
	// tokenhound and tokenhound agents.
	LastSessionFile = "last-session-findings.json"
	// LastSessionSchemaVersion is the schema_version of LastSessionFile.
	LastSessionSchemaVersion = 1
)

// Modes of the state directory and files: they name keys (redacted) and locations.
const (
	stateDirMode  os.FileMode = 0o700
	stateFileMode os.FileMode = 0o600
	// maxStateBytes bounds a state file read.
	maxStateBytes = 16 << 20
)

// ErrState is a state file that exists but cannot be read or parsed, or one that
// cannot be written. It carries no file content and no foreign error text.
var ErrState = errors.New("hook: session state file invalid")

// StateDir is the state directory under the user config directory dir.
func StateDir(dir string) string { return filepath.Join(dir, "tokenhound", "state") }

// LastSession is the content of LastSessionFile. It holds only ids, provider ids,
// statuses, redacted keys and display locations, never a key.
type LastSession struct {
	SchemaVersion int              `json:"schema_version"`
	SessionID     string           `json:"session_id"`
	ScannedAt     string           `json:"scanned_at"`
	Findings      []SessionFinding `json:"findings"`
	Warnings      []string         `json:"warnings"`
}

// SessionFinding is one new finding of a session-end scan.
type SessionFinding struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Status   string `json:"status"`
	Redacted string `json:"redacted"`
	Location string `json:"location"`
}

// findingID is the shape of a finding id.
var findingID = regexp.MustCompile(`^th_[0-9a-f]{16}$`)

// readState reads a state file. A missing file gives (nil, nil).
func readState(dir, name string) ([]byte, error) {
	f, err := os.Open(filepath.Join(dir, name))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, ErrState
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxStateBytes {
		return nil, ErrState
	}
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(f); err != nil {
		return nil, ErrState
	}
	return buf.Bytes(), nil
}

// ReadLastSession reads LastSessionFile in dir. ok is false when the file is
// missing; a file that cannot be parsed, or holds a malformed id, is ErrState.
func ReadLastSession(dir string) (ls LastSession, ok bool, err error) {
	data, err := readState(dir, LastSessionFile)
	if err != nil {
		return LastSession{}, false, err
	}
	if data == nil {
		return LastSession{}, false, nil
	}
	if json.Unmarshal(data, &ls) != nil || ls.SchemaVersion != LastSessionSchemaVersion {
		return LastSession{}, false, ErrState
	}
	for _, f := range ls.Findings {
		if !findingID.MatchString(f.ID) {
			return LastSession{}, false, ErrState
		}
	}
	return ls, true, nil
}

// WriteLastSession writes ls to LastSessionFile in dir (atomically, mode 0600).
func WriteLastSession(dir string, ls LastSession) error {
	ls.SchemaVersion = LastSessionSchemaVersion
	if ls.Findings == nil {
		ls.Findings = []SessionFinding{}
	}
	if ls.Warnings == nil {
		ls.Warnings = []string{}
	}
	return writeState(dir, LastSessionFile, ls)
}

// ReadStateBaseline reads BaselineStateFile in dir. A missing file gives (nil, nil);
// one that is not a valid baseline v1 is ErrState.
func ReadStateBaseline(dir string) (*tokenhound.Baseline, error) {
	data, err := readState(dir, BaselineStateFile)
	if err != nil || data == nil {
		return nil, err
	}
	b, iss := iconfig.ParseBaseline(data, BaselineStateFile)
	if len(iss) > 0 || b == nil {
		return nil, ErrState
	}
	return b, nil
}

// WriteStateBaseline writes b to BaselineStateFile in dir, encoded as tokenhound
// baseline writes it.
func WriteStateBaseline(dir string, b tokenhound.Baseline) error {
	return writeState(dir, BaselineStateFile, b)
}

// MergeBaseline is prev (nil for none) united with the unsuppressed findings of rep,
// sorted by id: a key once seen stays known, so a partial scan never makes it new
// again.
func MergeBaseline(prev *tokenhound.Baseline, rep *tokenhound.Report) tokenhound.Baseline {
	b := tokenhound.Baseline{SchemaVersion: tokenhound.BaselineSchemaVersion, Findings: []tokenhound.BaselineFinding{}}
	seen := map[string]bool{}
	if prev != nil {
		b.ToolVersion, b.RegistrySnapshot = prev.ToolVersion, prev.RegistrySnapshot
		for _, f := range prev.Findings {
			if !seen[f.ID] {
				seen[f.ID] = true
				b.Findings = append(b.Findings, f)
			}
		}
	}
	if rep != nil {
		b.ToolVersion, b.RegistrySnapshot = rep.Meta.ToolVersion, rep.Meta.RegistrySnapshot
		for _, f := range rep.Findings {
			if f.Suppressed || seen[f.ID] {
				continue
			}
			seen[f.ID] = true
			b.Findings = append(b.Findings, tokenhound.BaselineFinding{ID: f.ID, Provider: f.Provider, Detector: f.Detector, Redacted: f.Redacted})
		}
	}
	slices.SortFunc(b.Findings, func(x, y tokenhound.BaselineFinding) int { return cmp.Compare(x.ID, y.ID) })
	return b
}

// PendingFindings returns the findings of LastSessionFile in dir; nil when the file
// is missing or cannot be read (the reminder is silent on read errors).
func PendingFindings(dir string) []SessionFinding {
	ls, ok, err := ReadLastSession(dir)
	if err != nil || !ok {
		return nil
	}
	return ls.Findings
}

// KeepPending drops from LastSessionFile in dir every finding for which keep is
// false (keep sees the stored finding: id and display location), rewriting the file only when something was dropped. It returns how many
// findings remain. A missing or unreadable file is left alone (0); the file is never
// created.
func KeepPending(dir string, keep func(f SessionFinding) bool) int {
	ls, ok, err := ReadLastSession(dir)
	if err != nil || !ok {
		return 0
	}
	kept := slices.DeleteFunc(slices.Clone(ls.Findings), func(f SessionFinding) bool { return !keep(f) })
	if len(kept) != len(ls.Findings) {
		ls.Findings = kept
		_ = WriteLastSession(dir, ls) // the reminder is best effort
	}
	return len(kept)
}

// writeState writes v as two-space indented ASCII JSON to name in dir through a
// temporary file and a rename: dir 0700, file 0600.
func writeState(dir, name string, v any) error {
	data, err := encodeState(v)
	if err != nil {
		return ErrState
	}
	if dir == "" {
		return ErrState
	}
	if err := os.MkdirAll(dir, stateDirMode); err != nil {
		return ErrState
	}
	// A directory made by someone else keeps its mode on MkdirAll; tighten it.
	_ = os.Chmod(dir, stateDirMode)
	f, err := os.CreateTemp(dir, "."+name+".tokenhound-*")
	if err != nil {
		return ErrState
	}
	tmp := f.Name()
	fail := func() error {
		_ = f.Close()
		_ = os.Remove(tmp)
		return ErrState
	}
	if _, err := f.Write(data); err != nil {
		return fail()
	}
	if err := f.Chmod(stateFileMode); err != nil {
		return fail()
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return ErrState
	}
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
		_ = os.Remove(tmp)
		return ErrState
	}
	return nil
}

// encodeState encodes v as tokenhound baseline writes JSON: two-space indent, no HTML
// escaping, a trailing newline, and every non-ASCII rune as a \u escape.
func encodeState(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	b := buf.Bytes()
	out := make([]byte, 0, len(b))
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		b = b[size:]
		switch {
		case r < utf8.RuneSelf:
			out = append(out, byte(r))
		case r > 0xFFFF:
			r1, r2 := utf16.EncodeRune(r)
			out = fmt.Appendf(out, `\u%04x\u%04x`, r1, r2)
		default:
			out = fmt.Appendf(out, `\u%04x`, r)
		}
	}
	return out, nil
}
