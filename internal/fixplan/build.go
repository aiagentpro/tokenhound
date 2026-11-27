package fixplan

import (
	"cmp"
	"path"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/secret"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// shortKey is the key length, in runes, below which the purge pattern may also match
// other keys: the redacted form of a shorter key shows fewer characters.
const shortKey = 20

// minAnchorKey is the key length, in runes, below which the redacted form shows fewer
// than 4 runes (secret.Split), too few to anchor a purge pattern on.
const minAnchorKey = 8

// Step titles and fixed detail lines. ASCII only.
const (
	titleRevoke      = "Revoke the key"
	titleReplace     = "Replace the key everywhere it is used"
	titlePurgeGit    = "Purge the key from git history"
	titlePurgeImage  = "Purge the key from image layers"
	titlePurgeBoth   = "Purge the key from git history and image layers"
	titleCheckUsage  = "Check usage for abuse"
	titleScopeKeeper = "Replace the raw key with a ScopeKeeper credential"

	detailRevoke        = "Revoke the key now, before anything else. TokenHound never revokes keys itself."
	detailNeverRevoke   = "TokenHound never revokes keys itself."
	detailRevokeDead    = "The key was verified dead. Confirm it is revoked."
	detailRevokeGeneric = "Revoke it at the service that issued it."
	detailReplace       = "Create a new key and update every location below."
	detailUsage         = "Look for usage you do not recognize since the key was first exposed."
	detailUsageGeneric  = "Check usage at the service that issued it."
	detailScopeKeeper   = "Agents and tools then never hold a raw, long-lived key: ScopeKeeper issues scoped, short-lived credentials with spend caps."
	detailForcePush     = "Then run the command. Rewriting history needs a force-push, and every collaborator must re-clone."
	detailInvertForce   = "Rewriting history needs a force-push, and every collaborator must re-clone."
	detailShortKey      = "Warning: the key is shorter than 20 characters, so the anchored pattern may match other keys. Review every replacement before you push."
	detailWholeFile     = "Or remove the whole file from history:"

	purgeFilePrefix = "tokenhound-purge-"
	removedPrefix   = "TOKENHOUND_REMOVED_"
)

// Build returns the fix plan of f: revoke, replace, purge (only when a location is a
// commit or an image layer), check usage and ScopeKeeper, numbered from 1. It is
// pure: it reads only f and reg, never key material beyond the redacted forms, and
// makes no network call. reg may be nil; the plan then has no registry links.
func Build(f model.Finding, reg *registry.Registry) *model.FixPlan {
	b := builder{f: f, reg: reg}
	if reg != nil && f.Provider != model.ProviderGeneric {
		b.prov, b.known = reg.Provider(f.Provider)
		if d, ok := reg.Detector(f.Detector); ok && b.known && d.Pattern.Fix != nil {
			b.fix = *d.Pattern.Fix
		}
	}
	steps := []model.FixStep{b.revoke(), b.replace()}
	if s, ok := b.purge(); ok {
		steps = append(steps, s)
	}
	steps = append(steps, b.checkUsage(), b.scopeKeeper())
	for i := range steps {
		steps[i].N = i + 1
	}
	return &model.FixPlan{Steps: steps}
}

type builder struct {
	f     model.Finding
	reg   *registry.Registry
	prov  registry.Provider
	known bool
	// fix holds the pattern's fix plan overrides; empty fields keep the provider's.
	fix registry.PatternFix
}

func (b builder) revoke() model.FixStep {
	s := model.FixStep{Kind: model.FixRevoke, Title: titleRevoke}
	switch {
	case !b.known:
		s.Detail = detailRevokeGeneric
		if b.f.Status == model.StatusDead {
			s.Detail = detailRevokeDead + " " + detailRevokeGeneric
		}
		return s
	case b.f.Status == model.StatusDead:
		s.Detail = detailRevokeDead
	case b.fix.RevokeNote != "":
		s.Detail = b.fix.RevokeNote + " " + detailNeverRevoke
	default:
		s.Detail = detailRevoke
	}
	s.URL = cmp.Or(b.fix.RevokeURL, b.prov.RevokeURL)
	return s
}

func (b builder) replace() model.FixStep {
	// A pattern that rewrites the replace step names its own environment variables:
	// the provider's belong to its API keys.
	detail, envVars := detailReplace, b.prov.EnvVars
	if b.fix.ReplaceNote != "" {
		detail, envVars = b.fix.ReplaceNote, nil
	}
	if len(b.fix.EnvVars) > 0 {
		envVars = b.fix.EnvVars
	}
	if b.known && len(envVars) > 0 {
		detail += "\nStore it in " + joinAnd(envVars) + "."
	}
	return model.FixStep{
		Kind: model.FixReplace, Title: titleReplace, Detail: detail,
		Locations: slices.Clone(b.f.Locations),
	}
}

func (b builder) checkUsage() model.FixStep {
	s := model.FixStep{Kind: model.FixCheckUsage, Title: titleCheckUsage}
	if !b.known {
		s.Detail = detailUsageGeneric
		return s
	}
	s.Detail = detailUsage
	s.URL = cmp.Or(b.fix.UsageURL, b.prov.UsageURL, b.fix.RevokeURL, b.prov.RevokeURL)
	return s
}

func (b builder) scopeKeeper() model.FixStep {
	s := model.FixStep{Kind: model.FixScopeKeeper, Title: titleScopeKeeper, Detail: detailScopeKeeper}
	if b.reg != nil {
		s.URL = b.reg.Snapshot().Links.ScopeKeeper
	}
	return s
}

// purge builds the purge step, or reports false when no location is a commit or an
// image layer.
func (b builder) purge() (model.FixStep, bool) {
	var locs, commits, images []model.Location
	for _, l := range b.f.Locations {
		switch l.Kind {
		case model.LocationCommit:
			commits = append(commits, l)
			locs = append(locs, l)
		case model.LocationImage:
			images = append(images, l)
			locs = append(locs, l)
		}
	}
	if len(locs) == 0 {
		return model.FixStep{}, false
	}
	s := model.FixStep{Kind: model.FixPurge, Locations: locs}
	switch {
	case len(commits) > 0 && len(images) > 0:
		s.Title = titlePurgeBoth
	case len(commits) > 0:
		s.Title = titlePurgeGit
	default:
		s.Title = titlePurgeImage
	}
	var lines []string
	if len(commits) > 0 {
		regexLines, short, tooShort := b.replaceLines()
		wholeFile := b.wholeFilePaths(commits)
		if len(regexLines) > 0 {
			file := purgeFilePrefix + b.f.ID + ".txt"
			s.Command = "git filter-repo --replace-text " + shellQuote(file)
			lines = append(lines, "Save these lines as "+file+":")
			lines = append(lines, regexLines...)
			lines = append(lines, detailForcePush)
		} else if len(wholeFile) > 0 {
			lines = append(lines, detailInvertForce)
		}
		if short {
			lines = append(lines, detailShortKey)
		}
		lines = append(lines, tooShort...)
		for _, p := range wholeFile {
			lines = append(lines, detailWholeFile, "git filter-repo --invert-paths --path "+shellQuote(p))
		}
	}
	seen := map[string]bool{}
	for _, l := range images {
		line := "Rebuild image " + l.Target.ID + " without layer " + l.Layer + "."
		if !seen[line] {
			seen[line] = true
			lines = append(lines, line)
		}
	}
	s.Detail = strings.Join(lines, "\n")
	return s, true
}

// part is one credential part to purge: its redacted form and its body class.
type part struct {
	name     string
	redacted string
	class    string
	ok       bool
}

// parts returns the parts of the finding in credential part order: every
// credential_parts entry with the pattern its registry part names, or the finding's
// own redacted form with its detector's pattern.
func (b builder) parts() []part {
	if b.f.Provider == model.ProviderGeneric || b.f.Detector == model.DetectorGenericHighEntropy {
		return []part{{name: "key", redacted: b.f.Redacted, class: model.GenericValueClass, ok: true}}
	}
	if b.reg == nil {
		return nil
	}
	if len(b.f.CredentialParts) == 0 {
		d, ok := b.reg.Detector(b.f.Detector)
		if !ok {
			return nil
		}
		class, ok := bodyClass(d.Pattern)
		return []part{{name: "key", redacted: b.f.Redacted, class: class, ok: ok}}
	}
	out := make([]part, 0, len(b.f.CredentialParts))
	for _, cp := range b.f.CredentialParts {
		pat, ok := b.partPattern(cp.Name)
		if !ok {
			out = append(out, part{})
			continue
		}
		class, ok := bodyClass(pat)
		out = append(out, part{name: cp.Name, redacted: cp.Redacted, class: class, ok: ok})
	}
	return out
}

// partPattern returns the registry pattern behind the credential part named name.
func (b builder) partPattern(name string) (registry.Pattern, bool) {
	if !b.known || b.prov.Credential == nil {
		return registry.Pattern{}, false
	}
	for _, cp := range b.prov.Credential.Parts {
		if cp.Name != name {
			continue
		}
		for _, p := range b.prov.Patterns {
			if p.Name == cp.Pattern {
				return p, true
			}
		}
	}
	return registry.Pattern{}, false
}

// replaceLines returns one git filter-repo replace-text regex line per credential
// part that can be built, whether any part is shorter than shortKey, and one detail
// line per part too short to purge by pattern (under minAnchorKey runes, its redacted
// form shows fewer than 4 runes to anchor on, so the line would match almost anything).
func (b builder) replaceLines() (lines []string, short bool, tooShort []string) {
	for _, p := range b.parts() {
		if !p.ok {
			continue
		}
		line, n, ok := purgeLine(p.redacted, p.class, b.f.Provider)
		if !ok {
			continue
		}
		if n < minAnchorKey {
			tooShort = append(tooShort, "The "+p.name+" part is too short to purge safely by pattern; remove it by hand or remove the whole file.")
			continue
		}
		short = short || n < shortKey
		lines = append(lines, line)
	}
	return lines, short, tooShort
}

// purgeLine returns the git filter-repo replace-text line for a key with the given
// redacted form ("pre...suf (n)"): the escaped prefix, class repeated for the hidden
// runes, the escaped suffix, and the replacement TOKENHOUND_REMOVED_<provider>. It
// also returns the key length. It reports false when redacted is not a redacted form.
func purgeLine(redacted, class, provider string) (line string, length int, ok bool) {
	pre, suf, n, ok := parseRedacted(redacted)
	if !ok || class == "" {
		return "", 0, false
	}
	hidden := n - utf8.RuneCountInString(pre) - utf8.RuneCountInString(suf)
	line = "regex:" + escape(pre) + class + "{" + strconv.Itoa(hidden) + "}" + escape(suf) +
		"==>" + removedPrefix + provider
	return line, n, true
}

// parseRedacted splits a redacted form "pre...suf (n)" by length: secret.Split(n)
// says how many runes the prefix and suffix have, so a "..." inside them is fine.
func parseRedacted(s string) (pre, suf string, n int, ok bool) {
	body, num, found := cutLast(s, " (")
	if !found || !strings.HasSuffix(num, ")") {
		return "", "", 0, false
	}
	n, err := strconv.Atoi(strings.TrimSuffix(num, ")"))
	if err != nil || n <= 0 {
		return "", "", 0, false
	}
	p, q := secret.Split(n)
	r := []rune(body)
	if len(r) != p+3+q || string(r[p:p+3]) != "..." {
		return "", "", 0, false
	}
	return string(r[:p]), string(r[p+3:]), n, true
}

func cutLast(s, sep string) (before, after string, found bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// escape backslash-escapes every non-alphanumeric ASCII character, which is a literal
// in both Go RE2 and Python re (git filter-repo).
func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < utf8.RuneSelf && !isAlnum(r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isAlnum(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z'
}

// bodyClass returns the ASCII character class that covers every character a match of
// pat (its secret_group capture when set) can contain: the union of its character
// classes and literal runes, both cases for case-folded literals, rendered as a
// sorted bracket expression valid in Go RE2 and Python re. It reports false when the
// regex does not parse or covers no ASCII character.
func bodyClass(pat registry.Pattern) (string, bool) {
	re, err := syntax.Parse(pat.Regex, syntax.Perl)
	if err != nil {
		return "", false
	}
	if pat.SecretGroup > 0 {
		if re = capture(re, pat.SecretGroup); re == nil {
			return "", false
		}
	}
	var set [utf8.RuneSelf]bool
	collect(re, &set)
	return render(&set)
}

// capture returns the capture group numbered n inside re, or nil.
func capture(re *syntax.Regexp, n int) *syntax.Regexp {
	if re.Op == syntax.OpCapture && re.Cap == n {
		return re
	}
	for _, s := range re.Sub {
		if c := capture(s, n); c != nil {
			return c
		}
	}
	return nil
}

func collect(re *syntax.Regexp, set *[utf8.RuneSelf]bool) {
	add := func(lo, hi rune) {
		for r := max(lo, 0); r <= hi && r < utf8.RuneSelf; r++ {
			set[r] = true
		}
	}
	switch re.Op {
	case syntax.OpLiteral:
		for _, r := range re.Rune {
			add(r, r)
			if re.Flags&syntax.FoldCase != 0 {
				for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
					add(f, f)
				}
			}
		}
	case syntax.OpCharClass:
		for i := 0; i+1 < len(re.Rune); i += 2 {
			add(re.Rune[i], re.Rune[i+1])
		}
	case syntax.OpAnyChar:
		add(0, utf8.RuneSelf-1)
	case syntax.OpAnyCharNotNL:
		add(0, '\n'-1)
		add('\n'+1, utf8.RuneSelf-1)
	}
	for _, s := range re.Sub {
		collect(s, set)
	}
}

// render writes set as a bracket expression in ASCII order: runs of three or more
// as ranges, \ ] [ ^ - escaped, non-printable characters as \xNN.
func render(set *[utf8.RuneSelf]bool) (string, bool) {
	var b strings.Builder
	b.WriteByte('[')
	empty := true
	for r := rune(0); r < utf8.RuneSelf; {
		if !set[r] {
			r++
			continue
		}
		end := r
		for end+1 < utf8.RuneSelf && set[end+1] {
			end++
		}
		empty = false
		switch {
		case end-r >= 2:
			b.WriteString(classChar(r) + "-" + classChar(end))
		default:
			for c := r; c <= end; c++ {
				b.WriteString(classChar(c))
			}
		}
		r = end + 1
	}
	b.WriteByte(']')
	return b.String(), !empty
}

func classChar(r rune) string {
	switch {
	case r < 0x20 || r == 0x7f:
		const hex = "0123456789abcdef"
		return `\x` + string(hex[r>>4]) + string(hex[r&15])
	case strings.ContainsRune(`\][^-`, r):
		return `\` + string(r)
	}
	return string(r)
}

// wholeFilePaths returns the distinct commit paths, in location order, whose file is
// a dotenv or ini secrets file: its base name matches the last component of a path
// pattern of a registry surface parsed as dotenv or ini.
func (b builder) wholeFilePaths(commits []model.Location) []string {
	if b.reg == nil {
		return nil
	}
	var bases []string
	for _, s := range b.reg.Surfaces() {
		if s.Parse != registry.ParseDotenv && s.Parse != registry.ParseINI {
			continue
		}
		for _, list := range [][]string{s.Paths.MacOS, s.Paths.Linux, s.Paths.Windows} {
			for _, p := range list {
				bases = append(bases, lastComponent(p))
			}
		}
	}
	var out []string
	for _, l := range commits {
		if l.Path == "" || slices.Contains(out, l.Path) {
			continue
		}
		base := path.Base(l.Path)
		for _, g := range bases {
			if ok, err := path.Match(g, base); err == nil && ok {
				out = append(out, l.Path)
				break
			}
		}
	}
	return out
}

// lastComponent returns the part of a surface path pattern after its last / or \.
func lastComponent(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// shellQuote returns p as is when it holds only characters a POSIX shell reads
// literally, and single-quoted otherwise.
func shellQuote(p string) string {
	safe := true
	for _, r := range p {
		if !isAlnum(r) && !strings.ContainsRune("-_./+@%,:=", r) {
			safe = false
			break
		}
	}
	if safe && p != "" {
		return p
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}

// joinAnd joins names as "A", "A and B" or "A, B and C".
func joinAnd(names []string) string {
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
