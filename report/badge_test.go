package report

import (
	"bytes"
	"errors"
	"regexp"
	"strings"
	"testing"

	tokenhound "github.com/aiagentpro/tokenhound"
)

func badge(t *testing.T, r *tokenhound.Report) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderBadge(&buf, r); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestBadgeGoldens(t *testing.T) {
	tests := []struct {
		golden, message, fill, title string
		r                            *tokenhound.Report
	}{
		{"badge-live.svg", "D &#183; 2 live", "#E8772E", "2 live keys, $3,100 a day at risk, grade D", liveCardReport()},
		{"badge-clean.svg", "A &#183; 0 live", "#2EA043", "No AI keys found in 3 files and 0 commits. Grade A.", cleanReport()},
		{"badge-dead.svg", "B &#183; 0 live", "#1F9E8F", "No live keys. 3 dead keys still in history, grade B.", deadCardReport()},
		{"badge-f.svg", "F &#183; 1,204 live", "#E5484D", "1204 live keys, $123,410 a day at risk, grade F", fCardReport()},
	}
	for _, tt := range tests {
		t.Run(tt.golden, func(t *testing.T) {
			got := badge(t, tt.r)
			if again := badge(t, tt.r); again != got {
				t.Error("two renders differ")
			}
			golden(t, tt.golden, got)
			if !strings.Contains(got, `>`+tt.message+`</text>`) {
				t.Errorf("message %q missing:\n%s", tt.message, got)
			}
			if !strings.Contains(got, `fill="`+tt.fill+`"`) {
				t.Errorf("grade colour %s missing", tt.fill)
			}
			if !strings.Contains(got, `fill="#555"/>`) || !strings.Contains(got, `>tokenhound</text>`) {
				t.Error("left side is not tokenhound on #555")
			}
			if !strings.Contains(got, "<title>"+tt.title+"</title>") {
				t.Errorf("title is not the headline %q:\n%s", tt.title, got)
			}
			checkBadgeSafe(t, got)
		})
	}
}

// checkBadgeSafe asserts the badge is 20px high, ASCII only and self-contained.
func checkBadgeSafe(t *testing.T, s string) {
	t.Helper()
	if !regexp.MustCompile(`^<svg xmlns="http://www.w3.org/2000/svg" width="\d+" height="20" `).MatchString(s) {
		t.Errorf("not a 20px high svg: %.120s", s)
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 0x80 || (c < 0x20 && c != '\n') {
			t.Fatalf("byte %d is 0x%02x, want ASCII", i, c)
		}
	}
	if strings.Contains(s, "href") || strings.Contains(s, "<!DOCTYPE") {
		t.Error("badge has an href or a DOCTYPE")
	}
	if n, m := strings.Count(s, "url("), strings.Count(s, "url(#"); n != m {
		t.Errorf("badge has %d url( references, %d internal", n, m)
	}
	if n := strings.Count(s, "http"); n != 1 || !strings.Contains(s, `xmlns="http://www.w3.org/2000/svg"`) {
		t.Errorf("badge has %d http references, want only the xmlns", n)
	}
}

func TestBadgeUnknownGrade(t *testing.T) {
	r := cleanReport()
	r.Grade = ""
	got := badge(t, r)
	if !strings.Contains(got, `>? &#183; 0 live</text>`) || !strings.Contains(got, `fill="#9AA4B2"`) {
		t.Errorf("unknown grade badge:\n%s", got)
	}
	r.Grade = `<"&>`
	got = badge(t, r)
	checkBadgeSafe(t, got)
	if strings.Contains(got, `<"&>`) || !strings.Contains(got, "Grade &lt;&quot;&amp;&gt;.") {
		t.Errorf("odd grade not escaped:\n%s", got)
	}
}

func TestBadgeWidths(t *testing.T) {
	// "tokenhound" is 65.44px in 11px Verdana: truncated to 65, already odd.
	if got := verdanaWidth("tokenhound"); got != 65 {
		t.Errorf("verdanaWidth(tokenhound) = %d, want 65", got)
	}
	// "A \u00b7 0 live": 7.52+3.87+4+3.87+6.99+3.87+3.02+3.02+6.51+6.55 = 49.22 -> 49.
	// "ab": 6.61+6.85 = 13.46 -> 13; "aa": 13.22 -> 13; "ll": 6.04 -> 6 -> odd 7.
	if got := verdanaWidth("ll"); got != 7 {
		t.Errorf("verdanaWidth(ll) = %d, want 7", got)
	}
	if got := verdanaWidth("A \u00b7 0 live"); got != 49 {
		t.Errorf("verdanaWidth = %d, want 49", got)
	}
	if got := verdanaWidth("\u00e9"); got != verdanaFallback/100 {
		t.Errorf("fallback width = %d", got)
	}
	got := badge(t, cleanReport())
	if !strings.Contains(got, `width="134" height="20" role="img"`) ||
		!strings.Contains(got, `<rect width="75" height="20" fill="#555"/><rect x="75" width="59" height="20" fill="#2EA043"/>`) {
		t.Errorf("clean badge geometry:\n%s", got)
	}
}

func TestBadgeErrors(t *testing.T) {
	if err := RenderBadge(&bytes.Buffer{}, nil); !errors.Is(err, ErrNilReport) {
		t.Errorf("nil report: %v", err)
	}
	if err := RenderBadge(failWriter{}, cleanReport()); !errors.Is(err, ErrWrite) {
		t.Errorf("write failure: %v", err)
	}
	var a, b bytes.Buffer
	_ = Render(&a, FormatBadge, liveCardReport())
	_ = RenderBadge(&b, liveCardReport())
	if a.String() != b.String() {
		t.Error("Render badge differs from RenderBadge")
	}
	if thousands(-3) != "0" || thousands(1234567) != "1,234,567" {
		t.Error("thousands")
	}
}

func TestRasterHelpers(t *testing.T) {
	for v, want := range map[int64]int64{0: 0, 1: 1, 3: 1, 4: 2, 99: 9, 100: 10, -5: 0} {
		if got := isqrt(v); got != want {
			t.Errorf("isqrt(%d) = %d, want %d", v, got, want)
		}
	}
	for _, c := range [][3]int64{{5, 2, 3}, {4, 2, 2}, {-5, 2, -2}, {-7, 2, -3}, {1, 3, 0}, {2, 3, 1}} {
		if got := divRound(c[0], c[1]); got != c[2] {
			t.Errorf("divRound(%d, %d) = %d, want %d", c[0], c[1], got, c[2])
		}
	}
	acc := make([]int64, 3)
	span(acc, 32, 160)
	if acc[0] != 32 || acc[1] != 64 || acc[2] != 32 {
		t.Errorf("span = %v", acc)
	}
}
