//go:build e2e

package adoption_test

import (
	"bytes"
	"image/png"
	"path/filepath"
	"strings"
	"testing"
)

const blockerVisibility = "Nobody sees the results"

// TestVisibilityBadge: `--format badge` is an SVG README badge with the grade letter
// and live count, and the headline as its title, for a leaking and a clean repository.
func TestVisibilityBadge(t *testing.T) {
	e := row(t, blockerVisibility, "a README badge shows the grade")
	key := e.key("openai", 261)
	truth := e.truth(truthEntry{key: key, provider: "openai", status: "live", tier: "tier-2"})
	clean := e.repo()
	res := e.bench("clean badge", clean.Dir, truth, nil, "scan", ".", "--format", "badge")
	if res.Code != 0 || !strings.HasPrefix(res.Stdout, "<svg ") || !strings.Contains(res.Stdout, `aria-label="tokenhound: A`) {
		t.Errorf("clean repository badge: exit %d\n%s", res.Code, res.Stdout)
	}

	r := e.repo()
	r.Write("app.env", "OPENAI_API_KEY="+key+"\n")
	res = e.bench("badge", r.Dir, truth, nil, "scan", ".", "--include-test-keys", "--format", "badge")
	svg := res.Stdout
	if res.Code != 1 || !strings.HasPrefix(svg, "<svg ") || !strings.HasSuffix(strings.TrimSpace(svg), "</svg>") {
		t.Fatalf("badge: exit %d, not an SVG document\n%s", res.Code, svg)
	}
	for _, want := range []string{`aria-label="tokenhound: F &#183; 1 live"`, "<title>1 live key, $", "grade F</title>"} {
		if !strings.Contains(svg, want) {
			t.Errorf("badge lacks %q:\n%s", want, svg)
		}
	}
}

// TestVisibilityCard: `--format card` writes a 1200x630 PNG share card with totals
// only, and prints its alt text (the headline) and an <img> snippet; neither names
// the repository.
func TestVisibilityCard(t *testing.T) {
	e := row(t, blockerVisibility, "a PNG share card with totals only")
	key := e.key("anthropic", 271)
	truth := e.truth(truthEntry{key: key, provider: "anthropic", status: "live", tier: "tier-1"})
	r := e.repo()
	r.Write("app.env", "ANTHROPIC_API_KEY="+key+"\n")
	out := filepath.Join(t.TempDir(), "card.png")

	res := e.bench("card", r.Dir, truth, nil, "scan", ".", "--include-test-keys", "--format", "card", "-o", out, "--quiet")
	if res.Code != 1 {
		t.Fatalf("card: exit %d\n%s", res.Code, res.Stderr)
	}
	data := e.recordFile("card file", out)
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("the card is not a PNG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 1200 || b.Dy() != 630 {
		t.Errorf("card is %dx%d, want 1200x630", b.Dx(), b.Dy())
	}
	stderr := stripBanner(res.Stderr)
	alt, _, _ := strings.Cut(strings.TrimPrefix(stderr, "Alt text: "), "\n")
	if !strings.HasPrefix(stderr, "Alt text: 1 live key, $") || !strings.HasSuffix(alt, "grade F") {
		t.Errorf("stderr does not start with the alt text headline:\n%s", stderr)
	}
	if !strings.Contains(stderr, `<img src="card.png" alt="`+alt+`">`) {
		t.Errorf("stderr lacks the <img> snippet:\n%s", stderr)
	}
	repoName := filepath.Base(r.Dir)
	if strings.Contains(stderr, repoName) || bytes.Contains(data, []byte(repoName)) {
		t.Errorf("the card or its alt text names the repository %q", repoName)
	}
}
