package gitx

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"
)

// Entry is the added lines of one file in one commit, or in the index.
type Entry struct {
	// Commit, Author and Date describe the commit; they are empty for staged entries.
	// Author is the name only, never the email. Date is UTC.
	Commit string
	Author string
	Date   time.Time
	// Path is the post-image path with forward slashes, relative to the scan directory.
	Path string
	// Data is the post-image of the file with every line that was not added replaced by
	// an empty line, so line k of Data is line k of the file. Nil when TooLarge.
	Data []byte
	// TooLarge is set when Data would exceed the size limit.
	TooLarge bool
}

// DefaultMaxBytes is the per-file limit used when none is given (10 MiB).
const DefaultMaxBytes = 10 << 20

const (
	// logFormat is the header line git log prints before each commit's diff: a record
	// separator, the full id, the author date (ISO 8601) and the author name, with unit
	// separators between them.
	logFormat = "%x1e%H%x1f%aI%x1f%an"
	recSep    = 0x1e
	unitSep   = "\x1f"
	// minLineCap is the shortest line cap, so header lines survive a tiny file limit.
	minLineCap = 4096
	// maxNumber bounds a line number or count read from a hunk header.
	maxNumber = 1 << 40
)

// errStopped is returned inside the parser when the consumer asked to stop.
var errStopped = errors.New("gitx: stopped")

// parseDiff reads unified diff text (git log -p with logFormat when withLog, or git
// diff otherwise) and calls fn once per file that has added lines. Hunks are consumed
// by their header counts, so file content that looks like diff syntax is never
// mistaken for it.
func parseDiff(r io.Reader, maxBytes int64, withLog bool, fn func(Entry) bool) error {
	return parseDiffCommits(r, maxBytes, withLog, nil, fn)
}

// parseDiffCommits is parseDiff that also calls onCommit (when not nil) once per
// commit header it reads, including commits that add no lines.
func parseDiffCommits(r io.Reader, maxBytes int64, withLog bool, onCommit func(), fn func(Entry) bool) error {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	br, ok := r.(*bufio.Reader)
	if !ok {
		br = bufio.NewReaderSize(r, 64<<10)
	}
	p := &parser{limit: maxBytes, withLog: withLog, fn: fn, onCommit: onCommit}
	// A line is kept up to the file limit (and always long enough for a header line),
	// so one huge line cannot grow memory; the limit check itself is in add.
	lineMax := min(max(maxBytes+2, minLineCap), 1<<30)
	for {
		line, over, err := readLine(br, int(lineMax), &p.lineBuf)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return p.flush()
			}
			return err
		}
		if err := p.line(line, over); err != nil {
			return err
		}
	}
}

type parser struct {
	limit   int64
	withLog bool
	fn      func(Entry) bool
	// onCommit is called for each commit header; nil outside history scans.
	onCommit func()
	lineBuf  []byte

	commit, author string
	date           time.Time

	inFile   bool
	path     string
	buf      []byte
	cur      int64 // number of the last post-image line written to buf
	tooLarge bool
	oldRem   int64
	newRem   int64
	newLine  int64
}

// line handles one line of diff text. over means the line was longer than the cap and
// line holds only its start.
func (p *parser) line(line []byte, over bool) error {
	if p.oldRem > 0 || p.newRem > 0 {
		switch {
		case len(line) > 0 && line[0] == '+' && p.newRem > 0:
			p.newRem--
			p.newLine++
			p.add(line[1:], over)
			return nil
		case len(line) > 0 && line[0] == '-' && p.oldRem > 0:
			p.oldRem--
			return nil
		case len(line) > 0 && line[0] == ' ' && p.oldRem > 0 && p.newRem > 0:
			// Context line (from diff.interHunkContext or similar): not added, but
			// it still advances both sides.
			p.oldRem--
			p.newRem--
			p.newLine++
			return nil
		case len(line) > 0 && line[0] == '\\':
			return nil
		}
		// Not what the hunk header promised: leave the hunk and read it as a header.
		p.oldRem, p.newRem = 0, 0
	}
	switch {
	case p.withLog && len(line) > 0 && line[0] == recSep:
		if err := p.flush(); err != nil {
			return err
		}
		p.header(string(line[1:]))
	case bytes.HasPrefix(line, []byte("diff --git ")):
		if err := p.flush(); err != nil {
			return err
		}
		p.inFile = true
	case p.inFile && !over && bytes.HasPrefix(line, []byte("+++ ")):
		p.path = postImagePath(string(line[4:]))
	case p.inFile && !over && bytes.HasPrefix(line, []byte("@@ ")):
		p.hunk(string(line))
	}
	return nil
}

// header reads a commit header line.
func (p *parser) header(s string) {
	p.commit, p.author, p.date = "", "", time.Time{}
	parts := strings.SplitN(s, unitSep, 3)
	if len(parts) != 3 || !isHex(parts[0], 40, 64) {
		return
	}
	p.commit, p.author = parts[0], parts[2]
	if p.onCommit != nil {
		p.onCommit()
	}
	if t, err := time.Parse(time.RFC3339, parts[1]); err == nil {
		p.date = t.UTC().Truncate(time.Second)
	}
}

// hunk reads "@@ -a,b +c,d @@".
func (p *parser) hunk(s string) {
	f := strings.Fields(s)
	if len(f) < 3 || !strings.HasPrefix(f[1], "-") || !strings.HasPrefix(f[2], "+") {
		return
	}
	_, oldN, ok1 := parseRange(f[1][1:])
	newStart, newN, ok2 := parseRange(f[2][1:])
	if !ok1 || !ok2 {
		return
	}
	p.oldRem, p.newRem, p.newLine = oldN, newN, newStart-1
}

// parseRange reads "start" or "start,count".
func parseRange(s string) (start, count int64, ok bool) {
	a, b, hasCount := strings.Cut(s, ",")
	start, err := strconv.ParseInt(a, 10, 64)
	if err != nil || start < 0 || start > maxNumber {
		return 0, 0, false
	}
	count = 1
	if hasCount {
		count, err = strconv.ParseInt(b, 10, 64)
		if err != nil || count < 0 || count > maxNumber {
			return 0, 0, false
		}
	}
	return start, count, true
}

// add appends one added line (post-image line p.newLine) to the file buffer.
func (p *parser) add(content []byte, over bool) {
	if p.tooLarge || p.path == "" {
		return
	}
	gaps := p.newLine - 1 - p.cur
	if over || gaps < 0 || gaps > p.limit || int64(len(p.buf))+gaps+int64(len(content))+1 > p.limit {
		p.tooLarge, p.buf = true, nil
		return
	}
	for range gaps {
		p.buf = append(p.buf, '\n')
	}
	p.buf = append(p.buf, content...)
	p.buf = append(p.buf, '\n')
	p.cur = p.newLine
}

// flush emits the file being read, if it has added lines, and resets the file state.
func (p *parser) flush() error {
	defer func() {
		p.inFile, p.path, p.buf, p.cur, p.tooLarge = false, "", nil, 0, false
		p.oldRem, p.newRem, p.newLine = 0, 0, 0
	}()
	if !p.inFile || p.path == "" || (p.cur == 0 && !p.tooLarge) {
		return nil
	}
	if p.withLog && p.commit == "" {
		return nil
	}
	e := Entry{Commit: p.commit, Author: p.author, Date: p.date, Path: p.path, TooLarge: p.tooLarge}
	if !p.tooLarge {
		e.Data = p.buf
	}
	if !p.fn(e) {
		return errStopped
	}
	return nil
}

// postImagePath turns the text after "+++ " into a slash path, or "" for a deleted file
// (/dev/null) or an unexpected prefix.
func postImagePath(s string) string {
	if s == "/dev/null" {
		return ""
	}
	if strings.HasPrefix(s, `"`) {
		u, err := strconv.Unquote(s)
		if err != nil {
			return ""
		}
		s = u
	} else {
		s = strings.TrimSuffix(s, "\t") // git appends a tab after names that hold spaces
	}
	p, ok := strings.CutPrefix(s, "b/")
	if !ok || p == "" {
		return ""
	}
	return p
}

// readLine reads one line without its newline. At most max bytes are kept; a longer
// line is read to its end and reported with over set. buf is reused between calls.
func readLine(r *bufio.Reader, limit int, buf *[]byte) (line []byte, over bool, err error) {
	b := (*buf)[:0]
	read := false
	for {
		frag, e := r.ReadSlice('\n')
		if len(frag) > 0 {
			read = true
			room := limit - len(b)
			if len(frag) <= room {
				b = append(b, frag...)
			} else {
				if room > 0 {
					b = append(b, frag[:room]...)
				}
				over = true
			}
		}
		if errors.Is(e, bufio.ErrBufferFull) {
			continue
		}
		if e != nil && !errors.Is(e, io.EOF) {
			return nil, false, e
		}
		if e != nil && !read {
			return nil, false, io.EOF
		}
		break
	}
	*buf = b
	if n := len(b); n > 0 && b[n-1] == '\n' {
		b = b[:n-1]
	}
	return b, over, nil
}
