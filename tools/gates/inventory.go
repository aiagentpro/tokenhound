package main

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Golden files of the inventory gate (NFR8): every provider pattern (detector id) has
// a line in the registry detection golden, and every surface is named by a finding of
// an engine surface golden.
const (
	detectGolden   = "internal/registry/testdata/detect.golden"
	surfaceGoldens = "internal/engine/testdata/surfaces-*.golden"
)

var surfaceRef = regexp.MustCompile(`\bsurface=([a-z0-9][a-z0-9-]*)`)

// GoldenInventory fails when a detector id has no line in detect.golden or a surface
// id appears in no surfaces-*.golden, naming each missing one.
func GoldenInventory(root string, detectors, surfaces []string) Result {
	r := Result{Gate: "golden-inventory", Threshold: "every provider pattern and surface has a golden test"}
	have := map[string]bool{}
	var missing []string
	if f, err := os.Open(filepath.Join(root, filepath.FromSlash(detectGolden))); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			have["detector:"+strings.Fields(line)[0]] = true
		}
		_ = f.Close()
	} else {
		missing = append(missing, detectGolden+" (file)")
	}
	files, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(surfaceGoldens)))
	if len(files) == 0 {
		missing = append(missing, surfaceGoldens+" (files)")
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		for _, m := range surfaceRef.FindAllStringSubmatch(string(data), -1) {
			have["surface:"+m[1]] = true
		}
	}
	for _, id := range detectors {
		if !have["detector:"+id] {
			missing = append(missing, "provider pattern "+id)
		}
	}
	for _, id := range surfaces {
		if !have["surface:"+id] {
			missing = append(missing, "surface "+id)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		r.Status, r.Value = StatusFail, "no golden for "+strings.Join(missing, ", ")
		return r
	}
	r.Status = StatusPass
	r.Value = strconv.Itoa(len(detectors)) + " provider patterns and " + strconv.Itoa(len(surfaces)) + " surfaces, each with a golden"
	return r
}
