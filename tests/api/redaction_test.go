package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// formatAll renders v with every formatting path a library caller is likely to use:
// the fmt verbs, encoding/json and the slog text and JSON handlers.
func formatAll(t *testing.T, v any) map[string]string {
	t.Helper()
	out := map[string]string{
		"%v":  fmt.Sprintf("%v", v),
		"%+v": fmt.Sprintf("%+v", v),
		"%#v": fmt.Sprintf("%#v", v),
		"%s":  fmt.Sprintf("%s", v),
	}
	j, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal(%T): %v", v, err)
	}
	out["json"] = string(j)
	var text, js bytes.Buffer
	slog.New(slog.NewTextHandler(&text, nil)).Info("value", slog.Any("v", v))
	slog.New(slog.NewJSONHandler(&js, nil)).Info("value", slog.Any("v", v))
	out["slog text"], out["slog json"] = text.String(), js.String()
	return out
}

// TestNoFormattingPathPrintsAKey scans single-part and multi-part (AWS) keys and
// formats every root-package type that holds credential data: only the redacted
// forms appear, never a raw key or a middle slice of one.
func TestNoFormattingPathPrintsAKey(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	var raw []string
	for _, id := range []string{"openai", "anthropic"} {
		k, err := keygen.Key(reg, id, 91)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, k)
	}
	for _, part := range []string{"access_key_id", "secret_access_key"} {
		k, err := keygen.KeyPart(reg, "aws", part, 91)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, k)
	}
	text := "OPENAI_API_KEY=" + raw[0] + "\nANTHROPIC_API_KEY=" + raw[1] +
		"\nAWS_ACCESS_KEY_ID=" + raw[2] + "\nAWS_SECRET_ACCESS_KEY=" + raw[3] + "\n"

	results, err := tokenhound.Scan(context.Background(), tokenhound.Options{
		Sources:         []tokenhound.Source{tokenhound.Reader("keys.env", strings.NewReader(text))},
		Verify:          tokenhound.VerifyOptions{Disabled: true},
		IncludeTestKeys: true, Deterministic: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var events []tokenhound.Event
	for e := range results.Events() {
		events = append(events, e)
	}
	rep := results.Wait()
	if len(rep.Findings) != 3 || len(events) == 0 {
		t.Fatalf("findings = %d events = %d", len(rep.Findings), len(events))
	}

	// Forbidden fragments: every raw key and, for long ones, a middle slice that no
	// redacted form shows.
	var forbidden []string
	for _, k := range raw {
		forbidden = append(forbidden, k)
		if len(k) >= 30 {
			forbidden = append(forbidden, k[len(k)/2-5:len(k)/2+5])
		}
	}
	check := func(name string, v any, mustShow []string) {
		t.Helper()
		for path, s := range formatAll(t, v) {
			for _, f := range forbidden {
				if strings.Contains(s, f) {
					t.Errorf("%s via %s shows key material", name, path)
				}
			}
			for _, want := range mustShow {
				if !strings.Contains(s, want) {
					t.Errorf("%s via %s lacks redacted form %q:\n%s", name, path, want, s)
				}
			}
		}
	}

	var allRedacted []string
	multi := false
	for _, f := range rep.Findings {
		allRedacted = append(allRedacted, f.Redacted)
		check("Finding "+f.Provider, f, []string{f.Redacted})
		check("*Finding "+f.Provider, &f, []string{f.Redacted})
		for _, l := range f.Locations {
			check("Location", l, nil)
		}
		for _, p := range f.CredentialParts {
			multi = true
			check("CredentialPart "+p.Name, p, []string{p.Redacted})
		}
	}
	if !multi {
		t.Error("no multi-part credential in the Report")
	}
	check("Report", *rep, allRedacted)
	check("*Report", rep, nil)
	for _, e := range events {
		check("Event "+string(e.Kind), e, []string{e.Redacted})
	}
}

// TestTypesHaveNoKeyField: the types that describe a credential have no field that
// could hold key material or file content.
func TestTypesHaveNoKeyField(t *testing.T) {
	banned := []string{"Secret", "Key", "Raw", "Line", "Text"}
	for _, typ := range []reflect.Type{
		reflect.TypeFor[tokenhound.Finding](),
		reflect.TypeFor[tokenhound.Event](),
		reflect.TypeFor[tokenhound.CredentialPart](),
	} {
		for f := range typ.Fields() {
			for _, b := range banned {
				if f.Name == b {
					t.Errorf("%s has a field named %s", typ, f.Name)
				}
			}
		}
	}
}
