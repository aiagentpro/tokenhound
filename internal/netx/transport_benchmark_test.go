//go:build benchmark

package netx

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/warnx"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

const benchKey = "sk-bench-TOKENHOUNDTEST-0123456789abcdefghij"

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestBenchmarkSentinel(t *testing.T) {
	if BenchmarkResponderSentinel() != benchmarkSentinelText || !strings.Contains(benchmarkSentinelText, "sentinel") {
		t.Fatal("sentinel")
	}
	// The release check looks for the same symbol and string.
	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "no-benchmark-tag.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"sentinel_symbol=BenchmarkResponderSentinel\n", "sentinel_text=" + benchmarkSentinelText + "\n"} {
		if !strings.Contains(string(script), want) {
			t.Errorf("scripts/no-benchmark-tag.sh lacks %q", want)
		}
	}
	c := mustClient(t, PurposeVerify, Config{}, "api.example.com")
	bt, ok := c.rt.next.(*benchTransport)
	if !ok || bt.sentinel != benchmarkSentinelText {
		t.Fatalf("verify client transport is %T, want the benchmark transport", c.rt.next)
	}
}

// TestBenchOtherPurposesBlocked: every purpose but verify fails before any dial with
// code benchmark_network_blocked, which warnx turns into the documented warning. The
// key in the URL reaches neither the error nor the warning.
func TestBenchOtherPurposesBlocked(t *testing.T) {
	before := Dials()
	for _, p := range Purposes() {
		if p == PurposeVerify {
			continue
		}
		t.Run(string(p), func(t *testing.T) {
			c := mustClient(t, p, Config{}, "api.example.com")
			if c.SetBenchResponder(func(*http.Request) *http.Response { return okResponse() }) {
				t.Error("SetBenchResponder accepted a non-verify client")
			}
			_, err := c.Do(get(t, nil, "https://api.example.com/v1?key="+benchKey))
			wantCode(t, err, CodeBenchmarkNetworkBlocked)
			w := warnx.From(fmt.Errorf("refresh: %w", err))
			if w.Code != model.CodeBenchmarkNetworkBlocked {
				t.Errorf("warning code = %q", w.Code)
			}
			if strings.Contains(fmt.Sprintf("%v %#v %+v", err, err, w), benchKey[10:]) {
				t.Error("error or warning holds the key")
			}
			// The library Transport path is blocked too.
			req := get(t, nil, "https://api.example.com/")
			if _, err := c.Transport().RoundTrip(req); err == nil {
				t.Error("Transport().RoundTrip succeeded")
			} else {
				wantCode(t, err, CodeBenchmarkNetworkBlocked)
			}
		})
	}
	if Dials() != before {
		t.Errorf("dials = %d, want none", Dials()-before)
	}
}

func okResponse() *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("ok"))}
}

// TestBenchVerifyChecksRunFirst: the scheme, port, userinfo and allowlist checks refuse
// a request before the responder sees it.
func TestBenchVerifyChecksRunFirst(t *testing.T) {
	before := Dials()
	c := mustClient(t, PurposeVerify, Config{}, "api.example.com")
	var mu sync.Mutex
	calls := 0
	if !c.SetBenchResponder(func(*http.Request) *http.Response {
		mu.Lock()
		calls++
		mu.Unlock()
		return okResponse()
	}) {
		t.Fatal("SetBenchResponder refused a verify client")
	}
	for raw, code := range map[string]Code{
		"http://api.example.com/":       CodeHTTPScheme,
		"https://evil.example.com/":     CodeHostNotAllowed,
		"https://api.example.com:8443/": CodeHostNotAllowed,
		"https://u:p@api.example.com/":  CodeHostNotAllowed,
	} {
		_, err := c.Do(get(t, nil, raw))
		wantCode(t, err, code)
	}
	if calls != 0 {
		t.Errorf("responder called %d times for refused requests", calls)
	}
	doOK(t, c, get(t, nil, "https://API.example.com/v1"))
	if calls != 1 {
		t.Errorf("responder calls = %d, want 1", calls)
	}
	if Dials() != before {
		t.Errorf("dials = %d, want none", Dials()-before)
	}
	c.CloseIdleConnections()
}

// TestBenchVerifyWithoutAnswerBlocked: no responder fails with code
// benchmark_network_blocked, a responder with no answer with code not_in_ground_truth,
// and neither dials.
func TestBenchVerifyWithoutAnswerBlocked(t *testing.T) {
	before := Dials()
	c := mustClient(t, PurposeVerify, Config{}, "api.example.com")
	_, err := c.Do(get(t, nil, "https://api.example.com/"))
	wantCode(t, err, CodeBenchmarkNetworkBlocked)
	c.SetBenchResponder(func(*http.Request) *http.Response { return nil })
	_, err = c.Do(get(t, nil, "https://api.example.com/"))
	wantCode(t, err, CodeNotInGroundTruth)
	if c.SetBenchResponder(nil) {
		t.Error("SetBenchResponder(nil) reported success")
	}
	if Dials() != before {
		t.Errorf("dials = %d, want none", Dials()-before)
	}
}

func TestParseBenchTruth(t *testing.T) {
	h := hashOf(benchKey)
	valid := `{"schema_version":1,"credentials":[{"credential_sha256":"` + h + `","provider":"openai","status":"live","evidence":{"org":"acme","scopes":["a"],"limits":{"rpm":100,"tpm":"9000"}}},{"credential_sha256":"` + hashOf("x") + `","provider":"azure-openai","status":"rate-limited"}]}`
	tr, err := ParseBenchTruth([]byte(valid))
	if err != nil || tr.Len() != 2 {
		t.Fatalf("valid truth: %v len %d", err, tr.Len())
	}
	if a := tr.byHash[h]; a.Provider != "openai" || a.Status != BenchLive || a.Evidence.Org != "acme" || a.Evidence.Limits["rpm"] != float64(100) || a.Evidence.Limits["tpm"] != "9000" {
		t.Errorf("answer = %+v", a)
	}
	entry := func(hash, provider, status, extra string) string {
		return `{"schema_version":1,"credentials":[{"credential_sha256":"` + hash + `","provider":"` + provider + `","status":"` + status + `"` + extra + `}]}`
	}
	bad := map[string]string{
		"not json":          `{`,
		"empty":             ``,
		"two documents":     `{"schema_version":1,"credentials":[]} {}`,
		"trailing token":    `{"schema_version":1,"credentials":[]} ]`,
		"version string":    `{"schema_version":"1","credentials":[]}`,
		"version huge":      `{"schema_version":1e400,"credentials":[]}`,
		"evidence null":     entry(h, "openai", "live", `,"evidence":null`),
		"org null":          entry(h, "openai", "live", `,"evidence":{"org":null}`),
		"scope null":        entry(h, "openai", "live", `,"evidence":{"scopes":[null]}`),
		"limit huge":        entry(h, "openai", "live", `,"evidence":{"limits":{"rpm":1e400}}`),
		"limit over 1e15":   entry(h, "openai", "live", `,"evidence":{"limits":{"rpm":2e15}}`),
		"dead evidence":     entry(h, "openai", "dead", `,"evidence":{"org":"o"}`),
		"no version":        `{"credentials":[]}`,
		"version 2":         `{"schema_version":2,"credentials":[]}`,
		"no credentials":    `{"schema_version":1}`,
		"unknown field":     `{"schema_version":1,"credentials":[],"keys":[]}`,
		"short hash":        entry("abc", "openai", "live", ""),
		"upper hash":        entry(strings.ToUpper(h), "openai", "live", ""),
		"bad provider":      entry(h, "Open AI", "live", ""),
		"bad status":        entry(h, "openai", "unknown", ""),
		"unknown entry key": entry(h, "openai", "live", `,"key":"x"`),
		"bad evidence":      entry(h, "openai", "live", `,"evidence":{"org":1}`),
		"evidence extra":    entry(h, "openai", "live", `,"evidence":{"raw":"x"}`),
		"bad limit":         entry(h, "openai", "live", `,"evidence":{"limits":{"rpm":[1]}}`),
		"duplicate": `{"schema_version":1,"credentials":[{"credential_sha256":"` + h + `","provider":"openai","status":"live"},` +
			`{"credential_sha256":"` + h + `","provider":"openai","status":"dead"}]}`,
	}
	for name, doc := range bad {
		_, err := ParseBenchTruth([]byte(doc))
		var te *BenchTruthError
		if err == nil || !asTruthErr(err, &te) {
			t.Errorf("%s: err = %v, want a BenchTruthError", name, err)
			continue
		}
		if strings.Contains(te.Error(), h) || strings.Contains(te.Error(), "Open AI") {
			t.Errorf("%s: message quotes the file: %q", name, te.Error())
		}
	}
	for _, doc := range []string{`{"schema_version":1,"credentials":[]}`, `{"schema_version":1.0,"credentials":[]}`, "{\"schema_version\":1,\"credentials\":[]}\n"} {
		if _, err := ParseBenchTruth([]byte(doc)); err != nil {
			t.Errorf("%s: %v", doc, err)
		}
	}
	if a := tr.Answers(); len(a) != 2 || a[0].Provider != "openai" || a[1].Provider != "azure-openai" {
		t.Errorf("Answers() = %+v, want file order", a)
	}
}

func asTruthErr(err error, te **BenchTruthError) bool {
	e, ok := err.(*BenchTruthError)
	*te = e
	return ok
}

// TestBenchLookupHoldsOnlyHashes: lookups hash the credential, and the parsed truth
// holds no credential.
func TestBenchLookupHoldsOnlyHashes(t *testing.T) {
	t.Cleanup(func() { SetBenchTruth(nil) })
	tr, err := ParseBenchTruth([]byte(`{"schema_version":1,"credentials":[{"credential_sha256":"` + hashOf(benchKey) + `","provider":"openai","status":"dead"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	SetBenchTruth(tr)
	if a, ok := BenchLookup(benchKey); !ok || a.Status != BenchDead || a.Provider != "openai" {
		t.Errorf("lookup = %+v %v", a, ok)
	}
	if _, ok := BenchLookup(benchKey + "x"); ok {
		t.Error("unknown credential found")
	}
	if _, ok := BenchLookup(""); ok {
		t.Error("empty credential found")
	}
	if strings.Contains(fmt.Sprintf("%#v", tr), benchKey[10:]) {
		t.Error("truth holds the key")
	}
}
