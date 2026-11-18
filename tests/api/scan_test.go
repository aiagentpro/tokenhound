package api_test

import (
	"context"
	"errors"
	"io"
	"iter"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// The Findings method has the iter.Seq shape, so callers can range over it.
var _ iter.Seq[tokenhound.Finding] = (&tokenhound.Results{}).Findings

func TestScanExample(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	text, err := keygen.Expand(reg, `OPENAI_API_KEY={{key "openai"}}`+"\n"+`ANTHROPIC_API_KEY={{key "anthropic"}}`+"\n", 77)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}

	results, err := tokenhound.Scan(context.Background(), tokenhound.Options{
		Verify:          tokenhound.VerifyOptions{Disabled: true},
		Sources:         []tokenhound.Source{tokenhound.Path(dir), tokenhound.Reader("-", strings.NewReader(text))},
		IncludeTestKeys: true,
		Deterministic:   true,
		ToolVersion:     "0.0.0-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	var events []tokenhound.Event
	for e := range results.Events() {
		events = append(events, e)
	}
	report := results.Wait()

	var ids []string
	var last *tokenhound.USD
	for f := range results.Findings {
		ids = append(ids, f.ID)
		// Findings arrive in report order: potential dollars descending.
		if p := f.PotentialDollarsAtRiskPerDay; p == nil || (last != nil && *p > *last) {
			t.Errorf("finding %s potential dollars %v after %v", f.ID, p, last)
		} else {
			last = p
		}
		if len(f.Locations) != 2 || f.Locations[1].Kind != tokenhound.LocationStdin || f.Locations[1].Path != "-" {
			t.Errorf("locations = %+v", f.Locations)
		}
		if f.Status != tokenhound.StatusNotVerified || f.StatusReason != "verification_off" || f.Suppressed {
			t.Errorf("finding = %+v", f)
		}
	}
	if len(ids) != 2 || slices.Contains(ids, "") {
		t.Errorf("finding ids = %v", ids)
	}
	for i, f := range report.Findings {
		if f.ID != ids[i] {
			t.Errorf("Findings and Wait disagree at %d", i)
		}
	}
	for f := range results.Findings {
		_ = f
		break // stopping early must be safe
	}
	if len(events) != 4 {
		t.Errorf("got %d events, want 4", len(events))
	}
	if report.Meta.ToolVersion != "0.0.0-test" || report.Grade != tokenhound.GradeC ||
		!report.Meta.GeneratedAt.Time().Equal(time.Unix(0, 0)) || report.Meta.DurationMS != 0 {
		t.Errorf("meta %+v grade %s", report.Meta, report.Grade)
	}
}

func TestScanSuppressesTestKeys(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	key, err := keygen.Key(reg, "openai", 78)
	if err != nil {
		t.Fatal(err)
	}
	results, err := tokenhound.Scan(context.Background(), tokenhound.Options{
		Verify:  tokenhound.VerifyOptions{Disabled: true},
		Sources: []tokenhound.Source{tokenhound.Reader("-", strings.NewReader("k="+key))},
	})
	if err != nil {
		t.Fatal(err)
	}
	report := results.Wait()
	if len(report.Findings) != 1 {
		t.Fatalf("got %d findings", len(report.Findings))
	}
	f := report.Findings[0]
	if !f.Suppressed || f.SuppressionReason != "test_marker" || f.StatusReason != "suppressed" || report.Grade != tokenhound.GradeA {
		t.Errorf("finding %+v grade %s", f, report.Grade)
	}
}

func TestScanTimeout(t *testing.T) {
	pr, pw := io.Pipe() // never written: the read blocks until the timeout
	t.Cleanup(func() { _ = pw.Close() })
	const timeout = 100 * time.Millisecond
	start := time.Now()
	results, err := tokenhound.Scan(context.Background(), tokenhound.Options{
		Verify:  tokenhound.VerifyOptions{Disabled: true},
		Sources: []tokenhound.Source{tokenhound.Reader("-", pr)},
		Timeout: timeout,
	})
	if err != nil {
		t.Fatal(err)
	}
	report := results.Wait()
	if elapsed := time.Since(start); elapsed > timeout+3*time.Second {
		t.Fatalf("Wait took %v", elapsed)
	}
	want := []tokenhound.Warning{{Code: tokenhound.CodeTimeout, Location: "-", DetailCode: "deadline_exceeded"}}
	if !slices.Equal(report.Warnings, want) {
		t.Errorf("warnings = %v, want %v", report.Warnings, want)
	}
}

func TestScanErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := tokenhound.Scan(ctx, tokenhound.Options{}); !errors.Is(err, tokenhound.ErrNoSources) {
		t.Errorf("no sources: %v", err)
	}
	bad := []tokenhound.Source{
		{},
		tokenhound.Path(""),
		tokenhound.Reader("x", nil),
		tokenhound.Path(filepath.Join(t.TempDir(), "missing")),
	}
	for i, s := range bad {
		if _, err := tokenhound.Scan(ctx, tokenhound.Options{Sources: []tokenhound.Source{s}}); !errors.Is(err, tokenhound.ErrInvalidSource) {
			t.Errorf("bad source %d: %v", i, err)
		}
	}
}

func TestSourceNames(t *testing.T) {
	for _, tc := range []struct {
		s    tokenhound.Source
		want string
	}{
		{tokenhound.Path("a/b"), "a/b"},
		{tokenhound.Stdin(), "-"},
		{tokenhound.Reader("", strings.NewReader("")), "-"},
		{tokenhound.Reader("pasted", strings.NewReader("")), "pasted"},
		{tokenhound.MachineSurfaces(), "surfaces"},
		{tokenhound.ProjectSurfaces("work/app"), "work/app"},
	} {
		if got := tc.s.String(); got != tc.want {
			t.Errorf("String() = %q, want %q", got, tc.want)
		}
	}
}

func TestScanFilesScanned(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("nothing here\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		src  tokenhound.Source
		want int
	}{
		{tokenhound.Path(dir), 3},
		{tokenhound.Reader("-", strings.NewReader("x")), 1},
	} {
		results, err := tokenhound.Scan(context.Background(), tokenhound.Options{Sources: []tokenhound.Source{tc.src}, Verify: tokenhound.VerifyOptions{Disabled: true}})
		if err != nil {
			t.Fatal(err)
		}
		if got := results.Wait().Meta.FilesScanned; got != tc.want {
			t.Errorf("%s: files_scanned = %d, want %d", tc.src, got, tc.want)
		}
	}
}

// TestScanNeverReadsConfig: the library uses only Options. With TOKENHOUND_* and CI
// set and a tokenhound.yaml that would shrink the file limit to 1 byte in the scanned
// directory, a Scan with zero policy still finds the key and reports no config
// warnings.
func TestScanNeverReadsConfig(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	text, err := keygen.Expand(reg, `OPENAI_API_KEY={{key "openai"}}`+"\n", 91)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := map[string]string{
		".env":            text,
		"tokenhound.yaml": "limits: {max_file_bytes: 1}\nfail_on: {status: [dead]}\nping: true\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CI", "true")
	t.Setenv("TOKENHOUND_LIMITS_MAX_FILE_BYTES", "1")
	t.Setenv("TOKENHOUND_VERIFY", "false")
	t.Setenv("TOKENHOUND_TIMEOUT", "1ns")
	results, err := tokenhound.Scan(context.Background(), tokenhound.Options{
		Verify:          tokenhound.VerifyOptions{Disabled: true},
		Sources:         []tokenhound.Source{tokenhound.Path(dir)},
		IncludeTestKeys: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	report := results.Wait()
	if len(report.Findings) != 1 || report.Meta.FilesScanned != 2 {
		t.Errorf("findings = %d, files = %d", len(report.Findings), report.Meta.FilesScanned)
	}
	if len(report.Warnings) != 0 {
		t.Errorf("warnings = %v", report.Warnings)
	}
}

// TestScanLimitsAndWarnings: Options.Limits.MaxFileBytes skips larger files and
// streams with file_too_large, and Options.Warnings reach the Report.
func TestScanLimitsAndWarnings(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(strings.Repeat("x", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "small.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	extra := tokenhound.Warning{Code: tokenhound.CodeUntrustedConfigKey, Location: "tokenhound.yaml:1:ping", DetailCode: "project_tier"}
	results, err := tokenhound.Scan(context.Background(), tokenhound.Options{
		Verify:   tokenhound.VerifyOptions{Disabled: true},
		Sources:  []tokenhound.Source{tokenhound.Path(dir), tokenhound.Reader("-", strings.NewReader(strings.Repeat("y", 65)))},
		Limits:   tokenhound.Limits{MaxFileBytes: 64},
		Warnings: []tokenhound.Warning{extra},
	})
	if err != nil {
		t.Fatal(err)
	}
	report := results.Wait()
	want := []tokenhound.Warning{
		{Code: tokenhound.CodeFileTooLarge, Location: "-", DetailCode: "size_limit"},
		{Code: tokenhound.CodeFileTooLarge, Location: "big.txt", DetailCode: "size_limit"},
		extra,
	}
	if !slices.Equal(report.Warnings, want) || report.Meta.FilesScanned != 1 {
		t.Errorf("warnings = %v files = %d", report.Warnings, report.Meta.FilesScanned)
	}
}

func TestScanProgressAndMeta(t *testing.T) {
	results, err := tokenhound.Scan(context.Background(), tokenhound.Options{
		Verify:  tokenhound.VerifyOptions{Disabled: true},
		Grade:   tokenhound.GradeOptions{FThresholdUSDPerDay: 100},
		Sources: []tokenhound.Source{tokenhound.Reader("-", strings.NewReader("nothing here\n"))},
	})
	if err != nil {
		t.Fatal(err)
	}
	rep := results.Wait()
	if files, commits := results.Progress(); files != 1 || commits != 0 {
		t.Errorf("Progress = %d, %d", files, commits)
	}
	if rep.Meta.Verification != tokenhound.VerificationOff || rep.Grade != tokenhound.GradeA || len(rep.GradeReasons) != 1 {
		t.Errorf("meta = %+v, grade %s, reasons %q", rep.Meta, rep.Grade, rep.GradeReasons)
	}
}

// TestSurfaceSources scans a fake home and a project through the public constructors.
func TestSurfaceSources(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses unix paths")
	}
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	write := func(p, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".npmrc"), "registry=https://registry.example.invalid/\n")
	write(filepath.Join(root, ".env"), "NOT_A_KEY=hello-there\n")
	res, err := tokenhound.Scan(context.Background(), tokenhound.Options{
		Sources: []tokenhound.Source{tokenhound.MachineSurfaces(), tokenhound.ProjectSurfaces(root)},
		Verify:  tokenhound.VerifyOptions{Disabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	rep := res.Wait()
	status := map[string]string{}
	for _, s := range rep.SurfacesChecked {
		status[s.SurfaceID] = s.Status
	}
	if status["npmrc"] != tokenhound.SurfaceFound || status["dotenv"] != tokenhound.SurfaceFound || status["codex"] != tokenhound.SurfaceNotInstalled {
		t.Errorf("statuses = %v", status)
	}
	if rep.Meta.FilesScanned != 2 {
		t.Errorf("files scanned = %d, want 2", rep.Meta.FilesScanned)
	}
	// A project source needs a root.
	if _, err := tokenhound.Scan(context.Background(), tokenhound.Options{Sources: []tokenhound.Source{tokenhound.ProjectSurfaces("")}}); !errors.Is(err, tokenhound.ErrInvalidSource) {
		t.Errorf("empty project root: %v", err)
	}
	if _, err := tokenhound.Scan(context.Background(), tokenhound.Options{Sources: []tokenhound.Source{tokenhound.ProjectSurfaces(filepath.Join(root, "missing"))}}); !errors.Is(err, tokenhound.ErrInvalidSource) {
		t.Errorf("missing project root: %v", err)
	}
}
