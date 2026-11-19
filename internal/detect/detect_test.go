package detect

import (
	"context"
	"encoding/hex"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/model"
	regdata "github.com/aiagentpro/tokenhound/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

var repo = model.Target{Kind: model.TargetRepo, ID: "example", Visibility: model.VisibilityUnknown}

func defaultRegistry(t *testing.T) *registry.Registry {
	t.Helper()
	r, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// acmeYAML declares three detectors that match the same raw secret, to exercise the
// winner rule: alpha (low, keyword "token", so medium with keyword context), beta
// (high, no keyword) and gamma
// (high, no keyword), plus a secret_group pattern.
const acmeYAML = `id: acme
name: Acme AI
docs_url: https://acme.example.com/docs
revoke_url: https://acme.example.com/keys
rotate_doc: https://acme.example.com/rotate
usage_url: https://acme.example.com/usage
patterns:
  - name: alpha
    regex: '\bacme_[a-f0-9]{32}\b'
    confidence: low
    keywords: [token]
  - name: beta
    regex: '\bacme_[a-f0-9]{32}\b'
    confidence: high
  - name: gamma
    regex: '\bacme_[a-f0-9]{32}\b'
    confidence: high
  - name: grouped
    regex: 'acmesecret=([A-Z]{24})'
    confidence: low
    secret_group: 1
`

func acmeRegistry(t *testing.T) *registry.Registry {
	t.Helper()
	return loadRegistry(t, map[string]string{"providers/acme.yaml": acmeYAML})
}

// zetaYAML is a second provider whose pattern matches the same raw secrets as acme's.
const zetaYAML = `id: zeta
name: Zeta AI
docs_url: https://zeta.example.com/docs
revoke_url: https://zeta.example.com/keys
rotate_doc: https://zeta.example.com/rotate
usage_url: https://zeta.example.com/usage
patterns:
  - name: any
    regex: '\bacme_[a-f0-9]{32}\b'
    confidence: high
    keywords: [zeta]
`

func loadRegistry(t *testing.T, files map[string]string) *registry.Registry {
	t.Helper()
	m := fstest.MapFS{}
	for name, content := range files {
		m[name] = &fstest.MapFile{Data: []byte(content)}
	}
	for _, name := range []string{"snapshot.yaml", "schema/provider.json"} {
		data, err := regdata.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		m[name] = &fstest.MapFile{Data: data}
	}
	r, warns, err := registry.Load(m)
	if err != nil || len(warns) != 0 {
		t.Fatalf("load acme registry: %v %v", err, warns)
	}
	return r
}

func newDetector(t *testing.T, reg *registry.Registry) *Pattern {
	t.Helper()
	f, ok := Lookup(Patterns)
	if !ok {
		t.Fatal("registry adapter not registered")
	}
	d, err := f(Options{Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	return d.(*Pattern)
}

type sink struct {
	mu     sync.Mutex
	cands  []candidate.Candidate
	events []model.Event
}

func (s *sink) emit(c candidate.Candidate) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cands = append(s.cands, c)
	return true
}

func (s *sink) event(e model.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
}

func chunk(path, data string) candidate.Chunk {
	return candidate.Chunk{Location: model.Location{Target: repo, Kind: model.LocationFile, Path: path}, Data: []byte(data)}
}

func TestDedupeAcrossChunks(t *testing.T) {
	reg := defaultRegistry(t)
	key, err := keygen.Key(reg, "openai", 1)
	if err != nil {
		t.Fatal(err)
	}
	d := newDetector(t, reg)
	var s sink
	ctx := context.Background()
	d.Detect(ctx, chunk("a.env", "OPENAI_API_KEY="+key+"\n"), s.emit, s.event)
	d.Detect(ctx, chunk("b/c.txt", "x\n\n  "+key+" and again "+key), s.emit, s.event)
	d.Detect(ctx, chunk("a.env", "OPENAI_API_KEY="+key+"\n"), s.emit, s.event) // same location again

	if len(s.cands) != 1 {
		t.Fatalf("got %d candidates, want 1", len(s.cands))
	}
	c := s.cands[0]
	if c.Key.Reveal() != key || !c.Ctx.TestMarker {
		t.Errorf("candidate key or test marker wrong: %v %v", c.Key, c.Ctx)
	}
	f := c.Finding
	if f.ID != Fingerprint("openai", key) || f.Provider != "openai" || f.Detector != "openai.project-key" ||
		f.Confidence != model.ConfidenceHigh || f.Redacted != c.Key.Redacted() || len(f.Locations) != 1 {
		t.Errorf("first-sight finding = %+v", f)
	}
	if f.Locations[0].Line != 1 || f.Locations[0].Column != 16 || f.Locations[0].Path != "a.env" {
		t.Errorf("first location = %+v", f.Locations[0])
	}

	kinds := map[model.EventKind]int{}
	for _, e := range s.events {
		kinds[e.Kind]++
		if e.Redacted != c.Key.Redacted() || e.ID != f.ID || e.Location == nil {
			t.Errorf("event = %+v", e)
		}
	}
	if kinds[model.EventFindingDetected] != 1 || kinds[model.EventLocationAdded] != 2 {
		t.Errorf("event kinds = %v", kinds)
	}

	m, ok := d.Merged(f.ID)
	if !ok {
		t.Fatal("Merged: not found")
	}
	var got []string
	for _, l := range m.Locations {
		got = append(got, l.Path+":"+strconv.Itoa(l.Line)+":"+strconv.Itoa(l.Column))
	}
	col := len("and again ") + len(key) + 4
	want := []string{"a.env:1:16", "b/c.txt:3:3", "b/c.txt:3:" + strconv.Itoa(col)}
	if !slices.Equal(got, want) {
		t.Errorf("merged locations = %v, want %v", got, want)
	}
	if _, ok := d.Merged("th_0000000000000000"); ok {
		t.Error("Merged found an unknown id")
	}
}

func TestColumnCountsRunes(t *testing.T) {
	reg := defaultRegistry(t)
	key, err := keygen.Key(reg, "anthropic", 3)
	if err != nil {
		t.Fatal(err)
	}
	d := newDetector(t, reg)
	var s sink
	d.Detect(context.Background(), chunk("u.txt", "first\nh\u00e9llo \u4e16\u754c "+key), s.emit, s.event)
	if len(s.cands) != 1 {
		t.Fatalf("got %d candidates", len(s.cands))
	}
	l := s.cands[0].Finding.Locations[0]
	if l.Line != 2 || l.Column != 10 {
		t.Errorf("line, column = %d, %d; want 2, 10", l.Line, l.Column)
	}
}

func TestTwoKeysTwoCandidates(t *testing.T) {
	reg := defaultRegistry(t)
	text, err := keygen.Expand(reg, `a={{key "openai"}} b={{key "anthropic"}} c={{key "openai" 1}}`, 5)
	if err != nil {
		t.Fatal(err)
	}
	d := newDetector(t, reg)
	var s sink
	d.Detect(context.Background(), chunk("k.txt", text), s.emit, s.event)
	if len(s.cands) != 3 {
		t.Fatalf("got %d candidates, want 3", len(s.cands))
	}
	ids := map[string]bool{}
	for _, c := range s.cands {
		ids[c.Finding.ID] = true
	}
	if len(ids) != 3 {
		t.Errorf("ids not distinct: %v", ids)
	}
}

func TestWinnerRule(t *testing.T) {
	reg := acmeRegistry(t)
	raw := "acme_" + strings.Repeat("0123456789abcdef", 2)
	cases := []struct {
		name, text, winner string
		also               []string
		conf               model.Confidence
	}{
		{"keyword context wins", "token " + raw, "acme.alpha", []string{"acme.beta", "acme.gamma"}, model.ConfidenceMedium},
		{"keyword after the match", raw + " # TOKEN", "acme.alpha", []string{"acme.beta", "acme.gamma"}, model.ConfidenceMedium},
		{"keyword on the previous line", "token\n" + raw, "acme.alpha", []string{"acme.beta", "acme.gamma"}, model.ConfidenceMedium},
		{"keyword on the next line", raw + "\nTOKEN", "acme.alpha", []string{"acme.beta", "acme.gamma"}, model.ConfidenceMedium},
		{"keyword two lines away does not count", "token\n\n" + raw + "\n\ntoken", "acme.beta", []string{"acme.alpha", "acme.gamma"}, model.ConfidenceHigh},
		{"confidence then smaller id", "x=" + raw, "acme.beta", []string{"acme.alpha", "acme.gamma"}, model.ConfidenceHigh},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := newDetector(t, reg)
			var s sink
			d.Detect(context.Background(), chunk("f", tc.text), s.emit, s.event)
			if len(s.cands) != 1 {
				t.Fatalf("got %d candidates", len(s.cands))
			}
			f := s.cands[0].Finding
			if f.Detector != tc.winner || !slices.Equal(f.AlsoMatchedBy, tc.also) || f.Confidence != tc.conf {
				t.Errorf("winner %s also %v conf %s; want %s %v %s", f.Detector, f.AlsoMatchedBy, f.Confidence, tc.winner, tc.also, tc.conf)
			}
		})
	}

	// A better winner seen later updates the record, whatever the order.
	for _, order := range [][]string{{"x=" + raw, "token " + raw}, {"token " + raw, "x=" + raw}} {
		d := newDetector(t, reg)
		var s sink
		for i, text := range order {
			d.Detect(context.Background(), chunk(strconv.Itoa(i), text), s.emit, s.event)
		}
		m, _ := d.Merged(s.cands[0].Finding.ID)
		if m.Detector != "acme.alpha" || m.Confidence != model.ConfidenceMedium || len(m.Locations) != 2 {
			t.Errorf("order %q: merged = %+v", order, m)
		}
	}
}

// TestTwoProvidersOneSecret: detectors of two providers match one raw secret, and the
// keyword context makes a different provider win in each chunk. Either order gives one
// record whose merged id, provider and detector come from the best winner overall.
func TestTwoProvidersOneSecret(t *testing.T) {
	reg := loadRegistry(t, map[string]string{"providers/acme.yaml": acmeYAML, "providers/zeta.yaml": zetaYAML})
	raw := "acme_" + strings.Repeat("0123456789abcdef", 2)
	var results []model.Finding
	for _, order := range [][]string{{"token " + raw, "zeta " + raw}, {"zeta " + raw, "token " + raw}} {
		d := newDetector(t, reg)
		var s sink
		for _, text := range order {
			d.Detect(context.Background(), chunk(strings.Fields(text)[0]+".txt", text), s.emit, s.event)
		}
		if len(s.cands) != 1 {
			t.Fatalf("order %q: %d candidates, want 1", order, len(s.cands))
		}
		m, ok := d.Merged(s.cands[0].Finding.ID)
		if !ok {
			t.Fatalf("order %q: Merged(first-sight id) not found", order)
		}
		if m.ID != Fingerprint("zeta", raw) || m.Provider != "zeta" || m.Detector != "zeta.any" || m.Confidence != model.ConfidenceHigh ||
			!slices.Equal(m.AlsoMatchedBy, []string{"acme.alpha", "acme.beta", "acme.gamma"}) || len(m.Locations) != 2 {
			t.Errorf("order %q: merged = %+v", order, m)
		}
		for _, e := range s.events {
			if e.ID != s.cands[0].Finding.ID {
				t.Errorf("order %q: event id %s differs from the first-sight id", order, e.ID)
			}
		}
		results = append(results, m)
	}
	if !reflect.DeepEqual(results[0], results[1]) {
		t.Errorf("orders disagree:\n%+v\n%+v", results[0], results[1])
	}
}

func TestSecretGroupNotParticipating(t *testing.T) {
	const optYAML = `id: opt
name: Opt AI
docs_url: https://opt.example.com/docs
revoke_url: https://opt.example.com/keys
rotate_doc: https://opt.example.com/rotate
usage_url: https://opt.example.com/usage
patterns:
  - name: optional
    regex: 'optkey(=([A-Z]{24}))?'
    confidence: low
    secret_group: 2
`
	d := newDetector(t, loadRegistry(t, map[string]string{"providers/opt.yaml": optYAML}))
	var s sink
	d.Detect(context.Background(), chunk("o", "optkey alone\noptkey="+strings.Repeat("R", 24)), s.emit, s.event)
	if len(s.cands) != 1 || s.cands[0].Key.Len() != 24 {
		t.Fatalf("got %d candidates; a match without the secret group must be skipped", len(s.cands))
	}
}

func TestSecretGroup(t *testing.T) {
	reg := acmeRegistry(t)
	secret := strings.Repeat("Q", 24)
	d := newDetector(t, reg)
	var s sink
	d.Detect(context.Background(), chunk("g", "acmesecret="+secret), s.emit, s.event)
	if len(s.cands) != 1 {
		t.Fatalf("got %d candidates", len(s.cands))
	}
	c := s.cands[0]
	if c.Key.Reveal() != secret || c.Finding.Locations[0].Column != len("acmesecret=")+1 || c.Finding.ID != Fingerprint("acme", secret) {
		t.Errorf("secret group: key %d runes, location %+v", c.Key.Len(), c.Finding.Locations[0])
	}
}

func TestHasTestMarker(t *testing.T) {
	h := hex.EncodeToString([]byte(keygen.Marker))
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"sk-abc" + keygen.Marker, true},
		{"abc" + h + "def", true},
		{"ABC" + strings.ToUpper(h), true},
		{"sk-abc", false},
		{"sk-" + strings.ToLower(keygen.Marker), false},
	} {
		if got := HasTestMarker(tc.raw); got != tc.want {
			t.Errorf("HasTestMarker(%q) = %v", tc.raw, got)
		}
		if keygen.HasMarker(tc.raw) && !HasTestMarker(tc.raw) {
			t.Errorf("keygen marks %q but detect does not", tc.raw)
		}
	}
}

func TestStopping(t *testing.T) {
	reg := defaultRegistry(t)
	text, err := keygen.Expand(reg, `{{key "openai"}} {{key "anthropic"}}`, 9)
	if err != nil {
		t.Fatal(err)
	}
	d := newDetector(t, reg)
	n := 0
	d.Detect(context.Background(), chunk("s", text), func(candidate.Candidate) bool { n++; return false }, func(model.Event) {})
	if n != 1 {
		t.Errorf("emit called %d times after returning false, want 1", n)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var s sink
	d2 := newDetector(t, reg)
	d2.Detect(ctx, chunk("s", text), s.emit, s.event)
	d2.Detect(context.Background(), chunk("empty", ""), s.emit, s.event)
	if len(s.cands) != 0 || len(s.events) != 0 {
		t.Error("detect ran on a canceled context or empty chunk")
	}
}

func TestNoRegistry(t *testing.T) {
	if _, err := NewPatterns(Options{}); err != ErrNoRegistry {
		t.Errorf("NewPatterns(nil) = %v", err)
	}
}

// TestFieldOwnership asserts detect sets only its own Finding fields (AD-2) and keeps
// the source-owned Location fields of the chunk.
func TestFieldOwnership(t *testing.T) {
	reg := defaultRegistry(t)
	key, err := keygen.Key(reg, "openai", 2)
	if err != nil {
		t.Fatal(err)
	}
	d := newDetector(t, reg)
	var s sink
	c := chunk("o.txt", key)
	c.Location.Commit = "abc"
	d.Detect(context.Background(), c, s.emit, s.event)
	f := s.cands[0].Finding
	owned := map[string]bool{"ID": true, "Provider": true, "Detector": true, "AlsoMatchedBy": true, "Confidence": true, "Redacted": true, "Locations": true}
	v := reflect.ValueOf(f)
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		if !owned[name] && !v.Field(i).IsZero() {
			t.Errorf("detect set %s", name)
		}
	}
	loc := f.Locations[0]
	loc.Line, loc.Column = 0, 0
	if loc != c.Location {
		t.Errorf("detect changed source-owned location fields: %+v", f.Locations[0])
	}
}

func TestRankAndConfidence(t *testing.T) {
	if level("bogus") != 0 {
		t.Error("unknown confidence ranks above zero")
	}
	a := rank{confidence: model.ConfidenceLow, id: "a"}
	b := rank{confidence: "bogus", id: "b"}
	if !a.better(b) || b.better(a) {
		t.Error("low confidence should beat an unknown confidence")
	}
}

func TestCompareLocationTotal(t *testing.T) {
	base := model.Location{Target: repo, Kind: model.LocationFile, Path: "p"}
	vary := []func(*model.Location){
		func(l *model.Location) { l.Line = 2 },
		func(l *model.Location) { l.Commit = "c" },
		func(l *model.Location) { l.Layer = "l" },
		func(l *model.Location) { l.SurfaceID = "s" },
		func(l *model.Location) { l.Field = "f" },
		func(l *model.Location) { l.Cell = 1 },
		func(l *model.Location) { l.Branch = "b" },
		func(l *model.Location) { l.Author = "a" },
	}
	for i, v := range vary {
		l := base
		v(&l)
		if compareLocation(base, l) >= 0 || compareLocation(l, base) <= 0 {
			t.Errorf("variation %d does not order after the base", i)
		}
	}
}

// TestConcurrentEventsOrdered runs Detect from many goroutines and requires exactly one
// finding-detected per id, sent before any location-added of that id.
func TestConcurrentEventsOrdered(t *testing.T) {
	reg := defaultRegistry(t)
	key, err := keygen.Key(reg, "anthropic", 4)
	if err != nil {
		t.Fatal(err)
	}
	d := newDetector(t, reg)
	var s sink
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() { d.Detect(context.Background(), chunk("f"+strconv.Itoa(i), key), s.emit, s.event) })
	}
	wg.Wait()
	if len(s.cands) != 1 || len(s.events) != 16 || s.events[0].Kind != model.EventFindingDetected {
		t.Fatalf("candidates %d events %d first %v", len(s.cands), len(s.events), s.events[0].Kind)
	}
	for _, e := range s.events[1:] {
		if e.Kind != model.EventLocationAdded {
			t.Errorf("later event kind %s", e.Kind)
		}
	}
}

// TestSurfaceAndFileLocationsCollapse covers a .env reached by the working tree source
// (kind file) and by the dotenv surface (kind surface): one location remains, of kind
// surface with its surface_id and field, whichever arrives first. Other kind pairs
// never collapse.
func TestSurfaceAndFileLocationsCollapse(t *testing.T) {
	reg := defaultRegistry(t)
	key, err := keygen.Key(reg, "openai", 1)
	if err != nil {
		t.Fatal(err)
	}
	file := chunk(".env", "OPENAI_API_KEY="+key+"\n")
	surf := file
	surf.Location.Kind = model.LocationSurface
	surf.Location.SurfaceID = "dotenv"
	surf.Location.Field = "env"
	staged := file
	staged.Location.Kind = model.LocationStaged
	otherLine := surf
	otherLine.Data = []byte("\n" + string(surf.Data))

	run := func(order ...candidate.Chunk) []model.Location {
		d := newDetector(t, reg)
		var s sink
		for _, c := range order {
			d.Detect(context.Background(), c, s.emit, s.event)
		}
		m, ok := d.Merged(s.cands[0].Finding.ID)
		if !ok {
			t.Fatal("Merged: not found")
		}
		return m.Locations
	}
	for name, order := range map[string][]candidate.Chunk{
		"file then surface": {file, surf},
		"surface then file": {surf, file},
		"file twice":        {file, surf, file, surf},
	} {
		got := run(order...)
		if len(got) != 1 || got[0].Kind != model.LocationSurface || got[0].SurfaceID != "dotenv" || got[0].Field != "env" || got[0].Line != 1 {
			t.Errorf("%s: locations = %+v", name, got)
		}
	}
	// The surface column is not the file column (the file source reports the real one),
	// so a file location with another column still collapses.
	moved := file
	moved.Data = []byte("export OPENAI_API_KEY=" + key + "\n")
	for name, order := range map[string][]candidate.Chunk{"file first": {moved, surf}, "surface first": {surf, moved}} {
		if got := run(order...); len(got) != 1 || got[0].Kind != model.LocationSurface {
			t.Errorf("%s: other column: %+v", name, got)
		}
	}
	// A different line does not collapse; a staged location is never collapsed.
	if got := run(file, otherLine); len(got) != 2 {
		t.Errorf("different lines: %+v", got)
	}
	if got := run(staged, surf); len(got) != 2 {
		t.Errorf("staged and surface: %+v", got)
	}
	if got := run(staged, file); len(got) != 2 {
		t.Errorf("staged and file: %+v", got)
	}
}

// TestNotebookCellsStayDistinct: the same key on the same line number of two cells of
// one notebook is two locations, in the same order whichever cell arrives first; a file
// location (cell 0) never collapses into a surface location of a cell.
func TestNotebookCellsStayDistinct(t *testing.T) {
	reg := defaultRegistry(t)
	key, err := keygen.Key(reg, "openai", 1)
	if err != nil {
		t.Fatal(err)
	}
	cell := func(n int) candidate.Chunk {
		c := chunk("nb/.ipynb_checkpoints/a-checkpoint.ipynb", "k = '"+key+"'\n")
		c.Location.Kind = model.LocationSurface
		c.Location.SurfaceID = "jupyter"
		c.Location.Field = "source[0]"
		c.Location.Cell = n
		return c
	}
	file := chunk("nb/.ipynb_checkpoints/a-checkpoint.ipynb", "k = '"+key+"'\n")
	run := func(order ...candidate.Chunk) []model.Location {
		d := newDetector(t, reg)
		var s sink
		for _, c := range order {
			d.Detect(context.Background(), c, s.emit, s.event)
		}
		m, ok := d.Merged(s.cands[0].Finding.ID)
		if !ok {
			t.Fatal("Merged: not found")
		}
		return m.Locations
	}
	a, b := run(cell(3), cell(5), cell(3)), run(cell(5), cell(3))
	if len(a) != 2 || a[0].Cell != 3 || a[1].Cell != 5 || !reflect.DeepEqual(a, b) {
		t.Errorf("cells = %+v / %+v", a, b)
	}
	if got := run(file, cell(2)); len(got) != 2 {
		t.Errorf("file and cell: %+v", got)
	}
}

// TestNotebookCollapsesIntoSurface: a notebook location and a surface location at the
// same cell and line collapse into the surface one whichever arrives first; notebook
// locations of different cells, and of the same cell at another line, stay apart.
func TestNotebookCollapsesIntoSurface(t *testing.T) {
	reg := defaultRegistry(t)
	key, err := keygen.Key(reg, "openai", 1)
	if err != nil {
		t.Fatal(err)
	}
	const path = "nb/.ipynb_checkpoints/a-checkpoint.ipynb"
	nbChunk := func(cell int, data string) candidate.Chunk {
		c := chunk(path, data)
		c.Location.Kind = model.LocationNotebook
		c.Location.Cell = cell
		return c
	}
	surf := func(cell int) candidate.Chunk {
		c := nbChunk(cell, "k = '"+key+"'\n")
		c.Location.Kind = model.LocationSurface
		c.Location.SurfaceID = "jupyter"
		c.Location.Field = "source[0]"
		c.Location.Line = 1
		return c
	}
	run := func(order ...candidate.Chunk) []model.Location {
		d := newDetector(t, reg)
		var s sink
		for _, c := range order {
			d.Detect(context.Background(), c, s.emit, s.event)
		}
		m, ok := d.Merged(s.cands[0].Finding.ID)
		if !ok {
			t.Fatal("Merged: not found")
		}
		return m.Locations
	}
	line1 := "k = '" + key + "'\n"
	for name, order := range map[string][]candidate.Chunk{
		"notebook first": {nbChunk(3, line1), surf(3)},
		"surface first":  {surf(3), nbChunk(3, line1)},
	} {
		got := run(order...)
		if len(got) != 1 || got[0].Kind != model.LocationSurface || got[0].Cell != 3 || got[0].Line != 1 {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := run(nbChunk(3, line1), nbChunk(5, line1)); len(got) != 2 || got[0].Cell != 3 || got[1].Cell != 5 {
		t.Errorf("two cells: %+v", got)
	}
	if got := run(surf(3), nbChunk(3, "x = 1\n"+line1)); len(got) != 2 {
		t.Errorf("other line: %+v", got)
	}
}
