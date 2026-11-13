package parse

import (
	"bytes"
	"strings"
)

// ParseDotenv parses a dotenv file: KEY=value lines (optionally after "export "),
// # comments and blank lines. Values may be double quoted (with \n, \r, \t, \" and
// \\ escapes, and spanning lines), single quoted (literal, spanning lines) or bare
// (trimmed, ending at a " #" comment). The result is one object of strings. A line
// that is not a comment or an assignment is malformed.
func ParseDotenv(data []byte) (*Node, error) {
	data = bytes.TrimPrefix(data, bom)
	var b builder
	root, err := b.node(KindObject, 1)
	if err != nil {
		return nil, err
	}
	s := string(data)
	line := 1
	for len(s) > 0 {
		var row string
		row, s, _ = strings.Cut(s, "\n")
		rowLine := line
		line++
		text := strings.TrimSpace(row)
		if text == "" || text[0] == '#' {
			continue
		}
		text = strings.TrimSpace(strings.TrimPrefix(text, "export "))
		eq := strings.IndexByte(text, '=')
		if eq <= 0 {
			return nil, ErrParse
		}
		key := strings.TrimSpace(text[:eq])
		if !validEnvKey(key) {
			return nil, ErrParse
		}
		rest := strings.TrimLeft(text[eq+1:], " \t")
		var val string
		switch {
		case strings.HasPrefix(rest, `"`) || strings.HasPrefix(rest, "'"):
			q := rest[0]
			// A quoted value may continue on later lines until its closing quote. The
			// remaining text is scanned once, so an unterminated quote is linear.
			full := rest[1:]
			end := closingQuote(full, q)
			if end < 0 {
				full += "\n" + s
				end = closingQuote(full, q)
				if end < 0 {
					return nil, ErrParse
				}
				val = strings.ReplaceAll(full[:end], "\r\n", "\n")
				line += strings.Count(val, "\n")
				tail := full[end+1:]
				var more string
				more, s, _ = strings.Cut(tail, "\n")
				full = strings.TrimSuffix(more, "\r")
			} else {
				val = full[:end]
				full = full[end+1:]
			}
			if after := strings.TrimSpace(full); after != "" && after[0] != '#' {
				return nil, ErrParse
			}
			if q == '"' {
				val = unescapeDotenv(val)
			}
		default:
			if i := strings.Index(rest, " #"); i >= 0 {
				rest = rest[:i]
			}
			val = strings.TrimSpace(rest)
		}
		n, err := b.node(KindString, rowLine)
		if err != nil {
			return nil, err
		}
		n.Str = val
		addKid(root, key, n)
	}
	return root, nil
}

func validEnvKey(k string) bool {
	if k == "" {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '.' || c == '-' || i > 0 && c >= '0' && c <= '9' {
			continue
		}
		return false
	}
	return true
}

// closingQuote returns the index of the first unescaped q in s (backslash escapes
// only apply to double quotes), or -1.
func closingQuote(s string, q byte) int {
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && q == '"':
			i++
		case s[i] == q:
			return i
		}
	}
	return -1
}

func unescapeDotenv(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			sb.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n':
			sb.WriteByte('\n')
		case 'r':
			sb.WriteByte('\r')
		case 't':
			sb.WriteByte('\t')
		case '"', '\\':
			sb.WriteByte(s[i])
		default:
			sb.WriteByte('\\')
			sb.WriteByte(s[i])
		}
	}
	return sb.String()
}
