package engine

import (
	"bytes"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/pkg/model"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files under testdata")

// encodingsSeed is the keygen seed of the encodings fixtures; the golden depends on it.
const encodingsSeed = 8

// expandEncodings expands every testdata/encodings template into a new directory and
// returns it with the raw keys the templates reference.
func expandEncodings(t *testing.T) (dir string, keys []string) {
	t.Helper()
	reg := defaultRegistry(t)
	paths, err := filepath.Glob(filepath.Join("testdata", "encodings", "*.tmpl"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no encodings fixtures: %v", err)
	}
	files := map[string]string{}
	keyCall := regexp.MustCompile(`key "[^"]+"( [0-9]+)?`)
	for _, p := range paths {
		tmpl, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		text, err := keygen.Expand(reg, string(tmpl), encodingsSeed)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		files[strings.TrimSuffix(filepath.Base(p), ".tmpl")] = text
		for _, call := range keyCall.FindAllString(string(tmpl), -1) {
			k, err := keygen.Expand(reg, "{{"+call+"}}", encodingsSeed)
			if err != nil {
				t.Fatal(err)
			}
			keys = append(keys, k)
		}
	}
	return writeTree(t, files), keys
}

// renderEncodings is the golden form of a Report: per finding the detector, provider,
// confidence, also_matched_by and locations, then the warnings. Never a key.
func renderEncodings(rep *model.Report) string {
	var b strings.Builder
	for _, f := range rep.Findings {
		fmt.Fprintf(&b, "finding %s provider=%s confidence=%s also=%s\n", f.Detector, f.Provider, f.Confidence, strings.Join(f.AlsoMatchedBy, ","))
		for _, l := range f.Locations {
			fmt.Fprintf(&b, "  at %s:%d:%d\n", l.Path, l.Line, l.Column)
		}
	}
	for _, w := range rep.Warnings {
		fmt.Fprintf(&b, "warning %s %s %s\n", w.Code, filepath.Base(w.Location), w.DetailCode)
	}
	return b.String()
}

func checkEncodingsGolden(t *testing.T, got string) {
	t.Helper()
	path := filepath.Join("testdata", "encodings.golden")
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s; run go test ./internal/engine/ -run TestEncodingsGolden -update", path)
	}
	if got != string(want) {
		t.Errorf("%s mismatch:\ngot:\n%s\nwant:\n%s", path, got, want)
	}
}

// TestEncodingsGolden scans every encoding fixture with the default decode depth and
// then with decode_max_depth 4, and pins findings, locations and warnings.
func TestEncodingsGolden(t *testing.T) {
	dir, keys := expandEncodings(t)
	var out strings.Builder
	for _, depth := range []int{0, 4} {
		rep, _ := run(t, Config{Sources: []SourceSpec{{Adapter: SourceFS, Path: dir}}, IncludeTestKeys: true, Deterministic: true, DecodeMaxDepth: depth})
		validate(t, rep)
		if rep.Meta.FilesScanned != 7 {
			t.Errorf("depth %d: files_scanned %d, want 7 (decoded chunks are not files)", depth, rep.Meta.FilesScanned)
		}
		fmt.Fprintf(&out, "# decode_max_depth %d\n", depth)
		out.WriteString(renderEncodings(rep))
		want := len(keys) - 1 // the too-deep key is found only at depth 4
		if depth == 4 {
			want = len(keys)
		}
		if len(rep.Findings) != want {
			t.Errorf("depth %d: %d findings, want %d", depth, len(rep.Findings), want)
		}
		for _, f := range rep.Findings {
			if len(f.Locations) != 1 {
				t.Errorf("depth %d: %s has %d locations, want 1", depth, f.Detector, len(f.Locations))
			}
		}
	}
	if w, ok := leaked(out.String(), keys); ok {
		t.Fatalf("golden would hold key substring %q", w)
	}
	checkEncodingsGolden(t, out.String())
}

// leaked returns the first substring longer than 10 characters of any of keys in s.
func leaked(s string, keys []string) (string, bool) {
	for _, k := range keys {
		for i := 0; i+11 <= len(k); i++ {
			if strings.Contains(s, k[i:i+11]) {
				return k[i : i+11], true
			}
		}
	}
	return "", false
}

// TestDecodedContentNeverLogged runs decode and detect over every encoding with the
// default logger at debug level and requires that no key and no intermediate decoded
// form appears in the log or the Report.
func TestDecodedContentNeverLogged(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	dir, keys := expandEncodings(t)
	var forms []string
	for _, k := range keys {
		forms = append(forms, k, keygen.B64(k), keygen.B64(keygen.B64(k)), keygen.B64(keygen.B64(keygen.B64(k))), keygen.Pct(k))
	}
	for _, depth := range []int{0, 4} {
		rep, events := run(t, Config{Sources: []SourceSpec{{Adapter: SourceFS, Path: dir}}, IncludeTestKeys: true, DecodeMaxDepth: depth})
		slog.Debug("scan done", "findings", len(rep.Findings), "events", len(events))
		data := validate(t, rep)
		if w, ok := leaked(string(data)+fmt.Sprint(events), forms); ok {
			t.Errorf("depth %d: report or events hold decoded substring %q", depth, w)
		}
	}
	if !strings.Contains(buf.String(), "scan done") {
		t.Fatal("the debug logger was not in effect")
	}
	if w, ok := leaked(buf.String(), forms); ok {
		t.Errorf("debug log holds decoded substring %q", w)
	}
}

// TestDecodeDepthWarningFromConfig: the decode_depth_limit warning names the chunk
// path and the max_depth detail, and DecodeMaxDepth reaches the decoder.
func TestDecodeDepthWarningFromConfig(t *testing.T) {
	key := genKey(t, "anthropic", 31)
	text := "v: " + keygen.B64(keygen.B64(key)) + "\n"
	for depth, wantFound := range map[int]bool{1: false, 2: true} {
		rep, _ := run(t, Config{Sources: []SourceSpec{stdinSpec("pasted", text)}, IncludeTestKeys: true, DecodeMaxDepth: depth})
		validate(t, rep)
		if got := len(rep.Findings) == 1; got != wantFound {
			t.Errorf("depth %d: found %v, want %v", depth, got, wantFound)
		}
		wantWarn := []model.Warning{{Code: model.CodeDecodeDepthLimit, Location: "pasted", DetailCode: "max_depth"}}
		if wantFound {
			wantWarn = nil
		}
		if fmt.Sprint(rep.Warnings) != fmt.Sprint(wantWarn) {
			t.Errorf("depth %d: warnings %v, want %v", depth, rep.Warnings, wantWarn)
		}
	}
}
