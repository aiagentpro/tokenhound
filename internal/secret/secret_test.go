package secret_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/secret"
)

// alphabet holds no hex digit and no 'x', so addresses printed for hidden fields
// never look like key material. It includes multi-byte runes to prove redaction is
// rune-based.
var alphabet = []rune("ghijklmnopqrstuvwyzGHIJKLMNOPQRSTUVWYZ_-\u00e9\u4e2d")

// genKey returns a deterministic n-rune key; variant shifts the characters.
func genKey(n, variant int) string {
	r := make([]rune, n)
	for i := range r {
		r[i] = alphabet[(i*7+n+variant*13)%len(alphabet)]
	}
	return string(r)
}

// expected implements the redaction rule independently of the package.
func expected(key string) (string, int) {
	r := []rune(key)
	n := len(r)
	var pre, suf int
	switch {
	case n >= 20:
		pre, suf = 6, 4
	case n >= 12:
		pre, suf = 4, 2
	default:
		k := n / 2
		pre, suf = (k+1)/2, k/2
	}
	return string(r[:pre]) + "..." + string(r[n-suf:]) + " (" + strconv.Itoa(n) + ")", pre + suf
}

type hidden struct {
	s secret.Secret
}

type exposed struct {
	Key secret.Secret
}

var addr = regexp.MustCompile(`(0x)?[0-9a-fA-F]+`)

func TestExamples(t *testing.T) {
	cases := []struct {
		key  string
		want string
	}{
		{"sk-proj-" + strings.Repeat("g", 39) + "a1b2", "sk-pro...a1b2 (51)"},
		{"abcdefghijklmno", "abcd...no (15)"},
		{"abcdefghijklmnopqrs", "abcd...rs (19)"},
		{"abcdefghijklmnopqrst", "abcdef...qrst (20)"},
		{"abcdefghijk", "abc...jk (11)"},
		{"abcdefghij", "abc...ij (10)"},
		{"abcdefgh", "ab...gh (8)"},
		{"abc", "a... (3)"},
		{"ab", "a... (2)"},
		{"a", "... (1)"},
	}
	for _, tc := range cases {
		if got := secret.New(tc.key).Redacted(); got != tc.want {
			t.Errorf("Redacted(%q) = %q, want %q", tc.key, got, tc.want)
		}
	}
}

func TestZero(t *testing.T) {
	for _, s := range []secret.Secret{{}, secret.New("")} {
		if !s.IsZero() || s.Len() != 0 || s.Reveal() != "" {
			t.Errorf("zero secret: IsZero=%v Len=%d", s.IsZero(), s.Len())
		}
		if got := fmt.Sprint(s); got != "... (0)" {
			t.Errorf("zero secret prints %q", got)
		}
	}
	s := secret.New("\u00e9\u00e9\u00e9")
	if s.IsZero() || s.Len() != 3 || s.Reveal() != "\u00e9\u00e9\u00e9" {
		t.Errorf("New: IsZero=%v Len=%d", s.IsZero(), s.Len())
	}
}

// TestEveryPrintPath is the property test: for every key length from 1 to 512, every
// print path returns exactly the redacted form, which shows at most floor(n/2) runes
// of the key.
func TestEveryPrintPath(t *testing.T) {
	for n := 1; n <= 512; n++ {
		key := genKey(n, 0)
		s := secret.New(key)
		want, shown := expected(key)
		if shown > n/2 {
			t.Fatalf("n=%d: rule shows %d runes", n, shown)
		}
		if s.Len() != n {
			t.Fatalf("n=%d: Len = %d", n, s.Len())
		}
		wantJSON, _ := json.Marshal(want)

		paths := map[string]string{
			"Redacted": s.Redacted(),
			"String":   s.String(),
			"GoString": s.GoString(),
			"%v":       fmt.Sprintf("%v", s),
			"%+v":      fmt.Sprintf("%+v", s),
			"%#v":      fmt.Sprintf("%#v", s),
			"%s":       fmt.Sprintf("%s", s),
			"%x":       fmt.Sprintf("%x", s),
			"%X":       fmt.Sprintf("%X", s),
			"%d":       fmt.Sprintf("%d", s),
			"%10.2s":   fmt.Sprintf("%10.2s", s),
			"Sprint":   fmt.Sprint(s),
			"Sprint*":  fmt.Sprint(&s),
			"%v*":      fmt.Sprintf("%v", &s),
		}
		for name, got := range paths {
			if got != want {
				t.Fatalf("n=%d %s = %q, want %q", n, name, got, want)
			}
		}
		if got := fmt.Sprintf("%q", s); got != strconv.Quote(want) {
			t.Fatalf("n=%d %%q = %q", n, got)
		}
		if got, err := json.Marshal(s); err != nil || !bytes.Equal(got, wantJSON) {
			t.Fatalf("n=%d MarshalJSON = %s, %v", n, got, err)
		}
		if got, err := s.MarshalText(); err != nil || string(got) != want {
			t.Fatalf("n=%d MarshalText = %q, %v", n, got, err)
		}
		if got, err := json.Marshal(map[secret.Secret]int{s: 1}); err != nil || string(got) != `{`+string(wantJSON)+`:1}` {
			t.Fatalf("n=%d map key = %s, %v", n, got, err)
		}

		// A struct with an exported Secret field prints the redacted form.
		e := exposed{Key: s}
		if got := fmt.Sprintf("%+v", e); got != "{Key:"+want+"}" {
			t.Fatalf("n=%d exposed %%+v = %q", n, got)
		}
		if got, _ := json.Marshal(e); string(got) != `{"Key":`+string(wantJSON)+`}` {
			t.Fatalf("n=%d exposed JSON = %s", n, got)
		}

		// A struct with an unexported Secret field prints only an address: its output
		// does not change with the key's content.
		other := hidden{s: secret.New(genKey(n, 1))}
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
			got := fmt.Sprintf(verb, hidden{s: s})
			alt := fmt.Sprintf(verb, other)
			if addr.ReplaceAllString(got, "N") != addr.ReplaceAllString(alt, "N") {
				t.Fatalf("n=%d hidden %s depends on key content: %q vs %q", n, verb, got, alt)
			}
			if n >= 2 && strings.Contains(got, key) {
				t.Fatalf("n=%d hidden %s contains the key", n, verb)
			}
		}

		// slog text and JSON handlers.
		for _, h := range []string{"text", "json"} {
			got := logLine(h, slog.Any("k", s), slog.Any("e", e))
			wantLine := logLine(h, slog.String("k", want), slog.Any("e", map[string]string{"Key": want}))
			if h == "text" {
				wantLine = logLine(h, slog.String("k", want), slog.String("e", "{Key:"+want+"}"))
			}
			if got != wantLine {
				t.Fatalf("n=%d slog %s = %q, want %q", n, h, got, wantLine)
			}
			got = logLine(h, slog.Any("h", hidden{s: s}))
			alt := logLine(h, slog.Any("h", other))
			if addr.ReplaceAllString(got, "N") != addr.ReplaceAllString(alt, "N") {
				t.Fatalf("n=%d slog %s hidden depends on key: %q", n, h, got)
			}
		}
	}
}

func logLine(handler string, attrs ...slog.Attr) string {
	var b bytes.Buffer
	opts := &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}}
	var h slog.Handler = slog.NewTextHandler(&b, opts)
	if handler == "json" {
		h = slog.NewJSONHandler(&b, opts)
	}
	slog.New(h).LogAttrs(context.Background(), slog.LevelInfo, "m", attrs...)
	return b.String()
}

// TestSplit pins the visible prefix and suffix lengths readers of a redacted form rely
// on, and that the redacted form shows exactly that many runes.
func TestSplit(t *testing.T) {
	for _, c := range []struct{ n, pre, suf int }{
		{0, 0, 0}, {1, 0, 0}, {2, 1, 0}, {4, 1, 1}, {11, 3, 2}, {12, 4, 2}, {19, 4, 2}, {20, 6, 4}, {164, 6, 4},
	} {
		pre, suf := secret.Split(c.n)
		if pre != c.pre || suf != c.suf {
			t.Errorf("Split(%d) = %d, %d, want %d, %d", c.n, pre, suf, c.pre, c.suf)
		}
		if c.n == 0 {
			continue
		}
		key := strings.Repeat("g", c.n)
		want := strings.Repeat("g", pre) + "..." + strings.Repeat("g", suf) + " (" + strconv.Itoa(c.n) + ")"
		if got := secret.New(key).Redacted(); got != want {
			t.Errorf("Redacted of %d runes = %q, want %q", c.n, got, want)
		}
	}
}
