package report

import (
	"io"
	"net/url"
	"slices"
	"strings"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// SARIF constants of every log TokenHound writes.
const (
	sarifSchema    = "https://docs.oasis-open.org/sarif/sarif/v2.1.0/errata01/os/schemas/sarif-schema-2.1.0.json"
	sarifVersion   = "2.1.0"
	sarifToolName  = "TokenHound"
	sarifToolURI   = "https://github.com/aiagentpro/tokenhound"
	sarifSrcRoot   = "%SRCROOT%"
	sarifFPKey     = "tokenhound/v1"
	sarifHelpEmpty = "Revoke and rotate this key."
	// inlineAllowReason is the suppression reason of an inline allow comment.
	inlineAllowReason = "inline_allow"
)

// RenderSARIF writes r to w as SARIF 2.1.0: one run per target, one result per
// finding and target, with stable partialFingerprints. It is Render with FormatSARIF.
func RenderSARIF(w io.Writer, r *tokenhound.Report) error {
	return Render(w, FormatSARIF, r)
}

// The SARIF types below fix the field order of the output.

type sarifLog struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool              sarifTool        `json:"tool"`
	AutomationDetails *sarifAutomation `json:"automationDetails,omitempty"`
	Results           []sarifResult    `json:"results"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name           string      `json:"name"`
	Version        string      `json:"version,omitempty"`
	InformationURI string      `json:"informationUri"`
	Rules          []sarifRule `json:"rules"`
}

type sarifAutomation struct {
	ID string `json:"id"`
}

type sarifText struct {
	Text string `json:"text"`
}

type sarifRule struct {
	ID               string     `json:"id"`
	Name             string     `json:"name"`
	ShortDescription *sarifText `json:"shortDescription,omitempty"`
	HelpURI          string     `json:"helpUri,omitempty"`
	Help             *sarifText `json:"help,omitempty"`
}

type sarifResult struct {
	RuleID              string            `json:"ruleId"`
	RuleIndex           int               `json:"ruleIndex"`
	Level               string            `json:"level"`
	Message             sarifText         `json:"message"`
	Locations           []sarifLocation   `json:"locations"`
	PartialFingerprints map[string]string `json:"partialFingerprints"`
	BaselineState       string            `json:"baselineState,omitempty"`
	Suppressions        []sarifSuppress   `json:"suppressions,omitempty"`
	Properties          sarifProps        `json:"properties"`
}

type sarifSuppress struct {
	Kind          string `json:"kind"`
	Justification string `json:"justification,omitempty"`
}

type sarifProps struct {
	FindingID                    string                `json:"finding_id"`
	Status                       tokenhound.Status     `json:"status"`
	Confidence                   tokenhound.Confidence `json:"confidence"`
	DollarsAtRiskPerDay          *tokenhound.USD       `json:"dollars_at_risk_per_day,omitempty"`
	PotentialDollarsAtRiskPerDay *tokenhound.USD       `json:"potential_dollars_at_risk_per_day,omitempty"`
}

type sarifLocation struct {
	PhysicalLocation *sarifPhysical `json:"physicalLocation,omitempty"`
	LogicalLocations []sarifLogical `json:"logicalLocations,omitempty"`
	Properties       *sarifLocProps `json:"properties,omitempty"`
}

type sarifPhysical struct {
	ArtifactLocation sarifArtifact `json:"artifactLocation"`
	Region           *sarifRegion  `json:"region,omitempty"`
}

type sarifArtifact struct {
	URI       string `json:"uri"`
	URIBaseID string `json:"uriBaseId"`
}

type sarifRegion struct {
	StartLine   int `json:"startLine"`
	StartColumn int `json:"startColumn,omitempty"`
}

type sarifLogical struct {
	Name               string `json:"name"`
	FullyQualifiedName string `json:"fullyQualifiedName,omitempty"`
	Kind               string `json:"kind"`
}

type sarifLocProps struct {
	Commit string `json:"commit,omitempty"`
	Cell   int    `json:"cell,omitempty"`
}

// renderSARIF builds and encodes the SARIF log of r through the JSON pipeline.
func renderSARIF(r *tokenhound.Report) ([]byte, error) {
	return encodeJSON(buildSARIF(r))
}

// sarifTarget is one run being built: its target and the results located in it.
type sarifTarget struct {
	target  tokenhound.Target
	results []sarifResult
}

func targetKey(t tokenhound.Target) string { return string(t.Kind) + "\x00" + t.ID }

// buildSARIF is a pure function of r: runs follow Report.Targets, then targets only
// locations name, in first-seen order; results follow Report.Findings.
func buildSARIF(r *tokenhound.Report) sarifLog {
	var (
		order []*sarifTarget
		byKey = map[string]*sarifTarget{}
	)
	add := func(t tokenhound.Target) *sarifTarget {
		k := targetKey(t)
		if st, ok := byKey[k]; ok {
			return st
		}
		st := &sarifTarget{target: t}
		byKey[k] = st
		order = append(order, st)
		return st
	}
	for _, t := range r.Targets {
		add(t)
	}
	for _, f := range r.Findings {
		for _, l := range f.Locations {
			add(l.Target)
		}
	}
	baseline := slices.ContainsFunc(r.Findings, func(f tokenhound.Finding) bool { return f.NewVsBaseline != nil })
	for _, f := range r.Findings {
		for _, st := range order {
			var locs []sarifLocation
			for _, l := range f.Locations {
				if targetKey(l.Target) == targetKey(st.target) {
					locs = append(locs, sarifLoc(l, r.Meta.PathPrefix))
				}
			}
			if len(locs) > 0 {
				st.results = append(st.results, sarifResultOf(r, f, locs, baseline))
			}
		}
	}
	log := sarifLog{Schema: sarifSchema, Version: sarifVersion}
	if len(order) == 0 {
		log.Runs = []sarifRun{newRun(r, nil, nil)}
		return log
	}
	for _, st := range order {
		auto := &sarifAutomation{ID: "tokenhound/" + string(st.target.Kind) + "/" + st.target.ID + "/"}
		log.Runs = append(log.Runs, newRun(r, auto, st.results))
	}
	return log
}

// newRun builds one run with the rules its results use, sorted by id, and sets
// every result's ruleIndex.
func newRun(r *tokenhound.Report, auto *sarifAutomation, results []sarifResult) sarifRun {
	var ids []string
	for _, res := range results {
		if !slices.Contains(ids, res.RuleID) {
			ids = append(ids, res.RuleID)
		}
	}
	slices.Sort(ids)
	rules := make([]sarifRule, 0, len(ids))
	for _, id := range ids {
		rules = append(rules, sarifRuleOf(r, id))
	}
	out := make([]sarifResult, len(results))
	for i, res := range results {
		res.RuleIndex = slices.Index(ids, res.RuleID)
		out[i] = res
	}
	return sarifRun{
		Tool: sarifTool{Driver: sarifDriver{
			Name: sarifToolName, Version: r.Meta.ToolVersion, InformationURI: sarifToolURI, Rules: rules,
		}},
		AutomationDetails: auto,
		Results:           out,
	}
}

// sarifRuleOf builds the rule of a detector from Report.Detectors and
// Report.Providers only.
func sarifRuleOf(r *tokenhound.Report, id string) sarifRule {
	d, ok := r.Detectors[id]
	if !ok {
		return sarifRule{ID: id, Name: id}
	}
	name := d.Name
	if name == "" {
		name = id
	}
	rule := sarifRule{
		ID: id, Name: name,
		ShortDescription: &sarifText{Text: providerName(r, d.Provider) + " key (" + ascii(name) + ")"},
	}
	p := r.Providers[d.Provider]
	var help []string
	if revoke := r.RevokeURLOf(id); revoke != "" {
		help = append(help, "Revoke: "+revoke)
	}
	if p.RotateDoc != "" {
		help = append(help, "Rotate: "+p.RotateDoc)
		if httpURL(p.RotateDoc) {
			rule.HelpURI = p.RotateDoc
		}
	}
	if len(help) == 0 {
		help = []string{sarifHelpEmpty}
	}
	rule.Help = &sarifText{Text: strings.Join(help, "\n")}
	return rule
}

// httpURL reports whether s is an absolute http or https URL with a host.
func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// sarifResultOf builds the result of f in one run, with that run's locations.
func sarifResultOf(r *tokenhound.Report, f tokenhound.Finding, locs []sarifLocation, baseline bool) sarifResult {
	res := sarifResult{
		RuleID:              f.Detector,
		Level:               sarifLevel(f),
		Message:             sarifText{Text: annotationTitle(r, f) + ": " + f.Redacted},
		Locations:           locs,
		PartialFingerprints: map[string]string{sarifFPKey: f.ID},
		Properties: sarifProps{
			FindingID: f.ID, Status: f.Status, Confidence: f.Confidence,
			DollarsAtRiskPerDay: f.DollarsAtRiskPerDay, PotentialDollarsAtRiskPerDay: f.PotentialDollarsAtRiskPerDay,
		},
	}
	if baseline {
		res.BaselineState = "new"
		if f.NewVsBaseline != nil && !*f.NewVsBaseline {
			res.BaselineState = "unchanged"
		}
	}
	if f.Suppressed {
		kind := "external"
		if f.SuppressionReason == inlineAllowReason {
			kind = "inSource"
		}
		res.Suppressions = []sarifSuppress{{Kind: kind, Justification: f.SuppressionReason}}
	}
	return res
}

// sarifLevel is error for live keys, warning for high-confidence unverified keys and
// note for everything else.
func sarifLevel(f tokenhound.Finding) string {
	switch f.Status.Class() {
	case tokenhound.ClassLive:
		return "error"
	case tokenhound.ClassUnverified:
		if f.Confidence == tokenhound.ConfidenceHigh {
			return "warning"
		}
	}
	return "note"
}

// annotationTitle is the one-line title of a finding shared by the annotation
// reporters: "Live OpenAI key ($2,880/day at risk)", "Unverified OpenAI key
// (potential $95/day)", "Unverified OpenAI key" or "Dead OpenAI key". It is ASCII.
func annotationTitle(r *tokenhound.Report, f tokenhound.Finding) string {
	p := providerName(r, f.Provider)
	switch f.Status.Class() {
	case tokenhound.ClassLive:
		return "Live " + p + " key (" + usd(cents(f.DollarsAtRiskPerDay)) + "/day at risk)"
	case tokenhound.ClassUnverified:
		if f.PotentialDollarsAtRiskPerDay != nil {
			return "Unverified " + p + " key (potential " + usd(cents(f.PotentialDollarsAtRiskPerDay)) + "/day)"
		}
		return "Unverified " + p + " key"
	case tokenhound.ClassDead:
		return "Dead " + p + " key"
	}
	return p + " key"
}

// sarifLoc maps a Location: file-like kinds to a %SRCROOT%-relative artifact
// location (file and notebook paths joined to prefix, Meta.PathPrefix), line-less
// kinds to a logical location.
func sarifLoc(l tokenhound.Location, prefix string) sarifLocation {
	switch l.Kind {
	case tokenhound.LocationFile, tokenhound.LocationStaged, tokenhound.LocationCommit,
		tokenhound.LocationArchive, tokenhound.LocationNotebook:
		p := l.Path
		if l.Kind == tokenhound.LocationFile || l.Kind == tokenhound.LocationNotebook {
			// The fs source's paths are relative to the scan root; staged and commit
			// paths are already repository paths.
			p = joinPrefix(prefix, p)
		}
		phys := &sarifPhysical{ArtifactLocation: sarifArtifact{URI: uriPath(p), URIBaseID: sarifSrcRoot}}
		if l.Line > 0 {
			phys.Region = &sarifRegion{StartLine: l.Line}
			if l.Column > 0 {
				phys.Region.StartColumn = l.Column
			}
		}
		out := sarifLocation{PhysicalLocation: phys}
		if l.Kind == tokenhound.LocationCommit && l.Commit != "" {
			out.Properties = &sarifLocProps{Commit: l.Commit}
		}
		if l.Kind == tokenhound.LocationNotebook && l.Cell > 0 {
			out.Properties = &sarifLocProps{Cell: l.Cell}
		}
		return out
	case tokenhound.LocationSurface:
		name, fqn := l.Path, l.Path
		if l.Field != "" {
			name, fqn = l.Field, l.Path+"#"+l.Field
		}
		return sarifLocation{LogicalLocations: []sarifLogical{{Name: name, FullyQualifiedName: fqn, Kind: "member"}}}
	case tokenhound.LocationImage:
		name, fqn := l.Path, l.Path
		if l.Layer != "" {
			name, fqn = l.Layer, l.Path+"@"+l.Layer
		}
		return sarifLocation{LogicalLocations: []sarifLogical{{Name: name, FullyQualifiedName: fqn, Kind: "resource"}}}
	case tokenhound.LocationStdin:
		name := l.Path
		if name == "" || name == "-" {
			name = "stdin"
		}
		return sarifLocation{LogicalLocations: []sarifLogical{{Name: name, Kind: "resource"}}}
	}
	return sarifLocation{LogicalLocations: []sarifLogical{{Name: l.Path, Kind: "resource"}}}
}

// uriPath percent-encodes every byte of a forward-slash path outside the RFC 3986
// unreserved set, keeping "/", so the result is a valid relative URI reference.
func uriPath(p string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(p))
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '-', c == '.', c == '_', c == '~', c == '/':
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}
