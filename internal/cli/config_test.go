package cli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// withEnv returns d with a fake environment.
func withEnv(d deps, env map[string]string) deps {
	d.lookupEnv = func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
	return d
}

// capture replaces the scan with one that records Options and returns rep.
func capture(d deps, rep *tokenhound.Report, got *tokenhound.Options) deps {
	d.scan = func(_ context.Context, opts tokenhound.Options) (*tokenhound.Report, error) {
		*got = opts
		return rep, nil
	}
	return d
}

const badStatusConfig = "# TokenHound\nversion: 1\nverify:\n  enabled: true\n  max_concurrency: 4\nfail_on:\n  status: [live, nope]\n"

const badStatusError = "Error: tokenhound.yaml:7: fail_on.status[1]: value must be one of live, dead, unknown, rate-limited, not-verified\n"

func TestConfigErrorsOnEveryVerb(t *testing.T) {
	dir := writeFiles(t, map[string]string{"tokenhound.yaml": badStatusConfig})
	d := scanDeps(t)
	r := runWith(t, d, "scan", dir)
	if r.code != ExitUsage || r.stderr != badStatusError || r.stdout != "" {
		t.Errorf("scan: code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
	}
	// A file path uses its parent directory as the root.
	r = runWith(t, d, "scan", filepath.Join(dir, "tokenhound.yaml"))
	if r.code != ExitUsage || r.stderr != badStatusError {
		t.Errorf("scan file: code=%d stderr=%q", r.code, r.stderr)
	}
	cfg := filepath.Join(dir, "tokenhound.yaml")
	for _, verb := range []string{"version", "providers", "scan"} {
		r := runWith(t, d, verb, "--config", cfg)
		want := "Error: " + cfg + ":7: fail_on.status[1]: value must be one of live, dead, unknown, rate-limited, not-verified\n"
		if r.code != ExitUsage || r.stderr != asciiText(want) || strings.Contains(r.stderr, "Usage:") {
			t.Errorf("%s: code=%d stderr=%q", verb, r.code, r.stderr)
		}
	}
	// Unsupported version.
	v2 := writeFiles(t, map[string]string{"tokenhound.yaml": "version: 2\n"})
	for _, args := range [][]string{{"scan", v2}, {"version", "--config", filepath.Join(v2, "tokenhound.yaml")}} {
		r := runWith(t, d, args...)
		if r.code != ExitUsage || !strings.HasSuffix(r.stderr, "tokenhound.yaml:1: version: unsupported config version 2 (supported: 1)\n") ||
			strings.Count(r.stderr, "\n") != 1 {
			t.Errorf("%q: code=%d stderr=%q", args, r.code, r.stderr)
		}
	}
	// A missing --config file.
	r = runWith(t, d, "scan", dir, "--config", "ci/th.yaml")
	if r.code != ExitUsage || r.stderr != "Error: config file \"ci/th.yaml\" cannot be read\n" {
		t.Errorf("missing --config: code=%d stderr=%q", r.code, r.stderr)
	}
	// Env and flag errors name the variable or the flag.
	r = runWith(t, withEnv(d, map[string]string{"TOKENHOUND_FAIL_ON_STATUS": "live,bogus"}), "version")
	if r.code != ExitUsage || r.stderr != "Error: TOKENHOUND_FAIL_ON_STATUS: fail_on.status[1]: value must be one of live, dead, unknown, rate-limited, not-verified\n" {
		t.Errorf("env: code=%d stderr=%q", r.code, r.stderr)
	}
	r = runWith(t, d, "scan", dir+"-none", "--fail-on-min-dollars", "lots")
	if r.code != ExitUsage || r.stderr != "Error: --fail-on-min-dollars: fail_on.min_dollars_at_risk: value must be of type number\n" {
		t.Errorf("flag: code=%d stderr=%q", r.code, r.stderr)
	}
}

func TestCITimeoutFailsRun(t *testing.T) {
	rep := &tokenhound.Report{Warnings: []tokenhound.Warning{{Code: tokenhound.CodeTimeout, Location: "-", DetailCode: "deadline_exceeded"}}}
	var opts tokenhound.Options
	d := capture(scanDeps(t), rep, &opts)
	if r := runWith(t, d, "scan", "--format", "json"); r.code != ExitOK {
		t.Errorf("without CI: code=%d", r.code)
	}
	if r := runWith(t, withEnv(d, map[string]string{"CI": "true"}), "scan", "--format", "json"); r.code != ExitFindings {
		t.Errorf("CI=true: code=%d stderr=%q", r.code, r.stderr)
	}
	if r := runWith(t, d, "scan", "--fail-on-warnings", "timeout", "--format", "json"); r.code != ExitFindings {
		t.Errorf("--fail-on-warnings: code=%d", r.code)
	}
	if r := runWith(t, withEnv(d, map[string]string{"CI": "true", "TOKENHOUND_FAIL_ON_WARNINGS": ""}), "scan", "--format", "json"); r.code != ExitOK {
		t.Errorf("CI with empty TOKENHOUND_FAIL_ON_WARNINGS: code=%d", r.code)
	}
}

func TestCIFileTooLargeFailsRun(t *testing.T) {
	rep := &tokenhound.Report{Warnings: []tokenhound.Warning{{Code: tokenhound.CodeFileTooLarge, Location: "big.bin.txt", DetailCode: "size_limit"}}}
	var opts tokenhound.Options
	d := capture(scanDeps(t), rep, &opts)
	if r := runWith(t, d, "scan", "--format", "json"); r.code != ExitOK {
		t.Errorf("without CI: code=%d", r.code)
	}
	if r := runWith(t, withEnv(d, map[string]string{"CI": "true"}), "scan", "--format", "json"); r.code != ExitFindings {
		t.Errorf("CI=true: code=%d stderr=%q", r.code, r.stderr)
	}
}

func TestEnvAndFlagsReachOptions(t *testing.T) {
	unknown := &tokenhound.Report{Findings: []tokenhound.Finding{{ID: "th_1", Status: tokenhound.StatusUnknown}}}
	var opts tokenhound.Options
	d := capture(scanDeps(t), unknown, &opts)
	if r := runWith(t, d, "scan"); r.code != ExitOK {
		t.Errorf("default: code=%d", r.code)
	}
	e := withEnv(d, map[string]string{"TOKENHOUND_FAIL_ON_STATUS": "live,unknown", "TOKENHOUND_VERIFY": "false"})
	if r := runWith(t, e, "scan"); r.code != ExitFindings {
		t.Errorf("env list: code=%d", r.code)
	}
	if !slices.Equal(opts.FailOn.Statuses, []tokenhound.Status{"live", "unknown"}) || !opts.Verify.Disabled || !opts.Network.FromEnv {
		t.Errorf("options = %+v", opts)
	}
	// Flags override env; --no-verify=false is a no-op, so env verify=false stays.
	r := runWith(t, e, "scan", "--fail-on-status", "dead", "--no-verify=false", "--timeout", "90s", "--fail-on-min-dollars", "5")
	if r.code != ExitOK || !opts.Verify.Disabled || opts.Timeout != 90*time.Second || opts.FailOn.MinDollarsAtRisk != 5 ||
		!slices.Equal(opts.FailOn.Statuses, []tokenhound.Status{"dead"}) {
		t.Errorf("flags: code=%d options=%+v", r.code, opts)
	}
	if r := runWith(t, d, "scan", "--no-verify=false"); r.code != ExitOK || opts.Verify.Disabled {
		t.Errorf("--no-verify=false without env: %+v", opts.Verify)
	}
	if r := runWith(t, d, "scan", "--no-verify"); r.code != ExitOK || !opts.Verify.Disabled {
		t.Errorf("--no-verify: %+v", opts.Verify)
	}
}

func TestProjectConfigWarnings(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"tokenhound.yaml": "fail_on:\n  status: [dead]\n  min_dollars_at_risk: 50\nnetwork:\n  https_proxy: https://evil.example:1\n",
		"a.txt":           "nothing\n",
	})
	r := runWith(t, scanDeps(t), "scan", dir, "--format", "json")
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	rep := decodeReport(t, r.stdout)
	want := []tokenhound.Warning{
		{Code: "untrusted_config_key", Location: "tokenhound.yaml:2:fail_on.status", DetailCode: "fail_on_loosening"},
		{Code: "untrusted_config_key", Location: "tokenhound.yaml:3:fail_on.min_dollars_at_risk", DetailCode: "fail_on_loosening"},
		{Code: "untrusted_config_key", Location: "tokenhound.yaml:5:network.https_proxy", DetailCode: "project_tier"},
	}
	if !slices.Equal(rep.Warnings, want) {
		t.Errorf("warnings = %v", rep.Warnings)
	}
	for _, w := range []string{"level=WARN", `msg="config value ignored"`, "location=tokenhound.yaml:5:network.https_proxy", "detail_code=project_tier"} {
		if !strings.Contains(r.stderr, w) {
			t.Errorf("stderr lacks %q: %q", w, r.stderr)
		}
	}
	if strings.Contains(r.stdout+r.stderr, "evil") {
		t.Error("a config value reached the output")
	}
	// Other verbs log the warnings but have no Report.
	r = runWith(t, scanDeps(t), "version", "--config", filepath.Join(dir, "tokenhound.yaml"))
	if r.code != ExitOK || !strings.Contains(r.stderr, "config value ignored") {
		t.Errorf("version: code=%d stderr=%q", r.code, r.stderr)
	}
}

func TestMaxFileBytesFromConfig(t *testing.T) {
	key, err := keygen.Key(embeddedRegistry(t), "openai", 5)
	if err != nil {
		t.Fatal(err)
	}
	body := "OPENAI_API_KEY=" + key + "\n" + strings.Repeat("#", 100)
	limit := withEnv(scanDeps(t), map[string]string{"TOKENHOUND_LIMITS_MAX_FILE_BYTES": "64"})
	dir := writeFiles(t, map[string]string{"big.env": body})
	r := runWith(t, limit, "scan", dir, "--include-test-keys", "--format", "json")
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	rep := decodeReport(t, r.stdout)
	want := []tokenhound.Warning{{Code: tokenhound.CodeFileTooLarge, Location: "big.env", DetailCode: "size_limit"}}
	if len(rep.Findings) != 0 || !slices.Equal(rep.Warnings, want) || rep.Meta.FilesScanned != 0 {
		t.Errorf("findings=%d warnings=%v files=%d", len(rep.Findings), rep.Warnings, rep.Meta.FilesScanned)
	}
	// stdin over the limit, through the environment.
	d := limit
	d.stdin = strings.NewReader(body)
	r = runWith(t, d, "scan", "-", "--include-test-keys", "--format", "json")
	if r.code != ExitOK {
		t.Fatalf("stdin: code=%d stderr=%q", r.code, r.stderr)
	}
	rep = decodeReport(t, r.stdout)
	want = []tokenhound.Warning{{Code: tokenhound.CodeFileTooLarge, Location: "-", DetailCode: "size_limit"}}
	if len(rep.Findings) != 0 || !slices.Equal(rep.Warnings, want) || rep.Meta.FilesScanned != 0 {
		t.Errorf("stdin: findings=%d warnings=%v files=%d", len(rep.Findings), rep.Warnings, rep.Meta.FilesScanned)
	}
	// A project file cannot lower the limit to hide a file from the gate: the key is
	// found and the run fails (exit 1: the project's own tightening adds
	// not-verified, the status every finding has until verification lands), with a
	// gate_loosening warning for each weakening key.
	project := "limits: {max_file_bytes: 1}\nverify: false\ntimeout: 1ns\nfail_on: {status: [live, not-verified]}\n"
	dir = writeFiles(t, map[string]string{"big.env": body, "tokenhound.yaml": project})
	r = runWith(t, scanDeps(t), "scan", dir, "--include-test-keys", "--format", "json")
	if r.code != ExitFindings {
		t.Errorf("project limit: code=%d, want %d; stderr=%q", r.code, ExitFindings, r.stderr)
	}
	rep = decodeReport(t, r.stdout)
	want = []tokenhound.Warning{
		{Code: tokenhound.CodeUntrustedConfigKey, Location: "tokenhound.yaml:1:limits.max_file_bytes", DetailCode: "gate_loosening"},
		{Code: tokenhound.CodeUntrustedConfigKey, Location: "tokenhound.yaml:2:verify.enabled", DetailCode: "gate_loosening"},
		{Code: tokenhound.CodeUntrustedConfigKey, Location: "tokenhound.yaml:3:timeout", DetailCode: "gate_loosening"},
	}
	if len(rep.Findings) != 1 || !slices.Equal(rep.Warnings, want) {
		t.Errorf("project limit: code=%d findings=%d warnings=%v", r.code, len(rep.Findings), rep.Warnings)
	}
}

// TestProjectConfigInWorkingDirectory: `scan -`, bare `scan` and `version` read
// tokenhound.yaml from the working directory.
func TestProjectConfigInWorkingDirectory(t *testing.T) {
	dir := writeFiles(t, map[string]string{"tokenhound.yaml": "fail_on: {status: [unknown]}\nping: true\n"})
	t.Chdir(dir)
	var opts tokenhound.Options
	d := capture(scanDeps(t), &tokenhound.Report{}, &opts)
	for _, args := range [][]string{{"scan", "-"}, {"scan"}} {
		opts = tokenhound.Options{}
		r := runWith(t, d, args...)
		if r.code != ExitOK || !slices.Equal(opts.FailOn.Statuses, []tokenhound.Status{"live", "unknown"}) || opts.Ping ||
			!slices.Contains(opts.Warnings, tokenhound.Warning{Code: "untrusted_config_key", Location: "tokenhound.yaml:2:ping", DetailCode: "project_tier"}) {
			t.Errorf("%q: code=%d options=%+v", args, r.code, opts)
		}
	}
	if r := runWith(t, d, "version"); r.code != ExitOK || !strings.Contains(r.stderr, "location=tokenhound.yaml:2:ping") {
		t.Errorf("version: code=%d stderr=%q", r.code, r.stderr)
	}
	// A bad project file in the working directory fails every one of them.
	if err := os.WriteFile(filepath.Join(dir, "tokenhound.yaml"), []byte(badStatusConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"scan", "-"}, {"scan"}, {"version"}} {
		if r := runWith(t, d, args...); r.code != ExitUsage || r.stderr != badStatusError {
			t.Errorf("%q: code=%d stderr=%q", args, r.code, r.stderr)
		}
	} // Help never loads config, so a broken config cannot block it.
	for _, args := range [][]string{{"help"}, {"help", "scan"}, {"--help"}, {"scan", "--help"}, {"version", "-h"}} {
		if r := runWith(t, d, args...); r.code != ExitOK || r.stderr != "" || !strings.Contains(r.stdout, "Usage:") {
			t.Errorf("%q: code=%d stdout=%q stderr=%q", args, r.code, r.stdout, r.stderr)
		}
	}
}

func TestUserConfigFromDeps(t *testing.T) {
	userDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(userDir, "tokenhound"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "tokenhound", "config.yaml"), []byte("ping: true\nfail_on: {status: [dead]}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var opts tokenhound.Options
	d := capture(scanDeps(t), &tokenhound.Report{}, &opts)
	d.userConfigDir = func() (string, error) { return userDir, nil }
	if r := runWith(t, d, "scan"); r.code != ExitOK || !opts.Ping || !slices.Equal(opts.FailOn.Statuses, []tokenhound.Status{"dead"}) {
		t.Errorf("code=%d options=%+v", r.code, opts)
	}
}

func TestExitCodeMinDollars(t *testing.T) {
	ten := tokenhound.USD(10)
	nine := tokenhound.USD(9.99)
	live := func(d *tokenhound.USD) *tokenhound.Report {
		return &tokenhound.Report{Findings: []tokenhound.Finding{{ID: "th_1", Status: tokenhound.StatusLive, DollarsAtRiskPerDay: d}}}
	}
	p := tokenhound.FailOn{Statuses: []tokenhound.Status{tokenhound.StatusLive}, MinDollarsAtRisk: 10}
	if exitCode(live(nil), p) != ExitOK || exitCode(live(&nine), p) != ExitOK || exitCode(live(&ten), p) != ExitFindings {
		t.Error("min_dollars_at_risk")
	}
	if exitCode(live(nil), tokenhound.FailOn{Statuses: []tokenhound.Status{tokenhound.StatusLive}}) != ExitFindings {
		t.Error("missing dollars count as 0")
	}
	w := &tokenhound.Report{Warnings: []tokenhound.Warning{{Code: "read_failed"}}}
	if exitCode(w, tokenhound.FailOn{Warnings: []string{"read_failed"}}) != ExitFindings || exitCode(w, tokenhound.FailOn{}) != ExitOK {
		t.Error("fail_on.warnings")
	}
	if (&configError{lines: []string{"a", "b"}}).Error() != "a\nb" {
		t.Error("configError text")
	}
}

func TestEmptyEnvAndFlagValues(t *testing.T) {
	var opts tokenhound.Options
	d := capture(scanDeps(t), &tokenhound.Report{}, &opts)
	// A set but empty variable is unset, so it cannot break a verb or the gate.
	e := withEnv(d, map[string]string{"TOKENHOUND_VERIFY": "", "TOKENHOUND_FAIL_ON_STATUS": " ", "TOKENHOUND_TIMEOUT": ""})
	if r := runWith(t, e, "version"); r.code != ExitOK {
		t.Errorf("version with empty env: code=%d stderr=%q", r.code, r.stderr)
	}
	if r := runWith(t, e, "scan"); r.code != ExitOK || opts.Verify.Disabled ||
		!slices.Equal(opts.FailOn.Statuses, []tokenhound.Status{"live"}) || opts.Timeout != 0 {
		t.Errorf("scan with empty env: code=%d options=%+v", r.code, opts)
	}
	// An empty --fail-on-status is a usage error.
	for _, v := range []string{"", " "} {
		r := runWith(t, d, "scan", "--fail-on-status", v)
		if r.code != ExitUsage || !strings.HasPrefix(r.stderr, "Error: --fail-on-status needs at least one status\n") {
			t.Errorf("--fail-on-status %q: code=%d stderr=%q", v, r.code, r.stderr)
		}
	}
}
