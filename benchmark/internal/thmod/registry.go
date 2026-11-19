package thmod

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"
)

// Registry is the part of TokenHound's provider and surface registries the
// benchmark needs: provider ids, env var names, credential parts, pattern regexes
// and which detectors have a verify block.
type Registry struct {
	Providers []Provider // sorted by id
	Surfaces  []string   // surface ids, sorted
}

// Provider is one registry provider.
type Provider struct {
	ID       string
	EnvVars  []string
	Parts    []Part // credential parts in order, primary first; nil for single keys
	Patterns []Pattern
	Verify   *Verify // provider-level verify block
}

// Part is one credential part.
type Part struct {
	Name    string
	Pattern string
}

// Pattern is one detector pattern.
type Pattern struct {
	Name             string
	Regex            *regexp.Regexp
	RequiresKeywords bool
	Verify           *Verify // pattern-level verify block
}

// Verify is the subset of a verify block the benchmark uses.
type Verify struct {
	Extract []string // evidence fields the provider extracts (tier, org, ...)
}

// Detector is one provider pattern a case can be planted for.
type Detector struct {
	ID       string // provider.pattern
	Provider *Provider
	Pattern  *Pattern
}

type rawProvider struct {
	ID         string   `yaml:"id"`
	EnvVars    []string `yaml:"env_vars"`
	Credential *struct {
		Parts []struct {
			Name    string `yaml:"name"`
			Pattern string `yaml:"pattern"`
		} `yaml:"parts"`
	} `yaml:"credential"`
	Patterns []struct {
		Name             string     `yaml:"name"`
		Regex            string     `yaml:"regex"`
		RequiresKeywords bool       `yaml:"requires_keywords"`
		Verify           *rawVerify `yaml:"verify"`
	} `yaml:"patterns"`
	Verify *rawVerify `yaml:"verify"`
}

type rawVerify struct {
	Extract map[string]any `yaml:"extract"`
}

func (v *rawVerify) convert() *Verify {
	if v == nil {
		return nil
	}
	out := &Verify{}
	for k := range v.Extract {
		out.Extract = append(out.Extract, k)
	}
	sort.Strings(out.Extract)
	return out
}

// LoadRegistry reads registry/providers and registry/surfaces under the module dir.
func LoadRegistry(moduleDir string) (*Registry, error) {
	reg := &Registry{}
	provFiles, err := yamlFiles(filepath.Join(moduleDir, "registry", "providers"))
	if err != nil {
		return nil, err
	}
	for _, f := range provFiles {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", filepath.Base(f), err)
		}
		var rp rawProvider
		if err := yaml.Unmarshal(data, &rp); err != nil {
			return nil, fmt.Errorf("parse provider %s", filepath.Base(f))
		}
		p := Provider{ID: rp.ID, EnvVars: rp.EnvVars, Verify: rp.Verify.convert()}
		if rp.Credential != nil {
			for _, cp := range rp.Credential.Parts {
				p.Parts = append(p.Parts, Part{Name: cp.Name, Pattern: cp.Pattern})
			}
		}
		for _, rpat := range rp.Patterns {
			re, err := regexp.Compile(rpat.Regex)
			if err != nil {
				return nil, fmt.Errorf("provider %s pattern %s: regex does not compile", rp.ID, rpat.Name)
			}
			p.Patterns = append(p.Patterns, Pattern{Name: rpat.Name, Regex: re, RequiresKeywords: rpat.RequiresKeywords, Verify: rpat.Verify.convert()})
		}
		reg.Providers = append(reg.Providers, p)
	}
	sort.Slice(reg.Providers, func(i, j int) bool { return reg.Providers[i].ID < reg.Providers[j].ID })
	surfFiles, err := yamlFiles(filepath.Join(moduleDir, "registry", "surfaces"))
	if err != nil {
		return nil, err
	}
	for _, f := range surfFiles {
		reg.Surfaces = append(reg.Surfaces, strings.TrimSuffix(filepath.Base(f), ".yaml"))
	}
	sort.Strings(reg.Surfaces)
	if len(reg.Providers) == 0 || len(reg.Surfaces) == 0 {
		return nil, fmt.Errorf("registry under %s is empty", moduleDir)
	}
	return reg, nil
}

func yamlFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read registry dir %s: %w", filepath.Base(dir), err)
	}
	var out []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || strings.HasPrefix(n, "_") || !strings.HasSuffix(n, ".yaml") {
			continue
		}
		out = append(out, filepath.Join(dir, n))
	}
	sort.Strings(out)
	return out, nil
}

// Provider returns the provider with id.
func (r *Registry) Provider(id string) (*Provider, bool) {
	for i := range r.Providers {
		if r.Providers[i].ID == id {
			return &r.Providers[i], true
		}
	}
	return nil, false
}

// Pattern returns the provider's pattern with name.
func (p *Provider) Pattern(name string) (*Pattern, bool) {
	for i := range p.Patterns {
		if p.Patterns[i].Name == name {
			return &p.Patterns[i], true
		}
	}
	return nil, false
}

// isSecondaryPart reports whether pattern name is a non-primary credential part.
func (p *Provider) isSecondaryPart(name string) bool {
	for i, part := range p.Parts {
		if i > 0 && part.Pattern == name {
			return true
		}
	}
	return false
}

// PrimaryDetectors returns the detectors a case can be planted for: every pattern
// except non-primary credential parts, in file order.
func (p *Provider) PrimaryDetectors() []Detector {
	var out []Detector
	for i := range p.Patterns {
		pat := &p.Patterns[i]
		if p.isSecondaryPart(pat.Name) {
			continue
		}
		out = append(out, Detector{ID: p.ID + "." + pat.Name, Provider: p, Pattern: pat})
	}
	return out
}

// IsPaired reports whether d is the primary part of a multi-part credential.
func (d Detector) IsPaired() bool {
	return len(d.Provider.Parts) > 1 && d.Provider.Parts[0].Pattern == d.Pattern.Name
}

// NeedsContext reports whether d is only detected with keyword context or as a pair,
// so it is planted only in slots that name an env var.
func (d Detector) NeedsContext() bool {
	if d.IsPaired() || d.Pattern.RequiresKeywords {
		return true
	}
	return false
}

// VerifyBlock returns the verify block that answers d, or nil: the pattern's own
// block, else the provider's (which answers primary detectors only).
func (d Detector) VerifyBlock() *Verify {
	if d.Pattern.Verify != nil {
		return d.Pattern.Verify
	}
	return d.Provider.Verify
}

// EnvOverrides names env vars for detectors whose provider lists none, or whose
// key is not the provider's first env var. Checked in so templates read naturally.
var EnvOverrides = map[string]string{
	"aws.bedrock-api-key":   "AWS_BEARER_TOKEN_BEDROCK",
	"google-vertex.api-key": "VERTEX_API_KEY",
	"openai.admin-key":      "OPENAI_ADMIN_KEY",
	"anthropic.admin-key":   "ANTHROPIC_ADMIN_KEY",
	"huggingface.org-token": "HF_ORG_TOKEN",
}

// PartCount is how many credential parts a case of d plants: every part of a
// paired credential, else one.
func (d Detector) PartCount() int {
	if d.IsPaired() {
		return len(d.Provider.Parts)
	}
	return 1
}

// EnvNames returns one env var name per credential part (PartCount), primary
// first.
func (d Detector) EnvNames() []string {
	if v, ok := EnvOverrides[d.ID]; ok && !d.IsPaired() {
		return []string{v}
	}
	if d.IsPaired() {
		names := make([]string, len(d.Provider.Parts))
		for i := range d.Provider.Parts {
			if i < len(d.Provider.EnvVars) {
				names[i] = d.Provider.EnvVars[i]
			} else {
				names[i] = strings.ToUpper(strings.ReplaceAll(d.Provider.ID+"_"+d.Provider.Parts[i].Name, "-", "_"))
			}
		}
		return names
	}
	if len(d.Provider.EnvVars) > 0 {
		return []string{d.Provider.EnvVars[0]}
	}
	return []string{strings.ToUpper(strings.ReplaceAll(d.Provider.ID, "-", "_")) + "_API_KEY"}
}
