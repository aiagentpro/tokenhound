package cli

import "github.com/spf13/cobra"

// hookVerb is the parent verb of the hook commands.
//
// This file holds only the parent. Story 3.3 ships its own hookCmd in hook.go; when
// the two merge, this file is dropped and a.gitHookCmds() is added to that parent.
const hookVerb = "hook"

func (a *app) hookCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   hookVerb,
		Short: "Install TokenHound as a git hook",
		Args:  noArgs,
		// The hook commands resolve nothing from config: install and uninstall work
		// even when a tokenhound.yaml is broken.
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
	}
	cmd.AddCommand(a.gitHookCmds()...)
	return cmd
}
