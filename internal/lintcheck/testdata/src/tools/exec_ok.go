// Package tools is a fixture for tooling that may start processes.
package tools

import "os/exec"

// RunOK is allowed in tools.
func RunOK() { _ = exec.Command("go", "version") }
