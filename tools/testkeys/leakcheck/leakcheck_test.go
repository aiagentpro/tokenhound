package leakcheck

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"net/url"
	"strings"
	"testing"
)

// The keys below are made-up strings in the shape of a test key; none is real.
const (
	longKey  = "sk-proj-abcdefghijklmnoTOKENHOUNDTEST" // 37 chars: window 10
	shortKey = "qwertyuTESTXYZ1"                       // 15 chars: window 6
)

// assertClean fails when any hit text holds 7 or more contiguous characters of key.
func assertClean(t *testing.T, key string, hits []Hit) {
	t.Helper()
	for _, h := range hits {
		for _, s := range []string{h.String(), h.Error(), fmt.Sprintf("%v %+v", h, h)} {
			for i := 0; i+7 <= len(key); i++ {
				if strings.Contains(s, key[i:i+7]) {
					t.Fatalf("hit message holds key material at key offset %d", i)
				}
			}
		}
	}
}

func one(t *testing.T, hits []Hit, enc string, off int) {
	t.Helper()
	if len(hits) != 1 {
		t.Fatalf("got %d hits, want 1: %v", len(hits), hits)
	}
	h := hits[0]
	if h.Encoding != enc || h.Offset != off || h.Format != "fmt" || h.File != "stdout" || h.FindingID != "th_1" {
		t.Fatalf("hit = %v, want encoding %s offset %d", h, enc, off)
	}
}

func TestLeakCheckMatrix(t *testing.T) {
	keys := []Key{{Value: longKey, FindingID: "th_1"}}
	short := []Key{{Value: shortKey, FindingID: "th_1"}}
	b64 := base64.StdEncoding.EncodeToString([]byte(longKey))
	b64url := base64.RawURLEncoding.EncodeToString([]byte(longKey))
	jsonEsc := strings.NewReplacer("-", `\u002d`, "_", `\u005f`, "/", `\/`).Replace(longKey)
	cases := []struct {
		name, data string
		keys       []Key
		enc        string // "" means no hit
		off        int
	}{
		{"redacted form", "chip sk-pro...TEST (37) end", keys, "", 0},
		{"11 chars of a 37-char key", "abc sk-proj-abc x", keys, EncodingRaw, 4},
		{"10 chars of a 37-char key", "abc sk-proj-ab x", keys, "", 0},
		{"7 chars of a 15-char key", "zz qwertyu zz", short, EncodingRaw, 3},
		{"6 chars of a 15-char key", "zz qwerty zz", short, "", 0},
		{"whole key raw is one hit", "k=" + longKey + "\n", keys, EncodingRaw, 2},
		{"base64", "token: " + b64 + "\n", keys, EncodingBase64, 7},
		{"base64 url alphabet unpadded", `"x":"` + b64url + `"`, keys, EncodingBase64, 5},
		{"base64 nested", "n " + base64.StdEncoding.EncodeToString([]byte(base64.StdEncoding.EncodeToString([]byte(longKey)))), keys, EncodingBase64, 2},
		{"url encoded", "u=" + strings.ReplaceAll(longKey, "-", "%2D"), keys, EncodingURL, 2},
		{"url query escaped", "q=a+b&u=" + url.QueryEscape("sk/proj/abcdefghijklmnoTOKENHOUNDTEST"), []Key{{Value: "sk/proj/abcdefghijklmnoTOKENHOUNDTEST", FindingID: "th_1"}}, EncodingURL, 8},
		{"percent every byte", "u=sk%2Dproj%2Dabcdefgh", keys, EncodingURL, 2},
		{"json escaped", `{"k": "` + jsonEsc + `"}`, keys, EncodingJSON, 7},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hits := Check("fmt", "stdout", []byte(tc.data), tc.keys)
			assertClean(t, tc.keys[0].Value, hits)
			if tc.enc == "" {
				if len(hits) != 0 {
					t.Fatalf("unexpected hits: %v", hits)
				}
				return
			}
			// A URL-encoded key also has raw runs; the encoded hit is the one asked for.
			var got []Hit
			for _, h := range hits {
				if h.Encoding == tc.enc {
					got = append(got, h)
				}
			}
			one(t, got, tc.enc, tc.off)
		})
	}
}

// TestLeakCheckEncodedOnly: an encoded key gives one hit in its encoded view; the
// decoded views do not report spans the raw view already holds.
func TestLeakCheckEncodedOnly(t *testing.T) {
	keys := []Key{{Value: longKey, FindingID: "th_1"}}
	for name, data := range map[string]string{
		EncodingBase64: base64.StdEncoding.EncodeToString([]byte(longKey)),
		EncodingJSON:   strings.ReplaceAll(longKey, "-", `\u002d`),
		EncodingURL:    strings.ReplaceAll(longKey, "-", "%2D"),
	} {
		var encoded []Hit
		for _, h := range Check("fmt", "stdout", []byte(data), keys) {
			// json and url keep a raw run (abcdefghijklmnopTOKENHOUNDTEST) between escapes.
			if h.Encoding != EncodingRaw {
				encoded = append(encoded, h)
			}
		}
		if len(encoded) != 1 || encoded[0].Encoding != name || encoded[0].Offset != 0 {
			t.Errorf("%s: hits %v", name, encoded)
		}
	}
	// No escape in the data: only the raw hit.
	if hits := Check("fmt", "stdout", []byte("a+b "+longKey), keys); len(hits) != 1 || hits[0].Encoding != EncodingRaw {
		t.Errorf("plain key: hits %v", hits)
	}
}

func TestLeakCheckMisalignedBase64Run(t *testing.T) {
	keys := []Key{{Value: longKey, FindingID: "th_1"}}
	// The run starts with "API" (part of the same base64 alphabet), so only a decode
	// at another alignment finds the key.
	data := "API" + base64.StdEncoding.EncodeToString([]byte(longKey))
	hits := Check("fmt", "stdout", []byte(data), keys)
	if len(hits) != 1 || hits[0].Encoding != EncodingBase64 || hits[0].Offset != 0 {
		t.Fatalf("hits = %v", hits)
	}
}

func TestLeakCheckNothingInUnrelatedText(t *testing.T) {
	keys := Keys(longKey, shortKey)
	data := bytes.Repeat([]byte("TokenHound 1.2.3 OPENAI sk-pro...TEST (37) th_0123456789abcdef c2stcHJv %2F \\u002d+ "), 50)
	if hits := Check("fmt", "stdout", data, keys); len(hits) != 0 {
		t.Fatalf("hits = %v", hits)
	}
}

// TestLeakCheckShortSecret: a secret shorter than its window plus one is a hit only
// when it appears whole; a redacted-size fragment is not.
func TestLeakCheckShortSecret(t *testing.T) {
	const pw = "hunt42" // 6 chars: shorter than its window plus one (7)
	keys := []Key{{Value: pw, FindingID: "th_1"}}
	hits := Check("fmt", "stdout", []byte("proxy u:"+pw+"@x"), keys)
	assertClean(t, pw, hits)
	one(t, hits, EncodingRaw, len("proxy u:"))
	for _, frag := range []string{Redacted(pw), "hunt4", "unt42"} {
		if hits := Check("fmt", "stdout", []byte("x "+frag+" x"), keys); len(hits) != 0 {
			t.Errorf("fragment of %d chars flagged: %v", len(frag), hits)
		}
	}
}

func pngWithText(text string) []byte {
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	chunk := func(typ string, data []byte) {
		_ = binary.Write(&b, binary.BigEndian, uint32(len(data)))
		b.WriteString(typ)
		b.Write(data)
		_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(typ), data...)))
	}
	chunk("IHDR", make([]byte, 13))
	chunk("tEXt", []byte("Comment\x00"+text))
	chunk("IEND", nil)
	return b.Bytes()
}

func TestLeakCheckPNGChunk(t *testing.T) {
	keys := []Key{{Value: longKey, FindingID: "th_1"}}
	png := pngWithText(longKey)
	if n := len(PNGChunks(png)); n != 3 {
		t.Fatalf("chunks = %d", n)
	}
	hits := CheckOutput("card", "tokenhound.png", png, keys)
	assertClean(t, longKey, hits)
	var chunk bool
	for _, h := range hits {
		if h.File == "tokenhound.png chunk 1" && h.Encoding == EncodingRaw && h.Offset == len("Comment\x00") {
			chunk = true
		}
	}
	if !chunk {
		t.Fatalf("no hit in the tEXt chunk: %v", hits)
	}
	if PNGChunks([]byte("not a png")) != nil {
		t.Error("chunks of a non-PNG")
	}
	if got := len(PNGChunks(png[:len(png)-5])); got != 2 {
		t.Errorf("truncated PNG gave %d chunks, want 2", got)
	}
}

func TestLeakCheckIDsFromReport(t *testing.T) {
	part := "partqrstuvwxyz000001" // 20 chars
	other := "sk-proj-zzzzzzzzzzzzzzzTOKENHOUNDTEST"
	rep := `{"findings": [
		{"id": "th_aaaaaaaaaaaaaaaa", "redacted": "` + Redacted(longKey) + `"},
		{"id": "th_bbbbbbbbbbbbbbbb", "redacted": "x", "credential_parts": [{"name": "access_key_id", "redacted": "` + Redacted(part) + `"}]},
		{"id": "th_cccccccccccccccc", "redacted": "` + Redacted(other) + `"}
	]}`
	if Redacted(longKey) != "sk-pro...TEST (37)" || Redacted(shortKey) != "qwer...Z1 (15)" {
		t.Fatalf("redacted = %q %q", Redacted(longKey), Redacted(shortKey))
	}
	got := IDsFromReport([]byte(rep), []string{longKey, part, shortKey})
	want := []string{"th_aaaaaaaaaaaaaaaa|th_cccccccccccccccc", "th_bbbbbbbbbbbbbbbb", UnknownID}
	for i, k := range got {
		if k.FindingID != want[i] {
			t.Errorf("key %d: id %s, want %s", i, k.FindingID, want[i])
		}
	}
	if got := IDsFromReport([]byte("not json"), []string{longKey}); got[0].FindingID != UnknownID {
		t.Errorf("bad report gave %s", got[0].FindingID)
	}
	hits := Check("json", "stdout", []byte(longKey), got)
	if len(hits) != 1 || hits[0].FindingID != want[0] {
		t.Errorf("hit id = %v", hits)
	}
}

func TestLeakCheckWindow(t *testing.T) {
	for n, want := range map[int]int{37: 10, 20: 10, 19: 6, 12: 6, 8: 6} {
		if got := Window(n); got != want {
			t.Errorf("Window(%d) = %d, want %d", n, got, want)
		}
	}
}
