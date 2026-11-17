package report

import (
	"cmp"
	"image"
	"slices"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// The share card must be byte-identical on every OS and architecture. The vector
// rasterizer of golang.org/x/image works in float32 and has SIMD code paths, so its
// glyph masks can differ by a bit between amd64 and arm64. intFace replaces only the
// glyph rasterizer with one that uses integer arithmetic throughout; layout (advance,
// kerning, bounds, metrics) still comes from the font.Face it wraps, which sfnt
// computes in fixed point.

// Rasterizer precision: subRows samples per pixel row, coordinates in 26.6 units.
const (
	subRows   = 16
	subStep   = 64 / subRows
	fullCover = subRows * 64
	// flatTol is the maximum distance, in 26.6 units, between a curve and its
	// flattened polyline (4 = 1/16 px).
	flatTol = 4
	// maxSteps caps the line segments one curve is split into.
	maxSteps = 64
)

// intFace is a font.Face whose Glyph is rasterized with integer arithmetic.
type intFace struct {
	font.Face
	f    *sfnt.Font
	ppem fixed.Int26_6
	buf  sfnt.Buffer
}

// newIntFace wraps face, which must be f at size pixels (72 DPI).
func newIntFace(face font.Face, f *sfnt.Font, size int) *intFace {
	return &intFace{Face: face, f: f, ppem: fixed.I(size)}
}

// Glyph satisfies font.Face. It mirrors opentype.Face.Glyph: dr is the integer pixel
// box of the glyph drawn at dot.
func (g *intFace) Glyph(dot fixed.Point26_6, r rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	advance, ok := g.GlyphAdvance(r)
	if !ok {
		return image.Rectangle{}, nil, image.Point{}, 0, false
	}
	x, err := g.f.GlyphIndex(&g.buf, r)
	if err != nil {
		return image.Rectangle{}, nil, image.Point{}, 0, false
	}
	segs, err := g.f.LoadGlyph(&g.buf, x, g.ppem, nil)
	if err != nil {
		return image.Rectangle{}, nil, image.Point{}, 0, false
	}
	b := segs.Bounds().Add(dot)
	dr := image.Rect(b.Min.X.Floor(), b.Min.Y.Floor(), b.Max.X.Ceil(), b.Max.Y.Ceil())
	if dr.Empty() {
		return image.Rectangle{}, nil, image.Point{}, advance, x != 0
	}
	// Bias from glyph space to mask space, in 26.6 units.
	bx := int64(dot.X) - int64(dr.Min.X)*64
	by := int64(dot.Y) - int64(dr.Min.Y)*64
	pt := func(p fixed.Point26_6) ipoint { return ipoint{int64(p.X) + bx, int64(p.Y) + by} }

	var edges []edge
	var start, cur ipoint
	line := func(to ipoint) {
		if to.y != cur.y {
			edges = append(edges, edge{cur, to})
		}
		cur = to
	}
	for _, s := range segs {
		switch s.Op {
		case sfnt.SegmentOpMoveTo:
			line(start) // close the previous contour
			cur, start = pt(s.Args[0]), pt(s.Args[0])
		case sfnt.SegmentOpLineTo:
			line(pt(s.Args[0]))
		case sfnt.SegmentOpQuadTo:
			p0, p1, p2 := cur, pt(s.Args[0]), pt(s.Args[1])
			n := steps(manhattan(p0.x-2*p1.x+p2.x, p0.y-2*p1.y+p2.y), 4)
			for i := int64(1); i <= n; i++ {
				a, b2 := n-i, i
				d := n * n
				line(ipoint{
					divRound(a*a*p0.x+2*a*b2*p1.x+b2*b2*p2.x, d),
					divRound(a*a*p0.y+2*a*b2*p1.y+b2*b2*p2.y, d),
				})
			}
		case sfnt.SegmentOpCubeTo:
			p0, p1, p2, p3 := cur, pt(s.Args[0]), pt(s.Args[1]), pt(s.Args[2])
			dev := max(manhattan(p0.x-2*p1.x+p2.x, p0.y-2*p1.y+p2.y), manhattan(p1.x-2*p2.x+p3.x, p1.y-2*p2.y+p3.y))
			n := steps(3*dev, 4)
			for i := int64(1); i <= n; i++ {
				a, b2 := n-i, i
				d := n * n * n
				line(ipoint{
					divRound(a*a*a*p0.x+3*a*a*b2*p1.x+3*a*b2*b2*p2.x+b2*b2*b2*p3.x, d),
					divRound(a*a*a*p0.y+3*a*a*b2*p1.y+3*a*b2*b2*p2.y+b2*b2*b2*p3.y, d),
				})
			}
		}
	}
	line(start)

	mask := image.NewAlpha(image.Rect(0, 0, dr.Dx(), dr.Dy()))
	rasterize(mask, edges)
	return dr, mask, image.Point{}, advance, x != 0
}

type ipoint struct{ x, y int64 }

type edge struct{ a, b ipoint }

type crossing struct {
	x   int64
	dir int
}

// rasterize fills mask with the non-zero winding coverage of the closed polyline
// edges (26.6 units, mask space). Each pixel row is sampled at subRows rows; along a
// sample row the coverage is exact to 1/64 px.
func rasterize(mask *image.Alpha, edges []edge) {
	w, h := mask.Rect.Dx(), mask.Rect.Dy()
	maxX := int64(w) * 64
	acc := make([]int64, w)
	var xs []crossing
	for py := range h {
		clear(acc)
		for j := range subRows {
			y := int64(py)*64 + int64(j*subStep) + subStep/2
			xs = xs[:0]
			for _, e := range edges {
				a, b, dir := e.a, e.b, 1
				if a.y > b.y {
					a, b, dir = b, a, -1
				}
				if y < a.y || y >= b.y {
					continue
				}
				xs = append(xs, crossing{a.x + divRound((b.x-a.x)*(y-a.y), b.y-a.y), dir})
			}
			slices.SortFunc(xs, func(p, q crossing) int {
				return cmp.Or(cmp.Compare(p.x, q.x), cmp.Compare(p.dir, q.dir))
			})
			wind := 0
			for i, c := range xs {
				wind += c.dir
				if wind != 0 && i+1 < len(xs) {
					span(acc, min(max(c.x, 0), maxX), min(max(xs[i+1].x, 0), maxX))
				}
			}
		}
		row := mask.Pix[py*mask.Stride : py*mask.Stride+w]
		for px, v := range acc {
			row[px] = uint8((min(v, fullCover)*255 + fullCover/2) / fullCover)
		}
	}
}

// span adds the coverage of [x0, x1) (26.6 units) on one sample row to acc.
func span(acc []int64, x0, x1 int64) {
	if x1 <= x0 {
		return
	}
	p0, p1 := x0/64, x1/64
	if p0 == p1 {
		acc[p0] += x1 - x0
		return
	}
	acc[p0] += 64 - x0%64
	for p := p0 + 1; p < p1; p++ {
		acc[p] += 64
	}
	if p1 < int64(len(acc)) {
		acc[p1] += x1 % 64
	}
}

// steps returns how many line segments keep a curve with second difference dev
// (scaled by the curve's error constant k: error ~ dev / (k * n*n)) within flatTol.
func steps(dev int64, k int64) int64 {
	n := isqrt(dev/(k*flatTol)) + 1
	return min(n, maxSteps)
}

func manhattan(x, y int64) int64 { return abs64(x) + abs64(y) }

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// isqrt is the integer square root of v >= 0.
func isqrt(v int64) int64 {
	if v <= 0 {
		return 0
	}
	r := int64(1)
	for r*r <= v {
		r <<= 1
	}
	lo, hi := r>>1, r
	for lo+1 < hi {
		m := (lo + hi) / 2
		if m*m <= v {
			lo = m
		} else {
			hi = m
		}
	}
	return lo
}

// divRound divides a by b > 0, rounding half up, with floor semantics for negative a.
func divRound(a, b int64) int64 {
	n := 2*a + b
	d := 2 * b
	q := n / d
	if n%d != 0 && n < 0 {
		q--
	}
	return q
}
