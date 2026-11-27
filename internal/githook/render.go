package githook

import "strings"

// Fixed one-line messages of the install and uninstall verbs (UX-DR13).
const (
	// NotRepoLine: the working directory is outside a git work tree (exit 2).
	NotRepoLine = "Not in a git repo: no git hook installed."
	// NoGitLine: git is not on PATH (exit 2).
	NoGitLine = "git not found: install git to install a git hook"
)

// ChainedTakenLine is the one line printed for a *ChainedTakenError (exit 2).
func ChainedTakenLine(e *ChainedTakenError) string {
	return "Cannot chain " + e.Hook + ": " + e.Chained + " already exists. Move one of them, then install again."
}

// UndoLine is the last line of an install that changed files.
func UndoLine(t Target) string { return "Undo: tokenhound hook uninstall " + t.Flag() }

// InstallLines renders an install Result: one line per file changed then the Undo
// line, the "Already installed" line, or the manager's snippet with its file.
func InstallLines(res Result) []string {
	t := res.Target
	if m := res.Manager; m != nil {
		where := "Add this to " + m.File + ":"
		if strings.Count(m.Snippet, "\n") == 1 {
			where = "Add this line to " + m.File + ":"
		}
		return append([]string{m.Name + " manages this repo's git hooks. " + where},
			strings.Split(strings.TrimSuffix(m.Snippet, "\n"), "\n")...)
	}
	if res.AlreadyInstalled {
		return []string{"Already installed: " + res.Hook + " runs " + t.Command() + "."}
	}
	var lines []string
	for _, c := range res.Changes {
		runs := "runs " + t.Command() + " before each " + t.event() + "."
		if c.Chained {
			runs = "runs your hook, then " + t.Command() + "."
		}
		switch c.Kind {
		case Wrote:
			lines = append(lines, "Wrote "+c.Path+": "+runs)
		case Updated:
			lines = append(lines, "Updated "+c.Path+": "+runs)
			if c.Outdated {
				lines = append(lines, "The earlier hook let the "+t.event()+" through when tokenhound was not on PATH; this one blocks it.")
			}
		case Moved:
			lines = append(lines, "Moved "+c.Path+" to "+c.To+": it still runs first.")
		}
	}
	return append(lines, UndoLine(t))
}

// UninstallLines renders an uninstall Result: one line per file changed, or "Not
// installed".
func UninstallLines(res Result) []string {
	if res.NotInstalled {
		return []string{"Not installed: no TokenHound hook at " + res.Hook + "."}
	}
	var lines []string
	for _, c := range res.Changes {
		switch c.Kind {
		case Removed:
			lines = append(lines, "Removed "+c.Path+": tokenhound no longer runs before each "+res.Target.event()+".")
		case Restored:
			lines = append(lines, "Restored "+c.To+" from "+c.Path+": your hook runs as before.")
		}
	}
	return lines
}
