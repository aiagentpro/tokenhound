package suppress

import (
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/ownership"
)

func build(t *testing.T, include bool) Suppressor {
	t.Helper()
	f, ok := Lookup(Default)
	if !ok {
		t.Fatal("default suppressor not registered")
	}
	s, err := f(Options{IncludeTestKeys: include})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTestKeys(t *testing.T) {
	for _, tc := range []struct {
		name            string
		marker, include bool
		want            bool
	}{
		{"test key suppressed by default", true, false, true},
		{"test key kept with IncludeTestKeys", true, true, false},
		{"real key never suppressed", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := ownership.Full()
			before.SuppressionReason = ""
			c := candidate.Candidate{Finding: before, Ctx: candidate.SuppressCtx{TestMarker: tc.marker}}
			build(t, tc.include).Suppress(&c)
			f := c.Finding
			if f.Suppressed != tc.want {
				t.Errorf("Suppressed = %v, want %v", f.Suppressed, tc.want)
			}
			if tc.want && f.SuppressionReason != ReasonTestKey || !tc.want && f.SuppressionReason != "" {
				t.Errorf("SuppressionReason = %q", f.SuppressionReason)
			}
			if changed := ownership.Changed(before, f, ownership.Suppress); len(changed) != 0 {
				t.Errorf("suppress changed fields it does not own: %v", changed)
			}
		})
	}
}
