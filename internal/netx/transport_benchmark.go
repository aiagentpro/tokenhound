//go:build benchmark

package netx

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
)

// This file exists only in a benchmark build (go build -tags benchmark). It replaces
// the transport of every netx client: purpose verify is answered in process from a
// ground truth file, every other purpose is refused before any dial. Release builds
// never contain it; scripts/no-benchmark-tag.sh proves that on every release binary
// by looking for the benchmark build tag and for BenchmarkResponderSentinel.

// BenchTruthEnv names the ground truth file of a benchmark build.
const BenchTruthEnv = "TOKENHOUND_BENCH_TRUTH"

// benchmarkSentinelText is the sentinel string. It appears in no default build.
const benchmarkSentinelText = "tokenhound-benchmark-responder-sentinel-4d9e"

// BenchmarkResponderSentinel is the sentinel symbol: the release check fails a binary
// whose symbol table or bytes hold it. It is never inlined and every benchmark
// transport calls it, so the linker keeps both the symbol and the string.
//
//go:noinline
func BenchmarkResponderSentinel() string { return benchmarkSentinelText }

// transportFor returns the benchmark transport for purpose p. The real transport is
// dropped: no request in a benchmark build ever dials.
func transportFor(p Purpose, _ *http.Transport) roundTripCloser {
	return &benchTransport{purpose: p, sentinel: BenchmarkResponderSentinel()}
}

// BenchResponder answers one verify request that passed the netx checks. It returns
// nil when it has no answer (the credential is not in the ground truth); the request
// then fails with code not_in_ground_truth and the finding stays unknown.
type BenchResponder func(req *http.Request) *http.Response

// benchTransport answers verify requests through its responder and refuses the rest.
type benchTransport struct {
	purpose  Purpose
	sentinel string
	respond  atomic.Pointer[BenchResponder]
}

// RoundTrip never dials. The netx checker has already refused a request with a bad
// scheme, port or host before it gets here.
func (t *benchTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := strings.ToLower(req.URL.Hostname())
	if t.purpose != PurposeVerify || t.sentinel == "" {
		return nil, newError(CodeBenchmarkNetworkBlocked, t.purpose, host)
	}
	f := t.respond.Load()
	if f == nil {
		return nil, newError(CodeBenchmarkNetworkBlocked, t.purpose, host)
	}
	resp := (*f)(req)
	if resp == nil {
		return nil, newError(CodeNotInGroundTruth, t.purpose, host)
	}
	if resp.Body == nil {
		resp.Body = io.NopCloser(bytes.NewReader(nil))
	}
	resp.Request = req
	return resp, nil
}

// CloseIdleConnections does nothing: there are no connections.
func (t *benchTransport) CloseIdleConnections() {}

// SetBenchResponder makes f answer the verify requests of c. It reports false, and
// changes nothing, for a client of any other purpose.
func (c *Client) SetBenchResponder(f BenchResponder) bool {
	bt, ok := c.rt.next.(*benchTransport)
	if !ok || c.purpose != PurposeVerify || f == nil {
		return false
	}
	bt.respond.Store(&f)
	return true
}

// Ground truth statuses.
const (
	BenchLive        = "live"
	BenchDead        = "dead"
	BenchRateLimited = "rate-limited"
)

// BenchAnswer is what the ground truth says about one credential.
type BenchAnswer struct {
	Provider string
	Status   string
	Evidence BenchEvidence
}

// BenchEvidence fills the provider's verify.extract fields of a live answer.
type BenchEvidence struct {
	Tier    string
	Org     string
	Project string
	Scopes  []string
	// Limits values are strings or float64.
	Limits map[string]any
}

// BenchTruth is a parsed ground truth file: an index from the hex sha256 of a
// credential to its answer, plus the answers in file order. It never holds a
// credential.
type BenchTruth struct {
	byHash  map[string]BenchAnswer
	ordered []BenchAnswer
}

// Len returns the number of credentials in t.
func (t *BenchTruth) Len() int { return len(t.byHash) }

// Answers returns the answers in file order: Answers()[i] is credentials[i].
func (t *BenchTruth) Answers() []BenchAnswer { return append([]BenchAnswer(nil), t.ordered...) }

// BenchTruthError says why a ground truth file was refused. Its text is fixed
// TokenHound wording plus a field path; it never quotes the file.
type BenchTruthError struct{ msg string }

func (e *BenchTruthError) Error() string { return e.msg }

// Reason returns the same fixed text as Error, for callers that print it.
func (e *BenchTruthError) Reason() string { return e.msg }

// NewBenchTruthError returns a BenchTruthError with the fixed text msg.
func NewBenchTruthError(msg string) *BenchTruthError { return &BenchTruthError{msg: msg} }

func truthErr(format string, args ...string) *BenchTruthError {
	s := format
	for _, a := range args {
		s = strings.Replace(s, "%s", a, 1)
	}
	return &BenchTruthError{msg: s}
}

// MaxBenchLimit bounds a numeric evidence limit (the schema's minimum and maximum).
const MaxBenchLimit = 1e15

var (
	sha256Hex  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	providerID = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
)

// truthFile is the JSON shape of docs/schema/bench-truth.v1.json.
type truthFile struct {
	SchemaVersion json.RawMessage `json:"schema_version"`
	Credentials   *[]truthEntry   `json:"credentials"`
}

type truthEntry struct {
	SHA256   string          `json:"credential_sha256"`
	Provider string          `json:"provider"`
	Status   string          `json:"status"`
	Evidence json.RawMessage `json:"evidence"`
}

// ParseBenchTruth parses and checks a ground truth file against the rules of
// docs/schema/bench-truth.v1.json, so it accepts exactly what the schema accepts
// (plus one rule the schema cannot state: a credential_sha256 is listed once). One
// JSON document and nothing after it; schema_version the number 1; unknown fields
// refused; each credential_sha256 64 lowercase hex characters; provider an id;
// status live, dead or rate-limited; evidence only on live entries, holding tier,
// org and project strings, a scopes string array and limits of strings or numbers
// within +-1e15.
func ParseBenchTruth(data []byte) (*BenchTruth, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var f truthFile
	if err := dec.Decode(&f); err != nil {
		return nil, truthErr("ground truth is not a valid JSON document of the bench-truth v1 shape")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, truthErr("ground truth has content after its JSON document")
	}
	if v, ok := jsonNumber(f.SchemaVersion); !ok || v != 1 {
		return nil, truthErr("ground truth schema_version must be 1")
	}
	if f.Credentials == nil {
		return nil, truthErr("ground truth has no credentials array")
	}
	t := &BenchTruth{byHash: make(map[string]BenchAnswer, len(*f.Credentials))}
	for i, e := range *f.Credentials {
		at := "credentials[" + strconv.Itoa(i) + "]"
		if !sha256Hex.MatchString(e.SHA256) {
			return nil, truthErr("ground truth %s: credential_sha256 must be 64 lowercase hex characters", at)
		}
		if _, dup := t.byHash[e.SHA256]; dup {
			return nil, truthErr("ground truth %s: credential_sha256 is listed twice", at)
		}
		if !providerID.MatchString(e.Provider) {
			return nil, truthErr("ground truth %s: provider must be a registry provider id", at)
		}
		switch e.Status {
		case BenchLive, BenchDead, BenchRateLimited:
		default:
			return nil, truthErr("ground truth %s: status must be live, dead or rate-limited", at)
		}
		a := BenchAnswer{Provider: e.Provider, Status: e.Status}
		if e.Evidence != nil {
			if e.Status != BenchLive {
				return nil, truthErr("ground truth %s: evidence is allowed only when status is live", at)
			}
			ev, ok := parseEvidence(e.Evidence)
			if !ok {
				return nil, truthErr("ground truth %s: evidence must hold tier, org and project strings, a scopes string array and limits of strings or numbers within 1e15", at)
			}
			a.Evidence = ev
		}
		t.byHash[e.SHA256] = a
		t.ordered = append(t.ordered, a)
	}
	return t, nil
}

// jsonNumber returns the value of a raw JSON number literal (never a string, null or
// an out-of-range number).
func jsonNumber(raw json.RawMessage) (float64, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || (raw[0] != '-' && (raw[0] < '0' || raw[0] > '9')) {
		return 0, false
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, false
	}
	f, err := n.Float64()
	if err != nil {
		return 0, false
	}
	return f, true
}

// jsonString returns the value of a raw JSON string literal (never null).
func jsonString(raw json.RawMessage) (string, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

// parseEvidence decodes an evidence object strictly: no null anywhere, no unknown
// field.
func parseEvidence(raw json.RawMessage) (BenchEvidence, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return BenchEvidence{}, false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return BenchEvidence{}, false
	}
	var ev BenchEvidence
	for k, v := range fields {
		var ok bool
		switch k {
		case "tier":
			ev.Tier, ok = jsonString(v)
		case "org":
			ev.Org, ok = jsonString(v)
		case "project":
			ev.Project, ok = jsonString(v)
		case "scopes":
			ev.Scopes, ok = parseScopes(v)
		case "limits":
			ev.Limits, ok = parseLimits(v)
		}
		if !ok {
			return BenchEvidence{}, false
		}
	}
	return ev, true
}

func parseScopes(raw json.RawMessage) ([]string, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		return nil, false
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, false
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		s, ok := jsonString(it)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func parseLimits(raw json.RawMessage) (map[string]any, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return nil, false
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, false
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if s, ok := jsonString(v); ok {
			out[k] = s
			continue
		}
		f, ok := jsonNumber(v)
		if !ok || f > MaxBenchLimit || f < -MaxBenchLimit {
			return nil, false
		}
		out[k] = f
	}
	return out, true
}

var truth atomic.Pointer[BenchTruth]

// SetBenchTruth makes t the ground truth of every benchmark verify client. The CLI
// sets it at startup; verify setup loads it for library callers (internal/benchtruth).
func SetBenchTruth(t *BenchTruth) { truth.Store(t) }

// CurrentBenchTruth returns the ground truth set by SetBenchTruth, or nil.
func CurrentBenchTruth() *BenchTruth { return truth.Load() }

// BenchLookup hashes credential and returns its ground truth answer. It misses when
// no truth is set. The credential is never stored.
func BenchLookup(credential string) (BenchAnswer, bool) {
	t := truth.Load()
	if credential == "" || t == nil {
		return BenchAnswer{}, false
	}
	sum := sha256.Sum256([]byte(credential))
	a, ok := t.byHash[hex.EncodeToString(sum[:])]
	return a, ok
}
