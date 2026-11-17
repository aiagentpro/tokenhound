package report

// verdana11 holds the advance widths of 11px Verdana, in hundredths of a pixel, for
// ASCII 32 to 126 (index 0 is the space). The values come from the MIT-licensed
// anafanafo data (data/verdana-11px-normal.json, version 2.0.0), the table shields.io
// uses to size its badges; see NOTICE.
var verdana11 = [95]int{
	387, 433, 505, 900, 699, 1184, 799, 295, 500, 500, 699, 900, 400, 500, 400, 500, // ' ' to '/'
	699, 699, 699, 699, 699, 699, 699, 699, 699, 699, 500, 500, 900, 900, 900, 600, // '0' to '?'
	1100, 752, 754, 768, 848, 696, 632, 853, 827, 463, 500, 762, 612, 927, 823, 866, // '@' to 'O'
	663, 866, 765, 752, 678, 805, 752, 1088, 754, 677, 754, 500, 500, 500, 900, 699, // 'P' to '_'
	699, 661, 685, 573, 685, 655, 387, 685, 696, 302, 379, 651, 302, 1070, 696, 668, // '`' to 'o'
	685, 685, 469, 573, 433, 696, 651, 900, 651, 651, 578, 698, 500, 698, 900, // 'p' to '~'
}

// verdanaMiddleDot is the width of U+00B7 (middle dot) in hundredths of a pixel.
const verdanaMiddleDot = 400

// verdanaFallback is the width used for any other rune: the widest ASCII glyph, so
// an unexpected rune never makes the badge too narrow.
const verdanaFallback = 1184

// verdanaWidth returns the width of s in 11px Verdana, in whole pixels, rounded the
// way shields.io does: truncated, then bumped to the next odd number for pixel grid
// alignment.
func verdanaWidth(s string) int {
	total := 0
	for _, r := range s {
		switch {
		case r >= 32 && r <= 126:
			total += verdana11[r-32]
		case r == 0xB7:
			total += verdanaMiddleDot
		default:
			total += verdanaFallback
		}
	}
	w := total / 100
	if w%2 == 0 {
		w++
	}
	return w
}
