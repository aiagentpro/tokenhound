package fixplan

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/ownership"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/secret"
	"github.com/aiagentpro/tokenhound/pkg/model"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

var update = flag.Bool("update", false, "rewrite golden files under testdata")

var (
	repo    = model.Target{Kind: model.TargetRepo, ID: "example", Visibility: model.VisibilityPrivate}
	machine = model.Target{Kind: model.TargetMachine, ID: "local", Visibility: model.VisibilityUnknown}
	image   = model.Target{Kind: model.TargetImage, ID: "example/app:1", Visibility: model.VisibilityUnknown}

	envFile    = model.Location{Target: repo, Kind: model.LocationFile, Path: ".env", Line: 3, Column: 16}
	envCommit  = model.Location{Target: repo, Kind: model.LocationCommit, Path: ".env", Line: 3, Column: 16, Commit: "8c1e2f0"}
	srcCommit  = model.Location{Target: repo, Kind: model.LocationCommit, Path: "src/config.py", Line: 7, Commit: "8c1e2f0"}
	npmCommit  = model.Location{Target: repo, Kind: model.LocationCommit, Path: "web/.npmrc", Line: 1, Commit: "1a2b3c4"}
	claudeSurf = model.Location{Target: machine, Kind: model.LocationSurface, Path: "~/.claude/settings.local.json", Line: 14, SurfaceID: "claude-code.settings", Field: "env.OPENAI_API_KEY"}
	imageLayer = model.Location{Target: image, Kind: model.LocationImage, Path: "app/.env", Layer: "sha256:abc"}
)

func defaultRegistry(t testing.TB) *registry.Registry {
	t.Helper()
	r, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func redact(t testing.TB, reg *registry.Registry, id string, seed uint64) string {
	t.Helper()
	k, err := keygen.Key(reg, id, seed)
	if err != nil {
		t.Fatal(err)
	}
	return secret.New(k).Redacted()
}

func redactPart(t testing.TB, reg *registry.Registry, provider, part string, seed uint64) model.CredentialPart {
	t.Helper()
	k, err := keygen.KeyPart(reg, provider, part, seed)
	if err != nil {
		t.Fatal(err)
	}
	// Detect keeps the secret_group capture of a part whose pattern has one.
	p, _ := reg.Provider(provider)
	for _, cp := range p.Credential.Parts {
		if pat := patternNamed(p, cp.Pattern); cp.Name == part && pat.SecretGroup > 0 {
			k = regexp.MustCompile(pat.Regex).FindStringSubmatch(k)[pat.SecretGroup]
		}
	}
	return model.CredentialPart{Name: part, Redacted: secret.New(k).Redacted()}
}

// goldenCases are the I/O matrix inputs; their plans are pinned in testdata.
func goldenCases(t testing.TB, reg *registry.Registry) map[string]model.Finding {
	openai := model.Finding{
		ID: "th_0123456789abcdef", Provider: "openai", Detector: "openai.project-key",
		Confidence: model.ConfidenceHigh, Redacted: redact(t, reg, "openai.project-key", 1),
		Locations: []model.Location{envFile, envCommit, claudeSurf}, Status: model.StatusLive, Verified: true,
	}
	with := func(f model.Finding, edit func(*model.Finding)) model.Finding {
		f.Locations = slices.Clone(f.Locations)
		edit(&f)
		return f
	}
	akid, sec := redactPart(t, reg, "aws", "access_key_id", 1), redactPart(t, reg, "aws", "secret_access_key", 1)
	azKey, azRes := redactPart(t, reg, "azure-openai", "api_key", 1), redactPart(t, reg, "azure-openai", "resource", 1)
	return map[string]model.Finding{
		"live": openai,
		"dead": with(openai, func(f *model.Finding) { f.Status = model.StatusDead }),
		"unverified": with(openai, func(f *model.Finding) {
			f.Status, f.Verified, f.StatusReason = model.StatusNotVerified, false, "offline"
		}),
		"multipart-aws": {
			ID: "th_1111111111111111", Provider: "aws", Detector: "aws.access-key-id", Confidence: model.ConfidenceHigh,
			Redacted: akid.Redacted, CredentialParts: []model.CredentialPart{akid, sec},
			Locations: []model.Location{envFile, envCommit}, Status: model.StatusNotVerified,
		},
		"multipart-azure-openai": {
			ID: "th_2222222222222222", Provider: "azure-openai", Detector: "azure-openai.api-key", Confidence: model.ConfidenceMedium,
			Redacted: azKey.Redacted, CredentialParts: []model.CredentialPart{azKey, azRes},
			Locations: []model.Location{srcCommit}, Status: model.StatusNotVerified,
		},
		"history-only": with(openai, func(f *model.Finding) { f.Locations = []model.Location{npmCommit, srcCommit} }),
		"surface-only": with(openai, func(f *model.Finding) { f.Locations = []model.Location{claudeSurf} }),
		"image":        with(openai, func(f *model.Finding) { f.Locations = []model.Location{envFile, imageLayer} }),
		"generic": {
			ID: "th_3333333333333333", Provider: model.ProviderGeneric, Detector: model.DetectorGenericHighEntropy,
			Confidence: model.ConfidenceLow, Redacted: "a8Kx2Q...m4Zt (32)",
			Locations: []model.Location{srcCommit}, Status: model.StatusNotVerified,
		},
		"short-key": with(openai, func(f *model.Finding) {
			f.Redacted = secret.New("sk-ab12cd34ef5").Redacted()
			f.Locations = []model.Location{srcCommit}
		}),
	}
}

func marshal(t testing.TB, p *model.FixPlan) []byte {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	// The steps are encoded directly: FixPlan.MarshalJSON would escape ">" as \u003e.
	if err := enc.Encode(map[string][]model.FixStep{"steps": p.Steps}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestGoldenPlans pins the plan of every I/O matrix case byte for byte, and checks
// each plan is the same on a second build.
func TestGoldenPlans(t *testing.T) {
	reg := defaultRegistry(t)
	for name, f := range goldenCases(t, reg) {
		t.Run(name, func(t *testing.T) {
			got := marshal(t, Build(f, reg))
			if again := marshal(t, Build(f, reg)); !bytes.Equal(got, again) {
				t.Fatal("two builds differ")
			}
			file := filepath.Join("testdata", name+".golden.json")
			if *update {
				if err := os.WriteFile(file, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
				t.Errorf("%s mismatch (run with -update if intended)\n--- got\n%s", file, got)
			}
			checkShape(t, Build(f, reg))
		})
	}
}

// checkShape asserts the rules every plan follows: closed kind enum, n consecutive
// from 1, kinds in plan order with revoke first and ScopeKeeper last, ASCII only with
// no em/en dash or ellipsis character.
func checkShape(t *testing.T, p *model.FixPlan) {
	t.Helper()
	if p == nil || len(p.Steps) < 4 {
		t.Fatalf("plan = %+v", p)
	}
	order := []model.FixKind{model.FixRevoke, model.FixReplace, model.FixPurge, model.FixCheckUsage, model.FixScopeKeeper}
	last := -1
	for i, s := range p.Steps {
		if !s.Kind.Valid() {
			t.Errorf("step %d kind %q not in the enum", i, s.Kind)
		}
		if s.N != i+1 {
			t.Errorf("step %d has n = %d", i, s.N)
		}
		k := slices.Index(order, s.Kind)
		if k <= last {
			t.Errorf("step %d kind %s out of order", i, s.Kind)
		}
		last = k
		if s.Title == "" {
			t.Errorf("step %d has no title", i)
		}
		for _, text := range []string{s.Title, s.Detail, s.URL, s.Command} {
			for _, r := range text {
				if r > 0x7e || r < 0x20 && r != '\n' {
					t.Errorf("step %d holds non-ASCII or control character %q", i, r)
				}
			}
		}
	}
	if p.Steps[0].Kind != model.FixRevoke || p.Steps[len(p.Steps)-1].Kind != model.FixScopeKeeper {
		t.Errorf("plan does not start with revoke and end with scopekeeper: %+v", p.Steps)
	}
}

func step(p *model.FixPlan, k model.FixKind) (model.FixStep, bool) {
	for _, s := range p.Steps {
		if s.Kind == k {
			return s, true
		}
	}
	return model.FixStep{}, false
}

// TestMatrix checks the I/O matrix rules directly, independent of the goldens.
func TestMatrix(t *testing.T) {
	reg := defaultRegistry(t)
	cases := goldenCases(t, reg)
	openai, _ := reg.Provider("openai")
	scopeKeeper := reg.Snapshot().Links.ScopeKeeper
	if scopeKeeper == "" {
		t.Fatal("snapshot has no scopekeeper link")
	}

	live := Build(cases["live"], reg)
	if len(live.Steps) != 5 {
		t.Fatalf("live plan has %d steps", len(live.Steps))
	}
	if s := live.Steps[0]; s.URL != openai.RevokeURL {
		t.Errorf("revoke url = %q", s.URL)
	}
	if s := live.Steps[1]; !slices.Equal(s.Locations, cases["live"].Locations) || !strings.Contains(s.Detail, "OPENAI_API_KEY") {
		t.Errorf("replace = %+v", s)
	}
	purge := live.Steps[2]
	id := cases["live"].ID
	if purge.Command != "git filter-repo --replace-text tokenhound-purge-"+id+".txt" ||
		!strings.Contains(purge.Detail, "\nregex:sk\\-pro[") ||
		!strings.Contains(purge.Detail, "force-push") || !strings.Contains(purge.Detail, "re-clone") ||
		!strings.Contains(purge.Detail, "\ngit filter-repo --invert-paths --path .env") ||
		!slices.Equal(purge.Locations, []model.Location{envCommit}) {
		t.Errorf("purge = %+v", purge)
	}
	if s := live.Steps[3]; s.URL != openai.UsageURL {
		t.Errorf("check_usage url = %q", s.URL)
	}
	if s := live.Steps[4]; s.URL != scopeKeeper {
		t.Errorf("scopekeeper url = %q", s.URL)
	}

	surface := Build(cases["surface-only"], reg)
	if _, ok := step(surface, model.FixPurge); ok || len(surface.Steps) != 4 {
		t.Errorf("surface-only plan = %+v", surface.Steps)
	}

	img, _ := step(Build(cases["image"], reg), model.FixPurge)
	if img.Command != "" || !strings.Contains(img.Detail, "Rebuild image example/app:1 without layer sha256:abc.") ||
		!slices.Equal(img.Locations, []model.Location{imageLayer}) || strings.Contains(img.Detail, "regex:") {
		t.Errorf("image purge = %+v", img)
	}

	dead := Build(cases["dead"], reg).Steps[0]
	if !strings.Contains(dead.Detail, "verified dead") || !strings.Contains(dead.Detail, "Confirm it is revoked") || dead.URL != openai.RevokeURL {
		t.Errorf("dead revoke = %+v", dead)
	}

	gen := Build(cases["generic"], reg)
	if s := gen.Steps[0]; s.URL != "" || !strings.Contains(s.Detail, "service that issued it") {
		t.Errorf("generic revoke = %+v", s)
	}
	if s, _ := step(gen, model.FixCheckUsage); s.URL != "" || !strings.Contains(s.Detail, "service that issued it") {
		t.Errorf("generic check_usage = %+v", s)
	}
	if s, _ := step(gen, model.FixPurge); !strings.Contains(s.Detail, "regex:a8Kx2Q"+model.GenericValueClass+"{22}m4Zt==>TOKENHOUND_REMOVED_generic") {
		t.Errorf("generic purge = %q", s.Detail)
	}

	short, _ := step(Build(cases["short-key"], reg), model.FixPurge)
	if !strings.Contains(short.Detail, "shorter than 20 characters") {
		t.Errorf("short key purge = %q", short.Detail)
	}
	if long := purge.Detail; strings.Contains(long, "shorter than 20") {
		t.Errorf("long key carries the short-key warning")
	}

	for name, parts := range map[string][]string{"multipart-aws": {"access-key-id", "secret-access-key"}, "multipart-azure-openai": {"api-key", "endpoint"}} {
		f := cases[name]
		s, _ := step(Build(f, reg), model.FixPurge)
		lines := regexLines(s.Detail)
		if len(lines) != len(f.CredentialParts) {
			t.Fatalf("%s: %d regex lines for %d parts", name, len(lines), len(f.CredentialParts))
		}
		p, _ := reg.Provider(f.Provider)
		for i, cp := range f.CredentialParts {
			pat := patternNamed(p, parts[i])
			class, _ := bodyClass(pat)
			want, _, _ := purgeLine(cp.Redacted, class, f.Provider)
			if lines[i] != want {
				t.Errorf("%s part %d line %q, want %q", name, i, lines[i], want)
			}
		}
	}
}

func patternNamed(p registry.Provider, name string) registry.Pattern {
	for _, pt := range p.Patterns {
		if pt.Name == name {
			return pt
		}
	}
	return registry.Pattern{}
}

// regexLines returns the regex: lines of a purge detail.
func regexLines(detail string) []string {
	var out []string
	for l := range strings.SplitSeq(detail, "\n") {
		if strings.HasPrefix(l, "regex:") {
			out = append(out, l)
		}
	}
	return out
}

// compileLine turns a replace-text line into an anchored Go regexp.
func compileLine(t *testing.T, line string) *regexp.Regexp {
	t.Helper()
	body, ok := strings.CutPrefix(line, "regex:")
	if !ok {
		t.Fatalf("line %q has no regex: prefix", line)
	}
	i := strings.LastIndex(body, "==>")
	if i < 0 {
		t.Fatalf("line %q has no ==>", line)
	}
	return regexp.MustCompile(`^(?:` + body[:i] + `)$`)
}

func TestUnknownProviderAndPattern(t *testing.T) {
	reg := defaultRegistry(t)
	f := goldenCases(t, reg)["live"]
	f.Provider, f.Detector = "nope", "nope.key"
	p := Build(f, reg)
	checkShape(t, p)
	if p.Steps[0].URL != "" || p.Steps[len(p.Steps)-2].URL != "" {
		t.Errorf("unknown provider has links: %+v", p.Steps)
	}
	s, ok := step(p, model.FixPurge)
	if !ok || s.Command != "" || strings.Contains(s.Detail, "regex:") || !strings.Contains(s.Detail, "--invert-paths --path .env") {
		t.Errorf("unknown provider purge = %+v", s)
	}
	// A multi-part finding whose part names no registry part keeps the other lines.
	m := goldenCases(t, reg)["multipart-aws"]
	m.CredentialParts = append([]model.CredentialPart{{Name: "nope", Redacted: m.Redacted}}, m.CredentialParts[1:]...)
	s, _ = step(Build(m, reg), model.FixPurge)
	if n := len(regexLines(s.Detail)); n != 1 || s.Command == "" {
		t.Errorf("partly unknown parts: %d lines, command %q", n, s.Command)
	}
	// A nil registry still gives a well-formed plan, without links.
	checkShape(t, Build(f, nil))
}

func TestParseRedacted(t *testing.T) {
	for _, c := range []struct {
		in       string
		pre, suf string
		n        int
		ok       bool
	}{
		{"sk-pro...a1b2 (51)", "sk-pro", "a1b2", 51, true},
		{"a......xy (16)", "a...", "xy", 16, true},
		{"sk-pro...a1b2 (19)", "", "", 0, false},
		{"sk-pro..a1b2 (51)", "", "", 0, false},
		{"sk-pro...a1b2", "", "", 0, false},
		{"sk-pro...a1b2 (x)", "", "", 0, false},
		{"... (0)", "", "", 0, false},
	} {
		pre, suf, n, ok := parseRedacted(c.in)
		if pre != c.pre || suf != c.suf || n != c.n || ok != c.ok {
			t.Errorf("parseRedacted(%q) = %q %q %d %v", c.in, pre, suf, n, ok)
		}
	}
}

func TestBodyClass(t *testing.T) {
	for _, c := range []struct {
		regex string
		group int
		want  string
	}{
		{`\bsk-proj-[A-Za-z0-9_-]{20,200}T3BlbkFJ[A-Za-z0-9_-]{20,200}`, 0, `[\-0-9A-Z_a-z]`},
		{`(?:^|[^A-Za-z0-9/+])([A-Za-z0-9/+]{40})(?:$|[^A-Za-z0-9/+=])`, 1, `[+/-9A-Za-z]`},
		{`https://([a-z0-9-]{1,63})\.openai\.azure\.com`, 1, `[\-0-9a-z]`},
		{`(?i)key_[a-f]{4}`, 0, `[A-FKY_a-fky]`},
		{`x[\]\[\\^]`, 0, `[\[-\^x]`},
		{`a.b`, 0, `[\x00-\x09\x0b-\x7f]`},
	} {
		got, ok := bodyClass(registry.Pattern{Regex: c.regex, SecretGroup: c.group})
		if !ok || got != c.want {
			t.Errorf("bodyClass(%q) = %q, %v; want %q", c.regex, got, ok, c.want)
		}
		if _, err := regexp.Compile(got); err != nil {
			t.Errorf("class %q does not compile: %v", got, err)
		}
	}
	for _, bad := range []registry.Pattern{{Regex: `(`}, {Regex: `a(b)`, SecretGroup: 2}, {Regex: `\x{100}`}} {
		if got, ok := bodyClass(bad); ok {
			t.Errorf("bodyClass(%q) = %q, want failure", bad.Regex, got)
		}
	}
}

// TestEveryProviderPurgeLine is the per-provider property test: for every detector
// and every credential part, the line built from key 1's redacted form matches key 1,
// rejects key 2 (seed 2) whenever key 2's redacted form differs, always rejects keys
// that differ from key 1 in a visible character or in length, and holds no substring
// of key 1 longer than its visible prefix or suffix.
func TestEveryProviderPurgeLine(t *testing.T) {
	reg := defaultRegistry(t)
	type subject struct {
		name, provider string
		pat            registry.Pattern
		gen            func(seed uint64) (string, error)
	}
	var subjects []subject
	for _, d := range reg.Detectors() {
		subjects = append(subjects, subject{d.ID, d.Provider, d.Pattern, func(seed uint64) (string, error) { return keygen.Key(reg, d.ID, seed) }})
	}
	for _, p := range reg.Providers() {
		if p.Credential == nil {
			continue
		}
		for _, cp := range p.Credential.Parts {
			subjects = append(subjects, subject{p.ID + "/" + cp.Name, p.ID, patternNamed(p, cp.Pattern),
				func(seed uint64) (string, error) { return keygen.KeyPart(reg, p.ID, cp.Name, seed) }})
		}
	}
	sameRedacted := 0
	for _, s := range subjects {
		t.Run(s.name, func(t *testing.T) {
			// The key detect keeps is the secret_group capture when the pattern has one.
			key := func(seed uint64) string {
				k, err := s.gen(seed)
				if err != nil {
					t.Fatal(err)
				}
				if s.pat.SecretGroup > 0 {
					m := regexp.MustCompile(s.pat.Regex).FindStringSubmatch(k)
					if m == nil {
						t.Fatalf("generated key does not match %q", s.pat.Regex)
					}
					k = m[s.pat.SecretGroup]
				}
				return k
			}
			k1, k2 := key(1), key(2)
			class, ok := bodyClass(s.pat)
			if !ok {
				t.Fatalf("no body class for %q", s.pat.Regex)
			}
			r1 := secret.New(k1).Redacted()
			line, n, ok := purgeLine(r1, class, s.provider)
			if !ok || n != len([]rune(k1)) {
				t.Fatalf("purgeLine(%q) = %q, %d, %v", r1, line, n, ok)
			}
			re := compileLine(t, line)
			if !re.MatchString(k1) {
				t.Errorf("%s does not match key 1 (%s)", line, r1)
			}
			if r2 := secret.New(k2).Redacted(); r2 != r1 {
				if re.MatchString(k2) {
					t.Errorf("%s matches key 2 (%s)", line, r2)
				}
			} else {
				sameRedacted++
			}
			for _, k := range mutants(k1, class) {
				if re.MatchString(k) {
					t.Errorf("%s matches a key differing from key 1 in a visible character or length", line)
				}
			}
			// The replacement is a fixed text; the pattern before it is what is built
			// from the key. (Test keys carry the TOKENHOUNDTEST marker, which shares
			// "TOKENHOUND" with the replacement text, so only the pattern is searched.)
			pattern, repl, _ := strings.Cut(line, "==>")
			if repl != "TOKENHOUND_REMOVED_"+s.provider {
				t.Errorf("replacement = %q", repl)
			}
			pre, suf := secret.Split(n)
			r := []rune(k1)
			for size := max(pre, suf) + 1; size <= len(r); size++ {
				for i := 0; i+size <= len(r); i++ {
					if strings.Contains(pattern, string(r[i:i+size])) {
						t.Fatalf("the pattern holds a %d-rune substring of the key", size)
					}
				}
			}
			// The python re dialect git filter-repo uses accepts the same escapes: every
			// escaped character is non-alphanumeric ASCII.
			for i := 0; i+1 < len(line); i++ {
				if line[i] == '\\' {
					c := line[i+1]
					if c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'w' || c >= 'y' && c <= 'z' {
						t.Errorf("line %q escapes alphanumeric %q", line, c)
					}
					i++
				}
			}
		})
	}
	t.Logf("%d of %d subjects: key 2 has the same redacted form as key 1 (same visible marker suffix, prefix and length), so the anchored line matches both by design", sameRedacted, len(subjects))
}

// mutants returns keys that differ from k in its first visible rune, its last visible
// rune, or its length by one hidden rune.
func mutants(k, class string) []string {
	r := []rune(k)
	in := regexp.MustCompile(`^` + class + `$`)
	other := func(c rune) rune {
		for _, x := range "Zz9_Aa0" {
			if x != c && in.MatchString(string(x)) {
				return x
			}
		}
		return '!'
	}
	pre, _ := secret.Split(len(r))
	var out []string
	if pre > 0 {
		m := slices.Clone(r)
		m[0] = '!'
		out = append(out, string(m))
		m = slices.Clone(r)
		m[len(m)-1] = '!'
		out = append(out, string(m))
	}
	mid := len(r) / 2
	longer := slices.Insert(slices.Clone(r), mid, other(r[mid]))
	shorter := slices.Delete(slices.Clone(r), mid, mid+1)
	return append(out, string(longer), string(shorter))
}

// TestZeroNetwork proves Build makes no network call, for every golden case and for
// every provider.
func TestZeroNetwork(t *testing.T) {
	reg := defaultRegistry(t)
	before := netx.Dials()
	for _, f := range goldenCases(t, reg) {
		Build(f, reg)
	}
	for _, p := range reg.Providers() {
		f := goldenCases(t, reg)["live"]
		f.Provider, f.Detector = p.ID, p.ID+"."+p.Patterns[0].Name
		Build(f, reg)
	}
	if got := netx.Dials(); got != before {
		t.Errorf("Build dialled %d times", got-before)
	}
}

// TestDefaultAdapterOwnership runs the default adapter on a fully populated Finding:
// it changes only FixPlan, and sets exactly Build's plan.
func TestDefaultAdapterOwnership(t *testing.T) {
	reg := defaultRegistry(t)
	f, ok := Lookup(Default)
	if !ok {
		t.Fatal("default planner not registered")
	}
	p, err := f(Options{Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	before := ownership.Full()
	got := ownership.Full()
	p.Plan(&got)
	if changed := ownership.Changed(before, got, ownership.FixPlan); len(changed) != 0 {
		t.Errorf("fixplan changed fields it does not own: %v", changed)
	}
	if want := Build(before, reg); got.FixPlan == nil || !bytes.Equal(marshal(t, got.FixPlan), marshal(t, want)) {
		t.Errorf("stage plan differs from Build")
	}
}

// TestTooShortPartNotPurgedByPattern: a credential part under 8 runes shows fewer than
// 4 runes in its redacted form, so its regex line would match almost anything; it is
// replaced by a detail line naming the part, and the other parts keep their lines.
func TestTooShortPartNotPurgedByPattern(t *testing.T) {
	reg := defaultRegistry(t)
	f := goldenCases(t, reg)["multipart-azure-openai"]
	f.CredentialParts = []model.CredentialPart{f.CredentialParts[0], {Name: "resource", Redacted: secret.New("abc").Redacted()}}
	s, _ := step(Build(f, reg), model.FixPurge)
	lines := regexLines(s.Detail)
	if len(lines) != 1 || !strings.Contains(lines[0], "[0-9a-f]") {
		t.Errorf("regex lines = %q, want the api_key line only", lines)
	}
	if !strings.Contains(s.Detail, "The resource part is too short to purge safely by pattern; remove it by hand or remove the whole file.") {
		t.Errorf("detail = %q", s.Detail)
	}
	if s.Command == "" {
		t.Error("the api_key line was built, so the replace-text command must stay")
	}

	// Only a too-short single-part key: no regex line, so no replace-text command.
	g := goldenCases(t, reg)["short-key"]
	g.Redacted = secret.New("sk-ab12").Redacted()
	s, _ = step(Build(g, reg), model.FixPurge)
	if s.Command != "" || len(regexLines(s.Detail)) != 0 || !strings.Contains(s.Detail, "The key part is too short") {
		t.Errorf("too-short key purge = %+v", s)
	}
}

// TestPurgeCommandQuotesFileName: a finding id from a library caller is shell-quoted
// in the command.
func TestPurgeCommandQuotesFileName(t *testing.T) {
	reg := defaultRegistry(t)
	f := goldenCases(t, reg)["live"]
	f.ID = "x; rm -rf ~"
	s, _ := step(Build(f, reg), model.FixPurge)
	if want := "git filter-repo --replace-text 'tokenhound-purge-x; rm -rf ~.txt'"; s.Command != want {
		t.Errorf("command = %q, want %q", s.Command, want)
	}
}

// TestStory425PatternFix: Claude Code OAuth tokens and Claude session keys get their
// own revoke page and wording from the registry pattern fix block; an OpenAI sk-None-
// key keeps the OpenAI plan. No plan tells the user to call an endpoint with the key.
func TestStory425PatternFix(t *testing.T) {
	reg := defaultRegistry(t)
	transcript := model.Location{Target: machine, Kind: model.LocationSurface, Path: "~/.claude/projects/p/s.jsonl", Line: 2, SurfaceID: "claude-code.transcripts"}
	for _, tc := range []struct {
		detector, provider         string
		loc                        model.Location
		revokeURL, revoke, replace string
		usageURL                   string
	}{
		{"anthropic.oauth-token", "anthropic", envFile, "https://claude.ai/settings",
			"Revoke the token now in the Claude account that created it", "Store it in CLAUDE_CODE_OAUTH_TOKEN.",
			"https://claude.ai/settings"},
		{"anthropic.session-key", "anthropic", transcript, "https://claude.ai/settings",
			"Sign out of all sessions now", "Sign in again in the browser.",
			"https://claude.ai/settings"},
		{"openai.none-key", "openai", envFile, "https://platform.openai.com/api-keys",
			detailRevoke, "Store it in OPENAI_API_KEY.", "https://platform.openai.com/usage"},
		{"anthropic.api-key", "anthropic", envFile, "https://console.anthropic.com/settings/keys",
			detailRevoke, "Store it in ANTHROPIC_API_KEY.", "https://console.anthropic.com/settings/usage"},
	} {
		t.Run(tc.detector, func(t *testing.T) {
			f := model.Finding{
				ID: "th_0123456789abcdef", Provider: tc.provider, Detector: tc.detector,
				Confidence: model.ConfidenceHigh, Redacted: redact(t, reg, tc.detector, 1),
				Locations: []model.Location{tc.loc}, Status: model.StatusNotVerified,
			}
			plan := Build(f, reg)
			rev, rep, use := plan.Steps[0], plan.Steps[1], plan.Steps[2]
			if rev.Kind != model.FixRevoke || rev.URL != tc.revokeURL || !strings.Contains(rev.Detail, tc.revoke) ||
				!strings.Contains(rev.Detail, "TokenHound never revokes keys itself.") {
				t.Errorf("revoke step %+v", rev)
			}
			if rep.Kind != model.FixReplace || !strings.Contains(rep.Detail, tc.replace) {
				t.Errorf("replace step %+v", rep)
			}
			if use.Kind != model.FixCheckUsage || use.URL != tc.usageURL {
				t.Errorf("usage step %+v", use)
			}
			for _, s := range plan.Steps {
				for _, w := range []string{"curl", "call the", "/v1/", "api.anthropic.com", "api.openai.com"} {
					if strings.Contains(strings.ToLower(s.Detail), w) {
						t.Errorf("step %d tells the user to call an endpoint (%q): %q", s.N, w, s.Detail)
					}
				}
			}
		})
	}
}

// TestStory425SessionKeyNoAPIKeyVar: the session key replace step does not suggest
// ANTHROPIC_API_KEY, which belongs to Anthropic API keys.
func TestStory425SessionKeyNoAPIKeyVar(t *testing.T) {
	reg := defaultRegistry(t)
	f := model.Finding{
		ID: "th_0123456789abcdef", Provider: "anthropic", Detector: "anthropic.session-key",
		Confidence: model.ConfidenceHigh, Redacted: redact(t, reg, "anthropic.session-key", 1),
		Locations: []model.Location{envFile}, Status: model.StatusNotVerified,
	}
	if d := Build(f, reg).Steps[1].Detail; strings.Contains(d, "ANTHROPIC_API_KEY") || strings.Contains(d, "Store it in") {
		t.Errorf("replace step suggests an env var: %q", d)
	}
}
