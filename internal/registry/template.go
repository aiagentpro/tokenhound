package registry

import (
	"regexp"
	"slices"
	"strings"
)

// TemplateLabel is the constraint on any value filling a verify URL placeholder: one
// lowercase DNS label. It equals the schema's $defs.template_label pattern.
var TemplateLabel = regexp.MustCompile(`^[a-z0-9-]{1,63}$`)

// ValidLabel reports whether s may fill a verify URL placeholder.
func ValidLabel(s string) bool { return TemplateLabel.MatchString(s) }

// placeholderRE finds "<name>" placeholders in a verify URL.
var placeholderRE = regexp.MustCompile(`<([^<>]*)>`)

// templateURL is the schema's template form of a verify URL: the placeholder is the
// whole first host label, followed by two or more literal labels and an optional
// path. Group 2 is the literal host suffix.
var templateURL = regexp.MustCompile(`^https://<([a-z0-9]+(?:[_-][a-z0-9]+)*)>\.([a-z0-9-]+(?:\.[a-z0-9-]+)+)(/[^\s<>]*)?$`)

// VerifyFor returns a copy of the verify block that applies to the named pattern: the
// pattern's own block, else the provider's. It returns nil when neither exists or the
// pattern is detect_only.
func (p Provider) VerifyFor(pattern string) *Verify {
	for _, pt := range p.Patterns {
		if pt.Name == pattern && pt.DetectOnly {
			return nil
		}
		if pt.Name == pattern && pt.Verify != nil {
			v := pt.Verify.clone()
			return &v
		}
	}
	if p.Verify == nil {
		return nil
	}
	v := p.Verify.clone()
	return &v
}

// Part returns the index, in declared order, of the credential part found by the
// named pattern. ok is false for a provider without a credential block or a pattern
// that is not a part.
func (p Provider) Part(pattern string) (index int, ok bool) {
	if p.Credential == nil {
		return 0, false
	}
	for i, part := range p.Credential.Parts {
		if part.Pattern == pattern {
			return i, true
		}
	}
	return 0, false
}

// Placeholders returns the placeholder names of the URL ("resource" for
// "https://<resource>.openai.azure.com/"), in order of appearance.
func (v Verify) Placeholders() []string {
	var out []string
	for _, m := range placeholderRE.FindAllStringSubmatch(v.URL, -1) {
		out = append(out, m[1])
	}
	return out
}

// templateSuffix returns the literal host suffix of a templated URL, or "" when the
// URL is not in the template form.
func (v Verify) templateSuffix() string {
	m := templateURL.FindStringSubmatch(v.URL)
	if m == nil {
		return ""
	}
	return m[2]
}

// HostPatterns returns the hosts the verify request may go to, in the netx allowlist
// form: the literal host of a literal URL, or "*.<suffix>" for each host suffix of a
// templated URL.
func (v Verify) HostPatterns() []string {
	if len(v.Placeholders()) > 0 {
		out := make([]string, 0, len(v.HostSuffixes))
		for _, s := range v.HostSuffixes {
			out = append(out, "*."+s)
		}
		return out
	}
	rest, ok := strings.CutPrefix(v.URL, "https://")
	if !ok {
		return nil
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	if i := strings.LastIndexByte(rest, '@'); i >= 0 {
		rest = rest[i+1:]
	}
	if i := strings.LastIndexByte(rest, ':'); i >= 0 && !strings.Contains(rest[i:], "]") {
		rest = rest[:i]
	}
	if rest == "" {
		return nil
	}
	return []string{strings.ToLower(rest)}
}

// Expand fills every placeholder of the URL from values. It returns false unless
// every placeholder has a value that passes ValidLabel. A literal URL expands to
// itself.
func (v Verify) Expand(values map[string]string) (string, bool) {
	ok := true
	out := placeholderRE.ReplaceAllStringFunc(v.URL, func(m string) string {
		val, found := values[m[1:len(m)-1]]
		if !found || !ValidLabel(val) {
			ok = false
			return m
		}
		return val
	})
	if !ok {
		return "", false
	}
	return out, true
}

// placeholderParts returns the credential part names used as placeholders in the
// verify URL that applies to the named pattern, in declared part order.
func (p Provider) placeholderParts(pattern string) []string {
	v := p.VerifyFor(pattern)
	if v == nil || p.Credential == nil {
		return nil
	}
	ph := v.Placeholders()
	var out []string
	for _, part := range p.Credential.Parts {
		if slices.Contains(ph, part.Name) {
			out = append(out, part.Name)
		}
	}
	return out
}

// PlaceholderPart reports whether the credential part named part fills a placeholder
// of the verify URL of the credential's primary pattern (the first part). Detect
// discards such a part when its value fails ValidLabel.
func (p Provider) PlaceholderPart(part string) bool {
	if p.Credential == nil || len(p.Credential.Parts) == 0 {
		return false
	}
	return slices.Contains(p.placeholderParts(p.Credential.Parts[0].Pattern), part)
}
