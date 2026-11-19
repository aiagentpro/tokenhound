package verify

import (
	"net/url"
	"strings"

	"github.com/aiagentpro/tokenhound/internal/registry"
)

// Describe returns the host and a short note that tell a reader how the provider's keys
// are checked, for Report providers.<id>.verify_host and verify_note. It uses the
// provider verify block, else the first pattern block, and reports ok false for a
// provider without one. A templated host is shown with a "*" label (for example
// "*.openai.azure.com"). The note is "read-only <METHOD> call to <host> (<words of the
// last URL path segment>)".
func Describe(p registry.Provider) (host, note string, ok bool) {
	v := p.Verify
	if v == nil {
		for _, pt := range p.Patterns {
			if pt.Verify != nil {
				v = pt.Verify
				break
			}
		}
	}
	if v == nil {
		return "", "", false
	}
	hosts := v.HostPatterns()
	if len(hosts) == 0 {
		return "", "", false
	}
	host = hosts[0]
	note = "read-only " + strings.ToUpper(v.Method) + " call to " + host
	if words := lastSegmentWords(v.URL); words != "" {
		note += " (" + words + ")"
	}
	return host, note, true
}

// lastSegmentWords returns the last path segment of rawURL (query dropped) with "-" and
// "_" turned into spaces.
func lastSegmentWords(rawURL string) string {
	if i := strings.IndexAny(rawURL, "?#"); i >= 0 {
		rawURL = rawURL[:i]
	}
	rest, ok := strings.CutPrefix(rawURL, "https://")
	if !ok {
		return ""
	}
	_, path, found := strings.Cut(rest, "/")
	if !found {
		return ""
	}
	segs := strings.Split(strings.Trim(path, "/"), "/")
	last := segs[len(segs)-1]
	if u, err := url.PathUnescape(last); err == nil {
		last = u
	}
	return strings.Join(strings.FieldsFunc(last, func(r rune) bool { return r == '-' || r == '_' }), " ")
}
