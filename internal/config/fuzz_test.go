package config

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/docs/schema"
	"github.com/aiagentpro/tokenhound/internal/fuzzcheck"
	"github.com/aiagentpro/tokenhound/internal/ignore"
	"github.com/aiagentpro/tokenhound/internal/yamlschema"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// numberRE matches the version number an unsupported-version issue names on purpose.
var numberRE = regexp.MustCompile(`[0-9]+`)

// quotedRE matches the quoted path an unreadable-file issue names (a location).
var quotedRE = regexp.MustCompile(`"[^"]*"`)

// ignoreVocab is the fixed text of ignore file issues: rule kinds and messages. Only
// strings of fuzzcheck.MinLeak bytes or more count as vocabulary.
var ignoreVocab = []string{
	IgnoreFile, "detector", "unknown rule kind (want path:, id:, detector: or loc:)",
	"loc: want <path>:<line>", ignore.MsgEmpty, ignore.MsgBadID, ignore.MsgBadDetector, ignore.MsgBadLine,
	ignore.MsgAbsolute, ignore.MsgParent, ignore.MsgBadGlob, ignore.MsgBadKind, ignore.MsgBadScope,
	ignore.MsgBadMachine, ignore.MsgBackslash, ignore.MsgBadSegment, "invalid rule",
}

// checkIssueText fails t when an issue message repeats input outside vocab (AD-3).
// File and Field name a location and a key, which may come from the file by design;
// the message never repeats a value. Two parts of a message are locations or numbers
// named on purpose and are not checked: the quoted path of a file that cannot be read
// and the integer an unsupported-version issue names.
func checkIssueText(t *testing.T, data []byte, is yamlschema.Issue, vocab []string) {
	t.Helper()
	fixed := vocab
	msg := is.Message
	if strings.HasPrefix(msg, "unsupported ") && strings.Contains(msg, " version") {
		// The version is a parsed integer of at most 20 digits, never file text, so
		// numbers are taken out of the message whole. Listing them as fixed strings is
		// not enough: a number under fuzzcheck.MinLeak bytes is not cut, and with the
		// space before it ("version 1000000") it matched the input `": 1000000}`.
		msg = numberRE.ReplaceAllString(msg, "#")
	}
	if strings.HasSuffix(is.Message, " cannot be read") {
		fixed = append(quotedRE.FindAllString(is.Message, -1), fixed...)
	}
	fuzzcheck.NoInput(t, data, "issue message", msg, fixed...)
}

// FuzzParse feeds arbitrary bytes to the config loader as the project file (and as
// the user file). It must never panic, and a failure must be an *Error whose issues
// are complete.
func FuzzParse(f *testing.F) {
	if data, err := os.ReadFile(filepath.Join("testdata", "prd-example.yaml")); err == nil {
		f.Add(data)
	}
	for _, s := range []string{
		"", "version: 2\n", "fail_on: {status: [live, nope]}\n", "verify: false\n",
		"verify: {enabled: true, max_concurrency: 0, timeout: 1x}\n", "a: &a [x]\nb: *a\n",
		"limits: {max_file_bytes: 18446744073709551615}\n", "network: {no_proxy: \"${X}\"}\n---\nx: 1\n",
		"timeout: 99999999999h\n", "baseline: ../../x\n", "- 1\n",
		"network: { https_proxy: ${A}, no_proxy: x${B__}y }\n", "ignore_file: $__THENV_X__\n", "verify: {timeout: 0s}\n",
		"verify: {timeout: sk1x2y3onz4w5v6}\n",
	} {
		f.Add([]byte(s))
	}
	// Warnings and issues may name files and config keys, never values.
	// The ignore and baseline files the config names are read too, so their issues
	// carry the ignore vocabulary.
	vocab := append(fuzzcheck.SchemaVocab(schema.ConfigV1), ProjectFile, UserFile)
	vocab = append(vocab, ignoreVocab...)
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, user := range []bool{false, true} {
			read := func(name string) ([]byte, error) {
				isUser := strings.HasSuffix(filepath.ToSlash(name), "/"+UserFile)
				isProject := filepath.Base(name) == ProjectFile
				if (user && isUser) || (!user && isProject) {
					return data, nil
				}
				if isUser || isProject || filepath.Base(name) == IgnoreFile || filepath.Base(name) == "ignore" {
					return nil, os.ErrNotExist
				}
				return []byte("PEM"), nil
			}
			_, warns, err := Resolve(Input{
				Root:          "root",
				Cwd:           string(filepath.Separator) + "cwd",
				LookupEnv:     env{"X": "y"}.lookup,
				UserConfigDir: func() (string, error) { return string(filepath.Separator) + "user", nil },
				ReadFile:      read,
			})
			fuzzcheck.Warnings(t, data, warns, vocab...)
			if err == nil {
				continue
			}
			var ce *Error
			if !errors.As(err, &ce) || len(ce.Issues) == 0 {
				t.Fatalf("error is not a non-empty *Error: %T", err)
			}
			for _, is := range ce.Issues {
				// Schema issues name file, field and message; ignore file issues name
				// file, line and message; an unreadable file names only the message.
				if is.Message == "" || (is.Field != "" && is.File == "") || (is.File != "" && is.Field == "" && is.Line < 1) {
					t.Fatalf("incomplete issue %+v", is)
				}
				checkIssueText(t, data, is, vocab)
			}
		}
	})
}

// FuzzIgnore feeds arbitrary bytes to the ignore file parser in both scopes. It must
// never panic; every issue names the file and a line and has a message; every rule
// passes validation and compiles; and an issue message never repeats 8 or more bytes
// of the input (AD-3).
func FuzzIgnore(f *testing.F) {
	for _, s := range []string{
		"", "# c\n\npath:config/**\n", "id:th_0123456789abcdef\r\n", "\xEF\xBB\xBFdetector:openai\n",
		"loc:src/app.py:12\n", "loc:a:b:3\n", "foo:bar\n", "id:th_xyz\n", "loc:a.go:x\n", "path:../x\n",
		"path:/abs\n", "path:a/[\n", "path:a/\n", "path:.\n", "path:~/x\n", "loc::1\n", "path:**/**/a\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, scope := range []model.IgnoreScope{model.IgnoreScopeProject, model.IgnoreScopeMachine} {
			rules, iss := ParseIgnore(data, IgnoreFile, scope, "sub/", IgnoreFile)
			for _, is := range iss {
				if is.File != IgnoreFile || is.Line < 1 || is.Message == "" {
					t.Fatalf("incomplete issue %+v", is)
				}
				fuzzcheck.NoInput(t, data, "ignore issue message", is.Message, ignoreVocab...)
			}
			for _, r := range rules {
				if r.Scope != scope || r.SourceLine < 1 {
					t.Fatalf("rule %+v", r)
				}
				if err := ignore.Check(r); err != nil {
					t.Fatalf("parsed rule fails Check: %+v: %v", r, err)
				}
				if r.Kind == model.IgnorePath {
					if _, err := ignore.Compile(r.Pattern); err != nil {
						t.Fatalf("parsed glob does not compile: %+v", r)
					}
				}
			}
		}
	})
}

// FuzzParseBaseline feeds arbitrary bytes to the baseline loader. It must not panic;
// a rejected file gives issues that name the file and a field and never repeat a
// value (AD-3); an accepted one has unique finding ids and a non-nil list.
func FuzzParseBaseline(f *testing.F) {
	for _, s := range []string{
		"", "{}", "[]", "null", `{"schema_version": 1, "findings": []}`,
		`{"schema_version": 1, "findings": [{"id": "th_0123456789abcdef"}, {"id": "th_0123456789abcdef"}]}`,
		`{"schema_version": 99999999999999999999999999, "findings": []}`, `{"schema_version": 2.5}`,
		`{"schema_version": 1, "findings": [{"id": 3, "extra": "x"}], "more": true}`,
		`{"schema_version": 1, "findings": ` + strings.Repeat("[", 200),
	} {
		f.Add([]byte(s))
	}
	const display = "baseline.json"
	vocab := append(fuzzcheck.SchemaVocab(schema.BaselineV1), display)
	f.Fuzz(func(t *testing.T, data []byte) {
		b, iss := ParseBaseline(data, display)
		if len(iss) == 0 {
			if b == nil || b.Findings == nil {
				t.Fatal("accepted baseline without a findings list")
			}
			seen := map[string]bool{}
			for _, bf := range b.Findings {
				if seen[bf.ID] {
					t.Fatal("duplicate id accepted")
				}
				seen[bf.ID] = true
			}
			return
		}
		if b != nil {
			t.Fatal("rejected baseline returned")
		}
		for _, is := range iss {
			if is.Message == "" || is.Field == "" || (is.File != display && is.File != baselineSchemaDisplayFile) {
				t.Fatalf("incomplete issue %+v", is)
			}
			checkIssueText(t, data, is, vocab)
		}
	})
}
