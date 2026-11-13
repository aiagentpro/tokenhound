package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// leakWindow is the longest run of key characters any output may contain. The
// redacted form shows at most 6 leading and 4 trailing characters.
const leakWindow = 10

// leakCorpus writes every registry detector key (several seeds) into several files
// plus the expanded scan fixture, and returns the corpus dir, the stdin stream and
// every generated key.
func leakCorpus(t *testing.T) (dir, stream string, keys []string) {
	t.Helper()
	reg := embeddedRegistry(t)
	dir = t.TempDir()
	var all strings.Builder
	for _, d := range reg.Detectors() {
		for seed := uint64(1); seed <= 3; seed++ {
			key, err := keygen.Key(reg, d.ID, seed)
			if err != nil {
				t.Fatalf("%s seed %d: %v", d.ID, seed, err)
			}
			keys = append(keys, key)
			name := strings.NewReplacer(".", "_", "-", "_").Replace(d.ID) + "_" + strconv.FormatUint(seed, 10)
			content := "# " + name + "\nAPI_KEY=" + key + "\n"
			if err := os.WriteFile(filepath.Join(dir, name+".env"), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			all.WriteString(`{"token": "` + key + `"}` + "\n")
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "all.json"), []byte(all.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, seed := range []uint64{fixtureSeed, 11} {
		sub := filepath.Join(dir, "fixture-"+strconv.FormatUint(seed, 10))
		for _, text := range expandTemplates(t, sub, seed) {
			keys = append(keys, fixtureKeys(t, text)...)
		}
		// Encoded fixtures hold keys only in encoded form; add the raw keys too, so
		// decoded content reaching any output is caught.
		keys = append(keys, templateKeys(t, seed)...)
	}
	return dir, all.String(), secretsOf(t, keys)
}

// secretsOf narrows each generated key to the secret a detector reports: for a
// pattern with a secret_group (an Azure endpoint URL), the group, so the literal
// host suffix around it does not count as key material.
func secretsOf(t *testing.T, keys []string) []string {
	t.Helper()
	dets := embeddedRegistry(t).Detectors()
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		secret := k
		for _, d := range dets {
			sg := d.Pattern.SecretGroup
			if sg == 0 {
				continue
			}
			if m := d.FindAllSubmatchIndex([]byte(k), 1); len(m) == 1 && 2*sg+1 < len(m[0]) && m[0][2*sg] >= 0 {
				secret = k[m[0][2*sg]:m[0][2*sg+1]]
				break
			}
		}
		out = append(out, secret)
	}
	return out
}

// keyCall matches a {{key "<id>" [N]}} or {{keypart "<provider>" "<part>" [N]}} call
// inside a template.
var keyCall = regexp.MustCompile(`(?:key|keypart) "[^"]+"( "[^"]+")?( [0-9]+)?`)

// templateKeys returns the raw key of every key call in the scan templates.
func templateKeys(t *testing.T, seed uint64) []string {
	t.Helper()
	reg := embeddedRegistry(t)
	paths, err := filepath.Glob(filepath.Join("testdata", "scan", "*.tmpl"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no scan templates: %v", err)
	}
	var out []string
	for _, p := range paths {
		tmpl, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, call := range keyCall.FindAllString(string(tmpl), -1) {
			k, err := keygen.Expand(reg, "{{"+call+"}}", seed)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, k)
		}
	}
	return out
}

// fixtureKeys returns the generated keys in expanded fixture text: every
// whitespace- or quote-separated token that carries the test marker.
func fixtureKeys(t *testing.T, text string) []string {
	t.Helper()
	var out []string
	for _, tok := range strings.FieldsFunc(text, func(r rune) bool {
		return r == ' ' || r == '\n' || r == '\r' || r == '\t' || r == '"' || r == '=' || r == ','
	}) {
		if keygen.HasMarker(tok) {
			out = append(out, tok)
		}
	}
	return out
}

// leaks returns the first key substring longer than leakWindow found in s.
func leaks(s string, keys []string) (string, bool) {
	for _, k := range keys {
		for i := 0; i+leakWindow+1 <= len(k); i++ {
			if w := k[i : i+leakWindow+1]; strings.Contains(s, w) {
				return w, true
			}
		}
	}
	return "", false
}

func TestLeakEveryOutput(t *testing.T) {
	dir, stream, keys := leakCorpus(t)
	if len(keys) < 3 {
		t.Fatalf("corpus has %d keys", len(keys))
	}
	type mode struct {
		name string
		args []string
		out  string // "dir": -o <dir>; "file": -o <file>; "": no -o
	}
	modes := []mode{
		{"json", []string{"--format", "json"}, ""},
		{"terminal", []string{"--format", "terminal"}, ""},
		{"json,terminal -o dir", []string{"--format", "json,terminal"}, "dir"},
		{"json -o file", []string{"--format", "json"}, "file"},
		{"json log-format json", []string{"--format", "json", "--log-format", "json"}, ""},
	}
	for _, target := range []string{"dir", "stdin"} {
		for _, m := range modes {
			for _, include := range []bool{true, false} {
				name := target + "/" + m.name + "/include=" + strconv.FormatBool(include)
				t.Run(name, func(t *testing.T) {
					d := scanDeps(t)
					args := []string{"scan", dir, "-v"}
					if target == "stdin" {
						d.stdin = strings.NewReader(stream)
						args[1] = "-"
					}
					args = append(args, m.args...)
					if include {
						args = append(args, "--include-test-keys")
					}
					outPath := ""
					switch m.out {
					case "dir":
						outPath = filepath.Join(t.TempDir(), "out")
					case "file":
						outPath = filepath.Join(t.TempDir(), "report.json")
					}
					if outPath != "" {
						args = append(args, "-o", outPath)
					}
					r := runWith(t, d, args...)
					if r.code != ExitOK {
						t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
					}
					all := r.stdout + r.stderr
					if !strings.Contains(all, "TokenHound 1.2.3") && !strings.Contains(all, `"id": "th_`) {
						t.Fatalf("no report was printed:\n%s", all)
					}
					if include && strings.Contains(all, "TokenHound 1.2.3") && !strings.Contains(all, "NOT VERIFIED") {
						t.Fatalf("corpus produced no finding rows:\n%s", all)
					}
					outputs := map[string]string{"stdout": r.stdout, "stderr": r.stderr}
					if outPath != "" {
						err := filepath.WalkDir(outPath, func(p string, e fs.DirEntry, err error) error {
							if err != nil || e.IsDir() {
								return err
							}
							b, err := os.ReadFile(p)
							if err != nil {
								return err
							}
							outputs[p] = string(b)
							return nil
						})
						if err != nil {
							t.Fatalf("read written output: %v", err)
						}
						if len(outputs) != 3 {
							t.Fatalf("expected one written file, got %d outputs", len(outputs)-2)
						}
					}
					for where, s := range outputs {
						if w, ok := leaks(s, keys); ok {
							t.Errorf("%s leaks key substring %q", where, w)
						}
					}
				})
			}
		}
	}
}

func TestLeakDetectorSelfCheck(t *testing.T) {
	keys := []string{"sk-proj-abcdefghijklmnopTOKENHOUNDTEST"}
	if _, ok := leaks("chip sk-pro...TEST (37)", keys); ok {
		t.Error("redacted form flagged as a leak")
	}
	if _, ok := leaks("x sk-proj-abcd x", keys); !ok {
		t.Error("11-character key substring not flagged")
	}
	if got := fixtureKeys(t, `A="`+keys[0]+`", B=plain`); len(got) != 1 || got[0] != keys[0] {
		t.Errorf("fixtureKeys = %v", got)
	}
	enc := templateKeys(t, fixtureSeed)
	if len(enc) < 6 {
		t.Errorf("templateKeys found %d keys, want every key call of the scan templates", len(enc))
	}
}
