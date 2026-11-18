package netx

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"os"
	"strconv"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Code is the closed set of netx failure codes. Callers map a Code to a warning
// detail code; the error never carries foreign text.
type Code string

// Error codes.
const (
	// CodeDNS: the host name did not resolve.
	CodeDNS Code = "dns"
	// CodeTLS: the TLS handshake failed (untrusted certificate, version below 1.2).
	CodeTLS Code = "tls"
	// CodeTimeout: a deadline or the client timeout expired.
	CodeTimeout Code = "timeout"
	// CodeRefused: the connection was refused.
	CodeRefused Code = "refused"
	// CodeRedirect: a verify call was answered with a redirect, which is never followed.
	CodeRedirect Code = "redirect"
	// CodeHostNotAllowed: the URL host is not on the allowlist or is malformed.
	CodeHostNotAllowed Code = "host_not_allowed"
	// CodeHTTPScheme: the URL is not https.
	CodeHTTPScheme Code = "http_scheme"
	// CodeCanceled: the request context was canceled.
	CodeCanceled Code = "canceled"
	// CodeNetwork: any other network failure.
	CodeNetwork Code = "network"
	// CodePurpose: the purpose is not in the closed enum.
	CodePurpose Code = "purpose"
	// CodeConfig: the client configuration is invalid (proxy, CA bundle, allowlist).
	CodeConfig Code = "config"
	// CodeBenchmarkNetworkBlocked: a benchmark build (-tags benchmark) refused the
	// request before any dial: every purpose but verify, and a verify client without
	// a responder. Default builds never return it.
	CodeBenchmarkNetworkBlocked Code = "benchmark_network_blocked"
	// CodeNotInGroundTruth: a benchmark build had no ground truth answer for a verify
	// request (the credential is not listed), so nothing was sent. Default builds
	// never return it.
	CodeNotInGroundTruth Code = "not_in_ground_truth"
)

// Error is every error netx returns. It holds the code, the purpose, the lowercased
// host name (no port, path, query, userinfo or headers) and at most a sentinel cause
// (context.DeadlineExceeded or context.Canceled) for errors.Is. It never holds or
// prints foreign error text.
type Error struct {
	Code    Code
	Purpose Purpose
	Host    string
	cause   error
}

// Error returns "netx <purpose> <host>: <code>", leaving out an empty purpose or host.
func (e *Error) Error() string {
	s := "netx"
	if e.Purpose != "" {
		s += " " + string(e.Purpose)
	}
	if e.Host != "" {
		s += " " + e.Host
	}
	return s + ": " + string(e.Code)
}

// GoString returns the same safe fields for %#v.
func (e *Error) GoString() string {
	return "&netx.Error{Code:" + strconv.Quote(string(e.Code)) + ", Purpose:" +
		strconv.Quote(string(e.Purpose)) + ", Host:" + strconv.Quote(e.Host) + "}"
}

// Unwrap returns the sentinel cause (context.DeadlineExceeded or context.Canceled),
// or nil.
func (e *Error) Unwrap() error { return e.cause }

// Timeout reports whether the error is a timeout.
func (e *Error) Timeout() bool { return e.Code == CodeTimeout }

// WarningCode returns the Report warning code this error maps to on its own, or ""
// when the caller chooses the code. warnx.From uses it: a request a benchmark build
// refused becomes a benchmark_network_blocked warning.
func (e *Error) WarningCode() string {
	if e.Code == CodeBenchmarkNetworkBlocked {
		return model.CodeBenchmarkNetworkBlocked
	}
	return ""
}

// newError builds an Error, keeping the purpose only when it is valid and the host
// only when it is a clean host name.
func newError(code Code, p Purpose, host string) *Error {
	e := &Error{Code: code}
	if p.Valid() {
		e.Purpose = p
	}
	if cleanHost(host) {
		e.Host = host
	}
	switch code {
	case CodeTimeout:
		e.cause = context.DeadlineExceeded
	case CodeCanceled:
		e.cause = context.Canceled
	}
	return e
}

// cleanHost reports whether h is safe to keep in an error: lowercase letters,
// digits, dots and hyphens only, at most 253 bytes.
func cleanHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

// classify maps err to an Error using errors.Is and errors.As only, discarding the
// original error (a *url.Error holds the full URL). tlsFailed reports that the
// transport saw a failed TLS handshake for this request.
func classify(p Purpose, host string, err error, tlsFailed bool) *Error {
	var ne *Error
	if errors.As(err, &ne) {
		return ne
	}
	var (
		timeout  interface{ Timeout() bool }
		dnsErr   *net.DNSError
		certErr  *tls.CertificateVerificationError
		unknown  x509.UnknownAuthorityError
		hostErr  x509.HostnameError
		invalid  x509.CertificateInvalidError
		record   tls.RecordHeaderError
		alert    tls.AlertError
		echErr   *tls.ECHRejectionError
		constErr x509.ConstraintViolationError
	)
	code := CodeNetwork
	switch {
	case errors.Is(err, context.Canceled):
		code = CodeCanceled
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded),
		errors.As(err, &timeout) && timeout.Timeout():
		code = CodeTimeout
	case errors.As(err, &dnsErr):
		code = CodeDNS
	case tlsFailed, errors.As(err, &certErr), errors.As(err, &unknown), errors.As(err, &hostErr),
		errors.As(err, &invalid), errors.As(err, &record), errors.As(err, &alert),
		errors.As(err, &echErr), errors.As(err, &constErr):
		code = CodeTLS
	case isRefused(err):
		code = CodeRefused
	}
	return newError(code, p, host)
}

// isRefused reports whether err is a refused connection.
func isRefused(err error) bool {
	for _, target := range refusedErrs {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}
