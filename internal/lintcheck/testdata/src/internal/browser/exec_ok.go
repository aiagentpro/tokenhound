package browser

import "os/exec"

// OpenOK is allowed in browser.
func OpenOK() {
	_ = exec.Command("xdg-open", "https://example.com/")
}
