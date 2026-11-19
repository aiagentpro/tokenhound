package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

const repoRoot = "../.."

// repoCard is the committed share card: unit tests never run the demo scan (make
// launch-check does).
func repoCard(string) ([]byte, string, string) { return committedCard(repoRoot) }

func call(t *testing.T, root string, args ...string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(append([]string{"-root", root}, args...), &out, &errb, repoCard)
	return code, out.String() + errb.String()
}

// copyLaunch copies docs/launch and results.json into a temporary root.
func copyLaunch(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join(repoRoot, launchDir)
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(repoRoot, p)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		dst := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(repoRoot, resultsFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "docs", "benchmark"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, resultsFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func edit(t *testing.T, root, file, old, new string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(file))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("%q not in %s", old, file)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRepositoryLaunchFilesAreClean(t *testing.T) {
	if code, out := call(t, repoRoot, "-check"); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

func TestRenderTwiceChangesNothing(t *testing.T) {
	root := copyLaunch(t)
	// Drop a rendered file and the card: the first render writes them back.
	if err := os.Remove(filepath.Join(root, postsDir, "show-hn.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, cardFile)); err != nil {
		t.Fatal(err)
	}
	if code, out := call(t, root); code != 0 || !strings.Contains(out, "posts/show-hn.md") || !strings.Contains(out, cardFile) {
		t.Fatalf("first render: exit %d: %s", code, out)
	}
	if code, out := call(t, root); code != 0 || !strings.Contains(out, "up to date") {
		t.Fatalf("second render: exit %d: %s", code, out)
	}
	if code, out := call(t, root, "-check"); code != 0 {
		t.Fatalf("check: exit %d: %s", code, out)
	}
}

// renderCheck renders root and returns the -check result.
func renderCheck(t *testing.T, root string) (int, string) {
	t.Helper()
	if code, out := call(t, root); code != 0 {
		t.Fatalf("render: exit %d: %s", code, out)
	}
	return call(t, root, "-check")
}

func TestHandTypedNumberFails(t *testing.T) {
	cases := map[string]struct{ file, old, new, want string }{
		"draft": {templateDir + "/posts/linkedin.md.tmpl", "That is the result", "We found 42 live keys in a week. That is the result",
			templateDir + `/posts/linkedin.md.tmpl:7: number "42"`},
		"percent in the write-up": {templateDir + "/benchmark-writeup.md.tmpl", "## What was measured", "Recall was 99.5% last time.\n\n## What was measured",
			`number "99.5%"`},
		"dollars": {templateDir + "/video-script.md.tmpl", "End card:", "It costs $500 a day. End card:", `number "500"`},
		"hand-written file": {launchDir + "/README.md", "Drafts for the TokenHound launch.", "Drafts for the 3 launch channels.",
			launchDir + `/README.md:3: number "3"`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := copyLaunch(t)
			edit(t, root, tc.file, tc.old, tc.new)
			code, out := renderCheck(t, root)
			if code != 1 || !strings.Contains(out, tc.want) || !strings.Contains(out, "is not produced by a placeholder") {
				t.Fatalf("exit %d, want 1 with %q:\n%s", code, tc.want, out)
			}
		})
	}
}

func TestOverclaimFails(t *testing.T) {
	cases := map[string]struct{ new, want string }{
		"stops every leak":   {"TokenHound stops every agent leak.", "overclaims"},
		"hooks block keys":   {"The hook blocks every key before it runs.", "without the policy's \"live and high-confidence keys\""},
		"prevents all leaks": {"It prevents all leaks from coding agents.", "overclaims"},
		"negation elsewhere": {"Nothing to configure, and the hook stops every leak.", "overclaims"},
		"protects from":      {"It protects you from every API key leak.", "overclaims"},
		"wider verbs":        {"The hook denies keys in commands.", "without the policy's \"live and high-confidence keys\""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := copyLaunch(t)
			edit(t, root, templateDir+"/posts/devto.md.tmpl", "## Where agents leave keys", tc.new+"\n\n## Where agents leave keys")
			code, out := renderCheck(t, root)
			if code != 1 || !strings.Contains(out, postsDir+"/devto.md:") || !strings.Contains(out, tc.want) {
				t.Fatalf("exit %d, want 1 with %q:\n%s", code, tc.want, out)
			}
		})
	}
	// A negated or policy-worded statement passes.
	root := copyLaunch(t)
	edit(t, root, templateDir+"/posts/devto.md.tmpl", "## Where agents leave keys",
		"TokenHound does not stop every leak. The Claude Code hook blocks live and high-confidence keys only.\n\n## Where agents leave keys")
	if code, out := renderCheck(t, root); code != 0 {
		t.Fatalf("negated claim flagged: exit %d:\n%s", code, out)
	}
}

func TestMissingPlaceholderValueExits2AndWritesNothing(t *testing.T) {
	root := copyLaunch(t)
	edit(t, root, templateDir+"/posts/linkedin.md.tmpl", "That is the result", "{{bench.results.nobody.default.overall.recall|pct}} That is the result")
	before, _ := os.ReadFile(filepath.Join(root, postsDir, "linkedin.md"))
	code, out := call(t, root)
	if code != 2 || !strings.Contains(out, templateDir+"/posts/linkedin.md.tmpl:7: placeholder {{bench.results.nobody.default.overall.recall}} has no value in "+resultsFile) {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	after, _ := os.ReadFile(filepath.Join(root, postsDir, "linkedin.md"))
	if !bytes.Equal(before, after) {
		t.Error("a failed render wrote a file")
	}
	for _, tc := range []struct{ ph, want string }{
		{"{{bench.counts.keys|percent}}", "unknown format"},
		{"{{bench.union_recall.value}}", "is not a whole number"},
		{"{{bench.counts}}", "is an object or a list"},
		{"{{other.x}}", "has no value in any source"},
		{"{{bench.counts.keys", "malformed placeholder"},
	} {
		root := copyLaunch(t)
		edit(t, root, templateDir+"/posts/linkedin.md.tmpl", "That is the result", tc.ph+" That is the result")
		if code, out := call(t, root); code != 2 || !strings.Contains(out, tc.want) {
			t.Errorf("%s: exit %d, want 2 with %q:\n%s", tc.ph, code, tc.want, out)
		}
	}
}

func TestDraftRules(t *testing.T) {
	post := templateDir + "/posts/email-tldr-ai.md.tmpl"
	cases := map[string]struct {
		file, old, new, want string
	}{
		"not numbers first": {post, "{{bench.results.tokenhound.default.overall.recall|pct}} recall on {{bench.counts.keys}}", "TokenHound has {{bench.results.tokenhound.default.overall.recall|pct}} recall on {{bench.counts.keys}}",
			"must lead with a number from a placeholder"},
		"no bias statement": {post, "The corpus is generated from TokenHound's own registry patterns, which favours TokenHound's recall.", "",
			"does not state the benchmark's bias"},
		"no card alt": {post, "![{{card.alt}}](../share-card.png)\n\n**Share card alt text:** {{card.alt}}", "", "share card alt text {{card.alt}} is missing"},
		"re:Invent":   {post, "Thanks for reading,", "See you at AWS re:Invent.\n\nThanks for reading,", "names re:Invent"},
		"fixed date":  {post, "Thanks for reading,", "We launch on Dec 1.\n\nThanks for reading,", "a literal date"},
		"em dash":     {post, "Thanks for reading,", "Thanks \u2014 for reading,", "non-ASCII"},
		"title":       {templateDir + "/posts/show-hn.md.tmpl", "in the files your coding agents write", "in agent files", "the title line must be exactly"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := copyLaunch(t)
			edit(t, root, tc.file, tc.old, tc.new)
			code, out := renderCheck(t, root)
			if code != 1 || !strings.Contains(out, tc.want) {
				t.Fatalf("exit %d, want 1 with %q:\n%s", code, tc.want, out)
			}
		})
	}
}

func TestMissingDraftDriftOrphanAndLeakFail(t *testing.T) {
	root := copyLaunch(t)
	if err := os.Remove(filepath.Join(root, templateDir, "posts", "email-changelog.md.tmpl")); err != nil {
		t.Fatal(err)
	}
	code, out := call(t, root, "-check")
	if code != 1 || !strings.Contains(out, "the draft "+postsDir+"/email-changelog.md is missing") ||
		!strings.Contains(out, postsDir+"/email-changelog.md: rendered by make launch-render but its template is gone") {
		t.Fatalf("missing draft: exit %d:\n%s", code, out)
	}

	root = copyLaunch(t)
	edit(t, root, postsDir+"/linkedin.md", "That is the result", "That was the result")
	if code, out := call(t, root, "-check"); code != 1 || !strings.Contains(out, postsDir+"/linkedin.md differs from what") {
		t.Fatalf("drift: exit %d:\n%s", code, out)
	}

	root = copyLaunch(t)
	if err := os.WriteFile(filepath.Join(root, cardFile), []byte("not a png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := call(t, root, "-check"); code != 1 || !strings.Contains(out, cardFile+" differs") {
		t.Fatalf("card drift: exit %d:\n%s", code, out)
	}

	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	key, err := keygen.Key(reg, "openai.project-key", 9)
	if err != nil {
		t.Fatal(err)
	}
	root = copyLaunch(t)
	edit(t, root, templateDir+"/posts/linkedin.md.tmpl", "Try it in one command", "Use `OPENAI_API_KEY="+key+"` to try. Try it in one command")
	code, out = renderCheck(t, root)
	if code != 1 || !strings.Contains(out, "key-shaped string (openai.project-key)") || strings.Contains(out, key) {
		t.Fatalf("leak: exit %d:\n%s", code, out)
	}
}

func TestUnsourcedNumberRules(t *testing.T) {
	allowed := strings.Join([]string{
		"Run date 2026-11-18 and gitleaks v8.30.1 and TruffleHog 3.99.9.",
		"1. a numbered list item",
		"Inline `npx tokenhound --seed 7` code and sha256 and x86 and Apache-2.0 and SHA-256.",
		"A [link](https://example.com/results/2026/x.md) and <https://example.com/42> and https://example.com/7.",
		"<!-- a comment with 99 in it -->",
		"<!-- a comment",
		"spanning 12 lines -->",
		"```",
		"curl -H 'x: 51'",
		"```",
		`<img src="card-2.png" alt="x">`,
	}, "\n")
	if errs := unsourcedNumbers("f.md", allowed); len(errs) != 0 {
		t.Fatalf("excepted numbers flagged: %v", errs)
	}
	for _, s := range []string{"It costs $5.", "Takes 30s.", "Recall 93.15% here.", "Version 1.2 only.", "A 100x30 terminal.", "(77 against 8)"} {
		if errs := unsourcedNumbers("f.md", s); len(errs) == 0 || !strings.HasPrefix(errs[0], "f.md:1: number ") {
			t.Errorf("%q: want a number flagged, got %v", s, errs)
		}
	}
}

func TestFormat(t *testing.T) {
	v := &Values{Bench: map[string]any{}}
	bench, _ := decodeJSON([]byte(`{"r":0.88055,"n":1047,"s":"feecd1927feb6a7346","b":true,"f":false,"l":[{"x":"y"}]}`))
	v.Bench = bench
	for in, want := range map[string]string{
		"{{bench.r|pct}}": "88.06%", "{{bench.n}}": "1,047", "{{bench.n|num}}": "1047", "{{bench.r|num}}": "0.88055",
		"{{bench.s|short}}": "feecd1927feb", "{{bench.l|count}}": "1", "{{bench.s}}": "feecd1927feb6a7346", "{{bench.b}}": "yes", "{{bench.f}}": "no", "{{ bench.l.0.x }}": "y",
	} {
		got, used, errs := v.Expand("t", in)
		if got != want || !used || len(errs) != 0 {
			t.Errorf("%s = %q (%v, %v), want %q", in, got, used, errs, want)
		}
	}
	for _, in := range []string{"{{bench.n|count}}", "{{bench.l.1.x}}", "{{bench.l.x}}", "{{bench}}", "{{bench.s|pct}}", "{{bench.b|int}}"} {
		if _, _, errs := v.Expand("t", in); len(errs) == 0 {
			t.Errorf("%s: want an error", in)
		}
	}
}

func TestCardValuesAndPNGDescription(t *testing.T) {
	cv, ok := cardValues("2 live keys, $29,227.68 a day at risk, grade F")
	if !ok || cv["dollars"] != "$29,227.68" || cv["grade"] != "F" || cv["alt"] != "Demo: 2 live keys, $29,227.68 a day at risk, grade F" {
		t.Fatalf("card values %v %v", cv, ok)
	}
	if _, ok := cardValues("acme/api: 2 live keys"); ok {
		t.Error("a sentence with a repository name was accepted")
	}
	png, alt, msg := committedCard(repoRoot)
	if msg != "" || alt == "" || pngDescription(png) != alt {
		t.Fatalf("committed card: %q %q", alt, msg)
	}
	if pngDescription([]byte("nope")) != "" {
		t.Error("description from a non-PNG")
	}
}

func TestCheckVideo(t *testing.T) {
	good := "length_seconds: 30\nterminal: {cols: 100, rows: 30}\nshots:\n  scan: {start: 0, end: 5}\n  allowlist: {start: 5, end: 15}\n  fix: {start: 15, end: 22}\n  hook: {start: 22, end: 30}\n"
	v, _ := decodeYAML([]byte(good))
	if msg := checkVideo(v); msg != "" {
		t.Fatalf("good video rejected: %s", msg)
	}
	for _, bad := range []string{
		strings.Replace(good, "length_seconds: 30", "length_seconds: 31", 1),
		strings.Replace(good, "fix: {start: 15", "fix: {start: 16", 1),
		strings.Replace(good, "cols: 100", "cols: 0", 1),
		strings.Replace(good, "  hook: {start: 22, end: 30}\n", "", 1),
		"[]",
	} {
		v, _ := decodeYAML([]byte(bad))
		if checkVideo(v) == "" {
			t.Errorf("bad video accepted:\n%s", bad)
		}
	}
}

func TestBadInputExits2(t *testing.T) {
	root := copyLaunch(t)
	if err := os.WriteFile(filepath.Join(root, resultsFile), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := call(t, root); code != 2 || !strings.Contains(out, resultsFile+": not valid JSON") {
		t.Fatalf("bad results: exit %d: %s", code, out)
	}
	var out, errb bytes.Buffer
	failing := func(string) ([]byte, string, string) { return nil, "", "card: the demo scan failed" }
	if code := run([]string{"-root", copyLaunch(t)}, &out, &errb, failing); code != 2 || !strings.Contains(errb.String(), "the demo scan failed") {
		t.Fatalf("card failure: exit %d: %s", code, errb.String())
	}
	if code := run([]string{"stray"}, &out, &errb, repoCard); code != 2 {
		t.Fatalf("stray argument: exit %d", code)
	}
}

func TestCodeSpanClaimsBiasPlacementAndVideoScope(t *testing.T) {
	post := templateDir + "/posts/linkedin.md.tmpl"
	cases := map[string]struct{ file, old, new, want string }{
		"percent in a code span": {post, "That is the result", "Recall `99%` here. That is the result", `number "99%" in code`},
		"dollars in a fence":     {templateDir + "/benchmark-writeup.md.tmpl", "## What was measured", "```\nsaves $500 a day\n```\n\n## What was measured", `number "$500" in code`},
		"multiplier in code":     {post, "That is the result", "It is `3x` faster. That is the result", `number "3x" in code`},
		"bias far from results": {post, "The corpus is generated from TokenHound's own registry patterns, which favours TokenHound's recall.", "",
			"does not state the benchmark's bias in the same paragraph or the next one"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := copyLaunch(t)
			edit(t, root, tc.file, tc.old, tc.new)
			if name == "bias far from results" {
				edit(t, root, tc.file, "Try it in one command", "The corpus is generated from TokenHound's own registry patterns, which favours TokenHound's recall. Try it in one command")
			}
			code, out := renderCheck(t, root)
			if code != 1 || !strings.Contains(out, tc.want) {
				t.Fatalf("exit %d, want 1 with %q:\n%s", code, tc.want, out)
			}
		})
	}
	// The video namespace is only for the video script, and video.yaml holds only
	// recording parameters.
	root := copyLaunch(t)
	edit(t, root, post, "That is the result", "{{video.length_seconds}} That is the result")
	if code, out := call(t, root); code != 2 || !strings.Contains(out, "the video namespace (recording parameters) is only for "+videoTemplate) {
		t.Fatalf("video in a post: exit %d:\n%s", code, out)
	}
	for _, extra := range []string{"keys_found: 9999\n", "terminal:\n  cols: 100\n  rows: 30\n  keys: 9\n"} {
		root := copyLaunch(t)
		path := filepath.Join(root, videoFile)
		data, _ := os.ReadFile(path)
		text := string(data)
		if strings.HasPrefix(extra, "terminal:") {
			text = strings.Replace(text, "terminal:\n  cols: 100\n  rows: 30\n", extra, 1)
		} else {
			text += extra
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if code, out := call(t, root); code != 2 || !strings.Contains(out, "unknown key") {
			t.Fatalf("video.yaml with %q: exit %d:\n%s", extra, code, out)
		}
	}
}

func TestRenderStopsWhenStatedComparisonsNoLongerHold(t *testing.T) {
	// Each case edits one field of the published results.json through its JSON path,
	// so the test keeps working after the benchmark is republished with new numbers.
	for _, tc := range []struct {
		path []string
		val  any
		want string
	}{
		{[]string{"results", "tokenhound", "default", "overall", "fp"}, 1, "TokenHound raises more false alarms than TruffleHog"},
		{[]string{"results", "tokenhound", "default", "overall", "precision"}, 0.9999, "TokenHound's precision is below TruffleHog's"},
		{[]string{"union_recall", "value"}, 1.5, "at or above gitleaks and TruffleHog combined"},
	} {
		root := copyLaunch(t)
		path := filepath.Join(root, resultsFile)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		node := doc
		for _, k := range tc.path[:len(tc.path)-1] {
			next, ok := node[k].(map[string]any)
			if !ok {
				t.Fatalf("%v not in results.json", tc.path)
			}
			node = next
		}
		if _, ok := node[tc.path[len(tc.path)-1]]; !ok {
			t.Fatalf("%v not in results.json", tc.path)
		}
		node[tc.path[len(tc.path)-1]] = tc.val
		out, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, out, 0o644); err != nil {
			t.Fatal(err)
		}
		code, msg := call(t, root)
		if code != 2 || !strings.Contains(msg, tc.want) || !strings.Contains(msg, "rewrite the template") || !strings.Contains(msg, templateDir+"/") {
			t.Fatalf("%v=%v: exit %d:\n%s", tc.path, tc.val, code, msg)
		}
	}
}
