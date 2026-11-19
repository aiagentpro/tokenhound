package detect

import (
	"context"
	"encoding/base64"
	"slices"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/pkg/model"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

func TestScanAllow(t *testing.T) {
	const id = "th_0123456789abcdef"
	for _, tc := range []struct {
		line string
		want allowFact
	}{
		{"x = 1 # tokenhound:allow", allowFact{bare: true}},
		{"x = 1 // tokenhound:allow\r", allowFact{bare: true}},
		{"x = 1 # tokenhound:allow fixture", allowFact{bare: true}},
		{"x # tokenhound:allow: fixture", allowFact{bare: true}},
		{"<!-- tokenhound:allow -->", allowFact{bare: true}},
		{"# tokenhound:allow " + id, allowFact{ids: []string{id}}},
		{"# tokenhound:allow\t" + id + " reason", allowFact{ids: []string{id}}},
		{"# tokenhound:allow " + id + "x", allowFact{}},
		{"# tokenhound:allow th_xyz", allowFact{}},
		{"# tokenhound:allow th_0123456789ABCDEF", allowFact{}},
		{"# tokenhound:allowed", allowFact{}},
		{"# tokenhound:allow_all", allowFact{}},
		{"# tokenhound:allow th_1111111111111111 tokenhound:allow " + id, allowFact{ids: []string{id, "th_1111111111111111"}}},
		{"# tokenhound:allow th_1111111111111111 and tokenhound:allow", allowFact{bare: true, ids: []string{"th_1111111111111111"}}},
		{"# tokenhound: allow", allowFact{}},
		{"# tokenhound:allow TH_ABCDEF0123456789", allowFact{}},
		{"# tokenhound:allow: th_xyz", allowFact{}},
		{"# tokenhound:allow th-0123456789abcdef", allowFact{}},
		{"# tokenhound:allow=th_01234567" + "89abcdeg", allowFact{}},
		{"# tokenhound:allow: " + id, allowFact{ids: []string{id}}},
		{"# tokenhound:allow=" + id, allowFact{ids: []string{id}}},
		{"# tokenhound:allow: some reason", allowFact{bare: true}},
		{"# tokenhound:allow thing", allowFact{bare: true}},
		{"nothing here", allowFact{}},
	} {
		var f allowFact
		scanAllow([]byte(tc.line), &f)
		slices.Sort(tc.want.ids)
		if f.bare != tc.want.bare || !slices.Equal(f.ids, tc.want.ids) {
			t.Errorf("scanAllow(%q) = %+v, want %+v", tc.line, f, tc.want)
		}
	}
}

func TestAllowAtLines(t *testing.T) {
	root := []byte("# tokenhound:allow\nKEY1\n\nKEY2 # tokenhound:allow\n# tokenhound:allow\n\nKEY3")
	at := func(s string) int { return strings.Index(string(root), s) }
	if f := allowAt(root, at("KEY1")); !f.bare {
		t.Error("line above not seen")
	}
	if f := allowAt(root, at("KEY2")); !f.bare {
		t.Error("same line not seen")
	}
	if f := allowAt(root, at("KEY3")); !f.zero() {
		t.Error("two lines above must not count")
	}
	if f := allowAt(root, -1); !f.zero() {
		t.Error("bad offset")
	}
}

// TestInlineAllowFacts: detect records the inline allow fact of each location,
// merges them over sightings, sets InlineAllow for the first location only, and
// never sets Suppressed.
func TestInlineAllowFacts(t *testing.T) {
	reg := defaultRegistry(t)
	key, err := keygen.Key(reg, "openai", 4)
	if err != nil {
		t.Fatal(err)
	}
	id := Fingerprint("openai", key)
	d := newDetector(t, reg)
	var s sink
	ctx := context.Background()
	d.Detect(ctx, chunk("a.py", "# tokenhound:allow\nK = \""+key+"\"\n"), s.emit, s.event)
	d.Detect(ctx, chunk("b.py", "K = \""+key+"\"  # tokenhound:allow th_1111111111111111\n"), s.emit, s.event)
	d.Detect(ctx, chunk("c.py", "K = \""+key+"\"  # tokenhound:allow "+id+"\n"), s.emit, s.event)
	d.Detect(ctx, chunk("d.py", "K = \""+key+"\"\n"), s.emit, s.event)
	if len(s.cands) != 1 {
		t.Fatalf("candidates = %d", len(s.cands))
	}
	c := s.cands[0]
	if !c.Ctx.InlineAllow || len(c.Ctx.Allows) != 1 || !c.Ctx.Allows[0].Bare || c.Ctx.Allows[0].Location != c.Finding.Locations[0] ||
		c.Ctx.FirstID != id || c.Finding.Suppressed || c.Finding.SuppressionReason != "" {
		t.Errorf("first-sight ctx = %+v finding %+v", c.Ctx, c.Finding)
	}
	m, _ := d.Merged(id)
	mctx, ok := d.MergedCtx(id)
	if !ok || !mctx.TestMarker || mctx.FirstID != id || !mctx.InlineAllow {
		t.Fatalf("merged ctx = %+v", mctx)
	}
	var got []string
	for _, a := range mctx.Allows {
		if !slices.Contains(m.Locations, a.Location) {
			t.Errorf("fact location %+v not in merged locations", a.Location)
		}
		got = append(got, a.Location.Path+":"+strings.Join(a.IDs, ",")+":"+map[bool]string{true: "bare", false: ""}[a.Bare])
	}
	want := []string{"a.py::bare", "b.py:th_1111111111111111:", "c.py:" + id + ":"}
	if !slices.Equal(got, want) {
		t.Errorf("facts = %q, want %q", got, want)
	}
	if _, ok := d.MergedCtx("th_0000000000000000"); ok {
		t.Error("MergedCtx found an unknown id")
	}
}

// TestInlineAllowIDFormFirstSight: the id form naming another id does not set
// InlineAllow; one naming the finding does.
func TestInlineAllowIDFormFirstSight(t *testing.T) {
	reg := defaultRegistry(t)
	key, _ := keygen.Key(reg, "openai", 5)
	id := Fingerprint("openai", key)
	for marker, want := range map[string]bool{"tokenhound:allow th_1111111111111111": false, "tokenhound:allow " + id: true} {
		d := newDetector(t, reg)
		cs := detectOne(t, d, chunk("a.py", "K = \""+key+"\" # "+marker+"\n"))
		if len(cs) != 1 || cs[0].Ctx.InlineAllow != want || len(cs[0].Ctx.Allows) != 1 {
			t.Errorf("%q: ctx = %+v", marker, cs)
		}
	}
	d := newDetector(t, reg)
	cs := detectOne(t, d, chunk("a.py", "K = \""+key+"\"\n"))
	if len(cs) != 1 || cs[0].Ctx.InlineAllow || cs[0].Ctx.Allows != nil {
		t.Errorf("no marker: ctx = %+v", cs[0].Ctx)
	}
	if mctx, _ := d.MergedCtx(cs[0].Finding.ID); mctx.Allows != nil || mctx.InlineAllow {
		t.Errorf("no marker: merged ctx = %+v", mctx)
	}
}

// TestInlineAllowDecodedChunk: for a key found in decoded content, the marker is read
// from the root line where the encoded form starts.
func TestInlineAllowDecodedChunk(t *testing.T) {
	reg := defaultRegistry(t)
	key, _ := keygen.Key(reg, "openai", 6)
	enc := base64.StdEncoding.EncodeToString([]byte(key))
	root := "x\n# tokenhound:allow\nB = " + enc + "\n"
	c := b64Chunk("a.txt", root, key, strings.Index(root, enc))
	cs := detectOne(t, newDetector(t, reg), c)
	if len(cs) != 1 || !cs[0].Ctx.InlineAllow || cs[0].Finding.Locations[0].Line != 3 {
		t.Errorf("decoded: %+v", cs)
	}
}

// TestInlineAllowPairedCredential: the facts of a multi-part credential are those of
// the primary part's locations.
func TestInlineAllowPairedCredential(t *testing.T) {
	reg := defaultRegistry(t)
	akid, sec := part(t, reg, "aws", "access_key_id", 0), part(t, reg, "aws", "secret_access_key", 0)
	d := newDetector(t, reg)
	var s sink
	d.Detect(context.Background(), chunk("a.env", lines("AWS_ACCESS_KEY_ID="+akid+" # tokenhound:allow", "AWS_SECRET_ACCESS_KEY="+sec)), s.emit, s.event)
	if len(s.cands) != 1 || !s.cands[0].Ctx.InlineAllow || len(s.cands[0].Ctx.Allows) != 1 {
		t.Fatalf("paired: %+v", s.cands)
	}
}

// TestInlineAllowSurfaceCollapse: a file location that collapses into the surface
// location of the same place keeps its fact.
func TestInlineAllowSurfaceCollapse(t *testing.T) {
	reg := defaultRegistry(t)
	key, _ := keygen.Key(reg, "openai", 8)
	d := newDetector(t, reg)
	var s sink
	ctx := context.Background()
	d.Detect(ctx, chunk(".env", "OPENAI_API_KEY="+key+" # tokenhound:allow\n"), s.emit, s.event)
	surf := candidate.Chunk{
		Location: model.Location{Target: repo, Kind: model.LocationSurface, Path: ".env", SurfaceID: "dotenv"},
		Data:     []byte("OPENAI_API_KEY=" + key + "\n"),
	}
	d.Detect(ctx, surf, s.emit, s.event)
	id := s.cands[0].Finding.ID
	m, _ := d.Merged(id)
	mctx, _ := d.MergedCtx(id)
	if len(m.Locations) != 1 || m.Locations[0].Kind != model.LocationSurface || len(mctx.Allows) != 1 ||
		mctx.Allows[0].Location != m.Locations[0] || !mctx.Allows[0].Bare {
		t.Errorf("merged %+v ctx %+v", m.Locations, mctx)
	}
}
