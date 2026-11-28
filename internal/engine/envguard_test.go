package engine

import "os"

// unsetHostEnv removes the variables of the developer's machine that would change
// what a test reads: CLAUDE_CONFIG_DIR moves the Claude Code files out of the temp
// home a test sets up. Every TestMain of this package calls it.
func unsetHostEnv() {
	_ = os.Unsetenv("CLAUDE_CONFIG_DIR")
}
