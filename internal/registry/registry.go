package registry

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"

	regdata "github.com/aiagentpro/tokenhound/registry"
)

// SchemaVersion is the registry schema version this binary reads.
const SchemaVersion = 1

// Snapshot describes the loaded registry snapshot (registry/snapshot.yaml).
type Snapshot struct {
	// Version stamps the registry data, for example "2026.11.13".
	Version string `json:"snapshot_version"`
	// SchemaVersion is the registry schema the snapshot targets.
	SchemaVersion int `json:"schema_version"`
	// MinBinaryVersion is the oldest TokenHound release that can read the snapshot.
	// Exposed only; enforced by registry refresh.
	MinBinaryVersion string `json:"min_binary_version"`
	// Links are project links shown to users, for example in fix plans.
	Links SnapshotLinks `json:"links"`
}

// SnapshotLinks are the project links of a snapshot. They are registry data, so a
// maintainer can change them without a release.
type SnapshotLinks struct {
	// ScopeKeeper is the https URL of ScopeKeeper, the last step of every fix plan.
	ScopeKeeper string `json:"scopekeeper"`
}

// Provider is one provider registry entry. Values returned by a Registry are deep
// copies: changing them never changes the Registry.
type Provider struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Aliases    []string `json:"aliases,omitempty"`
	Deprecated bool     `json:"deprecated,omitempty"`
	DocsURL    string   `json:"docs_url"`
	RevokeURL  string   `json:"revoke_url"`
	RotateDoc  string   `json:"rotate_doc"`
	UsageURL   string   `json:"usage_url"`
	// EnvVars are the conventional environment variable names of the key, one per
	// credential part in part order for a multi-part credential; empty when the
	// provider has no convention.
	EnvVars    []string    `json:"env_vars,omitempty"`
	Credential *Credential `json:"credential,omitempty"`
	// Patterns keep the order of the YAML file.
	Patterns []Pattern `json:"patterns"`
	Verify   *Verify   `json:"verify,omitempty"`
	// Source is the file the provider was loaded from, for example
	// "registry/providers/openai.yaml".
	Source string `json:"-"`
}

// Credential declares a multi-part credential. Without it a key is a single part.
type Credential struct {
	Parts   []CredentialPart `json:"parts"`
	Pairing string           `json:"pairing,omitempty"`
}

// CredentialPart names one part of a credential and the pattern that finds it.
type CredentialPart struct {
	Name    string `json:"name"`
	Pattern string `json:"pattern"`
}

// Pattern is one key shape of a provider.
type Pattern struct {
	Name       string   `json:"name"`
	Regex      string   `json:"regex"`
	Confidence string   `json:"confidence"`
	Prefix     string   `json:"prefix,omitempty"`
	Keywords   []string `json:"keywords,omitempty"`
	// RequiresKeywords drops a match that has no keyword context (a keyword on the
	// match line or an adjacent line). For prefix-less formats.
	RequiresKeywords bool        `json:"requires_keywords,omitempty"`
	Entropy          *Entropy    `json:"entropy,omitempty"`
	SecretGroup      int         `json:"secret_group,omitempty"`
	TestMarker       *TestMarker `json:"test_marker,omitempty"`
	NegativeExamples []string    `json:"negative_examples,omitempty"`
	Deprecated       bool        `json:"deprecated,omitempty"`
	// Verify, when set, replaces the provider verify block for this pattern.
	Verify *Verify `json:"verify,omitempty"`
	// DetectOnly means keys of this pattern are never verified, even when the
	// provider has a verify block.
	DetectOnly bool `json:"detect_only,omitempty"`
	// Fix, when set, overrides fix plan steps for keys of this pattern.
	Fix *PatternFix `json:"fix,omitempty"`
	// Unpriced means keys of this pattern have no metered API spend (a browser
	// session, a subscription token): they are never priced from the spend file.
	Unpriced bool `json:"unpriced,omitempty"`
}

// PatternFix overrides fix plan steps for one pattern. Empty fields keep the
// provider's values.
type PatternFix struct {
	RevokeURL   string   `json:"revoke_url,omitempty"`
	RevokeNote  string   `json:"revoke_note,omitempty"`
	ReplaceNote string   `json:"replace_note,omitempty"`
	UsageURL    string   `json:"usage_url,omitempty"`
	EnvVars     []string `json:"env_vars,omitempty"`
}

// Entropy is the minimum Shannon entropy, in bits per character, of a match.
type Entropy struct {
	Min float64 `json:"min"`
}

// TestMarker tells the test key generator where to put the TOKENHOUNDTEST marker.
type TestMarker struct {
	// Position is "start" or "end" (default "end").
	Position string `json:"position,omitempty"`
	// Encoding is "plain" or "hex" (default "plain").
	Encoding string `json:"encoding,omitempty"`
}

// Verify is the read-only request that tells a live key from a dead one.
type Verify struct {
	Method string `json:"method"`
	// URL is a literal https URL or a template whose first host label is one
	// placeholder naming a credential part, for example
	// "https://<resource>.openai.azure.com/openai/models".
	URL string `json:"url"`
	// HostSuffixes are the host suffixes a templated URL may resolve to.
	HostSuffixes []string          `json:"host_suffixes,omitempty"`
	Auth         Auth              `json:"auth"`
	Headers      map[string]string `json:"headers,omitempty"`
	LiveWhen     Matcher           `json:"live_when"`
	DeadWhen     Matcher           `json:"dead_when"`
	Extract      *Extract          `json:"extract,omitempty"`
	Rate         *Rate             `json:"rate,omitempty"`
	ReadOnly     bool              `json:"read_only,omitempty"`
	ReadOnlyNote string            `json:"read_only_note,omitempty"`
}

// Auth says how the key is attached to the verify request.
type Auth struct {
	Scheme string `json:"scheme"`
	// Name is the header or query parameter name for the header and query schemes.
	Name string `json:"name,omitempty"`
}

// Matcher classifies a verify response.
type Matcher struct {
	Status []int `json:"status"`
}

// Extract lists where evidence is read from a live response.
type Extract struct {
	Tier    *Extractor `json:"tier,omitempty"`
	Org     *Extractor `json:"org,omitempty"`
	Project *Extractor `json:"project,omitempty"`
	Scopes  *Extractor `json:"scopes,omitempty"`
	Limits  *Extractor `json:"limits,omitempty"`
}

// Extractor reads one value from a JSON path or a response header.
type Extractor struct {
	JSONPath string `json:"json_path,omitempty"`
	Header   string `json:"header,omitempty"`
}

// Rate is a per-provider verify rate limit.
type Rate struct {
	PerSecond float64 `json:"per_second,omitempty"`
	Burst     int     `json:"burst,omitempty"`
}

// Detector is one pattern of one provider, identified as "<provider>.<pattern>".
type Detector struct {
	ID       string  `json:"id"`
	Provider string  `json:"provider"`
	Pattern  Pattern `json:"pattern"`
	re       *regexp.Regexp
}

// MatchString reports whether s contains a match of the detector's regex.
func (d Detector) MatchString(s string) bool {
	return d.re != nil && d.re.MatchString(s)
}

// FindAllSubmatchIndex returns the match and submatch offsets of up to n matches in
// b (all matches when n < 0), as regexp.Regexp.FindAllSubmatchIndex does.
func (d Detector) FindAllSubmatchIndex(b []byte, n int) [][]int {
	if d.re == nil {
		return nil
	}
	return d.re.FindAllSubmatchIndex(b, n)
}

// Registry is a loaded, validated registry snapshot. It is immutable and safe for
// concurrent use; every lookup returns a copy.
type Registry struct {
	snapshot    Snapshot
	providers   []Provider        // sorted by id
	byID        map[string]int    // provider id and aliases -> index in providers
	detectors   []Detector        // sorted by id
	detByID     map[string]int    // detector id -> index in detectors
	aliasOf     map[string]string // alias -> provider id
	spend       []Spend           // sorted by provider id
	spendByID   map[string]int
	surfaces    []Surface // sorted by id
	surfaceByID map[string]int
}

// Snapshot returns the snapshot stamp.
func (r *Registry) Snapshot() Snapshot { return r.snapshot }

// Providers returns every provider, sorted by id.
func (r *Registry) Providers() []Provider {
	out := make([]Provider, len(r.providers))
	for i, p := range r.providers {
		out[i] = p.clone()
	}
	return out
}

// Provider returns the provider with the given id or alias.
func (r *Registry) Provider(id string) (Provider, bool) {
	i, ok := r.byID[id]
	if !ok {
		return Provider{}, false
	}
	return r.providers[i].clone(), true
}

// Detectors returns every detector, sorted by id.
func (r *Registry) Detectors() []Detector {
	out := make([]Detector, len(r.detectors))
	for i, d := range r.detectors {
		out[i] = d.clone()
	}
	return out
}

// Detector returns the detector "<provider>.<pattern>". A provider alias also
// resolves: "<alias>.<pattern>" returns the current detector.
func (r *Registry) Detector(id string) (Detector, bool) {
	if i, ok := r.detByID[id]; ok {
		return r.detectors[i].clone(), true
	}
	for alias, pid := range r.aliasOf {
		if rest, ok := strings.CutPrefix(id, alias+"."); ok && rest != "" {
			if i, ok := r.detByID[pid+"."+rest]; ok {
				return r.detectors[i].clone(), true
			}
		}
	}
	return Detector{}, false
}

var (
	defaultOnce     sync.Once
	defaultReg      *Registry
	defaultWarnings []Warning
	defaultErr      error
)

// Default returns the registry embedded in the binary. It is loaded and validated
// once; later calls return the same Registry and a copy of the warnings.
func Default() (*Registry, []Warning, error) {
	defaultOnce.Do(func() {
		defaultReg, defaultWarnings, defaultErr = Load(regdata.FS)
	})
	return defaultReg, slices.Clone(defaultWarnings), defaultErr
}

func (p Provider) clone() Provider {
	c := p
	c.Aliases = slices.Clone(p.Aliases)
	c.EnvVars = slices.Clone(p.EnvVars)
	if p.Credential != nil {
		cr := *p.Credential
		cr.Parts = slices.Clone(p.Credential.Parts)
		c.Credential = &cr
	}
	c.Patterns = make([]Pattern, len(p.Patterns))
	for i, pt := range p.Patterns {
		c.Patterns[i] = pt.clone()
	}
	if p.Verify != nil {
		v := p.Verify.clone()
		c.Verify = &v
	}
	return c
}

func (p Pattern) clone() Pattern {
	c := p
	c.Keywords = slices.Clone(p.Keywords)
	c.NegativeExamples = slices.Clone(p.NegativeExamples)
	if p.Entropy != nil {
		e := *p.Entropy
		c.Entropy = &e
	}
	if p.TestMarker != nil {
		m := *p.TestMarker
		c.TestMarker = &m
	}
	if p.Verify != nil {
		v := p.Verify.clone()
		c.Verify = &v
	}
	if p.Fix != nil {
		f := *p.Fix
		f.EnvVars = slices.Clone(p.Fix.EnvVars)
		c.Fix = &f
	}
	return c
}

func (v Verify) clone() Verify {
	c := v
	c.HostSuffixes = slices.Clone(v.HostSuffixes)
	c.Headers = maps.Clone(v.Headers)
	c.LiveWhen.Status = slices.Clone(v.LiveWhen.Status)
	c.DeadWhen.Status = slices.Clone(v.DeadWhen.Status)
	if v.Extract != nil {
		e := *v.Extract
		for _, f := range []**Extractor{&e.Tier, &e.Org, &e.Project, &e.Scopes, &e.Limits} {
			if *f != nil {
				x := **f
				*f = &x
			}
		}
		c.Extract = &e
	}
	if v.Rate != nil {
		r := *v.Rate
		c.Rate = &r
	}
	return c
}

func (d Detector) clone() Detector {
	c := d
	c.Pattern = d.Pattern.clone()
	return c
}
