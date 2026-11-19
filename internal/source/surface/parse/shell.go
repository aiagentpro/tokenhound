package parse

import (
	"bytes"
	"strings"
)

// MaxCommandBytes is the longest shell command kept; a longer line, or a continued
// command that grows past it, is skipped.
const MaxCommandBytes = 1 << 20

// ParseShellHistory parses a shell history file of any dialect into one object with
// the array "commands"; every command is one string whose Line is the 1-based line it
// starts on. The grammar is per line and tolerant, so one reader serves every shell:
//
//   - fish entries: "- cmd: <text>" (\\ and \n unescaped); the "when:", "paths:" and
//     path-list lines under an entry are skipped;
//   - zsh extended lines ": <timestamp>:<elapsed>;<command>" (prefix stripped);
//   - bash "#<digits>" timestamp lines are skipped;
//   - every other non-blank line is a command (bash, zsh plain, PowerShell);
//   - a line ending in an odd number of backslashes continues on the next line, and
//     the lines join into one command that keeps the first line number.
//
// Malformed lines (NUL bytes, over MaxCommandBytes, an empty command) are skipped, and
// the file never fails. Past MaxNodes the rest of the file is ignored.
func ParseShellHistory(data []byte) (*Node, error) {
	data = bytes.TrimPrefix(data, bom)
	var b builder
	root, err := b.node(KindObject, 1)
	if err != nil {
		return nil, err
	}
	list, err := b.node(KindArray, 1)
	if err != nil {
		return nil, err
	}
	addKid(root, "commands", list)
	add := func(line int, text string) bool {
		n, err := b.node(KindString, line)
		if err != nil {
			return false
		}
		n.Str = text
		addKid(list, "", n)
		return true
	}

	var (
		lineNo  int
		pending strings.Builder // a continued command in progress
		startAt int
		joining bool
		tooLong bool
	)
	flush := func() bool {
		defer func() { pending.Reset(); joining, tooLong = false, false }()
		if !joining || tooLong {
			return true
		}
		return add(startAt, pending.String())
	}
	for raw := range bytes.Lines(data) {
		lineNo++
		text := strings.TrimRight(string(raw), "\r\n")
		if joining {
			cont, more := continued(text)
			if pending.Len()+len(cont) > MaxCommandBytes {
				tooLong = true
			} else if !tooLong {
				pending.WriteByte('\n')
				pending.WriteString(cont)
			}
			if !more && !flush() {
				return root, nil
			}
			continue
		}
		cmd, ok := historyCommand(text)
		if !ok {
			continue
		}
		if len(cmd) > MaxCommandBytes || strings.IndexByte(cmd, 0) >= 0 {
			continue
		}
		if fish(text) {
			if !add(lineNo, unescapeFish(cmd)) {
				return root, nil
			}
			continue
		}
		cont, more := continued(cmd)
		if !more {
			if !add(lineNo, cmd) {
				return root, nil
			}
			continue
		}
		joining, startAt = true, lineNo
		pending.WriteString(cont)
	}
	flush() // a continuation cut off by the end of the file is still a command
	return root, nil
}

// fish reports whether a line is a fish "- cmd:" entry.
func fish(line string) bool { return strings.HasPrefix(line, "- cmd:") }

// historyCommand returns the command text of one history line, or false when the line
// is blank, metadata or malformed.
func historyCommand(line string) (string, bool) {
	if strings.TrimSpace(line) == "" {
		return "", false
	}
	if rest, ok := strings.CutPrefix(line, "- cmd:"); ok {
		rest, ok = strings.CutPrefix(rest, " ")
		if !ok || strings.TrimSpace(rest) == "" {
			return "", false
		}
		return rest, true
	}
	if fishMeta(line) {
		return "", false
	}
	if isTimestampLine(line) {
		return "", false
	}
	if cmd, ok := zshExtended(line); ok {
		if strings.TrimSpace(cmd) == "" {
			return "", false
		}
		return cmd, true
	}
	return line, true
}

// fishMeta reports an indented fish metadata line: "  when: ...", "  paths:" and the
// "    - path" list under it.
func fishMeta(line string) bool {
	if line[0] != ' ' && line[0] != '\t' {
		return false
	}
	t := strings.TrimLeft(line, " \t")
	return strings.HasPrefix(t, "when:") || strings.HasPrefix(t, "paths:") || strings.HasPrefix(t, "- ")
}

// isTimestampLine reports a bash "#1700000000" line.
func isTimestampLine(line string) bool {
	if len(line) < 2 || line[0] != '#' {
		return false
	}
	for i := 1; i < len(line); i++ {
		if line[i] < '0' || line[i] > '9' {
			return false
		}
	}
	return true
}

// zshExtended strips the ": <digits>:<digits>;" prefix of a zsh extended history line.
func zshExtended(line string) (string, bool) {
	rest, ok := strings.CutPrefix(line, ": ")
	if !ok {
		return "", false
	}
	i := digits(rest)
	if i == 0 || i >= len(rest) || rest[i] != ':' {
		return "", false
	}
	rest = rest[i+1:]
	j := digits(rest)
	if j == 0 || j >= len(rest) || rest[j] != ';' {
		return "", false
	}
	return rest[j+1:], true
}

func digits(s string) int {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i
}

// continued reports whether a command line ends in an odd number of backslashes, and
// returns the line without the last one when it does.
func continued(line string) (text string, more bool) {
	n := 0
	for i := len(line) - 1; i >= 0 && line[i] == '\\'; i-- {
		n++
	}
	if n%2 == 1 {
		return line[:len(line)-1], true
	}
	return line, false
}

// unescapeFish reverses fish's history escapes: \\ is a backslash and \n a newline.
func unescapeFish(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			sb.WriteByte(s[i])
			continue
		}
		switch s[i+1] {
		case '\\':
			sb.WriteByte('\\')
			i++
		case 'n':
			sb.WriteByte('\n')
			i++
		default:
			sb.WriteByte('\\')
		}
	}
	return sb.String()
}
