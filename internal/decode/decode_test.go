package decode

import (
	"context"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/model"
)

func TestPassThrough(t *testing.T) {
	f, ok := Lookup(PassThrough)
	if !ok {
		t.Fatal("passthrough not registered")
	}
	d, err := f(Options{})
	if err != nil {
		t.Fatal(err)
	}
	in := candidate.Chunk{Location: model.Location{Kind: model.LocationFile, Path: "a"}, Data: []byte("x")}
	var got []candidate.Chunk
	d.Decode(context.Background(), in, func(c candidate.Chunk) bool { got = append(got, c); return true })
	if len(got) != 1 || got[0].Location != in.Location || string(got[0].Data) != "x" {
		t.Errorf("Decode emitted %v", got)
	}
}
