package netx

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"syscall"
	"testing"
)

func TestErrorFormatting(t *testing.T) {
	e := newError(CodeDNS, PurposeVerify, apiHost)
	if got := e.Error(); got != "netx verify api.example.test: dns" {
		t.Errorf("Error() = %q", got)
	}
	if got := newError(CodePurpose, "telemetry", "").Error(); got != "netx: purpose" {
		t.Errorf("Error() = %q", got)
	}
	if got := fmt.Sprintf("%#v", e); got != `&netx.Error{Code:"dns", Purpose:"verify", Host:"api.example.test"}` {
		t.Errorf("%%#v = %q", got)
	}
	if got := fmt.Sprintf("%+v", e); got != e.Error() {
		t.Errorf("%%+v = %q", got)
	}
	if e.Unwrap() != nil || e.Timeout() {
		t.Error("dns error has a cause or is a timeout")
	}
	// A host that is not a clean lowercase name is dropped.
	for _, h := range []string{"API.example.test", "a b", "x?k=v", "u@h", string(make([]byte, 254))} {
		if got := newError(CodeNetwork, PurposeVerify, h).Host; got != "" {
			t.Errorf("host %q kept", got)
		}
	}
}

func TestClassify(t *testing.T) {
	wrap := func(err error) error {
		return &url.Error{Op: "Get", URL: "https://api.example.test/?key=x", Err: err}
	}
	inner := newError(CodeHostNotAllowed, PurposeVerify, apiHost)
	for _, tc := range []struct {
		name string
		err  error
		tls  bool
		want Code
	}{
		{"dns", wrap(&net.DNSError{Err: "no such host", Name: apiHost, IsNotFound: true}), false, CodeDNS},
		{"dns timeout", wrap(&net.DNSError{Err: "timeout", Name: apiHost, IsTimeout: true}), false, CodeTimeout},
		{"canceled", wrap(context.Canceled), false, CodeCanceled},
		{"deadline", wrap(context.DeadlineExceeded), false, CodeTimeout},
		{"os deadline", wrap(&net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}), false, CodeTimeout},
		{"refused", wrap(&net.OpError{Op: "dial", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}), false, CodeRefused},
		{"cert", wrap(&tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}), false, CodeTLS},
		{"unknown authority", wrap(x509.UnknownAuthorityError{}), false, CodeTLS},
		{"hostname", wrap(x509.HostnameError{Host: "x"}), false, CodeTLS},
		{"invalid", wrap(x509.CertificateInvalidError{}), false, CodeTLS},
		{"record", wrap(tls.RecordHeaderError{Msg: "bad"}), false, CodeTLS},
		{"alert", wrap(tls.AlertError(70)), false, CodeTLS},
		{"handshake flag", wrap(errors.New("tls: some handshake failure")), true, CodeTLS},
		{"other", wrap(errors.New("boom")), false, CodeNetwork},
		{"netx error kept", wrap(inner), false, CodeHostNotAllowed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := classify(PurposeVerify, apiHost, tc.err, tc.tls)
			if got.Code != tc.want {
				t.Errorf("code = %q, want %q", got.Code, tc.want)
			}
			if got.Host != apiHost || got.Purpose != PurposeVerify {
				t.Errorf("error = %#v", got)
			}
			if c := got.Unwrap(); c != nil && c != context.Canceled && c != context.DeadlineExceeded {
				t.Errorf("cause %T kept", c)
			}
		})
	}
}
