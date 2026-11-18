package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestLeakClaudeHookInstall is the AD-3 check of the Claude Code hook installer: with
// settings files that hold generated keys (valid, malformed at the key, a key where
// a list belongs), every install and uninstall output holds no more of a key than its
// redacted form, and malformed-file lines never quote the file.
func TestLeakClaudeHookInstall(t *testing.T) {
	oai, ant := cliKey(t, "openai", 51), cliKey(t, "anthropic", 52)
	keys := []string{oai, ant}
	fixtures := map[string]string{
		"valid":          "{\n  \"env\": {\n    \"OPENAI_API_KEY\": \"" + oai + "\"\n  },\n  \"apiKeyHelper\": \"echo " + ant + "\"\n}\n",
		"malformed":      "{\n  \"env\": {\n    \"OPENAI_API_KEY\": " + oai + "\n  }\n}\n",
		"malformed-tail": "{\"env\": {\"ANTHROPIC_API_KEY\": \"" + ant + "\"",
		"not a list":     "{\"hooks\": {\"PreToolUse\": \"" + oai + "\"}}\n",
		"hooks string":   "{\"hooks\": \"" + ant + "\"}\n",
		"top level":      "[\"" + oai + "\"]\n",
		"key in command": "{\"hooks\": {\"PreToolUse\": [{\"hooks\": [{\"type\": \"command\", \"command\": \"OPENAI_API_KEY=" + oai + " tokenhound hook run --agent claude-code\"}]}]}}\n",
	}
	outputs := map[string]string{}
	for name, content := range fixtures {
		home, d := claudeHome(t)
		writeAt(t, filepath.Join(home, ".claude", "settings.json"), content)
		for _, args := range [][]string{
			{"hook", "install", "--claude-code"},
			{"hook", "install", "--claude-code"},
			{"hook", "install", "--claude-code", "--command", "npx tokenhound"},
			{"hook", "uninstall", "--claude-code"},
			{"hook", "uninstall", "--claude-code"},
		} {
			r := runWith(t, d, args...)
			label := name + " " + strings.Join(args, " ")
			outputs[label+" stdout"] = r.stdout
			outputs[label+" stderr"] = r.stderr
		}
	}
	assertNoLeaks(t, "claudehook", outputs, keys)
	for label, out := range outputs {
		if strings.Contains(out, "OPENAI_API_KEY") || strings.Contains(out, "ANTHROPIC_API_KEY") {
			t.Errorf("%s quotes the settings file: %q", label, out)
		}
	}
}
