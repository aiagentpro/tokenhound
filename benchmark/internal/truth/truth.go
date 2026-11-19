// Package truth holds the ground truth: one line per planted key or decoy in
// build/ground_truth.jsonl, and the TokenHound benchmark-build ground truth
// (build/bench-truth.json) for providers with a verify block. Neither file holds a
// key: credentials are listed by SHA-256 only.
package truth

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Categories in report order (v1.0 scope: archive and image come with Stories 5.5, 5.6).
const (
	CatAgentSurface = "agent-surface"
	CatRepoFile     = "repo-file"
	CatGitHistory   = "git-history"
	CatEncoded      = "encoded"
	CatNotebook     = "notebook"
)

// Categories lists every corpus category in report order.
var Categories = []string{CatAgentSurface, CatRepoFile, CatGitHistory, CatEncoded, CatNotebook}

// Targets: the plain working tree (directory mode) and the git repository (git mode).
const (
	TargetTree = "tree"
	TargetRepo = "repo"
)

// Statuses a planted key is expected to verify as. Decoys use StatusNone.
const (
	StatusLive        = "live"
	StatusDead        = "dead"
	StatusRateLimited = "rate-limited"
	StatusNone        = "none"
)

// Case is one ground truth line.
type Case struct {
	CaseID           string   `json:"case_id"`
	Category         string   `json:"category"`
	Target           string   `json:"target"`
	Path             string   `json:"path"`
	Line             int      `json:"line"`
	Commit           string   `json:"commit"`
	Provider         string   `json:"provider"`
	CredentialSHA256 string   `json:"credential_sha256"`
	ExpectedStatus   string   `json:"expected_status"`
	Decoy            bool     `json:"decoy"`
	Evidence         Evidence `json:"evidence"`
	// Extras: how the case was planted, and the lines of the other credential parts
	// (a finding there belongs to this case).
	Detector  string `json:"detector,omitempty"`
	Surface   string `json:"surface,omitempty"`
	Encoding  string `json:"encoding,omitempty"`
	DecoyKind string `json:"decoy_kind,omitempty"`
	PartLines []int  `json:"part_lines,omitempty"`
	// Verifiable is true when the bench-truth file lists the credential.
	Verifiable bool `json:"verifiable"`
}

// Evidence is what a live verify answer carries (docs/schema/bench-truth.v1.json).
type Evidence struct {
	Tier    string           `json:"tier,omitempty"`
	Org     string           `json:"org,omitempty"`
	Project string           `json:"project,omitempty"`
	Scopes  []string         `json:"scopes,omitempty"`
	Limits  map[string]int64 `json:"limits,omitempty"`
}

// IsZero reports whether no evidence field is set.
func (e Evidence) IsZero() bool {
	return e.Tier == "" && e.Org == "" && e.Project == "" && len(e.Scopes) == 0 && len(e.Limits) == 0
}

// WriteJSONL writes cases one per line.
func WriteJSONL(w io.Writer, cases []Case) error {
	bw := bufio.NewWriter(w)
	for _, c := range cases {
		b, err := json.Marshal(c)
		if err != nil {
			return err
		}
		_, _ = bw.Write(b)
		_ = bw.WriteByte('\n')
	}
	return bw.Flush()
}

// ReadJSONL reads a ground truth file.
func ReadJSONL(path string) ([]Case, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read ground truth %s", path)
	}
	defer func() { _ = f.Close() }()
	var out []Case
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	n := 0
	for sc.Scan() {
		n++
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var c Case
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&c); err != nil {
			return nil, fmt.Errorf("ground truth line %d does not parse", n)
		}
		out = append(out, c)
	}
	return out, sc.Err()
}

// BenchTruth is the TokenHound benchmark-build ground truth.
type BenchTruth struct {
	SchemaVersion int          `json:"schema_version"`
	Credentials   []BenchEntry `json:"credentials"`
}

// BenchEntry is one credential of the bench truth.
type BenchEntry struct {
	CredentialSHA256 string    `json:"credential_sha256"`
	Provider         string    `json:"provider"`
	Status           string    `json:"status"`
	Evidence         *Evidence `json:"evidence,omitempty"`
}

// BuildBenchTruth lists every verifiable planted case, sorted by hash. Decoys and
// cases of providers without a verify block are left out (Story 4.9 refuses them).
func BuildBenchTruth(cases []Case) (*BenchTruth, error) {
	bt := &BenchTruth{SchemaVersion: 1, Credentials: []BenchEntry{}}
	seen := map[string]bool{}
	for _, c := range cases {
		if c.Decoy || !c.Verifiable {
			continue
		}
		if seen[c.CredentialSHA256] {
			return nil, fmt.Errorf("case %s: credential listed twice", c.CaseID)
		}
		seen[c.CredentialSHA256] = true
		e := BenchEntry{CredentialSHA256: c.CredentialSHA256, Provider: c.Provider, Status: c.ExpectedStatus}
		if c.ExpectedStatus == StatusLive && !c.Evidence.IsZero() {
			ev := c.Evidence
			e.Evidence = &ev
		}
		bt.Credentials = append(bt.Credentials, e)
	}
	sort.Slice(bt.Credentials, func(i, j int) bool {
		return bt.Credentials[i].CredentialSHA256 < bt.Credentials[j].CredentialSHA256
	})
	return bt, nil
}

//go:embed bench-truth.v1.json
var benchTruthSchema []byte

// SchemaJSON returns the embedded copy of TokenHound's docs/schema/bench-truth.v1.json.
func SchemaJSON() []byte { return benchTruthSchema }

// ErrSchema marks a bench truth that does not match the TokenHound schema.
var ErrSchema = errors.New("bench truth does not match docs/schema/bench-truth.v1.json")

// Validate checks a bench truth document against the TokenHound schema.
func Validate(doc []byte) error {
	schemaDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(benchTruthSchema))
	if err != nil {
		return err
	}
	c := jsonschema.NewCompiler()
	const url = "https://github.com/aiagentpro/tokenhound/docs/schema/bench-truth.v1.json"
	if err := c.AddResource(url, schemaDoc); err != nil {
		return err
	}
	sch, err := c.Compile(url)
	if err != nil {
		return err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err != nil {
		return fmt.Errorf("%w: not JSON", ErrSchema)
	}
	if err := sch.Validate(inst); err != nil {
		// The validation error quotes no values, only locations.
		msg := strings.SplitN(err.Error(), "\n", 2)[0]
		return fmt.Errorf("%w: %s", ErrSchema, msg)
	}
	return nil
}

// MarshalBenchTruth renders and validates the bench truth.
func MarshalBenchTruth(bt *BenchTruth) ([]byte, error) {
	b, err := json.MarshalIndent(bt, "", "  ")
	if err != nil {
		return nil, err
	}
	b = append(b, '\n')
	if err := Validate(b); err != nil {
		return nil, err
	}
	return b, nil
}
