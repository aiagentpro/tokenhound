package cli

import (
	"bytes"
	"encoding/binary"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
		name  string
		args  []string
		out   string // "dir": -o <dir>; "file": -o <file>; "": no -o
		files int    // files written under -o
		env   map[string]string
	}
	modes := []mode{
		{"json", []string{"--format", "json"}, "", 0, nil},
		{"terminal", []string{"--format", "terminal"}, "", 0, nil},
		{"json,terminal -o dir", []string{"--format", "json,terminal"}, "dir", 1, nil},
		{"json -o file", []string{"--format", "json"}, "file", 1, nil},
		{"json log-format json", []string{"--format", "json", "--log-format", "json"}, "", 0, nil},
		{"card piped", []string{"--format", "card"}, "", 0, nil},
		{"card -o file", []string{"--format", "card", "--card-label", "label"}, "file", 1, nil},
		{"badge", []string{"--format", "badge"}, "", 0, nil},
		{"badge -o file", []string{"--format", "badge"}, "file", 1, nil},
		{"json,card,badge -o dir", []string{"--format", "json,card,badge"}, "dir", 3, nil},
		{"sarif", []string{"--format", "sarif"}, "", 0, nil},
		{"sarif -o file", []string{"--format", "sarif"}, "file", 1, nil},
		{"gha", []string{"--format", "gha"}, "", 0, nil},
		{"gha,terminal -o dir", []string{"--format", "gha,terminal"}, "dir", 1, nil},
		{"GITHUB_ACTIONS terminal", nil, "", 0, map[string]string{"GITHUB_ACTIONS": "true"}},
	}
	for _, target := range []string{"dir", "stdin"} {
		for _, m := range modes {
			for _, include := range []bool{true, false} {
				name := target + "/" + m.name + "/include=" + strconv.FormatBool(include)
				t.Run(name, func(t *testing.T) {
					d := withEnv(scanDeps(t), m.env)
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
					var out, errOut bytes.Buffer
					code := run(args, &out, &errOut, d)
					r := result{code: code, stdout: out.String(), stderr: errOut.String()}
					// stdout carries a PNG for the piped card; every text stream is ASCII.
					if slices.Contains(m.args, "card") {
						assertASCII(t, args, result{stderr: r.stderr})
					} else {
						assertASCII(t, args, r)
					}
					if r.code != ExitOK {
						t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
					}
					all := r.stdout + r.stderr
					if !strings.Contains(all, "TokenHound 1.2.3") && !strings.Contains(all, `"id": "th_`) {
						t.Fatalf("no report was printed:\n%s", all)
					}
					if include && strings.Contains(all, "TokenHound 1.2.3") && !strings.Contains(all, "UNVER") {
						t.Fatalf("corpus produced no finding rows:\n%s", all)
					}
					if include && m.args == nil && !strings.Contains(r.stdout, "\n::warning ") {
						t.Fatalf("GITHUB_ACTIONS=true printed no gha lines:\n%s", r.stdout)
					}
					if include && m.name == "gha" && !strings.HasPrefix(r.stdout, "::warning ") {
						t.Fatalf("--format gha printed no gha lines:\n%s", r.stdout)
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
						if len(outputs) != 2+m.files {
							t.Fatalf("expected %d written files, got %d", m.files, len(outputs)-2)
						}
					}
					// A PNG is checked as raw bytes and again per chunk payload.
					for where, s := range maps.Clone(outputs) {
						for i, c := range pngChunkData([]byte(s)) {
							outputs[where+" chunk "+strconv.Itoa(i)] = c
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

// TestLeakReportFrom: `report --from` re-renders a saved Report of the leak corpus to
// stdout, to the default file and as json,terminal into a directory, and no output
// carries more of a key than its redacted form.
func TestLeakReportFrom(t *testing.T) {
	dir, _, keys := leakCorpus(t)
	modes := []struct {
		name string
		args []string
	}{
		{"stdout json", []string{"--format", "json"}},
		{"default file", nil},
		{"json,terminal -o dir", []string{"--format", "json,terminal", "-o", "out"}},
		{"terminal all", []string{"--format", "terminal", "--all", "-v"}},
	}
	for _, include := range []bool{true, false} {
		args := []string{"scan", dir, "--format", "json", "-o", filepath.Join(t.TempDir(), "saved.json"), "--quiet"}
		if include {
			args = append(args, "--include-test-keys")
		}
		if r := runWith(t, scanDeps(t), args...); r.code != ExitOK {
			t.Fatalf("scan code=%d stderr=%q", r.code, r.stderr)
		}
		saved := args[5]
		if include && !strings.Contains(string(readFile(t, saved)), `"id": "th_`) {
			t.Fatal("corpus produced no findings")
		}
		for _, m := range modes {
			t.Run(m.name+"/include="+strconv.FormatBool(include), func(t *testing.T) {
				cwd := inTempDir(t)
				r := runWith(t, reportFromDeps(t), append([]string{"report", "--from", saved}, m.args...)...)
				if r.code != ExitOK {
					t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
				}
				outputs := map[string]string{"stdout": r.stdout, "stderr": r.stderr}
				err := filepath.WalkDir(cwd, func(p string, e fs.DirEntry, err error) error {
					if err != nil || e.IsDir() {
						return err
					}
					b, err := os.ReadFile(p)
					outputs[p] = string(b)
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				if m.args == nil || slices.Contains(m.args, "-o") {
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

// TestLeakShellHistoryAndAgents puts a generated key of every detector into all four
// shell history dialects and scans them with `agents` and the bare command, in every
// output mode: no key substring of more than 10 characters, and no command text around
// the keys, reaches stdout, stderr or a written file.
func TestLeakShellHistoryAndAgents(t *testing.T) {
	reg := embeddedRegistry(t)
	home := isolateMachine(t)
	const marker = "HISTORYCMDMARK"
	var keys []string
	var bash, zsh, fish, ps strings.Builder
	for _, d := range reg.Detectors() {
		key, err := keygen.Key(reg, d.ID, 4)
		if err != nil {
			t.Fatalf("%s: %v", d.ID, err)
		}
		keys = append(keys, key)
		bash.WriteString("#1700000000\n")
		bash.WriteString("export " + marker + "_B=" + key + "\n")
		zsh.WriteString(": 1700000000:0;curl -H 'Authorization: Bearer " + key + "' " + marker + "_Z\n")
		fish.WriteString("- cmd: echo " + marker + "_F " + key + "\n  when: 1700000000\n")
		ps.WriteString("$env:" + marker + "_P = '" + key + "'\n")
	}
	keys = secretsOf(t, keys)
	writeAt(t, filepath.Join(home, ".bash_history"), bash.String())
	writeAt(t, filepath.Join(home, ".zsh_history"), zsh.String())
	writeAt(t, filepath.Join(home, ".local", "share", "fish", "fish_history"), fish.String())
	writeAt(t, filepath.Join(home, ".local", "share", "powershell", "PSReadLine", "ConsoleHost_history.txt"), ps.String())
	writeAt(t, filepath.Join(home, "AppData", "Roaming", "Microsoft", "Windows", "PowerShell", "PSReadLine", "ConsoleHost_history.txt"), ps.String())

	for _, verb := range [][]string{{"agents"}, {}} {
		for _, extra := range [][]string{
			{"--format", "json"}, {"--format", "terminal"}, {"--format", "json", "--log-format", "json"},
			{"--format", "json,terminal", "-o", filepath.Join(t.TempDir(), "out")},
		} {
			for _, include := range []bool{true, false} {
				args := append(append(append([]string{}, verb...), extra...), "-v", "--all")
				if include {
					args = append(args, "--include-test-keys")
				}
				r := runWith(t, scanDeps(t), args...)
				if r.code != ExitOK {
					t.Fatalf("%v: code=%d stderr=%q", args, r.code, r.stderr)
				}
				outputs := map[string]string{"stdout": r.stdout, "stderr": r.stderr}
				if i := slices.Index(extra, "-o"); i >= 0 {
					err := filepath.WalkDir(extra[i+1], func(p string, e fs.DirEntry, err error) error {
						if err != nil || e.IsDir() {
							return err
						}
						b, err := os.ReadFile(p)
						outputs[p] = string(b)
						return err
					})
					if err != nil {
						t.Fatal(err)
					}
				}
				if include && !strings.Contains(r.stdout+r.stderr, "shell-history") && !strings.Contains(r.stdout+r.stderr, "~/.") {
					t.Errorf("%v: no surface location in the output", args)
				}
				for where, s := range outputs {
					if w, ok := leaks(s, keys); ok {
						t.Errorf("%v: %s leaks key substring %q", args, where, w)
					}
					if strings.Contains(s, marker) {
						t.Errorf("%v: %s shows command text", args, where)
					}
				}
			}
		}
	}
}

// pngChunkData returns the payload of every chunk of b when b is a PNG, else nil.
func pngChunkData(b []byte) []string {
	if !bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) {
		return nil
	}
	var out []string
	for rest := b[8:]; len(rest) >= 12; {
		n := int(binary.BigEndian.Uint32(rest))
		if n < 0 || len(rest) < 12+n {
			break
		}
		out = append(out, string(rest[8:8+n]))
		rest = rest[12+n:]
	}
	return out
}
