package parse

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"math"
)

// DefaultMaxLine is the line limit used when ScanJSONL gets a limit of zero or less
// (10 MiB).
const DefaultMaxLine = 10 << 20

// JSONLResult counts what ScanJSONL skipped.
type JSONLResult struct {
	// Malformed is the number of lines that were not valid JSON.
	Malformed int
	// TooLong is the number of lines longer than the line limit.
	TooLong int
}

// ScanJSONL reads r line by line and parses each non-empty line as one JSON value.
// fn gets the 1-based file line of the record and its root; it returns false to stop.
// A line longer than maxLine bytes is skipped without being held in memory, and a line
// that is not valid JSON is skipped; both are counted in the result. Nothing but the
// current line is buffered. err is non-nil only when reading r fails.
func ScanJSONL(r io.Reader, maxLine int64, fn func(line int, root *Node) bool) (JSONLResult, error) {
	var res JSONLResult
	if maxLine <= 0 {
		maxLine = DefaultMaxLine
	}
	maxLine = min(maxLine, math.MaxInt64-2) // maxLine+1 below cannot overflow
	br := bufio.NewReaderSize(r, 64<<10)
	var (
		buf     []byte
		line    = 1
		tooLong bool
	)
	flush := func() bool {
		defer func() { buf, tooLong = buf[:0], false }()
		if tooLong {
			res.TooLong++
			return true
		}
		rec := bytes.TrimSpace(buf)
		if len(rec) == 0 {
			return true
		}
		root, err := ParseJSON(rec)
		if err != nil {
			res.Malformed++
			return true
		}
		return fn(line, root)
	}
	for {
		chunk, err := br.ReadSlice('\n')
		if len(chunk) > 0 && !tooLong {
			if int64(len(buf))+int64(len(chunk)) > maxLine+1 { // +1: the newline itself
				tooLong = true
				buf = buf[:0]
			} else {
				buf = append(buf, chunk...)
			}
		}
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case err == nil:
			if !flush() {
				return res, nil
			}
			line++
		case errors.Is(err, io.EOF):
			if len(buf) > 0 || tooLong {
				flush()
			}
			return res, nil
		default:
			return res, err
		}
	}
}
