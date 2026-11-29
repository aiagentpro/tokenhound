package agenthook

import (
	"strconv"
	"strings"
)

// Fixed one-line messages of the Claude Code install verbs.
const (
	// NotFoundLine: no Claude Code on this machine and no --force (exit 2).
	NotFoundLine = "Claude Code not found: no hook installed."
	// NotRepoLine: --project outside a git work tree (exit 2).
	NotRepoLine = "Not in a git repo: no Claude Code project hook installed."
	// NotOnPathLine: the running binary is in a package runner cache and no other
	// tokenhound is on PATH, so the hook runs the bare name (stderr, exit 0).
	NotOnPathLine = "Warning: tokenhound is not on PATH; install it so the hook keeps working"
	// RunnerLinePrefix starts the line naming the package runner command the hook runs
	// when tokenhound itself is not on PATH (stdout, exit 0).
	RunnerLinePrefix = "The hook runs tokenhound through its package runner: "
)

// Target names a settings file in output.
type Target struct {
	// File is the display path, forward slashes ("~/.claude/settings.json").
	File string
	// Where is File with any qualifier, for install lines (".claude/settings.json
	// (project settings in this repo)"); File when empty.
	Where string
	// Undo is the command that removes the hooks again.
	Undo string
}

func (t Target) where() string {
	if t.Where != "" {
		return t.Where
	}
	return t.File
}

// InstallLines renders an install Result: one line for the file changed then the
// Undo line, or one Already installed line per entry when nothing changed.
func InstallLines(t Target, res Result) []string {
	var parts []string
	for _, c := range res.Changes {
		ev := c.Entry.Event
		switch {
		case c.Kind == Added:
			parts = append(parts, "added the "+ev+" hook that "+c.Entry.Summary)
		case c.Kind == Updated && c.Field == FieldCommand:
			parts = append(parts, "updated the "+ev+" hook command")
		case c.Kind == Updated && c.Field == FieldMatcher:
			parts = append(parts, "updated the "+ev+" hook matcher")
		case c.Kind == Updated && c.Field == FieldTimeout:
			parts = append(parts, "updated the "+ev+" hook timeout")
		case c.Kind == Updated:
			parts = append(parts, "removed duplicate "+ev+" hooks")
		}
	}
	if len(parts) == 0 {
		var lines []string
		for _, c := range res.Changes {
			lines = append(lines, "Already installed: "+t.where()+" runs "+Program+" "+c.Entry.Args+" "+c.Entry.When+".")
		}
		return lines
	}
	verb := "Updated "
	if res.Created {
		verb = "Wrote "
	}
	return []string{verb + t.where() + ": " + strings.Join(parts, "; ") + ".", "Undo: " + t.Undo}
}

// UninstallLines renders an uninstall Result: one line per entry removed, or Not
// installed.
func UninstallLines(t Target, res Result) []string {
	var lines []string
	for _, c := range res.Changes {
		if c.Kind == Removed {
			lines = append(lines, "Removed the TokenHound "+c.Entry.Event+" hook from "+t.File+".")
		}
	}
	if len(lines) == 0 {
		return []string{"Not installed: no TokenHound hook in " + t.File + "."}
	}
	return lines
}

// MalformedLine is the one line printed for a *MalformedError (exit 2). It names the
// file and a position or a settings key, never file content.
func MalformedLine(file string, e *MalformedError) string {
	problem := e.Problem
	if problem == "" {
		problem = "not valid JSON (line " + strconv.Itoa(e.Line) + ", column " + strconv.Itoa(e.Col) + ")"
	}
	return "Cannot change " + file + ": " + problem + ". Fix the file, then run again."
}
