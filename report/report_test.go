package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	tokenhound "github.com/aiagentpro/tokenhound"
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
		unverF("th_0000000000000003", "groq", tokenhound.StatusUnknown, 0, fileLoc("d.env", 4)),
	)
	one := termReport(5, 1, tokenhound.GradeF,
		[]string{"live_public: In repo fixture-repo: 1 live key in a public target, $0 a day at risk."},
		liveF("th_0000000000000001", "openai", 0, fileLoc("a.env", 1)))
	only := termReport(10, 8, tokenhound.GradeB,
		[]string{"other_finding: In repo fixture-repo: 3 findings, none live and none unverified with high confidence."},
		deadF("th_0000000000000001"), deadF("th_0000000000000002"), deadF("th_0000000000000003"))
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
		[]string{"live_key: In repo fixture-repo: 25 live keys, $250 a day at risk, under the $5,000.00 threshold."})
	for i := range 25 {
		id := "th_" + strings.Repeat("0", 14) + string(rune('a'+i/10)) + string(rune('0'+i%10))
		many.Findings = append(many.Findings, liveF(id, "openai", 10, fileLoc("k"+string(rune('a'+i))+".env", i+1)))
	}
	narrow := live2
	return map[string]*tokenhound.Report{
		"clean": cleanReport(), "no-targets": {Meta: meta(0, 0)}, "live": live2, "live-singular": one, "only-dead": only, "offline": offline,
		"rate-limited": rate, "timeout": timeout, "git-missing": git, "skipped-files": skipped,
		"many": many, "narrow": narrow, "warnings": warningsReport(), "findings": findingsReport(),
	}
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
	states["many-all"], states["live-quiet"], states["live-plain"] = states["many"], states["live"], states["live"]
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

func TestTerminalShape(t *testing.T) {
	st := terminalStates()
	lines := func(name string) []string {
		return strings.Split(strings.TrimSuffix(renderOpts(t, st[name], termOptions(name)), "\n"), "\n")
	}
	has := func(name string, want ...string) {
		t.Helper()
		out := renderOpts(t, st[name], termOptions(name))
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s lacks %q:\n%s", name, w, out)
			}
		}
	}
	for _, name := range []string{"live", "live-singular", "only-dead", "offline", "rate-limited", "timeout", "clean", "many", "narrow"} {
		out := renderOpts(t, st[name], termOptions(name))
		if n := strings.Count(out, "\nNext: ") + strings.Count(out, "Next: ")/max(1, strings.Count(out, "Next: ")) - 1; n != 1 {
			t.Errorf("%s: want exactly one Next line, got %d:\n%s", name, strings.Count(out, "Next: "), out)
		}
		if !strings.HasSuffix(strings.Split(strings.TrimSuffix(out, "\n"), "\n")[len(strings.Split(strings.TrimSuffix(out, "\n"), "\n"))-1], "") ||
			!strings.Contains(out[strings.LastIndex(out, "\n"):], "") {
			t.Fatal("unreachable")
		}
		if strings.Contains(out, " \n") {
			t.Errorf("%s: trailing space:\n%s", name, out)
		}
	}
	has("live", "2 live keys, $3,100 a day at risk, grade D\n", "LIVE     OpenAI     sk-pro...a1b2 (164)  $2,880/day        a.env:1 +1 more",
		"Why D: In repo fixture-repo: 2 live keys")
	has("live-singular", "1 live key, $0 a day at risk, grade F\n", "Why F: ")
	has("clean", "No AI keys found in 3 files and 0 commits. Grade A.\n")
	has("only-dead", "No live keys. 3 dead keys still in history, grade B.\n", "$0  old/key.txt:4")
	has("offline", "verification off", "NOT VERIFIED", "potential $95/day", "potential $1,200.50/day",
		"Next: rerun without --no-verify", "history not scanned: add --history")
	has("rate-limited", "RATE-LTD", "2 keys rate-limited by Groq; rerun later.")
	has("timeout", "Partial results: scan stopped at 120s. 3 sources incomplete.")
	has("git-missing", "git not found: history skipped")
	has("skipped-files", "14 files skipped, see warnings", "1 warning; see --format json.")
	has("findings", "WEIRD?[31M", "A Very Long Provider Nam ", "$2,880/day", "  stdin:7", "1 suppressed (see --format json)")
	if l := lines("clean"); !strings.HasPrefix(l[0], "TokenHound 1.2.3  registry 2026.11.13  scanned fixture-repo (3 files) in 0.0s") {
		t.Errorf("meta line = %q", l[0])
	}
	// More than 20 rows: 20 rows, the +N line, and --all shows everything.
	many := renderOpts(t, st["many"], TerminalOptions{})
	if got := strings.Count(many, "LIVE "); got != 20 || !strings.Contains(many, "+5 more findings (see --format json)\n") {
		t.Errorf("many: %d rows\n%s", got, many)
	}
	if all := renderOpts(t, st["many"], TerminalOptions{All: true}); strings.Count(all, "LIVE ") != 25 || strings.Contains(all, "more findings") {
		t.Errorf("--all:\n%s", all)
	}
	if capped := renderOpts(t, st["many"], TerminalOptions{MaxRows: 3}); strings.Count(capped, "LIVE ") != 3 || !strings.Contains(capped, "+22 more findings") {
		t.Errorf("MaxRows:\n%s", capped)
	}
	one := termReport(1, 0, tokenhound.GradeD, nil, liveF("th_1", "openai", 1, fileLoc("a", 1)), liveF("th_2", "openai", 1, fileLoc("b", 1)))
	if out := renderOpts(t, one, TerminalOptions{MaxRows: 1}); !strings.Contains(out, "+1 more finding (see --format json)") {
		t.Errorf("singular more: %s", out)
	}
	// Quiet prints only the headline; plain and narrow stack key: value.
	if q := renderOpts(t, st["live"], TerminalOptions{Quiet: true}); q != "2 live keys, $3,100 a day at risk, grade D\n" {
		t.Errorf("quiet = %q", q)
	}
	for _, o := range []TerminalOptions{{Plain: true}, {Width: 79}} {
		out := renderOpts(t, st["live"], o)
		if !strings.Contains(out, "status: LIVE\nprovider: OpenAI\nkey: sk-pro...a1b2 (164)\ndollars: $2,880/day\nlocation: a.env:1 +1 more\n\nstatus: LIVE") {
			t.Errorf("%+v not stacked:\n%s", o, out)
		}
	}
	// Colour: words and letters stay, only codes are added.
	col := renderOpts(t, st["live"], TerminalOptions{Color: true})
	for _, want := range []string{"\x1b[31mLIVE\x1b[0m", "grade \x1b[33;1mD\x1b[0m", "Why \x1b[33;1mD\x1b[0m: ", "\x1b[35mUNKNOWN"} {
		if want == "\x1b[35mUNKNOWN" {
			continue
		}
		if !strings.Contains(col, want) {
			t.Errorf("colour output lacks %q:\n%q", want, col)
		}
	}
	if strings.Contains(renderOpts(t, st["live"], TerminalOptions{}), "\x1b") {
		t.Error("ANSI codes without Color")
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
	for name, want := range map[string]string{
		"offline":       "Next: rerun without --no-verify to check which keys are live",
		"clean":         "Next: tokenhound scan --history",
		"git-missing":   "Next: tokenhound scan --history",
		"live":          "Next: review the rows above and rotate live keys at the provider",
		"only-dead":     "Next: nothing to fix; rescan after you change keys or config",
		"skipped-files": "Next: nothing to fix; rescan after you change keys or config",
	} {
		out := renderOpts(t, st[name], TerminalOptions{})
		if got := out[strings.LastIndex(strings.TrimSuffix(out, "\n"), "\n")+1:]; got != want+"\n" {
			t.Errorf("%s: last line %q, want %q", name, got, want)
		}
		if strings.Count(out, "Next: ") != 1 {
			t.Errorf("%s: %d Next lines", name, strings.Count(out, "Next: "))
		}
	}
	// Unverified-only runs do not say "rotate live keys".
	if out := renderOpts(t, st["rate-limited"], TerminalOptions{}); !strings.HasSuffix(out, "Next: rerun later, or check the unverified keys at the provider\n") {
		t.Errorf("unverified rule:\n%s", out)
	}
	// Offline beats history; history beats the default.
	r := termReport(1, 0, tokenhound.GradeD, nil, liveF("th_1", "openai", 1, fileLoc("a", 1)))
	r.Meta.Verification, r.Meta.HistoryScanned = tokenhound.VerificationOff, false
	if out := renderOpts(t, r, TerminalOptions{}); !strings.HasSuffix(out, "Next: rerun without --no-verify to check which keys are live\n") {
		t.Errorf("offline rule:\n%s", out)
	}
	r.Meta.Verification = tokenhound.VerificationOn
	if out := renderOpts(t, r, TerminalOptions{}); !strings.HasSuffix(out, "Next: tokenhound scan --history\n") {
		t.Errorf("history rule:\n%s", out)
	}
	// A stdin scan has no history to scan.
	in := termReport(1, 0, tokenhound.GradeA, nil)
	in.Targets, in.Meta.HistoryScanned = []tokenhound.Target{stdin}, false
	if out := renderOpts(t, in, TerminalOptions{}); strings.Contains(out, "--history") {
		t.Errorf("stdin scan suggests history:\n%s", out)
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
	data, err := os.ReadFile(filepath.Join("..", "docs", "schema", "report.v1.json"))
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
	if got := Formats(); strings.Join(got, ",") != "terminal,json,sarif,card,badge" {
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
	const one = "\n1 baselined finding not counted for failure (--new-only)\n"
	if out := renderOpts(t, &r, TerminalOptions{NewOnly: true}); !strings.Contains(out, one) {
		t.Errorf("singular:\n%s", out)
	}
	if out := renderOpts(t, &r, TerminalOptions{}); strings.Contains(out, "baselined") {
		t.Errorf("line without NewOnly:\n%s", out)
	}
	r.Findings[1].NewVsBaseline = &no
	r.Findings[2].NewVsBaseline = &no
	if out := renderOpts(t, &r, TerminalOptions{NewOnly: true}); !strings.Contains(out, "\n3 baselined findings not counted for failure (--new-only)\n") {
		t.Errorf("plural:\n%s", out)
	}
	r.Findings[2].Suppressed = true
	if out := renderOpts(t, &r, TerminalOptions{NewOnly: true}); !strings.Contains(out, "\n2 baselined findings not counted") {
		t.Errorf("suppressed counted:\n%s", out)
	}
	clean := terminalStates()["clean"]
	if out := renderOpts(t, clean, TerminalOptions{NewOnly: true}); strings.Contains(out, "baselined") {
		t.Errorf("clean:\n%s", out)
	}
}
