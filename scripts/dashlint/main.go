// Command dashlint fails on em dash, en dash and ellipsis characters in tracked text
// files. It reports each hit as "file:line: forbidden character U+2014" and exits 1.
//
// With no arguments it scans the output of `git ls-files`; with arguments it scans
// those files instead. Binary files (a NUL byte in the first 8000 bytes) and
// directories (submodule gitlinks, symlinks to directories) are skipped. Line numbers
// count LF, CRLF and a lone CR as one line break each.
//
// Usage: go run ./scripts/dashlint [file ...]
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// forbidden lists the code points that may not appear in any tracked file.
var forbidden = map[rune]bool{
	'\u2013': true, // en dash
	'\u2014': true, // em dash
	'\u2026': true, // horizontal ellipsis
}

// sniffLen matches git's binary detection window.
const sniffLen = 8000

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	files := args
	if len(files) == 0 {
		var err error
		files, err = gitFiles()
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "dashlint: cannot list tracked files: git ls-files failed")
			return 2
		}
	}
	hits := 0
	for _, name := range files {
		if fi, err := os.Stat(name); err == nil && fi.IsDir() {
			continue
		}
		f, err := os.Open(name)
		if err != nil {
			// A tracked file deleted in the working tree is not an error.
			if os.IsNotExist(err) {
				continue
			}
			_, _ = fmt.Fprintf(stderr, "dashlint: %s: cannot open\n", filepath.ToSlash(name))
			return 2
		}
		n, err := scan(filepath.ToSlash(name), f, stdout)
		_ = f.Close()
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "dashlint: %s: read failed\n", filepath.ToSlash(name))
			return 2
		}
		hits += n
	}
	if hits > 0 {
		_, _ = fmt.Fprintf(stderr, "dashlint: %d forbidden character(s); use '-', '--' or '...' instead\n", hits)
		return 1
	}
	return 0
}

// gitFiles returns the tracked files of the repository in the current directory.
func gitFiles() ([]string, error) {
	out, err := exec.Command("git", "ls-files", "-z").Output()
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files, nil
}

// scan reports every forbidden character in r as "name:line: forbidden character U+XXXX"
// and returns the number of hits. Binary content is skipped.
func scan(name string, r io.Reader, w io.Writer) (int, error) {
	br := bufio.NewReaderSize(r, 64*1024)
	head, err := br.Peek(sniffLen)
	if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
		return 0, err
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return 0, nil
	}
	hits := 0
	line := 1
	prevCR := false
	for {
		c, _, err := br.ReadRune()
		if err == io.EOF {
			return hits, nil
		}
		if err != nil {
			return hits, err
		}
		switch c {
		case '\r':
			line++
			prevCR = true
			continue
		case '\n':
			if !prevCR {
				line++
			}
			prevCR = false
			continue
		}
		prevCR = false
		if forbidden[c] {
			if _, err := fmt.Fprintf(w, "%s:%d: forbidden character U+%04X\n", name, line, c); err != nil {
				return hits, err
			}
			hits++
		}
	}
}
