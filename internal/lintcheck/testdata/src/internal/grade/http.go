// Package grade is a fixture stage that builds its own HTTP clients.
package grade

import "net/http"

// Fetch makes stray HTTP calls outside netx.
func Fetch() {
	_, _ = http.Get("https://example.com")           // VIOLATION forbidigo AD-7 http
	_, _ = http.Head("https://example.com")          // VIOLATION forbidigo AD-7 http
	_, _ = http.Post("https://example.com", "", nil) // VIOLATION forbidigo AD-7 http
	_, _ = http.PostForm("https://example.com", nil) // VIOLATION forbidigo AD-7 http
	_ = http.DefaultClient                           // VIOLATION forbidigo AD-7 http
	_ = http.DefaultTransport                        // VIOLATION forbidigo AD-7 http
	_ = &http.Client{}                               // VIOLATION forbidigo AD-7 http
	_ = &http.Transport{}                            // VIOLATION forbidigo AD-7 http
}
