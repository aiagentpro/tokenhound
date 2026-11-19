// Package normalize maps every tool's raw output to records of
// {tool, target, path, line, commit, provider}. Parsers decode into structs that
// have no field for any secret value (gitleaks Secret and Match, TruffleHog Raw,
// RawV2, Redacted and SecretParts, TokenHound redacted), so a normalized record can
// never carry one.
package normalize

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/aiagentpro/agent-leak-benchmark/internal/lock"
	"github.com/aiagentpro/agent-leak-benchmark/internal/truth"
)

// Record is one normalized finding location.
type Record struct {
	Tool   string `json:"tool"`
	Target string `json:"target"`
	Path   string `json:"path"`
	Line   int    `json:"line"`
	// EndLine is set when a finding spans lines (a gitleaks multi-line rule); it
	// matches a planted key on any line of the span.
	EndLine  int    `json:"end_line,omitempty"`
	Commit   string `json:"commit"`
	Provider string `json:"provider"`
	Rule     string `json:"rule"`
	// Variant is set for a run with a non-default config ("tuned").
	Variant string `json:"variant,omitempty"`
	// Unmapped marks a TokenHound notebook location whose cell and line do not
	// map to a raw line of the notebook; the scorer counts it apart.
	Unmapped bool `json:"unmapped,omitempty"`
	// TokenHound only.
	Status   string `json:"status,omitempty"`
	Verified bool   `json:"verified,omitempty"`
}

// ContainerRoot is where the build directory is mounted inside every tool container.
const ContainerRoot = "/work"

// ProviderOf maps a competitor rule id to a registry provider id ("" for none).
type ProviderOf func(tool, rule string) string

// Raw output file names under build/results/<tool>/.
func RawFile(tool, target string) string { return target + ".json" }

// NormalizedFile is the normalized output of a tool for a target.
func NormalizedFile(target string) string { return "normalized." + target + ".jsonl" }

// All normalizes every raw output under buildDir/results and returns the record count.
func All(buildDir string, providerOf ProviderOf) (int, error) {
	total := 0
	for _, id := range lock.Runs {
		dir := filepath.Join(buildDir, "results", id.Dir())
		for _, target := range []string{truth.TargetTree, truth.TargetRepo} {
			recs, err := Run(buildDir, id, target, providerOf)
			if err != nil {
				return total, err
			}
			if err := Write(filepath.Join(dir, NormalizedFile(target)), recs); err != nil {
				return total, err
			}
			total += len(recs)
		}
	}
	return total, nil
}

// Tool normalizes one tool's default-config raw output for one target.
func Tool(buildDir, tool, target string, providerOf ProviderOf) ([]Record, error) {
	return Run(buildDir, lock.RunID{Tool: tool, Variant: lock.Default}, target, providerOf)
}

// Run normalizes the raw output of one tool run (tool and config variant) for
// one target, read from build/results/<run dir>.
func Run(buildDir string, id lock.RunID, target string, providerOf ProviderOf) ([]Record, error) {
	tool := id.Tool
	dir := filepath.Join(buildDir, "results", id.Dir())
	raw, err := os.ReadFile(filepath.Join(dir, RawFile(tool, target)))
	if err != nil {
		return nil, fmt.Errorf("%s: no raw output for %s; run bench run first", id.Dir(), target)
	}
	corpusTarget := filepath.Join(buildDir, "corpus", target)
	root := ContainerRoot + "/corpus/" + target
	var recs []Record
	switch tool {
	case lock.TokenHound:
		recs, err = TokenHound(raw, target, root, corpusTarget)
	case lock.Gitleaks:
		recs, err = Gitleaks(raw, target, root, providerOf)
	case lock.TruffleHog:
		recs, err = TruffleHog(raw, target, root, providerOf)
	default:
		return nil, fmt.Errorf("unknown tool %s", tool)
	}
	if err != nil {
		return nil, fmt.Errorf("%s %s output: %w", id.Dir(), target, err)
	}
	if id.Variant != lock.Default {
		for i := range recs {
			recs[i].Variant = id.Variant
		}
	}
	return Dedupe(recs), nil
}

// Dedupe sorts records and drops exact repeats.
func Dedupe(recs []Record) []Record {
	sort.SliceStable(recs, func(i, j int) bool { return less(recs[i], recs[j]) })
	out := recs[:0]
	seen := map[Record]bool{}
	for _, r := range recs {
		if seen[r] {
			continue
		}
		seen[r] = true
		out = append(out, r)
	}
	return out
}

func less(a, b Record) bool {
	if a.Path != b.Path {
		return a.Path < b.Path
	}
	if a.Line != b.Line {
		return a.Line < b.Line
	}
	if a.Commit != b.Commit {
		return a.Commit < b.Commit
	}
	if a.Rule != b.Rule {
		return a.Rule < b.Rule
	}
	return a.Status < b.Status
}

// Write writes records as JSON lines.
func Write(file string, recs []Record) error {
	var b bytes.Buffer
	for _, r := range recs {
		j, err := json.Marshal(r)
		if err != nil {
			return err
		}
		b.Write(j)
		b.WriteByte('\n')
	}
	return os.WriteFile(file, b.Bytes(), 0o644)
}

// Read reads a normalized file.
func Read(file string) ([]Record, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf("no normalized results %s; run bench normalize first", filepath.ToSlash(file))
	}
	defer func() { _ = f.Close() }()
	var out []Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var r Record
		dec := json.NewDecoder(bytes.NewReader(sc.Bytes()))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&r); err != nil {
			return nil, fmt.Errorf("%s does not parse", filepath.ToSlash(file))
		}
		out = append(out, r)
	}
	return out, sc.Err()
}

// relPath makes a tool's path relative to the scan root (its container path).
func relPath(p, root string) string {
	p = filepath.ToSlash(p)
	p = strings.TrimPrefix(p, "file://")
	p = strings.TrimPrefix(p, root+"/")
	p = strings.TrimPrefix(p, "./")
	return path.Clean(p)
}

// TokenHound parses a TokenHound JSON report. In the repo target only history
// (commit) locations count: the working tree is measured by the tree target, and
// the other tools report history only.
func TokenHound(raw []byte, target, root, corpusTarget string) ([]Record, error) {
	var rep struct {
		Findings []struct {
			Provider  string `json:"provider"`
			Detector  string `json:"detector"`
			Status    string `json:"status"`
			Verified  bool   `json:"verified"`
			Locations []struct {
				Kind   string `json:"kind"`
				Path   string `json:"path"`
				Line   int    `json:"line"`
				Commit string `json:"commit"`
				Cell   int    `json:"cell"`
			} `json:"locations"`
		} `json:"findings"`
	}
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, fmt.Errorf("not a TokenHound JSON report")
	}
	nb := map[string][]byte{}
	var out []Record
	for _, f := range rep.Findings {
		for _, l := range f.Locations {
			if target == truth.TargetRepo && l.Kind != "commit" {
				continue
			}
			r := Record{Tool: lock.TokenHound, Target: target, Path: relPath(l.Path, root), Line: l.Line,
				Commit: l.Commit, Provider: f.Provider, Rule: f.Detector, Status: f.Status, Verified: f.Verified}
			if l.Kind == "notebook" && l.Cell > 0 {
				data, ok := nb[r.Path]
				if !ok {
					var err error
					data, err = os.ReadFile(filepath.Join(corpusTarget, filepath.FromSlash(r.Path)))
					if err != nil {
						return nil, fmt.Errorf("cannot read notebook %s to map its cells", r.Path)
					}
					nb[r.Path] = data
				}
				line, ok := NotebookLine(data, l.Cell, l.Line)
				if ok {
					r.Line = line
				} else {
					r.Unmapped = true
				}
			}
			out = append(out, r)
		}
	}
	return out, nil
}

// Gitleaks parses a gitleaks JSON report.
func Gitleaks(raw []byte, target, root string, providerOf ProviderOf) ([]Record, error) {
	var rep []struct {
		RuleID    string `json:"RuleID"`
		File      string `json:"File"`
		StartLine int    `json:"StartLine"`
		EndLine   int    `json:"EndLine"`
		Commit    string `json:"Commit"`
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, fmt.Errorf("not a gitleaks JSON report")
	}
	out := make([]Record, 0, len(rep))
	for _, f := range rep {
		commit := f.Commit
		if target == truth.TargetTree {
			commit = ""
		}
		end := 0
		if f.EndLine > f.StartLine {
			end = f.EndLine
		}
		out = append(out, Record{Tool: lock.Gitleaks, Target: target, Path: relPath(f.File, root), Line: f.StartLine,
			EndLine: end, Commit: commit, Provider: providerOf(lock.Gitleaks, f.RuleID), Rule: f.RuleID})
	}
	return out, nil
}

// TruffleHog parses TruffleHog --json output (one JSON object per line).
func TruffleHog(raw []byte, target, root string, providerOf ProviderOf) ([]Record, error) {
	type loc struct {
		File   string `json:"file"`
		Line   int    `json:"line"`
		Commit string `json:"commit"`
	}
	var out []Record
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var res struct {
			SourceMetadata *struct {
				Data struct {
					Filesystem *loc `json:"Filesystem"`
					Git        *loc `json:"Git"`
				} `json:"Data"`
			} `json:"SourceMetadata"`
			DetectorName string `json:"DetectorName"`
		}
		if err := json.Unmarshal(line, &res); err != nil {
			return nil, fmt.Errorf("a TruffleHog result line does not parse")
		}
		if res.SourceMetadata == nil {
			continue // a log line
		}
		var l *loc
		switch {
		case res.SourceMetadata.Data.Git != nil:
			l = res.SourceMetadata.Data.Git
		case res.SourceMetadata.Data.Filesystem != nil:
			l = res.SourceMetadata.Data.Filesystem
		default:
			continue
		}
		commit := l.Commit
		if target == truth.TargetTree {
			commit = ""
		}
		out = append(out, Record{Tool: lock.TruffleHog, Target: target, Path: relPath(l.File, root), Line: l.Line,
			Commit: commit, Provider: providerOf(lock.TruffleHog, res.DetectorName), Rule: res.DetectorName})
	}
	return out, sc.Err()
}
