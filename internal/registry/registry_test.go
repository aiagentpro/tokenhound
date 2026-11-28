package registry

import (
	"encoding/json"
	"io/fs"
	"slices"
	"strings"
	"testing"

	regdata "github.com/aiagentpro/tokenhound/registry"
)

// templated is a provider with a two-part credential whose verify URL is templated by
// the resource part, and a standalone pattern with its own verify block.
const templated = `id: foo
name: Foo AI
docs_url: https://foo.example.com/docs
revoke_url: https://foo.example.com/keys
rotate_doc: https://foo.example.com/rotate
usage_url: https://foo.example.com/usage
credential:
  parts:
    - {name: api_key, pattern: api-key}
    - {name: resource, pattern: endpoint}
  pairing: same-file
patterns:
  - name: api-key
    regex: '\b[a-f0-9]{32}\b'
    confidence: medium
  - name: endpoint
    regex: 'https://([a-z0-9-]{1,63})\.foo\.example\.com'
    secret_group: 1
    confidence: high
  - name: standalone
    regex: '\bfoo_[A-Za-z0-9]{32}'
    confidence: high
    verify:
      method: GET
      url: https://api.foo.example.com:443/v1/me
      auth: {scheme: bearer}
      live_when: {status: [200]}
      dead_when: {status: [401]}
verify:
  method: GET
  url: https://<resource>.foo.example.com/v1/models?api-version=1
  host_suffixes: [foo.example.com]
  auth: {scheme: azure-key}
  live_when: {status: [200]}
  dead_when: {status: [401]}
`

func loadTemplated(t *testing.T) Provider {
	t.Helper()
	r, _, err := Load(baseFS(t, map[string]string{"providers/foo.yaml": templated}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	p, ok := r.Provider("foo")
	if !ok {
		t.Fatal("provider foo missing")
	}
	return p
}

func TestVerifyFor(t *testing.T) {
	p := loadTemplated(t)
	if v := p.VerifyFor("api-key"); v == nil || v.Auth.Scheme != "azure-key" {
		t.Errorf("VerifyFor(api-key) = %+v, want the provider block", v)
	}
	if v := p.VerifyFor("standalone"); v == nil || v.Auth.Scheme != "bearer" {
		t.Errorf("VerifyFor(standalone) = %+v, want the pattern block", v)
	}
	if v := p.VerifyFor("nope"); v == nil || v.Auth.Scheme != "azure-key" {
		t.Errorf("VerifyFor(nope) = %+v, want the provider block", v)
	}
	// A copy: changing it never changes the provider.
	v := p.VerifyFor("api-key")
	v.HostSuffixes[0] = "evil.example"
	if p.VerifyFor("api-key").HostSuffixes[0] != "foo.example.com" {
		t.Error("VerifyFor returned shared state")
	}
	s := p.VerifyFor("standalone")
	s.LiveWhen.Status[0] = 500
	if p.VerifyFor("standalone").LiveWhen.Status[0] != 200 {
		t.Error("VerifyFor returned shared pattern state")
	}
	var none Provider
	if none.VerifyFor("x") != nil {
		t.Error("VerifyFor without verify blocks is not nil")
	}
}

func TestPart(t *testing.T) {
	p := loadTemplated(t)
	for pattern, want := range map[string]int{"api-key": 0, "endpoint": 1} {
		if i, ok := p.Part(pattern); !ok || i != want {
			t.Errorf("Part(%s) = %d, %v; want %d", pattern, i, ok, want)
		}
	}
	if _, ok := p.Part("standalone"); ok {
		t.Error("standalone is not a part")
	}
	if _, ok := (Provider{}).Part("x"); ok {
		t.Error("a provider without a credential has no parts")
	}
	if !p.PlaceholderPart("resource") || p.PlaceholderPart("api_key") {
		t.Error("PlaceholderPart: want resource only")
	}
	if (Provider{}).PlaceholderPart("resource") {
		t.Error("PlaceholderPart without a credential")
	}
}

func TestPlaceholdersAndHostPatterns(t *testing.T) {
	p := loadTemplated(t)
	v := p.VerifyFor("api-key")
	if got := v.Placeholders(); !slices.Equal(got, []string{"resource"}) {
		t.Errorf("Placeholders = %v", got)
	}
	if got := v.HostPatterns(); !slices.Equal(got, []string{"*.foo.example.com"}) {
		t.Errorf("HostPatterns = %v", got)
	}
	s := p.VerifyFor("standalone")
	if got := s.Placeholders(); len(got) != 0 {
		t.Errorf("literal Placeholders = %v", got)
	}
	if got := s.HostPatterns(); !slices.Equal(got, []string{"api.foo.example.com"}) {
		t.Errorf("literal HostPatterns = %v", got)
	}
	for url, want := range map[string][]string{
		"https://API.Example.com":          {"api.example.com"},
		"https://u@api.example.com/x?y#z":  {"api.example.com"},
		"https://api.example.com?q=1":      {"api.example.com"},
		"http://api.example.com/":          nil,
		"https:///path":                    nil,
		"https://[::1]:8443/x":             {"[::1]"},
		"https://api.example.com#fragment": {"api.example.com"},
	} {
		if got := (Verify{URL: url}).HostPatterns(); !slices.Equal(got, want) {
			t.Errorf("HostPatterns(%s) = %v, want %v", url, got, want)
		}
	}
}

func TestExpand(t *testing.T) {
	v := loadTemplated(t).VerifyFor("api-key")
	cases := []struct {
		name   string
		values map[string]string
		want   string
		ok     bool
	}{
		{"valid", map[string]string{"resource": "my-res-1"}, "https://my-res-1.foo.example.com/v1/models?api-version=1", true},
		{"missing", map[string]string{"api_key": "x"}, "", false},
		{"nil", nil, "", false},
		{"invalid label", map[string]string{"resource": "Bad_Label"}, "", false},
		{"dot", map[string]string{"resource": "a.evil.example"}, "", false},
		{"empty", map[string]string{"resource": ""}, "", false},
		{"63 chars", map[string]string{"resource": strings.Repeat("a", 63)}, "https://" + strings.Repeat("a", 63) + ".foo.example.com/v1/models?api-version=1", true},
		{"64 chars", map[string]string{"resource": strings.Repeat("a", 64)}, "", false},
	}
	for _, c := range cases {
		got, ok := v.Expand(c.values)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: Expand = %q, %v; want %q, %v", c.name, got, ok, c.want, c.ok)
		}
	}
	lit := Verify{URL: "https://api.example.com/v1"}
	if got, ok := lit.Expand(nil); !ok || got != lit.URL {
		t.Errorf("literal Expand = %q, %v", got, ok)
	}
}

// TestTemplateLabelMatchesSchema keeps TemplateLabel and the schema's
// $defs.template_label.pattern identical.
func TestTemplateLabelMatchesSchema(t *testing.T) {
	data, err := fs.ReadFile(regdata.FS, schemaFile)
	if err != nil {
		t.Fatal(err)
	}
	var sch struct {
		Defs map[string]struct {
			Pattern string `json:"pattern"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(data, &sch); err != nil {
		t.Fatal(err)
	}
	if got := sch.Defs["template_label"].Pattern; got != TemplateLabel.String() {
		t.Errorf("schema template_label = %q, TemplateLabel = %q", got, TemplateLabel.String())
	}
	for _, s := range []string{"a", "my-resource", "0", strings.Repeat("z", 63)} {
		if !ValidLabel(s) {
			t.Errorf("ValidLabel(%q) = false", s)
		}
	}
	for _, s := range []string{"", "Bad_Label", "a.b", "UPPER", strings.Repeat("z", 64), "a b"} {
		if ValidLabel(s) {
			t.Errorf("ValidLabel(%q) = true", s)
		}
	}
}

// TestProviderCloneDeep checks that pattern verify blocks are deep copies.
func TestProviderCloneDeep(t *testing.T) {
	r, _, err := Load(baseFS(t, map[string]string{"providers/foo.yaml": templated}))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := r.Provider("foo")
	p.Patterns[2].Verify.URL = "https://evil.example.com"
	p.Verify.HostSuffixes[0] = "evil.example.com"
	q, _ := r.Provider("foo")
	if q.Patterns[2].Verify.URL == "https://evil.example.com" || q.Verify.HostSuffixes[0] == "evil.example.com" {
		t.Error("Provider returned shared verify state")
	}
	d, _ := r.Detector("foo.standalone")
	d.Pattern.Verify.Method = "POST"
	if e, _ := r.Detector("foo.standalone"); e.Pattern.Verify.Method != "GET" {
		t.Error("Detector returned shared verify state")
	}
}

// TestDetectOnlyAndFix: a detect_only pattern has no verify block although its
// provider has one, and its fix overrides load and are deep copies.
func TestDetectOnlyAndFix(t *testing.T) {
	r, _, err := Load(regdata.FS)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := r.Provider("anthropic")
	for _, name := range []string{"oauth-token", "session-key"} {
		if v := p.VerifyFor(name); v != nil {
			t.Errorf("VerifyFor(%s) = %+v, want nil (detect_only)", name, v)
		}
	}
	if p.VerifyFor("api-key") == nil {
		t.Error("VerifyFor(api-key) is nil")
	}
	for _, pt := range p.Patterns {
		want := pt.Name == "oauth-token" || pt.Name == "session-key"
		if pt.Unpriced != want {
			t.Errorf("%s: unpriced %v, want %v", pt.Name, pt.Unpriced, want)
		}
	}
	o, _ := r.Provider("openai")
	if o.VerifyFor("none-key") == nil {
		t.Error("VerifyFor(none-key) is nil, want the provider block")
	}
	d, ok := r.Detector("anthropic.oauth-token")
	if !ok || d.Pattern.Fix == nil || !slices.Equal(d.Pattern.Fix.EnvVars, []string{"CLAUDE_CODE_OAUTH_TOKEN"}) {
		t.Fatalf("oauth-token fix = %+v", d.Pattern.Fix)
	}
	d.Pattern.Fix.EnvVars[0] = "CHANGED"
	if again, _ := r.Detector("anthropic.oauth-token"); again.Pattern.Fix.EnvVars[0] != "CLAUDE_CODE_OAUTH_TOKEN" {
		t.Error("Detector returned shared fix state")
	}
}
