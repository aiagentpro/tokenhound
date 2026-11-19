package cli

import (
	"github.com/spf13/cobra"

	"github.com/aiagentpro/tokenhound/internal/mcpserver"
	"github.com/aiagentpro/tokenhound/pkg/config"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// mcpVerb is the name of the MCP server verb.
const mcpVerb = "mcp"

func (a *app) mcpCmd() *cobra.Command {
	return &cobra.Command{
		Use:   mcpVerb,
		Short: "Serve scan, verify status, fix plan and report to coding agents over MCP (stdio)",
		Long: "Run a Model Context Protocol server on standard input and output, for coding agents.\n\n" +
			"It has four tools: scan, verify_status, fix_plan and report. Results carry only\n" +
			"redacted keys, locations, ids, counts and dollars, never file contents or a full key.\n" +
			"Scans are limited to the client's roots (or the working directory when the client\n" +
			"declares none). The last scan of each session is kept in memory only; nothing is\n" +
			"written to disk.\n\n" +
			"--config and --no-verify apply to every scan (--no-verify cannot be lifted by a tool\n" +
			"call). --format json is accepted and has no effect: the protocol is JSON-RPC.\n" +
			"Standard output carries only protocol messages; logs go to standard error.\n\n" +
			"Example: claude mcp add tokenhound -- tokenhound mcp",
		Args:        noArgs,
		Annotations: map[string]string{formatsAnnotation: formatTerminal + "," + formatJSON},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.runMCP(cmd)
		},
	}
}

// runMCP serves MCP until the client closes standard input.
func (a *app) runMCP(cmd *cobra.Command) error {
	version, _, _ := a.deps.buildInfo()
	cfg := mcpserver.Config{
		LoadOptions:   a.mcpLoadOptions,
		Getwd:         a.getwd,
		Deterministic: a.flags.deterministic,
		ToolVersion:   version,
		Logger:        a.log,
	}
	if err := mcpserver.Serve(cmd.Context(), a.deps.stdin, a.stdout, cfg); err != nil {
		return &fatalError{msg: "the MCP connection failed"}
	}
	return nil
}

// mcpLoadOptions resolves the configuration of one MCP scan rooted at root. The
// server's --no-verify is a ceiling: a tool call can turn verification off, never on.
func (a *app) mcpLoadOptions(root string, verify, newOnly *bool) (tokenhound.Options, error) {
	in := config.Input{
		Root:          root,
		ConfigFile:    a.flags.config,
		LookupEnv:     a.deps.lookupEnv,
		UserConfigDir: a.deps.userConfigDir,
	}
	in.Flags.Verify = verify
	if a.flags.noVerify {
		off := false
		in.Flags.Verify = &off
	}
	in.Flags.NewOnly = newOnly
	return config.Load(in)
}
