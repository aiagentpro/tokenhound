package detect

import (
	"crypto/sha256"
	"encoding/hex"
)

// idPrefix starts every finding id.
const idPrefix = "th_"

// idHexLen is how many hex characters of the hash an id keeps.
const idHexLen = 16

// Fingerprint returns the stable finding id of a credential:
//
//	"th_" + hex(sha256(provider + "\x00" + part1 + "\x00" + part2 ...))[:16]
//
// parts are the credential's ordered parts as the registry declares them (one part for
// a single key). The id depends only on the provider and the parts, never on a path,
// line or commit, so the same key has the same id everywhere and on every OS.
func Fingerprint(provider string, parts ...string) string {
	h := sha256.New()
	_, _ = h.Write([]byte(provider))
	for _, p := range parts {
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(p))
	}
	return idPrefix + hex.EncodeToString(h.Sum(nil))[:idHexLen]
}
