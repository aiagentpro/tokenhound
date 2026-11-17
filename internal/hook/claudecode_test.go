package hook

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"testing/iotest"
)

func TestClaudeCodeExtraction(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		want    Proposal
	}{
		{"bash", `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"ls -la","description":"list"}}`,
			Proposal{Tool: "Bash", Kind: KindBash, Content: "ls -la"}},
		{"write", `{"tool_name":"Write","tool_input":{"file_path":"/x/secret.env","content":"A=1"}}`,
			Proposal{Tool: "Write", Kind: KindFileWrite, Content: "A=1"}},
		{"edit", `{"tool_name":"Edit","tool_input":{"file_path":"f","old_string":"OLD","new_string":"NEW"}}`,
			Proposal{Tool: "Edit", Kind: KindFileEdit, Content: "NEW"}},
		{"multiedit", `{"tool_name":"MultiEdit","tool_input":{"file_path":"f","edits":[{"old_string":"o1","new_string":"n1"},{"old_string":"o2","new_string":"n2"}]}}`,
			Proposal{Tool: "MultiEdit", Kind: KindFileEdit, Content: "n1\nn2"}},
		{"notebook", `{"tool_name":"NotebookEdit","tool_input":{"notebook_path":"n.ipynb","new_source":"print(1)"}}`,
			Proposal{Tool: "NotebookEdit", Kind: KindFileEdit, Content: "print(1)"}},
		{"mcp", `{"tool_name":"mcp__github__create_issue","tool_input":{"title":"t","body":{"text":"b","n":3,"ok":true,"list":["l1",{"deep":"d"}]}}}`,
			Proposal{Tool: "mcp__github__create_issue", Kind: KindMCP, Content: "l1\nd\nb\nt"}},
		{"mcp keys excluded", `{"tool_name":"mcp__x__y","tool_input":{"secretkeyname":1}}`,
			Proposal{Tool: "mcp__x__y", Kind: KindMCP, Content: ""}},
		{"mcp no input", `{"tool_name":"mcp__x__y"}`, Proposal{Tool: "mcp__x__y", Kind: KindMCP}},
		{"read", `{"tool_name":"Read","tool_input":{"file_path":"/home/u/.env"}}`, Proposal{Tool: "Read"}},
		{"glob", `{"tool_name":"Glob","tool_input":{"pattern":"**"}}`, Proposal{Tool: "Glob"}},
		{"history not read", `{"tool_name":"Bash","transcript_path":"/t.jsonl","cwd":"/c","session_id":"s","tool_input":{"command":"x"}}`,
			Proposal{Tool: "Bash", Kind: KindBash, Content: "x"}},
		{"null input", `{"tool_name":"Bash","tool_input":null}`, Proposal{Tool: "Bash", Kind: KindBash}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NewClaudeCode(nil, nil).Parse(strings.NewReader(tt.payload))
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestClaudeCodeInvalidPayloads(t *testing.T) {
	for name, p := range map[string]string{
		"not json":        `x`,
		"empty":           ``,
		"no tool":         `{"tool_input":{}}`,
		"empty tool":      `{"tool_name":""}`,
		"tool not string": `{"tool_name":3}`,
		"other event":     `{"hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{"command":"x"}}`,
		"bad command":     `{"tool_name":"Bash","tool_input":{"command":3}}`,
		"bad write":       `{"tool_name":"Write","tool_input":{"content":[1]}}`,
		"bad edit":        `{"tool_name":"Edit","tool_input":"x"}`,
		"bad multiedit":   `{"tool_name":"MultiEdit","tool_input":{"edits":{}}}`,
		"bad notebook":    `{"tool_name":"NotebookEdit","tool_input":{"new_source":false}}`,
		"bad mcp":         `{"tool_name":"mcp__a__b","tool_input":{"a":}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewClaudeCode(nil, nil).Parse(strings.NewReader(p)); err == nil {
				t.Error("parsed")
			}
		})
	}
	if _, err := NewClaudeCode(nil, nil).Parse(iotest.ErrReader(errors.New("read"))); err == nil {
		t.Error("read error parsed")
	}
}

func TestClaudeCodeProtocol(t *testing.T) {
	var out, errOut bytes.Buffer
	c := NewClaudeCode(&out, &errOut)
	if c.Name() != AgentClaudeCode || c.ExitCode() != 0 {
		t.Fatal("name or exit code")
	}
	c.Allow()
	if out.Len() != 0 {
		t.Errorf("allow wrote %q", out.String())
	}
	c.Block("Blocked: <x> & y\nz")
	c.Warn("Warning: w")
	c.Error("TokenHound hook error: e")
	c.Notice("note\n")
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Blocked: <x> & y z"}}` + "\n" +
		`{"systemMessage":"Warning: w"}` + "\n" +
		`{"systemMessage":"TokenHound hook error: e"}` + "\n"
	if out.String() != want {
		t.Errorf("stdout\n got %q\nwant %q", out.String(), want)
	}
	if strings.Contains(out.String(), `"allow"`) {
		t.Error("an allow decision was written")
	}
	if errOut.String() != "note \n" {
		t.Errorf("stderr %q", errOut.String())
	}
}
