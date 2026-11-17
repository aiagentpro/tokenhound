package browser

import (
	"os/exec"
	"runtime"
)

// Command returns the program and argument slice that open url on goos: "open" on
// darwin, "rundll32 url.dll,FileProtocolHandler" on windows and "xdg-open" elsewhere.
// The URL is always one argument; no shell is involved.
func Command(goos, url string) (name string, args []string) {
	switch goos {
	case "darwin":
		return "open", []string{url}
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", url}
	default:
		return "xdg-open", []string{url}
	}
}

// Open starts the OS browser opener for url and returns once it has started; the
// process is reaped in the background. It returns an error when the opener cannot be
// started (for example xdg-open is not installed).
func Open(url string) error {
	name, args := Command(runtime.GOOS, url)
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
