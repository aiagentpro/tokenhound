package main

import (
	"bytes"
	"context"
	"fmt"
	"image/gif"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// Demo GIF limits (UX: at most 15 seconds and under 5 MB).
const (
	maxGIFBytes    = 5 << 20
	maxGIFDuration = 15 * time.Second
)

// leakCheck is the AD-3 leak check over the README and the demo tape output log: it
// scans each with the embedded registry, verification off, test keys and inline
// allow markers included, and reports every key-shaped match by file, line and
// detector, never by its text. Only redacted forms such as "sk-pro...a1b2 (51)" may
// appear, and the registry patterns never match those.
func leakCheck(files map[string][]byte) []string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	var errs []string
	for _, n := range names {
		res, err := tokenhound.Scan(context.Background(), tokenhound.Options{
			Sources:         []tokenhound.Source{tokenhound.Reader(n, bytes.NewReader(files[n]))},
			IncludeTestKeys: true,
			NoInlineAllow:   true,
			Deterministic:   true,
			Verify:          tokenhound.VerifyOptions{Disabled: true},
		})
		if err != nil {
			errs = append(errs, n+": leak check: the scan could not start")
			continue
		}
		for f := range res.Findings {
			for _, loc := range f.Locations {
				errs = append(errs, fmt.Sprintf("%s:%d: key-shaped string (%s); only the redacted form may appear", n, loc.Line, f.Detector))
			}
		}
	}
	slices.Sort(errs)
	return errs
}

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
