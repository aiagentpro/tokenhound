// Package lock reads tools.lock: the pinned TokenHound commit (a commit of the
// tokenhound repository this benchmark lives in) and the gitleaks,
// TruffleHog and runner images, each pinned by digest, and the coding agents of
// the agent baseline (Story 4.20): base image by digest, CLI package and exact
// version (agents/<agent>/package-lock.json pins every tarball by integrity) and
// the model the baseline asks for.
package lock

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
)

// Tool names used across the harness.
const (
	TokenHound = "tokenhound"
	Gitleaks   = "gitleaks"
	TruffleHog = "trufflehog"
)

// Tools lists every benchmarked tool in report order.
var Tools = []string{TokenHound, Gitleaks, TruffleHog}

// Competitors lists the tools TokenHound is compared against.
var Competitors = []string{Gitleaks, TruffleHog}

// Lock is the parsed tools.lock.
type Lock struct {
	SchemaVersion int           `json:"schema_version"`
	TokenHound    TokenHoundPin `json:"tokenhound"`
	Gitleaks      ImagePin      `json:"gitleaks"`
	TruffleHog    ImagePin      `json:"trufflehog"`
	// Agents pins the coding agents of the agent baseline, by agent name.
	Agents map[string]AgentPin `json:"agents,omitempty"`
}

// AgentPin pins one coding agent of the agent baseline.
type AgentPin struct {
	// BaseImage is the image agents/<agent>/Dockerfile builds on, by digest.
	BaseImage string `json:"base_image"`
	// CLIPackage and CLIVersion name the npm package agents/<agent>/package.json
	// depends on, at an exact version.
	CLIPackage string `json:"cli_package"`
	CLIVersion string `json:"cli_version"`
	// Model is the model id the baseline passes to the CLI (MODEL= overrides it).
	Model string `json:"model"`
}

// TokenHoundPin pins TokenHound to a commit of the repository the benchmark lives
// in (built from that commit's tree in the same checkout, see internal/thmod) and
// the image its benchmark binary runs in.
type TokenHoundPin struct {
	Commit      string `json:"commit"`
	RunnerImage string `json:"runner_image"`
}

// ImagePin pins a competitor by version and image digest.
type ImagePin struct {
	Version string `json:"version"`
	Image   string `json:"image"`
}

var (
	digestRe = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)
	commitRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

	agentNameRe    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	exactVersionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
)

// ErrInvalid marks a lock file that does not parse or validate.
var ErrInvalid = errors.New("invalid tools.lock")

// Load reads and validates the lock file at path.
func Load(path string) (*Lock, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read %s", ErrInvalid, path)
	}
	return Parse(data)
}

// Parse validates lock file content.
func Parse(data []byte) (*Lock, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var l Lock
	if err := dec.Decode(&l); err != nil {
		return nil, fmt.Errorf("%w: not valid JSON for the lock format", ErrInvalid)
	}
	if l.SchemaVersion != 1 {
		return nil, fmt.Errorf("%w: schema_version must be 1", ErrInvalid)
	}
	if !commitRe.MatchString(l.TokenHound.Commit) {
		return nil, fmt.Errorf("%w: tokenhound.commit must be a full commit sha of this repository", ErrInvalid)
	}
	for name, img := range map[string]string{
		"tokenhound.runner_image": l.TokenHound.RunnerImage,
		"gitleaks.image":          l.Gitleaks.Image,
		"trufflehog.image":        l.TruffleHog.Image,
	} {
		if !digestRe.MatchString(img) {
			return nil, fmt.Errorf("%w: %s must be pinned by @sha256 digest", ErrInvalid, name)
		}
	}
	if l.Gitleaks.Version == "" || l.TruffleHog.Version == "" {
		return nil, fmt.Errorf("%w: every competitor needs a version", ErrInvalid)
	}
	for name, a := range l.Agents {
		switch {
		case !agentNameRe.MatchString(name):
			return nil, fmt.Errorf("%w: agent name %q must be lower-case letters, digits and dashes", ErrInvalid, name)
		case !digestRe.MatchString(a.BaseImage):
			return nil, fmt.Errorf("%w: agents.%s.base_image must be pinned by @sha256 digest", ErrInvalid, name)
		case a.CLIPackage == "" || !exactVersionRe.MatchString(a.CLIVersion):
			return nil, fmt.Errorf("%w: agents.%s needs a cli_package and an exact X.Y.Z cli_version", ErrInvalid, name)
		case a.Model == "":
			return nil, fmt.Errorf("%w: agents.%s.model is empty", ErrInvalid, name)
		}
	}
	return &l, nil
}

// Image returns the container image of a competitor tool.
func (l *Lock) Image(tool string) string {
	switch tool {
	case Gitleaks:
		return l.Gitleaks.Image
	case TruffleHog:
		return l.TruffleHog.Image
	case TokenHound:
		return l.TokenHound.RunnerImage
	}
	return ""
}

// Version returns the pinned version of a tool.
func (l *Lock) Version(tool string) string {
	switch tool {
	case Gitleaks:
		return l.Gitleaks.Version
	case TruffleHog:
		return l.TruffleHog.Version
	case TokenHound:
		return l.TokenHound.Commit
	}
	return ""
}

// Config variants. TokenHound runs once with its default config; each competitor
// runs twice: its pinned default config and the committed tuned config under
// configs/ (Story 4.11).
const (
	Default = "default"
	Tuned   = "tuned"
)

// RunID is one tool run with one config variant.
type RunID struct {
	Tool    string
	Variant string
}

// Dir is the run's directory under build/results: the tool name for the default
// config, <tool>-<variant> otherwise.
func (r RunID) Dir() string {
	if r.Variant == Default {
		return r.Tool
	}
	return r.Tool + "-" + r.Variant
}

// Runs lists every scored run in report order.
var Runs = []RunID{
	{TokenHound, Default},
	{Gitleaks, Default}, {Gitleaks, Tuned},
	{TruffleHog, Default}, {TruffleHog, Tuned},
}

// Variants returns the config variants a tool runs with, default first.
func Variants(tool string) []string {
	if tool == TokenHound {
		return []string{Default}
	}
	return []string{Default, Tuned}
}
