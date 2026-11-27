package cli

import (
	"log/slog"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aiagentpro/tokenhound/internal/hook"
	"github.com/aiagentpro/tokenhound/pkg/config"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// hookVerb is the parent verb of the agent hook commands.
const hookVerb = "hook"

// Values of `hook run --event`.
const (
	eventPreToolUse = "pre-tool-use"
	eventSessionEnd = "session-end"
)

// Environment variables of the hook block, read here only to choose on_error when the
// configuration itself is invalid.
const envHookOnError = "TOKENHOUND_HOOK_ON_ERROR"

// hookFlags are the flags of `tokenhound hook run`.
type hookFlags struct {
	agent string
	// event is the agent hook event: pre-tool-use (default) or session-end.
	event   string
	mode    string
	onError string
	// includeTestKeys keeps findings from generated test keys (hidden, as on scan),
	// so end-to-end tests can drive the installed hook with AD-16 keys.
	includeTestKeys bool
}

func (a *app) hookCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   hookVerb,
		Short: "Run or install TokenHound as a git or coding agent hook",
		Args:  noArgs,
		// The hook speaks the agent's protocol: it resolves config itself, so a bad
		// config becomes a protocol answer instead of exit 2.
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
	}
	cmd.AddCommand(a.hookRunCmd())
	cmd.AddCommand(a.gitHookCmds()...)
	return cmd
}

func (a *app) hookRunCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "run --agent claude-code [--event session-end]",
		Short: "Check one proposed agent tool call (pre-tool hook), or scan when a session ends",
		Long: "Check one proposed agent tool call for AI keys. The agent's hook payload is read\n" +
			"from standard input; only the proposed content is scanned (a Bash command, a\n" +
			"file write or edit, or an MCP call's input). Live keys and high-confidence\n" +
			"unverified keys are blocked, dead and lower-confidence keys warn (hook.mode warn\n" +
			"turns every block into a warning). Verification stops after 3 seconds.\n\n" +
			"hook.mode and hook.on_error come only from flags, TOKENHOUND_HOOK_* and the user\n" +
			"config file; a project tokenhound.yaml cannot set them. Inline tokenhound:allow in\n" +
			"the proposed content is not honoured.\n\n" +
			"The answer follows the agent's hook protocol and the exit code is 0; only a\n" +
			"usage error (such as an unknown --agent or --event) exits 2.\n\n" +
			"With --event session-end (Claude Code's SessionEnd hook) the run scans only\n" +
			"this session's Claude Code files: ~/.claude/settings.json,\n" +
			"~/.claude/settings.local.json, ~/.claude.json, .claude/settings.local.json and\n" +
			".claude/settings.json under the session's directory, and the session's own\n" +
			"transcript (the first three and the transcripts under $CLAUDE_CONFIG_DIR when\n" +
			"it is set). Keys new since the last run are named in at most two lines on\n" +
			"stderr and recorded, redacted, under the user config directory in\n" +
			"tokenhound/state/; tokenhound and tokenhound agents then remind you until\n" +
			"they are fixed. It reads only the user config file and TOKENHOUND_* (no\n" +
			"tokenhound.yaml), hook.session_scan false turns it off, it writes nothing\n" +
			"to stdout, returns within 5 seconds and always exits 0.",
		Args: noArgs,
		RunE: a.runHook,
	}
	f := cmd.Flags()
	f.StringVar(&a.hook.agent, "agent", "", "the agent whose hook protocol to speak (claude-code)")
	f.StringVar(&a.hook.event, "event", eventPreToolUse, "the hook event: pre-tool-use or session-end")
	f.StringVar(&a.hook.mode, "mode", "", "block (default) or warn")
	f.StringVar(&a.hook.onError, "on-error", "", "on an internal failure: warn-allow (default) or block")
	f.BoolVar(&a.hook.includeTestKeys, "include-test-keys", false, "keep findings from generated test keys unsuppressed")
	_ = f.MarkHidden("include-test-keys") // a test seam; the flag exists, so this cannot fail
	return cmd
}

// runHook runs one pre-tool hook decision. Past the --agent check every outcome,
// errors included, is an answer in the agent's protocol.
func (a *app) runHook(cmd *cobra.Command, _ []string) error {
	switch a.hook.agent {
	case hook.AgentClaudeCode:
	case "":
		return usageErrorf("--agent is required (claude-code)")
	default:
		return usageErrorf("unknown agent %q (use claude-code)", a.hook.agent)
	}
	switch a.hook.event {
	case eventPreToolUse:
	case eventSessionEnd:
		return a.runSessionEnd(cmd)
	default:
		return usageErrorf("unknown event %q (use pre-tool-use or session-end)", a.hook.event)
	}
	// Stage log lines would interleave with the protocol streams.
	slog.SetDefault(slog.New(slog.DiscardHandler))

	cfg := a.hookConfig(cmd)
	cfg.Scan = a.deps.scan
	ad := hook.NewClaudeCode(a.stdout, a.stderr)
	if code := hook.Run(cmd.Context(), ad, a.deps.stdin, cfg); code != 0 {
		return &exitError{code: code}
	}
	return nil
}

// hookConfig resolves the hook configuration: the scan options of the user and
// project tiers (the project tier never sets hook.*), then the hook flags. An
// invalid configuration or flag makes the run a config_invalid failure, whose
// on_error is the flag, else TOKENHOUND_HOOK_ON_ERROR, else warn-allow.
func (a *app) hookConfig(cmd *cobra.Command) hook.Config {
	fl := cmd.Flags()
	modeSet, onErrorSet := fl.Changed("mode"), fl.Changed("on-error")
	verify, verifyErr := a.verifyFlag(fl)
	invalid := (modeSet && !validHookMode(a.hook.mode)) || (onErrorSet && !validOnError(a.hook.onError)) || verifyErr != nil

	in := config.Input{
		ConfigFile:    a.flags.config,
		LookupEnv:     a.deps.lookupEnv,
		UserConfigDir: a.deps.userConfigDir,
	}
	// --no-verify and --verify set the flag layer only when true, as loadConfig does.
	in.Flags.Verify = verify
	opts, err := config.Load(in)
	if err != nil || invalid {
		onError := hook.OnErrorWarnAllow
		if v, ok := a.deps.lookupEnv(envHookOnError); ok && validOnError(strings.TrimSpace(v)) {
			onError = strings.TrimSpace(v)
		}
		if onErrorSet && validOnError(a.hook.onError) {
			onError = a.hook.onError
		}
		return hook.Config{ConfigInvalid: true, OnError: onError}
	}
	version, _, _ := a.deps.buildInfo()
	opts.ToolVersion = version
	opts.IncludeTestKeys = a.hook.includeTestKeys
	cfg := hook.Config{Mode: opts.Hook.Mode, OnError: opts.Hook.OnError, Options: opts}
	if modeSet {
		cfg.Mode = a.hook.mode
	}
	if onErrorSet {
		cfg.OnError = a.hook.onError
	}
	for _, w := range opts.Warnings {
		if w.Code != tokenhound.CodeUntrustedConfigKey {
			continue
		}
		key := w.Location[strings.LastIndex(w.Location, ":")+1:]
		if strings.HasPrefix(key, hookVerb+".") {
			cfg.Notices = append(cfg.Notices, "TokenHound hook warning: "+w.Code+" ("+key+")")
		}
	}
	return cfg
}

func validHookMode(s string) bool { return s == hook.ModeBlock || s == hook.ModeWarn }

func validOnError(s string) bool { return s == hook.OnErrorWarnAllow || s == hook.OnErrorBlock }
