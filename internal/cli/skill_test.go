package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	tokenhound "github.com/aiagentpro/tokenhound"
	"github.com/aiagentpro/tokenhound/internal/mcpserver"
)

// skillPath is the shipped agent skill, relative to this package.
const skillPath = "../../skills/tokenhound/SKILL.md"

// skillDescriptionMax is the Agent Skills limit on the description length.
const skillDescriptionMax = 1024

// pendingCommands are skill commands whose verb ships in a later story. Each is
// skipped only while the command tree lacks it; once it exists it is checked like
// every other command. "hook install" arrives with Story 3.4.
var pendingCommands = []string{"hook install"}

// skillToolSpan is the shape of an MCP tool name in a code span.
var skillToolSpan = regexp.MustCompile(`^[a-z][a-z_]*$`)

// shellFences are the fence info words whose blocks hold commands.
var shellFences = []string{"sh", "bash", "shell", "console"}

// skillCodeSpan matches one inline code span.
var skillCodeSpan = regexp.MustCompile("`([^`\n]+)`")

// skillCommand is one tokenhound command named by the skill.
type skillCommand struct {
	line   int
	text   string
	fenced bool // from a ```sh block
}

// skillDoc is the parsed skill: frontmatter, commands and code spans on lines that
// mention a tool.
type skillDoc struct {
	name, description string
	commands          []skillCommand
	toolSpans         []string
	body              string
}

// parseSkill splits content into frontmatter and body and collects the commands
// and tool spans. Problems are frontmatter and fence errors.
func parseSkill(content string) (skillDoc, []string) {
	var doc skillDoc
	var problems []string
	rest, ok := strings.CutPrefix(content, "---\n")
	if !ok {
		return doc, []string{"no frontmatter: the file must start with ---"}
	}
	front, body, ok := strings.Cut(rest, "\n---\n")
	if !ok {
		return doc, []string{"frontmatter is not closed with ---"}
	}
	var fm struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	if err := yaml.Unmarshal([]byte(front), &fm); err != nil {
		problems = append(problems, "frontmatter does not parse as YAML")
	}
	doc.name, doc.description, doc.body = fm.Name, fm.Description, body

	// Body line numbers count from the top of the file.
	offset := strings.Count(front, "\n") + 4
	fence := ""
	for i, line := range strings.Split(body, "\n") {
		n := offset + i
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if fence == "" {
				fence = "none"
				if info := strings.Fields(strings.TrimPrefix(trimmed, "```")); len(info) > 0 {
					fence = info[0]
				}
			} else {
				fence = ""
			}
			continue
		}
		if fence != "" {
			if slices.Contains(shellFences, fence) && trimmed != "" {
				trimmed = strings.TrimPrefix(trimmed, "$ ")
				if !strings.HasPrefix(trimmed, "tokenhound ") {
					problems = append(problems, lineProblem(n, "sh block line does not start with \"tokenhound \": "+trimmed))
					continue
				}
				doc.commands = append(doc.commands, skillCommand{line: n, text: trimmed, fenced: true})
			}
			continue
		}
		mentionsTool := strings.Contains(strings.ToLower(line), "tool")
		for _, m := range skillCodeSpan.FindAllStringSubmatch(line, -1) {
			span := m[1]
			if span == "tokenhound" || strings.HasPrefix(span, "tokenhound ") {
				doc.commands = append(doc.commands, skillCommand{line: n, text: span})
			}
			if mentionsTool && skillToolSpan.MatchString(span) {
				doc.toolSpans = append(doc.toolSpans, span)
			}
		}
	}
	if fence != "" {
		problems = append(problems, "unclosed code fence")
	}
	return doc, problems
}

func lineProblem(n int, msg string) string {
	return "line " + strconv.Itoa(n) + ": " + msg
}

// skillArgs splits a command into its words after "tokenhound".
func skillArgs(text string) []string {
	return strings.Fields(strings.TrimPrefix(text, "tokenhound"))
}

// isPlaceholder reports whether word is a <placeholder>.
func isPlaceholder(word string) bool {
	return strings.HasPrefix(word, "<") && strings.HasSuffix(word, ">")
}

// checkCommand returns the problems of one command against the command tree.
func checkCommand(root *cobra.Command, c skillCommand) []string {
	args := skillArgs(c.text)
	var words []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			break
		}
		words = append(words, a)
	}
	var verbs []string
	for _, w := range words {
		if isPlaceholder(w) {
			break
		}
		verbs = append(verbs, w)
	}
	cmd, rest, err := root.Find(verbs)
	resolved := err == nil && (cmd != root || len(verbs) == 0) && (len(rest) == 0 || !cmd.HasSubCommands())
	if !resolved {
		joined := strings.Join(verbs, " ")
		for _, p := range pendingCommands {
			if joined == p || strings.HasPrefix(joined, p+" ") {
				return nil // pending: the verb ships in a later story
			}
		}
		return []string{lineProblem(c.line, "unknown command: tokenhound "+joined)}
	}
	var problems []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") || a == "-" {
			continue
		}
		name, _, _ := strings.Cut(a, "=")
		var ok bool
		if long, isLong := strings.CutPrefix(name, "--"); isLong {
			ok = cmd.Flags().Lookup(long) != nil || cmd.InheritedFlags().Lookup(long) != nil
		} else {
			short := strings.TrimPrefix(name, "-")
			ok = len(short) == 1 && (cmd.Flags().ShorthandLookup(short) != nil || cmd.InheritedFlags().ShorthandLookup(short) != nil)
		}
		if !ok {
			problems = append(problems, lineProblem(c.line, "unknown flag "+name+" on "+cmd.CommandPath()))
		}
	}
	if c.fenced && !strings.Contains(" "+strings.Join(args, " ")+" ", " --format json ") {
		problems = append(problems, lineProblem(c.line, "CLI command without --format json: "+c.text))
	}
	return problems
}

// mcpToolNames lists the tools of the MCP server over the SDK in-memory transport.
func mcpToolNames(t *testing.T) []string {
	t.Helper()
	ctx := context.Background()
	srv := mcpserver.New(mcpserver.Config{})
	st, ct := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ss.Close() }()
	client := mcp.NewClient(&mcp.Implementation{Name: "skill-lint", Version: "0"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	if len(names) == 0 {
		t.Fatal("the MCP server lists no tools")
	}
	return names
}

// lintSkill returns every problem of the skill content: frontmatter, commands and
// flags against the Cobra tree, MCP tool names against the server, characters and
// key material.
func lintSkill(t *testing.T, content string) []string {
	t.Helper()
	doc, problems := parseSkill(content)

	if doc.name != "tokenhound" {
		problems = append(problems, "frontmatter name is "+strconv.Quote(doc.name)+", want \"tokenhound\"")
	}
	desc := doc.description
	switch {
	case strings.TrimSpace(desc) == "":
		problems = append(problems, "frontmatter description is empty")
	case len(desc) > skillDescriptionMax:
		problems = append(problems, "frontmatter description is longer than 1024 characters")
	case strings.Contains(desc, "\n"):
		problems = append(problems, "frontmatter description is not one line")
	}
	lower := strings.ToLower(desc)
	for _, want := range []string{"leaked", "keys", "rotation", "scan for secrets"} {
		if !strings.Contains(lower, want) {
			problems = append(problems, "frontmatter description does not mention "+strconv.Quote(want))
		}
	}

	root := newApp(io.Discard, io.Discard, scanDeps(t)).root()
	for _, c := range doc.commands {
		problems = append(problems, checkCommand(root, c)...)
	}

	tools := mcpToolNames(t)
	for _, span := range doc.toolSpans {
		if !slices.Contains(tools, span) {
			problems = append(problems, "unknown MCP tool "+strconv.Quote(span))
		}
	}
	for _, tool := range tools {
		if !strings.Contains(doc.body, "`"+tool+"`") {
			problems = append(problems, "MCP tool "+strconv.Quote(tool)+" is not mentioned")
		}
	}

	line := 1
	for _, r := range content {
		switch {
		case r == '\u2014' || r == '\u2013' || r == '\u2026':
			problems = append(problems, lineProblem(line, fmt.Sprintf("forbidden character U+%04X", r)))
		case r > 0x7f:
			problems = append(problems, lineProblem(line, fmt.Sprintf("non-ASCII character U+%04X", r)))
		case r == '\n':
			line++
		}
	}

	opts := tokenhound.Options{
		Sources:         []tokenhound.Source{tokenhound.Reader("SKILL.md", strings.NewReader(content))},
		IncludeTestKeys: true,
	}
	opts.Verify.Disabled = true
	res, err := tokenhound.Scan(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.Wait().Findings {
		problems = append(problems, "key material found: "+f.Detector+" "+f.Redacted)
	}
	return problems
}

func readSkill(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestSkillLint is skill-lint over the shipped skill.
func TestSkillLint(t *testing.T) {
	for _, p := range lintSkill(t, readSkill(t)) {
		t.Error(p)
	}
}

// TestSkillContent checks the shipped skill's required structure: tool order,
// safety rules, report order, fix steps, confirmation and the closing offer.
func TestSkillContent(t *testing.T) {
	content := readSkill(t)
	doc, problems := parseSkill(content)
	for _, p := range problems {
		t.Error(p)
	}
	inOrder := func(label string, parts ...string) {
		t.Helper()
		at := 0
		for _, p := range parts {
			i := strings.Index(doc.body[at:], p)
			if i < 0 {
				t.Errorf("%s: %q missing or out of order", label, p)
				return
			}
			at += i + len(p)
		}
	}
	inOrder("sections", "## 1. Choose", "## 2. Safety", "## 3. Scan and report", "## 4. Walk through rotation",
		"## 5. Confirm", "## 6. Prevent")
	inOrder("tool choice", "MCP server", "`tokenhound` binary on PATH", "`npx tokenhound`")
	if n := strings.Count(doc.body, "npx tokenhound"); n != 1 {
		t.Errorf("npx tokenhound named %d times, want 1", n)
	}
	for _, rule := range []string{
		"Never print, paste, echo or quote a key", "never ask the user to give you one",
		"Never open a finding's file just to show the key", "`sk-pro...a1b2 (51)`",
		"Never open `.env` files, agent config, shell history or transcript files",
		"context, your\n  transcript and the model provider's logs",
		"Never revoke a key yourself", "explicit confirmation before running any `git filter-repo`",
	} {
		if !strings.Contains(doc.body, rule) {
			t.Errorf("safety rule missing: %q", rule)
		}
	}
	inOrder("report order", "headline sentence", "Live keys first", "Unverified keys", "not-verified, unknown or rate-limited", "Dead keys")
	inOrder("fix steps", "1. Revoke", "2. Replace", "3. Update every location", "environment variable", "4. Purge",
		"`git filter-repo`", "5. Check usage", "6. ScopeKeeper, last")
	inOrder("confirm", "## 5. Confirm", "`verify_status` with `refresh: true`", "now dead")
	last := doc.commands[len(doc.commands)-1]
	if last.text != "tokenhound hook install --claude-code" {
		t.Errorf("last command is %q, want the hook install offer", last.text)
	}
	paras := strings.Split(strings.TrimSpace(doc.body), "\n\n")
	if lastPara := paras[len(paras)-1]; !strings.Contains(lastPara, "`tokenhound hook install --claude-code`") {
		t.Errorf("the last paragraph is not the hook install offer: %q", lastPara)
	}
	if !strings.Contains(doc.body, "if your TokenHound version\nhas it") {
		t.Error("the hook offer does not say it needs a TokenHound version that has it")
	}
}

// skillLine is the 1-based file line of the first occurrence of s in content.
func skillLine(t *testing.T, content, s string) int {
	t.Helper()
	i := strings.Index(content, s)
	if i < 0 {
		t.Fatalf("no %q in the skill", s)
	}
	return strings.Count(content[:i], "\n") + 1
}

// TestSkillLintFailures proves each lint rule fires on a bad variant of the skill.
func TestSkillLintFailures(t *testing.T) {
	base := readSkill(t)
	key := cliKey(t, "openai", 901)
	tests := []struct {
		name     string
		old, new string
		want     string
	}{
		{"unknown command", "tokenhound scan <path> --format json", "tokenhound scna <path> --format json", "unknown command: tokenhound scna"},
		{"unknown flag", "tokenhound scan <path> --format json", "tokenhound scan <path> --formt json", "unknown flag --formt"},
		{"unknown short flag", "tokenhound fix <id> <path> --format json", "tokenhound fix <id> <path> -Z --format json", "unknown flag -Z"},
		{"unknown subcommand", "`tokenhound hook install --claude-code`", "`tokenhound hook instal --claude-code`", "unknown command: tokenhound hook instal"},
		{"missing format json", "tokenhound fix <id> <path> --format json", "tokenhound fix <id> <path>", "without --format json"},
		{"unknown tool", "call the `scan` tool, and set its", "call the `scan_all` tool, and set its", "unknown MCP tool \"scan_all\""},
		{"tool not mentioned", "`report`", "report", "MCP tool \"report\" is not mentioned"},
		{"em dash", "You never see a key", "You never see a key \u2014 ever", "U+2014"},
		{"en dash", "You never see a key", "You never see a key 1\u20132", "U+2013"},
		{"ellipsis", "You never see a key", "You never see a key\u2026", "U+2026"},
		{"non-ASCII", "You never see a key", "You never see a cl\u00e9", "non-ASCII character U+00E9"},
		{"key", "You never see a key", "You never see a key like " + key, "key material found"},
		{"name", "name: tokenhound", "name: tokenhounds", "frontmatter name"},
		{"description empty", "description: Find,", "description: \"\"\nx: Find,", "description is empty"},
		{"description long", "description: Find,", "description: " + strings.Repeat("a", skillDescriptionMax) + " Find,", "longer than 1024"},
		{"description triggers", "scan for secrets", "look around", "does not mention \"scan for secrets\""},
		{"no frontmatter", "---\nname:", "name:", "no frontmatter"},
		{"bash block", "```sh\ntokenhound fix", "```bash\ntokenhound fx", "unknown command: tokenhound fx"},
		{"line number", "tokenhound scan <path> --format json", "tokenhound scna <path> --format json", "line " + strconv.Itoa(skillLine(t, base, "tokenhound scan <path> --format json")) + ": unknown command"},
		{"sh line not tokenhound", "tokenhound scan <path> --format json", "cat .env", "does not start with"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(base, tt.old) {
				t.Fatalf("the skill has no %q to replace", tt.old)
			}
			variant := strings.Replace(base, tt.old, tt.new, 1)
			if tt.name == "tool not mentioned" {
				variant = strings.ReplaceAll(base, tt.old, tt.new)
			}
			problems := lintSkill(t, variant)
			if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, tt.want) }) {
				t.Errorf("no problem containing %q; got %q", tt.want, problems)
			}
		})
	}
}

// TestSkillPendingCommand shows a pending command is skipped while its verb is
// missing and checked once present.
func TestSkillPendingCommand(t *testing.T) {
	root := newApp(io.Discard, io.Discard, scanDeps(t)).root()
	c := skillCommand{line: 1, text: "tokenhound hook install --claude-code"}
	install, _, err := root.Find([]string{"hook", "install"})
	if err == nil && install.Name() == "install" {
		// The verb has landed: the command is checked, and a bad flag fails.
		if p := checkCommand(root, c); len(p) != 0 {
			t.Errorf("hook install: %q", p)
		}
		if p := checkCommand(root, skillCommand{line: 1, text: "tokenhound hook install --claude-cod"}); len(p) == 0 {
			t.Error("a bad hook install flag passed")
		}
		return
	}
	if p := checkCommand(root, c); len(p) != 0 {
		t.Errorf("pending command not skipped: %q", p)
	}
	// Only the pending verb is skipped, not every hook subcommand.
	if p := checkCommand(root, skillCommand{line: 1, text: "tokenhound hook uninstal"}); len(p) == 0 {
		t.Error("an unknown hook subcommand passed")
	}
	// An existing hook verb is still checked.
	if p := checkCommand(root, skillCommand{line: 1, text: "tokenhound hook run --agnt claude-code"}); len(p) == 0 {
		t.Error("a bad hook run flag passed")
	}
}
