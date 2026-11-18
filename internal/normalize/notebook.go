package normalize

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// NotebookLine maps a TokenHound notebook location (1-based cell, 1-based line in
// the cell's joined source) to the raw line of the .ipynb file, which is what
// gitleaks and TruffleHog report and what the ground truth holds.
func NotebookLine(data []byte, cell, line int) (int, bool) {
	if len(data) == 0 || cell < 1 || line < 1 {
		return 0, false
	}
	w := &nbWalker{dec: json.NewDecoder(bytes.NewReader(data)), data: data, sources: map[int][]srcPiece{}}
	if err := w.value(nil); err != nil {
		return 0, false
	}
	cur := 1
	for _, piece := range w.sources[cell-1] {
		n := strings.Count(piece.text, "\n")
		end := cur + n
		if strings.HasSuffix(piece.text, "\n") {
			end--
		}
		if line >= cur && line <= end {
			return piece.rawLine, true
		}
		cur += n
	}
	return 0, false
}

type srcPiece struct {
	text    string
	rawLine int
}

type nbWalker struct {
	dec     *json.Decoder
	data    []byte
	sources map[int][]srcPiece // 0-based cell -> source strings in order
}

func (w *nbWalker) value(p []string) error {
	tok, err := w.dec.Token()
	if err != nil {
		return err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			for w.dec.More() {
				k, err := w.dec.Token()
				if err != nil {
					return err
				}
				ks, _ := k.(string)
				if err := w.value(append(append([]string(nil), p...), ks)); err != nil {
					return err
				}
			}
			_, err = w.dec.Token()
			return err
		case '[':
			for i := 0; w.dec.More(); i++ {
				if err := w.value(append(append([]string(nil), p...), strconv.Itoa(i))); err != nil {
					return err
				}
			}
			_, err = w.dec.Token()
			return err
		}
	case string:
		// cells[i].source (a string) or cells[i].source[j]
		if len(p) >= 3 && p[0] == "cells" && p[2] == "source" && len(p) <= 4 {
			cell, err := strconv.Atoi(p[1])
			if err == nil {
				// A JSON string holds no raw newline, so its end line is its line.
				raw := bytes.Count(w.data[:w.dec.InputOffset()], []byte("\n")) + 1
				w.sources[cell] = append(w.sources[cell], srcPiece{text: t, rawLine: raw})
			}
		}
	}
	return nil
}
