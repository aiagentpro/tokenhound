package labels

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRepositoryLabels checks the committed .github/labels.yml.
func TestRepositoryLabels(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", Path))
	if err != nil {
		t.Fatal(err)
	}
	f, probs := Parse(data)
	if probs != nil {
		t.Fatalf("parse: %v", probs)
	}
	if probs := Check(f); len(probs) != 0 {
		t.Fatalf("labels.yml problems: %v", probs)
	}
	if len(f.SupportedBranches) == 0 {
		t.Error("no supported release branch")
	}
}

const valid = `supported_branches: [release/v1.0]
labels:
  - {name: good first issue, color: "7057ff", description: d}
  - {name: registry, color: "f2a93b", description: d}
  - {name: false-positive, color: "e99695", description: d}
  - {name: provider, color: "fbca04", description: d}
  - {name: surface, color: "fef2c0", description: d}
  - {name: security, color: "b60205", description: d}
  - {name: fuzz, color: "5319e7", description: d}
  - {name: possible-secret, color: "b60205", description: d}
  - {name: release-blocker, color: "d93f0b", description: d}
  - {name: ci-nightly, color: "e4e669", description: d}
  - {name: backport release/v1.0, color: "c5def5", description: d}
`

func TestCheck(t *testing.T) {
	cases := []struct {
		name, edit, want string
	}{
		{"valid", "", ""},
		{"missing required", "  - {name: fuzz, color: \"5319e7\", description: d}\n", `required label "fuzz" is missing`},
		{"bad color", `color: "7057ff"`, `color "#7057FF" must be six lowercase hex digits`},
		{"duplicate", "", "duplicate"},
		{"unsupported backport", "", "release/v0.9 is not in supported_branches"},
		{"branch without label", "", `"release/v1.0" has no "backport release/v1.0" label`},
		{"bad branch", "", `"main" is not release/vX.Y`},
		{"long description", "", "description is longer than 100 characters"},
		{"empty description", "", "description is empty"},
		{"leading dash", "", `must not start with '-'`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := valid
			switch c.name {
			case "missing required":
				src = strings.Replace(src, c.edit, "", 1)
			case "bad color":
				src = strings.Replace(src, c.edit, `color: "#7057FF"`, 1)
			case "duplicate":
				src += "  - {name: Registry, color: \"f2a93b\", description: d}\n"
			case "unsupported backport":
				src += "  - {name: backport release/v0.9, color: \"c5def5\", description: d}\n"
			case "branch without label":
				src = strings.Replace(src, "  - {name: backport release/v1.0, color: \"c5def5\", description: d}\n", "", 1)
			case "bad branch":
				src = strings.Replace(src, "[release/v1.0]", "[release/v1.0, main]", 1)
			case "long description":
				src += "  - {name: x, color: \"000000\", description: " + strings.Repeat("a", 101) + "}\n"
			case "leading dash":
				src += "  - {name: --force, color: \"000000\", description: d}\n"
			case "empty description":
				src += "  - {name: y, color: \"000000\", description: \"\"}\n"
			}
			f, probs := Parse([]byte(src))
			if probs != nil {
				t.Fatalf("parse: %v", probs)
			}
			got := Check(f)
			if c.want == "" {
				if len(got) != 0 {
					t.Fatalf("problems = %v, want none", got)
				}
				return
			}
			for _, p := range got {
				if strings.Contains(p.String(), c.want) && strings.HasPrefix(p.String(), Path+":") {
					return
				}
			}
			t.Fatalf("problems = %v, want one containing %q", got, c.want)
		})
	}
}

func TestParseErrors(t *testing.T) {
	_, probs := Parse([]byte("labels:\n  - name: a\n    colour: \"000000\"\n"))
	if len(probs) != 1 || !strings.Contains(probs[0].String(), Path+":3: not a valid labels file") {
		t.Fatalf("unknown field: %v", probs)
	}
	f, probs := Parse([]byte("labels:\n  - name: a\n    color: \"000000\"\n    description: d\n  - name: b\n"))
	if probs != nil {
		t.Fatal(probs)
	}
	if f.Labels[0].Line != 2 || f.Labels[1].Line != 5 {
		t.Errorf("lines = %d, %d, want 2, 5", f.Labels[0].Line, f.Labels[1].Line)
	}
	if got := strings.Join(f.Names(), ","); got != "a,b" {
		t.Errorf("Names = %s", got)
	}
}
