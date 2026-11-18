package agenthook

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

// Entry is one hook TokenHound manages in an agent's settings: the agent event it
// runs on, the tool matcher (empty for events without one) and the arguments after
// the tokenhound command. A hook belongs to TokenHound when its command is a
// non-empty program followed by a space and Args, so a --command value or a moved
// binary is still recognised.
type Entry struct {
	Event   string
	Matcher string
	Args    string
	// Summary completes "added the <Event> hook that ..." in install output.
	Summary string
	// When completes "runs tokenhound <Args> ..." in the Already installed line.
	When string
	// Timeout is the hook's "timeout" in seconds, written after "command"; 0 writes
	// no timeout key (and leaves one the user set alone).
	Timeout int
}

// Event names of the Claude Code hooks TokenHound installs.
const (
	EventPreToolUse = "PreToolUse"
	EventSessionEnd = "SessionEnd"
)

// SessionEndTimeout is the timeout of the SessionEnd hook in seconds. Claude Code
// gives SessionEnd hooks 1.5 seconds unless a hook sets a longer timeout
// (docs/adr/0005-claude-code-session-end-hook.md); the run itself ends within 5.
const SessionEndTimeout = 10

// ClaudeCodeEntries are the hooks TokenHound installs in Claude Code settings: the
// PreToolUse check of proposed tool calls and the SessionEnd scan of the session's
// Claude Code files.
func ClaudeCodeEntries() []Entry {
	return []Entry{{
		Event:   EventPreToolUse,
		Matcher: "Bash|Write|Edit|MultiEdit|NotebookEdit|mcp__.*",
		Args:    "hook run --agent claude-code",
		Summary: "checks Bash, Write, Edit, MultiEdit, NotebookEdit and MCP calls for AI keys",
		When:    "before each tool call",
	}, {
		Event:   EventSessionEnd,
		Args:    "hook run --agent claude-code --event session-end",
		Timeout: SessionEndTimeout,
		Summary: "scans Claude Code settings and this session's transcript for new AI keys when a session ends",
		When:    "when a Claude Code session ends",
	}}
}

// WithoutEvent returns entries without the entries of event (for --no-session-scan).
func WithoutEvent(entries []Entry, event string) []Entry {
	var out []Entry
	for _, e := range entries {
		if e.Event != event {
			out = append(out, e)
		}
	}
	return out
}

// Owns reports whether command is this entry's TokenHound command.
func (e Entry) Owns(command string) bool {
	prog, ok := strings.CutSuffix(strings.TrimSpace(command), " "+e.Args)
	return ok && strings.TrimSpace(prog) != ""
}

// Kind is what install or uninstall did with one entry.
type Kind int

// Change kinds.
const (
	// Added: the entry was not there and a new hook group was appended.
	Added Kind = iota + 1
	// Updated: a TokenHound hook was rewritten in place (Field says what changed).
	Updated
	// Already: the entry is present with the same matcher and command.
	Already
	// Removed: uninstall removed the entry's TokenHound hooks.
	Removed
	// NotInstalled: uninstall found no TokenHound hook for the entry.
	NotInstalled
)

// Fields an Updated change can name.
const (
	FieldCommand   = "command"
	FieldMatcher   = "matcher"
	FieldTimeout   = "timeout"
	FieldDuplicate = "duplicate"
)

// Change is the outcome for one entry.
type Change struct {
	Entry Entry
	Kind  Kind
	// Field is set for Updated: FieldCommand, FieldMatcher, FieldTimeout or
	// FieldDuplicate (the first that applies, in this order).
	Field string
}

// Result is the outcome of one install or uninstall.
type Result struct {
	// Created: the settings file did not exist and was written.
	Created bool
	// Wrote: the file was written (false when nothing changed).
	Wrote   bool
	Changes []Change
}

// Problems a MalformedError can carry besides invalid JSON. They name settings keys,
// never values.
const (
	problemTopLevel = "the top level is not an object"
	problemHooks    = "hooks is not an object"
)

// MalformedError is a settings file TokenHound cannot change safely. Line and Col are
// set for invalid JSON; Problem is fixed text naming at most a settings key.
type MalformedError struct {
	Line, Col int
	Problem   string
}

func (e *MalformedError) Error() string { return "agenthook: malformed settings: " + e.Problem }

// Errors of reading and writing the settings file. They carry no file content and no
// foreign error text.
var (
	ErrRead  = errors.New("agenthook: the settings file cannot be read")
	ErrWrite = errors.New("agenthook: the settings file cannot be written")
)

// failWrite, when set by a test, replaces the write of the settings file.
var failWrite func() error

// Install adds every entry to the settings file at path, running command (the
// tokenhound program, already quoted) with the entry's Args. A missing file is created
// (mode 0600, its directory 0700). When every entry is already installed nothing is
// written. Errors are *MalformedError, ErrRead or ErrWrite; on error the file is
// unchanged.
func Install(path string, entries []Entry, command string) (Result, error) {
	doc, exists, err := load(path)
	if err != nil {
		return Result{}, err
	}
	res := Result{Created: !exists}
	changed := false
	for _, e := range entries {
		c, err := install(doc, e, command+" "+e.Args)
		if err != nil {
			return Result{}, err
		}
		res.Changes = append(res.Changes, c)
		changed = changed || c.Kind != Already
	}
	if !changed {
		res.Created = false
		return res, nil
	}
	if err := writeSettings(path, doc.render()); err != nil {
		return Result{}, err
	}
	res.Wrote = true
	return res, nil
}

// Uninstall removes every TokenHound hook of entries from the settings file at path,
// and the hook groups, event lists and hooks object it leaves empty. A missing file,
// or one without TokenHound hooks, is not written.
func Uninstall(path string, entries []Entry) (Result, error) {
	doc, exists, err := load(path)
	if err != nil {
		return Result{}, err
	}
	var res Result
	changed := false
	for _, e := range entries {
		kind := NotInstalled
		if exists {
			removed, err := uninstall(doc, e)
			if err != nil {
				return Result{}, err
			}
			if removed {
				kind, changed = Removed, true
			}
		}
		res.Changes = append(res.Changes, Change{Entry: e, Kind: kind})
	}
	if !changed {
		return res, nil
	}
	if err := writeSettings(path, doc.render()); err != nil {
		return Result{}, err
	}
	res.Wrote = true
	return res, nil
}

// load reads and parses the settings file. A missing file is an empty document.
func load(path string) (*document, bool, error) {
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return newDocument(), false, nil
	case err != nil:
		return nil, false, ErrRead
	}
	doc, err := parseDocument(data)
	var syn *syntaxError
	if errors.As(err, &syn) {
		return nil, true, &MalformedError{Line: syn.line, Col: syn.col}
	}
	if doc.root.kind != kindObject {
		return nil, true, &MalformedError{Problem: problemTopLevel}
	}
	return doc, true, nil
}

// eventList returns the hooks object and the event's list, either nil when absent.
// A hooks value that is not an object, or an event value that is not a list, is a
// *MalformedError.
func eventList(doc *document, event string) (hooks, list *node, err error) {
	_, hooks = doc.root.get("hooks")
	if hooks == nil {
		return nil, nil, nil
	}
	if hooks.kind != kindObject {
		return nil, nil, &MalformedError{Problem: problemHooks}
	}
	_, list = hooks.get(event)
	if list != nil && list.kind != kindArray {
		return nil, nil, &MalformedError{Problem: "hooks." + event + " is not a list"}
	}
	return hooks, list, nil
}

// slot is one TokenHound hook: the group index in the event list and the hook index in
// the group's hooks list.
type slot struct{ group, hook int }

// managed returns every TokenHound hook of e in list, in file order. Groups and hooks
// of another shape are not TokenHound's and are skipped.
func managed(list *node, e Entry) []slot {
	var out []slot
	if list == nil {
		return nil
	}
	for gi, g := range list.elems {
		hooks := groupHooks(g)
		if hooks == nil {
			continue
		}
		for hi, h := range hooks.elems {
			if h.kind != kindObject {
				continue
			}
			_, c := h.get("command")
			if cmd, ok := c.str(); ok && e.Owns(cmd) {
				out = append(out, slot{gi, hi})
			}
		}
	}
	return out
}

// groupHooks returns a group's hooks list, or nil when the group has another shape.
func groupHooks(g *node) *node {
	if g.kind != kindObject {
		return nil
	}
	_, hooks := g.get("hooks")
	if hooks == nil || hooks.kind != kindArray {
		return nil
	}
	return hooks
}

// matcherOf returns a group's matcher ("" when absent).
func matcherOf(g *node) string {
	_, m := g.get("matcher")
	s, _ := m.str()
	return s
}

// numberNode is a new integer scalar.
func numberNode(n int) *node { return &node{kind: kindScalar, raw: []byte(strconv.Itoa(n))} }

// timeoutOK reports whether hook has the timeout e wants: any (or none) when e sets
// none, else a number equal to e.Timeout.
func timeoutOK(hook *node, e Entry) bool {
	if e.Timeout <= 0 {
		return true
	}
	_, t := hook.get("timeout")
	if t == nil || t.kind != kindScalar {
		return false
	}
	var v float64
	if json.Unmarshal(t.raw, &v) != nil {
		return false
	}
	return v == float64(e.Timeout)
}

// newGroup is the hook group TokenHound appends for e.
func newGroup(e Entry, command string) *node {
	hook := objectNode(field{"type", stringNode("command")}, field{"command", stringNode(command)})
	if e.Timeout > 0 {
		hook.set("timeout", numberNode(e.Timeout))
	}
	hooks := &node{kind: kindArray, elems: []*node{hook}}
	if e.Matcher == "" {
		return objectNode(field{"hooks", hooks})
	}
	return objectNode(field{"matcher", stringNode(e.Matcher)}, field{"hooks", hooks})
}

// install adds or updates e in doc; command is the full hook command.
func install(doc *document, e Entry, command string) (Change, error) {
	hooks, list, err := eventList(doc, e.Event)
	if err != nil {
		return Change{}, err
	}
	slots := managed(list, e)
	if len(slots) == 0 {
		if hooks == nil {
			hooks = &node{kind: kindObject}
			doc.root.set("hooks", hooks)
		}
		if list == nil {
			list = &node{kind: kindArray}
			hooks.set(e.Event, list)
		}
		list.elems = append(list.elems, newGroup(e, command))
		list.dirty, hooks.dirty, doc.root.dirty = true, true, true
		return Change{Entry: e, Kind: Added}, nil
	}
	first := slots[0]
	group := list.elems[first.group]
	gh := groupHooks(group)
	hook := gh.elems[first.hook]
	_, c := hook.get("command")
	current, _ := c.str()
	cmdOK, matcherOK, timeOK := current == command, matcherOf(group) == e.Matcher, timeoutOK(hook, e)
	if cmdOK && matcherOK && timeOK && len(slots) == 1 {
		return Change{Entry: e, Kind: Already}, nil
	}
	// Later duplicates go first, from the end, so the indices of the first stay valid.
	for i := len(slots) - 1; i >= 1; i-- {
		removeHook(list, slots[i])
	}
	what := FieldDuplicate
	if !timeOK {
		what = FieldTimeout
	}
	if !matcherOK {
		what = FieldMatcher
	}
	if !cmdOK {
		what = FieldCommand
	}
	switch {
	case !matcherOK && len(gh.elems) > 1:
		// The group is shared with other hooks: leave their matcher alone and move
		// TokenHound's hook to a group of its own.
		removeHook(list, first)
		list.elems = append(list.elems, newGroup(e, command))
	default:
		if !cmdOK {
			hook.set("command", stringNode(command))
		}
		if !timeOK {
			hook.set("timeout", numberNode(e.Timeout))
		}
		if !matcherOK {
			if e.Matcher == "" {
				i, _ := group.get("matcher")
				group.del(i)
			} else {
				group.set("matcher", stringNode(e.Matcher))
			}
		}
		gh.dirty, group.dirty = true, true
	}
	list.dirty, hooks.dirty, doc.root.dirty = true, true, true
	return Change{Entry: e, Kind: Updated, Field: what}, nil
}

// removeHook removes one TokenHound hook, and its group when that leaves the group's
// hooks list empty.
func removeHook(list *node, s slot) {
	g := list.elems[s.group]
	gh := groupHooks(g)
	gh.del(s.hook)
	g.dirty = true
	if len(gh.elems) == 0 {
		list.del(s.group)
	}
	list.dirty = true
}

// uninstall removes every TokenHound hook of e, then the event list and the hooks
// object when that leaves them empty. It reports whether anything was removed.
func uninstall(doc *document, e Entry) (bool, error) {
	hooks, list, err := eventList(doc, e.Event)
	if err != nil {
		return false, err
	}
	slots := managed(list, e)
	if len(slots) == 0 {
		return false, nil
	}
	for i := len(slots) - 1; i >= 0; i-- {
		removeHook(list, slots[i])
	}
	hooks.dirty, doc.root.dirty = true, true
	if len(list.elems) == 0 {
		i, _ := hooks.get(e.Event)
		hooks.del(i)
		if len(hooks.members) == 0 {
			i, _ := doc.root.get("hooks")
			doc.root.del(i)
		}
	}
	return true, nil
}
