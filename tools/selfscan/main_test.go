package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRun(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	tests := []struct {
		name   string
		args   []string
		code   int
		stdout string
	}{
		{"clean", []string{write("clean.json", `{"meta": {"files_scanned": 3}, "findings": []}`)}, 0, "self-scan: 0 unsuppressed findings\n"},
		{"suppressed only", []string{write("sup.json", `{"meta": {"files_scanned": 3}, "findings": [{"id": "th_1", "suppressed": true}]}`)}, 0,
			"self-scan: 0 unsuppressed findings\n"},
		{"unsuppressed", []string{write("bad.json", `{"meta": {"files_scanned": 3}, "findings": [{"id": "th_1", "suppressed": true}, {"id": "th_2", "suppressed": false}]}`)}, 1,
			"unsuppressed finding th_2\nself-scan: 1 unsuppressed findings\n"},
		{"no files scanned", []string{write("empty.json", `{"meta": {"files_scanned": 0}, "findings": []}`)}, 1,
			"self-scan: 0 files scanned; the scan did not read the repository\n"},
		{"invalid json", []string{write("x.json", `{`)}, 2, ""},
		{"not a report", []string{write("y.json", `{"other": 1}`)}, 2, ""},
		{"missing file", []string{filepath.Join(dir, "missing.json")}, 2, ""},
		{"no args", nil, 2, ""},
		{"two args", []string{"a", "b"}, 2, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := run(tt.args, &out, &errOut); code != tt.code {
				t.Errorf("code = %d, want %d (stderr %q)", code, tt.code, errOut.String())
			}
			if out.String() != tt.stdout {
				t.Errorf("stdout = %q, want %q", out.String(), tt.stdout)
			}
			if tt.code == 2 && errOut.Len() == 0 {
				t.Error("no stderr message")
			}
		})
	}
}
