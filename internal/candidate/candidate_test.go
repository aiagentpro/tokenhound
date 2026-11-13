package candidate_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound"
	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/secret"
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
		Finding: tokenhound.Finding{ID: "th_0123456789abcdef", Provider: "openai", Redacted: s.Redacted()},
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
