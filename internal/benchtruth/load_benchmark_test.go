//go:build benchmark

package benchtruth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/registry"
	regdata "github.com/aiagentpro/tokenhound/registry"
)

func shaHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func defaultReg(t *testing.T) *registry.Registry {
	t.Helper()
	r, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// headerLimitsProvider reads limits from a header.
const headerLimitsProvider = `id: demo-hdr
name: Demo Header
docs_url: https://hdr.example.com/docs
revoke_url: https://hdr.example.com/keys
rotate_doc: https://hdr.example.com/rotate
usage_url: https://hdr.example.com/usage
patterns:
  - name: api-key
    regex: '\bdemoh_[A-Za-z0-9]{40}\b'
    confidence: high
    prefix: demoh_
    keywords: [demoh]
    test_marker: {position: end, encoding: plain}
    negative_examples:
      - "DEMOH_API_KEY=demoh_your-key"
verify:
  method: GET
  url: https://api.hdr.example.com/v1/me
  auth: {scheme: bearer}
  live_when: {status: [200]}
  dead_when: {status: [401]}
  extract:
    limits: {header: x-ratelimit-limit-requests}
`

func headerReg(t *testing.T) *registry.Registry {
	t.Helper()
	m := fstest.MapFS{}
	for _, name := range []string{"snapshot.yaml", "schema/provider.json"} {
		data, err := fs.ReadFile(regdata.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		m[name] = &fstest.MapFile{Data: data}
	}
	m["providers/demo-hdr.yaml"] = &fstest.MapFile{Data: []byte(headerLimitsProvider)}
	r, _, err := registry.Load(m)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// detectOnly returns a provider id of reg without any verify block.
func detectOnly(t *testing.T, reg *registry.Registry) string {
	t.Helper()
	for _, p := range reg.Providers() {
		if len(verifyBlocks(p)) == 0 {
			return p.ID
		}
	}
	t.Fatal("no detect-only provider")
	return ""
}

func write(t *testing.T, doc string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "truth.json")
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func one(provider, status, extra string) string {
	return `{"schema_version":1,"credentials":[{"credential_sha256":"` + shaHex("k") + `","provider":"` + provider + `","status":"` + status + `"` + extra + `}]}`
}

// wantMsg requires a BenchTruthError whose text contains want and quotes nothing.
func wantMsg(t *testing.T, name string, err error, want string) {
	t.Helper()
	var te *netx.BenchTruthError
	if !errors.As(err, &te) {
		t.Errorf("%s: err = %v, want a BenchTruthError", name, err)
		return
	}
	if !strings.Contains(te.Reason(), want) || strings.Contains(te.Reason(), "\n") ||
		strings.Contains(te.Reason(), shaHex("k")) || strings.Contains(te.Reason(), "SECRETISH") {
		t.Errorf("%s: message %q, want it to contain %q and quote nothing", name, te.Reason(), want)
	}
}

func TestLoad(t *testing.T) {
	reg := defaultReg(t)
	dir := t.TempDir()
	big := filepath.Join(dir, "big.json")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	// A sparse file one byte over the limit: refused from its size, never read.
	if err := f.Truncate(MaxBytes + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	dup := `{"schema_version":1,"credentials":[{"credential_sha256":"` + shaHex("k") + `","provider":"openai","status":"live"},{"credential_sha256":"` + shaHex("k") + `","provider":"openai","status":"dead"}]}`
	cases := map[string]struct {
		path string
		want string
	}{
		"missing file":     {filepath.Join(dir, "nope.json"), "cannot read"},
		"directory":        {dir, "not a regular file"},
		"oversize":         {big, "larger than 64 MiB"},
		"invalid json":     {write(t, `{"schema_version":1,"credentials":[SECRETISH`), "does not match docs/schema/bench-truth.v1.json"},
		"schema invalid":   {write(t, one("openai", "unknown", "")), "does not match docs/schema"},
		"duplicate":        {write(t, dup), "credentials[1]: credential_sha256 is listed twice"},
		"unknown provider": {write(t, one("no-such-provider", "live", "")), "credentials[0]: provider is not in the registry"},
		"no verify block":  {write(t, one(detectOnly(t, reg), "live", "")), "credentials[0]: provider has no verify block"},
	}
	for name, tc := range cases {
		_, err := Load(tc.path, reg)
		wantMsg(t, name, err, tc.want)
	}
	tr, err := Load(write(t, one("openai", "live", `,"evidence":{"org":"o","limits":{"rpm":1,"tpm":2}}`)), reg)
	if err != nil || tr.Len() != 1 {
		t.Fatalf("valid truth: %v", err)
	}
	if _, err := Load(write(t, one("openai", "dead", "")), reg); err != nil {
		t.Errorf("dead: %v", err)
	}
}

func TestCheckHeaderLimits(t *testing.T) {
	reg := headerReg(t)
	_, err := Check([]byte(one("demo-hdr", "live", `,"evidence":{"limits":{"a":1,"b":2}}`)), reg)
	wantMsg(t, "two header limits", err, "credentials[0]: limits has more than one entry but the provider reads limits from a header")
	if _, err := Check([]byte(one("demo-hdr", "live", `,"evidence":{"limits":{"a":1}}`)), reg); err != nil {
		t.Errorf("one header limit: %v", err)
	}
	_, err = Check([]byte(one("openai", "live", "")), nil)
	wantMsg(t, "nil registry", err, "registry is unavailable")
}

func TestLoadEnv(t *testing.T) {
	reg := defaultReg(t)
	for name, env := range map[string]map[string]string{
		"unset": {},
		"empty": {netx.BenchTruthEnv: ""},
		"blank": {netx.BenchTruthEnv: "  "},
	} {
		_, err := LoadEnv(func(k string) (string, bool) { v, ok := env[k]; return v, ok }, reg)
		wantMsg(t, name, err, "set TOKENHOUND_BENCH_TRUTH")
	}
	path := write(t, one("openai", "live", ""))
	if tr, err := LoadEnv(func(string) (string, bool) { return path, true }, reg); err != nil || tr.Len() != 1 {
		t.Errorf("LoadEnv = %v", err)
	}
}
