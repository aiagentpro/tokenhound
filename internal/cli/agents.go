package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/aiagentpro/tokenhound/internal/gitx"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// Text of the bare command outside a git repository.
const (
	notInRepoNote  = "Not in a git repo: scanned this machine's agent surfaces only."
	repoNotScanned = "repo not scanned"
)

// agentStatusWords are the words of the "Agents checked" table.
var agentStatusWords = map[string]string{
	tokenhound.SurfaceFound:        "found",
	tokenhound.SurfaceNotInstalled: "not installed",
	tokenhound.SurfaceUnreadable:   "unreadable",
	tokenhound.SurfaceNotVisited:   "not visited",
}

func (a *app) agentsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agents",
		Short: "Scan this machine's coding agent files and list which agents were checked",
		Long: "Scan the files coding agents keep in your home directory (Claude Code, Codex,\n" +
			"Cursor, shell histories, .npmrc and similar) for leaked AI keys. No repository and\n" +
			"no git history is read.\n\n" +
			"The output starts with an \"Agents checked\" table that lists every agent as\n" +
			"found, not installed or unreadable, so a missing agent never looks like a clean\n" +
			"result; --format json carries the same list as surfaces_checked.\n\n" +
			"Exit codes are those of scan.",
		Args:        noArgs,
		Annotations: map[string]string{formatsAnnotation: reportFormats},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.runAgents(cmd)
		},
	}
	a.addScanFlags(cmd.Flags(), false)
	return cmd
}

// runAgents scans the machine surfaces only.
func (a *app) runAgents(cmd *cobra.Command) error {
	opts := a.opts
	opts.Sources = []tokenhound.Source{tokenhound.MachineSurfaces()}
	return a.execute(cmd, opts, "", func(rep *tokenhound.Report) error {
		reg, err := a.loadRegistry()
		if err != nil {
			return err
		}
		names := map[string]string{}
		for _, s := range reg.Surfaces() {
			names[s.ID] = s.Name
		}
		a.preamble = agentsTable(rep.SurfacesChecked, names)
		a.remindSession(rep)
		return nil
	})
}

// agentsTable renders the "Agents checked" table followed by a blank line.
func agentsTable(checked []tokenhound.SurfaceStatus, names map[string]string) string {
	var buf bytes.Buffer
	buf.WriteString("Agents checked\n")
	if len(checked) == 0 {
		buf.WriteString("No agent surfaces were checked.\n\n")
		return buf.String()
	}
	tw := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
	cell := func(s string) string { return asciiText(strings.NewReplacer("\t", " ", "\n", " ").Replace(s)) }
	row := func(cells ...string) {
		for i, c := range cells {
			cells[i] = cell(c)
		}
		_, _ = tw.Write([]byte(strings.Join(cells, "\t") + "\n"))
	}
	row("ID", "NAME", "STATUS")
	for _, st := range checked {
		word, ok := agentStatusWords[st.Status]
		if !ok {
			word = st.Status
		}
		row(st.SurfaceID, names[st.SurfaceID], word)
	}
	_ = tw.Flush() // writes to a bytes.Buffer, which never fails
	buf.WriteString("\n")
	return buf.String()
}

// runBare is `tokenhound` with no verb: this machine's agent surfaces plus, inside a
// git repository, the repository's agent files and working tree (history only with
// --history). Outside a repository it scans the surfaces only and says so.
func (a *app) runBare(cmd *cobra.Command) error {
	if a.scan.prePush {
		return usageErrorf("--pre-push applies to tokenhound scan, not the bare command")
	}
	history := a.scan.history || a.scan.since != ""
	if cmd.Flags().Changed("since") && a.scan.since == "" {
		return usageErrorf("--since needs a commit, branch or tag")
	}
	cwd, err := a.getwd()
	if err != nil {
		return &fatalError{msg: "the working directory cannot be determined"}
	}
	inRepo := a.inGitRepo(cmd.Context(), cwd)
	opts := a.opts
	opts.Sources = []tokenhound.Source{tokenhound.MachineSurfaces()}
	if inRepo {
		opts.Sources = append(opts.Sources, tokenhound.ProjectSurfaces("."), tokenhound.Path("."))
		if history {
			opts.Sources = append(opts.Sources, tokenhound.History(".", tokenhound.HistoryOptions{Since: a.scan.since}))
		}
		if a.scan.staged {
			opts.Sources = append(opts.Sources, tokenhound.Staged("."))
		}
		return a.execute(cmd, opts, ".", a.remindPrepare)
	}
	if history || a.scan.staged {
		return &fatalError{msg: "not a git repository: ."}
	}
	if !a.flags.quiet {
		writeLine(a.stderr, notInRepoNote)
	}
	a.notScanned = append(a.notScanned, repoNotScanned)
	return a.execute(cmd, opts, "", a.remindPrepare)
}

// remindPrepare is the execute hook of the bare command: the session-end reminder.
func (a *app) remindPrepare(rep *tokenhound.Report) error {
	a.remindSession(rep)
	return nil
}

// remindSession reads the session-end reminder when terminal output is written.
func (a *app) remindSession(rep *tokenhound.Report) {
	if slices.Contains(a.formats, formatTerminal) || a.format == formatTerminal {
		a.sessionReminder(rep)
	}
}

// getwd returns the working directory.
func (a *app) getwd() (string, error) {
	if a.deps.getwd != nil {
		return a.deps.getwd()
	}
	return os.Getwd()
}

// inGitRepo reports whether dir is inside a git work tree. Without a git binary it
// falls back to looking for a .git entry in dir or a parent, so a repository is still
// scanned (the working tree source then warns that git is missing).
func (a *app) inGitRepo(ctx context.Context, dir string) bool {
	if a.deps.inRepo != nil {
		ok, _ := a.deps.inRepo(ctx, dir)
		return ok
	}
	return gitInRepo(ctx, dir)
}

// gitInRepo is the production repository check.
func gitInRepo(ctx context.Context, dir string) bool {
	ok, err := gitx.New(gitx.Config{}).InRepo(ctx, dir)
	if err != nil {
		return hasDotGit(dir)
	}
	return ok
}

// hasDotGit reports whether dir or one of its parents holds a .git entry.
func hasDotGit(dir string) bool {
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}
