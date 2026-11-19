package social

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestRegisterAndRender(t *testing.T) {
	t.Cleanup(func() { renderer = nil })
	if err := Render(io.Discard, "h", "f"); !errors.Is(err, ErrNoRenderer) {
		t.Fatalf("no renderer: err = %v", err)
	}
	Register(func(w io.Writer, headline, footer string) error {
		_, err := io.WriteString(w, headline+"|"+footer)
		return err
	})
	var buf bytes.Buffer
	if err := Render(&buf, "h", "f"); err != nil || buf.String() != "h|f" {
		t.Fatalf("Render = %q, %v", buf.String(), err)
	}
}
