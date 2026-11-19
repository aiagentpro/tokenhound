//go:build !benchmark

// A benchmark build (-tags benchmark) has no real verify transport, so these tests
// of it run in default builds only.

package verify

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

// TestLiveDeadlineCutsHangingCall: a provider that never answers is cut at the verify
// deadline, long before the per-call timeout, and reported unknown / deadline.
func TestLiveDeadlineCutsHangingCall(t *testing.T) {
	reg := embeddedReg(t)
	release := make(chan struct{})
	defer close(release)
	hang := func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}
	start := time.Now()
	h := newHarness(t, reg, hang, func(o *Options) {
		o.Timeout = 30 * time.Second
		o.Deadline = start.Add(300 * time.Millisecond)
	}, openaiHost)
	got := h.v.Verify(context.Background(), openaiCand(t, reg))
	if got.Status != model.StatusUnknown || got.StatusReason != ReasonDeadline || got.Verified {
		t.Errorf("got %s %q %v, want unknown deadline", got.Status, got.StatusReason, got.Verified)
	}
	if el := time.Since(start); el > 5*time.Second {
		t.Errorf("verify took %v, want it cut at the deadline", el)
	}
}

// TestLiveDeadlinePassed: after the deadline no call is made at all.
func TestLiveDeadlinePassed(t *testing.T) {
	reg := embeddedReg(t)
	h := newHarness(t, reg, status(200), func(o *Options) {
		o.Deadline = time.Now().Add(-time.Second)
	}, openaiHost)
	got := h.v.Verify(context.Background(), openaiCand(t, reg))
	if got.Status != model.StatusUnknown || got.StatusReason != ReasonDeadline {
		t.Errorf("got %s %q, want unknown deadline", got.Status, got.StatusReason)
	}
	if n := len(h.rec.Requests()); n != 0 {
		t.Errorf("%d requests after the deadline, want 0", n)
	}
}

// TestLiveDeadlineNotReached: a call that answers before the deadline keeps its
// result, and a cancelled parent context is not reported as the deadline.
func TestLiveDeadlineNotReached(t *testing.T) {
	reg := embeddedReg(t)
	h := newHarness(t, reg, status(200), func(o *Options) {
		o.Deadline = time.Now().Add(time.Minute)
	}, openaiHost)
	got := h.v.Verify(context.Background(), openaiCand(t, reg))
	if got.Status != model.StatusLive || !got.Verified {
		t.Errorf("got %s %q, want live", got.Status, got.StatusReason)
	}

	h = newHarness(t, reg, status(200), func(o *Options) {
		o.Deadline = time.Now().Add(-time.Second)
	}, openaiHost)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got = h.v.Verify(ctx, openaiCand(t, reg))
	if got.StatusReason == ReasonDeadline {
		t.Errorf("cancelled scan reported as deadline")
	}
}
