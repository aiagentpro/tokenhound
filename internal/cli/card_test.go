package cli

import (
	"bytes"
	"context"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/aiagentpro/tokenhound/pkg/report"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

const cardAlt = "2 live keys, $3,100 a day at risk, grade D"

// cardReport has 2 live keys worth $3,100 a day at grade D, in a repo target whose
// name, path and provider must not reach the card, badge or alt text.
func cardReport() *tokenhound.Report {
	usd := func(v float64) *tokenhound.USD { u := tokenhound.USD(v); return &u }
	target := tokenhound.Target{Kind: tokenhound.TargetRepo, ID: "secret-repo-name"}
	loc := tokenhound.Location{Target: target, Kind: tokenhound.LocationFile, Path: "private/dir/app.env", Line: 1}
	return &tokenhound.Report{
		Meta:    tokenhound.Meta{SchemaVersion: tokenhound.SchemaVersion, ToolVersion: "1.2.3", FilesScanned: 4},
		Targets: []tokenhound.Target{target},
		Grade:   tokenhound.GradeD,
		Findings: []tokenhound.Finding{
			{ID: "th_00000000000000a1", Provider: "openai", Detector: "openai.project", Redacted: "sk-pro...a1b2 (164)",
				Status: tokenhound.StatusLive, DollarsAtRiskPerDay: usd(2880), Locations: []tokenhound.Location{loc}},
			{ID: "th_00000000000000a2", Provider: "anthropic", Detector: "anthropic.api", Redacted: "sk-ant...x9Qa (108)",
				Status: tokenhound.StatusLive, DollarsAtRiskPerDay: usd(220), Locations: []tokenhound.Location{loc}},
		},
	}
}

// cardRun runs `scan . <args>` against rep with stdout a TTY when outTTY. Only
// stderr is checked for ASCII: stdout may carry a PNG.
func cardRun(t *testing.T, rep *tokenhound.Report, outTTY bool, args ...string) (r result, scanned bool) {
	t.Helper()
	var out, errOut bytes.Buffer
	d := scanDeps(t)
	d.scan = func(context.Context, tokenhound.Options) (*tokenhound.Report, error) {
		scanned = true
		return rep, nil
	}
	d.isTTY = func(w io.Writer) bool { return outTTY && w == io.Writer(&out) }
	code := run(append([]string{"scan", "."}, args...), &out, &errOut, d)
	r = result{code: code, stdout: out.String(), stderr: errOut.String()}
	assertASCII(t, args, result{stderr: r.stderr})
	return r, scanned
}

func altLines(src string) string {
	return "Alt text: " + cardAlt + "\n" + `<img src="` + src + `" alt="` + cardAlt + `">` + "\n"
}

func checkPNG(t *testing.T, b []byte) {
	t.Helper()
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width != report.CardWidth || cfg.Height != report.CardHeight {
		t.Fatalf("not a 1200x630 PNG: %+v %v", cfg, err)
	}
}

func checkMode(t *testing.T, path string) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("%s mode = %v, want 0600", path, fi.Mode().Perm())
	}
}

func TestScanCardToFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.png")
	r, _ := cardRun(t, cardReport(), true, "--format", "card", "-o", path)
	if r.code != ExitFindings || r.stdout != "" {
		t.Fatalf("code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
	}
	if !strings.HasPrefix(r.stderr, altLines("c.png")) || !strings.Contains(r.stderr, cardAlt+"\n") ||
		!strings.Contains(r.stderr, "TokenHound 1.2.3") {
		t.Errorf("stderr:\n%s", r.stderr)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	checkPNG(t, b)
	checkMode(t, path)
	var want bytes.Buffer
	if err := report.RenderCard(&want, report.CardDataFrom(cardReport(), "")); err != nil || !bytes.Equal(b, want.Bytes()) {
		t.Errorf("file is not RenderCard of the report (%v)", err)
	}

	// --quiet keeps the alt text but drops the summary.
	r, _ = cardRun(t, cardReport(), false, "--format", "card", "-o", path, "--quiet")
	if r.code != ExitFindings || r.stderr != altLines("c.png") {
		t.Errorf("quiet: code=%d stderr=%q", r.code, r.stderr)
	}
}

func TestScanCardToTTY(t *testing.T) {
	r, scanned := cardRun(t, cardReport(), true, "--format", "card")
	want := "Error: PNG output needs -o <dir> or a redirect\n" +
		"Usage: tokenhound scan [path|-] [flags]\n"
	if r.code != ExitUsage || r.stdout != "" || r.stderr != want || scanned {
		t.Errorf("code=%d scanned=%v stdout=%q stderr=%q", r.code, scanned, r.stdout, r.stderr)
	}
}

func TestScanCardPiped(t *testing.T) {
	r, _ := cardRun(t, cardReport(), false, "--format", "card")
	if r.code != ExitFindings {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	checkPNG(t, []byte(r.stdout))
	if !strings.HasPrefix(r.stderr, altLines("tokenhound.png")) {
		t.Errorf("stderr:\n%s", r.stderr)
	}
}

func TestScanCardLabel(t *testing.T) {
	dir := t.TempDir()
	plain, labelled := filepath.Join(dir, "a.png"), filepath.Join(dir, "b.png")
	cardRun(t, cardReport(), false, "--format", "card", "-o", plain)
	r, _ := cardRun(t, cardReport(), false, "--format", "card", "-o", labelled, "--card-label", "acme/api")
	if !strings.HasPrefix(r.stderr, altLines("b.png")) {
		t.Errorf("label changed the alt text:\n%s", r.stderr)
	}
	a, _ := os.ReadFile(plain)
	b, _ := os.ReadFile(labelled)
	var want bytes.Buffer
	_ = report.RenderCard(&want, report.CardDataFrom(cardReport(), "acme/api"))
	if bytes.Equal(a, b) || !bytes.Equal(b, want.Bytes()) {
		t.Error("--card-label not drawn")
	}

	for _, args := range [][]string{
		{"--card-label", "x"},
		{"--format", "json", "--card-label", "x"},
		{"--format", "badge", "--card-label", ""},
	} {
		r, scanned := cardRun(t, cardReport(), false, args...)
		if r.code != ExitUsage || scanned || !strings.HasPrefix(r.stderr, "Error: --card-label applies only to --format card\n") {
			t.Errorf("%q: code=%d stderr=%q", args, r.code, r.stderr)
		}
	}
}

func TestScanBadge(t *testing.T) {
	var want bytes.Buffer
	if err := report.RenderBadge(&want, cardReport()); err != nil {
		t.Fatal(err)
	}
	r, _ := cardRun(t, cardReport(), true, "--format", "badge")
	if r.code != ExitFindings || r.stdout != want.String() {
		t.Errorf("stdout: code=%d %q", r.code, r.stdout)
	}
	if strings.Contains(r.stderr, "Alt text") {
		t.Errorf("badge printed card alt text:\n%s", r.stderr)
	}
	path := filepath.Join(t.TempDir(), "b.svg")
	r, _ = cardRun(t, cardReport(), false, "--format", "badge", "-o", path)
	b, err := os.ReadFile(path)
	if r.code != ExitFindings || r.stdout != "" || err != nil || string(b) != want.String() {
		t.Errorf("file: code=%d err=%v", r.code, err)
	}
	checkMode(t, path)
	if !strings.Contains(want.String(), "D &#183; 2 live") {
		t.Errorf("badge:\n%s", want.String())
	}
}

func TestScanSeveralFormatsWithImages(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	r, _ := cardRun(t, cardReport(), true, "--format", "json,card,badge", "-o", out)
	if r.code != ExitFindings || r.stdout != "" {
		t.Fatalf("code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
	}
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "tokenhound.json,tokenhound.png,tokenhound.svg" {
		t.Errorf("files = %v", names)
	}
	b, _ := os.ReadFile(filepath.Join(out, "tokenhound.png"))
	checkPNG(t, b)
	if !strings.HasPrefix(r.stderr, altLines("tokenhound.png")) {
		t.Errorf("stderr:\n%s", r.stderr)
	}
}

// TestImageFormatsOnReportVerbs: every verb that renders a Report implements the
// registry's formats, card and badge included; the other verbs do not, and only scan
// and report take --card-label.
func TestImageFormatsOnReportVerbs(t *testing.T) {
	root := newApp(io.Discard, io.Discard, scanDeps(t)).root()
	verbs := map[string]*cobra.Command{"": root}
	for _, c := range root.Commands() {
		verbs[c.Name()] = c
	}
	for _, name := range []string{"", "scan", "agents", "report"} {
		got := implementedFormats(verbs[name])
		if !slices.Equal(got, report.Formats()) || !slices.Contains(got, formatCard) || !slices.Contains(got, formatBadge) {
			t.Errorf("%q implements %v", name, got)
		}
	}
	for _, name := range []string{"fix", "providers", "version", "baseline"} {
		if slices.Contains(implementedFormats(verbs[name]), formatCard) {
			t.Errorf("%s implements card", name)
		}
	}
	for name, c := range verbs {
		want := name == "scan" || name == "report"
		if has := c.Flags().Lookup(flagCardLabel) != nil; has != want {
			t.Errorf("%q --card-label = %v", name, has)
		}
	}
	for _, args := range [][]string{{"version", "--format", "card"}, {"providers", "--format", "badge"}} {
		r := runWith(t, scanDeps(t), args...)
		if r.code != ExitUsage || !strings.Contains(r.stderr, "is not available in this version") {
			t.Errorf("%q: code=%d stderr=%q", args, r.code, r.stderr)
		}
	}
}

func TestCardAndBadgeCarryNoReportDetail(t *testing.T) {
	dir := t.TempDir()
	r, _ := cardRun(t, cardReport(), false, "--format", "card,badge", "-o", dir, "--quiet")
	outputs := map[string]string{"stderr": r.stderr}
	for _, name := range []string{"tokenhound.png", "tokenhound.svg"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		outputs[name] = string(b)
	}
	for where, s := range outputs {
		for _, banned := range []string{"secret-repo-name", "private/dir", "app.env", "openai", "anthropic", "th_0", "sk-pro", "sk-ant", "a1b2", "x9Qa"} {
			if strings.Contains(s, banned) {
				t.Errorf("%s contains %q", where, banned)
			}
		}
	}
}

// TestReportCardLabel: report renders a saved Report as a card with --card-label, and
// rejects --card-label without the card format.
func TestReportCardLabel(t *testing.T) {
	fx := newFixFixture(t)
	offline, _ := offlineReport(t, fx)
	saved := writeReportFile(t, offline)
	dir := inTempDir(t)
	plain := runWith(t, reportFromDeps(t), "report", "--from", saved, "--format", "card", "-o", "a.png", "--quiet")
	labelled := runWith(t, reportFromDeps(t), "report", "--from", saved, "--format", "card", "-o", "b.png", "--quiet", "--card-label", "acme/api")
	if plain.code != ExitOK || labelled.code != ExitOK || !strings.HasPrefix(labelled.stderr, "Alt text: ") ||
		!strings.Contains(labelled.stderr, `<img src="b.png" alt=`) {
		t.Fatalf("plain=%d labelled=%d stderr=%q", plain.code, labelled.code, labelled.stderr)
	}
	a, _ := os.ReadFile(filepath.Join(dir, "a.png"))
	b, _ := os.ReadFile(filepath.Join(dir, "b.png"))
	checkPNG(t, b)
	if bytes.Equal(a, b) {
		t.Error("--card-label not drawn")
	}
	r := runWith(t, reportFromDeps(t), "report", "--from", saved, "--format", "json", "--card-label", "x")
	if r.code != ExitUsage || !strings.HasPrefix(r.stderr, "Error: --card-label applies only to --format card\n") {
		t.Errorf("label without card: code=%d stderr=%q", r.code, r.stderr)
	}
}
