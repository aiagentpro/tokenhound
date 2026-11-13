// Package keygen generates synthetic test keys from registry patterns (AD-16).
//
// Every key matches its detector's regex and carries the TOKENHOUNDTEST marker,
// placed or encoded as the pattern's test_marker declares, so findings from test keys
// are recognisable and suppressed by default. Keys are generated at test time only and
// are never written into the repository.
//
// Alternatives are chosen at random, except that an empty-width alternative (^, $,
// \b, empty) always wins, so boundary groups add no character to a key.
//
// Output depends only on the registry, the detector id and the seed: the PRNG is
// math/rand/v2 PCG, so the same seed yields byte-identical keys on every OS.
package keygen

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"hash/fnv"
	"math/rand/v2"
	"regexp/syntax"
	"strconv"
	"strings"
	"text/template"
	"unicode/utf8"

	"github.com/aiagentpro/tokenhound/internal/registry"
)

// Marker is the plain-text marker every generated key carries.
const Marker = "TOKENHOUNDTEST"

// Errors returned by Key and Expand.
var (
	// ErrUnknownDetector: the id names no provider or detector in the registry.
	ErrUnknownDetector = errors.New("keygen: unknown detector id")
	// ErrNoMarkerSlot: no character-class repeat in the pattern can hold the marker
	// in the declared encoding.
	ErrNoMarkerSlot = errors.New("keygen: pattern has no character-class repeat that can hold the marker")
	// ErrUnsupportedRegex: the regex uses a construct the generator cannot produce.
	ErrUnsupportedRegex = errors.New("keygen: unsupported regex construct")
	// ErrNoMatch: the generated key does not match its own regex.
	ErrNoMatch = errors.New("keygen: generated key does not match its regex")
	// ErrTemplate: the fixture template is malformed.
	ErrTemplate = errors.New("keygen: invalid template")
)

// UnknownDetectorError names the id that was not found. It wraps ErrUnknownDetector.
type UnknownDetectorError struct {
	ID string
}

func (e *UnknownDetectorError) Error() string {
	return "keygen: unknown detector id " + strconv.Quote(e.ID)
}

// Unwrap returns ErrUnknownDetector.
func (e *UnknownDetectorError) Unwrap() error { return ErrUnknownDetector }

// Key returns a synthetic key for id, which is a detector id ("openai.project-key")
// or a provider id or alias ("openai", meaning the provider's first pattern in file
// order). The same registry, id and seed always yield the same key.
func Key(reg *registry.Registry, id string, seed uint64) (string, error) {
	return variant(reg, id, seed, 0)
}

// Expand executes a fixture template. {{key "<id>"}} expands to Key(reg, id, seed);
// {{key "<id>" N}} yields a different key for each variant N, so one fixture can hold
// two distinct keys of the same detector. The same id and variant always expand to
// the same key within one seed.
//
// {{keypart "<provider>" "<part>"}} expands to the key of a credential part, by the
// part name the registry declares ({{keypart "aws" "secret_access_key"}}); it takes
// the same optional variant N and is the same key as {{key}} of the part's pattern.
//
// Encoding functions wrap a key for decode fixtures: {{b64 (key "openai")}} is
// standard padded base64, b64url URL-safe base64 without padding, pct
// percent-encodes every byte as %XX, and jsonesc writes every - and _ as a \u00XX
// JSON escape and every / as \/. They nest: {{b64 (b64 (key "openai"))}}.
func Expand(reg *registry.Registry, tmpl string, seed uint64) (string, error) {
	t, err := template.New("fixture").Option("missingkey=error").Funcs(template.FuncMap{
		"b64":     B64,
		"b64url":  B64URL,
		"pct":     Pct,
		"jsonesc": JSONEsc,
		"key": func(id string, n ...int) (string, error) {
			v, ok := variantArg(n)
			if !ok {
				return "", ErrTemplate
			}
			return variant(reg, id, seed, v)
		},
		"keypart": func(provider, part string, n ...int) (string, error) {
			v, ok := variantArg(n)
			if !ok {
				return "", ErrTemplate
			}
			return partVariant(reg, provider, part, seed, v)
		},
	}).Parse(tmpl)
	if err != nil {
		return "", ErrTemplate
	}
	var out bytes.Buffer
	if err := t.Execute(&out, nil); err != nil {
		var ue *UnknownDetectorError
		if errors.As(err, &ue) {
			return "", ue
		}
		for _, sentinel := range []error{ErrNoMarkerSlot, ErrUnsupportedRegex, ErrNoMatch} {
			if errors.Is(err, sentinel) {
				return "", sentinel
			}
		}
		return "", ErrTemplate
	}
	return out.String(), nil
}

// variantArg reads the optional variant number of key and keypart.
func variantArg(n []int) (uint64, bool) {
	if len(n) > 1 || len(n) == 1 && n[0] < 0 {
		return 0, false
	}
	if len(n) == 1 {
		return uint64(n[0]), true
	}
	return 0, true
}

// B64 is standard base64 with padding.
func B64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// B64URL is URL-safe base64 without padding.
func B64URL(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

// Pct percent-encodes every byte of s as %XX (uppercase hex).
func Pct(s string) string {
	const digits = "0123456789ABCDEF"
	b := make([]byte, 0, 3*len(s))
	for i := range len(s) {
		b = append(b, '%', digits[s[i]>>4], digits[s[i]&15])
	}
	return string(b)
}

// JSONEsc writes every - and _ of s as a \u00XX JSON escape and every / as \/.
func JSONEsc(s string) string {
	return strings.NewReplacer("-", `\u002d`, "_", `\u005f`, "/", `\/`).Replace(s)
}

func variant(reg *registry.Registry, id string, seed, v uint64) (string, error) {
	d, ok := resolve(reg, id)
	if !ok {
		return "", &UnknownDetectorError{ID: id}
	}
	return detectorVariant(d, seed, v)
}

// partVariant generates a key for the credential part named part of provider (an id
// or alias): the key of the pattern the part names.
func partVariant(reg *registry.Registry, provider, part string, seed, v uint64) (string, error) {
	id := provider + "." + part
	if reg == nil {
		return "", &UnknownDetectorError{ID: id}
	}
	p, ok := reg.Provider(provider)
	if !ok || p.Credential == nil {
		return "", &UnknownDetectorError{ID: id}
	}
	for _, cp := range p.Credential.Parts {
		if cp.Name == part {
			d, ok := reg.Detector(p.ID + "." + cp.Pattern)
			if !ok {
				return "", &UnknownDetectorError{ID: id}
			}
			return detectorVariant(d, seed, v)
		}
	}
	return "", &UnknownDetectorError{ID: id}
}

// KeyPart returns a synthetic key for the credential part named part of provider
// (KeyPart(reg, "aws", "secret_access_key", seed)): the key of the part's pattern.
func KeyPart(reg *registry.Registry, provider, part string, seed uint64) (string, error) {
	return partVariant(reg, provider, part, seed, 0)
}

func detectorVariant(d registry.Detector, seed, v uint64) (string, error) {
	h := fnv.New64a()
	_, _ = h.Write([]byte(d.ID))
	rng := rand.New(rand.NewPCG(seed, h.Sum64()^(v*0x9e3779b97f4a7c15)))
	key, err := generate(d.Pattern, rng)
	if err != nil {
		return "", err
	}
	if !d.MatchString(key) {
		return "", ErrNoMatch
	}
	return key, nil
}

func resolve(reg *registry.Registry, id string) (registry.Detector, bool) {
	if reg == nil {
		return registry.Detector{}, false
	}
	if d, ok := reg.Detector(id); ok {
		return d, true
	}
	if p, ok := reg.Provider(id); ok && len(p.Patterns) > 0 {
		return reg.Detector(p.ID + "." + p.Patterns[0].Name)
	}
	return registry.Detector{}, false
}

// MarkerFor returns the marker as it appears in keys for pat: plain, or hex encoded
// (lowercase; uppercase hex is used when the pattern only allows it).
func MarkerFor(pat registry.Pattern) []string {
	if encoding(pat) == "hex" {
		h := hex.EncodeToString([]byte(Marker))
		return []string{h, strings.ToUpper(h)}
	}
	return []string{Marker}
}

// HasMarker reports whether key carries the marker in any encoding.
func HasMarker(key string) bool {
	h := hex.EncodeToString([]byte(Marker))
	return strings.Contains(key, Marker) || strings.Contains(key, h) || strings.Contains(key, strings.ToUpper(h))
}

func encoding(pat registry.Pattern) string {
	if pat.TestMarker != nil && pat.TestMarker.Encoding != "" {
		return pat.TestMarker.Encoding
	}
	return "plain"
}

func position(pat registry.Pattern) string {
	if pat.TestMarker != nil && pat.TestMarker.Position != "" {
		return pat.TestMarker.Position
	}
	return "end"
}

// segment is a piece of the key: a literal, or a run of characters from a class.
type segment struct {
	lit      []rune
	alphabet []rune // nil for literals
	min, max int    // run length bounds; max < 0 means unbounded
	marker   string // set on the run that hosts the marker
}

// unboundedExtra is how many characters past min an unbounded repeat produces.
const unboundedExtra = 16

func generate(pat registry.Pattern, rng *rand.Rand) (string, error) {
	re, err := syntax.Parse(pat.Regex, syntax.Perl)
	if err != nil {
		return "", ErrUnsupportedRegex
	}
	var segs []segment
	if err := walk(re, rng, &segs); err != nil {
		return "", err
	}
	if err := placeMarker(segs, MarkerFor(pat), position(pat)); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, s := range segs {
		if s.alphabet == nil {
			b.WriteString(string(s.lit))
			continue
		}
		n := s.min
		if s.marker != "" {
			n = max(s.min, utf8.RuneCountInString(s.marker))
		}
		fill := n - utf8.RuneCountInString(s.marker)
		if s.marker != "" && position(pat) == "start" {
			b.WriteString(s.marker)
		}
		for range fill {
			b.WriteRune(s.alphabet[rng.IntN(len(s.alphabet))])
		}
		if s.marker != "" && position(pat) != "start" {
			b.WriteString(s.marker)
		}
	}
	return b.String(), nil
}

// walk flattens re into segments, choosing alternatives and optional parts with rng.
func walk(re *syntax.Regexp, rng *rand.Rand, segs *[]segment) error {
	switch re.Op {
	case syntax.OpEmptyMatch, syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText,
		syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return nil
	case syntax.OpLiteral:
		*segs = append(*segs, segment{lit: append([]rune(nil), re.Rune...)})
		return nil
	case syntax.OpCharClass, syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		a := alphabet(re)
		if len(a) == 0 {
			return ErrUnsupportedRegex
		}
		*segs = append(*segs, segment{alphabet: a, min: 1, max: 1})
		return nil
	case syntax.OpCapture:
		return walk(re.Sub[0], rng, segs)
	case syntax.OpConcat:
		for _, s := range re.Sub {
			if err := walk(s, rng, segs); err != nil {
				return err
			}
		}
		return nil
	case syntax.OpAlternate:
		// An empty-width alternative (^, $, \b, empty) is preferred, so a boundary
		// group such as (?:^|[^A-Za-z0-9]) adds no character to the key.
		for _, sub := range re.Sub {
			if emptyWidth(sub) {
				return nil
			}
		}
		return walk(re.Sub[rng.IntN(len(re.Sub))], rng, segs)
	case syntax.OpStar:
		return repeat(re.Sub[0], 0, -1, rng, segs)
	case syntax.OpPlus:
		return repeat(re.Sub[0], 1, -1, rng, segs)
	case syntax.OpQuest:
		return repeat(re.Sub[0], 0, 1, rng, segs)
	case syntax.OpRepeat:
		return repeat(re.Sub[0], re.Min, re.Max, rng, segs)
	}
	return ErrUnsupportedRegex
}

// emptyWidth reports whether re matches only the empty string (assertions and empty
// matches, possibly grouped or concatenated).
func emptyWidth(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpEmptyMatch, syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText,
		syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return true
	case syntax.OpCapture:
		return emptyWidth(re.Sub[0])
	case syntax.OpConcat:
		for _, s := range re.Sub {
			if !emptyWidth(s) {
				return false
			}
		}
		return true
	}
	return false
}

// repeat emits a class run for a repeated character class (a marker host candidate)
// and min copies of anything else.
func repeat(sub *syntax.Regexp, lo, hi int, rng *rand.Rand, segs *[]segment) error {
	switch sub.Op {
	case syntax.OpCharClass, syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		a := alphabet(sub)
		if len(a) == 0 {
			return ErrUnsupportedRegex
		}
		*segs = append(*segs, segment{alphabet: a, min: lo, max: hi})
		return nil
	}
	for range lo {
		if err := walk(sub, rng, segs); err != nil {
			return err
		}
	}
	return nil
}

// printable bounds generated characters to visible ASCII.
const (
	firstPrintable = '!'
	lastPrintable  = '~'
)

func alphabet(re *syntax.Regexp) []rune {
	var out []rune
	switch re.Op {
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		for r := 'A'; r <= 'Z'; r++ {
			out = append(out, r, r+('a'-'A'))
		}
		for r := '0'; r <= '9'; r++ {
			out = append(out, r)
		}
		return out
	}
	for i := 0; i+1 < len(re.Rune); i += 2 {
		lo, hi := max(re.Rune[i], firstPrintable), min(re.Rune[i+1], lastPrintable)
		for r := lo; r <= hi; r++ {
			out = append(out, r)
		}
	}
	return out
}

// placeMarker marks the first (start) or last (end) class run whose alphabet holds
// every character of one of the marker encodings and whose bound fits it.
func placeMarker(segs []segment, markers []string, pos string) error {
	idx := make([]int, 0, len(segs))
	for i := range segs {
		idx = append(idx, i)
	}
	if pos != "start" {
		for l, r := 0, len(idx)-1; l < r; l, r = l+1, r-1 {
			idx[l], idx[r] = idx[r], idx[l]
		}
	}
	for _, i := range idx {
		s := &segs[i]
		if s.alphabet == nil {
			continue
		}
		for _, m := range markers {
			n := utf8.RuneCountInString(m)
			if (s.max < 0 || s.max >= n) && holds(s.alphabet, m) {
				s.marker = m
				if s.max < 0 {
					s.min = max(s.min, n) + unboundedExtra
				}
				return nil
			}
		}
	}
	return ErrNoMarkerSlot
}

func holds(alphabet []rune, s string) bool {
	for _, r := range s {
		found := false
		for _, a := range alphabet {
			if a == r {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
