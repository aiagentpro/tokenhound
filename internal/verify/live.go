package verify

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Defaults and limits of the live adapter.
const (
	defaultTimeout        = 10 * time.Second
	defaultMaxConcurrency = 8
	// maxRetries is the number of retries after a 429 (so at most 4 requests).
	maxRetries  = 3
	backoffBase = 500 * time.Millisecond
	backoffCap  = 30 * time.Second
	userAgent   = "tokenhound-verify"
)

func init() {
	Register(Live, newLive)
}

// live verifies keys with one read-only request per credential.
type live struct {
	reg     *registry.Registry
	client  *netx.Client
	timeout time.Duration
	// deadline ends all verification (zero: none).
	deadline time.Time
	clock    func() time.Time
	sleep    func(context.Context, time.Duration) error
	sem      chan struct{}

	mu      sync.Mutex
	buckets map[string]*bucket
	cache   map[string]*flight
}

// flight is the cached (or in-flight) result for one finding id. It holds no key
// material.
type flight struct {
	done chan struct{}
	res  result
}

// result is the verify-owned part of a Finding.
type result struct {
	status   model.Status
	reason   string
	verified bool
	evidence *model.VerifyEvidence
}

func newLive(o Options) (Verifier, error) {
	reg := o.Registry
	if reg == nil {
		var err error
		if reg, _, err = registry.Default(); err != nil || reg == nil {
			return nil, errors.New("verify: registry unavailable")
		}
	}
	allow, err := netx.NewAllowlist(allowPatterns(reg, o.AllowHosts)...)
	if err != nil {
		return nil, err
	}
	l := &live{
		reg:      reg,
		timeout:  o.Timeout,
		deadline: o.Deadline,
		clock:    o.Clock,
		sleep:    o.Sleeper,
		buckets:  map[string]*bucket{},
		cache:    map[string]*flight{},
	}
	if l.timeout <= 0 {
		l.timeout = defaultTimeout
	}
	if l.clock == nil {
		l.clock = time.Now
	}
	if l.sleep == nil {
		l.sleep = realSleep
	}
	n := o.MaxConcurrency
	if n <= 0 {
		n = defaultMaxConcurrency
	}
	l.sem = make(chan struct{}, n)
	cfg := o.Network
	cfg.Timeout = l.timeout
	if l.client, err = netx.New(netx.PurposeVerify, cfg, allow); err != nil {
		return nil, err
	}
	if err := benchHook(l.client, reg); err != nil {
		return nil, err
	}
	return l, nil
}

// allowPatterns lists the host patterns of every provider and pattern verify block,
// then the extra hosts that are valid netx patterns.
func allowPatterns(reg *registry.Registry, extra []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, p := range reg.Providers() {
		if p.Verify != nil {
			for _, h := range p.Verify.HostPatterns() {
				add(h)
			}
		}
		for _, pt := range p.Patterns {
			if pt.Verify != nil {
				for _, h := range pt.Verify.HostPatterns() {
					add(h)
				}
			}
		}
	}
	for _, h := range extra {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" || seen[h] {
			continue
		}
		if _, err := netx.NewAllowlist(h); err == nil {
			add(h)
		}
	}
	return out
}

// Verify turns a Candidate into a Finding. Skips make no call: suppressed, unpaired,
// no_verify_spec, in that order. Otherwise one read-only request is sent per finding
// id and the result is cached for the life of the verifier.
func (l *live) Verify(ctx context.Context, c candidate.Candidate) model.Finding {
	f := c.Finding
	f.Status, f.StatusReason, f.Verified, f.VerifyEvidence = model.StatusNotVerified, "", false, nil
	switch {
	case f.Suppressed:
		f.StatusReason = ReasonSuppressed
		return f
	case c.Unpaired:
		f.StatusReason = ReasonUnpaired
		return f
	}
	provider, v := l.specFor(f)
	if v == nil {
		f.StatusReason = ReasonNoVerifySpec
		return f
	}
	vctx := ctx
	if !l.deadline.IsZero() {
		var cancel context.CancelFunc
		vctx, cancel = context.WithDeadline(ctx, l.deadline)
		defer cancel()
		if vctx.Err() != nil && ctx.Err() == nil {
			f.Status, f.StatusReason = model.StatusUnknown, ReasonDeadline
			return f
		}
	}
	res := l.once(vctx, f.ID, func() result { return l.check(vctx, provider, v, c) })
	// A call the verify deadline cut short is reported as such, not as a timeout or
	// network error of the provider.
	if !res.verified && ctx.Err() == nil && errors.Is(vctx.Err(), context.DeadlineExceeded) {
		res = result{status: model.StatusUnknown, reason: ReasonDeadline}
	}
	f.Status, f.StatusReason, f.Verified, f.VerifyEvidence = res.status, res.reason, res.verified, res.evidence
	slog.Debug("verify", "provider", provider, "status", string(res.status), "reason", res.reason)
	return f
}

// specFor returns the provider id and the verify block that applies to the finding's
// detector (the pattern block first), or nil.
func (l *live) specFor(f model.Finding) (string, *registry.Verify) {
	provider, pattern := f.Provider, ""
	if d, ok := l.reg.Detector(f.Detector); ok {
		provider, pattern = d.Provider, d.Pattern.Name
	}
	p, ok := l.reg.Provider(provider)
	if !ok {
		return "", nil
	}
	v := p.VerifyFor(pattern)
	if v == nil {
		return "", nil
	}
	return p.ID, v
}

// once runs fn once per id: concurrent and later callers share the result. A waiter
// stops waiting when its own context ends. A result produced under a cancelled context
// is not cached, and a panic in fn still releases the waiters.
func (l *live) once(ctx context.Context, id string, fn func() result) (out result) {
	l.mu.Lock()
	if fl, ok := l.cache[id]; ok {
		l.mu.Unlock()
		select {
		case <-fl.done:
			return fl.res
		case <-ctx.Done():
			return failure(ctx.Err())
		}
	}
	fl := &flight{done: make(chan struct{})}
	l.cache[id] = fl
	l.mu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			fl.res = result{status: model.StatusUnknown, reason: ReasonNetworkError}
		}
		if ctx.Err() != nil {
			l.mu.Lock()
			delete(l.cache, id)
			l.mu.Unlock()
		}
		out = fl.res
		close(fl.done)
	}()
	fl.res = fn()
	return fl.res
}

// check builds and sends the request, retrying 429, and maps the response.
func (l *live) check(ctx context.Context, provider string, v *registry.Verify, c candidate.Candidate) result {
	unexpected := result{status: model.StatusUnknown, reason: ReasonUnexpectedResponse}
	cr := credentialOf(c)
	if !readOnly(v) || !supportedScheme(v.Auth) {
		return unexpected
	}
	target, ok := v.Expand(cr.parts)
	if !ok {
		return unexpected
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return unexpected
	}
	secrets := make([]string, 0, len(c.Parts)+1)
	for _, p := range c.Parts {
		secrets = append(secrets, p.Key.Reveal())
	}
	if len(secrets) == 0 {
		secrets = append(secrets, cr.key)
	}
	b := l.bucketFor(provider, v)
	for attempt := 0; ; attempt++ {
		if err := b.wait(ctx, l.clock, l.sleep); err != nil {
			return failure(err)
		}
		out, res, done := l.attempt(ctx, v, u, cr, secrets)
		if done {
			return res
		}
		if attempt >= maxRetries {
			return result{status: model.StatusRateLimited, reason: ReasonRateLimited}
		}
		if err := l.sleep(ctx, backoff(attempt, out.retryAfter)); err != nil {
			return failure(err)
		}
	}
}

// readOnly reports whether the block's method is allowed: GET, HEAD, or POST only
// when the registry marks it read_only. No request ever carries a body.
func readOnly(v *registry.Verify) bool {
	switch strings.ToUpper(v.Method) {
	case http.MethodGet, http.MethodHead:
		return true
	case http.MethodPost:
		return v.ReadOnly
	}
	return false
}

// credentialOf reveals the key and parts for the auth scheme.
func credentialOf(c candidate.Candidate) credential {
	cr := credential{key: c.Key.Reveal(), parts: map[string]string{}}
	for _, p := range c.Parts {
		cr.parts[p.Name] = p.Key.Reveal()
	}
	return cr
}

// outcome is what one attempt learned beyond the result.
type outcome struct {
	retryAfter time.Duration // -1 when absent
}

// attempt sends one request. done is false only for a 429 (retry).
func (l *live) attempt(ctx context.Context, v *registry.Verify, u *url.URL, cr credential, secrets []string) (outcome, result, bool) {
	select {
	case l.sem <- struct{}{}:
		defer func() { <-l.sem }()
	case <-ctx.Done():
		return outcome{}, failure(ctx.Err()), true
	}
	actx, cancel := context.WithTimeout(ctx, l.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(actx, strings.ToUpper(v.Method), u.String(), nil)
	if err != nil {
		return outcome{}, result{status: model.StatusUnknown, reason: ReasonUnexpectedResponse}, true
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	for k, val := range v.Headers {
		req.Header.Set(k, val)
	}
	if !applyAuth(req, v.Auth, cr, l.clock()) {
		return outcome{}, result{status: model.StatusUnknown, reason: ReasonUnexpectedResponse}, true
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return outcome{}, failure(err), true
	}
	defer func() { _ = resp.Body.Close() }()
	code := resp.StatusCode
	switch {
	case code == http.StatusTooManyRequests:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		return outcome{retryAfter: retryAfter(resp.Header)}, result{}, false
	case contains(v.LiveWhen.Status, code):
		var body []byte
		if v.Extract != nil {
			body, _ = io.ReadAll(io.LimitReader(resp.Body, maxBody))
		}
		return outcome{}, result{
			status: model.StatusLive, verified: true,
			evidence: extractEvidence(v.Extract, resp.Header, body, secrets),
		}, true
	case contains(v.DeadWhen.Status, code):
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		return outcome{}, result{status: model.StatusDead, verified: true}, true
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
	return outcome{}, result{status: model.StatusUnknown, reason: ReasonUnexpectedResponse}, true
}

func contains(s []int, n int) bool {
	for _, v := range s {
		if v == n {
			return true
		}
	}
	return false
}

// failure maps a transport error to an unknown result: redirect, timeout,
// not_in_ground_truth (benchmark build only), or network_error for everything else.
func failure(err error) result {
	reason := ReasonNetworkError
	var ne *netx.Error
	if errors.As(err, &ne) {
		switch ne.Code {
		case netx.CodeRedirect:
			reason = ReasonRedirect
		case netx.CodeTimeout:
			reason = ReasonTimeout
		case netx.CodeNotInGroundTruth:
			reason = ReasonNotInGroundTruth
		}
	} else if errors.Is(err, context.DeadlineExceeded) {
		reason = ReasonTimeout
	}
	return result{status: model.StatusUnknown, reason: reason}
}

// retryAfter parses a Retry-After header in whole seconds; -1 when absent or invalid.
func retryAfter(h http.Header) time.Duration {
	s := strings.TrimSpace(h.Get("Retry-After"))
	if s == "" {
		return -1
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return -1
	}
	// Retry-After: 0 still waits the base backoff so retries never hammer a provider.
	return max(backoffBase, min(time.Duration(min(n, 3600))*time.Second, backoffCap))
}

// backoff is the wait before retry number attempt+1: Retry-After when given, else 500ms
// doubled per retry, never above 30s.
func backoff(attempt int, after time.Duration) time.Duration {
	if after >= 0 {
		return min(after, backoffCap)
	}
	return min(backoffBase<<uint(attempt), backoffCap)
}

// bucketFor returns the provider's token bucket, created from the first verify block
// seen for the provider.
func (l *live) bucketFor(provider string, v *registry.Verify) *bucket {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[provider]
	if !ok {
		var rate float64
		var burst int
		if v.Rate != nil {
			rate, burst = v.Rate.PerSecond, v.Rate.Burst
		}
		b = newBucket(rate, burst, l.clock())
		l.buckets[provider] = b
	}
	return b
}
