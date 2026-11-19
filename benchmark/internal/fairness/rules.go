// Package fairness proves the corpus never causes a competitor miss through a
// rule the competitor ships. The scanned corpus is marker-free (corpus.Neutralize),
// so no test-word filter or stopword list is involved. A checked-in rule map
// (fairness/rules.json) lists, per pinned tool version, which competitor rule
// covers which TokenHound detector; every planted key of a mapped detector is
// written to a one-key fixture and must be detected by a mapped rule of that
// tool's pinned image. Detectors where a competitor ships a provider rule that
// does not accept the registry's generated format (length or alphabet) are listed
// as gaps with the reason.
package fairness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/aiagentpro/tokenhound/benchmark/internal/lock"
)

// ErrRules marks a malformed rule map or one for another tool version (exit 2).
var ErrRules = errors.New("bad fairness rule map")

// Rules is fairness/rules.json.
type Rules struct {
	SchemaVersion int                   `json:"schema_version"`
	Note          string                `json:"note,omitempty"`
	Tools         map[string]*ToolRules `json:"tools"`
	ruleProviders map[string]map[string][]string
}

// ToolRules is the rule map of one competitor at one version.
type ToolRules struct {
	Version string `json:"version"`
	// Rules maps a TokenHound detector id to the competitor rules that must detect
	// every generated key of it.
	Rules map[string][]string `json:"rules"`
	// Gaps maps a detector id to provider rules that do not accept the generated
	// format, with the reason.
	Gaps map[string]Gap `json:"gaps"`
	// NoRule lists the detectors the tool has no rule for. Every registry
	// detector is in exactly one of rules, gaps and no_rule.
	NoRule []string `json:"no_rule"`
}

// Gap is a competitor rule that exists for the provider but misses the format.
type Gap struct {
	Rules  []string `json:"rules"`
	Reason string   `json:"reason"`
}

// LoadRules reads and validates a rule map.
func LoadRules(path string) (*Rules, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read %s", ErrRules, path)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var r Rules
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("%w: %s does not parse", ErrRules, path)
	}
	if r.SchemaVersion != 1 {
		return nil, fmt.Errorf("%w: schema_version must be 1", ErrRules)
	}
	r.ruleProviders = map[string]map[string][]string{}
	for _, tool := range lock.Competitors {
		tr, ok := r.Tools[tool]
		if !ok || tr == nil || tr.Version == "" {
			return nil, fmt.Errorf("%w: no rules for %s", ErrRules, tool)
		}
		seen := map[string]string{}
		claim := func(det, list string) error {
			if prev, dup := seen[det]; dup {
				return fmt.Errorf("%w: %s: %s is in both %s and %s", ErrRules, tool, det, prev, list)
			}
			seen[det] = list
			return nil
		}
		for det := range tr.Rules {
			_ = claim(det, "rules")
		}
		for det := range tr.Gaps {
			if err := claim(det, "gaps"); err != nil {
				return nil, err
			}
		}
		for _, det := range tr.NoRule {
			if err := claim(det, "no_rule"); err != nil {
				return nil, err
			}
		}
		rp := map[string][]string{}
		add := func(det string, rules []string) error {
			prov, _, ok := strings.Cut(det, ".")
			if !ok || len(rules) == 0 {
				return fmt.Errorf("%w: %s: entry %q needs a detector id and at least one rule", ErrRules, tool, det)
			}
			for _, rule := range rules {
				if !contains(rp[rule], prov) {
					rp[rule] = append(rp[rule], prov)
					sort.Strings(rp[rule])
				}
			}
			return nil
		}
		for det, rules := range tr.Rules {
			if err := add(det, rules); err != nil {
				return nil, err
			}
		}
		for det, g := range tr.Gaps {
			if g.Reason == "" {
				return nil, fmt.Errorf("%w: %s: gap %s needs a reason", ErrRules, tool, det)
			}
			if err := add(det, g.Rules); err != nil {
				return nil, err
			}
		}
		r.ruleProviders[tool] = rp
	}
	return &r, nil
}

// CheckDetectors requires the map of every tool to name each detector exactly
// once (rules, gaps or no_rule) and no detector outside the registry.
func (r *Rules) CheckDetectors(detectors []string) error {
	known := map[string]bool{}
	for _, d := range detectors {
		known[d] = true
	}
	for _, tool := range lock.Competitors {
		tr := r.Tools[tool]
		listed := map[string]bool{}
		for d := range tr.Rules {
			listed[d] = true
		}
		for d := range tr.Gaps {
			listed[d] = true
		}
		for _, d := range tr.NoRule {
			listed[d] = true
		}
		for _, d := range sortedKeys(listed) {
			if !known[d] {
				return fmt.Errorf("%w: %s: %s names no registry detector", ErrRules, tool, d)
			}
		}
		for _, d := range detectors {
			if !listed[d] {
				return fmt.Errorf("%w: %s: detector %s is in none of rules, gaps and no_rule; rerun bench fairness --discover", ErrRules, tool, d)
			}
		}
	}
	return nil
}

// CheckVersions requires the rule map to be written for the pinned versions.
func (r *Rules) CheckVersions(l *lock.Lock) error {
	for _, tool := range lock.Competitors {
		if got, want := r.Tools[tool].Version, l.Version(tool); got != want {
			return fmt.Errorf("%w: rules for %s are for %s, tools.lock pins %s; rerun bench fairness --discover and update fairness/rules.json",
				ErrRules, tool, got, want)
		}
	}
	return nil
}

// ProviderOf maps a competitor rule to the provider ids it covers ("" for a
// generic rule; providers joined by "," when one rule covers several).
func (r *Rules) ProviderOf(tool, rule string) string {
	if r == nil {
		return ""
	}
	return strings.Join(r.ruleProviders[tool][rule], ",")
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
