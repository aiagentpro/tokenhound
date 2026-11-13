package netx

import (
	"net"
	"strings"
)

// Allowlist is the set of hosts a client may reach. A pattern is a literal host
// ("api.openai.com") or a template with exactly one "*" label followed by at least
// two literal labels ("*.openai.azure.com", "bedrock.*.amazonaws.com"). The "*"
// matches exactly one label of 1 to 63 characters from [a-z0-9-], never a dot. An
// empty Allowlist allows no host.
type Allowlist struct {
	literal   map[string]struct{}
	templates [][]string // labels; "*" marks the wildcard label
}

// NewAllowlist builds an Allowlist from patterns, lowercased. Any malformed pattern
// fails with code config.
func NewAllowlist(patterns ...string) (*Allowlist, error) {
	a := &Allowlist{literal: map[string]struct{}{}}
	for _, raw := range patterns {
		p := strings.ToLower(raw)
		labels, ok := splitLabels(p, true)
		if !ok || len(labels) < 2 {
			return nil, newError(CodeConfig, "", "")
		}
		stars := 0
		for _, l := range labels {
			if l == "*" {
				stars++
			}
		}
		switch stars {
		case 0:
			if ipLike(p) {
				return nil, newError(CodeConfig, "", "")
			}
			a.literal[p] = struct{}{}
		case 1:
			star := 0
			for i, l := range labels {
				if l == "*" {
					star = i
				}
			}
			if len(labels)-star-1 < 2 || ipLike(strings.Join(labels[star+1:], ".")) {
				return nil, newError(CodeConfig, "", "")
			}
			a.templates = append(a.templates, labels)
		default:
			return nil, newError(CodeConfig, "", "")
		}
	}
	return a, nil
}

// Allowed reports whether host (a bare host name, no port) is allowed. The host is
// lowercased; IP literals and malformed names are never allowed.
func (a *Allowlist) Allowed(host string) bool {
	if a == nil {
		return false
	}
	h := strings.ToLower(host)
	labels, ok := splitLabels(h, false)
	if !ok || ipLike(h) {
		return false
	}
	if _, ok := a.literal[h]; ok {
		return true
	}
	for _, tmpl := range a.templates {
		if matchTemplate(tmpl, labels) {
			return true
		}
	}
	return false
}

func matchTemplate(tmpl, labels []string) bool {
	if len(tmpl) != len(labels) {
		return false
	}
	for i, t := range tmpl {
		if t != "*" && t != labels[i] {
			return false
		}
	}
	return true
}

// splitLabels splits a lowercased host name into labels and checks each: 1 to 63
// characters from [a-z0-9-], no empty label (so no trailing dot), at most 253 bytes
// in total. With star, a label may also be exactly "*".
func splitLabels(h string, star bool) ([]string, bool) {
	if h == "" || len(h) > 253 {
		return nil, false
	}
	labels := strings.Split(h, ".")
	for _, l := range labels {
		if star && l == "*" {
			continue
		}
		if !validLabel(l) {
			return nil, false
		}
	}
	return labels, true
}

func validLabel(l string) bool {
	if l == "" || len(l) > 63 {
		return false
	}
	for i := 0; i < len(l); i++ {
		c := l[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// ipLike reports whether h is, or could be read by some resolver as, an IP literal:
// anything net.ParseIP accepts, or a last label that is all digits or a 0x hex number
// (inet_aton forms such as "0x7f.1" or "2130706433").
func ipLike(h string) bool {
	if net.ParseIP(h) != nil {
		return true
	}
	last := h[strings.LastIndexByte(h, '.')+1:]
	if last == "" {
		return false
	}
	digits := strings.TrimLeft(last, "0123456789")
	if digits == "" {
		return true
	}
	if strings.HasPrefix(last, "0x") {
		return strings.Trim(last[2:], "0123456789abcdef") == ""
	}
	return false
}
