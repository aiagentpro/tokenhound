package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/ignore"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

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
	} {
		f.Add([]byte(s))
	}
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
			_, _, err := Resolve(Input{
				Root:          "root",
				Cwd:           string(filepath.Separator) + "cwd",
				LookupEnv:     env{"X": "y"}.lookup,
				UserConfigDir: func() (string, error) { return string(filepath.Separator) + "user", nil },
				ReadFile:      read,
			})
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
			}
		}
	})
}

// FuzzIgnore feeds arbitrary bytes to the ignore file parser in both scopes. It must
// never panic; every issue names the file and a line and has a message; every rule
// passes validation and compiles; and an issue never repeats a rule value of 8 or
// more bytes from the input.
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
				for _, line := range strings.Split(string(data), "\n") {
					_, val, ok := strings.Cut(strings.TrimSpace(line), ":")
					if ok && len(val) >= 8 && strings.Contains(is.Message, val) {
						t.Fatalf("issue %q repeats a value", is.Message)
					}
				}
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
