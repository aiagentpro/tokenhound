// Package scripts is a fixture for tooling that may start processes.
package scripts

import "os/exec"

// RunOK is allowed in scripts.
func RunOK() { _ = exec.Command("go", "version") }
