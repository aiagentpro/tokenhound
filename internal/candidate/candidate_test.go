package candidate_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/secret"
	"github.com/aiagentpro/tokenhound/pkg/model"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

func TestCandidateShowsOnlyRedactedKey(t *testing.T) {
	r, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	key, err := keygen.Key(r, "openai", 21)
	if err != nil {
		t.Fatal(err)
	}
	s := secret.New(key)
	c := candidate.Candidate{
		Finding: model.Finding{ID: "th_0123456789abcdef", Provider: "openai", Redacted: s.Redacted()},
		Key:     s,
		Ctx:     candidate.SuppressCtx{TestMarker: true, AllowlistHits: []string{"rule-1"}},
	}
	var logged bytes.Buffer
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("m", "c", c)
	slog.New(slog.NewTextHandler(&logged, nil)).Info("m", "c", c)
	outs := []string{fmt.Sprintf("%v", &c), logged.String()}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		outs = append(outs, fmt.Sprintf(verb, c))
	}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	outs = append(outs, string(b))
	for _, out := range outs {
		if strings.Contains(out, key) || strings.Contains(out, keygen.Marker) {
			t.Errorf("output leaks the key: %s", out)
		}
	}
	if !strings.Contains(string(b), `"key":"`+s.Redacted()+`"`) {
		t.Errorf("JSON lacks the redacted key: %s", b)
	}
	if !strings.Contains(string(b), `"ctx":{"test_marker":true,"inline_allow":false,"allowlist_hits":["rule-1"]}`) {
		t.Errorf("JSON ctx shape: %s", b)
	}
	if !strings.Contains(fmt.Sprintf("%+v", c), "Key:"+s.Redacted()) {
		t.Errorf("%%+v lacks the redacted key: %+v", c)
	}
}

func TestChunkShowsNoContent(t *testing.T) {
	const content = "very-private-content-TOKENHOUNDTEST"
	c := candidate.Chunk{Location: model.Location{Kind: model.LocationFile, Path: "a.env"}, Data: []byte(content)}
	var logged bytes.Buffer
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("m", "c", c)
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	outs := []string{logged.String(), string(b)}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		outs = append(outs, fmt.Sprintf(verb, c))
	}
	for _, out := range outs {
		if strings.Contains(out, "private") || strings.Contains(out, "70726976") {
			t.Errorf("output leaks chunk data: %s", out)
		}
		if !strings.Contains(out, "a.env") {
			t.Errorf("output lacks the path: %s", out)
		}
	}
}

func TestDecodedChunkShowsNoRoot(t *testing.T) {
	const root = "root-only-secret-TOKENHOUNDTEST"
	const data = "decoded-secret-TOKENHOUNDTEST"
	o := &candidate.Origin{Root: []byte(root), Offsets: make([]int32, len(data)), Depth: 2}
	c := candidate.Chunk{Location: model.Location{Kind: model.LocationFile, Path: "b.txt"}, Data: []byte(data), Origin: o}
	var logged bytes.Buffer
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("m", "c", c, "o", o)
	slog.New(slog.NewTextHandler(&logged, nil)).Info("m", "c", c, "o", *o)
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	ob, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	outs := []string{logged.String(), string(b), string(ob)}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		outs = append(outs, fmt.Sprintf(verb, c), fmt.Sprintf(verb, o), fmt.Sprintf(verb, *o))
	}
	for _, out := range outs {
		if strings.Contains(out, "secret") || strings.Contains(out, keygen.Marker) || strings.Contains(out, "736563726574") {
			t.Errorf("output leaks decoded or root content: %s", out)
		}
	}
	if !strings.Contains(string(ob), `"depth":2`) || !strings.Contains(fmt.Sprint(o), "depth 2") {
		t.Errorf("origin output lacks the depth: %s %v", ob, o)
	}
}

func TestRootIndex(t *testing.T) {
	x := candidate.NewRootIndex([]byte("a\nbc\n\nd"))
	if got := x.Newlines(); fmt.Sprint(got) != "[1 4 5]" || &x.Newlines()[0] != &got[0] {
		t.Errorf("Newlines = %v, or not computed once", got)
	}
}

func TestCandidatePartsShowOnlyRedactedKeys(t *testing.T) {
	r, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	id, err := keygen.KeyPart(r, "aws", "access_key_id", 5)
	if err != nil {
		t.Fatal(err)
	}
	sec, err := keygen.KeyPart(r, "aws", "secret_access_key", 5)
	if err != nil {
		t.Fatal(err)
	}
	a, b := secret.New(id), secret.New(sec)
	c := candidate.Candidate{
		Finding:  model.Finding{ID: "th_0123456789abcdef", Provider: "aws", Redacted: a.Redacted()},
		Key:      a,
		Parts:    []candidate.Part{{Name: "access_key_id", Key: a}, {Name: "secret_access_key", Key: b}},
		Unpaired: true,
	}
	var logged bytes.Buffer
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("m", "c", c)
	slog.New(slog.NewTextHandler(&logged, nil)).Info("m", "c", c)
	outs := []string{fmt.Sprintf("%v", &c), logged.String()}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		outs = append(outs, fmt.Sprintf(verb, c), fmt.Sprintf(verb, c.Parts))
	}
	js, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	outs = append(outs, string(js))
	for _, out := range outs {
		for _, k := range []string{id, sec, keygen.Marker} {
			if strings.Contains(out, k) {
				t.Errorf("output leaks a part: %s", out)
			}
		}
	}
	want := `"parts":[{"name":"access_key_id","key":"` + a.Redacted() + `"},{"name":"secret_access_key","key":"` + b.Redacted() + `"}],"unpaired":true`
	if !strings.Contains(string(js), want) {
		t.Errorf("JSON parts shape: %s", js)
	}
}

// TestLocationAllowCovers: a bare allow covers any finding, the id form only the named
// ids.
func TestLocationAllowCovers(t *testing.T) {
	bare := candidate.LocationAllow{Bare: true}
	if !bare.Covers() || !bare.Covers("th_0123456789abcdef") {
		t.Error("a bare allow must cover every finding")
	}
	ids := candidate.LocationAllow{IDs: []string{"openai.project-key", "th_0123456789abcdef"}}
	if !ids.Covers("anthropic.api-key", "th_0123456789abcdef") || !ids.Covers("openai.project-key") {
		t.Error("the id form must cover a named id")
	}
	if ids.Covers("anthropic.api-key", "th_fedcba9876543210") || ids.Covers() {
		t.Error("the id form must not cover an unnamed id")
	}
}
