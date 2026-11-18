package report

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// closedFormats is the closed AD-10 list of format names, in documented order.
var closedFormats = []string{
	"terminal", "json", "csv", "junit", "sarif", "gha", "gitlab",
	"html", "card", "badge", "slack", "teams", "webhook",
}

// TestRegistry: names are unique, follow the closed-list order and are all in it;
// Lookup returns each entry and nothing else.
func TestRegistry(t *testing.T) {
	names := Formats()
	if len(names) == 0 {
		t.Fatal("no formats registered")
	}
	last := -1
	for _, n := range names {
		i := slices.Index(closedFormats, n)
		if i < 0 {
			t.Errorf("%q is not in the closed format list", n)
			continue
		}
		if i <= last {
			t.Errorf("%q is out of closed-list order or listed twice: %v", n, names)
		}
		last = i
	}
	want := map[string]FormatInfo{
		FormatTerminal: {Name: FormatTerminal},
		FormatJSON:     {Name: FormatJSON, File: "tokenhound.json"},
		FormatSARIF:    {Name: FormatSARIF, File: "tokenhound.sarif"},
		FormatGHA:      {Name: FormatGHA, File: "tokenhound.gha.txt"},
		FormatCard:     {Name: FormatCard, File: "tokenhound.png", Binary: true},
		FormatBadge:    {Name: FormatBadge, File: "tokenhound.svg"},
	}
	if strings.Join(names, ",") != "terminal,json,sarif,gha,card,badge" {
		t.Errorf("Formats = %v", names)
	}
	for _, n := range names {
		got, ok := Lookup(n)
		if !ok || got != want[n] {
			t.Errorf("Lookup(%q) = %+v, %v; want %+v", n, got, ok, want[n])
		}
		if got.File != "" && (strings.ContainsAny(got.File, `/\`) || !strings.HasPrefix(got.File, "tokenhound.")) {
			t.Errorf("%s file name %q", n, got.File)
		}
	}
	for _, n := range []string{"", "csv", "JSON", "png", "tokenhound.json"} {
		if got, ok := Lookup(n); ok || got != (FormatInfo{}) {
			t.Errorf("Lookup(%q) = %+v, %v", n, got, ok)
		}
	}
	// Formats returns a copy.
	names[0] = "x"
	if Formats()[0] != FormatTerminal {
		t.Error("Formats shares its slice")
	}
}

// TestRegistryRenderPure: every registered format renders the same bytes twice, for
// every terminal option set, and through Render and RenderWith alike. Only gha may
// render nothing, for a Report without findings.
func TestRegistryRenderPure(t *testing.T) {
	opts := []TerminalOptions{{}, {Color: true, All: true}, {Plain: true}, {Quiet: true}, {Width: 40}}
	for _, name := range Formats() {
		for _, r := range []*tokenhound.Report{cleanReport(), findingsReport()} {
			for _, o := range opts {
				var a, b bytes.Buffer
				if err := RenderWith(&a, name, r, o); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if err := RenderWith(&b, name, r, o); err != nil {
					t.Fatal(err)
				}
				empty := a.Len() == 0 && (name != FormatGHA || len(r.Findings) != 0)
				if empty || !bytes.Equal(a.Bytes(), b.Bytes()) {
					t.Errorf("%s %+v not pure or empty", name, o)
				}
			}
			var plain, with bytes.Buffer
			if err := Render(&plain, name, r); err != nil {
				t.Fatal(err)
			}
			if err := RenderWith(&with, name, r, TerminalOptions{}); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(plain.Bytes(), with.Bytes()) {
				t.Errorf("%s: Render differs from RenderWith with zero options", name)
			}
		}
	}
}

// TestRenderFailureWritesNothing: a render error leaves the writer untouched and is
// not ErrWrite.
func TestRenderFailureWritesNothing(t *testing.T) {
	bad := cleanReport()
	bad.Findings = []tokenhound.Finding{finding("th_1", "openai", "k", tokenhound.StatusLive)}
	neg := tokenhound.USD(-1)
	bad.Findings[0].DollarsAtRiskPerDay = &neg
	var buf bytes.Buffer
	err := Render(&buf, FormatJSON, bad)
	if err == nil || errors.Is(err, ErrWrite) || buf.Len() != 0 {
		t.Errorf("err=%v wrote %d bytes", err, buf.Len())
	}
}
