package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

const repoRoot = "../.."

// copyRepo copies the README and every input of the generator into a temporary
// root, so a test can edit them.
func copyRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range []string{readmeFile, badgesFile, installMatrixFile, policyFile} {
		data, err := os.ReadFile(filepath.Join(repoRoot, f))
		if err != nil {
			t.Fatal(err)
		}
		write(t, dir, f, string(data))
	}
	return dir
}

func write(t *testing.T, root, rel, data string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func edit(t *testing.T, root, rel, old, new string) {
	t.Helper()
	s := read(t, root, rel)
	if !strings.Contains(s, old) {
		t.Fatalf("%s: %q not found", rel, old)
	}
	write(t, root, rel, strings.Replace(s, old, new, 1))
}

func call(root string, args ...string) (int, string) {
	var out, errb bytes.Buffer
	code := run(append([]string{"-root", root}, args...), &out, &errb)
	return code, out.String() + errb.String()
}

// TestRepositoryReadme is the CI check on the real README: no drift, the order,
// the quickstart, the prevention claims, the leak check and the demo media pass.
func TestRepositoryReadme(t *testing.T) {
	if code, out := call(repoRoot, "-check"); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestGenerateTwiceChangesNothingAndCheckCatchesHandEdits(t *testing.T) {
	root := copyRepo(t)
	if code, out := call(root); code != 0 {
		t.Fatalf("first run: exit %d: %s", code, out)
	}
	first := read(t, root, readmeFile)
	if code, out := call(root); code != 0 || !strings.Contains(out, "up to date") {
		t.Fatalf("second run: exit %d: %s", code, out)
	}
	if read(t, root, readmeFile) != first {
		t.Fatal("the second run changed the README")
	}
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	nVerified := len(func() []string { v, _ := splitProviders(reg); return v }())
	verifiedHead := fmt.Sprintf("| Verified live or dead (%d) |", nVerified)
	for name, e := range map[string][2]string{
		"badges":         {`<img alt="CI"`, `<img alt="Build"`},
		"demo":           {"$29,227.68 a day at risk, grade F\n", "$1.00 a day at risk, grade F\n"},
		"surfaces":       {"| Windsurf |", "| Windsurf IDE |"},
		"providers":      {verifiedHead, fmt.Sprintf("| Verified live or dead (%d) |", nVerified+1)},
		"install-matrix": {"| Homebrew |", "| Brew |"},
	} {
		t.Run(name, func(t *testing.T) {
			write(t, root, readmeFile, first)
			edit(t, root, readmeFile, e[0], e[1])
			code, out := call(root, "-check")
			if code != 1 || !strings.Contains(out, "the "+name+" block differs") {
				t.Fatalf("exit %d: %s", code, out)
			}
			if read(t, root, readmeFile) == first {
				t.Fatal("-check wrote the README")
			}
		})
	}
}

func TestBenchmarkBlockIsLeftAlone(t *testing.T) {
	root := copyRepo(t)
	// The published numbers change with every benchmark run, so find the row.
	row := regexp.MustCompile(`\| TokenHound \| [0-9,]+ of [0-9,]+ \([0-9]+%\) \|`).FindString(read(t, root, readmeFile))
	if row == "" {
		t.Fatal("no TokenHound row in the benchmark block")
	}
	edit(t, root, readmeFile, row, "| TokenHound | 11 |")
	if code, out := call(root); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if !strings.Contains(read(t, root, readmeFile), "| TokenHound | 11 |") {
		t.Fatal("readmegen rewrote the benchmark block")
	}
}

func TestPendingBadgeIsHidden(t *testing.T) {
	root := copyRepo(t)
	// Start with both OpenSSF badges pending, whatever the live data says.
	edit(t, root, badgesFile, "project_id: github.com/aiagentpro/tokenhound\n    status: published",
		"project_id: github.com/aiagentpro/tokenhound\n    status: pending")
	if code, out := call(root); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	s := read(t, root, readmeFile)
	if strings.Contains(s, "OpenSSF Best Practices") || strings.Contains(s, `alt="OpenSSF Scorecard"`) {
		t.Fatal("a pending badge is shown")
	}
	edit(t, root, badgesFile, "project_id: null\n    status: pending\n    url: null\n    link: null",
		"project_id: \"12345\"\n    status: passing\n    url: https://www.bestpractices.dev/projects/12345/badge\n    link: https://www.bestpractices.dev/projects/12345")
	if code, out := call(root); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	s = read(t, root, readmeFile)
	want := `<a href="https://www.bestpractices.dev/projects/12345"><img alt="OpenSSF Best Practices" src="https://www.bestpractices.dev/projects/12345/badge"></a>`
	if !strings.Contains(s, want) {
		t.Fatalf("passing badge missing:\n%s", s[:2000])
	}
	if strings.Index(s, want) < strings.Index(s, `alt="CI"`) || strings.Index(s, want) > strings.Index(s, `alt="Licence: Apache-2.0"`) {
		t.Fatal("the Best Practices badge is not between CI and Licence")
	}
}

// The Glama badge is the backlink awesome-mcp-servers checks before it lists a server.
func TestGlamaBadgeEndsTheRow(t *testing.T) {
	root := copyRepo(t)
	if code, out := call(root); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	s := read(t, root, readmeFile)
	want := `<a href="https://glama.ai/mcp/servers/aiagentpro/tokenhound"><img alt="Glama MCP server score" src="https://glama.ai/mcp/servers/aiagentpro/tokenhound/badges/score.svg"></a>`
	i := strings.Index(s, want)
	if i < 0 {
		t.Fatal("Glama badge missing")
	}
	if i < strings.Index(s, `alt="Discussions"`) || i > strings.Index(s, "<!-- badges:end -->") {
		t.Fatal("the Glama badge is not last in the badge row")
	}
}

func TestBadInputWritesNothing(t *testing.T) {
	cases := map[string]struct{ file, old, new, want string }{
		"unknown badge id":     {badgesFile, "id: openssf-scorecard", "id: codecov", `id "codecov" has no place`},
		"passing without url":  {badgesFile, "status: pending\n    url: null", "status: passing\n    url: null", "needs an https url and link"},
		"bad badge status":     {badgesFile, "status: pending\n    url: null", "status: green\n    url: null", `status "green"`},
		"missing v1.0 channel": {installMatrixFile, "  - id: scoop\n", "  - id: scoop-extras\n", `the v1.0 channel "scoop" is missing`},
		"missing binaries":     {installMatrixFile, "  - id: binaries\n", "  - id: downloads\n", `the v1.0 channel "binaries" is missing`},
		"unknown field":        {installMatrixFile, "    scope: v1.0\n", "    scope: v1.0\n    colour: red\n", "not valid YAML"},
		"pipe in command":      {installMatrixFile, "      - npx tokenhound\n", "      - npx tokenhound | cat\n", "holds |"},
		"bad os":               {installMatrixFile, "os: [linux]", "os: [freebsd]", `os "freebsd"`},
		"missing marker":       {readmeFile, "<!-- providers:end -->\n", "", "needs exactly one <!-- providers:start -->"},
		"inline marker":        {readmeFile, "<!-- surfaces:end -->\n", "x <!-- surfaces:end -->\n", "own line"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := copyRepo(t)
			edit(t, root, tc.file, tc.old, tc.new)
			edit(t, root, readmeFile, "| Windsurf |", "| Windsurf IDE |") // a pending change
			before := read(t, root, readmeFile)
			for _, args := range [][]string{nil, {"-check"}} {
				code, out := call(root, args...)
				if code != 2 || !strings.Contains(out, tc.want) {
					t.Fatalf("%v: exit %d, want 2 with %q: %s", args, code, tc.want, out)
				}
			}
			if read(t, root, readmeFile) != before {
				t.Fatal("README changed on bad input")
			}
		})
	}
}

func TestUsage(t *testing.T) {
	if code, _ := call(repoRoot, "stray"); code != 2 {
		t.Errorf("stray argument: exit %d", code)
	}
	if code, out := call(t.TempDir()); code != 2 || !strings.Contains(out, "cannot read README.md") {
		t.Errorf("no README: exit %d %s", code, out)
	}
}

func TestRenderedTablesComeFromTheRegistry(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	prov := renderProviders(reg)
	for _, p := range reg.Providers() {
		if p.Deprecated {
			continue
		}
		if !strings.Contains(prov, p.Name) {
			t.Errorf("provider %s missing from the providers table", p.Name)
		}
	}
	// Each cell lists its providers in registry order, so a new provider needs no
	// edit here (the docs walkthrough adds one and runs every test).
	verified, detected := splitProviders(reg)
	if !strings.Contains(prov, "| "+strings.Join(verified, ", ")+" |") || !strings.Contains(prov, "| "+strings.Join(detected, ", ")+" |") {
		t.Errorf("providers table:\n%s", prov)
	}
	surf := renderSurfaces(reg)
	for _, s := range reg.Surfaces() {
		for _, p := range s.Paths.MacOS {
			if !strings.Contains(surf, "`"+p+"`") {
				t.Errorf("surface %s path %s missing", s.ID, p)
			}
		}
	}
	if !strings.Contains(surf, "macOS paths shown; Linux and Windows: `tokenhound providers --surfaces`") ||
		!strings.Contains(surf, "`~/Library/Application Support/Claude/claude_desktop_config.json`") {
		t.Errorf("surfaces table is not the macOS view with its pointer:\n%s", surf)
	}
	if strings.Count(surf, "| Claude Code |") != 1 {
		t.Errorf("surfaces of one agent are not grouped:\n%s", surf)
	}
}

func TestInstallTableSkipsV1xRows(t *testing.T) {
	got := renderInstall([]Channel{
		{ID: "npm", Name: "npm", Commands: []string{"npx tokenhound"}, OS: []string{"windows", "linux"}, Arch: []string{"arm64"}, Scope: "v1.0"},
		{ID: "nix", Name: "Nix", Commands: []string{"nix run"}, OS: []string{"linux"}, Arch: []string{"amd64"}, Scope: "v1.x"},
		{ID: "two", Name: "Two", Commands: []string{"a", "b"}, Join: "then", OS: []string{"macos"}, Arch: []string{"amd64", "arm64"}, Scope: "v1.0"},
	})
	want := "| Channel | Command | Platforms |\n| --- | --- | --- |\n" +
		"| npm | `npx tokenhound` | Linux and Windows; arm64 |\n" +
		"| Two | `a` then `b` | macOS; amd64 and arm64 |\n"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

// moveSection moves the "## name" section (up to the next "## ") before "## before".
func moveSection(page, name, before string) string {
	i := strings.Index(page, "## "+name+"\n")
	j := i + 3 + strings.Index(page[i+3:], "\n## ") + 1
	sec := page[i:j]
	page = page[:i] + page[j:]
	k := strings.Index(page, "## "+before+"\n")
	return page[:k] + sec + page[k:]
}

func TestReadmeOrder(t *testing.T) {
	page, err := os.ReadFile(filepath.Join(repoRoot, readmeFile))
	if err != nil {
		t.Fatal(err)
	}
	if errs := checkOrder(string(page)); len(errs) != 0 {
		t.Fatalf("repository README: %v", errs)
	}
	cases := map[string]struct {
		page func(string) string
		want string
	}{
		"benchmark before quickstart": {func(s string) string { return moveSection(s, "Benchmark", "Quickstart") }, `section "Benchmark" is out of order`},
		"why-not before quickstart": {func(s string) string { return moveSection(s, "Why not just ask your agent?", "Quickstart") },
			`section "Why not just ask your agent?" is out of order`},
		"what you get after the benchmark": {func(s string) string { return moveSection(s, "What you get", "What it scans") },
			`out of order`},
		"internals section back": {func(s string) string {
			return strings.Replace(s, "## Contributing\n", "## How it works\n\nstages\n\n## Contributing\n", 1)
		},
			`unexpected section "## How it works"`},
		"missing community": {func(s string) string { return strings.Replace(s, "## Community\n", "", 1) }, `section "Community" is missing`},
		"extra section":     {func(s string) string { return strings.Replace(s, "## Licence\n", "## FAQ\n\nx\n\n## Licence\n", 1) }, `unexpected section "## FAQ"`},
		"privacy demoted": {func(s string) string {
			return strings.Replace(s, "## Privacy and safety\n", "### Privacy and safety\n", 1)
		}, `section "Privacy and safety" is missing`},
		"badges after the demo": {func(s string) string {
			s = strings.Replace(s, "<!-- badges:start -->\n", "", 1)
			return strings.Replace(s, "<!-- demo:end -->\n", "<!-- demo:end -->\n<!-- badges:start -->\n", 1)
		}, `out of order`},
		"heading in a code block is ignored": {func(s string) string {
			return strings.Replace(s, "## Licence\n", "```sh\n## Licence\n```\n", 1)
		}, `section "Licence" is missing`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			errs := checkOrder(tc.page(string(page)))
			if !strings.Contains(strings.Join(errs, "\n"), tc.want) {
				t.Fatalf("want %q in %v", tc.want, errs)
			}
		})
	}
}

func TestReadmeCheckReportsOrderAndQuickstart(t *testing.T) {
	root := copyRepo(t)
	edit(t, root, readmeFile, "npx tokenhound fix <finding-id>                 #", "npx tokenhound scan --history                   #")
	code, out := call(root, "-check")
	if code != 1 || !strings.Contains(out, "the Quickstart must have exactly the commands") {
		t.Fatalf("exit %d: %s", code, out)
	}
	root = copyRepo(t)
	write(t, root, readmeFile, moveSection(read(t, root, readmeFile), "Contributing", "Install"))
	code, out = call(root, "-check")
	if code != 1 || !strings.Contains(out, "is out of order") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestPreventionClaims(t *testing.T) {
	readme, _ := os.ReadFile(filepath.Join(repoRoot, readmeFile))
	policy, _ := os.ReadFile(filepath.Join(repoRoot, policyFile))
	if errs := checkClaims(string(readme), string(policy)); len(errs) != 0 {
		t.Fatalf("repository README: %v", errs)
	}
	cases := map[string]struct{ old, new, want string }{
		"unlisted claim": {"It reports; it does not\nprevent.", "It reports; it does not\nprevent. It also blocks keys pasted into a prompt.",
			`states "it also blocks keys pasted into a prompt", which docs/hooks/policy.md does not list`},
		"widened prevention": {"notebook edits and MCP calls", "notebook edits, prompts and MCP calls", "does not list"},
		"dropped limit":      {"- keys pasted into a prompt;\n", "", `leaves out the policy statement "keys pasted into a prompt"`},
		"dropped warn mode":  {"- anything with `hook.mode: warn`, which only warns.\n", "", "leaves out the policy statement \"anything with `hook.mode: warn`, which only warns\""},
		"missing section":    {"#### What it prevents and what it does not", "#### Limits", "is missing"},
		"claim in a fenced block": {"It does not see:\n", "```text\nIt blocks every key in every prompt.\n```\n\nIt does not see:\n",
			`states "it blocks every key in every prompt"`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := string(readme)
			if !strings.Contains(s, tc.old) {
				t.Fatalf("%q not in README", tc.old)
			}
			errs := checkClaims(strings.Replace(s, tc.old, tc.new, 1), string(policy))
			if !strings.Contains(strings.Join(errs, "\n"), tc.want) {
				t.Fatalf("want %q in %v", tc.want, errs)
			}
		})
	}
	// A claim the policy adds is then allowed.
	s := strings.Replace(string(readme), "prevent. Full policy", "prevent. It blocks keys pasted into a prompt. Full policy", 1)
	p := strings.Replace(string(policy), "It reports; it does not\nprevent.", "It reports; it does not\nprevent. It blocks keys pasted into a prompt.", 1)
	if p == string(policy) {
		t.Fatal("policy fixture text not found")
	}
	if errs := checkClaims(s, p); len(errs) != 0 {
		t.Fatalf("claim listed by the policy rejected: %v", errs)
	}
}

func testKey(t *testing.T, id string) string {
	t.Helper()
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	k, err := keygen.Key(reg, id, 7)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestLeakCheck(t *testing.T) {
	key := testKey(t, "openai.project-key")
	redacted := "sk-pro...TEST (56)"
	if errs := leakCheck(map[string][]byte{"README.md": []byte("x " + redacted + "\n")}); len(errs) != 0 {
		t.Fatalf("redacted form flagged: %v", errs)
	}
	errs := leakCheck(map[string][]byte{
		"README.md":           []byte("line one\nexport OPENAI_API_KEY=" + key + "\n"),
		"docs/media/demo.txt": []byte("a\nb\n" + key + " tokenhound:allow\n"),
	})
	joined := strings.Join(errs, "\n")
	for _, want := range []string{"README.md:2: key-shaped string (openai.project-key)", "docs/media/demo.txt:3: key-shaped string (openai.project-key)"} {
		if !strings.Contains(joined, want) {
			t.Errorf("want %q in %q", want, joined)
		}
	}
	for i := 0; i+8 <= len(key); i++ {
		if strings.Contains(joined, key[i:i+8]) {
			t.Fatal("a leak message holds key material")
		}
	}
	// End to end: -check fails on a key in the README and in the tape output log.
	root := copyRepo(t)
	edit(t, root, readmeFile, "## Licence\n", "## Licence\n\n`"+key+"`\n")
	if code, out := call(root, "-check"); code != 1 || !strings.Contains(out, "key-shaped string") || strings.Contains(out, key) {
		t.Fatalf("README key: exit %d: %s", code, out)
	}
	root = copyRepo(t)
	write(t, root, demoLog, "> npx tokenhound\n"+key+"\n")
	if code, out := call(root, "-check"); code != 1 || !strings.Contains(out, "docs/media/demo.txt:2: key-shaped string") {
		t.Fatalf("tape log key: exit %d: %s", code, out)
	}
}

// writeGIF writes a tiny GIF of frames frames, each delay hundredths of a second.
func writeGIF(t *testing.T, root string, frames, delay int) {
	t.Helper()
	g := &gif.GIF{}
	pal := color.Palette{color.Black, color.White}
	for i := 0; i < frames; i++ {
		g.Image = append(g.Image, image.NewPaletted(image.Rect(0, 0, 4, 4), pal))
		g.Delay = append(g.Delay, delay)
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil {
		t.Fatal(err)
	}
	write(t, root, demoGIF, b.String())
}

const tapeLog = "> npx tokenhound\n----\n\n  1 live key, $12 a day at risk, grade C\n\n  LIVE  OpenAI  sk-pro...a1b2 (56)\n----\n\n  2 live keys, $28,800.50 a day at risk, grade F\n"

func TestRecordedDemo(t *testing.T) {
	root := copyRepo(t)
	writeGIF(t, root, 3, 400) // 12 s
	if code, out := call(root); code != 2 || !strings.Contains(out, "docs/media/demo.txt cannot be read") {
		t.Fatalf("GIF without its log: exit %d: %s", code, out)
	}
	write(t, root, demoLog, "no headline here\n")
	if code, out := call(root); code != 2 || !strings.Contains(out, "no headline sentence") {
		t.Fatalf("log without headline: exit %d: %s", code, out)
	}
	write(t, root, demoLog, tapeLog)
	if code, out := call(root); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	s := read(t, root, readmeFile)
	want := `<img alt="TokenHound scanning a sandboxed home with npx tokenhound, ending on: 2 live keys, $28,800.50 a day at risk, grade F" src="docs/media/demo.gif"`
	if !strings.Contains(s, want) || strings.Contains(s, "Example output on synthetic test keys") {
		t.Fatalf("demo block:\n%s", s)
	}
	if code, out := call(root, "-check"); code != 0 {
		t.Fatalf("check: exit %d: %s", code, out)
	}
	writeGIF(t, root, 4, 400) // 16 s
	if code, out := call(root, "-check"); code != 1 || !strings.Contains(out, "lasts 16s; it must last at most 15s") {
		t.Fatalf("long GIF: exit %d: %s", code, out)
	}
	write(t, root, demoGIF, strings.Repeat("x", maxGIFBytes))
	if code, out := call(root, "-check"); code != 1 || !strings.Contains(out, "it must be under 5 MB") || !strings.Contains(out, "not a readable GIF") {
		t.Fatalf("big GIF: exit %d: %s", code, out)
	}
}

func TestHeadline(t *testing.T) {
	for in, want := range map[string]string{
		"1 live key, $12 a day at risk, grade C":                "1 live key, $12 a day at risk, grade C",
		"x 1,204 live keys, $3,100.50 a day at risk, grade F y": "1,204 live keys, $3,100.50 a day at risk, grade F",
	} {
		if got, msg := lastHeadline([]byte(in)); got != want || msg != "" {
			t.Errorf("%q: got %q %q", in, got, msg)
		}
	}
	if _, msg := lastHeadline([]byte("No live keys. 2 dead keys still in history, grade B.")); msg == "" {
		t.Error("a headline without live keys was accepted")
	}
}

func TestHookClaimsOutsideTheSection(t *testing.T) {
	readme, err := os.ReadFile(filepath.Join(repoRoot, readmeFile))
	if err != nil {
		t.Fatal(err)
	}
	if errs := checkHookClaims(string(readme)); len(errs) != 0 {
		t.Fatalf("repository README: %v", errs)
	}
	cases := map[string]struct{ old, new, want string }{
		"intro overclaim": {"the Claude Code hook blocks live and high-confidence keys\n  before Claude Code", "the Claude Code hook blocks every key\n  before Claude Code",
			`"- Prevent new leaks: the Claude Code hook blocks every key`},
		"table overclaim": {"| The Claude Code hook blocks live and high-confidence keys before", "| The Claude Code hook blocks keys before", `"The Claude Code hook blocks keys before`},
		"fenced comment":  {"# Claude Code: PreToolUse hook plus", "# Claude Code: blocks all keys plus", "# Claude Code: blocks all keys plus"},
		"new paragraph": {"## Community\n", "## Community\n\nTokenHound prevents every agent leak.\n\n",
			`"TokenHound prevents every agent leak."`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := string(readme)
			if !strings.Contains(s, tc.old) {
				t.Fatalf("%q not in README", tc.old)
			}
			errs := strings.Join(checkHookClaims(strings.Replace(s, tc.old, tc.new, 1)), "\n")
			if !strings.Contains(errs, tc.want) || !strings.Contains(errs, "without the policy's") {
				t.Fatalf("want %q in %q", tc.want, errs)
			}
		})
	}
	// The policy wording given to git hooks or the Action is an overclaim: they fail
	// on fail_on, live keys by default (hands-on test, Story 4.24).
	for _, over := range [][2]string{
		{"before Claude Code writes or runs them. High-confidence", "before Claude Code writes or runs them or git commits them. High-confidence"},
		{"written or run; git hooks and the GitHub Action fail", "written, run or committed; git hooks and the GitHub Action fail"},
	} {
		s := string(readme)
		if !strings.Contains(s, over[0]) {
			t.Fatalf("%q not in README", over[0])
		}
		if errs := strings.Join(checkHookClaims(strings.Replace(s, over[0], over[1], 1)), "\n"); !strings.Contains(errs, "gives git hooks or the GitHub Action") {
			t.Errorf("git overclaim %q not flagged: %q", over[1], errs)
		}
	}
	// A negated statement claims nothing.
	s := strings.Replace(string(readme), "## Community\n", "## Community\n\nThe scan does not prevent leaks.\n\n", 1)
	if errs := checkHookClaims(s); len(errs) != 0 {
		t.Fatalf("negated sentence flagged: %v", errs)
	}
	// A numbered list item is its own unit (tools/mdcheck), so the claim is reported
	// on the item's own line, not the line of the paragraph above it.
	s = strings.Replace(string(readme), "## Community\n", "## Community\n\nSteps:\n1. Install it.\n2. It blocks every key.\n\n", 1)
	line := strings.Count(s[:strings.Index(s, "2. It blocks every key.")], "\n") + 1
	if errs := strings.Join(checkHookClaims(s), "\n"); !strings.Contains(errs, fmt.Sprintf("README.md:%d: %q", line, "It blocks every key.")) {
		t.Fatalf("numbered item: want line %d in %q", line, errs)
	}
	// -check reports it.
	root := copyRepo(t)
	edit(t, root, readmeFile, "| Blocks live and high-confidence keys in agent", "| Blocks keys in agent")
	if code, out := call(root, "-check"); code != 1 || !strings.Contains(out, "claims blocking or prevention") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestGIFShortDelaysCountAsTenth(t *testing.T) {
	root := copyRepo(t)
	write(t, root, demoLog, tapeLog)
	writeGIF(t, root, 160, 1) // 160 frames at "1/100 s" play as 16 s
	if errs := strings.Join(checkGIF(root), "\n"); !strings.Contains(errs, "lasts 16s") {
		t.Fatalf("got %q", errs)
	}
	writeGIF(t, root, 140, 0) // 14 s
	if errs := checkGIF(root); len(errs) != 0 {
		t.Fatalf("got %v", errs)
	}
}

// TestDemoTape lints docs/media/demo.tape: it writes exactly the GIF and log the
// generator reads, holds no key and no DEMO_ variable, and every Wait marker is
// something the typed text does not contain (so it cannot match the echo).
func TestDemoTape(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRoot, "docs", "media", "demo.tape"))
	if err != nil {
		t.Fatal(err)
	}
	tape := string(data)
	var outputs, typed, waits []string
	for _, l := range strings.Split(tape, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(l, "Output "):
			outputs = append(outputs, strings.TrimSpace(strings.TrimPrefix(l, "Output ")))
		case strings.HasPrefix(l, "Type "):
			typed = append(typed, strings.TrimPrefix(l, "Type "))
		case strings.HasPrefix(l, "Wait"):
			i, j := strings.Index(l, "/"), strings.LastIndex(l, "/")
			if i < 0 || j <= i {
				t.Fatalf("Wait without a /regex/: %q", l)
			}
			waits = append(waits, l[i+1:j])
		}
	}
	if strings.Join(outputs, ",") != demoGIF+","+demoLog {
		t.Errorf("Output lines %v, want %s and %s", outputs, demoGIF, demoLog)
	}
	// TH_DEMO_DIR (the sandbox path) is fine; DEMO_OPENAI_KEY and friends are not.
	if regexp.MustCompile(`(^|[^A-Za-z_])DEMO_`).MatchString(tape) {
		t.Error("the tape names a DEMO_ key variable")
	}
	if errs := leakCheck(map[string][]byte{"docs/media/demo.tape": data}); len(errs) != 0 {
		t.Errorf("key-shaped text in the tape: %v", errs)
	}
	if len(waits) < 2 {
		t.Fatalf("want a warm-up and a headline Wait, got %v", waits)
	}
	for _, w := range waits {
		re, err := regexp.Compile(w)
		if err != nil {
			t.Fatalf("Wait /%s/ is not a regexp", w)
		}
		for _, ty := range typed {
			if re.MatchString(ty) {
				t.Errorf("Wait /%s/ matches the typed text %s", w, ty)
			}
		}
	}
	if !strings.Contains(strings.Join(waits, " "), "a day at risk, grade") {
		t.Error("the tape does not wait for the headline frame")
	}
}

// TestInstallTableMode: -install-table prints exactly the README install-matrix block
// (for the release notes) and writes nothing; an invalid matrix prints nothing.
func TestInstallTableMode(t *testing.T) {
	root := copyRepo(t)
	before := read(t, root, readmeFile)
	// The README pins the Action to the current release; the table for that version
	// must equal the README block.
	m := regexp.MustCompile(`github-action@v([0-9]+\.[0-9]+\.[0-9]+)`).FindStringSubmatch(before)
	if m == nil {
		t.Fatal("README has no pinned Action version")
	}
	code, out := call(root, "-install-table", "-version", m[1])
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	start, end, msg := block([]byte(before), "install-matrix")
	if msg != "" {
		t.Fatal(msg)
	}
	if want := before[start:end]; strings.TrimSpace(out) != strings.TrimSpace(want) {
		t.Errorf("-install-table differs from the README block\ngot\n%s\nwant\n%s", out, want)
	}
	if read(t, root, readmeFile) != before {
		t.Error("-install-table changed the README")
	}
	if code, out := call(root, "-install-table", "-version", "1.0.0", "-check"); code != 2 || !strings.Contains(out, "separate modes") {
		t.Errorf("with -check: exit %d %s", code, out)
	}
	edit(t, root, installMatrixFile, "id: docker", "id: Docker!")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-root", root, "-install-table", "-version", "1.0.0"}, &stdout, &stderr); code != 2 || stdout.Len() != 0 {
		t.Errorf("invalid matrix: exit %d stdout %q", code, stdout.String())
	}
}

// TestInstallTablePinsTheReleaseVersion: the release notes of a fix release pin the
// Action (and any other version-pinned command) to that release, never to the version
// the matrix names; unpinned commands are unchanged and the README keeps the matrix.
func TestInstallTablePinsTheReleaseVersion(t *testing.T) {
	root := copyRepo(t)
	code, out := call(root, "-install-table", "-version", "1.0.1")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if !strings.Contains(out, "`uses: aiagentpro/tokenhound/dist/github-action@v1.0.1`") || strings.Contains(out, "@v1.0.0") {
		t.Errorf("1.0.1 notes do not pin the Action to @v1.0.1:\n%s", out)
	}
	if !strings.Contains(out, "@latest`") || !strings.Contains(out, "`npx tokenhound`") {
		t.Errorf("unpinned commands changed:\n%s", out)
	}
	if code, _ := call(root, "-check"); code != 0 {
		t.Error("the README check fails after -install-table")
	}
	for _, args := range [][]string{{"-install-table"}, {"-install-table", "-version", "v1.0.1"}, {"-version", "1.0.1"}} {
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"-root", root}, args...), &stdout, &stderr); code != 2 || stdout.Len() != 0 {
			t.Errorf("%v: exit %d stdout %q", args, code, stdout.String())
		}
	}
}

// TestProviderCountsMatchTheRegistry: a hand-written "N providers that support it"
// must equal the registry's verified count.
func TestProviderCountsMatchTheRegistry(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	verified, _ := splitProviders(reg)
	readme := read(t, repoRoot, readmeFile)
	if n := len(verifiedCountRE.FindAllString(readme, -1)); n == 0 {
		t.Fatal("README has no verified provider count to check")
	}
	if errs := checkProviderCounts(readme, len(verified)); len(errs) != 0 {
		t.Fatalf("repository README: %v", errs)
	}
	root := copyRepo(t)
	edit(t, root, readmeFile, fmt.Sprintf("%d providers that support it", len(verified)), "99 providers that support it")
	if code, out := call(root, "-check"); code != 1 || !strings.Contains(out, "says 99 providers support the live or dead check") {
		t.Fatalf("exit %d: %s", code, out)
	}
	// make readme-gen rewrites a stale count, so adding a provider needs no hand edit.
	if code, out := call(root); code != 0 || !strings.Contains(out, "provider count") {
		t.Fatalf("generate: exit %d: %s", code, out)
	}
	if got := read(t, root, readmeFile); strings.Contains(got, "99 providers") || !strings.Contains(got, fmt.Sprintf("%d providers that support it", len(verified))) {
		t.Fatal("readme-gen did not rewrite the provider count")
	}
	if code, out := call(root, "-check"); code != 0 {
		t.Fatalf("check after generate: exit %d: %s", code, out)
	}
}
