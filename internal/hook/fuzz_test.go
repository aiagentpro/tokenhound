package hook

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/fuzzcheck"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// hookSeeds are Claude Code hook payloads: every tool kind, wrong events and broken
// JSON. They hold no key-shaped text.
var hookSeeds = []string{
	"", "{}", "null", "[]",
	`{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"echo $OPENAI_API_KEY"}}`,
	`{"tool_name":"Write","tool_input":{"file_path":"a.env","content":"K=v\n"}}`,
	`{"tool_name":"Edit","tool_input":{"new_string":"x"}}`,
	`{"tool_name":"MultiEdit","tool_input":{"edits":[{"new_string":"a"},{"new_string":"b"},3]}}`,
	`{"tool_name":"NotebookEdit","tool_input":{"new_source":"print(1)"}}`,
	`{"tool_name":"mcp__github__create_issue","tool_input":{"body":"b","nested":{"list":["x",1,null,{"k":"v"}]}}}`,
	`{"tool_name":"Read","tool_input":null}`,
	`{"hook_event_name":"PostToolUse","tool_name":"Bash"}`,
	`{"hook_event_name":"SessionEnd","session_id":"s","transcript_path":"/t.jsonl","cwd":"/w","reason":"other"}`,
	`{"tool_name":"Bash","tool_input":{"command":1}}`, `{"tool_name":"Bash","tool_input":`,
	// The event name written with JSON escapes (regression: a raw byte search missed it).
	`{"hook_event_name":"\u0053essionEnd"}`,
	// Invalid UTF-8 decodes to U+FFFD, three bytes per input byte.
	`{"tool_name":"Bash","tool_input":{"command":"` + strings.Repeat("\xff", 100) + `"}}`,
	`{"hook_event_name":"SessionEnd","session_id":"` + strings.Repeat("\xff", 100) + `"}`,
}

// maxDecoded bounds what a parser keeps from a payload of n bytes: a decoded string
// is at most three times its JSON form (each invalid UTF-8 byte becomes U+FFFD), and
// the payload itself is at most MaxPayloadBytes.
func maxDecoded(n int) int { return 3 * min(n, MaxPayloadBytes) }

// FuzzClaudeCodeHook feeds arbitrary bytes to the Claude Code PreToolUse adapter, on
// its own and through Run with a scan that finds nothing. It must not panic (Run's
// recovery would answer internal_panic); the proposal is never larger than the
// payload (AD-26); the hook exits 0 and writes nothing or one JSON line on stdout; and
// no answer repeats the payload (AD-3).
func FuzzClaudeCodeHook(f *testing.F) {
	for _, s := range hookSeeds {
		f.Add([]byte(s), false, false)
	}
	f.Add([]byte(hookSeeds[4]), true, true)
	clean := &tokenhound.Report{Providers: map[string]tokenhound.ProviderInfo{}}
	vocab := []string{
		ErrorMessage(CodePayloadInvalid, false), ErrorMessage(CodePayloadInvalid, true), eventPreToolUse,
		"systemMessage", "hookSpecificOutput", "hookEventName", "permissionDecisionReason", "permissionDecision",
	}
	f.Fuzz(func(t *testing.T, data []byte, warnMode, blockOnError bool) {
		p, err := NewClaudeCode(nil, nil).Parse(bytes.NewReader(data))
		if err == nil {
			fuzzcheck.Within(t, "proposal bytes", len(p.Content), maxDecoded(len(data)))
			if p.Kind != "" && p.Tool == "" {
				t.Fatal("proposal kind without a tool")
			}
		} else if p != (Proposal{}) {
			t.Fatal("rejected payload gave a proposal")
		}

		cfg := Config{Scan: func(context.Context, tokenhound.Options) (*tokenhound.Report, error) { return clean, nil }}
		if warnMode {
			cfg.Mode = ModeWarn
		}
		if blockOnError {
			cfg.OnError = OnErrorBlock
		}
		var stdout, stderr bytes.Buffer
		if code := Run(context.Background(), NewClaudeCode(&stdout, &stderr), bytes.NewReader(data), cfg); code != 0 {
			t.Fatalf("exit code %d", code)
		}
		out := stdout.String()
		if strings.Contains(out, CodeInternalPanic) {
			t.Fatal("the adapter panicked (internal_panic)")
		}
		if out != "" {
			if strings.Count(out, "\n") != 1 || !json.Valid([]byte(out)) {
				t.Fatal("stdout is not one JSON line")
			}
		}
		fuzzcheck.NoInput(t, data, "hook stdout", out, vocab...)
		fuzzcheck.NoInput(t, data, "hook stderr", stderr.String(), vocab...)
	})
}

// FuzzSessionEnd feeds arbitrary bytes to the SessionEnd payload parser. It must not
// panic; it accepts only a SessionEnd payload, and what it keeps is never larger than
// the payload (AD-26).
func FuzzSessionEnd(f *testing.F) {
	for _, s := range hookSeeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := ParseSessionEnd(bytes.NewReader(data))
		if err != nil {
			if p != (SessionPayload{}) {
				t.Fatal("rejected payload gave fields")
			}
			return
		}
		var ev struct {
			HookEventName string `json:"hook_event_name"`
		}
		if json.Unmarshal(data, &ev) != nil || ev.HookEventName != EventSessionEnd {
			t.Fatal("accepted a payload without the SessionEnd event")
		}
		fuzzcheck.Within(t, "payload field bytes",
			len(p.SessionID)+len(p.TranscriptPath)+len(p.Cwd)+len(p.Reason), maxDecoded(len(data)))
	})
}
