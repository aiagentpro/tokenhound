package decode

import (
	"bytes"
	"encoding/base64"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// span is one decoded region of an input: input[start:end] decodes to data, and byte
// i of data comes from input[offsets[i]]. Span decoders are pure functions over their
// input and never fail: what does not decode is skipped or copied literally.
type span struct {
	start, end int
	data       []byte
	offsets    []int32
}

// Span filter thresholds (docs/detection.md).
const (
	// minDecoded is the shortest decoded span worth emitting.
	minDecoded = 8
	// printablePercent is the share of printable runes a decoded span needs.
	printablePercent = 95
	// minBase64Run is the shortest base64 run that is decoded.
	minBase64Run = 16
)

// keep reports whether a decoded span is emitted: it differs from its input bytes, is
// valid UTF-8, at least minDecoded bytes and mostly printable (decoding a raw key or
// a hash as base64 yields binary garbage, which is dropped).
func keep(in []byte, sp span) bool {
	if len(sp.data) < minDecoded || len(sp.offsets) != len(sp.data) || !utf8.Valid(sp.data) {
		return false
	}
	if sp.start < 0 || sp.end > len(in) || sp.start > sp.end || bytes.Equal(sp.data, in[sp.start:sp.end]) {
		return false
	}
	total, good := 0, 0
	for _, r := range string(sp.data) {
		total++
		if r == '\t' || r == '\n' || r == '\r' || unicode.IsPrint(r) {
			good++
		}
	}
	return good*100 >= printablePercent*total
}

// isSpace is ASCII white space.
func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}

func isQuote(b byte) bool { return b == '"' || b == '\'' }

// runs calls f for every maximal run of bytes for which in reports true.
func runs(data []byte, in func(byte) bool, f func(start, end int)) {
	for i := 0; i < len(data); {
		if !in(data[i]) {
			i++
			continue
		}
		j := i
		for j < len(data) && in(data[j]) {
			j++
		}
		f(i, j)
		i = j
	}
}

func isBase64Byte(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' ||
		b == '+' || b == '/' || b == '_' || b == '-'
}

// base64Spans decodes maximal runs of base64 characters (standard or URL-safe, padded
// or not) of at least minBase64Run characters. A run that mixes both alphabets is
// skipped.
func base64Spans(data []byte) []span {
	var out []span
	runs(data, isBase64Byte, func(start, end int) {
		if end-start < minBase64Run {
			return
		}
		run := data[start:end]
		hasStd := bytes.ContainsAny(run, "+/")
		hasURL := bytes.ContainsAny(run, "-_")
		if hasStd && hasURL {
			return
		}
		spanEnd := end
		for k := 0; k < 2 && spanEnd < len(data) && data[spanEnd] == '='; k++ {
			spanEnd++
		}
		if len(run)%4 == 1 {
			run = run[:len(run)-1]
		}
		enc := base64.RawStdEncoding
		if hasURL {
			enc = base64.RawURLEncoding
		}
		buf := make([]byte, enc.DecodedLen(len(run)))
		n, err := enc.Decode(buf, run)
		if err != nil || n == 0 {
			return
		}
		buf = buf[:n]
		offs := make([]int32, n)
		for i := range offs {
			offs[i] = int32(start + (4*i)/3)
		}
		out = append(out, span{start: start, end: spanEnd, data: buf, offsets: offs})
	})
	return out
}

func unhex(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	}
	return 0, false
}

// pctAt decodes a valid %XX triplet at data[i].
func pctAt(data []byte, i int) (byte, bool) {
	if i+2 >= len(data) || data[i] != '%' {
		return 0, false
	}
	h, ok1 := unhex(data[i+1])
	l, ok2 := unhex(data[i+2])
	return h<<4 | l, ok1 && ok2
}

// percentSpans decodes maximal runs of non-space, non-quote bytes that hold at least
// one valid %XX triplet. Invalid percent signs are copied literally; + stays +.
func percentSpans(data []byte) []span {
	var out []span
	runs(data, func(b byte) bool { return !isSpace(b) && !isQuote(b) }, func(start, end int) {
		if bytes.IndexByte(data[start:end], '%') < 0 {
			return
		}
		var dec []byte
		var offs []int32
		valid := false
		for i := start; i < end; {
			if b, ok := pctAt(data[:end], i); ok {
				dec = append(dec, b)
				offs = append(offs, int32(i))
				valid = true
				i += 3
				continue
			}
			dec = append(dec, data[i])
			offs = append(offs, int32(i))
			i++
		}
		if valid {
			out = append(out, span{start: start, end: end, data: dec, offsets: offs})
		}
	})
	return out
}

// hex4 decodes four hex digits at data[i].
func hex4(data []byte, i int) (rune, bool) {
	if i+4 > len(data) {
		return 0, false
	}
	var r rune
	for _, b := range data[i : i+4] {
		v, ok := unhex(b)
		if !ok {
			return 0, false
		}
		r = r<<4 | rune(v)
	}
	return r, true
}

var jsonSimple = map[byte]byte{'/': '/', '\\': '\\', '"': '"', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t'}

// jsonSpans decodes JSON string escapes in maximal runs of non-space bytes other than
// quotes that hold a backslash. Surrogate pairs are combined; lone surrogates and
// invalid or truncated escapes are copied literally.
func jsonSpans(data []byte) []span {
	var out []span
	runs(data, func(b byte) bool { return !isSpace(b) && !isQuote(b) }, func(start, end int) {
		if bytes.IndexByte(data[start:end], '\\') < 0 {
			return
		}
		seg := data[:end]
		var dec []byte
		var offs []int32
		put := func(at int, bs ...byte) {
			for _, b := range bs {
				dec = append(dec, b)
				offs = append(offs, int32(at))
			}
		}
		for i := start; i < end; {
			if seg[i] != '\\' || i+1 >= end {
				put(i, seg[i])
				i++
				continue
			}
			if b, ok := jsonSimple[seg[i+1]]; ok {
				put(i, b)
				i += 2
				continue
			}
			if seg[i+1] != 'u' {
				put(i, seg[i])
				i++
				continue
			}
			r, ok := hex4(seg, i+2)
			if !ok {
				put(i, seg[i])
				i++
				continue
			}
			n := 6
			if utf16.IsSurrogate(r) {
				r2, ok2 := rune(0), false
				if i+7 < end && seg[i+6] == '\\' && seg[i+7] == 'u' {
					r2, ok2 = hex4(seg, i+8)
				}
				c := utf16.DecodeRune(r, r2)
				if !ok2 || c == utf8.RuneError {
					put(i, seg[i:i+6]...) // lone surrogate: copied literally
					i += 6
					continue
				}
				r, n = c, 12
			}
			put(i, utf8.AppendRune(nil, r)...)
			i += n
		}
		out = append(out, span{start: start, end: end, data: dec, offsets: offs})
	})
	return out
}

// envSpans decodes the values of env-file lines `[export ]NAME=value`: single-quoted
// values are literal, double-quoted values unescape \\ \" \$ \` and \n \t \r, and bare
// values end at an inline " #" comment. The span is the value without its quotes.
func envSpans(data []byte) []span {
	var out []span
	for ls := 0; ls < len(data); {
		le := len(data)
		if i := bytes.IndexByte(data[ls:], '\n'); i >= 0 {
			le = ls + i
		}
		if sp, ok := envLine(data, ls, le); ok {
			out = append(out, sp)
		}
		ls = le + 1
	}
	return out
}

func isNameStart(b byte) bool { return b == '_' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' }
func isNameByte(b byte) bool  { return isNameStart(b) || b >= '0' && b <= '9' || b == '.' }
func isBlank(b byte) bool     { return b == ' ' || b == '\t' }

// envLine parses data[ls:le] as one env-file line.
func envLine(data []byte, ls, le int) (span, bool) {
	if le > ls && data[le-1] == '\r' {
		le--
	}
	i := ls
	skip := func() {
		for i < le && isBlank(data[i]) {
			i++
		}
	}
	skip()
	if j := i + len("export"); j < le && string(data[i:j]) == "export" && isBlank(data[j]) {
		i = j
		skip()
	}
	if i >= le || !isNameStart(data[i]) {
		return span{}, false
	}
	for i < le && isNameByte(data[i]) {
		i++
	}
	skip()
	if i >= le || data[i] != '=' {
		return span{}, false
	}
	i++
	skip()
	if i >= le {
		return span{}, false
	}
	switch data[i] {
	case '\'':
		j := bytes.IndexByte(data[i+1:le], '\'')
		if j < 0 {
			return span{}, false
		}
		s, e := i+1, i+1+j
		return literal(data, s, e), true
	case '"':
		return envDouble(data, i+1, le)
	}
	e := le
	for k := i; k+1 < le; k++ {
		if isBlank(data[k]) && data[k+1] == '#' {
			e = k
			break
		}
	}
	for e > i && isBlank(data[e-1]) {
		e--
	}
	return literal(data, i, e), true
}

// literal is the span data[s:e] copied as it is (kept only if another step changes it).
func literal(data []byte, s, e int) span {
	offs := make([]int32, e-s)
	for k := range offs {
		offs[k] = int32(s + k)
	}
	return span{start: s, end: e, data: bytes.Clone(data[s:e]), offsets: offs}
}

var envEscapes = map[byte]byte{'\\': '\\', '"': '"', '$': '$', '`': '`', 'n': '\n', 't': '\t', 'r': '\r'}

// envDouble decodes a double-quoted value starting at s (after the quote) up to its
// closing quote before le.
func envDouble(data []byte, s, le int) (span, bool) {
	var dec []byte
	var offs []int32
	for i := s; i < le; {
		switch b := data[i]; {
		case b == '"':
			return span{start: s, end: i, data: dec, offsets: offs}, true
		case b == '\\' && i+1 < le:
			if c, ok := envEscapes[data[i+1]]; ok {
				dec = append(dec, c)
				offs = append(offs, int32(i))
				i += 2
				continue
			}
			dec = append(dec, b)
			offs = append(offs, int32(i))
			i++
		default:
			dec = append(dec, b)
			offs = append(offs, int32(i))
			i++
		}
	}
	return span{}, false // no closing quote
}
