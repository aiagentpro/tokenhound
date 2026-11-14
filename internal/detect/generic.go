package detect

import (
	"bytes"
	"encoding/base64"
	"regexp"
)

// genericPlaceholders are words that mark a documentation placeholder, not a
// credential (sk-ant-api03-your-key-here). A generic value holding one, in any case,
// is not a match.
var genericPlaceholders = [][]byte{
	[]byte("your"), []byte("here"), []byte("example"), []byte("placeholder"), []byte("changeme"),
	[]byte("replace"), []byte("redacted"), []byte("dummy"), []byte("sample"), []byte("xxxx"),
}

// Generic entropy detector parameters (documented in docs/detection.md).
const (
	// genericMinEntropy is the entropy, in bits per byte, a generic value needs.
	genericMinEntropy = 3.5
	// genericHighEntropy raises a generic finding from low to medium confidence.
	genericHighEntropy = 4.5
	// genericMaxValue is the longest generic value; a longer run is not a match.
	genericMaxValue = 256
)

// genericRE matches an identifier holding a credential word, an optional quote, an
// assignment (: = :=), an optional quote and the value (group 1). Bounded repeats
// keep it linear; the value bound is checked again by genericMatches.
var genericRE = regexp.MustCompile(`(?i)[a-z0-9_.-]{0,64}(?:api_key|api-key|apikey|token|secret)[a-z0-9_.-]{0,64}["']?[ \t]{0,8}(?::=|:|=)[ \t]{0,8}["']?([a-z0-9+/=_.~-]{20,256})`)

func isGenericValueByte(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || bytes.IndexByte([]byte("+/=_.~-"), b) >= 0
}

// genericMatch is one accepted generic value: data[start:end] and its entropy.
type genericMatch struct {
	start, end int
	entropy    float64
}

// genericMatches returns every value of data the generic detector accepts: not
// followed by another value byte, holding a letter and a digit and no placeholder
// word, with entropy at least genericMinEntropy.
func genericMatches(data []byte) []genericMatch {
	var out []genericMatch
	for _, m := range genericRE.FindAllSubmatchIndex(data, -1) {
		s, e := m[2], m[3]
		if s < 0 || e-s > genericMaxValue || (e < len(data) && isGenericValueByte(data[e])) {
			continue
		}
		v := data[s:e]
		if !hasLetterAndDigit(v) || isPlaceholder(v) {
			continue
		}
		h := shannon(v)
		if h < genericMinEntropy {
			continue
		}
		out = append(out, genericMatch{start: s, end: e, entropy: h})
	}
	return out
}

func hasLetterAndDigit(v []byte) bool {
	letter, digit := false, false
	for _, b := range v {
		switch {
		case b >= '0' && b <= '9':
			digit = true
		case b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z':
			letter = true
		}
	}
	return letter && digit
}

func isPlaceholder(v []byte) bool {
	lower := bytes.ToLower(v)
	for _, w := range genericPlaceholders {
		if bytes.Contains(lower, w) {
			return true
		}
	}
	return false
}

// decodesToProvider reports whether a generic value is base64 (standard or URL-safe,
// padded or not) or percent-encoding of text that a registry provider detector
// matches. Such a value is not a generic finding: the decode stage hands the decoded
// text to detect, which reports the provider finding at the same place.
func (p *Pattern) decodesToProvider(v []byte) bool {
	for _, dec := range genericDecodings(v) {
		for _, d := range p.detectors {
			if d.MatchString(string(dec)) {
				return true
			}
		}
	}
	return false
}

// genericDecodings returns the base64 and percent decodings of v that succeed.
func genericDecodings(v []byte) [][]byte {
	var out [][]byte
	run := bytes.TrimRight(v, "=")
	if len(run)%4 == 1 {
		run = run[:len(run)-1]
	}
	for _, enc := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(string(run)); err == nil {
			out = append(out, b)
		}
	}
	if bytes.IndexByte(v, '%') >= 0 {
		out = append(out, percentDecode(v))
	}
	return out
}

// percentDecode decodes every valid %XX triplet and copies everything else.
func percentDecode(v []byte) []byte {
	out := make([]byte, 0, len(v))
	for i := 0; i < len(v); i++ {
		if v[i] == '%' && i+2 < len(v) {
			h, ok1 := unhexByte(v[i+1])
			l, ok2 := unhexByte(v[i+2])
			if ok1 && ok2 {
				out = append(out, h<<4|l)
				i += 2
				continue
			}
		}
		out = append(out, v[i])
	}
	return out
}

func unhexByte(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	}
	return 0, false
}
