package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/aiagentpro/tokenhound/internal/registry"
)

// Values are everything a placeholder can name, by namespace:
//
//   - bench.<path>: docs/benchmark/results.json (object keys and array indexes,
//     for example bench.results.tokenhound.default.overall.recall);
//   - registry.providers, registry.surfaces, registry.agents: counts from the
//     embedded registry (non-deprecated providers, surfaces, surface names);
//   - card.alt, card.live, card.dollars, card.grade: the share card rendered from
//     the demo fixture scan;
//   - video.<path>: docs/launch/templates/video.yaml (the recording parameters).
type Values struct {
	Bench    any
	Registry map[string]any
	Card     map[string]any
	Video    any
}

// sources names the file each namespace comes from, for messages.
var sources = map[string]string{
	"bench":    resultsFile,
	"registry": "the embedded registry",
	"card":     cardFile,
	"video":    videoFile,
}

// decodeJSON decodes data keeping numbers exact (json.Number).
func decodeJSON(data []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil, false
	}
	return v, true
}

// decodeYAML decodes a YAML document into the same shapes as decodeJSON.
func decodeYAML(data []byte) (any, bool) {
	var v any
	if yaml.Unmarshal(data, &v) != nil {
		return nil, false
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, false
	}
	return decodeJSON(b)
}

// registryValues counts the embedded registry.
func registryValues(reg *registry.Registry) map[string]any {
	providers := 0
	for _, p := range reg.Providers() {
		if !p.Deprecated {
			providers++
		}
	}
	names := map[string]bool{}
	for _, s := range reg.Surfaces() {
		names[s.Name] = true
	}
	return map[string]any{
		"providers": json.Number(strconv.Itoa(providers)),
		"surfaces":  json.Number(strconv.Itoa(len(reg.Surfaces()))),
		"agents":    json.Number(strconv.Itoa(len(names))),
	}
}

// cardAltRE parses the card sentence (report.CardAltText).
var cardAltRE = regexp.MustCompile(`^([0-9][0-9,]*) live keys?, (\$[0-9][0-9,]*\.[0-9]{2}) a day at risk, grade ([A-F?])$`)

// CardAltPrefix starts the card's alt text in the drafts: the card is a demo.
const CardAltPrefix = "Demo: "

// cardValues derives the card namespace from the card sentence (the PNG
// description); card.alt is the sentence with CardAltPrefix.
func cardValues(alt string) (map[string]any, bool) {
	m := cardAltRE.FindStringSubmatch(alt)
	if m == nil {
		return nil, false
	}
	return map[string]any{
		"alt":     CardAltPrefix + alt,
		"live":    json.Number(strings.ReplaceAll(m[1], ",", "")),
		"dollars": m[2],
		"grade":   m[3],
	}, true
}

// lookup resolves a dotted placeholder name.
func (v *Values) lookup(name string) (any, bool) {
	ns, path, _ := strings.Cut(name, ".")
	var cur any
	switch ns {
	case "bench":
		cur = v.Bench
	case "registry":
		cur = v.Registry
	case "card":
		cur = v.Card
	case "video":
		cur = v.Video
	default:
		return nil, false
	}
	if path == "" {
		return nil, false
	}
	for _, seg := range strings.Split(path, ".") {
		switch c := cur.(type) {
		case map[string]any:
			next, ok := c[seg]
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(c) {
				return nil, false
			}
			cur = c[i]
		default:
			return nil, false
		}
	}
	return cur, cur != nil
}

// Formats a placeholder may name. Without one, a whole number is written with
// thousands separators, a string as it is and a boolean as yes or no; a fraction
// needs pct or num.
var formats = []string{"pct", "int", "num", "short", "raw", "count"}

// format renders a value; count gives the length of a list. It returns a message when the value cannot be shown in
// the format.
func format(val any, fm string) (string, string) {
	if l, ok := val.([]any); ok && fm == "count" {
		return thousands(int64(len(l))), ""
	} else if fm == "count" {
		return "", "is not a list; |count needs a list"
	}
	switch x := val.(type) {
	case json.Number:
		switch fm {
		case "pct":
			f, err := x.Float64()
			if err != nil {
				return "", "is not a number"
			}
			return strconv.FormatFloat(math.Round(f*10000)/100, 'f', 2, 64) + "%", ""
		case "num":
			return x.String(), ""
		case "", "int":
			n, err := strconv.ParseInt(x.String(), 10, 64)
			if err != nil {
				return "", "is not a whole number; use |pct or |num"
			}
			return thousands(n), ""
		}
		return "", "is a number; use |pct, |int or |num"
	case string:
		switch fm {
		case "", "raw":
			return x, ""
		case "short":
			if len(x) > 12 {
				return x[:12], ""
			}
			return x, ""
		}
		return "", "is text; use |raw or |short"
	case bool:
		if fm != "" && fm != "raw" {
			return "", "is a boolean; use no format"
		}
		if x {
			return "yes", ""
		}
		return "no", ""
	}
	return "", "is an object or a list, not a value"
}

func thousands(n int64) string {
	if n < 0 {
		return "-" + thousands(-n)
	}
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// placeholderRE matches {{name}} and {{name|format}}.
var placeholderRE = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_.-]+)\s*(?:\|\s*([a-z]+)\s*)?\}\}`)

// Expand replaces every placeholder of a template. It returns the text, whether a
// bench placeholder was used (so the result cites benchmark results), and the
// messages ("file:line: ...") of placeholders without a value.
func (v *Values) Expand(file, tmpl string) (string, bool, []string) {
	var errs []string
	usedBench := false
	lines := strings.Split(tmpl, "\n")
	for i, l := range lines {
		lines[i] = placeholderRE.ReplaceAllStringFunc(l, func(m string) string {
			sub := placeholderRE.FindStringSubmatch(m)
			name, fm := sub[1], sub[2]
			ns, _, _ := strings.Cut(name, ".")
			if ns == "video" && file != videoTemplate {
				errs = append(errs, fmt.Sprintf("%s:%d: placeholder {{%s}}: the video namespace (recording parameters) is only for %s", file, i+1, name, videoTemplate))
				return m
			}
			val, ok := v.lookup(name)
			if !ok {
				src := sources[ns]
				if src == "" {
					src = "any source (namespaces: bench, registry, card, video)"
				}
				errs = append(errs, fmt.Sprintf("%s:%d: placeholder {{%s}} has no value in %s", file, i+1, name, src))
				return m
			}
			if fm != "" && !slices.Contains(formats, fm) {
				errs = append(errs, fmt.Sprintf("%s:%d: placeholder {{%s|%s}}: unknown format (use %s)", file, i+1, name, fm, strings.Join(formats, ", ")))
				return m
			}
			out, msg := format(val, fm)
			if msg != "" {
				errs = append(errs, fmt.Sprintf("%s:%d: placeholder {{%s}} %s", file, i+1, name, msg))
				return m
			}
			if ns == "bench" {
				usedBench = true
			}
			return out
		})
		if rest := placeholderRE.ReplaceAllString(l, ""); strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
			errs = append(errs, fmt.Sprintf("%s:%d: malformed placeholder; write {{namespace.path}} or {{namespace.path|format}}", file, i+1))
		}
	}
	return strings.Join(lines, "\n"), usedBench, errs
}
