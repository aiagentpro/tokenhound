// Package config resolves TokenHound configuration once per run. Layers, lowest
// first: defaults, the project tokenhound.yaml at the scan root (or --config), the
// user file <user config dir>/tokenhound/config.yaml, TOKENHOUND_* environment
// variables and flags. Each set leaf replaces the one below it; lists replace.
//
// Trust tiers (AD-24): the project file may come from a hostile repository, so
// network.*, alerts.*, hook.* and ping are ignored from it; it may not disable
// verification or set timeout, its limits (up to 4x their default) and
// verify.timeout may only rise above the trusted value, its
// grade.f_threshold_usd_per_day and verify.max_concurrency may only fall below it,
// its durations are bounded and its
// fail_on may only tighten the policy (all applied after every other layer);
// ${NAME} references in it stay literal and its paths must stay inside the project
// root. new_only: true is ignored from it too (it loosens fail_on). Every ignored
// value gives a warning that names the key and
// never the value.
//
// Ignore files (docs/schema/ignore.v1.md): the project ignore file (ignore_file, or
// <root>/.tokenhound-ignore) and the user machine ignore file
// <user config dir>/tokenhound/ignore are parsed into Resolved.Ignore. A configured
// file that is missing, and a malformed rule, are issues "<file>:<line>: <message>"
// that never repeat the rule.
//
// Errors and warnings never carry config values, environment values or foreign error
// text (AD-3). The package never imports the public tokenhound package: the public
// config package maps Resolved onto tokenhound.Options.
package config

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/aiagentpro/tokenhound/docs/schema"
	"github.com/aiagentpro/tokenhound/internal/warnx"
	"github.com/aiagentpro/tokenhound/internal/yamlschema"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// File names and limits.
const (
	// ProjectFile is the project-tier config file at the scan root.
	ProjectFile = "tokenhound.yaml"
	// UserFile is the user-tier config file under the user config directory.
	UserFile = "tokenhound/config.yaml"
	// EnvPrefix starts every environment variable the config reads.
	EnvPrefix = "TOKENHOUND_"
	// SupportedVersion is the only config version this binary reads.
	SupportedVersion = 1
	// maxCABundle bounds network.ca_bundle.
	maxCABundle = 1 << 20
)

// Defaults.
const (
	DefaultVerifyConcurrency = 8
	DefaultVerifyTimeout     = 10 * time.Second
	DefaultFThresholdUSD     = 500
	DefaultMaxFileBytes      = 10 << 20
	DefaultArchiveMaxBytes   = 256 << 20
	DefaultArchiveMaxDepth   = 5
	DefaultArchiveMaxEntries = 10000
	DefaultDecodeMaxDepth    = 3
	DefaultHookMode          = "block"
	DefaultHookOnError       = "warn-allow"
)

const (
	configSchemaDisplayFile = "docs/schema/config.v1.json"
	ciEnv                   = "CI"
	ciTrue                  = "true"
)

// Detail codes of config warnings.
const (
	// DetailProjectTier: the key is honoured only from the user tier.
	DetailProjectTier = "project_tier"
	// DetailFailOnLoosening: a project fail_on value would loosen the policy.
	DetailFailOnLoosening = "fail_on_loosening"
	// DetailGateLoosening: a project value would weaken the scan behind the gate
	// (verification off, a timeout, new_only on, a lower limit or verify timeout, a
	// higher grade threshold or verify.max_concurrency).
	DetailGateLoosening = "gate_loosening"
	// DetailEnvReference: a ${NAME} reference in the project tier is kept as a
	// literal (the value is used, not ignored).
	DetailEnvReference = "env_reference"
	// DetailAbsolutePath: a project path is absolute.
	DetailAbsolutePath = "absolute_path"
	// DetailParentTraversal: a project path climbs out of the root.
	DetailParentTraversal = "parent_traversal"
	// DetailProjectLimitCap: a project limit is above what the project tier may
	// raise it to (4x the default, at most the schema maximum).
	DetailProjectLimitCap = "project_limit_cap"
)

// maxBoundedDuration is the largest verify.timeout and alerts.timeout.
const maxBoundedDuration = 5 * time.Minute

// projectLimitCap is the highest value the project tier may raise each limit to: 4x
// its default, at most the schema maximum. User, env and flag tiers keep the schema
// maxima.
var projectLimitCap = map[string]int64{
	"limits.max_file_bytes":      4 * DefaultMaxFileBytes,
	"limits.archive_max_bytes":   4 * DefaultArchiveMaxBytes,
	"limits.archive_max_depth":   20,
	"limits.archive_max_entries": 4 * DefaultArchiveMaxEntries,
	"limits.decode_max_depth":    10,
}

// Tier says where a value came from.
type Tier string

// Tiers, lowest precedence first.
const (
	TierDefault Tier = "default"
	TierProject Tier = "project"
	TierUser    Tier = "user"
	TierEnv     Tier = "env"
	TierFlag    Tier = "flag"
)

// Flags are the command line values that override config. A nil field is not set.
// String fields hold the raw flag text: lists are comma separated.
type Flags struct {
	// Verify is false for --no-verify.
	Verify           *bool
	FailOnStatus     *string
	FailOnWarnings   *string
	FailOnMinDollars *string
	Timeout          *string
	// NewOnly is --new-only.
	NewOnly *bool
}

// Input is what Resolve reads. Every lookup is injectable so tests are hermetic.
type Input struct {
	// Root is the project root: the scan root directory ("" means Cwd).
	Root string
	// ConfigFile replaces <Root>/tokenhound.yaml when set (--config); it is still
	// project tier. A relative path is relative to Cwd and is displayed as given;
	// relative paths inside it resolve against Root.
	ConfigFile string
	// Flags override everything else.
	Flags Flags
	// LookupEnv reads the environment (nil means os.LookupEnv).
	LookupEnv func(string) (string, bool)
	// UserConfigDir returns the user config directory (nil means os.UserConfigDir).
	// An error skips the user tier.
	UserConfigDir func() (string, error)
	// ReadFile reads a config file or the CA bundle (nil means a bounded os read).
	ReadFile func(string) ([]byte, error)
	// Cwd resolves relative environment and flag paths ("" means os.Getwd).
	Cwd string
	// UserOnly reads no project tier at all: no tokenhound.yaml (ConfigFile is
	// ignored), no project ignore file and no project baseline file. The user file,
	// the user machine ignore file, the environment and flags still apply. The
	// Claude Code session-end hook sets it, so a project cannot change the scan.
	UserOnly bool
	// SkipBaseline leaves the baseline file unread (Resolved.Baseline nil, no
	// baseline_missing warning): for the baseline verb, which must never read the
	// baseline it replaces (AD-25), and for verbs that do not compare findings.
	SkipBaseline bool
	// IgnoreFile replaces the project ignore file (ignore_file from every tier, or
	// <root>/.tokenhound-ignore) when set (--ignore-file). Like ConfigFile its content
	// is project tier (its rules have project scope and patterns relative to Root),
	// but the caller names the path, so it is not held inside Root. A relative path
	// is relative to Cwd. A missing file is an issue.
	IgnoreFile string
	// BaselineFile replaces the baseline file (baseline from every tier, or
	// <root>/.tokenhound-baseline.json) when set (--baseline). A relative path is
	// relative to Cwd and the path is not held inside Root. A missing file is no
	// baseline (with new_only, a baseline_missing warning).
	BaselineFile string
}

// Resolved is the effective configuration.
type Resolved struct {
	Verify  Verify
	FailOn  FailOn
	Timeout time.Duration
	Grade   Grade
	Limits  Limits
	Network Network
	Hook    Hook
	Alerts  Alerts
	Ping    bool
	// Paths holds the resolved absolute path of each set path key (ignore_file,
	// baseline, import.gitleaks, import.trufflehog, custom_detectors) and the tier
	// it came from, so later stories can apply their own tier rules (Story 1.9 drops
	// verify blocks from project-tier custom detectors).
	Paths map[string]Path
	// Ignore holds the parsed rules of the project ignore file (ignore_file, or
	// <root>/.tokenhound-ignore) followed by those of the user machine ignore file
	// <user config dir>/tokenhound/ignore.
	Ignore []model.IgnoreRule
	// NewOnly is new_only (--new-only): baselined findings do not count for fail_on.
	NewOnly bool
	// Baseline is the parsed baseline file (baseline, or
	// <root>/.tokenhound-baseline.json); nil when the file is absent or SkipBaseline
	// is set.
	Baseline *model.Baseline
}

// Verify is the verify block.
type Verify struct {
	Enabled        bool
	MaxConcurrency int
	Timeout        time.Duration
}

// FailOn is the fail_on block.
type FailOn struct {
	Statuses         []model.Status
	MinDollarsAtRisk float64
	Warnings         []string
}

// Grade is the grade block.
type Grade struct {
	FThresholdUSDPerDay float64
}

// Limits is the limits block.
type Limits struct {
	MaxFileBytes      int64
	ArchiveMaxBytes   int64
	ArchiveMaxDepth   int
	ArchiveMaxEntries int
	DecodeMaxDepth    int
}

// Network is the network block (user tier only). CABundle holds the file's bytes.
type Network struct {
	HTTPSProxy string
	NoProxy    string
	CABundle   []byte
	AllowHosts []string
}

// Hook is the hook block (user tier only).
type Hook struct {
	Mode    string
	OnError string
	// SessionScan is hook.session_scan: the Claude Code session-end scan runs.
	SessionScan bool
}

// Alerts is the alerts block (user tier only).
type Alerts struct {
	SlackWebhookEnv string
	TeamsWebhookEnv string
	WebhookURLEnv   string
	OnStatuses      []model.Status
	Timeout         time.Duration
}

// Path is a resolved config path and the tier that set it.
type Path struct {
	Path string
	Tier Tier
}

// Error is a config that cannot be used. Each issue prints as
// "file:line: field: message" (or "NAME: field: message" for an environment
// variable or flag).
type Error struct {
	Issues []yamlschema.Issue
}

// Error returns one line per issue.
func (e *Error) Error() string {
	lines := make([]string, len(e.Issues))
	for i, is := range e.Issues {
		lines[i] = is.String()
	}
	return strings.Join(lines, "\n")
}

// Defaults returns the defaults, with fail_on.warnings [timeout, file_too_large] when
// ci is set: a scan that was cut short, or that skipped a file because it is over
// limits.max_file_bytes (a key in it would go unseen), must not pass a CI gate. The
// project tier can only add to fail_on, never drop these (see docs/adr/0002).
func Defaults(ci bool) Resolved {
	r := Resolved{
		Verify: Verify{Enabled: true, MaxConcurrency: DefaultVerifyConcurrency, Timeout: DefaultVerifyTimeout},
		FailOn: FailOn{Statuses: []model.Status{model.StatusLive}, Warnings: []string{}},
		Grade:  Grade{FThresholdUSDPerDay: DefaultFThresholdUSD},
		Limits: Limits{
			MaxFileBytes:      DefaultMaxFileBytes,
			ArchiveMaxBytes:   DefaultArchiveMaxBytes,
			ArchiveMaxDepth:   DefaultArchiveMaxDepth,
			ArchiveMaxEntries: DefaultArchiveMaxEntries,
			DecodeMaxDepth:    DefaultDecodeMaxDepth,
		},
		Hook:  Hook{Mode: DefaultHookMode, OnError: DefaultHookOnError, SessionScan: true},
		Paths: map[string]Path{},
	}
	if ci {
		r.FailOn.Warnings = []string{model.CodeTimeout, model.CodeFileTooLarge}
	}
	return r
}

// leaf is one set config value: its instance form (bool, json.Number, string or
// []any), where it came from and its line (0 for environment variables and flags).
type leaf struct {
	key  string
	val  any
	file string
	line int
	tier Tier
}

// layer holds the leaves of one source by dotted key.
type layer map[string]leaf

// Key groups.
var (
	// pathKeys are resolved against their tier's base directory.
	pathKeys = []string{"ignore_file", "baseline", "import.gitleaks", "import.trufflehog", "custom_detectors", "network.ca_bundle"}
	// projectPathKeys must stay inside the project root.
	projectPathKeys = []string{"ignore_file", "baseline", "import.gitleaks", "import.trufflehog", "custom_detectors"}
)

// untrusted reports whether key is honoured only from the user tier.
func untrusted(key string) bool {
	return key == "ping" || strings.HasPrefix(key, "network.") || strings.HasPrefix(key, "alerts.") ||
		strings.HasPrefix(key, "hook.")
}

// envRef matches a ${NAME} reference.
var envRef = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*\}`)

// resolver carries one Resolve call.
type resolver struct {
	in    Input
	sch   *jsonschema.Schema
	iss   yamlschema.Issues
	warns []model.Warning
	root  string
	cwd   string
}

// Resolve resolves in into the effective configuration and its warnings, or returns
// an *Error listing every problem.
func Resolve(in Input) (Resolved, []model.Warning, error) {
	if in.LookupEnv == nil {
		in.LookupEnv = os.LookupEnv
	}
	if in.UserConfigDir == nil {
		in.UserConfigDir = os.UserConfigDir
	}
	if in.ReadFile == nil {
		in.ReadFile = readBounded
	}
	sch, err := compiledSchema()
	if err != nil {
		return Resolved{}, nil, &Error{Issues: []yamlschema.Issue{{File: configSchemaDisplayFile, Field: yamlschema.RootField, Message: "internal config schema is invalid"}}}
	}
	r := &resolver{in: in, sch: sch}
	if r.cwd = in.Cwd; r.cwd == "" {
		if r.cwd, err = os.Getwd(); err != nil {
			r.cwd = "."
		}
	}
	r.root = absJoin(r.cwd, in.Root)

	project := r.projectLayer()
	user := r.userLayer()
	env := r.envLayer()
	flags := r.flagLayer()
	if len(r.iss) > 0 {
		return Resolved{}, nil, r.err()
	}

	ci := false
	if v, ok := in.LookupEnv(ciEnv); ok && strings.EqualFold(v, ciTrue) {
		ci = true
	}
	res := Defaults(ci)
	projectFailOn, projectGated := r.filterProject(project)
	var ca *leaf
	for _, l := range []layer{project, user, env, flags} {
		for _, k := range slices.Sorted(maps.Keys(l)) {
			lf := l[k]
			r.apply(&res, lf)
			if k == "network.ca_bundle" {
				ca = &lf
			}
		}
	}
	r.tighten(&res, projectFailOn)
	r.applyGated(&res, projectGated)
	// Explicit files named by the caller replace the configured paths of every tier.
	if in.IgnoreFile != "" {
		res.Paths["ignore_file"] = Path{Path: absJoin(r.cwd, in.IgnoreFile), Tier: TierFlag}
	}
	if in.BaselineFile != "" {
		res.Paths["baseline"] = Path{Path: absJoin(r.cwd, in.BaselineFile), Tier: TierFlag}
	}
	if ca != nil {
		r.readCABundle(&res, *ca)
	}
	r.loadIgnore(&res)
	if !in.SkipBaseline && !in.UserOnly {
		r.loadBaseline(&res)
	}
	if len(r.iss) > 0 {
		return Resolved{}, nil, r.err()
	}
	slices.SortFunc(r.warns, func(a, b model.Warning) int {
		return cmp.Or(cmp.Compare(a.Location, b.Location), cmp.Compare(a.Code, b.Code), cmp.Compare(a.DetailCode, b.DetailCode))
	})
	return res, slices.Compact(r.warns), nil
}

func (r *resolver) err() error {
	return &Error{Issues: yamlschema.Sorted(r.iss)}
}

// compiledSchema compiles the embedded config schema once per process.
var compiledSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	return yamlschema.Compile(schema.ConfigV1ID, schema.ConfigV1)
})

// errNotRegular is a config file or CA bundle that is not a regular file.
var errNotRegular = errors.New("not a regular file")

// readBounded reads a regular file, at most one byte over the 1 MiB limit (callers
// check). The open never blocks (a FIFO is opened non-blocking where the platform
// has FIFOs) and the open handle is checked to be a regular file before any read,
// so a FIFO, device or directory is an error rather than a hang.
func readBounded(name string) ([]byte, error) {
	f, err := openNoBlock(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errNotRegular
	}
	return io.ReadAll(io.LimitReader(f, yamlschema.MaxFileSize+1))
}

// absJoin returns p made absolute against base and cleaned.
func absJoin(base, p string) string {
	if p == "" {
		p = "."
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return filepath.Clean(p)
}

// warn records a config warning at "<file>:<line>:<key>" (no value text).
func (r *resolver) warn(code string, l leaf, detail string) {
	loc := l.file
	if l.line > 0 {
		loc += ":" + strconv.Itoa(l.line)
	}
	loc += ":" + l.key
	r.warns = append(r.warns, warnx.From(warnx.WithDetail(code, loc, detail, nil)))
}

// projectLayer loads the project file: --config as given, or tokenhound.yaml at the
// root. A missing default file is no config.
func (r *resolver) projectLayer() layer {
	if r.in.UserOnly {
		return nil
	}
	if r.in.ConfigFile != "" {
		return r.fileLayer(absJoin(r.cwd, r.in.ConfigFile), r.in.ConfigFile, TierProject, true, nil)
	}
	return r.fileLayer(filepath.Join(r.root, ProjectFile), ProjectFile, TierProject, false, nil)
}

// userLayer loads the user file when the user config directory is known. Its
// ${NAME} references expand from the environment and its relative paths resolve
// against its own directory.
func (r *resolver) userLayer() layer {
	dir, err := r.in.UserConfigDir()
	if err != nil || dir == "" {
		return nil
	}
	path := filepath.Join(absJoin(r.cwd, dir), filepath.FromSlash(UserFile))
	l := r.fileLayer(path, filepath.ToSlash(path), TierUser, false, r.expand)
	r.resolvePaths(l, filepath.Dir(path))
	return l
}

// fileLayer reads, parses, version-checks and validates one config file. With
// required unset, a file that does not exist is no config. transform, when set,
// rewrites the parsed value before validation (user-tier ${NAME} expansion).
func (r *resolver) fileLayer(path, display string, tier Tier, required bool, transform func(any) any) layer {
	data, err := r.in.ReadFile(path)
	switch {
	case err != nil && !required && errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		r.iss = append(r.iss, yamlschema.Issue{Message: "config file " + strconv.Quote(display) + " cannot be read"})
		return nil
	case len(data) > yamlschema.MaxFileSize:
		r.iss.Add(display, 1, yamlschema.RootField, "file is larger than 1 MiB")
		return nil
	}
	src, substituted := hidePlaceholders(data)
	doc, ok := yamlschema.Parse(src, display, &r.iss)
	if !ok {
		return nil
	}
	if doc.Val == nil {
		return layer{} // an empty file (or only comments)
	}
	if substituted {
		doc.Val = restorePlaceholders(doc.Val)
	}
	if !r.checkVersion(doc, display) {
		return nil
	}
	if transform != nil {
		doc.Val = transform(doc.Val)
	}
	if !yamlschema.Validate(r.sch, doc, display, &r.iss) {
		return nil
	}
	out := layer{}
	flatten(doc.Val, nil, func(key string, path []string, v any) {
		out[key] = leaf{key: key, val: v, file: display, line: yamlschema.Locate(doc.Body, path), tier: tier}
	})
	r.checkDurations(out)
	return out
}

// Placeholders. ${NAME} is not valid as a plain scalar inside a YAML flow mapping
// ("{" and "}" end it), so the PRD example line
// "network: { https_proxy: ${HTTPS_PROXY}, ... }" would not parse. Before parsing a
// config file, every ${NAME} becomes the plain-scalar-safe $__THENV_NAME__ on the
// same line (line numbers do not change), and after parsing every string has the
// placeholders turned back into ${NAME}. A name that contains "__" or ends in "_"
// is left as written so the reverse mapping is unambiguous, and a file that already
// contains the placeholder prefix is parsed as written.
const (
	placeholderPrefix = "$__THENV_"
	placeholderSuffix = "__"
)

// placeholderRef matches a placeholder; the shortest name wins, which is exact for
// the names hidePlaceholders replaces.
var placeholderRef = regexp.MustCompile(`\$__THENV_([A-Za-z_][A-Za-z0-9_]*?)__`)

// hidePlaceholders returns data with each ${NAME} replaced by its placeholder, and
// whether any replacement was made.
func hidePlaceholders(data []byte) ([]byte, bool) {
	if bytes.Contains(data, []byte(placeholderPrefix)) {
		return data, false
	}
	changed := false
	out := envRef.ReplaceAllFunc(data, func(ref []byte) []byte {
		name := string(ref[2 : len(ref)-1])
		if strings.Contains(name, "__") || strings.HasSuffix(name, "_") {
			return ref
		}
		changed = true
		return []byte(placeholderPrefix + name + placeholderSuffix)
	})
	return out, changed
}

// restorePlaceholders turns the placeholders in every string and mapping key of v
// back into ${NAME}.
func restorePlaceholders(v any) any {
	switch t := v.(type) {
	case string:
		return placeholderRef.ReplaceAllString(t, "$${${1}}")
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = restorePlaceholders(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[placeholderRef.ReplaceAllString(k, "$${${1}}")] = restorePlaceholders(e)
		}
		return out
	}
	return v
}

// checkDurations applies the duration bounds the schema pattern cannot express:
// every duration is greater than 0, and verify.timeout and alerts.timeout are at
// most 5m. Problems are config issues at the leaf.
func (r *resolver) checkDurations(l layer) {
	for _, k := range slices.Sorted(maps.Keys(l)) {
		if k != "timeout" && k != "verify.timeout" && k != "alerts.timeout" {
			continue
		}
		lf := l[k]
		d, err := time.ParseDuration(asString(lf.val))
		switch {
		case err != nil:
			r.issue(lf, "value must be a valid duration")
		case d <= 0:
			r.issue(lf, "value must be greater than 0")
		case k != "timeout" && d > maxBoundedDuration:
			r.issue(lf, "value must be at most 5m")
		}
	}
}

// checkVersion rejects any version other than 1, before schema validation so the
// message names the supported versions. A missing version means 1; a non-number is
// left to the schema.
func (r *resolver) checkVersion(doc yamlschema.Doc, display string) bool {
	m, ok := doc.Val.(map[string]any)
	if !ok {
		return true
	}
	n, ok := m["version"].(json.Number)
	if !ok {
		return true
	}
	if rat, ok := new(big.Rat).SetString(string(n)); ok && rat.IsInt() && rat.Num().IsInt64() && rat.Num().Int64() == SupportedVersion {
		return true
	}
	msg := "unsupported config version (supported: " + strconv.Itoa(SupportedVersion) + ")"
	if v, err := n.Int64(); err == nil {
		msg = "unsupported config version " + strconv.FormatInt(v, 10) + " (supported: " + strconv.Itoa(SupportedVersion) + ")"
	}
	r.iss.Add(display, yamlschema.Locate(doc.Body, []string{"version"}), "version", msg)
	return false
}

// flatten walks a validated config value and calls set for each leaf: scalars and
// lists. A boolean verify is the leaf verify.enabled.
func flatten(v any, path []string, set func(key string, path []string, v any)) {
	m, ok := v.(map[string]any)
	if !ok {
		if len(path) == 1 && path[0] == "verify" {
			set("verify.enabled", path, v)
			return
		}
		set(strings.Join(path, "."), path, v)
		return
	}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		flatten(m[k], append(slices.Clone(path), k), set)
	}
}

// expand replaces ${NAME} in every string of a user-tier value; unset names expand
// to the empty string.
func (r *resolver) expand(v any) any {
	switch t := v.(type) {
	case string:
		return envRef.ReplaceAllStringFunc(t, func(ref string) string {
			val, _ := r.in.LookupEnv(ref[2 : len(ref)-1])
			return val
		})
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = r.expand(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[k] = r.expand(e)
		}
		return out
	}
	return v
}

// resolvePaths makes the relative path values of l absolute against base.
func (r *resolver) resolvePaths(l layer, base string) {
	for _, k := range pathKeys {
		lf, ok := l[k]
		if !ok {
			continue
		}
		if s, ok := lf.val.(string); ok && s != "" {
			lf.val = absJoin(base, filepath.FromSlash(s))
			l[k] = lf
		}
	}
}

// filterProject applies the trust tiers to the project layer in place: untrusted
// keys are dropped, gate-weakening values (verification off, any timeout) are
// dropped, escaping paths are dropped, ${NAME} references are flagged, and fail_on
// and gated leaves (limits.*, verify.timeout, verify.max_concurrency,
// grade.f_threshold_usd_per_day) are
// taken out and returned (tighten and applyGated apply them after every trusted
// layer).
func (r *resolver) filterProject(l layer) (failOn, gated layer) {
	failOn, gated = layer{}, layer{}
	for _, k := range slices.Sorted(maps.Keys(l)) {
		lf := l[k]
		switch {
		case untrusted(k):
			r.warn(model.CodeUntrustedConfigKey, lf, DetailProjectTier)
			delete(l, k)
			continue
		case k == "timeout" || (k == "verify.enabled" && !asBool(lf.val)) || (k == "new_only" && asBool(lf.val)):
			r.warn(model.CodeUntrustedConfigKey, lf, DetailGateLoosening)
			delete(l, k)
			continue
		case strings.HasPrefix(k, "fail_on."):
			failOn[k] = lf
			delete(l, k)
			continue
		case gateDirection(k) != 0:
			gated[k] = lf
			delete(l, k)
			continue
		}
		if hasEnvRef(lf.val) {
			r.warn(model.CodeUntrustedConfigKey, lf, DetailEnvReference)
		}
		if !slices.Contains(projectPathKeys, k) {
			continue
		}
		p, _ := lf.val.(string)
		native := filepath.FromSlash(p)
		if !filepath.IsLocal(native) {
			detail := DetailParentTraversal
			if filepath.IsAbs(native) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) || filepath.VolumeName(native) != "" {
				detail = DetailAbsolutePath
			}
			r.warn(model.CodeConfigPathOutsideRoot, lf, detail)
			delete(l, k)
			continue
		}
		lf.val = filepath.Join(r.root, native)
		l[k] = lf
	}
	return failOn, gated
}

func hasEnvRef(v any) bool {
	switch t := v.(type) {
	case string:
		return envRef.MatchString(t)
	case []any:
		return slices.ContainsFunc(t, hasEnvRef)
	}
	return false
}

// apply sets the field of key from a validated leaf.
func (r *resolver) apply(res *Resolved, l leaf) {
	switch l.key {
	case "version":
	case "verify.enabled":
		res.Verify.Enabled = asBool(l.val)
	case "verify.max_concurrency":
		res.Verify.MaxConcurrency = r.asInt(l)
	case "verify.timeout":
		res.Verify.Timeout = r.asDuration(l)
	case "fail_on.status":
		res.FailOn.Statuses = asStatuses(l.val)
	case "fail_on.min_dollars_at_risk":
		res.FailOn.MinDollarsAtRisk = r.asFloat(l)
	case "fail_on.warnings":
		res.FailOn.Warnings = asStrings(l.val)
	case "ignore_file", "baseline", "import.gitleaks", "import.trufflehog", "custom_detectors":
		res.Paths[l.key] = Path{Path: asString(l.val), Tier: l.tier}
	case "alerts.slack_webhook_env":
		res.Alerts.SlackWebhookEnv = asString(l.val)
	case "alerts.teams_webhook_env":
		res.Alerts.TeamsWebhookEnv = asString(l.val)
	case "alerts.webhook.url_env":
		res.Alerts.WebhookURLEnv = asString(l.val)
	case "alerts.on.status":
		res.Alerts.OnStatuses = asStatuses(l.val)
	case "alerts.timeout":
		res.Alerts.Timeout = r.asDuration(l)
	case "network.https_proxy":
		res.Network.HTTPSProxy = asString(l.val)
	case "network.no_proxy":
		res.Network.NoProxy = asString(l.val)
	case "network.allow_hosts":
		res.Network.AllowHosts = asStrings(l.val)
	case "network.ca_bundle":
		// Read once after every layer is applied.
	case "grade.f_threshold_usd_per_day":
		res.Grade.FThresholdUSDPerDay = r.asFloat(l)
	case "hook.mode":
		res.Hook.Mode = asString(l.val)
	case "hook.on_error":
		res.Hook.OnError = asString(l.val)
	case "hook.session_scan":
		res.Hook.SessionScan = asBool(l.val)
	case "ping":
		res.Ping = asBool(l.val)
	case "new_only":
		res.NewOnly = asBool(l.val)
	case "timeout":
		res.Timeout = r.asDuration(l)
	case "limits.max_file_bytes":
		res.Limits.MaxFileBytes = int64(r.asInt(l))
	case "limits.archive_max_bytes":
		res.Limits.ArchiveMaxBytes = int64(r.asInt(l))
	case "limits.archive_max_depth":
		res.Limits.ArchiveMaxDepth = r.asInt(l)
	case "limits.archive_max_entries":
		res.Limits.ArchiveMaxEntries = r.asInt(l)
	case "limits.decode_max_depth":
		res.Limits.DecodeMaxDepth = r.asInt(l)
	default:
		// The schema is closed, so this is a key the schema has and apply lacks.
		r.issue(l, "key is not supported by this version")
	}
}

// tighten applies the project fail_on after every trusted layer: statuses and
// warnings are unioned with the trusted lists and the minimum is the lower one. A
// project value that would loosen the policy (a trusted item missing from its list,
// or a higher minimum) gives a warning at its key; its additions still apply.
func (r *resolver) tighten(res *Resolved, project layer) {
	if l, ok := project["fail_on.status"]; ok {
		p := asStatuses(l.val)
		var loose bool
		res.FailOn.Statuses, loose = union(res.FailOn.Statuses, p)
		if loose {
			r.warn(model.CodeUntrustedConfigKey, l, DetailFailOnLoosening)
		}
	}
	if l, ok := project["fail_on.warnings"]; ok {
		p := asStrings(l.val)
		var loose bool
		res.FailOn.Warnings, loose = union(res.FailOn.Warnings, p)
		if loose {
			r.warn(model.CodeUntrustedConfigKey, l, DetailFailOnLoosening)
		}
	}
	if l, ok := project["fail_on.min_dollars_at_risk"]; ok {
		if p := r.asFloat(l); p > res.FailOn.MinDollarsAtRisk {
			r.warn(model.CodeUntrustedConfigKey, l, DetailFailOnLoosening)
		} else {
			res.FailOn.MinDollarsAtRisk = p
		}
	}
}

// union returns trusted followed by the items of project it lacks, and whether
// project lacks any trusted item.
func union[T comparable](trusted, project []T) ([]T, bool) {
	out := slices.Clone(trusted)
	loose := false
	for _, t := range trusted {
		if !slices.Contains(project, t) {
			loose = true
		}
	}
	for _, p := range project {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	if out == nil {
		out = []T{}
	}
	return out, loose
}

// gateDirection says which way a project value of key may move the trusted value:
// +1 only up (limits.*, verify.timeout: a smaller value would let a repository hide
// files or cut verification short), -1 only down (grade.f_threshold_usd_per_day: a
// higher threshold would soften the grade; verify.max_concurrency: more parallel
// calls can push live keys into rate-limited) and 0 for a key that is not gated.
func gateDirection(key string) int {
	switch {
	case strings.HasPrefix(key, "limits."), key == "verify.timeout":
		return 1
	case key == "grade.f_threshold_usd_per_day", key == "verify.max_concurrency":
		return -1
	}
	return 0
}

// applyGated applies the gated project values after every trusted layer: a value
// that moves the trusted one in its allowed direction replaces it; a value that
// moves it the other way, or raises a limit above its project cap, is ignored with
// a warning at its key.
func (r *resolver) applyGated(res *Resolved, project layer) {
	for _, k := range slices.Sorted(maps.Keys(project)) {
		l := project[k]
		v := r.gatedValue(l)
		c := cmp.Compare(v, currentValue(res, k)) * gateDirection(k)
		limit, capped := projectLimitCap[k]
		switch {
		case c < 0:
			r.warn(model.CodeUntrustedConfigKey, l, DetailGateLoosening)
		case c > 0 && capped && v > float64(limit):
			r.warn(model.CodeUntrustedConfigKey, l, DetailProjectLimitCap)
		case c > 0:
			r.apply(res, l)
		}
	}
}

// gatedValue reads a gated project leaf in the unit currentValue uses.
func (r *resolver) gatedValue(l leaf) float64 {
	switch l.key {
	case "verify.timeout":
		return float64(r.asDuration(l))
	case "grade.f_threshold_usd_per_day":
		return r.asFloat(l)
	}
	return float64(r.asInt(l)) // limits.*, verify.max_concurrency
}

// currentValue returns the current value of a gated key. Limits are bounded by the
// schema (at most 4 GiB) and durations by int64, so float64 compares them exactly
// enough to order them.
func currentValue(res *Resolved, key string) float64 {
	switch key {
	case "limits.max_file_bytes":
		return float64(res.Limits.MaxFileBytes)
	case "limits.archive_max_bytes":
		return float64(res.Limits.ArchiveMaxBytes)
	case "limits.archive_max_depth":
		return float64(res.Limits.ArchiveMaxDepth)
	case "limits.archive_max_entries":
		return float64(res.Limits.ArchiveMaxEntries)
	case "limits.decode_max_depth":
		return float64(res.Limits.DecodeMaxDepth)
	case "verify.timeout":
		return float64(res.Verify.Timeout)
	case "verify.max_concurrency":
		return float64(res.Verify.MaxConcurrency)
	case "grade.f_threshold_usd_per_day":
		return res.Grade.FThresholdUSDPerDay
	}
	return 0
}

// readCABundle reads network.ca_bundle (trusted tiers only) into the PEM bytes.
func (r *resolver) readCABundle(res *Resolved, l leaf) {
	path := asString(l.val)
	if path == "" {
		return
	}
	data, err := r.in.ReadFile(path)
	if err != nil || len(data) > maxCABundle {
		r.issue(l, "file cannot be read")
		return
	}
	res.Network.CABundle = data
}

// issue records a problem with leaf l.
func (r *resolver) issue(l leaf, msg string) {
	r.iss = append(r.iss, yamlschema.Issue{File: l.file, Line: l.line, Field: l.key, Message: msg})
}

func asBool(v any) bool     { b, _ := v.(bool); return b }
func asString(v any) string { s, _ := v.(string); return s }
func asStrings(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))
	for _, it := range items {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func asStatuses(v any) []model.Status {
	ss := asStrings(v)
	out := make([]model.Status, len(ss))
	for i, s := range ss {
		out[i] = model.Status(s)
	}
	return out
}

// asInt reads an integer key. An integral float (8.0, 1e3) is that integer.
func (r *resolver) asInt(l leaf) int {
	n, _ := l.val.(json.Number)
	v, ok := integral(string(n))
	if !ok || v > math.MaxInt || v < math.MinInt {
		r.issue(l, "value is out of range")
		return 0
	}
	return int(v)
}

// decimalNumber is a plain decimal number: no fraction form (64/1), no base prefix
// (0x40), no underscores.
var decimalNumber = regexp.MustCompile(`^[+-]?[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

// integral parses s as a decimal number with no fractional part that fits in an
// int64.
func integral(s string) (int64, bool) {
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		return v, true
	}
	if !decimalNumber.MatchString(s) {
		return 0, false
	}
	rat, ok := new(big.Rat).SetString(s)
	if !ok || !rat.IsInt() || !rat.Num().IsInt64() {
		return 0, false
	}
	return rat.Num().Int64(), true
}

func (r *resolver) asFloat(l leaf) float64 {
	n, _ := l.val.(json.Number)
	v, err := n.Float64()
	if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
		r.issue(l, "value is out of range")
		return 0
	}
	return v
}

func (r *resolver) asDuration(l leaf) time.Duration {
	d, err := time.ParseDuration(asString(l.val))
	if err != nil {
		r.issue(l, "value must be a valid duration")
		return 0
	}
	return d
}

// toInstance turns a Go value tree into the JSON Schema instance form.
func toInstance(v any) (any, bool) {
	js, err := json.Marshal(v)
	if err != nil {
		return nil, false
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(js))
	return inst, err == nil
}
