package netxtest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestHangAbortsInsteadOfAnswering: Hang never returns normally (which would send an
// empty 200 that can race back to a client that just timed out, issue #79); it
// aborts on release and on a cancelled request alike, writing nothing.
func TestHangAbortsInsteadOfAnswering(t *testing.T) {
	released := make(chan struct{})
	close(released)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	cases := map[string]struct {
		release <-chan struct{}
		ctx     context.Context
	}{
		"released":         {released, context.Background()},
		"client went away": {nil, canceled},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(c.ctx, http.MethodGet, "https://api.example.test/", nil)
			defer func() {
				err, _ := recover().(error)
				if !errors.Is(err, http.ErrAbortHandler) {
					t.Fatalf("recovered %v, want http.ErrAbortHandler", err)
				}
				if rec.Body.Len() != 0 || len(rec.Header()) != 0 || rec.Flushed {
					t.Errorf("handler wrote a response: body %q header %v", rec.Body.String(), rec.Header())
				}
			}()
			Hang(c.release)(rec, req)
			t.Fatal("Hang returned normally")
		})
	}
}
