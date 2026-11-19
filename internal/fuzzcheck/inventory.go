package fuzzcheck

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Inventory kinds. KindDecoder and KindParseFormat entries are tied to a registry:
// CheckRegistry fails when a registered name has no entry, so a new decoder or parse
// format cannot ship without a fuzz target.
const (
	// KindDecoder is a decode adapter or an encoding the standard adapter decodes.
	KindDecoder = "decoder"
	// KindParseFormat is a surface parse format (registry.ParseFormats).
	KindParseFormat = "parse-format"
	// KindParser is any other parser or loader of untrusted input.
	KindParser = "parser"
)

// Entry is one parser or decoder and its fuzz target.
type Entry struct {
	Kind string
	// Name is the registered name (decoders, parse formats) or a short label.
	Name string
	// Dir is the package directory holding Target, relative to the repository root.
	Dir string
	// Target is the FuzzXxx function; empty when Pending.
	Target string
	// Pending names the Epic 5 story that ships the parser and must add its target.
	Pending string
}

// Inventory lists every parser and decoder of v1.0 with its fuzz target, and the
// Epic 5 parsers with the story that must add theirs.
var Inventory = []Entry{
	// Decoders: the two decode adapters and the four encodings of the standard one.
	{Kind: KindDecoder, Name: "passthrough", Dir: "internal/decode", Target: "FuzzDecode"},
	{Kind: KindDecoder, Name: "standard", Dir: "internal/decode", Target: "FuzzDecode"},
	{Kind: KindDecoder, Name: "base64", Dir: "internal/decode", Target: "FuzzBase64"},
	{Kind: KindDecoder, Name: "percent", Dir: "internal/decode", Target: "FuzzPercent"},
	{Kind: KindDecoder, Name: "json-escape", Dir: "internal/decode", Target: "FuzzJSONEscape"},
	{Kind: KindDecoder, Name: "env", Dir: "internal/decode", Target: "FuzzEnv"},

	// Surface parse formats.
	{Kind: KindParseFormat, Name: "json", Dir: "internal/source/surface/parse", Target: "FuzzParseJSON"},
	{Kind: KindParseFormat, Name: "jsonc", Dir: "internal/source/surface/parse", Target: "FuzzParseJSONC"},
	{Kind: KindParseFormat, Name: "toml", Dir: "internal/source/surface/parse", Target: "FuzzParseTOML"},
	{Kind: KindParseFormat, Name: "yaml", Dir: "internal/source/surface/parse", Target: "FuzzParseYAML"},
	{Kind: KindParseFormat, Name: "ini", Dir: "internal/source/surface/parse", Target: "FuzzParseINI"},
	{Kind: KindParseFormat, Name: "dotenv", Dir: "internal/source/surface/parse", Target: "FuzzParseDotenv"},
	{Kind: KindParseFormat, Name: "shell-history", Dir: "internal/source/surface/parse", Target: "FuzzParseShellHistory"},
	{Kind: KindParseFormat, Name: "jsonl", Dir: "internal/source/surface/parse", Target: "FuzzParseJSONL"},
	{Kind: KindParseFormat, Name: "ipynb", Dir: "internal/source/surface/parse", Target: "FuzzParseIPYNB"},

	// Other parsers and loaders of untrusted input.
	{Kind: KindParser, Name: "notebook reader", Dir: "internal/source/surface/parse", Target: "FuzzReadNotebook"},
	{Kind: KindParser, Name: "git log -p diff", Dir: "internal/gitx", Target: "FuzzParseDiff"},
	{Kind: KindParser, Name: ".tokenhound-ignore grammar", Dir: "internal/config", Target: "FuzzIgnore"},
	{Kind: KindParser, Name: "ignore glob", Dir: "internal/ignore", Target: "FuzzGlob"},
	{Kind: KindParser, Name: "inline tokenhound:allow", Dir: "internal/detect", Target: "FuzzInlineAllow"},
	{Kind: KindParser, Name: "baseline loader", Dir: "internal/config", Target: "FuzzParseBaseline"},
	{Kind: KindParser, Name: "config loader", Dir: "internal/config", Target: "FuzzParse"},
	{Kind: KindParser, Name: "registry loader", Dir: "internal/registry", Target: "FuzzLoad"},
	{Kind: KindParser, Name: "Claude Code hook stdin (PreToolUse)", Dir: "internal/hook", Target: "FuzzClaudeCodeHook"},
	{Kind: KindParser, Name: "Claude Code hook stdin (SessionEnd)", Dir: "internal/hook", Target: "FuzzSessionEnd"},
	{Kind: KindParser, Name: "Claude Code settings file", Dir: "internal/agenthook", Target: "FuzzSettings"},
	{Kind: KindParser, Name: "MCP request decoding", Dir: "internal/mcpserver", Target: "FuzzServe"},

	// Epic 5 parsers: each story adds its own targets and fills these entries in.
	{Kind: KindParser, Name: "archive expansion (zip, tar, gz, nested, archive-in-base64)", Pending: "Story 5.5"},
	{Kind: KindParser, Name: "image layer reader", Pending: "Story 5.6"},
	{Kind: KindParser, Name: "gitleaks importer", Pending: "Story 5.9"},
	{Kind: KindParser, Name: "TruffleHog importer", Pending: "Story 5.9"},
	{Kind: KindParser, Name: "custom detector loader", Pending: "Story 5.2"},
	{Kind: KindParser, Name: "Codex hook adapter stdin", Pending: "Story 5.1"},
	{Kind: KindParser, Name: "Cursor hook adapter stdin", Pending: "Story 5.1"},
}

// pendingRE is the shape of a Pending story.
var pendingRE = regexp.MustCompile(`^Story 5\.[0-9]+$`)

// HasTarget reports whether target is declared as func target(...) in a _test.go
// file of the package directory dir (relative to root).
type HasTarget func(dir, target string) bool

// Problems returns what is wrong with the inventory for one registry: each name in
// registered with no entry of kind, each entry of kind not registered, and each entry
// of kind whose target is missing. inv is normally Inventory.
func Problems(inv []Entry, kind string, registered []string, has HasTarget) []string {
	var out []string
	listed := map[string]bool{}
	for _, e := range inv {
		if e.Kind != kind {
			continue
		}
		listed[e.Name] = true
		if !slices.Contains(registered, e.Name) {
			out = append(out, kind+" "+e.Name+": listed in the fuzz inventory but not registered")
		}
	}
	for _, name := range registered {
		if !listed[name] {
			out = append(out, kind+" "+name+": registered without a fuzz target; add a FuzzXxx target and an inventory entry")
		}
	}
	return append(out, EntryProblems(inv, kind, has)...)
}

// EntryProblems checks the entries of kind (every kind when kind is empty): a
// non-pending entry names a directory and a FuzzXxx target that exists; a pending
// entry names an Epic 5 story and no target.
func EntryProblems(inv []Entry, kind string, has HasTarget) []string {
	var out []string
	for _, e := range inv {
		if kind != "" && e.Kind != kind {
			continue
		}
		label := e.Kind + " " + e.Name
		switch {
		case e.Pending != "":
			if !pendingRE.MatchString(e.Pending) || e.Target != "" || e.Dir != "" {
				out = append(out, label+": a pending entry names an Epic 5 story and no target")
			}
		case e.Dir == "" || !strings.HasPrefix(e.Target, "Fuzz"):
			out = append(out, label+": no fuzz target")
		case !has(e.Dir, e.Target):
			out = append(out, label+": fuzz target "+e.Target+" not found in "+e.Dir)
		}
	}
	return out
}

// Pending returns the pending entries.
func Pending(inv []Entry) []Entry {
	var out []Entry
	for _, e := range inv {
		if e.Pending != "" {
			out = append(out, e)
		}
	}
	return out
}

// CheckRegistry fails t for every problem Problems finds in Inventory for the
// registered names of kind, looking targets up in the repository's test files.
func CheckRegistry(t testing.TB, kind string, registered []string) {
	t.Helper()
	root := RepoRoot(t)
	for _, p := range Problems(Inventory, kind, registered, SourceTargets(root)) {
		t.Error(p)
	}
}

// SourceTargets returns a HasTarget that reads the _test.go files under root.
func SourceTargets(root string) HasTarget {
	return func(dir, target string) bool {
		names, err := Targets(filepath.Join(root, filepath.FromSlash(dir)))
		return err == nil && slices.Contains(names, target)
	}
}

// fuzzFuncRE matches a fuzz target declaration.
var fuzzFuncRE = regexp.MustCompile(`^func (Fuzz[A-Za-z0-9_]*)\(`)

// Targets returns the fuzz targets declared in the _test.go files of dir.
func Targets(dir string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range files {
		if err := scanTargets(f, &out); err != nil {
			return nil, err
		}
	}
	slices.Sort(out)
	return out, nil
}

func scanTargets(file string, out *[]string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if m := fuzzFuncRE.FindStringSubmatch(sc.Text()); m != nil {
			*out = append(*out, m[1])
		}
	}
	return sc.Err()
}

// errNoRoot is returned when no go.mod is found above the working directory.
var errNoRoot = errors.New("fuzzcheck: repository root not found")

// RepoRoot returns the module root (the directory holding go.mod) above the test's
// working directory.
func RepoRoot(t testing.TB) string {
	t.Helper()
	dir, err := findRoot()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func findRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errNoRoot
		}
		dir = parent
	}
}
