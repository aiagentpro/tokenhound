package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// validateSARIF validates s against the SARIF 2.1.0 schema vendored by the report
// package's tests.
func validateSARIF(t *testing.T, s string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "pkg", "report", "testdata", "sarif-schema-2.1.0.json"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	const url = "https://docs.oasis-open.org/sarif/sarif/v2.1.0/errata01/os/schemas/sarif-schema-2.1.0.json"
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft4)
	c.AssertFormat()
	if err := c.AddResource(url, doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile(url)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := jsonschema.UnmarshalJSON(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	if err := sch.Validate(inst); err != nil {
		t.Errorf("SARIF does not validate: %v", err)
	}
}

// sarifHead is the part of a SARIF log the CLI tests read.
type sarifHead struct {
	Version string `json:"version"`
	Runs    []struct {
		Tool struct {
			Driver struct {
				Name string `json:"name"`
			} `json:"driver"`
		} `json:"tool"`
		AutomationDetails struct {
			ID string `json:"id"`
		} `json:"automationDetails"`
		Results []json.RawMessage `json:"results"`
	} `json:"runs"`
}

func decodeSARIFHead(t *testing.T, s string) sarifHead {
	t.Helper()
	var h sarifHead
	if err := json.Unmarshal([]byte(s), &h); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
	return h
}

func TestScanSARIF(t *testing.T) {
	dir := fixtureRepo(t)
	d := scanDeps(t)
	base := []string{"scan", dir, "--include-test-keys", "--deterministic"}
	termOut := runWith(t, d, base...).stdout
	r := runWith(t, d, append(base, "--format", "sarif")...)
	if r.code != ExitOK || withoutNext(r.stderr) != withoutNext(termOut) {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	h := decodeSARIFHead(t, r.stdout)
	if h.Version != "2.1.0" || len(h.Runs) != 1 || h.Runs[0].Tool.Driver.Name != "TokenHound" ||
		h.Runs[0].AutomationDetails.ID != "tokenhound/repo/fixture-repo/" || len(h.Runs[0].Results) == 0 {
		t.Fatalf("SARIF = %+v", h)
	}
	validateSARIF(t, r.stdout)
	if !strings.HasPrefix(r.stdout, "{\n  \"$schema\": \"https://docs.oasis-open.org/sarif/") {
		t.Errorf("no $schema first:\n%.200s", r.stdout)
	}
	if again := runWith(t, d, append(base, "--format", "sarif")...); again.stdout != r.stdout {
		t.Error("--deterministic SARIF differs between runs")
	}

	t.Run("file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "results.sarif")
		w := runWith(t, d, append(base, "--format", "sarif", "-o", file)...)
		if w.code != ExitOK || w.stdout != "" || withoutNext(w.stderr) != withoutNext(termOut) {
			t.Fatalf("code=%d stdout=%q stderr=%q", w.code, w.stdout, w.stderr)
		}
		checkFile(t, file, r.stdout)
	})
	t.Run("directory", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "out")
		w := runWith(t, d, append(base, "--format", "json,sarif", "-o", out)...)
		if w.code != ExitOK || w.stdout != "" || withoutNext(w.stderr) != withoutNext(termOut) {
			t.Fatalf("code=%d stdout=%q stderr=%q", w.code, w.stdout, w.stderr)
		}
		checkFile(t, filepath.Join(out, "tokenhound.sarif"), r.stdout)
		if _, err := os.Stat(filepath.Join(out, "tokenhound.json")); err != nil {
			t.Error(err)
		}
	})
	t.Run("other verbs", func(t *testing.T) {
		for _, args := range [][]string{
			{"fix", "th_0000000000000000", dir, "--format", "sarif"},
			{"providers", "--format", "sarif"},
			{"version", "--format", "sarif"},
		} {
			w := runWith(t, d, args...)
			if w.code != ExitUsage || w.stdout != "" || !strings.HasPrefix(w.stderr, "Error: format sarif is not available in this version\n") {
				t.Errorf("%v: code=%d stdout=%q stderr=%q", args, w.code, w.stdout, w.stderr)
			}
		}
	})
}
