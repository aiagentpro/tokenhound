package model

import (
	"bytes"
	"encoding/json"
	"flag"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

var update = flag.Bool("update", false, "rewrite golden files under testdata")

const schemaPath = "../../docs/schema/report.v1.json"

func ptr[T any](v T) *T { return &v }

func ts(s string) Timestamp {
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return Timestamp(v)
}

// fullReport returns a Report with every field populated.
func fullReport() Report {
	repo := Target{Kind: TargetRepo, ID: "github.com/example/app", Visibility: VisibilityPublic}
	machine := Target{Kind: TargetMachine, ID: "machine", Visibility: VisibilityPrivate}
	return Report{
		Meta: Meta{
			SchemaVersion:    SchemaVersion,
			ToolVersion:      "0.1.0",
			RegistrySnapshot: "2026.11.13",
			GeneratedAt:      ts("2026-11-13T10:20:30+02:00"),
			DurationMS:       1234,
			FilesScanned:     42,
		},
		Targets: []Target{repo, machine},
		Providers: map[string]ProviderInfo{
			"openai": {Name: "OpenAI", RevokeURL: "https://platform.openai.com/api-keys", RotateDoc: "https://platform.openai.com/docs"},
		},
		Detectors: map[string]DetectorInfo{
			"openai.project-key": {Provider: "openai", Name: "project-key"},
		},
		Findings: []Finding{{
			ID:            "th_0123456789abcdef",
			Provider:      "openai",
			Detector:      "openai.project-key",
			AlsoMatchedBy: []string{"openai.legacy-user-key"},
			Confidence:    ConfidenceHigh,
			Redacted:      "sk-pro...a1b2 (51)",
			CredentialParts: []CredentialPart{
				{Name: "access_key_id", Redacted: "sk-pro...a1b2 (51)"},
				{Name: "secret_access_key", Redacted: "abcd...yz (16)"},
			},
			Locations: []Location{
				{
					Target: repo, Kind: LocationCommit, Path: "src/config.py", Line: 12, Column: 9,
					Commit: "0123456789abcdef0123456789abcdef01234567", Author: "dev@example.com",
					Date: ts("2026-01-02T03:04:05Z"), Branch: "main",
				},
				{Target: machine, Kind: LocationSurface, Path: "~/.claude/settings.json", SurfaceID: "claude-code.settings", Field: "env.OPENAI_API_KEY"},
				{Target: repo, Kind: LocationNotebook, Path: "nb/demo.ipynb", Cell: 3, Line: 1, Column: 1},
				{Target: Target{Kind: TargetImage, ID: "example/app:1", Visibility: VisibilityUnknown}, Kind: LocationImage, Path: "app/.env", Layer: "sha256:abc"},
			},
			Suppressed:        true,
			SuppressionReason: "test_marker",
			NewVsBaseline:     ptr(true),
			Status:            StatusLive,
			StatusReason:      "unexpected_response",
			Verified:          true,
			VerifyEvidence: &VerifyEvidence{
				Tier: "tier-2", Org: "org-example", Project: "proj-example",
				Scopes: []string{"model.read"}, Limits: map[string]string{"requests_per_min": "5000"},
			},
			Tier:                         "tier-2",
			Scopes:                       []string{"model.read"},
			Org:                          "org-example",
			FirstSeen:                    &FirstSeen{Commit: "0123456789abcdef0123456789abcdef01234567", Author: "dev@example.com", Date: ts("2026-01-02T03:04:05Z")},
			AgeDays:                      ptr(315),
			DollarsAtRiskPerDay:          ptr(USD(720)),
			PotentialDollarsAtRiskPerDay: ptr(USD(12.5)),
			DollarsMethod: &DollarsMethod{
				Formula: "min(limit_per_min x unit_price_usd x 1440 / price_unit_size, cap_usd_per_day)",
				Tier:    "tier-2", TierSource: "default", Assumed: true,
				LimitPerMin: 5000, LimitSource: "tier", LimitUnit: "requests",
				UnitPriceUSD: 0.1, PriceUnitSize: 1, Model: "model-example",
				CapUSDPerDay: ptr(USD(1000)), SpendAsOf: "2026-11-13",
			},
			FixPlan: &FixPlan{Steps: []FixStep{
				{N: 1, Kind: FixRevoke, Title: "Revoke the key", Detail: "Revoke the key.", URL: "https://platform.openai.com/api-keys"},
				{N: 2, Kind: FixPurge, Title: "Remove the key from history", Command: "git filter-repo --path src/config.py --invert-paths",
					Locations: []Location{{Target: repo, Kind: LocationCommit, Path: "src/config.py", Line: 3, Commit: "0123456789abcdef0123456789abcdef01234567"}}},
			}},
		}},
		Warnings: []Warning{{Code: CodeReadFailed, Location: "src/broken.bin", DetailCode: "permission_denied"}},
		Grades: []TargetGrade{
			{Target: repo, Grade: GradeF, Reasons: []string{"live key in a public repo"}},
			{Target: machine, Grade: GradeD, Reasons: []string{"live key"}},
		},
		Grade:        GradeF,
		GradeReasons: []string{"live key in a public repo"},
	}
}

func compileSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	data, err := os.ReadFile(schemaPath)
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

func validateJSON(sch *jsonschema.Schema, data []byte) error {
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return err
	}
	return sch.Validate(inst)
}

func TestReportGolden(t *testing.T) {
	got, err := json.MarshalIndent(fullReport(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", "report-full.json.golden")
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s; run go test ./model -update", path)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("report JSON differs from %s; run go test ./model -update\ngot:\n%s", path, got)
	}
	if err := validateJSON(compileSchema(t), want); err != nil {
		t.Errorf("golden does not validate: %v", err)
	}
	for _, s := range []string{`"schema_version": 1`, `"dollars_at_risk_per_day": 720.00`, `"unit_price_usd": 0.10`, `"generated_at": "2026-11-13T08:20:30Z"`} {
		if !bytes.Contains(want, []byte(s)) {
			t.Errorf("golden lacks %s", s)
		}
	}
}

func TestSchemaRejects(t *testing.T) {
	sch := compileSchema(t)
	base, err := json.Marshal(fullReport())
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		mutate func(m map[string]any)
	}{
		{"schema_version 2", func(m map[string]any) { meta(m)["schema_version"] = 2 }},
		{"money 1.234", func(m map[string]any) { finding(m)["dollars_at_risk_per_day"] = json.Number("1.234") }},
		{"negative money", func(m map[string]any) { finding(m)["dollars_at_risk_per_day"] = json.Number("-1.00") }},
		{"non-UTC time", func(m map[string]any) { meta(m)["generated_at"] = "2026-11-13T10:20:30+02:00" }},
		{"fractional seconds", func(m map[string]any) { meta(m)["generated_at"] = "2026-11-13T10:20:30.5Z" }},
		{"not a date", func(m map[string]any) { meta(m)["generated_at"] = "2026-13-45T10:20:30Z" }},
		{"unknown status", func(m map[string]any) { finding(m)["status"] = "bogus" }},
		{"unknown warning code", func(m map[string]any) {
			m["warnings"].([]any)[0].(map[string]any)["code"] = "bogus_code"
		}},
		{"bad detail code", func(m map[string]any) {
			m["warnings"].([]any)[0].(map[string]any)["detail_code"] = "Has Spaces"
		}},
		{"extra property", func(m map[string]any) { finding(m)["raw_key"] = "x" }},
		{"extra meta property", func(m map[string]any) { meta(m)["extra"] = true }},
		{"missing files_scanned", func(m map[string]any) { delete(meta(m), "files_scanned") }},
		{"negative files_scanned", func(m map[string]any) { meta(m)["files_scanned"] = -1 }},
		{"bad id", func(m map[string]any) { finding(m)["id"] = "th_XYZ" }},
		{"missing findings", func(m map[string]any) { delete(m, "findings") }},
		{"bad grade", func(m map[string]any) { m["grade"] = "E" }},
		{"surface status unknown", func(m map[string]any) {
			m["surfaces_checked"] = []any{map[string]any{"surface_id": "codex", "status": "missing"}}
		}},
		{"surface status extra property", func(m map[string]any) {
			m["surfaces_checked"] = []any{map[string]any{"surface_id": "codex", "status": "found", "path": "~/x"}}
		}},
		{"surface id not kebab", func(m map[string]any) {
			m["surfaces_checked"] = []any{map[string]any{"surface_id": "Codex CLI", "status": "found"}}
		}},
		{"line 0", func(m map[string]any) {
			finding(m)["locations"].([]any)[0].(map[string]any)["line"] = 0
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := decode(t, base)
			tc.mutate(m)
			data, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			if validateJSON(sch, data) == nil {
				t.Errorf("schema accepted %s", tc.name)
			}
		})
	}
}

func decode(t *testing.T, data []byte) map[string]any {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var m map[string]any
	if err := d.Decode(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

func meta(m map[string]any) map[string]any { return m["meta"].(map[string]any) }

func finding(m map[string]any) map[string]any {
	return m["findings"].([]any)[0].(map[string]any)
}

func TestSchemaEnumsMatchModel(t *testing.T) {
	data, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Defs map[string]struct {
			Enum       []string `json:"enum"`
			Properties map[string]struct {
				Enum []string `json:"enum"`
			} `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	cases := map[string][]string{
		"status":        strs(statuses),
		"confidence":    strs(confidences),
		"grade":         strs(grades),
		"location_kind": strs(locationKinds),
		"target_kind":   strs(targetKinds),
		"visibility":    strs(visibilities),
	}
	for def, want := range cases {
		if got := s.Defs[def].Enum; !slices.Equal(got, want) {
			t.Errorf("schema %s enum = %v, model = %v", def, got, want)
		}
	}
	if got := s.Defs["finding"].Properties["suppression_reason"].Enum; !slices.Equal(got, SuppressionReasons()) {
		t.Errorf("schema suppression_reason enum = %v, SuppressionReasons() = %v", got, SuppressionReasons())
	}
	got := slices.Clone(s.Defs["warning"].Properties["code"].Enum)
	slices.Sort(got)
	if !slices.Equal(got, WarningCodes()) {
		t.Errorf("schema warning codes = %v, WarningCodes() = %v", got, WarningCodes())
	}
}

func strs[T ~string](in []T) []string {
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = string(v)
	}
	return out
}

func TestSuppressionReasonsOrder(t *testing.T) {
	want := []string{"ignore_id", "ignore_detector", "ignore_path", "ignore_loc", "inline_allow", "test_marker", "imported_allowlist"}
	got := SuppressionReasons()
	if !slices.Equal(got, want) {
		t.Errorf("SuppressionReasons() = %v", got)
	}
	got[0] = "mutated"
	if SuppressionReasons()[0] == "mutated" {
		t.Error("SuppressionReasons returns shared storage")
	}
}

func TestIgnoreEnums(t *testing.T) {
	for _, k := range []IgnoreKind{IgnorePath, IgnoreID, IgnoreDetector, IgnoreLoc} {
		if !k.Valid() {
			t.Errorf("%q not valid", k)
		}
	}
	if IgnoreKind("regex").Valid() || IgnoreScope("org").Valid() || !IgnoreScopeMachine.Valid() || !IgnoreScopeProject.Valid() {
		t.Error("ignore enum validity wrong")
	}
	data, err := json.Marshal(IgnoreRule{Kind: IgnoreLoc, Pattern: "a.go", Line: 3, Scope: IgnoreScopeProject, Source: ".tokenhound-ignore", SourceLine: 2})
	if err != nil || string(data) != `{"kind":"loc","pattern":"a.go","line":3,"scope":"project","source":".tokenhound-ignore","source_line":2}` {
		t.Errorf("marshal = %s %v", data, err)
	}
}

func TestWarningCodesSortedAndSnake(t *testing.T) {
	codes := WarningCodes()
	if !slices.IsSorted(codes) || len(codes) != 14 || !slices.Contains(codes, CodeDecodeDepthLimit) || !slices.Contains(codes, CodeBenchmarkNetworkBlocked) || !slices.Contains(codes, CodeBaselineMissing) {
		t.Errorf("WarningCodes() = %v", codes)
	}
	for _, c := range codes {
		if c != strings.ToLower(c) || strings.ContainsAny(c, " -") {
			t.Errorf("code %q is not snake_case", c)
		}
	}
	codes[0] = "mutated"
	if WarningCodes()[0] == "mutated" {
		t.Error("WarningCodes returns shared storage")
	}
}

func TestGenericDetectorIDs(t *testing.T) {
	if DetectorGenericHighEntropy != ProviderGeneric+"."+DetectorGenericHighEntropyName {
		t.Errorf("generic detector id %q is not <provider>.<name>", DetectorGenericHighEntropy)
	}
}

func TestUSDMarshal(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{0, "0.00"},
		{math.Copysign(0, -1), "0.00"},
		{1, "1.00"},
		{0.1, "0.10"},
		{12.5, "12.50"},
		{1.005, "1.01"},
		{1.004, "1.00"},
		{2.675, "2.68"},
		{0.005, "0.01"},
		{0.004, "0.00"},
		{999.995, "1000.00"},
		{1e9, "1000000000.00"},
		{123456.789, "123456.79"},
	}
	for _, tc := range cases {
		got, err := json.Marshal(USD(tc.in))
		if err != nil {
			t.Fatalf("Marshal(%v): %v", tc.in, err)
		}
		if string(got) != tc.want {
			t.Errorf("USD(%v) = %s, want %s", tc.in, got, tc.want)
		}
	}
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -0.004, -1.005, -2.5} {
		if _, err := json.Marshal(USD(bad)); err == nil {
			t.Errorf("USD(%v) marshalled", bad)
		}
	}
	var back USD
	if err := json.Unmarshal([]byte("12.34"), &back); err != nil || back != 12.34 {
		t.Errorf("unmarshal = %v, %v", back, err)
	}
}

func TestTimestamp(t *testing.T) {
	cases := []struct {
		in   time.Time
		want string
	}{
		{time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC), `"2026-11-13T00:00:00Z"`},
		{time.Date(2026, 11, 13, 1, 2, 3, 999_999_999, time.UTC), `"2026-11-13T01:02:03Z"`},
		{time.Date(2026, 11, 13, 1, 0, 0, 0, time.FixedZone("x", -5*3600)), `"2026-11-13T06:00:00Z"`},
		{time.Time{}, `"0001-01-01T00:00:00Z"`},
	}
	for _, tc := range cases {
		got, err := json.Marshal(Timestamp(tc.in))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tc.want {
			t.Errorf("Timestamp(%v) = %s, want %s", tc.in, got, tc.want)
		}
	}
	if _, err := json.Marshal(Timestamp(time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC))); err == nil {
		t.Error("year 10000 marshalled")
	}
	if !Timestamp(time.Time{}).IsZero() || ts("2026-01-01T00:00:00Z").IsZero() {
		t.Error("IsZero wrong")
	}

	var got Timestamp
	if err := json.Unmarshal([]byte(`"2026-11-13T10:20:30.75+02:00"`), &got); err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 11, 13, 8, 20, 30, 0, time.UTC); !got.Time().Equal(want) || got.Time().Location() != time.UTC {
		t.Errorf("unmarshal = %v, want %v", got.Time(), want)
	}
	for _, bad := range []string{`"yesterday"`, `12`, `"2026-11-13"`} {
		if err := json.Unmarshal([]byte(bad), &got); err == nil {
			t.Errorf("unmarshal %s succeeded", bad)
		}
	}
	// A zero Location date is omitted.
	b, err := json.Marshal(Location{Kind: LocationFile, Path: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "date") || strings.Contains(string(b), "line") {
		t.Errorf("zero optional fields marshalled: %s", b)
	}
}

func TestStatusClass(t *testing.T) {
	cases := []struct {
		s     Status
		class StatusClass
	}{
		{StatusLive, ClassLive},
		{StatusDead, ClassDead},
		{StatusUnknown, ClassUnverified},
		{StatusRateLimited, ClassUnverified},
		{StatusNotVerified, ClassUnverified},
		{Status("bogus"), ""},
		{Status(""), ""},
	}
	for _, tc := range cases {
		if got := tc.s.Class(); got != tc.class {
			t.Errorf("%q.Class() = %q, want %q", tc.s, got, tc.class)
		}
		if got := tc.s.Valid(); got != (tc.class != "") {
			t.Errorf("%q.Valid() = %v", tc.s, got)
		}
	}
	if len(statuses) != len(statusClasses) {
		t.Error("statuses and statusClasses disagree")
	}
}

func TestEnumValid(t *testing.T) {
	for _, c := range confidences {
		if !c.Valid() {
			t.Errorf("%q invalid", c)
		}
	}
	for _, g := range grades {
		if !g.Valid() {
			t.Errorf("%q invalid", g)
		}
	}
	for _, k := range locationKinds {
		if !k.Valid() {
			t.Errorf("%q invalid", k)
		}
	}
	for _, k := range targetKinds {
		if !k.Valid() {
			t.Errorf("%q invalid", k)
		}
	}
	for _, v := range visibilities {
		if !v.Valid() {
			t.Errorf("%q invalid", v)
		}
	}
	if Confidence("x").Valid() || Grade("E").Valid() || LocationKind("x").Valid() || TargetKind("x").Valid() || Visibility("x").Valid() {
		t.Error("unknown value reported valid")
	}
}

func TestNilSlicesMarshalEmpty(t *testing.T) {
	b, err := json.Marshal(Report{Findings: []Finding{{}}, Grades: []TargetGrade{{}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		`"targets":[]`, `"providers":{}`, `"detectors":{}`, `"warnings":[]`,
		`"grade_reasons":[]`, `"locations":[]`, `"reasons":[]`,
	} {
		if !strings.Contains(string(b), s) {
			t.Errorf("missing %s in %s", s, b)
		}
	}
	if strings.Contains(string(b), "null") {
		t.Errorf("null in %s", b)
	}
	b, err = json.Marshal(Report{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"findings":[]`) {
		t.Errorf("findings not [] in %s", b)
	}
	b, err = json.Marshal(&FixPlan{})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"steps":[]}` {
		t.Errorf("FixPlan{} = %s", b)
	}
	// Pointer receivers marshal the same way.
	b, err = json.Marshal(&Report{})
	if err != nil || !strings.Contains(string(b), `"warnings":[]`) {
		t.Errorf("&Report{} = %s, %v", b, err)
	}
}

func TestEventMarshal(t *testing.T) {
	loc := &Location{Target: Target{Kind: TargetStdin, ID: "stdin", Visibility: VisibilityUnknown}, Kind: LocationStdin, Path: "-", Line: 2, Column: 3}
	b, err := json.Marshal(Event{Kind: EventLocationAdded, ID: "th_0123456789abcdef", Provider: "openai", Detector: "openai.project-key", Redacted: "sk-pro...a1b2 (51)", Location: loc})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"kind":"location-added","id":"th_0123456789abcdef","provider":"openai","detector":"openai.project-key","redacted":"sk-pro...a1b2 (51)","location":{"target":{"kind":"stdin","id":"stdin","visibility":"unknown"},"kind":"stdin","path":"-","line":2,"column":3}}`
	if string(b) != want {
		t.Errorf("Event JSON = %s\nwant %s", b, want)
	}
	b, _ = json.Marshal(Event{Kind: EventFindingDetected})
	if strings.Contains(string(b), "location") {
		t.Errorf("nil location marshalled: %s", b)
	}
	for _, k := range []EventKind{EventFindingDetected, EventLocationAdded, EventStatusUpdated} {
		if k != EventKind(strings.ToLower(string(k))) || strings.Contains(string(k), "_") {
			t.Errorf("event kind %q is not kebab-case", k)
		}
	}
}

func TestSurfacesCheckedMarshal(t *testing.T) {
	sch := compileSchema(t)
	// Omitted when empty, so reports of other scans do not change.
	b, err := json.Marshal(fullReport())
	if err != nil || strings.Contains(string(b), "surfaces_checked") {
		t.Fatalf("surfaces_checked present in a report without surfaces: %s (%v)", b, err)
	}
	r := fullReport()
	r.SurfacesChecked = []SurfaceStatus{{SurfaceID: "codex", Status: SurfaceFound}, {SurfaceID: "cursor", Status: SurfaceNotInstalled}, {SurfaceID: "dotenv", Status: SurfaceUnreadable}}
	b, err = json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	want := `"surfaces_checked":[{"surface_id":"codex","status":"found"},{"surface_id":"cursor","status":"not_installed"},{"surface_id":"dotenv","status":"unreadable"}]`
	if !strings.Contains(string(b), want) {
		t.Errorf("JSON lacks %s:\n%s", want, b)
	}
	if err := validateJSON(sch, b); err != nil {
		t.Errorf("does not validate: %v", err)
	}
}

func TestFixKindValid(t *testing.T) {
	for _, k := range []FixKind{FixRevoke, FixReplace, FixPurge, FixCheckUsage, FixScopeKeeper} {
		if !k.Valid() {
			t.Errorf("%q not valid", k)
		}
	}
	for _, k := range []FixKind{"", "rotate", "Revoke"} {
		if k.Valid() {
			t.Errorf("%q valid", k)
		}
	}
}
