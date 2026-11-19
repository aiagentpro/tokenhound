package main

import (
	"bytes"
	"fmt"
	"image/gif"
	"os"
	"path/filepath"
	"time"

	"github.com/aiagentpro/tokenhound/tools/mdcheck"
)

// Demo GIF limits (UX: at most 15 seconds and under 5 MB).
const (
	maxGIFBytes    = 5 << 20
	maxGIFDuration = 15 * time.Second
)

// leakCheck is the AD-3 leak check over the README and the demo tape output log
// (mdcheck.Leaks, shared with tools/launchrender).
func leakCheck(files map[string][]byte) []string { return mdcheck.Leaks(files) }

// leakFiles reads the files the leak check covers: README.md and, when recorded, the
// tape output log.
func leakFiles(root, readme string, page []byte) (map[string][]byte, string) {
	files := map[string][]byte{readme: page}
	data, err := os.ReadFile(filepath.Join(root, demoLog))
	switch {
	case err == nil:
		files[demoLog] = data
	case !os.IsNotExist(err):
		return nil, "cannot read " + demoLog
	}
	return files, ""
}

// checkGIF checks a recorded demo GIF: under 5 MB and at most 15 seconds.
func checkGIF(root string) []string {
	path := filepath.Join(root, demoGIF)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return []string{"cannot read " + demoGIF}
	}
	var errs []string
	if len(data) >= maxGIFBytes {
		errs = append(errs, fmt.Sprintf("%s: %d bytes; it must be under 5 MB", demoGIF, len(data)))
	}
	g, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		return append(errs, demoGIF+": not a readable GIF")
	}
	var d time.Duration
	for _, delay := range g.Delay {
		// Browsers play a delay under 2 hundredths as 10 hundredths.
		if delay < 2 {
			delay = 10
		}
		d += time.Duration(delay) * 10 * time.Millisecond
	}
	if d > maxGIFDuration {
		errs = append(errs, fmt.Sprintf("%s: lasts %s; it must last at most 15s", demoGIF, d))
	}
	return errs
}
