package corpus

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/aiagentpro/tokenhound/benchmark/internal/truth"
)

// ErrTemplate marks a malformed template or templates directory (exit 2).
var ErrTemplate = errors.New("bad template")

// Encodings a {{key:<enc>}} placeholder can apply.
const (
	EncPlain   = "plain"
	EncB64     = "b64"
	EncB64URL  = "b64url"
	EncPct     = "pct"
	EncJSONEsc = "jsonesc"
)

// Decoy kinds a {{decoy:<kind>}} placeholder can ask for; {{decoy}} picks one.
const (
	DecoyPlaceholder = "placeholder"
	DecoyHash        = "hash"
	DecoyUUID        = "uuid"
	DecoyNearMiss    = "near-miss"
)

var (
	decoyKinds  = []string{DecoyPlaceholder, DecoyHash, DecoyUUID, DecoyNearMiss}
	encodings   = []string{EncPlain, EncB64, EncB64URL, EncPct, EncJSONEsc}
	placeholder = regexp.MustCompile(`\{\{([^{}]*)\}\}`)
)

// Template is one group of template files: templates/<category>/<group>/...
type Template struct {
	Category string
	Group    string
	Files    []*TemplateFile
}

// TemplateFile is one file of a group, split into lines.
type TemplateFile struct {
	RelPath string // slash path inside the group
	Lines   []TemplateLine
}

// TemplateLine is one line of a template file.
type TemplateLine struct {
	Text     string
	Key      bool   // holds a {{key}} slot
	Enc      string // encoding of the key slot
	HasEnv   bool   // the line names the key's env var ({{env}})
	Decoy    bool   // holds a {{decoy}} slot
	DecoyAsk string // requested decoy kind, empty for any
}

// LoadTemplates reads every category directory under dir. Unknown categories,
// placeholders or slot combinations are errors.
func LoadTemplates(dir string) ([]*Template, error) {
	var out []*Template
	for _, cat := range truth.Categories {
		catDir := filepath.Join(dir, cat)
		groups, err := os.ReadDir(catDir)
		if err != nil {
			return nil, fmt.Errorf("%w: missing templates/%s", ErrTemplate, cat)
		}
		for _, g := range groups {
			if !g.IsDir() {
				return nil, fmt.Errorf("%w: templates/%s/%s is not a group directory", ErrTemplate, cat, g.Name())
			}
			t := &Template{Category: cat, Group: g.Name()}
			root := filepath.Join(catDir, g.Name())
			err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() {
					return nil
				}
				rel, _ := filepath.Rel(root, p)
				rel = filepath.ToSlash(rel)
				data, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				tf, err := parseTemplate(string(data))
				if err != nil {
					return fmt.Errorf("templates/%s/%s/%s: %w", cat, g.Name(), rel, err)
				}
				tf.RelPath = rel
				t.Files = append(t.Files, tf)
				return nil
			})
			if err != nil {
				if errors.Is(err, ErrTemplate) {
					return nil, err
				}
				return nil, fmt.Errorf("%w: %v", ErrTemplate, err)
			}
			if len(t.Files) == 0 {
				return nil, fmt.Errorf("%w: templates/%s/%s has no files", ErrTemplate, cat, g.Name())
			}
			sort.Slice(t.Files, func(i, j int) bool { return t.Files[i].RelPath < t.Files[j].RelPath })
			if cat == truth.CatGitHistory && t.keySlots() == 0 {
				return nil, fmt.Errorf("%w: templates/%s/%s has no {{key}} slot; a git-history group commits keys", ErrTemplate, cat, g.Name())
			}
			out = append(out, t)
		}
	}
	return out, nil
}

func parseTemplate(text string) (*TemplateFile, error) {
	if strings.Contains(text, "\r") {
		return nil, fmt.Errorf("%w: CR line endings; use LF", ErrTemplate)
	}
	for _, r := range text {
		if r > 0x7e || (r < 0x20 && r != '\n' && r != '\t') {
			return nil, fmt.Errorf("%w: non-ASCII or control character", ErrTemplate)
		}
	}
	text = strings.TrimSuffix(text, "\n")
	tf := &TemplateFile{}
	for i, line := range strings.Split(text, "\n") {
		tl := TemplateLine{Text: line}
		for _, m := range placeholder.FindAllStringSubmatch(line, -1) {
			name, arg, hasArg := strings.Cut(m[1], ":")
			if hasArg && arg == "" {
				return nil, fmt.Errorf("%w: line %d: {{%s}} has an empty argument", ErrTemplate, i+1, m[1])
			}
			switch name {
			case "env":
				if arg != "" {
					return nil, fmt.Errorf("%w: line %d: {{env}} takes no argument", ErrTemplate, i+1)
				}
				tl.HasEnv = true
			case "key":
				if tl.Key {
					return nil, fmt.Errorf("%w: line %d: one {{key}} per line", ErrTemplate, i+1)
				}
				tl.Key = true
				tl.Enc = EncPlain
				if arg != "" {
					if !contains(encodings, arg) {
						return nil, fmt.Errorf("%w: line %d: unknown encoding %q", ErrTemplate, i+1, arg)
					}
					tl.Enc = arg
				}
			case "decoy":
				if tl.Decoy {
					return nil, fmt.Errorf("%w: line %d: one {{decoy}} per line", ErrTemplate, i+1)
				}
				tl.Decoy = true
				if arg != "" && !contains(decoyKinds, arg) {
					return nil, fmt.Errorf("%w: line %d: unknown decoy kind %q", ErrTemplate, i+1, arg)
				}
				tl.DecoyAsk = arg
			default:
				return nil, fmt.Errorf("%w: line %d: unknown placeholder {{%s}}", ErrTemplate, i+1, m[1])
			}
		}
		if strings.Count(line, "{{env}}") > 1 {
			return nil, fmt.Errorf("%w: line %d: one {{env}} per line", ErrTemplate, i+1)
		}
		rest := placeholder.ReplaceAllString(line, "")
		if strings.Contains(rest, "{{") {
			return nil, fmt.Errorf("%w: line %d: unbalanced placeholder braces", ErrTemplate, i+1)
		}
		if tl.Key && tl.Decoy {
			return nil, fmt.Errorf("%w: line %d: a key and a decoy cannot share a line", ErrTemplate, i+1)
		}
		if tl.HasEnv && !tl.Key {
			return nil, fmt.Errorf("%w: line %d: {{env}} needs a {{key}} on the same line", ErrTemplate, i+1)
		}
		tf.Lines = append(tf.Lines, tl)
	}
	return tf, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// keySlots counts the key slots of a group.
func (t *Template) keySlots() int {
	n := 0
	for _, f := range t.Files {
		for _, l := range f.Lines {
			if l.Key {
				n++
			}
		}
	}
	return n
}

// cleanRel rejects paths that would leave the output directory.
func cleanRel(p string) bool {
	return p == path.Clean(p) && !strings.HasPrefix(p, "../") && !path.IsAbs(p) && p != ".."
}
