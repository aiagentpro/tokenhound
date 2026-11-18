package verify

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

const (
	// maxBody bounds how much of a response body is read.
	maxBody = 64 << 10
	// maxEvidenceRunes caps every extracted string.
	maxEvidenceRunes = 128
	// minSecretLen is the shortest key part whose presence drops an extracted value.
	minSecretLen = 4
	// fragmentLen is the length of a run of key characters that also drops a value,
	// so a long fragment of a key never reaches the Report (the AD-3 leak window).
	fragmentLen = 11
)

// extractEvidence reads the declared JSON paths and headers of a live response. Only
// strings are kept (limits are stringified), each capped at 128 characters; a value
// containing any secret part of at least 4 characters is dropped. It returns nil when
// nothing was extracted.
func extractEvidence(ex *registry.Extract, h http.Header, body []byte, secrets []string) *model.VerifyEvidence {
	if ex == nil {
		return nil
	}
	var doc any
	if len(body) > 0 {
		if err := json.Unmarshal(body, &doc); err != nil {
			doc = nil
		}
	}
	read := func(e *registry.Extractor) (any, bool) {
		switch {
		case e == nil:
			return nil, false
		case e.Header != "":
			v := h.Get(e.Header)
			return v, v != ""
		case e.JSONPath != "":
			return walkPath(doc, e.JSONPath)
		}
		return nil, false
	}
	one := func(e *registry.Extractor) string {
		v, ok := read(e)
		s, isStr := v.(string)
		if !ok || !isStr {
			return ""
		}
		return clean(s, secrets)
	}
	ev := &model.VerifyEvidence{
		Tier:    one(ex.Tier),
		Org:     one(ex.Org),
		Project: one(ex.Project),
	}
	if v, ok := read(ex.Scopes); ok {
		ev.Scopes = scopesOf(v, secrets)
	}
	if v, ok := read(ex.Limits); ok {
		ev.Limits = limitsOf(ex.Limits, v, secrets)
	}
	if ev.Tier == "" && ev.Org == "" && ev.Project == "" && len(ev.Scopes) == 0 && len(ev.Limits) == 0 {
		return nil
	}
	return ev
}

// clean drops s when it holds a secret part and otherwise caps it at 128 runes.
func clean(s string, secrets []string) string {
	s = strings.TrimSpace(s)
	for _, sec := range secrets {
		if holdsSecret(s, sec) {
			return ""
		}
	}
	if utf8.RuneCountInString(s) > maxEvidenceRunes {
		s = string([]rune(s)[:maxEvidenceRunes])
	}
	return s
}

// holdsSecret reports whether s contains the part sec (of at least 4 characters) or
// any run of 11 characters of it.
func holdsSecret(s, sec string) bool {
	if len(sec) < minSecretLen {
		return false
	}
	if strings.Contains(s, sec) {
		return true
	}
	for i := 0; i+fragmentLen <= len(sec); i++ {
		if strings.Contains(s, sec[i:i+fragmentLen]) {
			return true
		}
	}
	return false
}

// maxEvidenceItems caps the scopes and limits entries kept per response.
const maxEvidenceItems = 32

// scopesOf turns a string (split on commas and white space) or an array of strings
// into scopes.
func scopesOf(v any, secrets []string) []string {
	var raw []string
	switch t := v.(type) {
	case string:
		raw = strings.FieldsFunc(t, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
	case []any:
		for _, e := range t {
			if s, ok := e.(string); ok {
				raw = append(raw, s)
			}
		}
	}
	var out []string
	for _, s := range raw {
		if len(out) >= maxEvidenceItems {
			break
		}
		if c := clean(s, secrets); c != "" {
			out = append(out, c)
		}
	}
	return out
}

// limitsOf stringifies a scalar (keyed by the header name or the last path segment) or
// an object of scalars (keyed by its own keys).
func limitsOf(e *registry.Extractor, v any, secrets []string) map[string]string {
	out := map[string]string{}
	add := func(k string, v any) {
		s, ok := scalar(v)
		if !ok {
			return
		}
		if k = clean(strings.ToLower(k), secrets); k == "" {
			return
		}
		if len(out) >= maxEvidenceItems {
			return
		}
		if s = clean(s, secrets); s != "" {
			out[k] = s
		}
	}
	if m, ok := v.(map[string]any); ok {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			add(k, m[k])
		}
	} else {
		add(limitKey(e), v)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func limitKey(e *registry.Extractor) string {
	if e.Header != "" {
		return e.Header
	}
	segs := splitPath(e.JSONPath)
	for i := len(segs) - 1; i >= 0; i-- {
		if segs[i].name != "" {
			return segs[i].name
		}
	}
	return "limit"
}

func scalar(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(t), true
	}
	return "", false
}

// pathSeg is one step of a JSON path: an object key, or an array index (name empty).
type pathSeg struct {
	name  string
	index int
}

// splitPath parses a dot path with array indexes: "$.data.items[0].id", "a.b.0". A
// leading "$" is optional.
func splitPath(p string) []pathSeg {
	p = strings.TrimPrefix(p, "$")
	var out []pathSeg
	for _, part := range strings.Split(p, ".") {
		if part == "" {
			continue
		}
		name, rest, _ := strings.Cut(part, "[")
		if name != "" {
			if n, err := strconv.Atoi(name); err == nil && rest == "" {
				out = append(out, pathSeg{index: n})
			} else {
				out = append(out, pathSeg{name: name})
			}
		}
		for rest != "" {
			idx, tail, _ := strings.Cut(rest, "]")
			n, err := strconv.Atoi(idx)
			if err != nil || n < 0 {
				return []pathSeg{{name: "\x00invalid"}}
			}
			out = append(out, pathSeg{index: n})
			rest = strings.TrimPrefix(tail, "[")
		}
	}
	return out
}

// walkPath follows p through doc.
func walkPath(doc any, p string) (any, bool) {
	if doc == nil {
		return nil, false
	}
	cur := doc
	for _, s := range splitPath(p) {
		if s.name != "" {
			m, ok := cur.(map[string]any)
			if !ok {
				return nil, false
			}
			if cur, ok = m[s.name]; !ok {
				return nil, false
			}
			continue
		}
		a, ok := cur.([]any)
		if !ok || s.index >= len(a) {
			return nil, false
		}
		cur = a[s.index]
	}
	return cur, true
}
