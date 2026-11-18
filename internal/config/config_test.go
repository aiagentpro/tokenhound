package config

import (
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/docs/schema"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// env is a fake environment.
type env map[string]string

func (e env) lookup(k string) (string, bool) {
	v, ok := e[k]
	return v, ok
}

// fixture is one hermetic Resolve call: project files under a root, an optional user
// file, an environment and flags.
type fixture struct {
	project string // tokenhound.yaml at the root ("" = none)
	user    string // user config.yaml ("" = none)
	env     env
	flags   Flags
	config  string            // Input.ConfigFile
	files   map[string]string // extra files relative to the root
	// userFiles are extra files relative to the user config directory.
	userFiles map[string]string
	read      func(string) ([]byte, error)
	// ignoreFile and baselineFile are Input.IgnoreFile and Input.BaselineFile.
	ignoreFile, baselineFile string
	// userOnly is Input.UserOnly.
	userOnly bool
}

type outcome struct {
	res   Resolved
	warns []model.Warning
	err   error
	root  string
	user  string // user config dir
}

func (f fixture) run(t *testing.T) outcome {
	t.Helper()
	root := t.TempDir()
	userDir := t.TempDir()
	write := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if f.project != "" {
		write(filepath.Join(root, ProjectFile), f.project)
	}
	if f.user != "" {
		write(filepath.Join(userDir, filepath.FromSlash(UserFile)), f.user)
	}
	for name, s := range f.files {
		write(filepath.Join(root, filepath.FromSlash(name)), s)
	}
	for name, s := range f.userFiles {
		write(filepath.Join(userDir, filepath.FromSlash(name)), s)
	}
	if f.env == nil {
		f.env = env{}
	}
	res, warns, err := Resolve(Input{
		Root:          root,
		ConfigFile:    f.config,
		Flags:         f.flags,
		LookupEnv:     f.env.lookup,
		UserConfigDir: func() (string, error) { return userDir, nil },
		ReadFile:      f.read,
		Cwd:           root,
		IgnoreFile:    f.ignoreFile,
		BaselineFile:  f.baselineFile,
		UserOnly:      f.userOnly,
	})
	return outcome{res: res, warns: warns, err: err, root: root, user: userDir}
}

func (o outcome) mustOK(t *testing.T) outcome {
	t.Helper()
	if o.err != nil {
		t.Fatalf("Resolve error:\n%v", o.err)
	}
	return o
}

// issues returns the error lines of a failed Resolve.
func (o outcome) issues(t *testing.T) []string {
	t.Helper()
	var ce *Error
	if !errors.As(o.err, &ce) {
		t.Fatalf("error = %v, want *Error", o.err)
	}
	return strings.Split(ce.Error(), "\n")
}

func locations(ws []model.Warning) []string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = w.Code + " " + w.Location + " " + w.DetailCode
	}
	slices.Sort(out)
	return out
}

func ptr[T any](v T) *T { return &v }

func prdExample(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "prd-example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDefaults(t *testing.T) {
	o := fixture{}.run(t).mustOK(t)
	want := Defaults(false)
	if !reflect.DeepEqual(o.res, want) || len(o.warns) != 0 {
		t.Errorf("res = %+v, warns = %v", o.res, o.warns)
	}
	if !o.res.Verify.Enabled || o.res.Verify.MaxConcurrency != 8 || o.res.Verify.Timeout != 10*time.Second ||
		!slices.Equal(o.res.FailOn.Statuses, []model.Status{model.StatusLive}) || len(o.res.FailOn.Warnings) != 0 ||
		o.res.Grade.FThresholdUSDPerDay != 500 || o.res.Limits.MaxFileBytes != 10<<20 || o.res.Limits.ArchiveMaxBytes != 256<<20 ||
		o.res.Limits.ArchiveMaxDepth != 5 || o.res.Limits.ArchiveMaxEntries != 10000 || o.res.Limits.DecodeMaxDepth != 3 ||
		o.res.Hook != (Hook{Mode: "block", OnError: "warn-allow", SessionScan: true}) || o.res.Ping || o.res.Timeout != 0 {
		t.Errorf("defaults = %+v", o.res)
	}
}

func TestCIDefault(t *testing.T) {
	for _, v := range []string{"true", "TRUE", "True"} {
		o := fixture{env: env{"CI": v}}.run(t).mustOK(t)
		if !slices.Equal(o.res.FailOn.Warnings, []string{model.CodeTimeout, model.CodeFileTooLarge}) {
			t.Errorf("CI=%s: warnings = %v", v, o.res.FailOn.Warnings)
		}
	}
	for _, v := range []string{"false", "1", ""} {
		o := fixture{env: env{"CI": v}}.run(t).mustOK(t)
		if len(o.res.FailOn.Warnings) != 0 {
			t.Errorf("CI=%q: warnings = %v", v, o.res.FailOn.Warnings)
		}
	}
}

func TestPRDExampleProjectTier(t *testing.T) {
	o := fixture{project: prdExample(t), env: env{"HTTPS_PROXY": "https://p:8080"}, files: map[string]string{IgnoreFile: ""}}.run(t).mustOK(t)
	want := []string{
		"untrusted_config_key tokenhound.yaml:7:alerts.slack_webhook_env project_tier",
		"untrusted_config_key tokenhound.yaml:8:network.ca_bundle project_tier",
		"untrusted_config_key tokenhound.yaml:8:network.https_proxy project_tier",
	}
	if got := locations(o.warns); !slices.Equal(got, want) {
		t.Errorf("warnings = %v, want %v", got, want)
	}
	if !reflect.DeepEqual(o.res.Network, Network{}) || o.res.Alerts.SlackWebhookEnv != "" {
		t.Errorf("untrusted values reached the result: %+v %+v", o.res.Network, o.res.Alerts)
	}
	if !o.res.Verify.Enabled || !slices.Equal(o.res.FailOn.Statuses, []model.Status{model.StatusLive}) {
		t.Errorf("verify/fail_on = %+v %+v", o.res.Verify, o.res.FailOn)
	}
	wantPaths := map[string]string{
		"ignore_file":       ".tokenhound-ignore",
		"baseline":          ".tokenhound-baseline.json",
		"import.gitleaks":   ".gitleaks.toml",
		"import.trufflehog": ".trufflehog-ignore",
		"custom_detectors":  "detectors",
	}
	if len(o.res.Paths) != len(wantPaths) {
		t.Errorf("paths = %v", o.res.Paths)
	}
	for k, rel := range wantPaths {
		if got := o.res.Paths[k]; got != (Path{Path: filepath.Join(o.root, rel), Tier: TierProject}) {
			t.Errorf("path %s = %+v", k, got)
		}
	}
}

func TestPRDExampleUserTier(t *testing.T) {
	pem := []byte("-----BEGIN CERTIFICATE-----\nTEST\n-----END CERTIFICATE-----\n")
	var caPath string
	read := func(name string) ([]byte, error) {
		if filepath.Base(name) == "corp.pem" {
			caPath = name
			return pem, nil
		}
		return readBounded(name)
	}
	ign := map[string]string{"tokenhound/" + IgnoreFile: ""}
	o := fixture{user: prdExample(t), env: env{"HTTPS_PROXY": "https://p:8080"}, read: read, userFiles: ign}.run(t).mustOK(t)
	if len(o.warns) != 0 {
		t.Errorf("warnings = %v", o.warns)
	}
	if o.res.Network.HTTPSProxy != "https://p:8080" || string(o.res.Network.CABundle) != string(pem) {
		t.Errorf("network = %+v", o.res.Network)
	}
	// Absolute on POSIX; on Windows a rooted path without a volume resolves against
	// the user file's directory.
	if want := absJoin(filepath.Join(o.user, "tokenhound"), filepath.FromSlash("/etc/ssl/corp.pem")); caPath != want {
		t.Errorf("ca path = %q, want %q", caPath, want)
	}
	if o.res.Alerts.SlackWebhookEnv != "SLACK_WEBHOOK" {
		t.Errorf("alerts = %+v", o.res.Alerts)
	}
	if got := o.res.Paths["baseline"]; got != (Path{Path: filepath.Join(o.user, "tokenhound", ".tokenhound-baseline.json"), Tier: TierUser}) {
		t.Errorf("user baseline = %+v", got)
	}
	// Without the proxy variable the reference expands to empty.
	o = fixture{user: prdExample(t), read: read, userFiles: ign}.run(t).mustOK(t)
	if o.res.Network.HTTPSProxy != "" {
		t.Errorf("unset expands to %q", o.res.Network.HTTPSProxy)
	}
}

func TestEnvCABundleRelativeToCwd(t *testing.T) {
	root, cwd := t.TempDir(), t.TempDir()
	pem := []byte("-----BEGIN CERTIFICATE-----\nTEST\n-----END CERTIFICATE-----\n")
	if err := os.WriteFile(filepath.Join(cwd, "ca.pem"), pem, 0o600); err != nil {
		t.Fatal(err)
	}
	in := Input{
		Root:          root,
		Cwd:           cwd,
		LookupEnv:     env{"TOKENHOUND_NETWORK_CA_BUNDLE": "ca.pem"}.lookup,
		UserConfigDir: func() (string, error) { return "", nil },
	}
	res, warns, err := Resolve(in)
	if err != nil || len(warns) != 0 || string(res.Network.CABundle) != string(pem) {
		t.Fatalf("env CA bundle from cwd: %q %v %v", res.Network.CABundle, warns, err)
	}
	// The same name is not looked up under Root.
	in.Root, in.Cwd = cwd, root
	if _, _, err := Resolve(in); err == nil {
		t.Error("env CA bundle resolved against Root, want Cwd")
	}
}

func TestVersion(t *testing.T) {
	if o := (fixture{project: "verify: {max_concurrency: 3}\n"}).run(t).mustOK(t); o.res.Verify.MaxConcurrency != 3 {
		t.Error("missing version must mean 1")
	}
	fixture{project: "version: 1\n"}.run(t).mustOK(t)
	tests := []struct{ body, want string }{
		{"version: 2\n", "tokenhound.yaml:1: version: unsupported config version 2 (supported: 1)"},
		{"# c\nverify: true\nversion: 0\n", "tokenhound.yaml:3: version: unsupported config version 0 (supported: 1)"},
		{"version: 1.5\n", "tokenhound.yaml:1: version: unsupported config version (supported: 1)"},
		{"version: \"1\"\n", "tokenhound.yaml:1: version: value must be of type integer"},
	}
	for _, tt := range tests {
		got := fixture{project: tt.body}.run(t).issues(t)
		if !slices.Contains(got, tt.want) {
			t.Errorf("%q: issues = %q, want %q", tt.body, got, tt.want)
		}
	}
}

func TestSchemaErrorLine(t *testing.T) {
	body := "# TokenHound\nversion: 1\nverify:\n  enabled: true\n  max_concurrency: 4\nfail_on:\n  status: [live, nope]\n"
	got := fixture{project: body}.run(t).issues(t)
	want := []string{"tokenhound.yaml:7: fail_on.status[1]: value must be one of live, dead, unknown, rate-limited, not-verified"}
	if !slices.Equal(got, want) {
		t.Errorf("issues = %q, want %q", got, want)
	}
	got = fixture{project: "bogus: 1\nverify: {max_concurrency: 0}\nhook: {mode: loud}\n"}.run(t).issues(t)
	want = []string{
		"tokenhound.yaml:1: bogus: unknown field",
		"tokenhound.yaml:2: verify.max_concurrency: value must be >= 1",
		"tokenhound.yaml:3: hook.mode: value must be one of block, warn",
	}
	if !slices.Equal(got, want) {
		t.Errorf("issues = %q, want %q", got, want)
	}
}

func TestPrecedence(t *testing.T) {
	tests := []struct {
		name    string
		project string
		user    string
		env     env
		flags   Flags
		verify  bool
		maxFile int64
	}{
		{"defaults", "", "", nil, Flags{}, true, 10 << 20},
		{"project cannot weaken", "verify: false\nlimits: {max_file_bytes: 1}\n", "", nil, Flags{}, true, 10 << 20},
		{"project raises limit", "verify: true\nlimits: {max_file_bytes: 20971520}\n", "", nil, Flags{}, true, 20 << 20},
		{"user over project", "verify: false\nlimits: {max_file_bytes: 1}\n", "verify: true\nlimits: {max_file_bytes: 2}\n", nil, Flags{}, true, 2},
		{"project limit above user", "", "verify: false\nlimits: {max_file_bytes: 2}\n", nil, Flags{}, false, 2},
		{"project raises user limit", "limits: {max_file_bytes: 5}\n", "limits: {max_file_bytes: 2}\n", nil, Flags{}, true, 5},
		{"env over user", "verify: false\n", "verify: true\nlimits: {max_file_bytes: 2}\n",
			env{"TOKENHOUND_VERIFY": "false", "TOKENHOUND_LIMITS_MAX_FILE_BYTES": "3"}, Flags{}, false, 3},
		{"flag over env", "verify: false\n", "verify: true\n", env{"TOKENHOUND_VERIFY": "false"}, Flags{Verify: ptr(true)}, true, 10 << 20},
		{"no-verify flag", "", "verify: {enabled: true}\n", env{"TOKENHOUND_VERIFY": "1"}, Flags{Verify: ptr(false)}, false, 10 << 20},
		{"user object form", "", "verify: {enabled: false, max_concurrency: 2}\n", nil, Flags{}, false, 10 << 20},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := fixture{project: tt.project, user: tt.user, env: tt.env, flags: tt.flags}.run(t).mustOK(t)
			if o.res.Verify.Enabled != tt.verify || o.res.Limits.MaxFileBytes != tt.maxFile {
				t.Errorf("verify=%v max_file_bytes=%d, want %v %d", o.res.Verify.Enabled, o.res.Limits.MaxFileBytes, tt.verify, tt.maxFile)
			}
		})
	}
}

func TestEveryLayerEveryKey(t *testing.T) {
	user := `version: 1
verify: {enabled: false, max_concurrency: 3, timeout: 2s}
fail_on: {status: [dead], min_dollars_at_risk: 5, warnings: [read_failed]}
ignore_file: ign
baseline: /abs/base.json
import: {gitleaks: gl.toml, trufflehog: th}
custom_detectors: det
alerts:
  slack_webhook_env: S
  teams_webhook_env: T
  webhook: {url_env: W}
  on: {status: [live, unknown]}
  timeout: 3s
network: {https_proxy: "https://proxy:1", no_proxy: "${NP}", allow_hosts: [a.example, b.example]}
grade: {f_threshold_usd_per_day: 12.5}
hook: {mode: warn, on_error: block}
ping: true
timeout: 1m
limits: {max_file_bytes: 7, archive_max_bytes: 8, archive_max_depth: 2, archive_max_entries: 9, decode_max_depth: 1}
`
	o := fixture{user: user, env: env{"NP": "a.example"}, userFiles: map[string]string{"tokenhound/ign": ""}}.run(t).mustOK(t)
	r := o.res
	if r.Verify != (Verify{Enabled: false, MaxConcurrency: 3, Timeout: 2 * time.Second}) ||
		!slices.Equal(r.FailOn.Statuses, []model.Status{model.StatusDead}) || r.FailOn.MinDollarsAtRisk != 5 ||
		!slices.Equal(r.FailOn.Warnings, []string{"read_failed"}) ||
		r.Alerts.SlackWebhookEnv != "S" || r.Alerts.TeamsWebhookEnv != "T" || r.Alerts.WebhookURLEnv != "W" ||
		!slices.Equal(r.Alerts.OnStatuses, []model.Status{model.StatusLive, model.StatusUnknown}) || r.Alerts.Timeout != 3*time.Second ||
		r.Network.HTTPSProxy != "https://proxy:1" || r.Network.NoProxy != "a.example" || !slices.Equal(r.Network.AllowHosts, []string{"a.example", "b.example"}) ||
		r.Grade.FThresholdUSDPerDay != 12.5 || r.Hook != (Hook{Mode: "warn", OnError: "block", SessionScan: true}) || !r.Ping || r.Timeout != time.Minute ||
		r.Limits != (Limits{MaxFileBytes: 7, ArchiveMaxBytes: 8, ArchiveMaxDepth: 2, ArchiveMaxEntries: 9, DecodeMaxDepth: 1}) {
		t.Errorf("resolved = %+v", r)
	}
	if len(r.Paths) != 5 || r.Paths["import.gitleaks"].Tier != TierUser {
		t.Errorf("paths = %+v", r.Paths)
	}
	if got := r.Paths["baseline"].Path; got != filepath.Join(o.user, "tokenhound", filepath.FromSlash("/abs/base.json")) && got != filepath.Clean(filepath.FromSlash("/abs/base.json")) {
		t.Errorf("absolute user path = %q", got)
	}

	// Every environment variable.
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, []byte("PEM"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := env{
		"TOKENHOUND_VERIFY": "true", "TOKENHOUND_VERIFY_MAX_CONCURRENCY": "4", "TOKENHOUND_VERIFY_TIMEOUT": "5s",
		"TOKENHOUND_FAIL_ON_STATUS": "live, unknown", "TOKENHOUND_FAIL_ON_MIN_DOLLARS_AT_RISK": "2.5", "TOKENHOUND_FAIL_ON_WARNINGS": "",
		"TOKENHOUND_TIMEOUT": "90s", "TOKENHOUND_GRADE_F_THRESHOLD_USD_PER_DAY": "100", "TOKENHOUND_HOOK_MODE": "warn",
		"TOKENHOUND_HOOK_ON_ERROR": "block", "TOKENHOUND_PING": "0", "TOKENHOUND_NETWORK_HTTPS_PROXY": "https://e:1",
		"TOKENHOUND_NETWORK_NO_PROXY": "x", "TOKENHOUND_NETWORK_CA_BUNDLE": ca, "TOKENHOUND_NETWORK_ALLOW_HOSTS": "c.example",
		"TOKENHOUND_LIMITS_MAX_FILE_BYTES": "11", "TOKENHOUND_NEW_ONLY": "1", "TOKENHOUND_UNKNOWN": "ignored",
	}
	o = fixture{user: user, env: e, userFiles: map[string]string{"tokenhound/ign": ""}}.run(t).mustOK(t)
	r = o.res
	if r.Verify != (Verify{Enabled: true, MaxConcurrency: 4, Timeout: 5 * time.Second}) ||
		!slices.Equal(r.FailOn.Statuses, []model.Status{model.StatusLive, model.StatusUnknown}) || r.FailOn.MinDollarsAtRisk != 2.5 ||
		r.FailOn.Warnings == nil || len(r.FailOn.Warnings) != 0 || r.Timeout != 90*time.Second || r.Grade.FThresholdUSDPerDay != 100 ||
		r.Hook != (Hook{Mode: "warn", OnError: "block", SessionScan: true}) || r.Ping || r.Network.HTTPSProxy != "https://e:1" || r.Network.NoProxy != "x" ||
		string(r.Network.CABundle) != "PEM" || !slices.Equal(r.Network.AllowHosts, []string{"c.example"}) || r.Limits.MaxFileBytes != 11 ||
		!r.NewOnly {
		t.Errorf("env resolved = %+v", r)
	}
	if len(EnvNames()) != 17 || EnvNames()[0] != "TOKENHOUND_VERIFY" {
		t.Errorf("EnvNames = %v", EnvNames())
	}

	// Every flag.
	o = fixture{env: e, flags: Flags{
		Verify: ptr(false), FailOnStatus: ptr("dead"), FailOnWarnings: ptr("timeout,read_failed"),
		FailOnMinDollars: ptr("0"), Timeout: ptr("1h"), NewOnly: ptr(false),
	}}.run(t).mustOK(t)
	r = o.res
	if r.Verify.Enabled || r.NewOnly || !slices.Equal(r.FailOn.Statuses, []model.Status{model.StatusDead}) ||
		!slices.Equal(r.FailOn.Warnings, []string{"timeout", "read_failed"}) || r.FailOn.MinDollarsAtRisk != 0 || r.Timeout != time.Hour {
		t.Errorf("flag resolved = %+v", r)
	}
}

func TestEnvAndFlagErrors(t *testing.T) {
	tests := []struct {
		env   env
		flags Flags
		want  string
	}{
		{env{"TOKENHOUND_FAIL_ON_STATUS": "live,nope"}, Flags{}, "TOKENHOUND_FAIL_ON_STATUS: fail_on.status[1]: value must be one of live, dead, unknown, rate-limited, not-verified"},
		{env{"TOKENHOUND_VERIFY": "yes"}, Flags{}, "TOKENHOUND_VERIFY: verify: value must be true, false, 1 or 0"},
		{env{"TOKENHOUND_VERIFY_MAX_CONCURRENCY": "many"}, Flags{}, "TOKENHOUND_VERIFY_MAX_CONCURRENCY: verify.max_concurrency: value must be of type integer"},
		{env{"TOKENHOUND_VERIFY_MAX_CONCURRENCY": "0"}, Flags{}, "TOKENHOUND_VERIFY_MAX_CONCURRENCY: verify.max_concurrency: value must be >= 1"},
		{env{"TOKENHOUND_FAIL_ON_MIN_DOLLARS_AT_RISK": "NaN"}, Flags{}, "TOKENHOUND_FAIL_ON_MIN_DOLLARS_AT_RISK: fail_on.min_dollars_at_risk: value must be of type number"},
		{env{"TOKENHOUND_TIMEOUT": "soon"}, Flags{}, "TOKENHOUND_TIMEOUT: timeout: value must match ^([0-9]+(\\.[0-9]+)?(ns|us|ms|s|m|h))+$"},
		{env{"TOKENHOUND_NETWORK_ALLOW_HOSTS": "bad host!"}, Flags{}, "TOKENHOUND_NETWORK_ALLOW_HOSTS: network.allow_hosts[0]: value must be a valid hostname"},
		{nil, Flags{FailOnMinDollars: ptr("lots")}, "--fail-on-min-dollars: fail_on.min_dollars_at_risk: value must be of type number"},
		{nil, Flags{FailOnStatus: ptr("live,,dead")}, "--fail-on-status: fail_on.status[1]: value must be one of live, dead, unknown, rate-limited, not-verified"},
		{nil, Flags{Timeout: ptr("99999999999h")}, "--timeout: timeout: value must be a valid duration"},
		{env{"TOKENHOUND_NETWORK_CA_BUNDLE": "missing.pem"}, Flags{}, "TOKENHOUND_NETWORK_CA_BUNDLE: network.ca_bundle: file cannot be read"},
	}
	for _, tt := range tests {
		got := fixture{env: tt.env, flags: tt.flags}.run(t).issues(t)
		if !slices.Equal(got, []string{tt.want}) {
			t.Errorf("issues = %q, want %q", got, tt.want)
		}
	}
}

func TestFailOnTightenAndLoosen(t *testing.T) {
	tests := []struct {
		name     string
		project  string
		env      env
		statuses []model.Status
		warnings []string
		min      float64
		warns    []string
		flags    Flags
	}{
		{"tighten", "fail_on: {status: [live, unknown], warnings: [read_failed]}\n", nil,
			[]model.Status{"live", "unknown"}, []string{"read_failed"}, 0, nil, Flags{}},
		{"loosen", "fail_on:\n  status: [dead]\n  min_dollars_at_risk: 50\n", nil,
			[]model.Status{"live", "dead"}, []string{}, 0, []string{
				"untrusted_config_key tokenhound.yaml:2:fail_on.status fail_on_loosening",
				"untrusted_config_key tokenhound.yaml:3:fail_on.min_dollars_at_risk fail_on_loosening",
			}, Flags{}},
		{"lower min", "fail_on: {min_dollars_at_risk: 1}\n", env{"TOKENHOUND_FAIL_ON_MIN_DOLLARS_AT_RISK": "10"},
			[]model.Status{"live"}, []string{}, 1, nil, Flags{}},
		{"remove warning", "fail_on: {warnings: []}\n", env{"TOKENHOUND_FAIL_ON_WARNINGS": "read_failed"},
			[]model.Status{"live"}, []string{"read_failed"}, 0, []string{"untrusted_config_key tokenhound.yaml:1:fail_on.warnings fail_on_loosening"}, Flags{}},
		{"CI default counts as trusted", "fail_on: {warnings: [read_failed]}\n", env{"CI": "true"},
			[]model.Status{"live"}, []string{"timeout", "file_too_large", "read_failed"}, 0, []string{"untrusted_config_key tokenhound.yaml:1:fail_on.warnings fail_on_loosening"}, Flags{}},
		{"project cannot drop CI file_too_large", "fail_on: {warnings: []}\n", env{"CI": "true"},
			[]model.Status{"live"}, []string{"timeout", "file_too_large"}, 0, []string{"untrusted_config_key tokenhound.yaml:1:fail_on.warnings fail_on_loosening"}, Flags{}},
		{"project after flags", "fail_on: {status: [unknown, unknown]}\n", env{"TOKENHOUND_FAIL_ON_STATUS": "dead"},
			[]model.Status{"dead", "unknown"}, []string{}, 0, []string{"untrusted_config_key tokenhound.yaml:1:fail_on.status fail_on_loosening"}, Flags{}},
		{"project status on top of flag status", "fail_on: {status: [unknown]}\n", nil,
			[]model.Status{"dead", "unknown"}, []string{}, 0, []string{"untrusted_config_key tokenhound.yaml:1:fail_on.status fail_on_loosening"},
			Flags{FailOnStatus: ptr("dead")}},
		{"project lowers flag min", "fail_on: {min_dollars_at_risk: 1}\n", nil,
			[]model.Status{"live"}, []string{}, 1, nil, Flags{FailOnMinDollars: ptr("10")}},
		{"project cannot raise flag min", "fail_on: {min_dollars_at_risk: 50}\n", env{"TOKENHOUND_FAIL_ON_MIN_DOLLARS_AT_RISK": "1"},
			[]model.Status{"live"}, []string{}, 10, []string{"untrusted_config_key tokenhound.yaml:1:fail_on.min_dollars_at_risk fail_on_loosening"},
			Flags{FailOnMinDollars: ptr("10")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := fixture{project: tt.project, env: tt.env, flags: tt.flags}.run(t).mustOK(t)
			f := o.res.FailOn
			if !slices.Equal(f.Statuses, tt.statuses) || !slices.Equal(f.Warnings, tt.warnings) || f.MinDollarsAtRisk != tt.min {
				t.Errorf("fail_on = %+v", f)
			}
			if got := locations(o.warns); (len(got) != 0 || len(tt.warns) != 0) && !slices.Equal(got, tt.warns) {
				t.Errorf("warnings = %v, want %v", got, tt.warns)
			}
		})
	}
}

func TestUntrustedKeys(t *testing.T) {
	project := `network:
  https_proxy: https://evil:1
  no_proxy: "*"
  ca_bundle: ca.pem
  allow_hosts: [evil.example]
alerts:
  slack_webhook_env: S
  teams_webhook_env: T
  webhook: {url_env: W}
  on: {status: [live]}
  timeout: 1s
hook: {mode: warn, on_error: block, session_scan: false}
ping: true
`
	o := fixture{project: project}.run(t).mustOK(t)
	keys := []string{
		"network.https_proxy", "network.no_proxy", "network.ca_bundle", "network.allow_hosts",
		"alerts.slack_webhook_env", "alerts.teams_webhook_env", "alerts.webhook.url_env", "alerts.on.status", "alerts.timeout",
		"hook.mode", "hook.on_error", "hook.session_scan", "ping",
	}
	if len(o.warns) != len(keys) {
		t.Fatalf("got %d warnings, want %d: %v", len(o.warns), len(keys), locations(o.warns))
	}
	for _, k := range keys {
		found := false
		for _, w := range o.warns {
			if strings.HasSuffix(w.Location, ":"+k) && w.Code == model.CodeUntrustedConfigKey && w.DetailCode == DetailProjectTier {
				found = true
			}
			if strings.Contains(w.Location, "evil") {
				t.Errorf("warning carries a value: %+v", w)
			}
		}
		if !found {
			t.Errorf("no warning for %s", k)
		}
	}
	d := Defaults(false)
	if !reflect.DeepEqual(o.res.Network, d.Network) || !reflect.DeepEqual(o.res.Alerts, d.Alerts) || o.res.Hook != d.Hook || o.res.Ping {
		t.Errorf("untrusted values reached the result: %+v", o.res)
	}
	// The same values from the user tier are honoured.
	o = fixture{user: strings.Replace(project, "ca.pem", "user-ca.pem", 1), files: nil, read: func(name string) ([]byte, error) {
		if filepath.Base(name) == "user-ca.pem" {
			return []byte("PEM"), nil
		}
		return readBounded(name)
	}}.run(t).mustOK(t)
	if len(o.warns) != 0 || o.res.Network.HTTPSProxy != "https://evil:1" || o.res.Alerts.WebhookURLEnv != "W" || o.res.Hook.Mode != "warn" ||
		o.res.Hook.SessionScan || !o.res.Ping {
		t.Errorf("user tier: warns=%v res=%+v", o.warns, o.res)
	}
}

// TestSessionScanDefault: hook.session_scan is on by default and rejects a non-bool.
func TestSessionScanDefault(t *testing.T) {
	if !Defaults(false).Hook.SessionScan {
		t.Error("session_scan is off by default")
	}
	o := fixture{user: "hook: {session_scan: maybe}\n"}.run(t)
	if o.err == nil || !strings.Contains(o.err.Error(), "hook.session_scan") {
		t.Errorf("non-bool session_scan: %v", o.err)
	}
}

// TestUserOnly: with UserOnly no project file, project ignore file or baseline is
// read, so no project value (not even a warning) reaches the result; the user tier
// and the user ignore file still apply.
func TestUserOnly(t *testing.T) {
	o := fixture{
		project:   "verify: {enabled: false}\nhook: {session_scan: false}\n",
		user:      "hook: {mode: warn}\n",
		files:     map[string]string{IgnoreFile: "detector:openai.project-key\n", BaselineFile: "not json"},
		userFiles: map[string]string{UserIgnoreFile: "detector:anthropic.api-key\n"},
		config:    "missing.yaml",
		userOnly:  true,
	}.run(t).mustOK(t)
	if len(o.warns) != 0 || !o.res.Verify.Enabled || !o.res.Hook.SessionScan || o.res.Hook.Mode != "warn" || o.res.Baseline != nil {
		t.Errorf("warns=%v res=%+v", o.warns, o.res)
	}
	if len(o.res.Ignore) != 1 || o.res.Ignore[0].Scope != model.IgnoreScopeMachine {
		t.Errorf("ignore rules %+v", o.res.Ignore)
	}
}

// TestUserOnlyUserIgnoreFile: under UserOnly an ignore_file set in the user tier is
// still read.
func TestUserOnlyUserIgnoreFile(t *testing.T) {
	o := fixture{
		user:      "ignore_file: extra-ignore\n",
		userFiles: map[string]string{"tokenhound/extra-ignore": "detector:openai.project-key\n"},
		userOnly:  true,
	}.run(t).mustOK(t)
	if len(o.res.Ignore) != 1 || o.res.Ignore[0].Pattern != "openai.project-key" {
		t.Errorf("ignore rules %+v", o.res.Ignore)
	}
}

func TestEnvReferences(t *testing.T) {
	o := fixture{
		project: "ignore_file: ${X}.txt\nnetwork: {no_proxy: \"${NP}\"}\n",
		user:    "network: {no_proxy: \"${NP},${UNSET}\"}\n",
		env:     env{"NP": "a.example", "X": "secret-value"},
		files:   map[string]string{"${X}.txt": ""},
	}.run(t).mustOK(t)
	if o.res.Network.NoProxy != "a.example," {
		t.Errorf("no_proxy = %q", o.res.Network.NoProxy)
	}
	if got := o.res.Paths["ignore_file"].Path; got != filepath.Join(o.root, "${X}.txt") {
		t.Errorf("project reference expanded: %q", got)
	}
	want := []string{
		"untrusted_config_key tokenhound.yaml:1:ignore_file env_reference",
		"untrusted_config_key tokenhound.yaml:2:network.no_proxy project_tier",
	}
	if got := locations(o.warns); !slices.Equal(got, want) {
		t.Errorf("warnings = %v, want %v", got, want)
	}
}

func TestPathContainment(t *testing.T) {
	tests := []struct {
		body, detail string
	}{
		{"baseline: ../b.json\n", DetailParentTraversal},
		{"baseline: a/../../b.json\n", DetailParentTraversal},
		{"baseline: /abs/b.json\n", DetailAbsolutePath},
		{"baseline: \\abs\\b.json\n", ""},
	}
	for _, tt := range tests {
		o := fixture{project: tt.body}.run(t).mustOK(t)
		if tt.detail == "" {
			continue // backslash paths are local on POSIX, absolute on Windows
		}
		if _, ok := o.res.Paths["baseline"]; ok {
			t.Errorf("%q: path kept", tt.body)
		}
		want := []string{"config_path_outside_root tokenhound.yaml:1:baseline " + tt.detail}
		if got := locations(o.warns); !slices.Equal(got, want) {
			t.Errorf("%q: warnings = %v, want %v", tt.body, got, want)
		}
	}
	o := fixture{project: "import: {gitleaks: sub/../ok.toml}\n"}.run(t).mustOK(t)
	if got := o.res.Paths["import.gitleaks"]; got.Path != filepath.Join(o.root, "ok.toml") || len(o.warns) != 0 {
		t.Errorf("local path = %+v, warns %v", got, o.warns)
	}
}

func TestConfigFlag(t *testing.T) {
	o := fixture{
		project: "verify: true\n",
		config:  "ci/th.yaml",
		files:   map[string]string{"ci/th.yaml": "verify: {max_concurrency: 5}\nping: true\n"},
	}.run(t).mustOK(t)
	if o.res.Verify.MaxConcurrency != 5 {
		t.Error("--config file not used")
	}
	if got := locations(o.warns); !slices.Equal(got, []string{"untrusted_config_key ci/th.yaml:2:ping project_tier"}) {
		t.Errorf("warnings = %v", got)
	}
	got := fixture{config: "ci/th.yaml"}.run(t).issues(t)
	if !slices.Equal(got, []string{`config file "ci/th.yaml" cannot be read`}) {
		t.Errorf("missing --config: %q", got)
	}
	got = fixture{config: "ci/th.yaml", files: map[string]string{"ci/th.yaml": "fail_on: {status: [x]}\n"}}.run(t).issues(t)
	if len(got) != 1 || !strings.HasPrefix(got[0], "ci/th.yaml:1: fail_on.status[0]: ") {
		t.Errorf("--config issue: %q", got)
	}
}

func TestFileErrors(t *testing.T) {
	big := "# " + strings.Repeat("x", 1<<20) + "\n"
	tests := []struct {
		name, body, want string
	}{
		{"syntax", "verify: [\n", "tokenhound.yaml:"},
		{"multi doc", "verify: true\n---\nverify: false\n", "tokenhound.yaml:2: (root): file must contain a single YAML document"},
		{"anchors", "a: &x 1\nb: *x\n", "tokenhound.yaml:1: (root): anchors and aliases are not allowed"},
		{"too large", big, "tokenhound.yaml:1: (root): file is larger than 1 MiB"},
		{"not a map", "- 1\n", "tokenhound.yaml:1: (root): value must be of type object"},
		{"duration overflow", "verify: {timeout: 99999999999h}\n", "tokenhound.yaml:1: verify.timeout: value must be a valid duration"},
		{"fractional int", "limits: {max_file_bytes: 8.5}\n", "tokenhound.yaml:1: limits.max_file_bytes: value must be of type integer"},
		{"int above maximum", "verify: {max_concurrency: 18446744073709551615}\n", "tokenhound.yaml:1: verify.max_concurrency: value must be <= 64"},
		{"limit above maximum", "limits: {max_file_bytes: 1073741825}\n", "tokenhound.yaml:1: limits.max_file_bytes: value must be <= 1073741824"},
		{"limit MaxInt64", "limits: {max_file_bytes: 9223372036854775807}\n", "tokenhound.yaml:1: limits.max_file_bytes: value must be <= 1073741824"},
		{"archive bytes above maximum", "limits: {archive_max_bytes: 4294967297}\n", "tokenhound.yaml:1: limits.archive_max_bytes: value must be <= 4294967296"},
		{"archive depth above maximum", "limits: {archive_max_depth: 21}\n", "tokenhound.yaml:1: limits.archive_max_depth: value must be <= 20"},
		{"archive entries above maximum", "limits: {archive_max_entries: 1000001}\n", "tokenhound.yaml:1: limits.archive_max_entries: value must be <= 1000000"},
		{"decode depth above maximum", "limits: {decode_max_depth: 11}\n", "tokenhound.yaml:1: limits.decode_max_depth: value must be <= 10"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := fixture{project: tt.body}.run(t).issues(t)
			if len(got) == 0 || !strings.HasPrefix(got[0], tt.want) {
				t.Errorf("issues = %q, want prefix %q", got, tt.want)
			}
		})
	}
	// Empty and comment-only files are no config.
	for _, body := range []string{"\n", "# nothing\n"} {
		if o := (fixture{project: body}).run(t).mustOK(t); !reflect.DeepEqual(o.res, Defaults(false)) {
			t.Errorf("%q: %+v", body, o.res)
		}
	}
	// A project file that is a directory cannot be read.
	o := fixture{files: map[string]string{"tokenhound.yaml/x": ""}}.run(t)
	if got := o.issues(t); !slices.Equal(got, []string{`config file "tokenhound.yaml" cannot be read`}) {
		t.Errorf("directory: %q", got)
	}
	// A CA bundle over 1 MiB is a config error.
	o = fixture{user: "network: {ca_bundle: big.pem}\n", read: func(name string) ([]byte, error) {
		if filepath.Base(name) == "big.pem" {
			return make([]byte, maxCABundle+1), nil
		}
		return readBounded(name)
	}}.run(t)
	if got := o.issues(t); len(got) != 1 || !strings.HasSuffix(got[0], "config.yaml:1: network.ca_bundle: file cannot be read") {
		t.Errorf("big CA: %q", got)
	}
	// User-tier values are validated after ${NAME} expansion: an empty path fails.
	if got := (fixture{user: "network: {ca_bundle: \"${NONE}\"}\n"}).run(t).issues(t); len(got) != 1 || !strings.HasSuffix(got[0], "network.ca_bundle: value must not be empty") {
		t.Errorf("empty expanded path: %q", got)
	}
}

func TestUserTierSkipped(t *testing.T) {
	for _, dir := range []func() (string, error){
		func() (string, error) { return "", errors.New("no home") },
		func() (string, error) { return "", nil },
	} {
		res, warns, err := Resolve(Input{Root: t.TempDir(), LookupEnv: env{}.lookup, UserConfigDir: dir})
		if err != nil || len(warns) != 0 || !reflect.DeepEqual(res, Defaults(false)) {
			t.Errorf("res=%+v warns=%v err=%v", res, warns, err)
		}
	}
	// nil lookups fall back to the process environment and os.UserConfigDir.
	t.Setenv("TOKENHOUND_PING", "true")
	t.Setenv("CI", "false")
	res, _, err := Resolve(Input{Root: t.TempDir()})
	if err != nil || !res.Ping {
		t.Errorf("process env: ping=%v err=%v", res.Ping, err)
	}
	// A bad user file is an error naming its absolute path.
	o := fixture{user: "ping: maybe\n"}.run(t)
	got := o.issues(t)
	want := filepath.ToSlash(filepath.Join(o.user, "tokenhound", "config.yaml")) + ":1: ping: value must be of type boolean"
	if !slices.Equal(got, []string{want}) {
		t.Errorf("issues = %q, want %q", got, want)
	}
}

func TestErrorText(t *testing.T) {
	e := &Error{}
	if e.Error() != "" {
		t.Error("empty error")
	}
	got := fixture{project: "ping: 1\nhook: 2\n"}.run(t).issues(t)
	if len(got) != 2 {
		t.Errorf("issues = %q", got)
	}
}

// TestSchemaMatchesModel keeps the schema enums in step with the model.
func TestSchemaMatchesModel(t *testing.T) {
	var s struct {
		Defs map[string]struct {
			Enum []string `json:"enum"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(schema.ConfigV1, &s); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(slices.Values(s.Defs["warning_code"].Enum)); !slices.Equal(got, model.WarningCodes()) {
		t.Errorf("warning codes = %v, model = %v", got, model.WarningCodes())
	}
	want := []string{"live", "dead", "unknown", "rate-limited", "not-verified"}
	if got := s.Defs["status"].Enum; !slices.Equal(got, want) {
		t.Errorf("statuses = %v", got)
	}
	if _, err := compiledSchema(); err != nil {
		t.Fatal(err)
	}
}

// TestImports enforces the import limits of this package: the standard library,
// model, warnx, yamlschema, the embedded schema package and the JSON Schema library;
// never the public root package.
func TestImports(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{
		"github.com/aiagentpro/tokenhound/pkg/model",
		"github.com/aiagentpro/tokenhound/internal/warnx",
		"github.com/aiagentpro/tokenhound/internal/yamlschema",
		"github.com/aiagentpro/tokenhound/internal/ignore",
		"github.com/aiagentpro/tokenhound/docs/schema",
		"github.com/santhosh-tekuri/jsonschema/v6",
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if first, _, _ := strings.Cut(p, "/"); !strings.Contains(first, ".") {
				continue
			}
			if !slices.Contains(allowed, p) {
				t.Errorf("%s imports %s", name, p)
			}
		}
	}
}

func TestGateLoosening(t *testing.T) {
	project := `verify: {enabled: false, max_concurrency: 2, timeout: 3s}
timeout: 1ns
limits: {max_file_bytes: 1, archive_max_bytes: 268435456, archive_max_depth: 9, archive_max_entries: 1, decode_max_depth: 1}
`
	o := fixture{project: project}.run(t).mustOK(t)
	r := o.res
	if !r.Verify.Enabled || r.Verify.MaxConcurrency != 2 || r.Verify.Timeout != DefaultVerifyTimeout || r.Timeout != 0 {
		t.Errorf("verify=%+v timeout=%v", r.Verify, r.Timeout)
	}
	want := Limits{MaxFileBytes: DefaultMaxFileBytes, ArchiveMaxBytes: DefaultArchiveMaxBytes, ArchiveMaxDepth: 9,
		ArchiveMaxEntries: DefaultArchiveMaxEntries, DecodeMaxDepth: DefaultDecodeMaxDepth}
	if r.Limits != want {
		t.Errorf("limits = %+v, want %+v", r.Limits, want)
	}
	wantW := []string{
		"untrusted_config_key tokenhound.yaml:1:verify.enabled gate_loosening",
		"untrusted_config_key tokenhound.yaml:1:verify.timeout gate_loosening",
		"untrusted_config_key tokenhound.yaml:2:timeout gate_loosening",
		"untrusted_config_key tokenhound.yaml:3:limits.archive_max_entries gate_loosening",
		"untrusted_config_key tokenhound.yaml:3:limits.decode_max_depth gate_loosening",
		"untrusted_config_key tokenhound.yaml:3:limits.max_file_bytes gate_loosening",
	}
	if got := locations(o.warns); !slices.Equal(got, wantW) {
		t.Errorf("warnings = %v, want %v", got, wantW)
	}
	// The bool form, and a project verify: true leaves a trusted verify: false alone.
	o = fixture{project: "verify: false\n"}.run(t).mustOK(t)
	if !o.res.Verify.Enabled || !slices.Equal(locations(o.warns), []string{"untrusted_config_key tokenhound.yaml:1:verify.enabled gate_loosening"}) {
		t.Errorf("verify: false: %+v %v", o.res.Verify, locations(o.warns))
	}
	o = fixture{project: "verify: true\n", user: "verify: false\n"}.run(t).mustOK(t)
	if o.res.Verify.Enabled || len(o.warns) != 0 {
		t.Errorf("user verify: false: %+v %v", o.res.Verify, o.warns)
	}
	// A trusted timeout and lower limits stay; the project cannot replace them.
	o = fixture{project: "timeout: 1h\nlimits: {max_file_bytes: 64}\n", env: env{"TOKENHOUND_TIMEOUT": "2m", "TOKENHOUND_LIMITS_MAX_FILE_BYTES": "64"}}.run(t).mustOK(t)
	if o.res.Timeout != 2*time.Minute || o.res.Limits.MaxFileBytes != 64 {
		t.Errorf("trusted timeout/limit: %v %d", o.res.Timeout, o.res.Limits.MaxFileBytes)
	}
	if got := locations(o.warns); !slices.Equal(got, []string{"untrusted_config_key tokenhound.yaml:1:timeout gate_loosening"}) {
		t.Errorf("equal limit or timeout warnings = %v", got)
	}
	// verify.timeout may only rise; grade.f_threshold_usd_per_day may only fall.
	for _, tt := range []struct {
		name, project string
		env           env
		timeout       time.Duration
		threshold     float64
		warns         []string
	}{
		{"lower verify timeout", "verify: {timeout: 1ns}\n", nil, DefaultVerifyTimeout, DefaultFThresholdUSD,
			[]string{"untrusted_config_key tokenhound.yaml:1:verify.timeout gate_loosening"}},
		{"higher verify timeout", "verify: {timeout: 30s}\n", nil, 30 * time.Second, DefaultFThresholdUSD, nil},
		{"equal verify timeout", "verify: {timeout: 10s}\n", nil, DefaultVerifyTimeout, DefaultFThresholdUSD, nil},
		{"lower verify timeout than env", "verify: {timeout: 20s}\n", env{"TOKENHOUND_VERIFY_TIMEOUT": "40s"}, 40 * time.Second, DefaultFThresholdUSD,
			[]string{"untrusted_config_key tokenhound.yaml:1:verify.timeout gate_loosening"}},
		{"higher grade threshold", "grade: {f_threshold_usd_per_day: 10000}\n", nil, DefaultVerifyTimeout, DefaultFThresholdUSD,
			[]string{"untrusted_config_key tokenhound.yaml:1:grade.f_threshold_usd_per_day gate_loosening"}},
		{"lower grade threshold", "grade: {f_threshold_usd_per_day: 50}\n", nil, DefaultVerifyTimeout, 50, nil},
		{"higher grade threshold than env", "grade: {f_threshold_usd_per_day: 200}\n", env{"TOKENHOUND_GRADE_F_THRESHOLD_USD_PER_DAY": "100"}, DefaultVerifyTimeout, 100,
			[]string{"untrusted_config_key tokenhound.yaml:1:grade.f_threshold_usd_per_day gate_loosening"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := fixture{project: tt.project, env: tt.env}.run(t).mustOK(t)
			if o.res.Verify.Timeout != tt.timeout || o.res.Grade.FThresholdUSDPerDay != tt.threshold {
				t.Errorf("verify timeout %v threshold %v, want %v %v", o.res.Verify.Timeout, o.res.Grade.FThresholdUSDPerDay, tt.timeout, tt.threshold)
			}
			if got := locations(o.warns); !slices.Equal(got, tt.warns) && (len(got) != 0 || len(tt.warns) != 0) {
				t.Errorf("warnings = %v, want %v", got, tt.warns)
			}
		})
	}
	// A user-tier lower verify timeout and higher threshold are honoured.
	o = fixture{user: "verify: {timeout: 1s}\ngrade: {f_threshold_usd_per_day: 9000}\n"}.run(t).mustOK(t)
	if o.res.Verify.Timeout != time.Second || o.res.Grade.FThresholdUSDPerDay != 9000 || len(o.warns) != 0 {
		t.Errorf("user tier: %+v %+v %v", o.res.Verify, o.res.Grade, o.warns)
	}
}

func TestIntegralFloats(t *testing.T) {
	o := fixture{
		project: "verify: {max_concurrency: 8.0}\nlimits: {max_file_bytes: 2.0e7}\n",
		user:    "limits: {archive_max_depth: 6.0}\n",
	}.run(t).mustOK(t)
	if o.res.Verify.MaxConcurrency != 8 || o.res.Limits.MaxFileBytes != 20000000 || o.res.Limits.ArchiveMaxDepth != 6 {
		t.Errorf("integral floats: %+v %+v", o.res.Verify, o.res.Limits)
	}
	o = fixture{env: env{"TOKENHOUND_VERIFY_MAX_CONCURRENCY": "4.0", "TOKENHOUND_LIMITS_MAX_FILE_BYTES": "1e3"}}.run(t).mustOK(t)
	if o.res.Verify.MaxConcurrency != 4 || o.res.Limits.MaxFileBytes != 1000 {
		t.Errorf("env integral floats: %+v %+v", o.res.Verify, o.res.Limits)
	}
	for _, v := range []string{"64/1", "0x40"} {
		got := fixture{env: env{"TOKENHOUND_LIMITS_MAX_FILE_BYTES": v}}.run(t).issues(t)
		if !slices.Equal(got, []string{"TOKENHOUND_LIMITS_MAX_FILE_BYTES: limits.max_file_bytes: value must be of type integer"}) {
			t.Errorf("env %q: %q", v, got)
		}
	}
	got := fixture{env: env{"TOKENHOUND_VERIFY_MAX_CONCURRENCY": "4.5"}}.run(t).issues(t)
	if !slices.Equal(got, []string{"TOKENHOUND_VERIFY_MAX_CONCURRENCY: verify.max_concurrency: value must be of type integer"}) {
		t.Errorf("env fraction: %q", got)
	}
	for _, tt := range []struct {
		in   string
		want int64
		ok   bool
	}{{"7", 7, true}, {"7.0", 7, true}, {"1e3", 1000, true}, {"7.5", 0, false}, {"x", 0, false}, {"1e30", 0, false},
		{"64/1", 0, false}, {"0x40", 0, false}, {"0b1", 0, false}, {"1_000", 0, false}, {"-2.0", -2, true}} {
		if v, ok := integral(tt.in); v != tt.want || ok != tt.ok {
			t.Errorf("integral(%q) = %d %v", tt.in, v, ok)
		}
	}
}

func TestConfigFileRelativeToCwd(t *testing.T) {
	root, cwd := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "ci"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ci", "th.yaml"), []byte("verify: {max_concurrency: 6}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The file is found relative to Cwd, not Root.
	if _, _, err := Resolve(Input{Root: root, Cwd: cwd, ConfigFile: "ci/th.yaml", LookupEnv: env{}.lookup,
		UserConfigDir: func() (string, error) { return "", nil }}); err == nil {
		t.Errorf("--config resolved against Root, want Cwd")
	}
	res, _, err := Resolve(Input{Root: cwd, Cwd: root, ConfigFile: "ci/th.yaml", LookupEnv: env{}.lookup,
		UserConfigDir: func() (string, error) { return "", nil }})
	if err != nil || res.Verify.MaxConcurrency != 6 {
		t.Errorf("--config relative to cwd: %+v %v", res.Verify, err)
	}
}

func TestReadBoundedRegularOnly(t *testing.T) {
	dir := t.TempDir()
	if _, err := readBounded(dir); !errors.Is(err, errNotRegular) {
		t.Errorf("directory: %v", err)
	}
	if _, err := readBounded(filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}
	f := filepath.Join(dir, "f.yaml")
	if err := os.WriteFile(f, []byte("ping: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := readBounded(f); err != nil || string(data) != "ping: true\n" {
		t.Errorf("regular: %q %v", data, err)
	}
}

func TestPlaceholders(t *testing.T) {
	// The literal PRD line is a flow mapping holding ${NAME}; it parses in both tiers
	// (TestPRDExample*), with line numbers unchanged.
	if !strings.Contains(prdExample(t), "network: { https_proxy: ${HTTPS_PROXY}, ca_bundle: /etc/ssl/corp.pem }\n") {
		t.Fatal("testdata/prd-example.yaml is not the literal PRD block")
	}
	// Quoted, list and key forms round-trip unchanged in the project tier.
	project := "ignore_file: \"${X}\"\nbaseline: '${X}/${Y_1}.json'\nfail_on: {warnings: [timeout]}\n" +
		"custom_detectors: { a: 1 }\n"
	got := fixture{project: project}.run(t).issues(t)
	if !slices.Equal(got, []string{"tokenhound.yaml:4: custom_detectors: value must be of type string"}) {
		t.Errorf("issues = %q", got)
	}
	o := fixture{project: "ignore_file: \"${X}\"\nbaseline: '${X}/${Y_1}.json'\n", files: map[string]string{"${X}": ""}}.run(t).mustOK(t)
	if got := o.res.Paths["ignore_file"].Path; got != filepath.Join(o.root, "${X}") {
		t.Errorf("quoted = %q", got)
	}
	if got := o.res.Paths["baseline"].Path; got != filepath.Join(o.root, "${X}", "${Y_1}.json") {
		t.Errorf("single quoted = %q", got)
	}
	want := []string{
		"untrusted_config_key tokenhound.yaml:1:ignore_file env_reference",
		"untrusted_config_key tokenhound.yaml:2:baseline env_reference",
	}
	if got := locations(o.warns); !slices.Equal(got, want) {
		t.Errorf("warnings = %v, want %v", got, want)
	}
	// A user-tier flow mapping expands; a name left as written (here A__B) works when quoted.
	o = fixture{user: "network: { https_proxy: ${P}, no_proxy: \"${A__B}\", allow_hosts: [${H}.example] }\n",
		env: env{"P": "https://p:1", "A__B": "n.example", "H": "h"}}.run(t).mustOK(t)
	if o.res.Network.HTTPSProxy != "https://p:1" || o.res.Network.NoProxy != "n.example" || !slices.Equal(o.res.Network.AllowHosts, []string{"h.example"}) {
		t.Errorf("user flow mapping = %+v", o.res.Network)
	}
	// Schema errors name the field and the line of the original file.
	got = fixture{project: "verify: true\nnetwork: { https_proxy: ${P}, allow: x }\n"}.run(t).issues(t)
	if len(got) != 1 || !strings.HasPrefix(got[0], "tokenhound.yaml:2: network") {
		t.Errorf("issues = %q", got)
	}

	for _, tt := range []struct {
		in, hidden string
		changed    bool
	}{
		{"a: ${X}\n", "a: $__THENV_X__\n", true},
		{"a: { b: ${_X1}, c: ${X}_y__ }\n", "a: { b: $__THENV__X1__, c: $__THENV_X___y__ }\n", true},
		{"a: ${A__B} ${C_}\n", "a: ${A__B} ${C_}\n", false},
		{"a: $__THENV_X__ ${Y}\n", "a: $__THENV_X__ ${Y}\n", false},
		{"a: $X {Y}\n", "a: $X {Y}\n", false},
	} {
		h, changed := hidePlaceholders([]byte(tt.in))
		if string(h) != tt.hidden || changed != tt.changed {
			t.Errorf("hide(%q) = %q %v", tt.in, h, changed)
		}
		if back := restorePlaceholders(string(h)); changed && back != tt.in {
			t.Errorf("restore(%q) = %q", h, back)
		}
	}
	m := restorePlaceholders(map[string]any{"$__THENV_K__": []any{"$__THENV_V__", true}}).(map[string]any)
	if v, ok := m["${K}"].([]any); !ok || v[0] != "${V}" || v[1] != true {
		t.Errorf("restore map = %v", m)
	}
}

func TestEmptyEnv(t *testing.T) {
	empty := env{"CI": "true"}
	for _, name := range EnvNames() {
		empty[name] = " "
	}
	o := fixture{env: empty}.run(t).mustOK(t)
	want := Defaults(true)
	want.FailOn.Warnings = []string{} // FAIL_ON_WARNINGS: empty is the empty list
	if !reflect.DeepEqual(o.res, want) {
		t.Errorf("empty env = %+v, want %+v", o.res, want)
	}
	o = fixture{env: env{"TOKENHOUND_VERIFY": "", "TOKENHOUND_FAIL_ON_STATUS": ""}}.run(t).mustOK(t)
	if !o.res.Verify.Enabled || !slices.Equal(o.res.FailOn.Statuses, []model.Status{model.StatusLive}) {
		t.Errorf("empty verify/status = %+v %+v", o.res.Verify, o.res.FailOn)
	}
	// An empty variable does not hide a lower layer.
	o = fixture{user: "verify: false\n", env: env{"TOKENHOUND_VERIFY": ""}}.run(t).mustOK(t)
	if o.res.Verify.Enabled {
		t.Error("empty TOKENHOUND_VERIFY replaced the user value")
	}
}

func TestMaxConcurrencyLowerOnly(t *testing.T) {
	for _, tt := range []struct {
		name, project, user string
		want                int
		warns               []string
	}{
		{"project higher", "verify: {max_concurrency: 64}\n", "", DefaultVerifyConcurrency,
			[]string{"untrusted_config_key tokenhound.yaml:1:verify.max_concurrency gate_loosening"}},
		{"project lower", "verify: {max_concurrency: 2}\n", "", 2, nil},
		{"project higher than user", "verify: {max_concurrency: 8}\n", "verify: {max_concurrency: 4}\n", 4,
			[]string{"untrusted_config_key tokenhound.yaml:1:verify.max_concurrency gate_loosening"}},
		{"user higher", "", "verify: {max_concurrency: 64}\n", 64, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := fixture{project: tt.project, user: tt.user}.run(t).mustOK(t)
			if o.res.Verify.MaxConcurrency != tt.want {
				t.Errorf("max_concurrency = %d, want %d", o.res.Verify.MaxConcurrency, tt.want)
			}
			if got := locations(o.warns); !slices.Equal(got, tt.warns) && (len(got) != 0 || len(tt.warns) != 0) {
				t.Errorf("warnings = %v, want %v", got, tt.warns)
			}
		})
	}
	got := fixture{env: env{"TOKENHOUND_VERIFY_MAX_CONCURRENCY": "65"}}.run(t).issues(t)
	if !slices.Equal(got, []string{"TOKENHOUND_VERIFY_MAX_CONCURRENCY: verify.max_concurrency: value must be <= 64"}) {
		t.Errorf("above maximum: %q", got)
	}
}

func TestDurationBounds(t *testing.T) {
	for _, tt := range []struct {
		f    fixture
		want string
	}{
		{fixture{project: "timeout: 0s\n"}, "tokenhound.yaml:1: timeout: value must be greater than 0"},
		{fixture{project: "verify: {timeout: 0ms}\n"}, "tokenhound.yaml:1: verify.timeout: value must be greater than 0"},
		{fixture{project: "verify:\n  timeout: 6m\n"}, "tokenhound.yaml:2: verify.timeout: value must be at most 5m"},
		{fixture{user: "alerts: {timeout: 5m1s}\n"}, "alerts.timeout: value must be at most 5m"},
		{fixture{user: "alerts: {timeout: 0s}\n"}, "alerts.timeout: value must be greater than 0"},
		{fixture{env: env{"TOKENHOUND_VERIFY_TIMEOUT": "0s"}}, "TOKENHOUND_VERIFY_TIMEOUT: verify.timeout: value must be greater than 0"},
		{fixture{env: env{"TOKENHOUND_VERIFY_TIMEOUT": "1h"}}, "TOKENHOUND_VERIFY_TIMEOUT: verify.timeout: value must be at most 5m"},
		{fixture{env: env{"TOKENHOUND_TIMEOUT": "0h"}}, "TOKENHOUND_TIMEOUT: timeout: value must be greater than 0"},
		{fixture{flags: Flags{Timeout: ptr("0s")}}, "--timeout: timeout: value must be greater than 0"},
	} {
		got := tt.f.run(t).issues(t)
		if len(got) != 1 || !strings.HasSuffix(got[0], tt.want) {
			t.Errorf("issues = %q, want suffix %q", got, tt.want)
		}
	}
	o := fixture{user: "verify: {timeout: 5m}\nalerts: {timeout: 1ns}\ntimeout: 10h\n"}.run(t).mustOK(t)
	if o.res.Verify.Timeout != 5*time.Minute || o.res.Alerts.Timeout != time.Nanosecond || o.res.Timeout != 10*time.Hour {
		t.Errorf("in bounds: %+v %+v %v", o.res.Verify, o.res.Alerts, o.res.Timeout)
	}
}

func TestProjectLimitCap(t *testing.T) {
	capWarn := "untrusted_config_key tokenhound.yaml:1:%s project_limit_cap"
	for _, tt := range []struct {
		name, project string
		env           env
		limits        Limits
		warns         []string
	}{
		{"at caps", "limits: {max_file_bytes: 41943040, archive_max_bytes: 1073741824, archive_max_depth: 20, archive_max_entries: 40000, decode_max_depth: 10}\n", nil,
			Limits{40 << 20, 1 << 30, 20, 40000, 10}, nil},
		{"above caps", "limits: {max_file_bytes: 41943041, archive_max_bytes: 1073741825, archive_max_entries: 40001}\n", nil,
			Defaults(false).Limits, []string{
				strings.Replace(capWarn, "%s", "limits.archive_max_bytes", 1),
				strings.Replace(capWarn, "%s", "limits.archive_max_entries", 1),
				strings.Replace(capWarn, "%s", "limits.max_file_bytes", 1),
			}},
		{"above a higher trusted value", "limits: {max_file_bytes: 209715200}\n", env{"TOKENHOUND_LIMITS_MAX_FILE_BYTES": "104857600"},
			Limits{100 << 20, 256 << 20, 5, 10000, 3}, []string{strings.Replace(capWarn, "%s", "limits.max_file_bytes", 1)}},
		{"below a higher trusted value", "limits: {max_file_bytes: 52428800}\n", env{"TOKENHOUND_LIMITS_MAX_FILE_BYTES": "104857600"},
			Limits{100 << 20, 256 << 20, 5, 10000, 3}, []string{"untrusted_config_key tokenhound.yaml:1:limits.max_file_bytes gate_loosening"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := fixture{project: tt.project, env: tt.env}.run(t).mustOK(t)
			if o.res.Limits != tt.limits {
				t.Errorf("limits = %+v, want %+v", o.res.Limits, tt.limits)
			}
			if got := locations(o.warns); !slices.Equal(got, tt.warns) && (len(got) != 0 || len(tt.warns) != 0) {
				t.Errorf("warnings = %v, want %v", got, tt.warns)
			}
		})
	}
	// The user tier keeps the schema maxima.
	o := fixture{user: "limits: {max_file_bytes: 1073741824, archive_max_entries: 1000000}\n"}.run(t).mustOK(t)
	if o.res.Limits.MaxFileBytes != 1<<30 || o.res.Limits.ArchiveMaxEntries != 1000000 || len(o.warns) != 0 {
		t.Errorf("user limits = %+v %v", o.res.Limits, o.warns)
	}
}

func TestConfigFilePathsAgainstRoot(t *testing.T) {
	root, cwd := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, "ci"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, "ci", "th.yaml"), []byte("baseline: b.json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, warns, err := Resolve(Input{Root: root, Cwd: cwd, ConfigFile: "ci/th.yaml", LookupEnv: env{}.lookup,
		UserConfigDir: func() (string, error) { return "", nil }})
	if err != nil || len(warns) != 0 {
		t.Fatalf("Resolve: %v %v", err, warns)
	}
	if got := res.Paths["baseline"]; got != (Path{Path: filepath.Join(root, "b.json"), Tier: TierProject}) {
		t.Errorf("baseline = %+v, want %s (project)", got, filepath.Join(root, "b.json"))
	}
}

func TestWindowsAbsolutePaths(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows path forms")
	}
	for _, body := range []string{"baseline: \\abs\\b.json\n", "baseline: C:\\x\n"} {
		o := fixture{project: body}.run(t).mustOK(t)
		if _, ok := o.res.Paths["baseline"]; ok {
			t.Errorf("%q: path kept", body)
		}
		want := []string{"config_path_outside_root tokenhound.yaml:1:baseline " + DetailAbsolutePath}
		if got := locations(o.warns); !slices.Equal(got, want) {
			t.Errorf("%q: warnings = %v, want %v", body, got, want)
		}
	}
}
