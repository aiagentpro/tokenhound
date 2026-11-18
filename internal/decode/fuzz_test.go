package decode

import (
	"context"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/pkg/model"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// seeds are shared by every fuzz target: each encoding, corrupt forms and binary.
var seeds = []string{
	"",
	keygen.B64("sk-proj-abcdefghijklmnop" + keygen.Marker),
	keygen.B64URL("sk-proj-abcdefghijklmnop" + keygen.Marker),
	"u=" + keygen.Pct("sk-proj-abcdefghij"),
	keygen.JSONEsc(`{"k": "sk-proj-a_b/c-d"}`),
	"export OPENAI_API_KEY=\"abc" + bs + "$def" + bs + "n\" # c\nK='lit'\nK=bare # c",
	"YWJj=====" + "%G1%4" + bs + "u12" + bs + "uD800" + bs,
	"\x00\x01\xff\xfe\x80",
	keygen.B64(keygen.B64(keygen.B64(keygen.B64("nested-secret-value")))),
}

// checkSpans asserts the span invariants for any input.
func checkSpans(t *testing.T, in []byte, sps []span) {
	t.Helper()
	for _, sp := range sps {
		if len(sp.offsets) != len(sp.data) {
			t.Fatalf("offsets %d, data %d", len(sp.offsets), len(sp.data))
		}
		if sp.start < 0 || sp.end > len(in) || sp.start > sp.end {
			t.Fatalf("span [%d,%d) outside input of %d bytes", sp.start, sp.end, len(in))
		}
		for _, o := range sp.offsets {
			if int(o) < sp.start || int(o) >= sp.end {
				t.Fatalf("offset %d outside span [%d,%d)", o, sp.start, sp.end)
			}
		}
		_ = keep(in, sp)
	}
}

func fuzzSpans(f *testing.F, dec func([]byte) []span) {
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) { checkSpans(t, in, dec(in)) })
}

func FuzzBase64(f *testing.F)     { fuzzSpans(f, base64Spans) }
func FuzzPercent(f *testing.F)    { fuzzSpans(f, percentSpans) }
func FuzzJSONEscape(f *testing.F) { fuzzSpans(f, jsonSpans) }
func FuzzEnv(f *testing.F)        { fuzzSpans(f, envSpans) }

// FuzzDecode runs the whole recursive decoder and checks every emitted chunk.
func FuzzDecode(f *testing.F) {
	for _, s := range seeds {
		f.Add([]byte(s), uint8(3))
	}
	f.Fuzz(func(t *testing.T, in []byte, depth uint8) {
		d := NewStandard(Options{MaxDepth: int(depth % 6)})
		n := 0
		d.Decode(context.Background(), candidate.Chunk{Data: in},
			func(c candidate.Chunk) bool {
				n++
				if n == 1 {
					return true
				}
				checkChunk(t, c, len(in))
				return true
			},
			func(w model.Warning) {
				if w.Code != model.CodeDecodeDepthLimit || (w.DetailCode != DetailMaxDepth && w.DetailCode != DetailSizeBudget) {
					t.Fatalf("unexpected warning %v", w)
				}
			})
		if n == 0 {
			t.Fatal("source chunk not emitted")
		}
	})
}
