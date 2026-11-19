package detect

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/secret"
	"github.com/aiagentpro/tokenhound/pkg/model"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// duoYAML declares a two-part credential paired per surface entry, and a
// three-part one paired per file.
const duoYAML = `id: duo
name: Duo AI
docs_url: https://duo.example.com/docs
revoke_url: https://duo.example.com/keys
rotate_doc: https://duo.example.com/rotate
usage_url: https://duo.example.com/usage
credential:
  parts:
    - {name: key_id, pattern: key-id}
    - {name: secret, pattern: secret}
  pairing: same-surface-entry
patterns:
  - name: key-id
    regex: '\bDUOK[A-Z0-9]{16}\b'
    confidence: high
    prefix: DUOK
  - name: secret
    regex: '\bduos_[a-z0-9]{32}\b'
    confidence: high
    prefix: duos_
    test_marker: {encoding: hex}
`

const trioYAML = `id: trio
name: Trio AI
docs_url: https://trio.example.com/docs
revoke_url: https://trio.example.com/keys
rotate_doc: https://trio.example.com/rotate
usage_url: https://trio.example.com/usage
credential:
  parts:
    - {name: id, pattern: id}
    - {name: secret, pattern: secret}
    - {name: tenant, pattern: tenant}
  pairing: same-file
patterns:
  - name: id
    regex: '\bTRIO[A-Z0-9]{16}\b'
    confidence: high
    prefix: TRIO
  - name: secret
    regex: '\btrios_[A-Z0-9]{20}\b'
    confidence: high
    prefix: trios_
  - name: tenant
    regex: '\btriot_[A-Z0-9]{20}\b'
    confidence: high
    prefix: triot_
`

// labelYAML is an Azure-like credential whose endpoint regex also allows uppercase,
// so a resource label can fail the template constraint.
const labelYAML = `id: lbl
name: Label AI
docs_url: https://lbl.example.com/docs
revoke_url: https://lbl.example.com/keys
rotate_doc: https://lbl.example.com/rotate
usage_url: https://lbl.example.com/usage
credential:
  parts:
    - {name: api_key, pattern: api-key}
    - {name: resource, pattern: endpoint}
  pairing: same-file
patterns:
  - name: api-key
    regex: '\blbl_[A-Z0-9]{20}\b'
    confidence: high
    prefix: lbl_
  - name: endpoint
    regex: 'https://([A-Za-z0-9_-]{1,70})\.lbl\.example\.com'
    confidence: high
    secret_group: 1
verify:
  method: GET
  url: https://<resource>.lbl.example.com/v1/models
  host_suffixes: [lbl.example.com]
  auth: {scheme: azure-key}
  live_when: {status: [200]}
  dead_when: {status: [401]}
`

func expand(t *testing.T, reg *registry.Registry, tmpl string) string {
	t.Helper()
	out, err := keygen.Expand(reg, tmpl, 11)
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	return out
}

func part(t *testing.T, reg *registry.Registry, provider, name string, v int) string {
	t.Helper()
	return expand(t, reg, `{{keypart "`+provider+`" "`+name+`" `+string(rune('0'+v))+`}}`)
}

// lines joins lines with newlines; line i of the result is lines[i-1].
func lines(ls ...string) string { return strings.Join(ls, "\n") + "\n" }

func TestAWSPair(t *testing.T) {
	reg := defaultRegistry(t)
	akid, sec := part(t, reg, "aws", "access_key_id", 0), part(t, reg, "aws", "secret_access_key", 0)
	d := newDetector(t, reg)
	var s sink
	d.Detect(context.Background(), chunk("a.env", lines("AWS_ACCESS_KEY_ID="+akid, "AWS_SECRET_ACCESS_KEY="+sec)), s.emit, s.event)
	if len(s.cands) != 1 {
		t.Fatalf("candidates = %d, want 1", len(s.cands))
	}
	c := s.cands[0]
	f := c.Finding
	if f.ID != Fingerprint("aws", akid, sec) || f.Provider != "aws" || f.Detector != "aws.access-key-id" ||
		f.Redacted != c.Key.Redacted() || c.Key.Reveal() != akid || c.Unpaired || !c.Ctx.TestMarker {
		t.Errorf("finding = %+v unpaired %v", f, c.Unpaired)
	}
	if f.Confidence != model.ConfidenceHigh {
		t.Errorf("confidence = %s", f.Confidence)
	}
	if len(c.Parts) != 2 || c.Parts[0].Name != "access_key_id" || c.Parts[1].Name != "secret_access_key" ||
		c.Parts[0].Key.Reveal() != akid || c.Parts[1].Key.Reveal() != sec {
		t.Errorf("parts = %v", c.Parts)
	}
	m, ok := d.Merged(f.ID)
	if !ok || len(m.Locations) != 1 || m.Locations[0].Line != 1 || m.Locations[0].Column != len("AWS_ACCESS_KEY_ID=")+1 {
		t.Fatalf("merged = %+v", m)
	}
	wantParts := []model.CredentialPart{
		{Name: "access_key_id", Redacted: secret.New(akid).Redacted()},
		{Name: "secret_access_key", Redacted: secret.New(sec).Redacted()},
	}
	if !slices.Equal(f.CredentialParts, wantParts) || !slices.Equal(m.CredentialParts, wantParts) {
		t.Errorf("credential parts = %v, merged %v, want %v", f.CredentialParts, m.CredentialParts, wantParts)
	}
	for _, a := range m.AlsoMatchedBy {
		if strings.HasPrefix(a, "aws.") {
			t.Errorf("also_matched_by lists the provider's own part detector %s", a)
		}
	}
}

func TestNearestPairs(t *testing.T) {
	reg := defaultRegistry(t)
	a, b := part(t, reg, "aws", "access_key_id", 0), part(t, reg, "aws", "access_key_id", 1)
	x, y := part(t, reg, "aws", "secret_access_key", 0), part(t, reg, "aws", "secret_access_key", 1)
	text := lines(
		"AWS_ACCESS_KEY_ID="+a,     // 1
		"AWS_SECRET_ACCESS_KEY="+y, // 2
		"", "", "", "", "", "",     // 3-8
		"AWS_SECRET_ACCESS_KEY="+x, // 9
		"AWS_ACCESS_KEY_ID="+b,     // 10
	)
	d := newDetector(t, reg)
	var s sink
	d.Detect(context.Background(), chunk("a.env", text), s.emit, s.event)
	var ids []string
	for _, c := range s.cands {
		ids = append(ids, c.Finding.ID)
	}
	slices.Sort(ids)
	want := []string{Fingerprint("aws", a, y), Fingerprint("aws", b, x)}
	slices.Sort(want)
	if !slices.Equal(ids, want) {
		t.Errorf("ids = %v, want A+Y and B+X %v", ids, want)
	}
}

func TestPairTieEarlierPosition(t *testing.T) {
	reg := defaultRegistry(t)
	a := part(t, reg, "aws", "access_key_id", 0)
	x, y := part(t, reg, "aws", "secret_access_key", 0), part(t, reg, "aws", "secret_access_key", 1)
	text := lines("", "", "", "AWS_SECRET_ACCESS_KEY="+x, "AWS_ACCESS_KEY_ID="+a, "AWS_SECRET_ACCESS_KEY="+y)
	d := newDetector(t, reg)
	var s sink
	d.Detect(context.Background(), chunk("a.env", text), s.emit, s.event)
	if len(s.cands) != 1 || s.cands[0].Finding.ID != Fingerprint("aws", a, x) {
		t.Errorf("candidates = %d, want one pair with the line 4 secret", len(s.cands))
	}
}

func TestUnpairedPrimary(t *testing.T) {
	reg := defaultRegistry(t)
	a := part(t, reg, "aws", "access_key_id", 0)
	d := newDetector(t, reg)
	var s sink
	d.Detect(context.Background(), chunk("a.env", lines("AWS_ACCESS_KEY_ID="+a)), s.emit, s.event)
	if len(s.cands) != 1 {
		t.Fatalf("candidates = %d, want 1", len(s.cands))
	}
	c := s.cands[0]
	if c.Finding.ID != Fingerprint("aws", a) || c.Finding.Confidence != model.ConfidenceLow || !c.Unpaired ||
		len(c.Parts) != 1 || c.Parts[0].Name != "access_key_id" {
		t.Errorf("unpaired candidate = %+v unpaired %v parts %v", c.Finding, c.Unpaired, c.Parts)
	}
	if m, _ := d.Merged(c.Finding.ID); m.Confidence != model.ConfidenceLow {
		t.Errorf("merged confidence = %s", m.Confidence)
	}
}

func TestLoneSecondary(t *testing.T) {
	reg := defaultRegistry(t)
	sec := part(t, reg, "aws", "secret_access_key", 0)
	for _, text := range []string{lines("aws secret: " + sec), lines("AWS_SECRET_ACCESS_KEY=" + sec)} {
		var s sink
		newDetector(t, reg).Detect(context.Background(), chunk("a.env", text), s.emit, s.event)
		for _, c := range s.cands {
			if c.Finding.Provider == "aws" {
				t.Errorf("a lone secret access key gave an aws finding %+v", c.Finding)
			}
		}
	}
}

func TestAzurePair(t *testing.T) {
	reg := defaultRegistry(t)
	key, endpoint := part(t, reg, "azure-openai", "api_key", 0), part(t, reg, "azure-openai", "resource", 0)
	label := strings.TrimSuffix(strings.TrimPrefix(endpoint, "https://"), ".openai.azure.com")
	if !registry.ValidLabel(label) {
		t.Fatalf("generated label is not valid (len %d)", len(label))
	}
	d := newDetector(t, reg)
	var s sink
	d.Detect(context.Background(), chunk("a.env", lines("AZURE_OPENAI_API_KEY="+key, "AZURE_OPENAI_ENDPOINT="+endpoint+"/")), s.emit, s.event)
	if len(s.cands) != 1 {
		t.Fatalf("candidates = %d, want 1", len(s.cands))
	}
	c := s.cands[0]
	if c.Finding.ID != Fingerprint("azure-openai", key, label) || c.Finding.Detector != "azure-openai.api-key" || c.Unpaired ||
		len(c.Parts) != 2 || c.Parts[1].Name != "resource" || c.Parts[1].Key.Reveal() != label {
		t.Errorf("azure candidate = %+v parts %v", c.Finding, c.Parts)
	}
}

func TestBadLabelDiscarded(t *testing.T) {
	reg := loadRegistry(t, map[string]string{"providers/lbl.yaml": labelYAML})
	key := expand(t, reg, `{{key "lbl.api-key"}}`)
	for label, paired := range map[string]bool{
		"good-label-01":         true,
		"Bad_Label":             false,
		strings.Repeat("a", 64): false,
		strings.Repeat("a", 63): true,
	} {
		d := newDetector(t, reg)
		var s sink
		d.Detect(context.Background(), chunk("a.env", lines("KEY="+key, "ENDPOINT=https://"+label+".lbl.example.com/")), s.emit, s.event)
		if len(s.cands) != 1 {
			t.Fatalf("%s: candidates = %d, want 1", label, len(s.cands))
		}
		c := s.cands[0]
		want := Fingerprint("lbl", key)
		if paired {
			want = Fingerprint("lbl", key, label)
		}
		if c.Finding.ID != want || c.Unpaired == paired {
			t.Errorf("%s: id %s unpaired %v, want paired=%v", label, c.Finding.ID, c.Unpaired, paired)
		}
	}
}

func TestDecodedPartPairs(t *testing.T) {
	reg := defaultRegistry(t)
	akid, sec := part(t, reg, "aws", "access_key_id", 0), part(t, reg, "aws", "secret_access_key", 0)
	line1 := "AWS_ACCESS_KEY_ID=" + akid
	prefix := "AWS_SECRET_ACCESS_KEY: "
	root := lines(line1, prefix+keygen.B64(sec))
	d := newDetector(t, reg)
	var s sink
	ctx := context.Background()
	b := d.Begin()
	b.Detect(ctx, chunk("a.yaml", root), s.emit, s.event)
	b.Detect(ctx, b64Chunk("a.yaml", root, sec, len(line1)+1+len(prefix)), s.emit, s.event)
	if len(s.cands) != 0 {
		t.Fatal("a part was recorded before End")
	}
	b.End(ctx, s.emit, s.event)
	if len(s.cands) != 1 || s.cands[0].Finding.ID != Fingerprint("aws", akid, sec) {
		t.Errorf("candidates = %d, want one pair over the decoded secret", len(s.cands))
	}
}

func TestTwoFilesNeverPair(t *testing.T) {
	reg := defaultRegistry(t)
	akid, sec := part(t, reg, "aws", "access_key_id", 0), part(t, reg, "aws", "secret_access_key", 0)
	d := newDetector(t, reg)
	var s sink
	ctx := context.Background()
	d.Detect(ctx, chunk("a.env", lines("AWS_ACCESS_KEY_ID="+akid)), s.emit, s.event)
	d.Detect(ctx, chunk("b.env", lines("AWS_SECRET_ACCESS_KEY="+sec)), s.emit, s.event)
	var aws []candidate.Candidate
	for _, c := range s.cands {
		if c.Finding.Provider == "aws" {
			aws = append(aws, c)
		}
	}
	if len(aws) != 1 || aws[0].Finding.ID != Fingerprint("aws", akid) || !aws[0].Unpaired {
		t.Errorf("aws candidates = %d, want the unpaired key id only", len(aws))
	}
}

func TestSameSurfaceEntry(t *testing.T) {
	reg := loadRegistry(t, map[string]string{"providers/duo.yaml": duoYAML})
	id := expand(t, reg, `{{keypart "duo" "key_id"}}`)
	sec := expand(t, reg, `{{keypart "duo" "secret"}}`)
	ctx := context.Background()

	// A plain file is one entry: the parts pair across the whole file.
	d := newDetector(t, reg)
	var s sink
	d.Detect(ctx, chunk("a.env", lines(id, "", "", "", sec)), s.emit, s.event)
	if len(s.cands) != 1 || s.cands[0].Finding.ID != Fingerprint("duo", id, sec) {
		t.Errorf("plain file: candidates = %d, want one pair", len(s.cands))
	}

	// Chunks of different entries never pair, even within one batch.
	for _, other := range []model.Location{
		{SurfaceID: "claude-code", Field: "env.B"},
		{SurfaceID: "cursor", Field: "env.A"},
	} {
		d = newDetector(t, reg)
		s = sink{}
		b := d.Begin()
		c1 := chunk("settings.json", id)
		c1.Location.SurfaceID, c1.Location.Field = "claude-code", "env.A"
		c2 := chunk("settings.json", sec)
		c2.Location.SurfaceID, c2.Location.Field = other.SurfaceID, other.Field
		b.Detect(ctx, c1, s.emit, s.event)
		b.Detect(ctx, c2, s.emit, s.event)
		b.End(ctx, s.emit, s.event)
		if len(s.cands) != 1 || !s.cands[0].Unpaired || s.cands[0].Finding.ID != Fingerprint("duo", id) {
			t.Errorf("entries %v: candidates = %d, want the unpaired key id", other, len(s.cands))
		}
	}

	// The same entry pairs.
	d = newDetector(t, reg)
	s = sink{}
	b := d.Begin()
	c1 := chunk("settings.json", id)
	c1.Location.SurfaceID, c1.Location.Field = "claude-code", "env.A"
	c2 := c1
	c2.Data = []byte(sec)
	b.Detect(ctx, c1, s.emit, s.event)
	b.Detect(ctx, c2, s.emit, s.event)
	b.End(ctx, s.emit, s.event)
	if len(s.cands) != 1 || s.cands[0].Finding.ID != Fingerprint("duo", id, sec) {
		t.Errorf("same entry: candidates = %d, want one pair", len(s.cands))
	}
}

func TestTestMarkerAnyPart(t *testing.T) {
	reg := loadRegistry(t, map[string]string{"providers/duo.yaml": duoYAML})
	sec := expand(t, reg, `{{keypart "duo" "secret"}}`)
	plainID := "DUOK" + strings.Repeat("0", 16)
	var s sink
	newDetector(t, reg).Detect(context.Background(), chunk("a", lines(plainID, sec)), s.emit, s.event)
	if len(s.cands) != 1 || !s.cands[0].Ctx.TestMarker {
		t.Errorf("candidates = %d; a marker in any part must set TestMarker", len(s.cands))
	}
	s = sink{}
	newDetector(t, reg).Detect(context.Background(), chunk("a", lines(plainID)), s.emit, s.event)
	if len(s.cands) != 1 || s.cands[0].Ctx.TestMarker {
		t.Error("an unmarked key id has TestMarker set")
	}
}

func TestThreePartCredential(t *testing.T) {
	reg := loadRegistry(t, map[string]string{"providers/trio.yaml": trioYAML})
	id0, id1 := expand(t, reg, `{{keypart "trio" "id"}}`), expand(t, reg, `{{keypart "trio" "id" 1}}`)
	sec := expand(t, reg, `{{keypart "trio" "secret"}}`)
	ten := expand(t, reg, `{{keypart "trio" "tenant"}}`)
	var s sink
	d := newDetector(t, reg)
	// Both ids want the one secret and tenant; id0 is nearer, id1 is unpaired.
	d.Detect(context.Background(), chunk("a", lines(id0, sec, ten, "", "", id1)), s.emit, s.event)
	got := map[string]bool{}
	for _, c := range s.cands {
		got[c.Finding.ID] = c.Unpaired
	}
	want := map[string]bool{Fingerprint("trio", id0, sec, ten): false, Fingerprint("trio", id1): true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("findings = %v, want %v", got, want)
	}
	// A missing tenant leaves the id unpaired although a secret is present.
	s = sink{}
	newDetector(t, reg).Detect(context.Background(), chunk("a", lines(id0, sec)), s.emit, s.event)
	if len(s.cands) != 1 || !s.cands[0].Unpaired || s.cands[0].Finding.ID != Fingerprint("trio", id0) {
		t.Errorf("missing part: candidates = %d", len(s.cands))
	}
}

func TestGoogleOverlap(t *testing.T) {
	reg := defaultRegistry(t)
	key := expand(t, reg, `{{key "google-gemini"}}`)
	cases := []struct {
		text, winner string
		also         []string
	}{
		{"VERTEX_KEY=" + key, "google-vertex.api-key", []string{"google-gemini.api-key"}},
		{"VERTEX_API_KEY=" + key, "google-vertex.api-key", []string{model.DetectorGenericHighEntropy, "google-gemini.api-key"}},
		{"GEMINI_API_KEY=" + key, "google-gemini.api-key", []string{model.DetectorGenericHighEntropy}},
		{"key " + key, "google-gemini.api-key", nil},
	}
	for _, c := range cases {
		d := newDetector(t, reg)
		var s sink
		d.Detect(context.Background(), chunk("a", c.text), s.emit, s.event)
		if len(s.cands) != 1 {
			t.Fatalf("%s: candidates = %d", c.text[:10], len(s.cands))
		}
		m, _ := d.Merged(s.cands[0].Finding.ID)
		if m.Detector != c.winner || !slices.Equal(m.AlsoMatchedBy, c.also) {
			t.Errorf("%s: winner %s also %v, want %s %v", c.text[:10], m.Detector, m.AlsoMatchedBy, c.winner, c.also)
		}
	}
}

func TestRequiresKeywordsFrontier(t *testing.T) {
	reg := defaultRegistry(t)
	key := expand(t, reg, `{{key "mistral"}}`)
	var s sink
	newDetector(t, reg).Detect(context.Background(), chunk("a", lines("value "+key)), s.emit, s.event)
	if len(s.cands) != 0 {
		t.Errorf("a Mistral-shaped value without keyword gave %d findings", len(s.cands))
	}
	s = sink{}
	newDetector(t, reg).Detect(context.Background(), chunk("a", lines("mistral: "+key)), s.emit, s.event)
	if len(s.cands) != 1 || s.cands[0].Finding.Provider != "mistral" {
		t.Errorf("with keyword: candidates = %d", len(s.cands))
	}
}

// TestPairingOrderIndependent feeds the same two batches with their chunks in
// different orders and checks the merged findings are identical.
func TestPairingOrderIndependent(t *testing.T) {
	reg := defaultRegistry(t)
	a, b := part(t, reg, "aws", "access_key_id", 0), part(t, reg, "aws", "access_key_id", 1)
	x, y := part(t, reg, "aws", "secret_access_key", 0), part(t, reg, "aws", "secret_access_key", 1)
	type src struct {
		path string
		root string
		subs []candidate.Chunk
	}
	mk := func(path, akid, sec string) src {
		l1 := "AWS_ACCESS_KEY_ID=" + akid
		pre := "AWS_SECRET_ACCESS_KEY: "
		root := lines(l1, pre+keygen.B64(sec), "AWS_SECRET_ACCESS_KEY="+y, "AWS_ACCESS_KEY_ID="+b)
		return src{path, root, []candidate.Chunk{b64Chunk(path, root, sec, len(l1)+1+len(pre))}}
	}
	srcs := []src{mk("a.env", a, x), mk("b.env", b, x)}
	run := func(reverse bool) []model.Finding {
		d := newDetector(t, reg)
		var s sink
		ctx := context.Background()
		order := []int{0, 1}
		if reverse {
			order = []int{1, 0}
		}
		for _, i := range order {
			sc := srcs[i]
			bt := d.Begin()
			chunks := append([]candidate.Chunk{chunk(sc.path, sc.root)}, sc.subs...)
			if reverse {
				slices.Reverse(chunks)
			}
			for _, c := range chunks {
				bt.Detect(ctx, c, s.emit, s.event)
			}
			bt.End(ctx, s.emit, s.event)
		}
		var out []model.Finding
		for _, c := range s.cands {
			m, ok := d.Merged(c.Finding.ID)
			if !ok {
				t.Fatal("merged missing")
			}
			out = append(out, m)
		}
		slices.SortFunc(out, func(p, q model.Finding) int { return strings.Compare(p.ID, q.ID) })
		return out
	}
	first, second := run(false), run(true)
	if len(first) == 0 || !reflect.DeepEqual(first, second) {
		t.Errorf("pairing depends on chunk order:\n%v\n%v", first, second)
	}
}

func TestBatchStopping(t *testing.T) {
	reg := defaultRegistry(t)
	akid, sec := part(t, reg, "aws", "access_key_id", 0), part(t, reg, "aws", "secret_access_key", 0)
	text := lines("AWS_ACCESS_KEY_ID="+akid, "AWS_SECRET_ACCESS_KEY="+sec)

	// A canceled context: End records nothing.
	d := newDetector(t, reg)
	var s sink
	ctx, cancel := context.WithCancel(context.Background())
	b := d.Begin()
	b.Detect(context.Background(), chunk("a.env", text), s.emit, s.event)
	cancel()
	b.End(ctx, s.emit, s.event)
	if len(s.cands) != 0 {
		t.Error("End recorded on a canceled context")
	}
	// emit returning false in Detect stops the batch: End emits nothing more.
	openaiKey := expand(t, reg, `{{key "openai"}}`)
	n := 0
	stop := func(candidate.Candidate) bool { n++; return false }
	b = newDetector(t, reg).Begin()
	b.Detect(context.Background(), chunk("a.env", "OPENAI_API_KEY="+openaiKey+"\n"+text), stop, func(model.Event) {})
	b.Detect(context.Background(), chunk("a.env", text), stop, func(model.Event) {})
	b.End(context.Background(), stop, func(model.Event) {})
	if n != 1 {
		t.Errorf("emit called %d times after returning false, want 1", n)
	}
	// emit returning false in End stops after the first credential.
	n = 0
	two := lines("AWS_ACCESS_KEY_ID="+akid, "AWS_SECRET_ACCESS_KEY="+sec, "", "", "", "AWS_ACCESS_KEY_ID="+part(t, reg, "aws", "access_key_id", 1))
	newDetector(t, reg).Detect(context.Background(), chunk("a.env", two), stop, func(model.Event) {})
	if n != 1 {
		t.Errorf("End emitted %d times after emit returned false, want 1", n)
	}
	// End without buffered parts is a no-op.
	newDetector(t, reg).Begin().End(context.Background(), stop, func(model.Event) {})
}

func TestScopeKey(t *testing.T) {
	loc := model.Location{SurfaceID: "s", Field: "f"}
	if scopeKey(pairingSameFile, loc) != "" || scopeKey(pairingSameSurfaceEntry, loc) != "s\x00f" ||
		scopeKey(pairingSameSurfaceEntry, model.Location{}) != "\x00" {
		t.Error("scopeKey")
	}
}

// TestHexIsNotASecretPart: a 40-character hex value (a git commit or SHA-1 hash) next
// to AWS_SECRET_ACCESS_KEY= is below the secret's entropy minimum, so it never pairs
// and the key id is reported unpaired.
func TestHexIsNotASecretPart(t *testing.T) {
	reg := defaultRegistry(t)
	akid := part(t, reg, "aws", "access_key_id", 0)
	hexValue := strings.Repeat("0123456789abcdef", 3)[:40]
	if shannon([]byte(hexValue)) > 4.0 {
		t.Fatal("hex value entropy above 4 bits")
	}
	var s sink
	newDetector(t, reg).Detect(context.Background(), chunk("a.env", lines("AWS_ACCESS_KEY_ID="+akid, "AWS_SECRET_ACCESS_KEY="+hexValue)), s.emit, s.event)
	var aws []candidate.Candidate
	for _, c := range s.cands {
		if c.Finding.Provider == "aws" {
			aws = append(aws, c)
		}
	}
	if len(aws) != 1 || !aws[0].Unpaired || aws[0].Finding.ID != Fingerprint("aws", akid) {
		t.Errorf("aws candidates = %d, want the key id unpaired", len(aws))
	}
}
