package secret

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strconv"
)

// Secret holds key material. Every formatting, marshalling and logging method returns
// only the redacted form; Reveal returns the value and is allowed only where a request
// or a fingerprint needs it (forbidigo, AD-3).
//
// The value sits behind an unexported pointer to a closure, so even reflection-based
// printing of a struct that holds a Secret in an unexported field (fmt prints such
// fields without calling their methods, and dereferences pointers for bad verbs such
// as %s) shows only addresses and the length.
type Secret struct {
	p *payload
}

type payload struct {
	v     func() string
	runes int
}

// New wraps v. An empty v yields the zero Secret.
func New(v string) Secret {
	if v == "" {
		return Secret{}
	}
	return Secret{p: &payload{v: func() string { return v }, runes: len([]rune(v))}}
}

// Reveal returns the key material. Call it only in internal/verify, internal/detect,
// internal/netx and internal/gitx.
func (s Secret) Reveal() string {
	if s.p == nil {
		return ""
	}
	return s.p.v()
}

// Len returns the length of the key in runes.
func (s Secret) Len() int {
	if s.p == nil {
		return 0
	}
	return s.p.runes
}

// IsZero reports whether s holds no key.
func (s Secret) IsZero() bool { return s.p == nil }

// Redacted returns the display form: the first 6 runes, "...", the last 4 runes and
// the length, for example "sk-pro...a1b2 (51)". Keys of 12 to 19 runes show 4 and 2;
// shorter keys show at most half their runes in total.
func (s Secret) Redacted() string {
	r := []rune(s.Reveal())
	pre, suf := Split(len(r))
	return string(r[:pre]) + "..." + string(r[len(r)-suf:]) + " (" + strconv.Itoa(len(r)) + ")"
}

// Split returns how many leading and trailing runes the redacted form of an n-rune key
// shows. pre+suf never exceeds n/2. Readers of a redacted form use it to find the
// prefix and suffix by length, never by searching for "...".
func Split(n int) (pre, suf int) {
	switch {
	case n >= 20:
		return 6, 4
	case n >= 12:
		return 4, 2
	case n <= 0:
		return 0, 0
	}
	k := n / 2
	return (k + 1) / 2, k / 2
}

// String returns the redacted form.
func (s Secret) String() string { return s.Redacted() }

// GoString returns the redacted form, for %#v.
func (s Secret) GoString() string { return s.Redacted() }

// Format writes the redacted form for every verb; %q quotes it.
func (s Secret) Format(f fmt.State, verb rune) {
	out := s.Redacted()
	if verb == 'q' {
		out = strconv.Quote(out)
	}
	_, _ = io.WriteString(f, out)
}

// MarshalJSON marshals the redacted form as a JSON string.
func (s Secret) MarshalJSON() ([]byte, error) { return json.Marshal(s.Redacted()) }

// MarshalText returns the redacted form.
func (s Secret) MarshalText() ([]byte, error) { return []byte(s.Redacted()), nil }

// LogValue logs the redacted form.
func (s Secret) LogValue() slog.Value { return slog.StringValue(s.Redacted()) }
