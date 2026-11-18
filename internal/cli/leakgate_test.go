package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/pkg/report"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

// gateMaxFileBytes is the file size limit of the gate scans; gateBigFile is larger,
// so it is skipped with a file_too_large warning.
const (
	gateMaxFileBytes = 256 << 10
	gateBigFile      = 300 << 10
)

// gateVerifyStatus is the HTTP status the fake verify server answers per host: one
// host per verify outcome. Every other verify host is refused by the strict proxy
// (unknown) and never reaches the network.
var gateVerifyStatus = map[string]int{
	"api.openai.com":    http.StatusOK,                  // live
	"api.anthropic.com": http.StatusUnauthorized,        // dead
	"api.groq.com":      http.StatusTooManyRequests,     // rate-limited
	"api.x.ai":          http.StatusInternalServerError, // unknown
}

// newGateEnv returns scan deps whose live verification reaches only the fake verify
// server (through a strict netxtest proxy) and whose file size limit is
// gateMaxFileBytes.
func newGateEnv(t *testing.T) deps {
	t.Helper()
	needsRealTransport(t)
	hosts := slices.Sorted(func(yield func(string) bool) {
		for h := range gateVerifyStatus {
			if !yield(h) {
				return
			}
		}
	})
	ca := netxtest.NewCA(t)
	srv := netxtest.NewTLSServer(t, ca, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		w.Header().Set("openai-organization", "org-live")
		w.WriteHeader(gateVerifyStatus[host])
	}), hosts...)
	addrs := map[string]string{}
	for _, h := range hosts {
		addrs[h+":443"] = srv.Listener.Addr().String()
	}
	proxy := netxtest.NewStrictProxy(t, addrs, "")
	d := scanDeps(t)
	d.scan = func(ctx context.Context, opts tokenhound.Options) (*tokenhound.Report, error) {
		opts.Network.HTTPSProxy = proxy.URL("", "")
		opts.Network.CABundle = ca.PEM()
		opts.Network.FromEnv = false
		return scanReport(ctx, opts)
	}
	return withEnv(d, map[string]string{"TOKENHOUND_LIMITS_MAX_FILE_BYTES": strconv.Itoa(gateMaxFileBytes)})
}

// gateCorpus is the full generated leak corpus (AD-16: built at test time, never
// committed) inside a git repository, plus the keys it holds.
type gateCorpus struct {
	dir  string
	keys []string
	// captures are the outputs of the baseline runs made while building the corpus.
	captures []gateCapture
}

// buildGateCorpus writes every registry detector key (several seeds, multi-part
// parts, the encoded fixture), a key committed then removed (history), a staged key,
// a written baseline, a notebook, a .tokenhound-ignore path rule, an inline allow and
// an oversize file into a new git repository.
func buildGateCorpus(t *testing.T) gateCorpus {
	t.Helper()
	repo := gitxtest.New(t)
	c := gateCorpus{dir: repo.Dir}
	key := func(id string, seed uint64) string {
		k := cliKey(t, id, seed)
		c.keys = append(c.keys, k)
		return k
	}
	day := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	repo.Write("history/old.env", "OPENAI_API_KEY="+key("openai", 201)+"\n")
	repo.Commit("add config", "Ann Lee", day)
	repo.Remove("history/old.env")
	repo.Commit("remove config", "Ann Lee", day.Add(time.Hour))
	repo.Write("staged.env", "ANTHROPIC_API_KEY="+key("anthropic", 202)+"\n")
	repo.Stage("staged.env")
	repo.Write("staged.env", "removed after staging\n")

	_, keys := leakCorpusIn(t, c.dir)
	c.keys = append(c.keys, keys...)

	// The baseline holds everything written so far; the keys below are new.
	d := newGateEnv(t)
	for _, include := range []bool{false, true} {
		args := []string{"baseline", c.dir, "-v"}
		if include {
			args = append(args, "--include-test-keys")
		}
		r := gateRun(t, d, false, args...)
		file := readFile(t, filepath.Join(c.dir, ".tokenhound-baseline.json"))
		label := strings.Join(args, " ")
		c.captures = append(c.captures,
			gateCapture{label: label, format: "baseline", file: "stdout", data: []byte(r.stdout)},
			gateCapture{label: label, format: "baseline", file: "stderr", data: []byte(r.stderr)},
			gateCapture{label: label, format: "baseline", file: ".tokenhound-baseline.json", data: file})
		if include && !bytes.Contains(file, []byte(`"redacted": "`)) {
			t.Fatal("the corpus produced no baseline entries")
		}
	}

	nb, err := json.Marshal(map[string]any{"cells": []any{
		map[string]any{"cell_type": "code", "source": []string{"client = '" + key("huggingface", 203) + "'\n"}},
		map[string]any{"cell_type": "code", "source": "print(k)", "outputs": []any{
			map[string]any{"output_type": "stream", "text": []string{key("openai", 204) + "\n"}},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(c.dir, "notebooks", "demo.ipynb"), string(nb))
	writeFile(t, filepath.Join(c.dir, ".tokenhound-ignore"), "path:suppressed/**\n")
	writeFile(t, filepath.Join(c.dir, "suppressed", "k.env"), "OPENAI_API_KEY="+key("openai", 205)+"\n")
	writeFile(t, filepath.Join(c.dir, "src", "inline.py"), "K = \""+key("anthropic", 206)+"\"  # tokenhound:allow\n")
	writeFile(t, filepath.Join(c.dir, "status", "keys.env"), "OPENAI_API_KEY="+key("openai", 207)+"\nANTHROPIC_API_KEY="+
		key("anthropic", 208)+"\nGROQ_API_KEY="+key("groq", 209)+"\nXAI_API_KEY="+key("xai", 210)+"\n")
	big := "BIG_KEY=" + key("openai", 211) + "\n"
	writeFile(t, filepath.Join(c.dir, "big", "large.txt"), big+strings.Repeat("x", gateBigFile-len(big)))
	c.keys = secretsOf(t, c.keys)
	return c
}

// gateCapture is one captured output stream or written file.
type gateCapture struct {
	label  string // the command, for the failure message
	format string // the format (or verb) that produced the bytes
	file   string // stdout, stderr or the written file's base name
	data   []byte
}

// leakGate checks captures against the corpus keys and records which formats
// produced checked output from a Report with findings.
type leakGate struct {
	keys    []leakcheck.Key
	hits    []string
	covered map[string]bool
	checked int
}

// check runs the shared checker over every capture (PNG chunks included). findings
// says the captures were rendered from a Report with at least one finding.
func (g *leakGate) check(findings bool, caps ...gateCapture) {
	for _, c := range caps {
		for _, h := range leakcheck.CheckOutput(c.format, c.file, c.data, g.keys) {
			g.hits = append(g.hits, c.label+": "+h.String())
		}
		g.checked++
		// stderr (the log and the stderr summary) is never empty, so only stdout or a
		// written file shows that the format itself rendered.
		if findings && c.file != "stderr" && len(c.data) > 0 {
			g.covered[c.format] = true
		}
	}
}

// gateRun runs the CLI and fails on a usage or internal error. Every stream is ASCII
// except stdout of a binary format.
func gateRun(t *testing.T, d deps, binaryStdout bool, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut, d)
	r := result{code: code, stdout: out.String(), stderr: errOut.String()}
	if binaryStdout {
		assertASCII(t, args, result{stderr: r.stderr})
	} else {
		assertASCII(t, args, r)
	}
	if r.code != ExitOK && r.code != ExitFindings {
		t.Fatalf("%q: code=%d stderr=%q", args, r.code, r.stderr)
	}
	return r
}

// streams captures stdout and stderr of a run.
func streams(label, format string, r result) []gateCapture {
	return []gateCapture{
		{label: label, format: format, file: "stdout", data: []byte(r.stdout)},
		{label: label, format: format, file: "stderr", data: []byte(r.stderr)},
	}
}

// writtenFiles captures every file under dir, attributed to the format whose -o file
// name it is.
func writtenFiles(t *testing.T, label, dir string) []gateCapture {
	t.Helper()
	byFile := map[string]string{}
	for _, f := range report.Formats() {
		if info, _ := report.Lookup(f); info.File != "" {
			byFile[info.File] = f
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var caps []gateCapture
	for _, e := range entries {
		format, ok := byFile[e.Name()]
		if !ok {
			t.Fatalf("%s: unexpected written file %s", label, e.Name())
		}
		caps = append(caps, gateCapture{label: label, format: format, file: e.Name(), data: readFile(t, filepath.Join(dir, e.Name()))})
	}
	return caps
}

// isBinary reports whether format is registered as a binary format.
func isBinary(format string) bool {
	info, _ := report.Lookup(format)
	return info.Binary
}

// gatePass runs the capture list over the corpus with or without
// --include-test-keys and returns the saved JSON Report of the pass.
func gatePass(t *testing.T, g *leakGate, c gateCorpus, include bool) tokenhound.Report {
	t.Helper()
	// Live verification waits on the per-provider rate limits and the 429 backoff, so
	// two runs verify live (the saved Report, which report --from and fix re-render in
	// every format, and every format at once into a directory); the per-format and
	// terminal-mode runs scan with verification off.
	live := newGateEnv(t)
	offline := withEnv(scanDeps(t), map[string]string{"TOKENHOUND_LIMITS_MAX_FILE_BYTES": strconv.Itoa(gateMaxFileBytes)})
	tmp := t.TempDir()
	// --staged scans only the index, so it gets a pass of its own below.
	base := []string{"scan", c.dir, "--history", "--new-only"}
	if include {
		base = append(base, "--include-test-keys")
	}
	run := func(d deps, binary bool, extra ...string) (string, result) {
		args := append(slices.Clone(base), extra...)
		return strings.Join(args, " "), gateRun(t, d, binary, args...)
	}
	liveScan := func(extra ...string) (string, result) { return run(live, false, extra...) }
	scan := func(binary bool, extra ...string) (string, result) { return run(offline, binary, extra...) }
	formats := report.Formats()

	// The saved JSON Report, with the JSON debug log (and warnings) on stderr.
	saved := filepath.Join(tmp, "saved.json")
	label, r := liveScan("--format", "json", "-o", saved, "-v", "-v", "--log-format", "json")
	savedJSON := readFile(t, saved)
	rep := decodeReport(t, string(savedJSON))
	if include {
		g.keys = leakcheck.IDsFromReport(savedJSON, c.keys)
	}
	findings := len(rep.Findings) > 0
	g.check(findings, append(streams(label, "debug-log", r), gateCapture{label: label, format: "json", file: "saved.json", data: savedJSON})...)
	if !strings.Contains(r.stderr, `"level":"DEBUG"`) {
		t.Errorf("%s: no JSON debug log on stderr", label)
	}

	// Every registered format to stdout.
	for _, f := range formats {
		label, r := scan(isBinary(f), "--format", f, "-v")
		g.check(findings, streams(label, f, r)...)
	}
	// The terminal summary modes.
	for _, mode := range [][]string{nil, {"--plain", "-v"}, {"--quiet"}, {"--all", "-v"}} {
		label, r := scan(false, mode...)
		g.check(findings, streams(label, "terminal", r)...)
	}
	// The staged changes alone (what the pre-commit hook scans), JSON and terminal.
	for _, f := range []string{"json", "terminal"} {
		args := []string{"scan", c.dir, "--staged", "--format", f, "-v"}
		if include {
			args = append(args, "--include-test-keys")
		}
		sr := gateRun(t, offline, false, args...)
		g.check(include, streams(strings.Join(args, " "), f, sr)...)
		if f == "json" && include && !hasLocationKind(decodeReport(t, sr.stdout), "staged") {
			t.Errorf("%s: no staged location", strings.Join(args, " "))
		}
	}
	// Not-verified through the flag as well.
	label, r = liveScan("--no-verify", "--format", "json")
	g.check(findings, streams(label, "json", r)...)
	// Every format at once into a directory (terminal goes to stdout).
	out := filepath.Join(tmp, "all")
	label, r = liveScan("--format", strings.Join(formats, ","), "-o", out, "--card-label", "gate", "-v")
	g.check(findings, append(streams(label, "terminal", r), writtenFiles(t, label, out)...)...)

	// report --from the saved Report, per format and all at once.
	from := reportFromDeps(t)
	for _, f := range formats {
		args := []string{"report", "--from", saved, "--format", f}
		g.check(findings, streams(strings.Join(args, " "), f, gateRun(t, from, isBinary(f), args...))...)
	}
	fromOut := filepath.Join(tmp, "from-all")
	args := []string{"report", "--from", saved, "--format", strings.Join(formats, ","), "-o", fromOut}
	label = strings.Join(args, " ")
	g.check(findings, append(streams(label, "terminal", gateRun(t, from, false, args...)), writtenFiles(t, label, fromOut)...)...)

	// fix for one finding per status class, terminal and JSON.
	for _, id := range fixTargets(rep) {
		for _, format := range []string{"terminal", "json"} {
			args := []string{"fix", id, "--from", saved, "--format", format}
			g.check(findings, streams(strings.Join(args, " "), "fix-"+format, gateRun(t, fromDeps(t), false, args...))...)
		}
	}

	// The card is also checked through its input.
	card := report.CardDataFrom(&rep, "gate")
	cardJSON, err := json.Marshal(card)
	if err != nil {
		t.Fatal(err)
	}
	g.check(findings,
		gateCapture{label: "CardDataFrom", format: "card", file: "CardData %+v", data: fmt.Appendf(nil, "%+v", card)},
		gateCapture{label: "CardDataFrom", format: "card", file: "CardData json", data: cardJSON})
	return rep
}

// fixTargets returns the id of the first live, dead, not-verified (unsuppressed) and
// suppressed finding of rep, when present.
func fixTargets(rep tokenhound.Report) []string {
	var ids []string
	for _, want := range []func(f tokenhound.Finding) bool{
		func(f tokenhound.Finding) bool { return !f.Suppressed && f.Status == tokenhound.StatusLive },
		func(f tokenhound.Finding) bool { return !f.Suppressed && f.Status == tokenhound.StatusDead },
		func(f tokenhound.Finding) bool { return !f.Suppressed && f.Status == tokenhound.StatusNotVerified },
		func(f tokenhound.Finding) bool { return f.Suppressed },
	} {
		if i := slices.IndexFunc(rep.Findings, want); i >= 0 {
			ids = append(ids, rep.Findings[i].ID)
		}
	}
	return ids
}

// hasLocationKind reports whether rep has a location of kind.
func hasLocationKind(rep tokenhound.Report, kind string) bool {
	for _, f := range rep.Findings {
		for _, l := range f.Locations {
			if string(l.Kind) == kind {
				return true
			}
		}
	}
	return false
}

// assertStatusClasses fails unless rep holds every status class the gate covers.
func assertStatusClasses(t *testing.T, rep tokenhound.Report) {
	t.Helper()
	has := map[string]bool{}
	for _, f := range rep.Findings {
		has[string(f.Status)] = true
		has["suppressed"] = has["suppressed"] || f.Suppressed
		has["baselined"] = has["baselined"] || (f.NewVsBaseline != nil && !*f.NewVsBaseline)
		has["new"] = has["new"] || (f.NewVsBaseline != nil && *f.NewVsBaseline)
		for _, l := range f.Locations {
			has["location "+string(l.Kind)] = true
		}
	}
	for _, w := range rep.Warnings {
		has["warning "+w.Code] = true
	}
	for _, want := range []string{
		"live", "dead", "rate-limited", "unknown", "not-verified", "suppressed", "baselined", "new",
		"location commit", "location notebook", "warning file_too_large",
	} {
		if !has[want] {
			t.Errorf("the saved Report has no %s finding", want)
		}
	}
	if len(fixTargets(rep)) != 4 {
		t.Errorf("fix covers %d of 4 status classes", len(fixTargets(rep)))
	}
}

// TestLeakGateCorpus is the AD-3 release gate: over the full generated corpus, every
// registered format (to stdout, into a directory and through report --from), the
// terminal modes, fix, the baseline file and the JSON debug log hold no more of any
// key than its redacted form, raw or encoded.
func TestLeakGateCorpus(t *testing.T) {
	c := buildGateCorpus(t)
	g := &leakGate{keys: leakcheck.Keys(c.keys...), covered: map[string]bool{}}
	rep := gatePass(t, g, c, true)
	assertStatusClasses(t, rep)
	gatePass(t, g, c, false)
	g.check(true, c.captures...)
	for _, h := range g.hits {
		t.Error(h)
	}
	// A format added to the registry is exercised with no test edit, or the gate fails.
	for _, f := range report.Formats() {
		if !g.covered[f] {
			t.Errorf("format %s produced no checked output from a Report with findings", f)
		}
	}
	unknown := 0
	for _, k := range g.keys {
		if k.FindingID == leakcheck.UnknownID {
			unknown++
		}
	}
	t.Logf("checked %d outputs for %d keys (%d without a finding id)", g.checked, len(g.keys), unknown)
}

// leakyFormat is the format name of the self-test reporter; it is never registered.
const leakyFormat = "leaky-selftest"

// leakyRender is a deliberately broken reporter: it writes key raw, base64-encoded,
// URL-encoded and JSON-escaped into its text output, and a PNG with key in a tEXt
// chunk.
func leakyRender(key string) (text, png []byte) {
	var b bytes.Buffer
	b.WriteString("finding raw: " + key + "\n")
	b.WriteString("finding b64: " + base64.StdEncoding.EncodeToString([]byte(key)) + "\n")
	b.WriteString("finding url: " + keygen.Pct(key) + "\n")
	b.WriteString(`{"finding": "` + keygen.JSONEsc(key) + `"}` + "\n")

	var p bytes.Buffer
	p.WriteString("\x89PNG\r\n\x1a\n")
	chunk := func(typ string, data []byte) {
		_ = binary.Write(&p, binary.BigEndian, uint32(len(data)))
		p.WriteString(typ)
		p.Write(data)
		_ = binary.Write(&p, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(typ), data...)))
	}
	chunk("IHDR", make([]byte, 13))
	chunk("tEXt", []byte("Comment\x00"+key))
	chunk("IEND", nil)
	return b.Bytes(), p.Bytes()
}

// TestLeakGateSelfTest proves the gate fires: a leaky reporter's output, captured and
// checked like any registered format, gives a hit per planted form naming the
// format, file, byte offset and finding id.
func TestLeakGateSelfTest(t *testing.T) {
	key := cliKey(t, "openai", 301)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), "OPENAI_API_KEY="+key+"\n")
	r := runWith(t, scanDeps(t), "scan", dir, "--include-test-keys", "--format", "json")
	rep := decodeReport(t, r.stdout)
	if len(rep.Findings) != 1 {
		t.Fatalf("findings = %d", len(rep.Findings))
	}
	id := rep.Findings[0].ID

	g := &leakGate{keys: leakcheck.IDsFromReport([]byte(r.stdout), []string{key}), covered: map[string]bool{}}
	text, png := leakyRender(key)
	g.check(true,
		gateCapture{label: "leaky", format: leakyFormat, file: "stdout", data: text},
		gateCapture{label: "leaky", format: leakyFormat, file: "leaky.png", data: png})
	if !g.covered[leakyFormat] {
		t.Error("the leaky format is not marked covered")
	}
	// The gate's message never holds the key text.
	for _, h := range g.hits {
		for i := 0; i+7 <= len(key); i++ {
			if strings.Contains(h, key[i:i+7]) {
				t.Fatalf("a gate message holds key material at key offset %d", i)
			}
		}
	}

	hits := append(leakcheck.CheckOutput(leakyFormat, "stdout", text, g.keys), leakcheck.CheckOutput(leakyFormat, "leaky.png", png, g.keys)...)
	if len(hits) != len(g.hits) {
		t.Fatalf("gate recorded %d hits, checker returned %d", len(g.hits), len(hits))
	}
	lines := bytes.SplitAfter(text, []byte("\n"))
	lineStart := func(n int) int {
		off := 0
		for _, l := range lines[:n] {
			off += len(l)
		}
		return off
	}
	want := []struct {
		file, encoding string
		offset         int
	}{
		{"stdout", leakcheck.EncodingRaw, lineStart(0) + len("finding raw: ")},
		{"stdout", leakcheck.EncodingBase64, lineStart(1) + len("finding b64: ")},
		{"stdout", leakcheck.EncodingURL, lineStart(2) + len("finding url: ")},
		{"stdout", leakcheck.EncodingJSON, lineStart(3) + len(`{"finding": "`)},
		{"leaky.png chunk 1", leakcheck.EncodingRaw, len("Comment\x00")},
	}
	for _, w := range want {
		found := slices.ContainsFunc(hits, func(h leakcheck.Hit) bool {
			return h.Format == leakyFormat && h.File == w.file && h.Encoding == w.encoding && h.Offset == w.offset && h.FindingID == id
		})
		if !found {
			t.Errorf("no %s hit in %s at offset %d for %s; hits: %v", w.encoding, w.file, w.offset, id, hits)
		}
	}
}
