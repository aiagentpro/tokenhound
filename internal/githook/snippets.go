package githook

import (
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Manager is a hook manager that owns a repository's git hooks, with the snippet
// that makes it run TokenHound.
type Manager struct {
	// Name is the manager's display name ("Husky", "lefthook", "pre-commit",
	// "core.hooksPath").
	Name string
	// File is where the snippet belongs, relative to the top level (slash path), or
	// a hooks path as configured.
	File string
	// Snippet is the text to add to File, ending in a newline.
	Snippet string
}

// Manager names.
const (
	NameHusky     = "Husky"
	NameLefthook  = "lefthook"
	NamePreCommit = "pre-commit"
	NameHooksPath = "core.hooksPath"
)

// lefthookFiles are the config files lefthook accepts (slash paths from the top
// level), in the order they are looked for.
var lefthookFiles = []string{
	"lefthook.yml", ".lefthook.yml", "lefthook.yaml", ".lefthook.yaml",
	"lefthook.toml", ".lefthook.toml", "lefthook.json", ".lefthook.json",
	".config/lefthook.yml", ".config/lefthook.yaml", ".config/lefthook.toml", ".config/lefthook.json",
}

// lefthookTarget is where the YAML snippet goes for the detected config file f: f
// itself when it is YAML, else lefthook.yml (lefthook reads it next to a TOML or
// JSON config).
func lefthookTarget(f string) string {
	if strings.HasSuffix(f, ".yml") || strings.HasSuffix(f, ".yaml") {
		return f
	}
	return "lefthook.yml"
}

// preCommitConfig is the pre-commit framework's config file.
const preCommitConfig = ".pre-commit-config.yaml"

// HuskySnippet is the line for .husky/<hook>.
func HuskySnippet(t Target) string { return t.Command() + "\n" }

// LefthookSnippet is the lefthook.yml block for t.
func LefthookSnippet(t Target) string {
	s := string(t) + ":\n" +
		"  commands:\n" +
		"    tokenhound:\n" +
		"      run: " + t.Command() + "\n"
	if t == PrePush {
		s += "      use_stdin: true\n"
	}
	return s
}

// PreCommitRepo and PreCommitRev are the repository and the release the pre-commit
// framework snippet pins.
const (
	PreCommitRepo = "https://github.com/aiagentpro/tokenhound"
	PreCommitRev  = "v1.0.0"
)

// PreCommitHookID is the id of t in .pre-commit-hooks.yaml.
func PreCommitHookID(t Target) string {
	if t == PrePush {
		return "tokenhound-pre-push"
	}
	return "tokenhound"
}

// PreCommitSnippet is the .pre-commit-config.yaml block for t.
func PreCommitSnippet(t Target) string {
	return "repos:\n" +
		"  - repo: " + PreCommitRepo + "\n" +
		"    rev: " + PreCommitRev + "\n" +
		"    hooks:\n" +
		"      - id: " + PreCommitHookID(t) + "\n"
}

// HooksPathSnippet is the line for <core.hooksPath>/<hook>.
func HooksPathSnippet(t Target) string { return t.Command() + "\n" }

// Detect returns the manager that owns the hooks of the work tree at top, given the
// effective core.hooksPath (empty when unset), or nil when none does. The first
// match wins: Husky (a .husky directory, or a hooks path that is or sits under
// .husky), lefthook, the pre-commit framework, then any other hooks path.
func Detect(top, hooksPath string, t Target) *Manager {
	if isDir(filepath.Join(top, ".husky")) || huskyPath(hooksPath) {
		return &Manager{Name: NameHusky, File: ".husky/" + string(t), Snippet: HuskySnippet(t)}
	}
	for _, f := range lefthookFiles {
		if isFile(filepath.Join(top, filepath.FromSlash(f))) {
			return &Manager{Name: NameLefthook, File: lefthookTarget(f), Snippet: LefthookSnippet(t)}
		}
	}
	if isFile(filepath.Join(top, preCommitConfig)) {
		return &Manager{Name: NamePreCommit, File: preCommitConfig, Snippet: PreCommitSnippet(t)}
	}
	if hooksPath != "" {
		return &Manager{Name: NameHooksPath, File: hooksFile(hooksPath, t), Snippet: HooksPathSnippet(t)}
	}
	return nil
}

// huskyPath reports whether a hooks path is Husky's: its last element is .husky or
// it sits under a .husky directory.
func huskyPath(p string) bool {
	if p == "" {
		return false
	}
	for _, e := range strings.Split(path.Clean(filepath.ToSlash(p)), "/") {
		if e == ".husky" {
			return true
		}
	}
	return false
}

// hooksFile is the hook file under a configured hooks path, as a slash path. A path
// that is not printable ASCII is not echoed.
func hooksFile(hooksPath string, t Target) string {
	for _, c := range []byte(hooksPath) {
		if c < 0x20 || c > 0x7e {
			return "the " + string(t) + " hook of your core.hooksPath directory"
		}
	}
	return strings.TrimSuffix(filepath.ToSlash(hooksPath), "/") + "/" + string(t)
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}
