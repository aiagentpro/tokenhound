package detect

import (
	"bytes"
	"encoding/base64"
	"regexp"
	"slices"

	"github.com/aiagentpro/tokenhound/internal/registry"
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

// hexDigestLens are the lengths, in hex characters, of the standard digests: md5
// (32), sha1 (40), sha224 (56), sha256 (64), sha384 (96) and sha512 (128).
var hexDigestLens = []int{32, 40, 56, 64, 96, 128}

// isUUID reports whether v is exactly a UUID: 8-4-4-4-12 hex digits in any case.
func isUUID(v []byte) bool {
	if len(v) != 36 {
		return false
	}
	for i, b := range v {
		switch i {
		case 8, 13, 18, 23:
			if b != '-' {
				return false
			}
		default:
			if _, ok := unhexByte(b); !ok {
				return false
			}
		}
	}
	return true
}

// isHexDigest reports whether v is only hex digits (in any case) and as long as a
// standard digest.
func isHexDigest(v []byte) bool {
	if !slices.Contains(hexDigestLens, len(v)) {
		return false
	}
	for _, b := range v {
		if _, ok := unhexByte(b); !ok {
			return false
		}
	}
	return true
}

// prefixOwners is one registry key prefix and every pattern of every provider that
// declares it.
type prefixOwners struct {
	prefix    string
	detectors []registry.Detector
}

// buildPrefixOwners indexes the registry prefixes: for each distinct pattern
// prefix, every detector of the providers that declare it, in registry order.
func buildPrefixOwners(detectors []registry.Detector) []prefixOwners {
	providers := map[string]map[string]bool{} // prefix -> providers declaring it
	var order []string
	for _, d := range detectors {
		pre := d.Pattern.Prefix
		if pre == "" {
			continue
		}
		if providers[pre] == nil {
			providers[pre] = map[string]bool{}
			order = append(order, pre)
		}
		providers[pre][d.Provider] = true
	}
	out := make([]prefixOwners, 0, len(order))
	for _, pre := range order {
		po := prefixOwners{prefix: pre}
		for _, d := range detectors {
			if providers[pre][d.Provider] {
				po.detectors = append(po.detectors, d)
			}
		}
		out = append(out, po)
	}
	return out
}

// isNearMissPrefix reports whether v starts with a registry key prefix but no
// pattern of any provider that declares that prefix matches v: a value shaped like
// a provider key that fails the provider's own charset or length anchors.
func (p *Pattern) isNearMissPrefix(v []byte) bool {
	hit := false
	for _, po := range p.prefixes {
		if !bytes.HasPrefix(v, []byte(po.prefix)) {
			continue
		}
		hit = true
		for _, d := range po.detectors {
			if d.MatchString(string(v)) {
				return false
			}
		}
	}
	return hit
}

// skipGeneric reports whether a generic value that overlaps no provider match is
// still not a generic finding: a UUID, a bare hex digest, a near-miss provider
// prefix, or the encoding of a provider key.
func (p *Pattern) skipGeneric(v []byte) bool {
	return isUUID(v) || isHexDigest(v) || p.isNearMissPrefix(v) || p.decodesToProvider(v)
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
