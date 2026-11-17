// Package leakcheck is the one AD-3 leak checker of the test suites: it looks for
// more of a generated key than its redacted form in a captured output, raw and in
// its JSON-escaped, URL-encoded and base64-encoded views, and reports each hit by
// format, file, byte offset, encoding and finding id, never by the matched text.
package leakcheck

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strconv"
	"unicode/utf8"

	"github.com/aiagentpro/tokenhound/internal/secret"
)

// Encodings a hit can be found in.
const (
	EncodingRaw    = "raw"
	EncodingJSON   = "json"
	EncodingURL    = "url"
	EncodingBase64 = "base64"
)

// UnknownID is the finding id of a key that matches no finding of the Report.
const UnknownID = "unknown"

// minBase64Run is the shortest run of base64 characters that is decoded.
const minBase64Run = 8

// maxBase64Depth bounds nested base64 decoding (a key encoded three times is found).
const maxBase64Depth = 3

// Key is one generated key and the id of the finding it belongs to.
type Key struct {
	Value     string
	FindingID string
}

// Hit is one place where an output holds more of a key than its redacted form. It
// never holds key material: its String and Error name the place, not the text.
type Hit struct {
	Format    string
	File      string
	Offset    int
	Encoding  string
	FindingID string
}

// String describes the hit without the matched substring.
func (h Hit) String() string {
	return fmt.Sprintf("key material leaked: format=%s file=%s offset=%d encoding=%s finding=%s",
		h.Format, h.File, h.Offset, h.Encoding, h.FindingID)
}

// Error is String, so a Hit can be returned as an error.
func (h Hit) Error() string { return h.String() }

// Window is the number of visible key characters an output may show for a key of n
// characters: 10 (6 leading and 4 trailing) for keys of 20 or more, else 6. A run of
// Window(n)+1 contiguous key characters is a leak.
func Window(n int) int {
	if n >= 20 {
		return 10
	}
	return 6
}

// Keys wraps values as Keys with an unknown finding id.
func Keys(values ...string) []Key {
	out := make([]Key, len(values))
	for i, v := range values {
		out[i] = Key{Value: v, FindingID: UnknownID}
	}
	return out
}

// Redacted returns the redacted form TokenHound shows for key (secret.Split).
func Redacted(key string) string {
	r := []rune(key)
	pre, suf := secret.Split(len(r))
	return string(r[:pre]) + "..." + string(r[len(r)-suf:]) + " (" + strconv.Itoa(len(r)) + ")"
}

// IDsFromReport resolves the finding id of each key by matching its redacted form
// (prefix, suffix and length) against the findings and credential parts of a JSON
// Report. A key that matches no finding gets UnknownID; one whose redacted form
// several findings share gets their ids joined by "|".
func IDsFromReport(jsonReport []byte, keys []string) []Key {
	var rep struct {
		Findings []struct {
			ID              string `json:"id"`
			Redacted        string `json:"redacted"`
			CredentialParts []struct {
				Redacted string `json:"redacted"`
			} `json:"credential_parts"`
		} `json:"findings"`
	}
	ids := map[string][]string{}
	if err := json.Unmarshal(jsonReport, &rep); err == nil {
		add := func(red, id string) {
			for _, have := range ids[red] {
				if have == id {
					return
				}
			}
			ids[red] = append(ids[red], id)
		}
		for _, f := range rep.Findings {
			add(f.Redacted, f.ID)
			for _, p := range f.CredentialParts {
				add(p.Redacted, f.ID)
			}
		}
	}
	out := make([]Key, len(keys))
	for i, k := range keys {
		id := UnknownID
		if m := ids[Redacted(k)]; len(m) > 0 {
			id = m[0]
			for _, o := range m[1:] {
				id += "|" + o
			}
		}
		out[i] = Key{Value: k, FindingID: id}
	}
	return out
}

// PNGChunks returns the payload of every chunk of b when b is a PNG, else nil.
func PNGChunks(b []byte) [][]byte {
	if !bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) {
		return nil
	}
	var out [][]byte
	for rest := b[8:]; len(rest) >= 12; {
		n := binary.BigEndian.Uint32(rest)
		if uint64(len(rest)) < 12+uint64(n) {
			break
		}
		out = append(out, rest[8:8+n])
		rest = rest[12+n:]
	}
	return out
}

// CheckOutput is Check of data plus, when data is a PNG, of every chunk payload as
// file "<file> chunk <n>".
func CheckOutput(format, file string, data []byte, keys []Key) []Hit {
	hits := Check(format, file, data, keys)
	for i, c := range PNGChunks(data) {
		hits = append(hits, Check(format, file+" chunk "+strconv.Itoa(i), c, keys)...)
	}
	return hits
}

// Check returns every hit of keys in data: a run of Window(len(key))+1 contiguous key
// characters found raw, after JSON-string unescaping, after URL percent-decoding or
// inside a decoded base64 run (standard or URL alphabet, padded or not, nested up to
// three times). Offsets are byte offsets into data; for a decoded view, the start of
// the escape region or of the base64 run. For a key shorter than its window plus one
// the run is the whole key: such a key is a hit only when it appears in full.
func Check(format, file string, data []byte, keys []Key) []Hit {
	idx := newIndex(keys)
	if idx.empty() {
		return nil
	}
	c := &checker{idx: idx, format: format, file: file, keys: keys, seen: map[seenKey]bool{}}
	c.scan(data, nil, EncodingRaw)
	if v, m := jsonView(data); v != nil {
		c.scan(v, m, EncodingJSON)
	}
	if v, m := urlView(data); v != nil {
		c.scan(v, m, EncodingURL)
	}
	c.base64(data, 0, 0)
	return c.hits
}

// index maps every window+1 run of every key to the keys holding it, per run length.
type index struct {
	byLen map[int]map[string][]int
}

func newIndex(keys []Key) index {
	idx := index{byLen: map[int]map[string][]int{}}
	for i, k := range keys {
		l := min(Window(utf8.RuneCountInString(k.Value))+1, len(k.Value))
		if l == 0 {
			continue
		}
		m := idx.byLen[l]
		if m == nil {
			m = map[string][]int{}
			idx.byLen[l] = m
		}
		for j := 0; j+l <= len(k.Value); j++ {
			w := k.Value[j : j+l]
			if s := m[w]; len(s) == 0 || s[len(s)-1] != i {
				m[w] = append(s, i)
			}
		}
	}
	return idx
}

func (x index) empty() bool { return len(x.byLen) == 0 }

type seenKey struct {
	key, offset int
	encoding    string
}

type checker struct {
	idx          index
	format, file string
	keys         []Key
	hits         []Hit
	seen         map[seenKey]bool
}

// scan finds every window run of a key in view. origin maps each view byte to its
// data offset, plus one closing entry (nil: the view is data). A run whose data span
// is exactly as long as the run holds no escape: the raw view reports it. Overlapping
// runs of one key are one hit.
func (c *checker) scan(view []byte, origin []int, enc string) {
	c.scanAt(view, enc, func(start, end int) (int, bool) {
		if origin == nil {
			return start, true
		}
		return origin[start], origin[end]-origin[start] != end-start
	})
}

// scanAt reports the runs of view; at maps a view span to the data offset of the hit
// and whether it counts.
func (c *checker) scanAt(view []byte, enc string, at func(start, end int) (int, bool)) {
	last := map[int]int{} // key -> view end of its last counted run
	for l, m := range c.idx.byLen {
		for i := 0; i+l <= len(view); i++ {
			ks, ok := m[string(view[i:i+l])]
			if !ok {
				continue
			}
			for _, k := range ks {
				if end, ok := last[k]; ok && i < end {
					last[k] = i + l
					continue
				}
				off, counts := at(i, i+l)
				if !counts {
					continue
				}
				last[k] = i + l
				sk := seenKey{key: k, offset: off, encoding: enc}
				if c.seen[sk] {
					continue
				}
				c.seen[sk] = true
				c.hits = append(c.hits, Hit{Format: c.format, File: c.file, Offset: off, Encoding: enc, FindingID: c.keys[k].FindingID})
			}
		}
	}
}

// base64 decodes every base64 run of data (at every 4-byte alignment) and scans the
// decoded bytes. At depth 0 data is the output and a hit is at the start of its run;
// deeper, data was decoded from the run at outer, and every hit is at outer.
func (c *checker) base64(data []byte, outer, depth int) {
	if depth >= maxBase64Depth {
		return
	}
	for i := 0; i < len(data); {
		if !isB64(data[i]) {
			i++
			continue
		}
		j := i
		for j < len(data) && isB64(data[j]) {
			j++
		}
		if j-i >= minBase64Run {
			run := make([]byte, j-i)
			for k, b := range data[i:j] {
				switch b {
				case '-':
					b = '+'
				case '_':
					b = '/'
				}
				run[k] = b
			}
			off := outer
			if depth == 0 {
				off = i
			}
			for a := 0; a < 4 && len(run)-a >= minBase64Run; a++ {
				s := run[a:]
				if len(s)%4 == 1 {
					s = s[:len(s)-1]
				}
				dec := make([]byte, base64.RawStdEncoding.DecodedLen(len(s)))
				n, err := base64.RawStdEncoding.Decode(dec, s)
				if err != nil {
					continue
				}
				dec = dec[:n]
				c.scanAt(dec, EncodingBase64, func(int, int) (int, bool) { return off, true })
				c.base64(dec, off, depth+1)
			}
		}
		i = j
	}
}

func isB64(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '+' || b == '/' || b == '-' || b == '_'
}

// jsonView unescapes every JSON string escape of data (\uXXXX, \/, \" and the
// others) and returns the view and the data offset of each view byte, or nil when
// data has no escape.
func jsonView(data []byte) ([]byte, []int) {
	if bytes.IndexByte(data, '\\') < 0 {
		return nil, nil
	}
	view := make([]byte, 0, len(data))
	origin := make([]int, 0, len(data))
	put := func(at int, b ...byte) {
		for _, x := range b {
			view = append(view, x)
			origin = append(origin, at)
		}
	}
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' || i+1 >= len(data) {
			put(i, data[i])
			continue
		}
		switch e := data[i+1]; e {
		case '"', '\\', '/':
			put(i, e)
			i++
		case 'b', 'f', 'n', 'r', 't':
			put(i, controlEscapes[e])
			i++
		case 'u':
			if i+6 > len(data) {
				put(i, data[i])
				continue
			}
			v, err := strconv.ParseUint(string(data[i+2:i+6]), 16, 16)
			if err != nil {
				put(i, data[i])
				continue
			}
			put(i, utf8.AppendRune(nil, rune(v))...)
			i += 5
		default:
			put(i, data[i])
		}
	}
	return view, append(origin, len(data))
}

var controlEscapes = map[byte]byte{'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t'}

// urlView percent-decodes data (%XX and + as a space) and returns the view and the
// data offset of each view byte, or nil when data has nothing to decode.
func urlView(data []byte) ([]byte, []int) {
	if bytes.IndexByte(data, '%') < 0 && bytes.IndexByte(data, '+') < 0 {
		return nil, nil
	}
	view := make([]byte, 0, len(data))
	origin := make([]int, 0, len(data))
	for i := 0; i < len(data); i++ {
		switch {
		case data[i] == '%' && i+2 < len(data) && isHex(data[i+1]) && isHex(data[i+2]):
			v, _ := strconv.ParseUint(string(data[i+1:i+3]), 16, 8)
			view = append(view, byte(v))
			origin = append(origin, i)
			i += 2
		case data[i] == '+':
			view = append(view, ' ')
			origin = append(origin, i)
		default:
			view = append(view, data[i])
			origin = append(origin, i)
		}
	}
	return view, append(origin, len(data))
}

func isHex(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'f' || b >= 'A' && b <= 'F'
}
