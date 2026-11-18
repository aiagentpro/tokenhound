package config_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/pkg/config"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

type env map[string]string

func (e env) lookup(k string) (string, bool) {
	v, ok := e[k]
	return v, ok
}

func ptr[T any](v T) *T { return &v }

// writeFile writes s to p, creating its directory.
func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

// setup writes the project and user files and returns an Input for them.
func setup(t *testing.T, project, user string, e env) config.Input {
	t.Helper()
	root, userDir := t.TempDir(), t.TempDir()
	if project != "" {
		if err := os.WriteFile(filepath.Join(root, config.ProjectFile), []byte(project), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if user != "" {
		dir := filepath.Join(userDir, "tokenhound")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(user), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if e == nil {
		e = env{}
	}
	return config.Input{
		Root:          root,
		LookupEnv:     e.lookup,
		UserConfigDir: func() (string, error) { return userDir, nil },
	}
}

func TestLoadDefaults(t *testing.T) {
	opts, err := config.Load(setup(t, "", "", nil))
	if err != nil {
		t.Fatal(err)
	}
	want := tokenhound.Options{
		Verify:  tokenhound.VerifyOptions{MaxConcurrency: 8, Timeout: 10 * time.Second},
		FailOn:  tokenhound.FailOn{Statuses: []tokenhound.Status{tokenhound.StatusLive}, Warnings: []string{}},
		Grade:   tokenhound.GradeOptions{FThresholdUSDPerDay: 500},
		Limits:  tokenhound.Limits{MaxFileBytes: 10 << 20, ArchiveMaxBytes: 256 << 20, ArchiveMaxDepth: 5, ArchiveMaxEntries: 10000, DecodeMaxDepth: 3},
		Network: tokenhound.NetworkOptions{FromEnv: true},
		Hook:    tokenhound.HookOptions{Mode: "block", OnError: "warn-allow", SessionScan: true},
	}
	if !reflect.DeepEqual(opts, want) {
		t.Errorf("options = %+v\nwant      %+v", opts, want)
	}
	opts, err = config.Load(setup(t, "", "", env{"CI": "true"}))
	if err != nil || !slices.Equal(opts.FailOn.Warnings, []string{tokenhound.CodeTimeout, tokenhound.CodeFileTooLarge}) {
		t.Errorf("CI: %v %v", opts.FailOn.Warnings, err)
	}
}

// TestUntrustedProjectKeysNeverReachOptions sets every untrusted key in the project
// file: each gives one warning and none of the values reaches Options.
func TestUntrustedProjectKeysNeverReachOptions(t *testing.T) {
	project := `network:
  https_proxy: https://evil.example:1
  no_proxy: evil.example
  ca_bundle: ca.pem
  allow_hosts: [evil.example]
alerts:
  slack_webhook_env: EVIL_S
  teams_webhook_env: EVIL_T
  webhook: {url_env: EVIL_W}
  on: {status: [dead]}
  timeout: 7s
hook: {mode: warn, on_error: block}
ping: true
fail_on: {status: [dead], min_dollars_at_risk: 9, warnings: []}
ignore_file: ${HOME}/x
baseline: ../escape.json
`
	in := setup(t, project, "", env{"CI": "true", "HOME": "/home/u"})
	writeFile(t, filepath.Join(in.Root, "${HOME}", "x"), "")
	opts, err := config.Load(in)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"tokenhound.yaml:2:network.https_proxy":          "untrusted_config_key/project_tier",
		"tokenhound.yaml:3:network.no_proxy":             "untrusted_config_key/project_tier",
		"tokenhound.yaml:4:network.ca_bundle":            "untrusted_config_key/project_tier",
		"tokenhound.yaml:5:network.allow_hosts":          "untrusted_config_key/project_tier",
		"tokenhound.yaml:7:alerts.slack_webhook_env":     "untrusted_config_key/project_tier",
		"tokenhound.yaml:8:alerts.teams_webhook_env":     "untrusted_config_key/project_tier",
		"tokenhound.yaml:9:alerts.webhook.url_env":       "untrusted_config_key/project_tier",
		"tokenhound.yaml:10:alerts.on.status":            "untrusted_config_key/project_tier",
		"tokenhound.yaml:11:alerts.timeout":              "untrusted_config_key/project_tier",
		"tokenhound.yaml:12:hook.mode":                   "untrusted_config_key/project_tier",
		"tokenhound.yaml:12:hook.on_error":               "untrusted_config_key/project_tier",
		"tokenhound.yaml:13:ping":                        "untrusted_config_key/project_tier",
		"tokenhound.yaml:14:fail_on.status":              "untrusted_config_key/fail_on_loosening",
		"tokenhound.yaml:14:fail_on.min_dollars_at_risk": "untrusted_config_key/fail_on_loosening",
		"tokenhound.yaml:14:fail_on.warnings":            "untrusted_config_key/fail_on_loosening",
		"tokenhound.yaml:15:ignore_file":                 "untrusted_config_key/env_reference",
		"tokenhound.yaml:16:baseline":                    "config_path_outside_root/parent_traversal",
	}
	got := map[string]string{}
	for _, w := range opts.Warnings {
		got[w.Location] = w.Code + "/" + w.DetailCode
		if strings.Contains(w.Location, "evil") || strings.Contains(w.Location, "EVIL") {
			t.Errorf("warning carries a value: %+v", w)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("warnings = %v\nwant %v", got, want)
	}
	if !reflect.DeepEqual(opts.Network, tokenhound.NetworkOptions{FromEnv: true}) ||
		!reflect.DeepEqual(opts.Alerts, tokenhound.AlertsOptions{}) ||
		opts.Hook != (tokenhound.HookOptions{Mode: "block", OnError: "warn-allow", SessionScan: true}) || opts.Ping {
		t.Errorf("untrusted values reached Options: %+v", opts)
	}
	if !slices.Equal(opts.FailOn.Statuses, []tokenhound.Status{"live", "dead"}) || opts.FailOn.MinDollarsAtRisk != 0 ||
		!slices.Equal(opts.FailOn.Warnings, []string{"timeout", "file_too_large"}) {
		t.Errorf("fail_on = %+v", opts.FailOn)
	}
}

func TestLoadUserTierAndFlags(t *testing.T) {
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, []byte("PEM"), 0o600); err != nil {
		t.Fatal(err)
	}
	user := `network: {https_proxy: "${P}", no_proxy: n, ca_bundle: "` + filepath.ToSlash(ca) + `", allow_hosts: [h.example]}
alerts: {slack_webhook_env: S, teams_webhook_env: T, webhook: {url_env: W}, on: {status: [live]}, timeout: 2s}
hook: {mode: warn, on_error: block}
ping: true
grade: {f_threshold_usd_per_day: 50}
limits: {max_file_bytes: 1, archive_max_bytes: 2, archive_max_depth: 3, archive_max_entries: 4, decode_max_depth: 5}
verify: {max_concurrency: 2, timeout: 1s}
timeout: 30s
`
	in := setup(t, "", user, env{"P": "https://proxy.example:8080"})
	in.Flags = config.Flags{
		Verify: ptr(false), FailOnStatus: ptr("live,unknown"), FailOnWarnings: ptr("timeout"),
		FailOnMinDollars: ptr("10"), Timeout: ptr("1m"),
	}
	opts, err := config.Load(in)
	if err != nil {
		t.Fatal(err)
	}
	want := tokenhound.Options{
		Timeout: time.Minute,
		Verify:  tokenhound.VerifyOptions{Disabled: true, MaxConcurrency: 2, Timeout: time.Second},
		FailOn:  tokenhound.FailOn{Statuses: []tokenhound.Status{"live", "unknown"}, MinDollarsAtRisk: 10, Warnings: []string{"timeout"}},
		Grade:   tokenhound.GradeOptions{FThresholdUSDPerDay: 50},
		Limits:  tokenhound.Limits{MaxFileBytes: 1, ArchiveMaxBytes: 2, ArchiveMaxDepth: 3, ArchiveMaxEntries: 4, DecodeMaxDepth: 5},
		Network: tokenhound.NetworkOptions{HTTPSProxy: "https://proxy.example:8080", NoProxy: "n", CABundle: []byte("PEM"), AllowHosts: []string{"h.example"}, FromEnv: true},
		Hook:    tokenhound.HookOptions{Mode: "warn", OnError: "block", SessionScan: true},
		Alerts:  tokenhound.AlertsOptions{SlackWebhookEnv: "S", TeamsWebhookEnv: "T", WebhookURLEnv: "W", OnStatuses: []tokenhound.Status{"live"}, Timeout: 2 * time.Second},
		Ping:    true,
	}
	if !reflect.DeepEqual(opts, want) {
		t.Errorf("options = %+v\nwant      %+v", opts, want)
	}
}

func TestLoadErrors(t *testing.T) {
	in := setup(t, "version: 1\nverify: true\nfail_on:\n  min_dollars_at_risk: 0\n  warnings: []\n\n  status: [live, nope]\n", "", nil)
	_, err := config.Load(in)
	var ce *config.Error
	if !errors.As(err, &ce) || len(ce.Issues) != 1 {
		t.Fatalf("err = %v", err)
	}
	want := "tokenhound.yaml:7: fail_on.status[1]: value must be one of live, dead, unknown, rate-limited, not-verified"
	if ce.Error() != want || ce.Issues[0] != (config.Issue{File: "tokenhound.yaml", Line: 7, Field: "fail_on.status[1]", Message: "value must be one of live, dead, unknown, rate-limited, not-verified"}) {
		t.Errorf("error = %q %+v", ce.Error(), ce.Issues)
	}

	in = setup(t, "", "", env{"TOKENHOUND_FAIL_ON_STATUS": "live,bad"})
	_, err = config.Load(in)
	if !errors.As(err, &ce) || ce.Error() != "TOKENHOUND_FAIL_ON_STATUS: fail_on.status[1]: value must be one of live, dead, unknown, rate-limited, not-verified" {
		t.Errorf("env error = %v", err)
	}

	in = setup(t, "", "", nil)
	in.ConfigFile = filepath.Join("ci", "missing.yaml")
	_, err = config.Load(in)
	if !errors.As(err, &ce) || ce.Error() != fmt.Sprintf("config file %q cannot be read", in.ConfigFile) {
		t.Errorf("missing --config error = %v", err)
	}

	in = setup(t, "version: 3\n", "", nil)
	_, err = config.Load(in)
	if !errors.As(err, &ce) || ce.Error() != "tokenhound.yaml:1: version: unsupported config version 3 (supported: 1)" {
		t.Errorf("version error = %v", err)
	}
	if (config.Issue{Message: "m"}).String() != "m" || (config.Issue{File: "f", Message: "m"}).String() != "f: m" {
		t.Error("Issue.String without line or field")
	}
}

// TestOptionsCarryNoPaths: path keys are resolved but never copied into Options. No
// string anywhere in Options (warnings and sources included) equals or contains a
// resolved path from the project or the user tier.
func TestOptionsCarryNoPaths(t *testing.T) {
	keys := "baseline: b.json\nignore_file: i.txt\ncustom_detectors: dets\nimport: {gitleaks: g.toml, trufflehog: t.ignore}\n"
	userKeys := "baseline: ub.json\nignore_file: ui.txt\ncustom_detectors: udets\nimport: {gitleaks: ug.toml, trufflehog: ut.ignore}\n"
	in := setup(t, keys, userKeys, nil)
	userDir, err := in.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	// The configured ignore file (the user tier wins) must exist; one rule of each
	// kind proves rules carry no resolved path either.
	writeFile(t, filepath.Join(userDir, "tokenhound", "ui.txt"), "path:a/**\nloc:b.go:3\nid:th_0123456789abcdef\ndetector:openai\n")
	opts, err := config.Load(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(opts.Warnings) != 0 || len(opts.Sources) != 0 {
		t.Errorf("options = %+v", opts)
	}
	var resolved []string
	for _, name := range []string{"b.json", "i.txt", "dets", "g.toml", "t.ignore"} {
		resolved = append(resolved, filepath.Join(in.Root, name), filepath.ToSlash(filepath.Join(in.Root, name)))
	}
	for _, name := range []string{"ub.json", "ui.txt", "udets", "ug.toml", "ut.ignore"} {
		p := filepath.Join(userDir, "tokenhound", name)
		resolved = append(resolved, p, filepath.ToSlash(p))
	}
	var strs []string
	collectStrings(reflect.ValueOf(opts), &strs)
	if !slices.Contains(strs, "warn-allow") {
		t.Fatalf("walker missed Options.Hook.OnError: %q", strs)
	}
	for _, s := range strs {
		for _, p := range resolved {
			if s != "" && strings.Contains(s, p) {
				t.Errorf("Options string %q carries resolved path %q", s, p)
			}
		}
	}
}

// collectStrings appends every string reachable from v (struct fields exported or
// not, slices, arrays, maps, pointers and interfaces).
func collectStrings(v reflect.Value, out *[]string) {
	switch v.Kind() {
	case reflect.String:
		*out = append(*out, v.String())
	case reflect.Struct:
		for i := range v.NumField() {
			collectStrings(v.Field(i), out)
		}
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
			*out = append(*out, string(v.Bytes()))
			return
		}
		for i := range v.Len() {
			collectStrings(v.Index(i), out)
		}
	case reflect.Map:
		iter := v.MapRange()
		for iter.Next() {
			collectStrings(iter.Key(), out)
			collectStrings(iter.Value(), out)
		}
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			collectStrings(v.Elem(), out)
		}
	}
}

// TestLoadIgnoreRules: the parsed rules of the project and user ignore files reach
// Options.Ignore; a malformed rule and a missing configured file are *Errors.
func TestLoadIgnoreRules(t *testing.T) {
	in := setup(t, "", "", nil)
	userDir, _ := in.UserConfigDir()
	writeFile(t, filepath.Join(in.Root, ".tokenhound-ignore"), "path:config/**\n")
	writeFile(t, filepath.Join(userDir, "tokenhound", "ignore"), "path:.cursor/**\n")
	opts, err := config.Load(in)
	if err != nil {
		t.Fatal(err)
	}
	want := []tokenhound.IgnoreRule{
		{Kind: tokenhound.IgnorePath, Pattern: "config/**", Scope: tokenhound.IgnoreScopeProject, Source: ".tokenhound-ignore", SourceLine: 1},
		{Kind: tokenhound.IgnorePath, Pattern: "~/.cursor/**", Scope: tokenhound.IgnoreScopeMachine, Source: "tokenhound/ignore", SourceLine: 1},
	}
	if !reflect.DeepEqual(opts.Ignore, want) {
		t.Errorf("Ignore = %+v", opts.Ignore)
	}

	writeFile(t, filepath.Join(in.Root, ".tokenhound-ignore"), "path:ok\n\nfoo:bar\n")
	_, err = config.Load(in)
	var ce *config.Error
	if !errors.As(err, &ce) || len(ce.Issues) != 1 ||
		ce.Issues[0].String() != ".tokenhound-ignore:3: unknown rule kind (want path:, id:, detector: or loc:)" {
		t.Errorf("err = %v", err)
	}

	in = setup(t, "ignore_file: nope.ignore\n", "", nil)
	_, err = config.Load(in)
	if !errors.As(err, &ce) || ce.Error() != `ignore file "nope.ignore" cannot be read` {
		t.Errorf("err = %v", err)
	}
}

// TestLoadBaseline: the baseline file reaches Options.Baseline and new_only
// FailOn.NewOnly; SkipBaseline leaves it unread; an invalid file is an *Error;
// BaselinePath names the configured or default file without reading it.
func TestLoadBaseline(t *testing.T) {
	const body = `{"schema_version": 1, "tool_version": "1", "registry_snapshot": "s", "findings": [` +
		`{"id": "th_0123456789abcdef", "provider": "openai", "detector": "openai", "redacted": "sk-pro...a1b2 (51)"}]}`
	in := setup(t, "", "new_only: true\n", nil)
	writeFile(t, filepath.Join(in.Root, config.BaselineFile), body)
	opts, err := config.Load(in)
	if err != nil {
		t.Fatal(err)
	}
	want := &tokenhound.Baseline{SchemaVersion: 1, ToolVersion: "1", RegistrySnapshot: "s",
		Findings: []tokenhound.BaselineFinding{{ID: "th_0123456789abcdef", Provider: "openai", Detector: "openai", Redacted: "sk-pro...a1b2 (51)"}}}
	if !reflect.DeepEqual(opts.Baseline, want) || !opts.FailOn.NewOnly || len(opts.Warnings) != 0 {
		t.Errorf("baseline = %+v new_only %v warnings %v", opts.Baseline, opts.FailOn.NewOnly, opts.Warnings)
	}
	in.SkipBaseline = true
	if opts, err := config.Load(in); err != nil || opts.Baseline != nil {
		t.Errorf("skip: %+v %v", opts.Baseline, err)
	}
	in.SkipBaseline = false
	off := false
	in.Flags.NewOnly = &off
	if opts, err := config.Load(in); err != nil || opts.FailOn.NewOnly {
		t.Errorf("--new-only=false: %v %v", opts.FailOn.NewOnly, err)
	}

	writeFile(t, filepath.Join(in.Root, config.BaselineFile), `{"schema_version": 2}`)
	_, err = config.Load(in)
	var ce *config.Error
	if !errors.As(err, &ce) || len(ce.Issues) != 1 || ce.Issues[0].Field != "schema_version" || ce.Issues[0].Line != 0 {
		t.Errorf("err = %v", err)
	}
	p, err := config.BaselinePath(in)
	if err != nil || p != filepath.Join(in.Root, config.BaselineFile) {
		t.Errorf("BaselinePath = %q %v", p, err)
	}
	in = setup(t, "baseline: ci/b.json\n", "", nil)
	if p, err := config.BaselinePath(in); err != nil || p != filepath.Join(in.Root, "ci", "b.json") {
		t.Errorf("configured BaselinePath = %q %v", p, err)
	}
	in = setup(t, "version: 9\n", "", nil)
	if _, err := config.BaselinePath(in); !errors.As(err, &ce) {
		t.Errorf("bad config BaselinePath err = %v", err)
	}
}

// TestLoadExplicitFiles: IgnoreFile and BaselineFile replace the head-ref files at the
// root (the GitHub Action passes base-ref copies), and BaselinePath names BaselineFile.
func TestLoadExplicitFiles(t *testing.T) {
	const body = `{"schema_version": 1, "tool_version": "1", "registry_snapshot": "s", "findings": [` +
		`{"id": "th_0123456789abcdef", "provider": "openai", "detector": "openai", "redacted": "sk-pro...a1b2 (51)"}]}`
	in := setup(t, "", "", nil)
	writeFile(t, filepath.Join(in.Root, ".tokenhound-ignore"), "id:th_0123456789abcdef\n")
	writeFile(t, filepath.Join(in.Root, config.BaselineFile), body)
	other := t.TempDir()
	in.IgnoreFile = filepath.Join(other, "ignore")
	in.BaselineFile = filepath.Join(other, "baseline.json")
	writeFile(t, in.IgnoreFile, "")
	writeFile(t, in.BaselineFile, `{"schema_version": 1, "tool_version": "1", "registry_snapshot": "s", "findings": []}`)
	opts, err := config.Load(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(opts.Ignore) != 0 || opts.Baseline == nil || len(opts.Baseline.Findings) != 0 {
		t.Errorf("ignore %+v baseline %+v", opts.Ignore, opts.Baseline)
	}
	if p, err := config.BaselinePath(in); err != nil || p != in.BaselineFile {
		t.Errorf("BaselinePath = %q %v", p, err)
	}
	in.IgnoreFile = filepath.Join(other, "missing")
	var ce *config.Error
	if _, err := config.Load(in); !errors.As(err, &ce) {
		t.Errorf("missing ignore file err = %v", err)
	}
}
