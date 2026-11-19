package agenthook

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/fuzzcheck"
)

// FuzzSettings feeds an arbitrary Claude Code settings file to the settings parser
// that `hook install` and `hook uninstall` edit. It must not panic or hang; invalid
// JSON is a syntax error with a position and no content (AD-3); a parsed file renders
// back byte for byte; and installing then uninstalling the hook entries always leaves
// valid JSON.
func FuzzSettings(f *testing.F) {
	for _, s := range []string{
		"", "{}", "[]", "\xef\xbb\xbf{\r\n  \"a\": 1\r\n}\r\n", `{"hooks": 3}`,
		`{"hooks": {"PreToolUse": [{"matcher": "*", "hooks": [{"type": "command", "command": "tokenhound hook run", "timeout": 5}]}]}}`,
		`{"hooks": {"PreToolUse": {"x": 1}, "SessionEnd": []}, "env": {"A": "bA"}}`,
		`{"a": [1, 2, {"b": null}], "a": true}`, `{"a":`, `{"k": "\ud800"}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := parseDocument(data)
		if err != nil {
			var syn *syntaxError
			if !errors.As(err, &syn) || syn.line < 1 || syn.col < 1 {
				t.Fatalf("error %T without a position", err)
			}
			fuzzcheck.NoInput(t, data, "settings syntax error", err.Error())
			return
		}
		if got := doc.render(); !bytes.Equal(got, data) && len(bytes.TrimSpace(data)) != 0 && !bytes.Equal(bytes.TrimSpace(data), bom) {
			t.Fatal("unchanged document does not render back")
		}
		if doc.root.kind != kindObject {
			return // load rejects it as problemTopLevel before any edit
		}
		entries := ClaudeCodeEntries()
		for _, e := range entries {
			if _, err := install(doc, e, "tokenhound"); err != nil {
				var me *MalformedError
				if !errors.As(err, &me) {
					t.Fatalf("install error %T", err)
				}
				return
			}
		}
		if !json.Valid(bytes.TrimPrefix(doc.render(), bom)) {
			t.Fatal("installed settings are not valid JSON")
		}
		for _, e := range entries {
			if _, err := uninstall(doc, e); err != nil {
				t.Fatalf("uninstall after install: %T", err)
			}
		}
		if !json.Valid(bytes.TrimPrefix(doc.render(), bom)) {
			t.Fatal("uninstalled settings are not valid JSON")
		}
	})
}
