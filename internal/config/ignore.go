package config

import (
	"bytes"
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/aiagentpro/tokenhound/internal/ignore"
	"github.com/aiagentpro/tokenhound/internal/yamlschema"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Ignore file names (docs/schema/ignore.v1.md).
const (
	// IgnoreFile is the default project ignore file at the scan root.
	IgnoreFile = ".tokenhound-ignore"
	// UserIgnoreFile is the user-tier machine ignore file under the user config
	// directory.
	UserIgnoreFile = "tokenhound/ignore"
)

// utf8BOM is skipped at the start of an ignore file.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// ParseIgnore parses one ignore file. display names the file in issues; scope is
// project or machine; prefix ("" or a slash path ending in "/") is prepended to the
// path and loc patterns of a project file that sits in a subdirectory of the root;
// source is recorded in each rule's Source. Issues read "<display>:<line>: <message>"
// and never contain the rule value.
func ParseIgnore(data []byte, display string, scope model.IgnoreScope, prefix, source string) ([]model.IgnoreRule, []yamlschema.Issue) {
	data = bytes.TrimPrefix(data, utf8BOM)
	var (
		rules  []model.IgnoreRule
		issues []yamlschema.Issue
	)
	for i, raw := range strings.Split(string(data), "\n") {
		n := i + 1
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		rule, msg := parseRule(line, scope, prefix)
		if msg != "" {
			issues = append(issues, yamlschema.Issue{File: display, Line: n, Message: msg})
			continue
		}
		rule.Source, rule.SourceLine = source, n
		rules = append(rules, rule)
	}
	return rules, issues
}

// parseRule parses one trimmed, non-comment line. The returned message is set on
// error and never contains the value.
func parseRule(line string, scope model.IgnoreScope, prefix string) (model.IgnoreRule, string) {
	kind, val, ok := strings.Cut(line, ":")
	k := model.IgnoreKind(strings.TrimSpace(kind))
	if !ok || !k.Valid() {
		return model.IgnoreRule{}, "unknown rule kind (want path:, id:, detector: or loc:)"
	}
	val = strings.TrimSpace(val)
	if val == "" {
		return model.IgnoreRule{}, string(k) + ": " + ignore.MsgEmpty
	}
	r := model.IgnoreRule{Kind: k, Scope: scope}
	switch k {
	case model.IgnoreID, model.IgnoreDetector:
		r.Pattern = val
	case model.IgnorePath:
		p, err := relPattern(val, scope, prefix, true)
		if err != nil {
			return model.IgnoreRule{}, "path: " + ignore.Message(err)
		}
		r.Pattern = p
	case model.IgnoreLoc:
		i := strings.LastIndexByte(val, ':')
		if i < 0 {
			return model.IgnoreRule{}, "loc: want <path>:<line>"
		}
		num := val[i+1:]
		if !isDecimal(num) {
			return model.IgnoreRule{}, "loc: " + ignore.MsgBadLine
		}
		ln, err := strconv.Atoi(num)
		if err != nil || ln <= 0 {
			return model.IgnoreRule{}, "loc: " + ignore.MsgBadLine
		}
		p, perr := relPattern(val[:i], scope, prefix, false)
		if perr != nil {
			return model.IgnoreRule{}, "loc: " + ignore.Message(perr)
		}
		r.Pattern, r.Line = p, ln
	}
	if err := ignore.Check(r); err != nil {
		return model.IgnoreRule{}, string(k) + ": " + ignore.Message(err)
	}
	return r, ""
}

// relPattern checks and normalises the path of a path or loc rule: a trailing "/"
// means "/**", "." segments and repeated slashes are dropped, a project pattern gets
// prefix and a machine pattern gets "~/" (unless it already starts with it).
func relPattern(p string, scope model.IgnoreScope, prefix string, glob bool) (string, error) {
	if scope == model.IgnoreScopeMachine {
		p = strings.TrimPrefix(p, "~/")
	}
	if err := ignore.CheckPath(p, glob); err != nil {
		return "", err
	}
	trailing := glob && strings.HasSuffix(p, "/")
	p = path.Clean(p)
	if trailing {
		if p == "." {
			p = "**"
		} else {
			p += "/**"
		}
	}
	if p == "." {
		return "", ignore.ErrEmpty
	}
	if scope == model.IgnoreScopeMachine {
		return "~/" + p, nil
	}
	return prefix + p, nil
}

func isDecimal(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// loadIgnore reads and parses the project ignore file (the configured ignore_file, or
// <root>/.tokenhound-ignore) and the user machine ignore file into res.Ignore. A
// configured file that is missing or unreadable is an issue; the default file and
// the user file being absent is silent.
func (r *resolver) loadIgnore(res *Resolved) {
	file, required := filepath.Join(r.root, IgnoreFile), false
	tier := TierProject
	if p, ok := res.Paths["ignore_file"]; ok && p.Path != "" {
		file, required, tier = p.Path, true, p.Tier
	}
	display, prefix, source := r.ignoreDisplay(file)
	switch {
	case r.in.UserOnly && tier == TierProject:
		// No project tier: a user or env ignore_file and the user machine ignore
		// file still apply.
	case tier == TierProject && r.escapesRoot(file):
		r.iss = append(r.iss, yamlschema.Issue{Message: "ignore file " + strconv.Quote(display) + " is outside the project root"})
	default:
		if data, ok := r.readIgnore(file, display, required); ok {
			rules, iss := ParseIgnore(data, display, model.IgnoreScopeProject, prefix, source)
			res.Ignore = append(res.Ignore, rules...)
			r.iss = append(r.iss, iss...)
		}
	}

	dir, err := r.in.UserConfigDir()
	if err != nil || dir == "" {
		return
	}
	user := filepath.Join(absJoin(r.cwd, dir), filepath.FromSlash(UserIgnoreFile))
	udisplay := filepath.ToSlash(user)
	if data, ok := r.readIgnore(user, udisplay, false); ok {
		rules, iss := ParseIgnore(data, udisplay, model.IgnoreScopeMachine, "", UserIgnoreFile)
		res.Ignore = append(res.Ignore, rules...)
		r.iss = append(r.iss, iss...)
	}
}

// readIgnore reads one ignore file. A missing file that is not required is skipped
// silently; any other failure is an issue naming the file.
func (r *resolver) readIgnore(file, display string, required bool) ([]byte, bool) {
	data, err := r.in.ReadFile(file)
	switch {
	case err != nil && !required && errors.Is(err, fs.ErrNotExist):
		return nil, false
	case err != nil:
		r.iss = append(r.iss, yamlschema.Issue{Message: "ignore file " + strconv.Quote(display) + " cannot be read"})
		return nil, false
	case len(data) > yamlschema.MaxFileSize:
		r.iss = append(r.iss, yamlschema.Issue{File: display, Line: 1, Message: "file is larger than 1 MiB"})
		return nil, false
	}
	return data, true
}

// ignoreDisplay returns how an ignore file is named in issues, the prefix of its path
// patterns and its rule Source. Inside the root: the root-relative slash path, the
// slash path of its directory plus "/" (empty at the root) and the same display.
// Outside it: the absolute slash path, no prefix (patterns are root-relative) and
// the base name, so Options never carry a path outside the root.
func (r *resolver) ignoreDisplay(file string) (display, prefix, source string) {
	rel, err := filepath.Rel(r.root, file)
	if err != nil || !filepath.IsLocal(rel) {
		return filepath.ToSlash(file), "", filepath.Base(file)
	}
	display = filepath.ToSlash(rel)
	if dir := path.Dir(display); dir != "." {
		prefix = dir + "/"
	}
	return display, prefix, display
}

// escapesRoot reports whether a project-tier file inside the root lexically resolves,
// through a symlink, to a place outside it. Paths that cannot be resolved (missing
// files, a fake ReadFile in tests) are left to the read.
func (r *resolver) escapesRoot(file string) bool {
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		return false
	}
	root, err := filepath.EvalSymlinks(r.root)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, real)
	return err != nil || !filepath.IsLocal(rel)
}
