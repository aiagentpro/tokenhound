package corpus

import (
	"encoding/hex"
	"errors"
	"math/rand/v2"
	"regexp"
	"strings"
)

// ErrNeutralize marks a generated key whose marker cannot be replaced while the
// key still matches its pattern.
var ErrNeutralize = errors.New("cannot neutralize the marker")

// markerForms are the marker as keys carry it: plain, lowercase and uppercase hex.
func markerForms() []string {
	h := hex.EncodeToString([]byte(Marker))
	return []string{Marker, h, strings.ToUpper(h)}
}

// Neutralize replaces every marker occurrence in key with characters from the
// pattern's own alphabet at that position: for each marker position, the
// characters that keep the whole key a full match of re when put there alone
// (alphanumerics only when the pattern allows any). The scanned corpus carries
// these marker-free keys, so no tool's test-word filter or stopword list can be
// tripped by the marker (maintainer decision, Story 4.10). The result is a full
// match of re and carries no marker.
func Neutralize(key string, re *regexp.Regexp, rng *rand.Rand) (string, error) {
	anchored, err := regexp.Compile(`^(?:` + re.String() + `)$`)
	if err != nil || !anchored.MatchString(key) {
		return "", ErrNeutralize
	}
	b := []byte(key)
	for _, m := range markerForms() {
		// Each pass replaces one occurrence; a key holds at most a few, so a
		// marker that keeps coming back (a position that only accepts the
		// marker's own characters) ends in ErrNeutralize instead of a loop.
		for pass := 0; ; pass++ {
			i := strings.Index(string(b), m)
			if i < 0 {
				break
			}
			if pass >= maxNeutralPasses {
				return "", ErrNeutralize
			}
			for j := i; j < i+len(m); j++ {
				alpha := allowedAt(anchored, b, j)
				if len(alpha) == 0 {
					return "", ErrNeutralize
				}
				b[j] = alpha[rng.IntN(len(alpha))]
			}
		}
	}
	out := string(b)
	if !anchored.MatchString(out) || HasMarker(out) {
		return "", ErrNeutralize
	}
	return out, nil
}

// maxNeutralPasses bounds the replacement passes per marker form.
const maxNeutralPasses = 8

// allowedAt lists, in byte order, the characters that keep b a match of the
// anchored pattern when put at position j; alphanumerics when any are allowed.
// The character already there is left out when another is allowed, so a
// replacement always changes it.
func allowedAt(anchored *regexp.Regexp, b []byte, j int) []byte {
	orig := b[j]
	var alnum, other []byte
	for c := byte('!'); c <= '~'; c++ {
		if c == orig {
			continue
		}
		b[j] = c
		if anchored.Match(b) {
			if (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
				alnum = append(alnum, c)
			} else {
				other = append(other, c)
			}
		}
	}
	b[j] = orig
	switch {
	case len(alnum) > 0:
		return alnum
	case len(other) > 0:
		return other
	}
	return []byte{orig} // only the original character fits here
}
