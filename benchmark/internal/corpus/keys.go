package corpus

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/aiagentpro/tokenhound/benchmark/internal/thmod"
)

// Marker is the plain-text marker every TokenHound test key carries (AD-16).
const Marker = "TOKENHOUNDTEST"

// HasMarker reports whether key carries the marker, plain or hex encoded.
func HasMarker(key string) bool {
	h := hex.EncodeToString([]byte(Marker))
	return strings.Contains(key, Marker) || strings.Contains(key, h) || strings.Contains(key, strings.ToUpper(h))
}

// KeyReq asks for one generated key: {{key "<Detector>" N}}, or the credential
// part Part of Provider ({{keypart "<Provider>" "<Part>" N}}).
type KeyReq struct {
	Detector string
	Provider string
	Part     string
	Variant  int
}

// KeySource produces generated keys. The production source runs TokenHound's
// tools/testkeys at the pinned commit; tests use a fake that emits non-keys.
type KeySource interface {
	Keys(ctx context.Context, seed uint64, reqs []KeyReq) ([]string, error)
}

// TestKeys runs the pinned tools/testkeys over a template with one call per line.
type TestKeys struct {
	Src thmod.Source
}

// Keys implements KeySource.
func (t TestKeys) Keys(ctx context.Context, seed uint64, reqs []KeyReq) ([]string, error) {
	var tpl bytes.Buffer
	for _, r := range reqs {
		if r.Part == "" {
			fmt.Fprintf(&tpl, "{{key %s %d}}\n", strconv.Quote(r.Detector), r.Variant)
		} else {
			fmt.Fprintf(&tpl, "{{keypart %s %s %d}}\n", strconv.Quote(r.Provider), strconv.Quote(r.Part), r.Variant)
		}
	}
	out, err := t.Src.TestKeys(ctx, seed, tpl.Bytes())
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(reqs) == 0 {
		return nil, nil
	}
	if len(lines) != len(reqs) {
		return nil, fmt.Errorf("testkeys returned %d keys for %d requests", len(lines), len(reqs))
	}
	return lines, nil
}

// Encode applies a template encoding to a key. B64, B64URL and Pct equal
// TokenHound's keygen encodings. JSONEsc is a real JSON string escaping that
// always changes the key: every character at an even index and every - and _ is
// written as a \u00XX escape, and / as \/.
func Encode(key, enc string) string {
	switch enc {
	case EncB64:
		return base64.StdEncoding.EncodeToString([]byte(key))
	case EncB64URL:
		return base64.RawURLEncoding.EncodeToString([]byte(key))
	case EncPct:
		const digits = "0123456789ABCDEF"
		b := make([]byte, 0, 3*len(key))
		for i := range len(key) {
			b = append(b, '%', digits[key[i]>>4], digits[key[i]&15])
		}
		return string(b)
	case EncJSONEsc:
		const digits = "0123456789abcdef"
		var b strings.Builder
		for i := range len(key) {
			c := key[i]
			switch {
			case c == '/':
				b.WriteString(`\/`)
			case i%2 == 0 || c == '-' || c == '_':
				b.WriteString(`\u00`)
				b.WriteByte(digits[c>>4])
				b.WriteByte(digits[c&15])
			default:
				b.WriteByte(c)
			}
		}
		return b.String()
	}
	return key
}
