package fs

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/source"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

type nbChunk struct {
	kind model.LocationKind
	path string
	cell int
	data string
}

func scanNB(t *testing.T, files fstest.MapFS, max int64) ([]nbChunk, []model.Warning) {
	t.Helper()
	var chunks []nbChunk
	var warns []model.Warning
	err := newFS(t, source.Spec{Path: "repo", FS: files, MaxBytes: max}).Scan(context.Background(),
		func(c candidate.Chunk) bool {
			chunks = append(chunks, nbChunk{c.Location.Kind, c.Location.Path, c.Location.Cell, string(c.Data)})
			return true
		}, func(w model.Warning) { warns = append(warns, w) })
	if err != nil {
		t.Fatal(err)
	}
	return chunks, warns
}

func TestNotebookCellChunks(t *testing.T) {
	nb := `{"cells":[
		{"cell_type":"code","source":["a = 1\n","b = 2"],"outputs":[{"output_type":"stream","text":["out\n"]}]},
		"odd",
		{"cell_type":"markdown","source":"just text"},
		{"cell_type":"code","source":[],"outputs":[{"output_type":"error","traceback":["\u001b[0;31mtb\u001b[0m"]}]}]}`
	chunks, warns := scanNB(t, fstest.MapFS{"x/NB.IPYNB": {Data: []byte(nb)}, "y.txt": {Data: []byte("t")}}, 0)
	want := []nbChunk{
		{model.LocationNotebook, "x/NB.IPYNB", 1, "a = 1\nb = 2"},
		{model.LocationNotebook, "x/NB.IPYNB", 1, "out\n"},
		{model.LocationNotebook, "x/NB.IPYNB", 3, "just text"},
		{model.LocationNotebook, "x/NB.IPYNB", 4, "tb"},
		{model.LocationFile, "y.txt", 0, "t"},
	}
	if !slices.Equal(chunks, want) || len(warns) != 0 {
		t.Errorf("chunks = %+v warnings = %+v", chunks, warns)
	}
}

func TestNotebookCorruptFallsBackToRawText(t *testing.T) {
	raw := `{"cells":[{"source":"secret-ish text`
	chunks, warns := scanNB(t, fstest.MapFS{"bad.ipynb": {Data: []byte(raw)}}, 0)
	if !slices.Equal(chunks, []nbChunk{{model.LocationFile, "bad.ipynb", 0, raw}}) {
		t.Errorf("chunks = %+v", chunks)
	}
	if want := []model.Warning{{Code: model.CodeNotebookParseFailed, Location: "bad.ipynb", DetailCode: "parse_error"}}; !slices.Equal(warns, want) {
		t.Errorf("warnings = %+v", warns)
	}
}

func TestNotebookSizeRules(t *testing.T) {
	img := strings.Repeat("A", 300)
	big := `{"cells":[{"source":"keep"},{"outputs":[{"data":{"image/png":"` + img + `","text/plain":"p"}}]}]}`
	// 300 bytes of image against a 64 byte limit: fine, nothing retained is over it.
	chunks, warns := scanNB(t, fstest.MapFS{"i.ipynb": {Data: []byte(big)}}, 64)
	if len(chunks) != 2 || len(warns) != 0 {
		t.Errorf("image notebook: chunks = %+v warnings = %+v", chunks, warns)
	}
	// Above 8x the limit the raw file is skipped.
	chunks, warns = scanNB(t, fstest.MapFS{"i.ipynb": {Data: []byte(big)}}, 20)
	if len(chunks) != 0 || len(warns) != 1 || warns[0].Code != model.CodeFileTooLarge || warns[0].DetailCode != source.DetailSizeLimit {
		t.Errorf("raw cap: chunks = %+v warnings = %+v", chunks, warns)
	}
	// Retained text over the limit: the rest is dropped with one warning.
	text := `{"cells":[{"source":"12345678"},{"source":"abcdefgh"}]}`
	chunks, warns = scanNB(t, fstest.MapFS{"t.ipynb": {Data: []byte(text)}}, 10)
	if len(chunks) != 1 || chunks[0].data != "12345678" || len(warns) != 1 || warns[0].Code != model.CodeFileTooLarge {
		t.Errorf("text cap: chunks = %+v warnings = %+v", chunks, warns)
	}
}
