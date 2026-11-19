package cli

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

const (
	pfBaselineOne = `{"schema_version": 1, "tool_version": "1", "registry_snapshot": "s", "findings": [` +
		`{"id": "th_0123456789abcdef", "provider": "openai", "detector": "openai", "redacted": "sk-pro...a1b2 (51)"}]}`
	pfBaselineNone = `{"schema_version": 1, "tool_version": "1", "registry_snapshot": "s", "findings": []}`
)

// TestProjectFileFlags: --project-config, --ignore-file and --baseline replace the
// head-ref files at the scan root on scan, report (re-scan) and the bare command, so
// the Action can pass base-ref copies.
func TestProjectFileFlags(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"tokenhound.yaml":           "version: 1\nfail_on:\n  status: [live, unknown, dead, rate-limited, not-verified]\n",
		".tokenhound-ignore":        "id:th_0123456789abcdef\n",
		".tokenhound-baseline.json": pfBaselineOne,
	})
	base := t.TempDir()
	cfg := filepath.Join(base, "tokenhound.yaml")
	ign := filepath.Join(base, "ignore")
	bl := filepath.Join(base, "baseline.json")
	writeFile(t, cfg, "version: 1\nfail_on:\n  status: [live, unknown]\n")
	writeFile(t, ign, "")
	writeFile(t, bl, pfBaselineNone)

	var opts tokenhound.Options
	d := capture(scanDeps(t), &tokenhound.Report{}, &opts)
	for _, verb := range [][]string{{"scan", dir}, {"report", dir, "--format", "json"}} {
		args := append(slices.Clone(verb), "--project-config", cfg, "--ignore-file", ign, "--baseline", bl)
		r := runWith(t, d, args...)
		if r.code != ExitOK {
			t.Fatalf("%v: code=%d stderr=%q", verb, r.code, r.stderr)
		}
		if !slices.Equal(opts.FailOn.Statuses, []tokenhound.Status{tokenhound.StatusLive, tokenhound.StatusUnknown}) {
			t.Errorf("%v: statuses = %v (head-ref config read)", verb, opts.FailOn.Statuses)
		}
		if len(opts.Ignore) != 0 {
			t.Errorf("%v: ignore = %+v (head-ref ignore file read)", verb, opts.Ignore)
		}
		if opts.Baseline == nil || len(opts.Baseline.Findings) != 0 {
			t.Errorf("%v: baseline = %+v (head-ref baseline read)", verb, opts.Baseline)
		}
	}
	// Without the flags the head-ref files apply.
	if r := runWith(t, d, "scan", dir); r.code != ExitOK || len(opts.Ignore) != 1 || opts.Baseline == nil || len(opts.Baseline.Findings) != 1 {
		t.Errorf("defaults: code=%d ignore=%+v baseline=%+v", r.code, opts.Ignore, opts.Baseline)
	}

	// The bare command takes them too.
	isolateMachine(t)
	if r := runWith(t, d, "--project-config", cfg, "--ignore-file", ign, "--baseline", bl); r.code != ExitOK || len(opts.Ignore) != 0 {
		t.Errorf("bare: code=%d stderr=%q ignore=%+v", r.code, r.stderr, opts.Ignore)
	}
}

func TestProjectFileFlagErrors(t *testing.T) {
	dir := writeFiles(t, map[string]string{"tokenhound.yaml": "version: 1\n"})
	d := scanDeps(t)
	cfg := filepath.Join(dir, "tokenhound.yaml")
	r := runWith(t, d, "scan", dir, "--config", cfg, "--project-config", cfg)
	if r.code != ExitUsage || !strings.HasPrefix(r.stderr, "Error: --config and --project-config name the same file; give one\n") {
		t.Errorf("both: code=%d stderr=%q", r.code, r.stderr)
	}
	for _, flag := range []string{"--ignore-file", "--baseline"} {
		r := runWith(t, d, "scan", dir, flag, " ")
		if r.code != ExitUsage || !strings.HasPrefix(r.stderr, "Error: "+flag+" needs a file\n") {
			t.Errorf("%s empty: code=%d stderr=%q", flag, r.code, r.stderr)
		}
	}
	missing := filepath.Join(t.TempDir(), "none")
	r = runWith(t, d, "scan", dir, "--ignore-file", missing)
	if r.code != ExitUsage || r.stderr != "Error: ignore file \""+filepath.ToSlash(missing)+"\" cannot be read\n" {
		t.Errorf("missing ignore: code=%d stderr=%q", r.code, r.stderr)
	}
	// A missing baseline is no baseline; under --new-only a baseline_missing warning.
	r = runWith(t, d, "scan", dir, "--baseline", missing, "--new-only", "--format", "json")
	if r.code != ExitOK || !strings.Contains(r.stdout, `"code": "baseline_missing"`) {
		t.Errorf("missing baseline: code=%d stderr=%q", r.code, r.stderr)
	}
	// --project-config with a missing file is the --config error.
	r = runWith(t, d, "scan", dir, "--project-config", "ci/none.yaml")
	if r.code != ExitUsage || r.stderr != "Error: config file \"ci/none.yaml\" cannot be read\n" {
		t.Errorf("missing project config: code=%d stderr=%q", r.code, r.stderr)
	}
}
