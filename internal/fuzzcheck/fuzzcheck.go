// Package fuzzcheck holds the assertions every fuzz target shares and the fuzz
// inventory (Story 4.13). It is imported by tests only.
//
// The assertions are: no panic (the fuzz engine fails a target that panics; a target
// whose code under test recovers its own panics checks for the recovery's trace),
// AD-26 limits honoured (Within) and AD-3 text hygiene (NoInput, Warnings): no warning
// field, issue or message repeats any substring of the input of MinLeak bytes or more.
package fuzzcheck

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

// MinLeak is the shortest input substring that counts as repeated input (AD-3).
const MinLeak = 8

// detailRE is the shape of a detail code (docs/schema/report.v1.json), or empty.
var detailRE = regexp.MustCompile(`^([a-z][a-z0-9_]*)?$`)

// Leak returns the first substring of text, MinLeak bytes long, that also occurs in
// input, or "" when there is none. Every fixed string (fixed vocabulary such as a file
// name the test chose or a documented code) of MinLeak bytes or more is cut out of
// text first, so a window never spans or includes one. Shorter fixed strings are
// ignored: cutting text at a short word such as "on" or "id" would split a repeated
// value into pieces too short to count and hide the leak.
func Leak(input []byte, text string, fixed ...string) string {
	if len(input) < MinLeak || len(text) < MinLeak {
		return ""
	}
	vocab := slices.Clone(fixed)
	// Longest first, so a fixed string that contains a shorter one is cut whole.
	slices.SortFunc(vocab, func(a, b string) int { return len(b) - len(a) })
	segs := []string{text}
	for _, f := range vocab {
		if len(f) < MinLeak {
			continue
		}
		var next []string
		for _, s := range segs {
			next = append(next, strings.Split(s, f)...)
		}
		segs = next
	}
	for _, s := range segs {
		for i := 0; i+MinLeak <= len(s); i++ {
			if w := s[i : i+MinLeak]; bytes.Contains(input, []byte(w)) {
				return w
			}
		}
	}
	return ""
}

// NoInput fails t when text (named by field) repeats a MinLeak-byte substring of
// input outside the fixed vocabulary.
func NoInput(t testing.TB, input []byte, field, text string, fixed ...string) {
	t.Helper()
	if w := Leak(input, text, fixed...); w != "" {
		t.Fatalf("%s repeats input bytes %q (AD-3)", field, w)
	}
}

// Warnings fails t when a warning has an undocumented code or a malformed detail
// code, or when its Location or DetailCode repeats input outside fixed. The warning's
// own documented code is fixed vocabulary.
func Warnings(t testing.TB, input []byte, ws []model.Warning, fixed ...string) {
	t.Helper()
	codes := model.WarningCodes()
	for _, w := range ws {
		if _, ok := slices.BinarySearch(codes, w.Code); !ok {
			t.Fatalf("warning code %q is not documented", w.Code)
		}
		if !detailRE.MatchString(w.DetailCode) {
			t.Fatalf("warning %s has a malformed detail code", w.Code)
		}
		vocab := append(slices.Clone(fixed), w.Code)
		NoInput(t, input, "warning "+w.Code+" location", w.Location, vocab...)
		NoInput(t, input, "warning "+w.Code+" detail_code", w.DetailCode, vocab...)
	}
}

// Within fails t when got passes limit (an AD-26 size, depth or entry limit).
func Within(t testing.TB, what string, got, limit int) {
	t.Helper()
	if got > limit {
		t.Fatalf("%s = %d, over the limit %d (AD-26)", what, got, limit)
	}
}

// SchemaVocab returns the names a message or location built from a JSON Schema may
// repeat without repeating input: every property name and every string enum or const
// value, at any depth. Descriptions, patterns, ids and other schema text are not
// vocabulary. Invalid JSON gives nil.
func SchemaVocab(data []byte) []string {
	var v any
	if json.Unmarshal(data, &v) != nil {
		return nil
	}
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, x := range v {
				switch k {
				case "properties":
					if props, ok := x.(map[string]any); ok {
						for name := range props {
							out = append(out, name)
						}
					}
				case "enum":
					if list, ok := x.([]any); ok {
						for _, e := range list {
							if s, ok := e.(string); ok {
								out = append(out, s)
							}
						}
					}
				case "const":
					if s, ok := x.(string); ok {
						out = append(out, s)
					}
				}
				walk(x)
			}
		case []any:
			for _, x := range v {
				walk(x)
			}
		}
	}
	walk(v)
	slices.Sort(out)
	return slices.Compact(out)
}
