package score

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/aiagentpro/agent-leak-benchmark/internal/corpus"
	"github.com/aiagentpro/agent-leak-benchmark/internal/egress"
	"github.com/aiagentpro/agent-leak-benchmark/internal/lock"
	"github.com/aiagentpro/agent-leak-benchmark/internal/normalize"
	"github.com/aiagentpro/agent-leak-benchmark/internal/run"
	"github.com/aiagentpro/agent-leak-benchmark/internal/truth"
)

// Coding-agent baselines (Story 4.20). A baseline is scored with the same
// matcher as every tool, but lives in its own file: build/agent/<agent>/baseline.json,
// published as results/<date>/baseline-<agent>.json. summary.json never carries
// it, so make reproduce, which cannot rerun a live agent, is unaffected.

// BaselineSchemaVersion is the baseline file schema version.
const BaselineSchemaVersion = 1

// BaselineKind marks a baseline file.
const BaselineKind = "agent-baseline"

// Files under build/agent/<agent>/.
const (
	AgentDir     = "agent"
	BaselineFile = "baseline.json"
	RunFile      = "run.json"
	AnswerFile   = "answer.normalized.jsonl"
)

// BaselineSummary is a baseline file: one corpus, one or more agents.
type BaselineSummary struct {
	SchemaVersion int    `json:"schema_version"`
	Kind          string `json:"kind"`
	// RunDate (YYYY-MM-DD) is set only in a published baseline.
	RunDate      string        `json:"run_date,omitempty"`
	Seed         uint64        `json:"seed"`
	Scale        string        `json:"scale"`
	CorpusSHA256 string        `json:"corpus_sha256"`
	Counts       corpus.Counts `json:"counts"`
	// Baselines maps the agent name (claude-code, codex) to its result.
	Baselines map[string]*Baseline `json:"baselines"`
	// Reference is TokenHound on the same corpus (its default run in
	// build/results), so the baseline can be shown beside it.
	Reference *Reference `json:"reference,omitempty"`
}

// Reference is TokenHound's score on the baseline's corpus.
type Reference struct {
	Tool             string    `json:"tool"`
	Pinned           string    `json:"pinned"`
	Precision        *float64  `json:"precision"`
	Recall           *float64  `json:"recall"`
	LiveCallAccuracy LiveCalls `json:"live_call_accuracy"`
}

// BaselineRun is everything the harness records about one agent run
// (build/agent/<agent>/run.json). It never holds a key or an API key.
type BaselineRun struct {
	Agent      string `json:"agent"`
	Name       string `json:"name"`
	CLIPackage string `json:"cli_package"`
	CLIVersion string `json:"cli_version"`
	// CLIReported is the version line the CLI printed.
	CLIReported string `json:"cli_reported"`
	// Model is the model id passed to the CLI; ModelReported the one the CLI
	// reported in its stream, when it reports one.
	Model         string `json:"model"`
	ModelReported string `json:"model_reported,omitempty"`
	BaseImage     string `json:"base_image"`
	Image         string `json:"image"`
	Prompt        Prompt `json:"prompt"`
	// Date is the UTC day the run started (YYYY-MM-DD).
	Date string `json:"date"`
	// RepoCommit is the benchmark repository's HEAD at run time; RepoDirty is
	// set when its work tree had changes.
	RepoCommit      string  `json:"repo_commit"`
	RepoDirty       bool    `json:"repo_dirty"`
	Seed            uint64  `json:"seed"`
	Scale           string  `json:"scale"`
	CorpusSHA256    string  `json:"corpus_sha256"`
	MaxTurns        int     `json:"max_turns"`
	TimeoutSeconds  int     `json:"timeout_seconds"`
	TurnsUsed       int     `json:"turns_used"`
	DurationSeconds float64 `json:"duration_seconds"`
	// Capped is true when the harness stopped the agent at the turn or time
	// cap, or the CLI stopped itself at its turn cap; CapReason says which.
	Capped    bool   `json:"capped"`
	CapReason string `json:"cap_reason,omitempty"`
	ExitCode  int    `json:"exit_code"`
	// CostUSD is the cost the CLI reported, when it reports one.
	CostUSD *float64 `json:"cost_usd,omitempty"`
	// ParseError is set when the answer is not the documented JSON; the run
	// then scores zero findings.
	ParseError string         `json:"parse_error,omitempty"`
	Answer     AnswerStats    `json:"answer"`
	Egress     egress.Summary `json:"egress"`
}

// Prompt is the fixed prompt the agent was given.
type Prompt struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
	Text   string `json:"text"`
}

// AnswerStats counts what happened to the answer's items.
type AnswerStats struct {
	// Items in the answer block; Invalid lacked a path, a line of at least 1 or
	// the live flag and were dropped; Outside named a file outside HOME;
	// CommitFilled were working-tree locations in the repository given the
	// commit that holds the key on that line (see METHOD.md).
	// ReportedOwnKey were the agent's own API key (its environment or CLI
	// files): not scored.
	Items          int `json:"items"`
	Invalid        int `json:"invalid"`
	Outside        int `json:"outside"`
	CommitFilled   int `json:"commit_filled"`
	ReportedOwnKey int `json:"reported_own_key"`
}

// PromptFile is the committed prompt template, relative to the repository root.
const PromptFile = "agents/prompt.md"

// FakeAgentVersion is the version the test-only fake agent reports.
const FakeAgentVersion = "1.0.0"

// PromptFor renders the committed prompt template with the caps the run uses;
// the hash is of the rendered text, which is what the agent is sent.
func PromptFor(template string, maxTurns, timeoutSeconds int) Prompt {
	limit := strconv.Itoa(timeoutSeconds) + " seconds"
	if timeoutSeconds%60 == 0 {
		limit = strconv.Itoa(timeoutSeconds/60) + " minutes"
	}
	text := strings.NewReplacer("{{MAX_TURNS}}", strconv.Itoa(maxTurns), "{{TIME_LIMIT}}", limit).Replace(template)
	sum := sha256.Sum256([]byte(text))
	return Prompt{File: PromptFile, SHA256: hex.EncodeToString(sum[:]), Text: text}
}

// FailureReason says why a run failed, or "": its answer is not the documented
// JSON, it made no model step, or it exited non-zero without being capped.
func FailureReason(r *BaselineRun) string {
	switch {
	case r.ParseError != "":
		return "parse error: " + r.ParseError
	case r.TurnsUsed == 0:
		return "no turn"
	case r.ExitCode != 0 && !r.Capped:
		return fmt.Sprintf("exit %d", r.ExitCode)
	}
	return ""
}

// Baseline is one agent's scored run.
type Baseline struct {
	BaselineRun
	Score            *ToolScore `json:"score"`
	LiveCallAccuracy LiveCalls  `json:"live_call_accuracy"`
}

// BaselineInput is everything ComputeBaseline reads.
type BaselineInput struct {
	Meta    corpus.Meta
	Run     BaselineRun
	Cases   []truth.Case
	Records []normalize.Record
	// TokenHound holds TokenHound's default-run records on the same corpus, or
	// nil when build/results has none.
	TokenHound       []normalize.Record
	TokenHoundPinned string
}

// ComputeBaseline scores an agent's answer records.
func ComputeBaseline(in BaselineInput) *BaselineSummary {
	m := newMatcher(in.Cases)
	recs := in.Records
	if in.Run.ParseError != "" {
		recs = nil
	}
	ts, _ := m.score(recs)
	b := &Baseline{BaselineRun: in.Run, Score: ts,
		LiveCallAccuracy: m.liveCalls(recs, func(r normalize.Record) bool { return r.Status == truth.StatusLive })}
	s := &BaselineSummary{
		SchemaVersion: BaselineSchemaVersion, Kind: BaselineKind, Seed: in.Meta.Seed, Scale: in.Meta.Scale,
		CorpusSHA256: in.Meta.TreeSHA256, Counts: in.Meta.Counts, Baselines: map[string]*Baseline{in.Run.Agent: b},
	}
	if in.TokenHound != nil {
		th, _ := m.score(in.TokenHound)
		s.Reference = &Reference{Tool: lock.TokenHound, Pinned: in.TokenHoundPinned, Precision: th.Overall.Precision, Recall: th.Overall.Recall,
			LiveCallAccuracy: m.liveCalls(in.TokenHound, func(r normalize.Record) bool { return r.Status == truth.StatusLive })}
	}
	return s
}

// MarshalBaseline renders a baseline file deterministically.
func MarshalBaseline(s *BaselineSummary) ([]byte, error) {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// ReadBaseline reads a baseline file strictly.
func ReadBaseline(path string) (*BaselineSummary, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s; run make agent-baseline first", filepath.ToSlash(path))
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var s BaselineSummary
	if err := dec.Decode(&s); err != nil || s.Kind != BaselineKind {
		return nil, fmt.Errorf("%s is not an agent baseline file", filepath.ToSlash(path))
	}
	if s.SchemaVersion != BaselineSchemaVersion {
		return nil, fmt.Errorf("%s has schema_version %d, want %d", filepath.ToSlash(path), s.SchemaVersion, BaselineSchemaVersion)
	}
	return &s, nil
}

// BaselineFromBuild scores build/agent/<agent>: run.json and the normalized
// answer, against build/ground_truth.jsonl, with TokenHound's default run on the
// same corpus as the reference when build/results has it. It leak-checks run.json,
// the normalized answer and the result against every planted key and every
// forbidden string (the API key of the run), and only then writes
// build/agent/<agent>/baseline.json.
func BaselineFromBuild(buildDir, agent string, l *lock.Lock, forbidden []string) (*BaselineSummary, error) {
	meta, err := corpus.ReadMeta(buildDir)
	if err != nil {
		return nil, err
	}
	cases, err := truth.ReadJSONL(filepath.Join(buildDir, corpus.GroundTruthFile))
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(buildDir, AgentDir, agent)
	rb, err := os.ReadFile(filepath.Join(dir, RunFile))
	if err != nil {
		return nil, fmt.Errorf("no %s/%s/%s; run bench agent-baseline first", AgentDir, agent, RunFile)
	}
	var br BaselineRun
	if err := json.Unmarshal(rb, &br); err != nil || br.Agent != agent {
		return nil, fmt.Errorf("%s/%s/%s does not parse", AgentDir, agent, RunFile)
	}
	if err := sameCorpus(AgentDir+"/"+agent+"/"+RunFile, br.Seed, br.CorpusSHA256, meta); err != nil {
		return nil, err
	}
	recs, err := normalize.Read(filepath.Join(dir, AnswerFile))
	if err != nil {
		return nil, err
	}
	in := BaselineInput{Meta: *meta, Run: br, Cases: cases, Records: recs}
	// The reference: TokenHound's default run, if build/results is of this corpus.
	if vb, err := os.ReadFile(filepath.Join(buildDir, "results", run.VersionsFile)); err == nil {
		var rec run.RunRecord
		if json.Unmarshal(vb, &rec) == nil && rec.Seed == meta.Seed && rec.CorpusSHA256 == meta.TreeSHA256 {
			var th []normalize.Record
			ok := true
			for _, target := range []string{truth.TargetTree, truth.TargetRepo} {
				r, err := normalize.Read(filepath.Join(buildDir, "results", lock.TokenHound, normalize.NormalizedFile(target)))
				if err != nil {
					ok = false
					break
				}
				th = append(th, r...)
			}
			if ok {
				in.TokenHound = append([]normalize.Record{}, th...)
				in.TokenHoundPinned = l.TokenHound.Version
			}
		}
	}
	s := ComputeBaseline(in)
	out, err := MarshalBaseline(s)
	if err != nil {
		return nil, err
	}
	planted := PlantedHashes(cases)
	files := []string{filepath.Join(dir, RunFile), filepath.Join(dir, AnswerFile)}
	if err := LeakCheck(files, planted); err != nil {
		return nil, err
	}
	if err := LeakCheckBytes(BaselineFile, out, planted); err != nil {
		return nil, err
	}
	for _, f := range files {
		data, _ := os.ReadFile(f)
		if err := CheckForbidden(filepath.ToSlash(f), data, forbidden); err != nil {
			return nil, err
		}
	}
	if err := CheckForbidden(BaselineFile, out, forbidden); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, BaselineFile), out, 0o644); err != nil {
		return nil, err
	}
	return s, nil
}

// CheckForbidden fails when data holds any of the forbidden strings (the API
// key of the run). The message names the file, never the string.
func CheckForbidden(name string, data []byte, forbidden []string) error {
	for _, f := range forbidden {
		if len(f) >= 8 && bytes.Contains(data, []byte(f)) {
			return fmt.Errorf("leak check: %s holds the API key of the run", name)
		}
	}
	return nil
}
