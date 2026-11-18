package browser

import (
	"slices"
	"testing"
)

func TestCommand(t *testing.T) {
	const url = "https://platform.example.com/keys?a=1&b=2"
	tests := []struct {
		goos, name string
		args       []string
	}{
		{"darwin", "open", []string{url}},
		{"linux", "xdg-open", []string{url}},
		{"freebsd", "xdg-open", []string{url}},
		{"windows", "rundll32", []string{"url.dll,FileProtocolHandler", url}},
	}
	for _, tc := range tests {
		t.Run(tc.goos, func(t *testing.T) {
			name, args := Command(tc.goos, url)
			if name != tc.name || !slices.Equal(args, tc.args) {
				t.Errorf("Command(%q) = %q %q, want %q %q", tc.goos, name, args, tc.name, tc.args)
			}
			if args[len(args)-1] != url {
				t.Errorf("URL is not one whole argument: %q", args)
			}
		})
	}
}
