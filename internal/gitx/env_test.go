package gitx

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// TestEnvGitConfigGlobal: GIT_CONFIG_GLOBAL reaches git only when it is set, and the
// hardened values stay (Story 4.7, the container image's global config).
func TestEnvGitConfigGlobal(t *testing.T) {
	g := New(Config{})
	t.Setenv("GIT_CONFIG_GLOBAL", "/etc/tokenhound/gitconfig")
	env := g.env()
	if !slices.Contains(env, "GIT_CONFIG_GLOBAL=/etc/tokenhound/gitconfig") {
		t.Errorf("GIT_CONFIG_GLOBAL not passed through: %q", env)
	}
	for _, want := range []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat", "GIT_OPTIONAL_LOCKS=0"} {
		if !slices.Contains(env, want) {
			t.Errorf("%s missing: %q", want, env)
		}
	}
	if err := os.Unsetenv("GIT_CONFIG_GLOBAL"); err != nil {
		t.Fatal(err)
	}
	for _, kv := range g.env() {
		if strings.HasPrefix(kv, "GIT_CONFIG_GLOBAL=") {
			t.Errorf("unset GIT_CONFIG_GLOBAL added as %q", kv)
		}
	}
}
