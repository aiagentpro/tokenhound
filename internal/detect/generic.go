package detect

import (
	"bytes"
	"encoding/base64"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"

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

// genericRE matches an identifier holding a credential word (group 1), an optional
// quote, an assignment (: = :=), an optional quote and the value (group 2). Bounded repeats
// keep it linear; the value bound is checked again by genericMatches.
var genericRE = regexp.MustCompile(`(?i)([a-z0-9_.-]{0,64}(?:api_key|api-key|apikey|token|secret)[a-z0-9_.-]{0,64})["']?[ \t]{0,8}(?::=|:|=)[ \t]{0,8}["']?([a-z0-9+/=_.~-]{20,256})`)

func isGenericValueByte(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || bytes.IndexByte([]byte("+/=_.~-"), b) >= 0
}

// genericMatch is one accepted generic value: data[start:end], its entropy and the
// identifier it is assigned to, data[nameStart:nameEnd].
type genericMatch struct {
	start, end         int
	nameStart, nameEnd int
	entropy            float64
}

// genericMatches returns every value of data the generic detector accepts: not
// followed by another value byte, holding a letter and a digit and no placeholder
// word, with entropy at least genericMinEntropy.
func genericMatches(data []byte) []genericMatch {
	var out []genericMatch
	for _, m := range genericRE.FindAllSubmatchIndex(data, -1) {
		s, e := m[4], m[5]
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
		out = append(out, genericMatch{start: s, end: e, nameStart: m[2], nameEnd: m[3], entropy: h})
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

// Precision rules (Story 4.21). Each one is a trade-off: it drops a shape that is
// far more often an identifier or a digest than a credential, and keeps the forms
// real non-registry secrets take (documented in docs/detection.md).

// hexAlwaysLens are hex lengths (sha224, sha384, sha512) skipped whatever the name.
var hexAlwaysLens = []int{56, 96, 128}

// hexNamedLens are hex lengths (md5, sha1, sha256) that many secrets also use (session
// and JWT secrets, Datadog keys), skipped only when the name says hash.
var hexNamedLens = []int{32, 40, 64}

// hashWords mark an identifier that names a digest; idWords one that names an id.
var (
	hashWords = []string{"sha", "md5", "hash", "digest", "checksum", "integrity", "etag", "commit"}
	idWords   = []string{"id", "uuid", "guid"}
)

// identWords splits an identifier into lower-case words at every byte that is not a
// letter or digit and at every lower-to-upper case change (tokenSha256 is token,
// sha256).
func identWords(name []byte) []string {
	var out []string
	var cur []byte
	flush := func() {
		if len(cur) > 0 {
			out = append(out, string(bytes.ToLower(cur)))
			cur = cur[:0]
		}
	}
	for i, b := range name {
		isLower, isUpper, isDigit := b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9'
		switch {
		case !isLower && !isUpper && !isDigit:
			flush()
			continue
		case isUpper && i > 0 && (name[i-1] >= 'a' && name[i-1] <= 'z' || name[i-1] >= '0' && name[i-1] <= '9'):
			flush()
		}
		cur = append(cur, b)
	}
	flush()
	return out
}

// namesHash reports whether a word of name is a hash word, alone or followed by
// digits, "s", "es" or "sum" (sha256, hashes, md5sum).
func namesHash(name []byte) bool {
	for _, w := range identWords(name) {
		for _, h := range hashWords {
			rest, ok := strings.CutPrefix(w, h)
			if !ok {
				continue
			}
			rest = strings.TrimLeft(rest, "0123456789")
			if rest == "" || rest == "s" || rest == "es" || rest == "sum" {
				return true
			}
		}
	}
	return false
}

// namesID reports whether a word of name is id, uuid or guid, or ends in uuid or
// guid (token_id, tokenId, clientuuid).
func namesID(name []byte) bool {
	for _, w := range identWords(name) {
		for _, id := range idWords {
			if w == id || id != "id" && strings.HasSuffix(w, id) {
				return true
			}
		}
	}
	return false
}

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

func isHex(v []byte) bool {
	for _, b := range v {
		if _, ok := unhexByte(b); !ok {
			return false
		}
	}
	return len(v) > 0
}

// isHexDigest reports whether v, assigned to name, is a bare hex digest: only hex
// digits (any case) of a sha224, sha384 or sha512 length, or of an md5, sha1 or
// sha256 length when name names a hash.
func isHexDigest(name, v []byte) bool {
	if !isHex(v) {
		return false
	}
	return slices.Contains(hexAlwaysLens, len(v)) || slices.Contains(hexNamedLens, len(v)) && namesHash(name)
}

// isIDUUID reports whether v is a UUID assigned to a name that names an id.
func isIDUUID(name, v []byte) bool { return isUUID(v) && namesID(name) }

// prefixShape is the shape of one prefixed registry pattern: its prefix, the minimum
// length of a match and the character class of the first body element after the
// prefix (nil when that element is not a character class).
type prefixShape struct {
	prefix string
	minLen int
	class  []rune // syntax.Regexp rune ranges: lo, hi pairs
}

// buildPrefixShapes derives the shape of every registry pattern with a prefix from
// its regex with regexp/syntax (not simplified). A pattern whose regex does not
// parse, or whose first body element is not a character class, is left out.
func buildPrefixShapes(detectors []registry.Detector) []prefixShape {
	var out []prefixShape
	for _, d := range detectors {
		pre := d.Pattern.Prefix
		if pre == "" {
			continue
		}
		tree, err := syntax.Parse(d.Pattern.Regex, syntax.Perl)
		if err != nil {
			continue
		}
		class := bodyClass(tree, pre)
		if class == nil {
			continue
		}
		out = append(out, prefixShape{prefix: pre, minLen: minLen(tree), class: class})
	}
	return out
}

// bodyClass returns the character class of the first element after the literal
// prefix of a concatenation, skipping leading empty-width assertions.
func bodyClass(tree *syntax.Regexp, prefix string) []rune {
	subs := []*syntax.Regexp{tree}
	if tree.Op == syntax.OpConcat {
		subs = tree.Sub
	}
	var lit strings.Builder
	for _, sub := range subs {
		if lit.Len() < len(prefix) {
			switch sub.Op {
			case syntax.OpBeginLine, syntax.OpBeginText, syntax.OpWordBoundary, syntax.OpNoWordBoundary, syntax.OpEmptyMatch:
				continue
			case syntax.OpLiteral:
				if sub.Flags&syntax.FoldCase != 0 {
					return nil
				}
				lit.WriteString(string(sub.Rune))
				continue
			}
			return nil
		}
		if lit.String() != prefix {
			return nil // the literal runs past the prefix: the body starts with a literal
		}
		el := sub
		switch el.Op {
		case syntax.OpRepeat, syntax.OpPlus, syntax.OpStar, syntax.OpQuest:
			el = el.Sub[0]
		}
		if el.Op == syntax.OpCharClass {
			return el.Rune
		}
		return nil
	}
	return nil
}

// minLen returns the minimum length in bytes of a match of re.
func minLen(re *syntax.Regexp) int {
	switch re.Op {
	case syntax.OpLiteral:
		return len(string(re.Rune))
	case syntax.OpCharClass, syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return 1
	case syntax.OpCapture, syntax.OpPlus:
		return minLen(re.Sub[0])
	case syntax.OpRepeat:
		return re.Min * minLen(re.Sub[0])
	case syntax.OpConcat:
		n := 0
		for _, s := range re.Sub {
			n += minLen(s)
		}
		return n
	case syntax.OpAlternate:
		n := -1
		for _, s := range re.Sub {
			if m := minLen(s); n < 0 || m < n {
				n = m
			}
		}
		return max(n, 0)
	}
	return 0 // empty-width, star, quest, empty match
}

func inClass(class []rune, b byte) bool {
	r := rune(b)
	for i := 0; i+1 < len(class); i += 2 {
		if r >= class[i] && r <= class[i+1] {
			return true
		}
	}
	return false
}

// isNearMissPrefix reports whether v is a truncated form of a prefixed registry
// pattern: it starts with the pattern's own prefix, is shorter than the pattern's
// minimum match, and every byte after the prefix is in the pattern's first body
// character class. A value with other bytes after the prefix (Stripe sk_live_ under
// the ElevenLabs sk_ rule, proxy sk- keys with - or _ under the OpenAI sk- rule) is a
// different credential and stays a generic finding. Claude Code sk-ant-oat01- OAuth
// tokens, Claude sk-ant-sid01- session keys and OpenAI sk-None- keys have their own
// patterns since Story 4.25, so only a value shorter than their minimum is dropped.
func (p *Pattern) isNearMissPrefix(v []byte) bool {
	for _, ps := range p.prefixes {
		if !bytes.HasPrefix(v, []byte(ps.prefix)) || len(v) >= ps.minLen {
			continue
		}
		body := v[len(ps.prefix):]
		ok := len(body) > 0
		for _, b := range body {
			if !inClass(ps.class, b) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// versionRE matches a semantic version with an optional v, pre-release and build
// metadata (v1.2.3, 1.0.0-rc.1, v0.3.1-0.20261119130823-c753058aceb8, the Go
// pseudo-version, 0.3.1-snapshot+c753058). No provider key has this shape.
var versionRE = regexp.MustCompile(`^v?(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)

// isVersion reports whether v is exactly a semantic version. It is a false positive
// whenever the name holds a credential word, such as a product called tokenhound in
// an SBOM's CPE string (cpe:2.3:a:aiagentpro:tokenhound:v0.3.1-0.2026...).
func isVersion(v []byte) bool { return versionRE.Match(v) }

// skipGeneric reports whether a generic value that overlaps no provider match is
// still not a generic finding: a hex digest or an id UUID by its name, a semantic
// version, a truncated provider key shape, or the encoding of a provider key.
func (p *Pattern) skipGeneric(name, v []byte) bool {
	return isHexDigest(name, v) || isIDUUID(name, v) || isVersion(v) || p.isNearMissPrefix(v) || p.decodesToProvider(v)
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
