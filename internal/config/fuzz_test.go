package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
				if isUser || isProject {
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
				if is.File == "" || is.Field == "" || is.Message == "" {
					t.Fatalf("incomplete issue %+v", is)
				}
			}
		}
	})
}
