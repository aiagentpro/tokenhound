package verify

import (
	"encoding/base64"
	"net/http"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/registry"
)

func newReq(t *testing.T, url string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

var fixedNow = time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)

func TestAuthSchemeRequestShape(t *testing.T) {
	const key = "k-0123456789-TOKENHOUNDTEST"
	cases := []struct {
		name   string
		auth   registry.Auth
		url    string
		header map[string]string
		query  map[string]string
	}{
		{"bearer", registry.Auth{Scheme: "bearer"}, "https://a.example.com/x", map[string]string{"Authorization": "Bearer " + key}, nil},
		{"header", registry.Auth{Scheme: "header", Name: "x-api-key"}, "https://a.example.com/x", map[string]string{"X-Api-Key": key}, nil},
		{"query", registry.Auth{Scheme: "query", Name: "key"}, "https://a.example.com/x?v=1", nil, map[string]string{"key": key, "v": "1"}},
		{"basic", registry.Auth{Scheme: "basic"}, "https://a.example.com/x", map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(key+":"))}, nil},
		{"azure-key", registry.Auth{Scheme: "azure-key"}, "https://a.example.com/x", map[string]string{"Api-Key": key}, nil},
		{"gcp-key", registry.Auth{Scheme: "gcp-key"}, "https://a.example.com/x", map[string]string{"X-Goog-Api-Key": key}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := newReq(t, tc.url)
			if !applyAuth(req, tc.auth, credential{key: key}, fixedNow) {
				t.Fatal("applyAuth refused a valid scheme")
			}
			for k, v := range tc.header {
				if got := req.Header.Get(k); got != v {
					t.Errorf("header %s = %q, want %q", k, got, v)
				}
			}
			for k, v := range tc.query {
				if got := req.URL.Query().Get(k); got != v {
					t.Errorf("query %s = %q, want %q", k, got, v)
				}
			}
			if tc.query == nil && req.URL.RawQuery != "" {
				t.Errorf("unexpected query %q", req.URL.RawQuery)
			}
			if tc.header == nil && len(req.Header) != 0 {
				t.Errorf("unexpected headers %v", req.Header)
			}
		})
	}
}

func TestAuthRefusals(t *testing.T) {
	for name, a := range map[string]registry.Auth{
		"unknown scheme":      {Scheme: "oauth"},
		"header without name": {Scheme: "header"},
		"query without name":  {Scheme: "query"},
		"empty scheme":        {},
	} {
		if supportedScheme(a) {
			t.Errorf("%s: supportedScheme = true", name)
		}
		if applyAuth(newReq(t, "https://a.example.com/"), a, credential{key: "k"}, fixedNow) {
			t.Errorf("%s: applyAuth = true", name)
		}
	}
	if applyAuth(newReq(t, "https://a.example.com/"), registry.Auth{Scheme: "bearer"}, credential{}, fixedNow) {
		t.Error("empty key accepted")
	}
	// SigV4 needs both parts and an amazonaws.com host.
	sig := registry.Auth{Scheme: "aws-sigv4"}
	both := credential{key: "AKIDEXAMPLE", parts: map[string]string{"access_key_id": "AKIDEXAMPLE", "secret_access_key": "s"}}
	if applyAuth(newReq(t, "https://api.example.com/x"), sig, both, fixedNow) {
		t.Error("sigv4 accepted a non-amazonaws.com host")
	}
	if applyAuth(newReq(t, "https://bedrock.us-east-1.amazonaws.com/x"), sig, credential{key: "AKIDEXAMPLE", parts: map[string]string{"access_key_id": "AKIDEXAMPLE"}}, fixedNow) {
		t.Error("sigv4 accepted a missing secret")
	}
	if !applyAuth(newReq(t, "https://bedrock.us-east-1.amazonaws.com/x"), sig, both, fixedNow) {
		t.Error("sigv4 refused a valid request")
	}
}

// TestSigV4Vanilla is the AWS Signature V4 test suite case "get-vanilla": the signature
// is published by AWS, which pins the algorithm.
func TestSigV4Vanilla(t *testing.T) {
	req := newReq(t, "https://example.amazonaws.com/")
	at := time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC)
	sigV4(req, "AKIDEXAMPLE", "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "service", "us-east-1", at)
	want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, " +
		"SignedHeaders=host;x-amz-date, Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"
	if got := req.Header.Get("Authorization"); got != want {
		t.Errorf("Authorization = %q\nwant %q", got, want)
	}
	if got := req.Header.Get("X-Amz-Date"); got != "20150830T123600Z" {
		t.Errorf("X-Amz-Date = %q", got)
	}
}

// TestSigV4Bedrock pins the header for the registry's Bedrock URL over a fixed clock:
// service and region come from the host. The expected signature was computed with an
// independent implementation.
func TestSigV4Bedrock(t *testing.T) {
	req := newReq(t, "https://bedrock.us-east-1.amazonaws.com/foundation-models")
	cr := credential{key: "AKIDEXAMPLE", parts: map[string]string{
		"access_key_id": "AKIDEXAMPLE", "secret_access_key": "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY",
	}}
	if !applyAuth(req, registry.Auth{Scheme: "aws-sigv4"}, cr, fixedNow) {
		t.Fatal("refused")
	}
	want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20261113/us-east-1/bedrock/aws4_request, " +
		"SignedHeaders=host;x-amz-date, Signature=490e861f70d5f37030ea938a1d6d882bcd330b7744c9c4ba8ac3c1ee74922127"
	if got := req.Header.Get("Authorization"); got != want {
		t.Errorf("Authorization = %q\nwant %q", got, want)
	}
	if got := req.Header.Get("X-Amz-Date"); got != "20261113T120000Z" {
		t.Errorf("X-Amz-Date = %q", got)
	}
	if len(req.Header.Values("Authorization")) != 1 || req.Body != nil {
		t.Error("request must carry one Authorization header and no body")
	}
}

func TestCanonicalQueryAndPath(t *testing.T) {
	u := newReq(t, "https://x.us-east-1.amazonaws.com/a b/c?b=2&a=1&a=0&c=x%20y").URL
	if got := canonicalQuery(u); got != "a=0&a=1&b=2&c=x%20y" {
		t.Errorf("canonicalQuery = %q", got)
	}
	if got := canonicalPath(u); got != "/a%2520b/c" {
		t.Errorf("canonicalPath = %q", got)
	}
	if got := canonicalPath(newReq(t, "https://x.us-east-1.amazonaws.com").URL); got != "/" {
		t.Errorf("empty path = %q", got)
	}
}
