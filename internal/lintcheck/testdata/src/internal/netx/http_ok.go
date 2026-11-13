// Package netx is the fixture package that may build HTTP clients and dial.
package netx

import (
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"
)

// Client is allowed here.
func Client() *http.Client {
	_, _ = http.Get("https://example.com")
	_, _ = http.PostForm("https://example.com", nil)
	_ = http.DefaultClient
	_ = http.DefaultTransport
	_, _ = net.Dial("tcp", "example.com:443")
	_, _ = net.DialTimeout("tcp", "example.com:443", time.Second)
	_ = &net.Dialer{}
	_, _ = tls.Dial("tcp", "example.com:443", nil)
	_ = &tls.Dialer{}
	_ = httputil.NewSingleHostReverseProxy(&url.URL{})
	return &http.Client{Transport: &http.Transport{}}
}
