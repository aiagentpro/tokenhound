package report

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"

	"github.com/aiagentpro/tokenhound/internal/report/social"
)

// The repository social preview (DESIGN.md visual identity): the image GitHub shows
// when the repository link is shared. It uses the share card's fonts, colours and
// integer rasterizer, so it is byte-identical on every OS. It is not library API:
// renderPoster is registered with internal/report/social, which tools/socialpreview
// calls with the headline and footer it owns.
const (
	socialMargin    = 80
	socialWordmarkY = 150 // wordmark baseline
	socialHeadTop   = 250 // top of the first headline line's capitals
	socialRuleY     = 500
	socialFooterY   = 568 // footer baseline
)

func init() { social.Register(renderPoster) }

// socialHeadlineSizes are tried in order until the headline fits in
// social.MaxHeadlineLines lines.
var socialHeadlineSizes = []int{56, 52, 48, 44}

// renderPoster writes the social.Width x social.Height PNG preview with headline and
// footer, and the headline as its tEXt "Description". It returns
// social.ErrHeadlineTooLong when the headline needs more than social.MaxHeadlineLines
// lines at the smallest size.
func renderPoster(w io.Writer, headline, footer string) error {
	img, err := drawSocialPreview(headline, footer)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return fmt.Errorf("%w: %w", ErrWrite, err)
	}
	out, err := withDescription(buf.Bytes(), headline)
	if err != nil {
		return err
	}
	if _, err := w.Write(out); err != nil {
		return fmt.Errorf("%w: %w", ErrWrite, err)
	}
	return nil
}

func drawSocialPreview(headline, footer string) (*image.RGBA, error) {
	fs, err := loadFonts()
	if err != nil {
		return nil, err
	}
	face := func(f *opentype.Font, size int) font.Face {
		fc, _ := opentype.NewFace(f, &opentype.FaceOptions{Size: float64(size), DPI: 72, Hinting: font.HintingNone})
		return newIntFace(fc, f, size)
	}
	img := image.NewRGBA(image.Rect(0, 0, social.Width, social.Height))
	draw.Draw(img, img.Bounds(), image.NewUniform(colorInk), image.Point{}, draw.Src)

	text(img, face(fs.bold, 72), colorHound, socialMargin, socialWordmarkY, cardWordmark)

	var (
		hf    font.Face
		lines []string
		size  int
	)
	for _, size = range socialHeadlineSizes {
		hf = face(fs.bold, size)
		lines = wrapText(hf, headline, social.Width-2*socialMargin)
		if len(lines) <= social.MaxHeadlineLines {
			break
		}
	}
	if len(lines) > social.MaxHeadlineLines {
		return nil, social.ErrHeadlineTooLong
	}
	lineH := (size*12 + 5) / 10
	y := socialHeadTop + hf.Metrics().CapHeight.Round()
	for _, l := range lines {
		text(img, hf, colorText, socialMargin, y, l)
		y += lineH
	}

	draw.Draw(img, image.Rect(socialMargin, socialRuleY, social.Width-socialMargin, socialRuleY+cardRuleH),
		image.NewUniform(colorHound), image.Point{}, draw.Src)
	text(img, face(fs.regular, 28), colorMuted, socialMargin, socialFooterY, footer)
	return img, nil
}
