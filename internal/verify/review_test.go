package verify

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

func TestOncePanicReleasesWaiters(t *testing.T) {
	l := &live{cache: map[string]*flight{}}
	got := l.once(context.Background(), "id", func() result { panic("boom") })
	if got.status != model.StatusUnknown || got.reason != ReasonNetworkError {
		t.Fatalf("panic result = %+v", got)
	}
	again := l.once(context.Background(), "id", func() result { t.Fatal("must be cached"); return result{} })
	if again.reason != ReasonNetworkError {
		t.Fatalf("cached = %+v", again)
	}
}

func TestOnceCancelledNotCached(t *testing.T) {
	l := &live{cache: map[string]*flight{}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	l.once(ctx, "id", func() result { return failure(ctx.Err()) })
	if _, ok := l.cache["id"]; ok {
		t.Fatal("cancelled result was cached")
	}
}

func TestOnceWaiterHonoursContext(t *testing.T) {
	l := &live{cache: map[string]*flight{"id": {done: make(chan struct{})}}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if got := l.once(ctx, "id", nil); got.status != model.StatusUnknown {
		t.Fatalf("got %+v", got)
	}
}

func TestRetryAfterZeroFloors(t *testing.T) {
	h := http.Header{"Retry-After": {"0"}}
	if got := backoff(0, retryAfter(h)); got < backoffBase {
		t.Fatalf("backoff %v below base", got)
	}
	h.Set("Retry-After", strconv.Itoa(1<<40))
	if got := retryAfter(h); got != backoffCap {
		t.Fatalf("huge Retry-After = %v", got)
	}
}

func TestEvidenceItemsCapped(t *testing.T) {
	var arr []any
	for i := 0; i < 100; i++ {
		arr = append(arr, "s"+strconv.Itoa(i))
	}
	if got := scopesOf(arr, nil); len(got) != maxEvidenceItems {
		t.Fatalf("scopes = %d", len(got))
	}
	m := map[string]any{}
	for i := 0; i < 100; i++ {
		m["k"+strconv.Itoa(i)] = "v"
	}
	if got := limitsOf(nil, m, nil); len(got) != maxEvidenceItems {
		t.Fatalf("limits = %d", len(got))
	}
}
