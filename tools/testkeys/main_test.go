package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

func files(m map[string]string) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		if s, ok := m[name]; ok {
			return []byte(s), nil
		}
		return nil, errors.New("not found")
	}
}

func runT(args []string, fs map[string]string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut, files(fs))
	return code, out.String(), errOut.String()
}

func TestListAllDetectors(t *testing.T) {
	code, out, errOut := runT([]string{"--seed", "7"}, nil)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != len(reg.Detectors()) {
		t.Fatalf("lines = %d, detectors = %d", len(lines), len(reg.Detectors()))
	}
	for i, d := range reg.Detectors() {
		if !strings.HasPrefix(lines[i], d.ID+" ") {
			t.Errorf("line %d is not detector %s", i, d.ID)
		}
	}
	for _, l := range lines {
		if !keygen.HasMarker(l) {
			t.Errorf("line without marker: %s", strings.Fields(l)[0])
		}
	}
	_, again, _ := runT([]string{"--seed", "7"}, nil)
	if again != out {
		t.Error("same seed, different output")
	}
	_, def, _ := runT(nil, nil)
	_, one, _ := runT([]string{"--seed", "1"}, nil)
	if def != one || def == out {
		t.Error("default seed is not 1")
	}
}

func TestExpandFiles(t *testing.T) {
	fs := map[string]string{"a.tmpl": "K={{key \"openai\"}}\n", "b.tmpl": "plain\n"}
	code, out, errOut := runT([]string{"a.tmpl", "b.tmpl"}, fs)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if !strings.HasPrefix(out, "K=sk-proj-") || !strings.HasSuffix(out, "\nplain\n") {
		t.Errorf("unexpected output shape")
	}
}

func TestErrorsExitCodes(t *testing.T) {
	cases := []struct {
		args []string
		fs   map[string]string
		code int
		msg  string
	}{
		{[]string{"--seed", "x"}, nil, 2, "testkeys: invalid arguments; usage:"},
		{[]string{"--nope"}, nil, 2, "testkeys: invalid arguments; usage:"},
		{[]string{"bad.tmpl"}, map[string]string{"bad.tmpl": `{{key "nope.key"}}`}, 2, `testkeys: bad.tmpl: unknown detector id "nope.key"`},
		{[]string{"bad.tmpl"}, map[string]string{"bad.tmpl": `{{key`}, 2, "testkeys: bad.tmpl: invalid template"},
		{[]string{"missing.tmpl"}, nil, 1, "testkeys: missing.tmpl: cannot read file"},
	}
	for _, tc := range cases {
		code, _, errOut := runT(tc.args, tc.fs)
		if code != tc.code || !strings.HasPrefix(errOut, tc.msg) || strings.Count(errOut, "\n") != 1 {
			t.Errorf("run(%q) = %d, %q; want %d, one line starting %q", tc.args, code, errOut, tc.code, tc.msg)
		}
	}
	code, out, _ := runT([]string{"-h"}, nil)
	if code != 0 || !strings.HasPrefix(out, "usage:") {
		t.Errorf("-h = %d, %q", code, out)
	}
}
