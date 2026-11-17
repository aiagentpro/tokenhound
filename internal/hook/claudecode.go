package hook

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
)

// AgentClaudeCode is the agent id of the Claude Code adapter.
const AgentClaudeCode = "claude-code"

// eventPreToolUse is the Claude Code hook event the adapter answers.
const eventPreToolUse = "PreToolUse"

// mcpPrefix starts the tool name of every MCP tool in Claude Code.
const mcpPrefix = "mcp__"

// errPayload is a payload that is not a Claude Code PreToolUse payload. Its text is
// never shown.
var errPayload = errors.New("hook: invalid Claude Code payload")

// ClaudeCode is the Claude Code adapter (PreToolUse hook protocol, checked against
// Claude Code 2.1.325). The hook always exits 0 and answers in JSON on stdout: a
// block is hookSpecificOutput.permissionDecision "deny" with a reason, a warning is
// a top-level systemMessage only, and a clean call writes nothing. It never answers
// "allow", so the user's own permission prompt is never skipped.
type ClaudeCode struct {
	stdout, stderr io.Writer
}

// NewClaudeCode returns the Claude Code adapter writing to stdout and stderr.
func NewClaudeCode(stdout, stderr io.Writer) *ClaudeCode {
	return &ClaudeCode{stdout: stdout, stderr: stderr}
}

// Name returns "claude-code".
func (c *ClaudeCode) Name() string { return AgentClaudeCode }

// ccPayload is the part of a PreToolUse payload the adapter reads. session_id,
// transcript_path and cwd are deliberately not read.
type ccPayload struct {
	HookEventName *string         `json:"hook_event_name"`
	ToolName      *string         `json:"tool_name"`
	ToolInput     json.RawMessage `json:"tool_input"`
}

// Parse reads a PreToolUse payload and extracts the proposed content: the Bash
// command, the Write content, the Edit new_string, every MultiEdit new_string, the
// NotebookEdit new_source, or every string value of an MCP tool's input. Other tools
// give a Proposal without Kind.
func (c *ClaudeCode) Parse(r io.Reader) (Proposal, error) {
	data, err := io.ReadAll(r)
	if err != nil || len(data) > MaxPayloadBytes {
		return Proposal{}, errPayload
	}
	var p ccPayload
	if err := json.Unmarshal(data, &p); err != nil {
		return Proposal{}, errPayload
	}
	if p.ToolName == nil || *p.ToolName == "" {
		return Proposal{}, errPayload
	}
	if p.HookEventName != nil && *p.HookEventName != eventPreToolUse {
		return Proposal{}, errPayload
	}
	tool := *p.ToolName
	input := p.ToolInput
	if len(bytes.TrimSpace(input)) == 0 || bytes.Equal(bytes.TrimSpace(input), []byte("null")) {
		input = json.RawMessage("{}")
	}
	var (
		kind   string
		pieces []string
	)
	switch {
	case tool == "Bash":
		var in struct {
			Command string `json:"command"`
		}
		err, kind = json.Unmarshal(input, &in), KindBash
		pieces = []string{in.Command}
	case tool == "Write":
		var in struct {
			Content string `json:"content"`
		}
		err, kind = json.Unmarshal(input, &in), KindFileWrite
		pieces = []string{in.Content}
	case tool == "Edit":
		var in struct {
			NewString string `json:"new_string"`
		}
		err, kind = json.Unmarshal(input, &in), KindFileEdit
		pieces = []string{in.NewString}
	case tool == "MultiEdit":
		var in struct {
			Edits []struct {
				NewString string `json:"new_string"`
			} `json:"edits"`
		}
		err, kind = json.Unmarshal(input, &in), KindFileEdit
		for _, e := range in.Edits {
			pieces = append(pieces, e.NewString)
		}
	case tool == "NotebookEdit":
		var in struct {
			NewSource string `json:"new_source"`
		}
		err, kind = json.Unmarshal(input, &in), KindFileEdit
		pieces = []string{in.NewSource}
	case strings.HasPrefix(tool, mcpPrefix):
		var in any
		dec := json.NewDecoder(bytes.NewReader(input))
		dec.UseNumber()
		err, kind = dec.Decode(&in), KindMCP
		pieces = stringValues(in, nil)
	default:
		return Proposal{Tool: tool}, nil
	}
	if err != nil {
		return Proposal{}, errPayload
	}
	return Proposal{Tool: tool, Kind: kind, Content: strings.Join(pieces, "\n")}, nil
}

// stringValues appends every string value of v, walked recursively, to out. Map keys
// are not values; maps are walked in sorted key order so the content is stable.
func stringValues(v any, out []string) []string {
	switch t := v.(type) {
	case string:
		out = append(out, t)
	case []any:
		for _, e := range t {
			out = stringValues(e, out)
		}
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			out = stringValues(t[k], out)
		}
	}
	return out
}

// Allow writes nothing: the normal permission flow continues.
func (c *ClaudeCode) Allow() {}

// Warn writes a top-level systemMessage, shown to the user, and no decision.
func (c *ClaudeCode) Warn(msg string) {
	c.write(struct {
		SystemMessage string `json:"systemMessage"`
	}{oneLine(msg)})
}

// Error is Warn: an internal failure that lets the call through is shown to the user.
func (c *ClaudeCode) Error(msg string) { c.Warn(msg) }

// Block writes a PreToolUse deny decision with msg as the reason.
func (c *ClaudeCode) Block(msg string) {
	type specific struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason"`
	}
	c.write(struct {
		HookSpecificOutput specific `json:"hookSpecificOutput"`
	}{specific{eventPreToolUse, "deny", oneLine(msg)}})
}

// Notice writes msg as one line on stderr.
func (c *ClaudeCode) Notice(msg string) {
	_, _ = io.WriteString(c.stderr, oneLine(msg)+"\n")
}

// ExitCode is always 0: Claude Code reads the decision from stdout.
func (c *ClaudeCode) ExitCode() int { return 0 }

// write encodes v as one JSON line on stdout, without HTML escaping.
func (c *ClaudeCode) write(v any) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return
	}
	_, _ = c.stdout.Write(b.Bytes())
}
