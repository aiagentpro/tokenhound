package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files under testdata")

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing %s; run go test ./report/... -update", path)
	}
	if got != string(want) {
		t.Errorf("%s mismatch\n got: %q\nwant: %q", path, got, string(want))
	}
}

var (
	repo  = tokenhound.Target{Kind: tokenhound.TargetRepo, ID: "fixture-repo", Visibility: tokenhound.VisibilityUnknown}
	stdin = tokenhound.Target{Kind: tokenhound.TargetStdin, ID: "stdin", Visibility: tokenhound.VisibilityUnknown}
)

func meta(files int, ms int64) tokenhound.Meta {
	return tokenhound.Meta{
		SchemaVersion:    tokenhound.SchemaVersion,
		ToolVersion:      "1.2.3",
		RegistrySnapshot: "2026.11.13",
		GeneratedAt:      tokenhound.Timestamp(time.Unix(0, 0).UTC()),
		DurationMS:       ms,
		FilesScanned:     files,
	}
}

func cleanReport() *tokenhound.Report {
	return &tokenhound.Report{Meta: meta(3, 0), Targets: []tokenhound.Target{repo}, Grade: tokenhound.GradeA}
}

func finding(id, provider, redacted string, status tokenhound.Status, locs ...tokenhound.Location) tokenhound.Finding {
	return tokenhound.Finding{
		ID: id, Provider: provider, Detector: provider + ".key", Confidence: tokenhound.ConfidenceHigh,
		Redacted: redacted, Locations: locs, Status: status,
	}
}

func fileLoc(path string, line int) tokenhound.Location {
	return tokenhound.Location{Target: repo, Kind: tokenhound.LocationFile, Path: path, Line: line}
}

func usdp(v float64) *tokenhound.USD { u := tokenhound.USD(v); return &u }

// findingsReport has one row of every status, a suppressed row, a stdin row, +N more
// and a long, non-ASCII provider name.
func findingsReport() *tokenhound.Report {
	sup := finding("th_0000000000000005", "openai", "sk-pro...a1b2 (164)", tokenhound.StatusNotVerified,
		fileLoc("config/app.json", 12), fileLoc("config/b.json", 1), tokenhound.Location{Target: stdin, Kind: tokenhound.LocationStdin, Path: "-", Line: 2})
	sup.Suppressed, sup.SuppressionReason = true, "test_marker"
	live := finding("th_0000000000000001", "openai", "sk-pro...zzzz (164)", tokenhound.StatusLive, fileLoc("a.env", 1))
	live.DollarsAtRiskPerDay = usdp(2880)
	unver := finding("th_0000000000000002", "anthropic", "sk-ant...x9Qa (108)", tokenhound.StatusNotVerified, fileLoc(".env", 3))
	unver.PotentialDollarsAtRiskPerDay = usdp(95)
	dead := finding("th_0000000000000006", "openai", "sk-pro...dead (164)", tokenhound.StatusDead, fileLoc("old/key.txt", 4), fileLoc("old/key2.txt", 4))
	dead.DollarsAtRiskPerDay = usdp(0)
	return &tokenhound.Report{
		Meta:    meta(3, 1250),
		Targets: []tokenhound.Target{repo, stdin},
		Providers: map[string]tokenhound.ProviderInfo{
			"anthropic": {Name: "Anthropic"},
			"openai":    {Name: "OpenAI"},
			"longname":  {Name: "A Very Long Provider Name \xc3\xa9"},
		},
		Findings: []tokenhound.Finding{
			live, unver,
			finding("th_0000000000000003", "longname", "ln-k...yy (12)", tokenhound.StatusUnknown,
				tokenhound.Location{Target: stdin, Kind: tokenhound.LocationStdin, Path: "-", Line: 7}),
			finding("th_0000000000000004", "noname", "nn-abc...wxyz (40)", tokenhound.StatusRateLimited, fileLoc("no-line.txt", 0)),
			dead,
			finding("th_0000000000000007", "openai", "sk-pro...odd1 (164)", tokenhound.Status("weird\x1b[31m")),
			sup,
		},
		Grade: tokenhound.GradeD,
		GradeReasons: []string{
			"live_key: In repo fixture-repo: 1 live key, $2,880 a day at risk, under the $5,000.00 threshold.",
			"live_key: In machine local: 1 live key, $10.00 a day at risk, under the $5,000.00 threshold.",
		},
	}
}

func warningsReport() *tokenhound.Report {
	r := cleanReport()
	r.Meta.FilesScanned = 1
	r.Warnings = []tokenhound.Warning{{Code: tokenhound.CodeFileUnreadable, Location: "x", DetailCode: "permission_denied"}}
	return r
}

// termReport is a repo Report whose history was scanned and verification is on.
func termReport(files, commits int, grade tokenhound.Grade, reasons []string, fs ...tokenhound.Finding) *tokenhound.Report {
	m := meta(files, 1250)
	m.Verification, m.HistoryScanned, m.CommitsScanned = tokenhound.VerificationOn, true, commits
	return &tokenhound.Report{
		Meta: m, Targets: []tokenhound.Target{repo}, Findings: fs, Grade: grade, GradeReasons: reasons,
		Providers: map[string]tokenhound.ProviderInfo{"openai": {Name: "OpenAI"}, "groq": {Name: "Groq"}, "anthropic": {Name: "Anthropic"}},
	}
}

func liveF(id, provider string, dollars float64, loc ...tokenhound.Location) tokenhound.Finding {
	f := finding(id, provider, "sk-pro...a1b2 (164)", tokenhound.StatusLive, loc...)
	f.DollarsAtRiskPerDay = usdp(dollars)
	return f
}

func deadF(id string) tokenhound.Finding {
	f := finding(id, "openai", "sk-pro...dead (164)", tokenhound.StatusDead, fileLoc("old/key.txt", 4))
	f.DollarsAtRiskPerDay = usdp(0)
	return f
}

func unverF(id, provider string, status tokenhound.Status, potential float64, loc ...tokenhound.Location) tokenhound.Finding {
	f := finding(id, provider, "gsk_ab...cdef (56)", status, loc...)
	f.PotentialDollarsAtRiskPerDay = usdp(potential)
	return f
}

// terminalStates are the reporter states with goldens.
func terminalStates() map[string]*tokenhound.Report {
	live2 := termReport(120, 40, tokenhound.GradeD,
		[]string{"live_key: In repo fixture-repo: 2 live keys, $3,100 a day at risk, under the $5,000.00 threshold."},
		liveF("th_0000000000000001", "openai", 2880, fileLoc("a.env", 1), fileLoc("b.env", 2)),
		liveF("th_0000000000000002", "anthropic", 220, fileLoc("c.env", 3)),
		unverF("th_0000000000000003", "groq", tokenhound.StatusUnknown, 95, fileLoc("d.env", 4)),
	)
	one := termReport(5, 1, tokenhound.GradeF,
		[]string{"live_public: In repo fixture-repo: 1 live key in a public target, $0 a day at risk."},
		liveF("th_0000000000000001", "openai", 0, fileLoc("a.env", 1)))
	purge := deadF("th_0000000000000002")
	purge.Locations = []tokenhound.Location{commitLoc("old/key.txt", 4)}
	only := termReport(10, 8, tokenhound.GradeB,
		[]string{"other_finding: In repo fixture-repo: 3 findings, none live and none unverified with high confidence."},
		deadF("th_0000000000000001"), purge, deadF("th_0000000000000003"))
	offline := termReport(12, 0, tokenhound.GradeC,
		[]string{"unverified_high_confidence: In repo fixture-repo: 2 high-confidence keys not verified live or dead."},
		unverF("th_0000000000000001", "openai", tokenhound.StatusNotVerified, 95, fileLoc("a.env", 1)),
		unverF("th_0000000000000002", "anthropic", tokenhound.StatusNotVerified, 1200.5, fileLoc("b.env", 2)))
	offline.Meta.Verification, offline.Meta.HistoryScanned = tokenhound.VerificationOff, false
	rate := termReport(12, 3, tokenhound.GradeC,
		[]string{"unverified_high_confidence: In repo fixture-repo: 2 high-confidence keys not verified live or dead."},
		unverF("th_0000000000000001", "groq", tokenhound.StatusRateLimited, 40, fileLoc("a.env", 1)),
		unverF("th_0000000000000002", "groq", tokenhound.StatusRateLimited, 40, fileLoc("b.env", 2)))
	timeout := termReport(300, 0, tokenhound.GradeD,
		[]string{"live_key: In repo fixture-repo: 1 live key, $50 a day at risk, under the $5,000.00 threshold."},
		liveF("th_0000000000000001", "openai", 50, fileLoc("a.env", 1)))
	timeout.Meta.DurationMS = 120000
	timeout.Warnings = []tokenhound.Warning{
		{Code: tokenhound.CodeTimeout, Location: "-", DetailCode: "deadline_exceeded"},
		{Code: tokenhound.CodeTimeout, Location: "x", DetailCode: "deadline_exceeded"},
		{Code: tokenhound.CodeTimeout, Location: "y", DetailCode: "deadline_exceeded"},
	}
	git := termReport(9, 0, tokenhound.GradeA, []string{"clean: No findings."})
	git.Meta.HistoryScanned = false
	git.Warnings = []tokenhound.Warning{{Code: "git_not_found", Location: "-", DetailCode: "not_found"}}
	skipped := termReport(9, 2, tokenhound.GradeA, []string{"clean: No findings."})
	for range 13 {
		skipped.Warnings = append(skipped.Warnings, tokenhound.Warning{Code: tokenhound.CodeFileUnreadable, Location: "f", DetailCode: "permission_denied"})
	}
	skipped.Warnings = append(skipped.Warnings, tokenhound.Warning{Code: tokenhound.CodeFileTooLarge, Location: "g", DetailCode: ""},
		tokenhound.Warning{Code: tokenhound.CodeUntrustedConfigKey, Location: "k", DetailCode: "project_tier"})
	many := termReport(2301, 412, tokenhound.GradeD,
		[]string{"live_key: In repo fixture-repo: 23 live keys, $2,300 a day at risk, under the $5,000.00 threshold."})
	for i := range 23 {
		id := "th_" + strings.Repeat("0", 14) + string(rune('a'+i/10)) + string(rune('0'+i%10))
		many.Findings = append(many.Findings, liveF(id, "openai", 100, fileLoc("k"+string(rune('a'+i))+".env", i+1)))
	}
	clean := termReport(4812, 1203, tokenhound.GradeA, []string{"clean: No findings."})
	noHistory := termReport(4812, 0, tokenhound.GradeA, []string{"clean: No findings."})
	noHistory.Meta.HistoryScanned = false
	suppressed := termReport(40, 2, tokenhound.GradeA, []string{"clean: No findings."})
	for _, id := range []string{"th_0000000000000001", "th_0000000000000002", "th_0000000000000003"} {
		f := liveF(id, "openai", 10, fileLoc("test/fixture.env", 1))
		f.Suppressed, f.SuppressionReason = true, "test_marker"
		suppressed.Findings = append(suppressed.Findings, f)
	}
	return map[string]*tokenhound.Report{
		"clean": clean, "clean-no-history": noHistory, "all-suppressed": suppressed, "clean-meta": cleanReport(),
		"no-targets": {Meta: meta(0, 0)}, "live": live2, "live-singular": one, "only-dead": only, "offline": offline,
		"rate-limited": rate, "timeout": timeout, "git-missing": git, "skipped-files": skipped,
		"many": many, "narrow": live2, "warnings": warningsReport(), "findings": findingsReport(),
	}
}

// aliasStates are golden names that render an existing state with other options.
var aliasStates = map[string]string{
	"many-all": "many", "live-quiet": "live", "live-plain": "live", "live-120": "live", "rate-limited-plain": "rate-limited",
}

// termOptions are the render options of each state; the default is an 80 column table.
func termOptions(name string) TerminalOptions {
	switch name {
	case "many-all":
		return TerminalOptions{All: true}
	case "live-quiet":
		return TerminalOptions{Quiet: true}
	case "live-plain":
		return TerminalOptions{Plain: true}
	case "narrow":
		return TerminalOptions{Width: 60}
	case "live-120":
		return TerminalOptions{Width: 120}
	case "rate-limited-plain":
		return TerminalOptions{Plain: true}
	case "offline":
		return TerminalOptions{Rerun: "tokenhound scan .", RerunVerify: "tokenhound scan . --verify"}
	}
	return TerminalOptions{}
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func renderOpts(t *testing.T, r *tokenhound.Report, o TerminalOptions) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderWith(&buf, FormatTerminal, r, o); err != nil {
		t.Fatal(err)
	}
	for i, c := range buf.Bytes() {
		if c >= 0x80 || (c == 0x1b && !o.Color) || (c < 0x20 && c != '\n' && c != 0x1b) {
			t.Fatalf("byte %d is 0x%02x, want printable ASCII", i, c)
		}
	}
	return buf.String()
}

func render(t *testing.T, format string, r *tokenhound.Report) string {
	t.Helper()
	if format == FormatTerminal {
		return renderOpts(t, r, TerminalOptions{})
	}
	var buf bytes.Buffer
	if err := Render(&buf, format, r); err != nil {
		t.Fatal(err)
	}
	if format == FormatCard { // a PNG image; card_test checks its bytes
		return buf.String()
	}
	for i, c := range buf.Bytes() {
		if c >= 0x80 || c == 0x1b || (c < 0x20 && c != '\n') {
			t.Fatalf("%s byte %d is 0x%02x, want printable ASCII", format, i, c)
		}
	}
	return buf.String()
}

func TestTerminalGoldens(t *testing.T) {
	states := terminalStates()
	for alias, base := range aliasStates {
		states[alias] = states[base]
	}
	for name, r := range states {
		for _, color := range []bool{false, true} {
			o := termOptions(name)
			o.Color = color
			file := "term-" + name + "-nocolor.txt.golden"
			if color {
				file = "term-" + name + "-color.txt.golden"
			}
			t.Run(file, func(t *testing.T) {
				out := renderOpts(t, r, o)
				golden(t, file, out)
				if color {
					o.Color = false
					if plain := renderOpts(t, r, o); stripANSI(out) != plain {
						t.Errorf("colour changes more than codes:\n%q\n%q", stripANSI(out), plain)
					}
				}
			})
		}
	}
}

// nextLines are the lines of out that hold a Next command.
func nextLines(out string) []string {
	var got []string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimLeft(l, " "), "Next:") {
			got = append(got, l)
		}
	}
	return got
}

func TestTerminalShape(t *testing.T) {
	st := terminalStates()
	has := func(name string, want ...string) {
		t.Helper()
		out := renderOpts(t, st[name], termOptions(name))
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s lacks %q:\n%s", name, w, out)
			}
		}
	}
	for name := range st {
		out := renderOpts(t, st[name], termOptions(name))
		if n := len(nextLines(out)); n != 1 {
			t.Errorf("%s: want exactly one Next line, got %d:\n%s", name, n, out)
		}
		if strings.Contains(out, " \n") || strings.Contains(out, "\n\n\n") {
			t.Errorf("%s: trailing space or double blank line:\n%s", name, out)
		}
	}
	// The wide layout, exactly: meta, blank, headline, blank, rows, blank, Why, Next.
	const wide = "TokenHound 1.2.3  registry 2026.11.13\n" +
		"  scanned fixture-repo (120 files, 40 commits) in 1.3s\n" +
		"\n" +
		"  2 live keys, $3,100 a day at risk, grade D\n" +
		"\n" +
		"  LIVE     OpenAI     sk-pro...a1b2 (164)         $2,880/day  a.env:1 +1 more\n" +
		"  LIVE     Anthropic  sk-pro...a1b2 (164)           $220/day  c.env:3\n" +
		"  UNKNOWN  Groq       gsk_ab...cdef (56)   potential $95/day  d.env:4\n" +
		"\n" +
		"  Why D: In repo fixture-repo: 2 live keys, $3,100 a day at risk, under the $5,000.00 threshold.\n" +
		"  Next:  tokenhound fix th_0000000000000001\n"
	if out := renderOpts(t, st["live"], TerminalOptions{}); out != wide {
		t.Errorf("wide layout:\n%s\nwant:\n%s", out, wide)
	}
	// At 120 columns the meta line fits on one line; the rows are the same.
	if out := renderOpts(t, st["live"], TerminalOptions{Width: 120}); !strings.HasPrefix(out,
		"TokenHound 1.2.3  registry 2026.11.13  scanned fixture-repo (120 files, 40 commits) in 1.3s\n\n  2 live keys") ||
		!strings.Contains(out, "\n  LIVE     OpenAI     sk-pro...a1b2 (164)         $2,880/day  a.env:1 +1 more\n") {
		t.Errorf("120 columns:\n%s", out)
	}
	// Stacked (plain, or under 80 columns): same sections, no indent, no padding.
	const stacked = "TokenHound 1.2.3  registry 2026.11.13\n" +
		"scanned fixture-repo (120 files, 40 commits) in 1.3s\n" +
		"\n" +
		"2 live keys, $3,100 a day at risk, grade D\n" +
		"\n" +
		"status: LIVE\nprovider: OpenAI\nkey: sk-pro...a1b2 (164)\ndollars: $2,880/day\nlocation: a.env:1 +1 more\n" +
		"\n" +
		"status: LIVE\nprovider: Anthropic\nkey: sk-pro...a1b2 (164)\ndollars: $220/day\nlocation: c.env:3\n" +
		"\n" +
		"status: UNKNOWN\nprovider: Groq\nkey: gsk_ab...cdef (56)\ndollars: potential $95/day\nlocation: d.env:4\n" +
		"\n" +
		"Why D: In repo fixture-repo: 2 live keys, $3,100 a day at risk, under the $5,000.00 threshold.\n" +
		"Next: tokenhound fix th_0000000000000001\n"
	for _, o := range []TerminalOptions{{Plain: true}, {Width: 79}, {Width: 60}} {
		if out := renderOpts(t, st["live"], o); out != stacked {
			t.Errorf("%+v stacked:\n%s\nwant:\n%s", o, out, stacked)
		}
	}
	// Quiet prints only the headline, without indent.
	if q := renderOpts(t, st["live"], TerminalOptions{Quiet: true}); q != "2 live keys, $3,100 a day at risk, grade D\n" {
		t.Errorf("quiet = %q", q)
	}
	// Several Why reasons line up under the first in the wide layout.
	has("findings", "\n  Why D: In repo fixture-repo: 1 live key", "\n         In machine local: 1 live key", "\n  Next:  tokenhound fix th_0000000000000001\n")

	has("live-singular", "\n  1 live key, $0 a day at risk, grade F\n", "Why F: ")
	has("clean", "\n  No AI keys found in 4,812 files and 1,203 commits. Grade A.\n", "(4,812 files, 1,203 commits)",
		"\n  Next:  tokenhound hook install\n")
	has("clean-no-history", "\n  No AI keys found in 4,812 files. Grade A.\n", "history not scanned: add --history")
	has("clean-meta", "\n  No AI keys found in 3 files. Grade A.\n")
	has("all-suppressed", "\n  No AI keys found in 40 files and 2 commits. Grade A.\n\n  3 suppressed (see --format json)\n\n  Next:  tokenhound hook install\n")
	has("only-dead", "\n  No live keys. 3 dead keys still in history, grade B.\n", "  $0  old/key.txt:4", "Next:  tokenhound fix th_0000000000000002")
	has("offline", "verification off", "  UNVER  OpenAI     gsk_ab...cdef (56)        potential $95/day  a.env:1\n", "potential $1,200.50/day",
		"Next:  verification was off; to check which keys are live run: tokenhound scan . --verify\n", "history not scanned: add --history")
	has("rate-limited", "RATE-LTD", "\n  2 keys rate-limited by Groq; rerun later.\n", "\n  Next:  tokenhound scan\n")
	if out := renderOpts(t, st["rate-limited"], TerminalOptions{Plain: true}); !strings.Contains(out, "status: RATE-LTD\n") ||
		!strings.Contains(out, "location: b.env:2\n\n2 keys rate-limited by Groq; rerun later.\n") || !strings.HasSuffix(out, "\nNext: tokenhound scan\n") {
		t.Errorf("rate-limited plain:\n%s", out)
	}
	has("timeout", "Partial results: scan stopped at 120s. 3 sources incomplete.\nTokenHound 1.2.3")
	has("git-missing", "\n  git not found: .gitignore not applied\n")
	has("skipped-files", "\n  14 files skipped, see warnings\n", "\n  1 warning; see --format json.\n")
	has("findings", "WEIRD?[31M", "A Very Long Provider Nam ", "$2,880/day", "  stdin:7", "1 suppressed (see --format json)")
	has("many", "(2,301 files, 412 commits)", "23 live keys, $2,300 a day at risk")
	for name := range st {
		if out := renderOpts(t, st[name], termOptions(name)); strings.Contains(out, "NOT VERIFIED") {
			t.Errorf("%s: NOT VERIFIED is not a status word:\n%s", name, out)
		}
	}
	if timeout := renderOpts(t, st["timeout"], TerminalOptions{}); !strings.HasPrefix(timeout, "Partial results: ") {
		t.Errorf("partial banner is not line 1:\n%s", timeout)
	}
	if l := strings.Split(renderOpts(t, st["clean-meta"], TerminalOptions{}), "\n"); !strings.HasPrefix(l[0], "TokenHound 1.2.3  registry 2026.11.13  scanned fixture-repo (3 files) in 0.0s") {
		t.Errorf("meta line = %q", l[0])
	}
	// More than 20 rows: 20 rows, the +N line, and --all shows everything.
	many := renderOpts(t, st["many"], TerminalOptions{})
	if got := strings.Count(many, "  LIVE "); got != 20 || !strings.Contains(many, "\n  +3 more findings (see --format json)\n") {
		t.Errorf("many: %d rows\n%s", got, many)
	}
	if all := renderOpts(t, st["many"], TerminalOptions{All: true}); strings.Count(all, "  LIVE ") != 23 || strings.Contains(all, "more findings") {
		t.Errorf("--all:\n%s", all)
	}
	if capped := renderOpts(t, st["many"], TerminalOptions{MaxRows: 3}); strings.Count(capped, "  LIVE ") != 3 || !strings.Contains(capped, "+20 more findings") {
		t.Errorf("MaxRows:\n%s", capped)
	}
	one := termReport(1, 0, tokenhound.GradeD, nil, liveF("th_1", "openai", 1, fileLoc("a", 1)), liveF("th_2", "openai", 1, fileLoc("b", 1)))
	if out := renderOpts(t, one, TerminalOptions{MaxRows: 1}); !strings.Contains(out, "+1 more finding (see --format json)") {
		t.Errorf("singular more: %s", out)
	}
	big := termReport(1, 0, tokenhound.GradeD, nil)
	for range 1205 {
		big.Findings = append(big.Findings, liveF("th_1", "openai", 1000, fileLoc("a", 1)))
	}
	if out := renderOpts(t, big, TerminalOptions{}); !strings.Contains(out, "+1,185 more findings") || !strings.Contains(out, "1,205 live keys, $1,205,000 a day") {
		t.Errorf("thousands in the cap line or headline:\n%s", out[:min(len(out), 400)])
	}
	// Colour: words and letters stay, only codes are added.
	col := renderOpts(t, st["live"], TerminalOptions{Color: true})
	for _, want := range []string{"\x1b[31mLIVE\x1b[0m", "grade \x1b[33;1mD\x1b[0m", "Why \x1b[33;1mD\x1b[0m: ", "\x1b[33mUNKNOWN\x1b[0m"} {
		if !strings.Contains(col, want) {
			t.Errorf("colour output lacks %q:\n%q", want, col)
		}
	}
	if strings.Contains(renderOpts(t, st["live"], TerminalOptions{}), "\x1b") {
		t.Error("ANSI codes without Color")
	}
}

// TestTerminalCatalog checks every terminal golden: printable ASCII (ESC only in the
// colour goldens), no dash or ellipsis characters, exactly one Next line (none
// besides the headline under quiet), and grouped counts in the meta and headline.
func TestTerminalCatalog(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "term-*.txt.golden"))
	if err != nil || len(files) < 30 {
		t.Fatalf("goldens: %v %v", files, err)
	}
	ungrouped := regexp.MustCompile(`\d{4,} (files?|commits?|keys?|findings?|sources?)\b|\$\d{4,}`)
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(f)
		color := strings.HasSuffix(name, "-color.txt.golden")
		for i, c := range data {
			escOK := c == 0x1b && color
			if (c < 0x20 && c != '\n' && !escOK) || c >= 0x7f {
				t.Errorf("%s: byte %d is 0x%02x", name, i, c)
				break
			}
		}
		text := stripANSI(string(data))
		for _, bad := range []string{"\u2013", "\u2014", "\u2026", "NOT VERIFIED"} {
			if strings.Contains(text, bad) {
				t.Errorf("%s holds %q", name, bad)
			}
		}
		quiet := strings.Contains(name, "-quiet-")
		if n := len(nextLines(text)); (quiet && n != 0) || (!quiet && n != 1) {
			t.Errorf("%s: %d Next lines", name, n)
		}
		if quiet && strings.Count(text, "\n") != 1 {
			t.Errorf("%s: quiet prints more than the headline", name)
		}
		if strings.HasPrefix(name, "term-many-") || strings.HasPrefix(name, "term-clean-") {
			head, _, _ := strings.Cut(text, "\n\n  ") // meta lines
			rest := strings.TrimPrefix(text, head+"\n\n")
			headline, _, _ := strings.Cut(rest, "\n")
			if m := ungrouped.FindString(head + "\n" + headline); m != "" {
				t.Errorf("%s: ungrouped count %q", name, m)
			}
		}
	}
}

func TestTerminalColors(t *testing.T) {
	p := palette{on: true}
	for s, want := range map[tokenhound.Status]string{
		tokenhound.StatusLive: "31", tokenhound.StatusDead: "90", tokenhound.StatusUnknown: "33",
		tokenhound.StatusRateLimited: "35", tokenhound.StatusNotVerified: "2",
	} {
		if got := p.status(s, "W"); got != "\x1b["+want+"mW\x1b[0m" {
			t.Errorf("status %s = %q", s, got)
		}
	}
	for g, want := range map[tokenhound.Grade]string{
		tokenhound.GradeA: "32", tokenhound.GradeB: "32", tokenhound.GradeC: "33", tokenhound.GradeD: "33;1", tokenhound.GradeF: "31;1",
	} {
		if got := p.grade(g); got != "\x1b["+want+"m"+string(g)+"\x1b[0m" {
			t.Errorf("grade %s = %q", g, got)
		}
	}
	if (palette{}).grade(tokenhound.GradeF) != "F" || (palette{}).status(tokenhound.StatusLive, "LIVE") != "LIVE" {
		t.Error("colour off must add nothing")
	}
}

func TestNextRules(t *testing.T) {
	st := terminalStates()
	last := func(out string) string {
		return out[strings.LastIndex(strings.TrimSuffix(out, "\n"), "\n")+1:]
	}
	for name, want := range map[string]string{
		"live":             "tokenhound fix th_0000000000000001", // rule 1, over the unknown row
		"findings":         "tokenhound fix th_0000000000000001",
		"offline":          verifyOffReason + "tokenhound scan . --verify", // rule 2, verification off
		"rate-limited":     "tokenhound scan",                              // rule 2, Rerun empty
		"only-dead":        "tokenhound fix th_0000000000000002",
		"clean":            "tokenhound hook install",
		"clean-no-history": "tokenhound hook install",
		"all-suppressed":   "tokenhound hook install",
		"git-missing":      "tokenhound hook install",
		"skipped-files":    "tokenhound hook install",
	} {
		out := renderOpts(t, st[name], termOptions(name))
		if got := last(out); got != "  Next:  "+want+"\n" {
			t.Errorf("%s: last line %q, want %q", name, got, want)
		}
		o := termOptions(name)
		o.Plain = true
		if got := last(renderOpts(t, st[name], o)); got != "Next: "+want+"\n" {
			t.Errorf("%s plain: last line %q", name, got)
		}
	}
	unver := unverF("th_0000000000000009", "groq", tokenhound.StatusNotVerified, 1, fileLoc("u", 1))
	unknown := unverF("th_000000000000000a", "groq", tokenhound.StatusUnknown, 1, fileLoc("u", 1))
	sup := liveF("th_000000000000000b", "openai", 1, fileLoc("s", 1))
	sup.Suppressed = true
	dead := deadF("th_000000000000000c")
	for _, c := range []struct {
		name  string
		fs    []tokenhound.Finding
		rerun string
		want  string
	}{
		{"unverified beats dead", []tokenhound.Finding{dead, unver}, "tokenhound scan ./repo", "tokenhound scan ./repo"},
		{"unknown is unverified", []tokenhound.Finding{dead, unknown}, "", "tokenhound scan"},
		{"rerun is ASCII", []tokenhound.Finding{unver}, "tokenhound scan '\xc3\xa9\x1b'", "tokenhound scan '??'"},
		{"suppressed live is not visible", []tokenhound.Finding{sup, dead}, "", "tokenhound fix th_000000000000000c"},
		{"first dead without a commit location", []tokenhound.Finding{deadF("th_1"), deadF("th_2")}, "", "tokenhound fix th_1"},
		{"only suppressed", []tokenhound.Finding{sup}, "x", "tokenhound hook install"},
	} {
		r := termReport(1, 0, tokenhound.GradeC, nil, c.fs...)
		if got := last(renderOpts(t, r, TerminalOptions{Rerun: c.rerun})); got != "  Next:  "+c.want+"\n" {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// Verification off: --verify with the reason, RerunVerify when given.
	off := termReport(1, 0, tokenhound.GradeC, nil, unver)
	off.Meta.Verification = tokenhound.VerificationOff
	if got := last(renderOpts(t, off, TerminalOptions{Rerun: "tokenhound scan ./repo"})); got != "  Next:  "+verifyOffReason+"tokenhound scan --verify\n" {
		t.Errorf("verification off without RerunVerify: %q", got)
	}
	if got := last(renderOpts(t, off, TerminalOptions{RerunVerify: "tokenhound scan ./repo --verify"})); got != "  Next:  "+verifyOffReason+"tokenhound scan ./repo --verify\n" {
		t.Errorf("verification off: %q", got)
	}
	// The command ends the line: nothing after it, so a pasted line runs in any shell.
	if strings.Contains(verifyOffReason, "#") || !strings.HasSuffix(verifyOffReason, "run: ") {
		t.Errorf("the reason must come before the command: %q", verifyOffReason)
	}
	if len(nextRules) != 4 {
		t.Errorf("nextRules has %d rules, want 4", len(nextRules))
	}
}

// TestDeadHeadline: the dead-only headline says where the keys are, by the source
// that found them.
func TestDeadHeadline(t *testing.T) {
	staged := func(id string) tokenhound.Finding {
		f := deadF(id)
		f.Locations = []tokenhound.Location{{Target: repo, Kind: tokenhound.LocationStaged, Path: "app.env", Line: 1}}
		return f
	}
	inCommit := deadF("th_c")
	inCommit.Locations = append(inCommit.Locations, commitLoc("old/key.txt", 4))
	machine := deadF("th_m")
	machine.Locations = []tokenhound.Location{{Target: tokenhound.Target{Kind: tokenhound.TargetMachine, ID: "local"},
		Kind: tokenhound.LocationSurface, Path: "~/.claude.json"}}
	for _, c := range []struct {
		name string
		fs   []tokenhound.Finding
		want string
	}{
		{"staged", []tokenhound.Finding{staged("th_1")}, "No live keys. 1 dead key staged, grade B."},
		{"working tree", []tokenhound.Finding{deadF("th_1"), deadF("th_2")}, "No live keys. 2 dead keys in the working tree, grade B."},
		{"history wins", []tokenhound.Finding{staged("th_1"), inCommit}, "No live keys. 2 dead keys still in history, grade B."},
		{"mixed staged and tree", []tokenhound.Finding{staged("th_1"), deadF("th_2")}, "No live keys. 2 dead keys found, grade B."},
		{"machine", []tokenhound.Finding{machine}, "No live keys. 1 dead key found, grade B."},
	} {
		r := termReport(1, 0, tokenhound.GradeB, nil, c.fs...)
		if got := renderOpts(t, r, TerminalOptions{Quiet: true}); got != c.want+"\n" {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestTerminalIsPure: the same Report and options give the same bytes, the Report is
// not modified, and the reporter source reads no environment, clock, network or registry.
func TestTerminalIsPure(t *testing.T) {
	for name, r := range terminalStates() {
		before, _ := json.Marshal(r)
		a := renderOpts(t, r, TerminalOptions{Color: true})
		b := renderOpts(t, r, TerminalOptions{Color: true})
		after, _ := json.Marshal(r)
		if a != b || !bytes.Equal(before, after) {
			t.Errorf("%s: not pure", name)
		}
	}
	for _, f := range []string{"terminal.go", "terminal_rows.go"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, banned := range []string{"\"os\"", "\"time\"", "\"net/http\"", "internal/registry", "internal/netx", "Getenv", "LookupEnv"} {
			if strings.Contains(string(src), banned) {
				t.Errorf("%s uses %s", f, banned)
			}
		}
	}
}

// TestTerminalLeak: the terminal output never holds more of a key than its redacted
// form (AD-3).
func TestTerminalLeak(t *testing.T) {
	const key = "sk-proj-abcdefghijklmnopqrstuvwxyz0123456789TOKENHOUNDTEST"
	r := findingsReport()
	for i := range r.Findings {
		r.Findings[i].Redacted = "sk-pro...TEST (58)"
	}
	for _, o := range []TerminalOptions{{}, {Color: true, All: true}, {Plain: true}, {Quiet: true}} {
		out := stripANSI(renderOpts(t, r, o))
		for i := 0; i+11 <= len(key); i++ {
			if strings.Contains(out, key[i:i+11]) {
				t.Fatalf("output leaks %q", key[i:i+11])
			}
		}
	}
}

func compileSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "schema", "report.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	const url = "https://github.com/aiagentpro/tokenhound/docs/schema/report.v1.json"
	if err := c.AddResource(url, doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile(url)
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

func TestJSON(t *testing.T) {
	sch := compileSchema(t)
	r := findingsReport()
	r.Findings = r.Findings[:5] // drop the invalid status
	for name, rep := range map[string]*tokenhound.Report{"clean.json.golden": cleanReport(), "findings.json.golden": r} {
		t.Run(name, func(t *testing.T) {
			out := render(t, FormatJSON, rep)
			golden(t, name, out)
			if !strings.HasSuffix(out, "}\n") || !strings.Contains(out, "\n  \"meta\": {\n    \"schema_version\": 1,") {
				t.Errorf("not two-space indented and newline-terminated:\n%s", out)
			}
			inst, err := jsonschema.UnmarshalJSON(strings.NewReader(out))
			if err != nil {
				t.Fatal(err)
			}
			if err := sch.Validate(inst); err != nil {
				t.Errorf("does not validate: %v", err)
			}
			var back tokenhound.Report
			if err := json.Unmarshal([]byte(out), &back); err != nil {
				t.Fatal(err)
			}
			if back.Meta != rep.Meta {
				t.Errorf("meta round trip = %+v, want %+v", back.Meta, rep.Meta)
			}
		})
	}
	out := render(t, FormatJSON, findingsReport())
	if !strings.Contains(out, `"name": "A Very Long Provider Name \u00e9"`) {
		t.Errorf("non-ASCII not escaped")
	}
	h := cleanReport()
	h.Meta.ToolVersion = "<a&b>\U0001F600"
	if out := render(t, FormatJSON, h); !strings.Contains(out, `"tool_version": "<a&b>\ud83d\ude00"`) {
		t.Errorf("HTML escaped or surrogates wrong:\n%s", out)
	}
	h.Meta.ToolVersion = `\u003c"\`
	out = render(t, FormatJSON, h)
	var back tokenhound.Report
	if err := json.Unmarshal([]byte(out), &back); err != nil || back.Meta.ToolVersion != h.Meta.ToolVersion {
		t.Errorf("escaped backslash not preserved: %q (%v)", back.Meta.ToolVersion, err)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestRenderErrors(t *testing.T) {
	var buf bytes.Buffer
	if err := Render(&buf, FormatJSON, nil); !errors.Is(err, ErrNilReport) {
		t.Errorf("nil report: %v", err)
	}
	if err := Render(&buf, "csv", cleanReport()); !errors.Is(err, ErrUnknownFormat) {
		t.Errorf("unknown format: %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("wrote %q on error", buf.String())
	}
	for _, f := range Formats() {
		if err := Render(failWriter{}, f, cleanReport()); !errors.Is(err, ErrWrite) {
			t.Errorf("%s: write failure: %v", f, err)
		}
	}
	bad := cleanReport()
	bad.Findings = []tokenhound.Finding{finding("th_1", "openai", "k", tokenhound.StatusLive)}
	neg := tokenhound.USD(-1)
	bad.Findings[0].DollarsAtRiskPerDay = &neg
	if err := Render(&buf, FormatJSON, bad); err == nil {
		t.Error("unencodable report rendered")
	}
	if got := Formats(); strings.Join(got, ",") != "terminal,json,sarif,gha,card,badge" {
		t.Errorf("Formats = %v", got)
	}
}

func TestPure(t *testing.T) {
	r := findingsReport()
	for _, f := range Formats() {
		if a, b := render(t, f, r), render(t, f, r); a != b {
			t.Errorf("%s not deterministic", f)
		}
	}
}

func TestJSONMetaAdditions(t *testing.T) {
	sch := compileSchema(t)
	r := cleanReport()
	r.Meta.Verification, r.Meta.HistoryScanned, r.Meta.CommitsScanned = tokenhound.VerificationOff, true, 12
	r.Grades = []tokenhound.TargetGrade{{Target: repo, Grade: tokenhound.GradeA, Reasons: []string{"clean: No findings."}}}
	r.GradeReasons = []string{"clean: In repo fixture-repo: no findings."}
	out := render(t, FormatJSON, r)
	for _, want := range []string{`"verification": "off"`, `"history_scanned": true`, `"commits_scanned": 12`} {
		if !strings.Contains(out, want) {
			t.Errorf("JSON lacks %s:\n%s", want, out)
		}
	}
	inst, err := jsonschema.UnmarshalJSON(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if err := sch.Validate(inst); err != nil {
		t.Errorf("does not validate: %v", err)
	}
	var back tokenhound.Report
	if err := json.Unmarshal([]byte(out), &back); err != nil || back.Meta != r.Meta {
		t.Errorf("round trip = %+v (%v)", back.Meta, err)
	}
	// Absent when unset, so older Reports stay valid.
	if out := render(t, FormatJSON, cleanReport()); strings.Contains(out, "verification") || strings.Contains(out, "history_scanned") {
		t.Errorf("unset meta fields marshalled:\n%s", out)
	}
	r.Meta.Verification = "maybe"
	inst, _ = jsonschema.UnmarshalJSON(strings.NewReader(render(t, FormatJSON, r)))
	if sch.Validate(inst) == nil {
		t.Error("schema accepts verification = maybe")
	}
}

func TestSurfacesCheckedInJSON(t *testing.T) {
	sch := compileSchema(t)
	r := cleanReport()
	r.Grades = []tokenhound.TargetGrade{{Target: repo, Grade: tokenhound.GradeA, Reasons: []string{"clean: No findings."}}}
	r.GradeReasons = []string{"clean: In repo fixture-repo: no findings."}
	r.SurfacesChecked = []tokenhound.SurfaceStatus{{SurfaceID: "codex", Status: tokenhound.SurfaceFound}, {SurfaceID: "cursor", Status: tokenhound.SurfaceNotInstalled}}
	out := render(t, FormatJSON, r)
	if !strings.Contains(out, `"surfaces_checked": [`) || !strings.Contains(out, `"status": "not_installed"`) {
		t.Errorf("JSON lacks surfaces_checked:\n%s", out)
	}
	inst, err := jsonschema.UnmarshalJSON(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if err := sch.Validate(inst); err != nil {
		t.Errorf("does not validate: %v", err)
	}
	if out := render(t, FormatJSON, cleanReport()); strings.Contains(out, "surfaces_checked") {
		t.Errorf("surfaces_checked marshalled for a scan without surfaces:\n%s", out)
	}
}

// TestTerminalNotScanned: the CLI's "not scanned" parts join the meta line, and a
// machine-only scan has no "history not scanned" part.
func TestTerminalNotScanned(t *testing.T) {
	r := cleanReport()
	r.Targets = []tokenhound.Target{{Kind: tokenhound.TargetMachine, ID: "local", Visibility: tokenhound.VisibilityUnknown}}
	out := renderOpts(t, r, TerminalOptions{NotScanned: []string{"repo not scanned"}})
	meta := strings.Join(strings.SplitN(out, "\n", 3)[:2], "\n") // the meta line wraps at 80 columns
	if !strings.Contains(meta, "scanned local (") || !strings.Contains(meta, "repo not scanned") || strings.Contains(out, "history not scanned") {
		t.Errorf("meta line = %q", meta)
	}
	if out := renderOpts(t, r, TerminalOptions{}); strings.Contains(out, "repo not scanned") {
		t.Errorf("not-scanned part without the option:\n%s", out)
	}
	// Control characters in a part are replaced.
	if out := renderOpts(t, r, TerminalOptions{NotScanned: []string{"x\x1b[31m"}}); strings.Contains(out, "\x1b") {
		t.Error("escape sequence reached the output")
	}
}

func TestTerminalMetaCountsBinarySkipped(t *testing.T) {
	st := terminalStates()
	r := *st["clean"]
	r.Meta.BinarySkipped = 1
	if out := renderOpts(t, &r, TerminalOptions{}); !strings.Contains(out, "  1 binary file skipped") {
		t.Errorf("singular:\n%s", out)
	}
	r.Meta.BinarySkipped = 3
	if out := renderOpts(t, &r, TerminalOptions{}); !strings.Contains(out, "  3 binary files skipped") {
		t.Errorf("plural:\n%s", out)
	}
	r.Meta.BinarySkipped = 0
	if out := renderOpts(t, &r, TerminalOptions{}); strings.Contains(out, "binary") {
		t.Errorf("zero count shown:\n%s", out)
	}
}

// TestTerminalNewOnlyLine: under NewOnly the notes count the unsuppressed findings
// whose new_vs_baseline is false (singular and plural); without NewOnly, or with no
// baselined finding, there is no line.
func TestTerminalNewOnlyLine(t *testing.T) {
	no, yes := false, true
	r := *terminalStates()["live"]
	r.Findings = slices.Clone(r.Findings)
	r.Findings[0].NewVsBaseline = &no
	r.Findings[1].NewVsBaseline = &yes
	const one = "\n  1 baselined finding not counted for failure (--new-only)\n"
	if out := renderOpts(t, &r, TerminalOptions{NewOnly: true}); !strings.Contains(out, one) {
		t.Errorf("singular:\n%s", out)
	}
	if out := renderOpts(t, &r, TerminalOptions{}); strings.Contains(out, "baselined") {
		t.Errorf("line without NewOnly:\n%s", out)
	}
	r.Findings[1].NewVsBaseline = &no
	r.Findings[2].NewVsBaseline = &no
	if out := renderOpts(t, &r, TerminalOptions{NewOnly: true}); !strings.Contains(out, "\n  3 baselined findings not counted for failure (--new-only)\n") {
		t.Errorf("plural:\n%s", out)
	}
	r.Findings[2].Suppressed = true
	if out := renderOpts(t, &r, TerminalOptions{NewOnly: true}); !strings.Contains(out, "\n  2 baselined findings not counted") {
		t.Errorf("suppressed counted:\n%s", out)
	}
	clean := terminalStates()["clean"]
	if out := renderOpts(t, clean, TerminalOptions{NewOnly: true}); strings.Contains(out, "baselined") {
		t.Errorf("clean:\n%s", out)
	}
}
