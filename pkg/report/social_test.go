package report

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/report/social"
)

const (
	testHeadline = "Find the AI keys your coding agents have spread, see which are live and what they cost, and stop them going public."
	testFooter   = "npx tokenhound"
)

func TestSocialPreview(t *testing.T) {
	var a, b bytes.Buffer
	// Through the registered hook, as tools/socialpreview calls it.
	if err := social.Render(&a, testHeadline, testFooter); err != nil {
		t.Fatal(err)
	}
	if err := renderPoster(&b, testHeadline, testFooter); err != nil {
		t.Fatal(err)
	}
	p := a.Bytes()
	if !bytes.Equal(p, b.Bytes()) {
		t.Error("two renders differ")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(p))
	if err != nil || cfg.Width != 1280 || cfg.Height != 640 {
		t.Fatalf("config = %+v (%v), want 1280x640", cfg, err)
	}
	var texts []string
	for _, c := range pngChunks(t, p) {
		if c.typ == "tEXt" {
			texts = append(texts, string(c.data))
		}
	}
	if len(texts) != 1 || texts[0] != "Description\x00"+testHeadline {
		t.Errorf("text chunks = %q, want one Description with the headline", texts)
	}

	img, err := png.Decode(bytes.NewReader(p))
	if err != nil {
		t.Fatal(err)
	}
	checkPixel(t, img, 2, 2, colorInk, "background corner")
	checkPixel(t, img, social.Width-3, social.Height-3, colorInk, "background corner")
	checkPixel(t, img, social.Width/2, socialRuleY+1, colorHound, "accent rule")
	if !hasColorInRect(img, image.Rect(socialMargin, socialWordmarkY-60, socialMargin+400, socialWordmarkY), colorHound) {
		t.Error("no Hound amber wordmark")
	}
	if !hasColorInRect(img, image.Rect(socialMargin, socialHeadTop, social.Width-socialMargin, socialRuleY), colorText) {
		t.Error("no headline text")
	}
	if !hasColorInRect(img, image.Rect(socialMargin, socialFooterY-24, social.Width-socialMargin, socialFooterY+4), colorMuted) {
		t.Error("no footer text")
	}
	// Nothing is drawn in the margins (GitHub crops previews at the edges).
	for _, r := range []image.Rectangle{
		image.Rect(0, 0, socialMargin-4, social.Height),
		image.Rect(social.Width-socialMargin+4, 0, social.Width, social.Height),
		image.Rect(0, social.Height-40, social.Width, social.Height),
	} {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if got := img.At(x, y); !sameRGBA(got, colorInk) {
					t.Fatalf("pixel (%d,%d) in the margin is %v, want ink", x, y, got)
				}
			}
		}
	}
}

func sameRGBA(c interface{ RGBA() (r, g, b, a uint32) }, want interface{ RGBA() (r, g, b, a uint32) }) bool {
	r1, g1, b1, a1 := c.RGBA()
	r2, g2, b2, a2 := want.RGBA()
	return r1 == r2 && g1 == g2 && b1 == b2 && a1 == a2
}

func TestSocialPreviewHeadlineTooLong(t *testing.T) {
	var buf bytes.Buffer
	long := strings.Repeat(testHeadline+" ", 3)
	if err := renderPoster(&buf, long, testFooter); !errors.Is(err, social.ErrHeadlineTooLong) {
		t.Fatalf("err = %v, want ErrHeadlineTooLong", err)
	}
	if buf.Len() != 0 {
		t.Error("wrote a PNG for a headline that does not fit")
	}
}
