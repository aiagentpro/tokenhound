package grade

import (
	"crypto/tls"
	"net"
	"net/http/httputil"
	"net/url"
	"time"
)

// Dial opens raw connections around netx.
func Dial() {
	_, _ = net.Dial("tcp", "example.com:443")                     // VIOLATION forbidigo AD-7 dial
	_, _ = net.DialTimeout("tcp", "example.com:443", time.Second) // VIOLATION forbidigo AD-7 dial
	_ = &net.Dialer{}                                             // VIOLATION forbidigo AD-7 dial
	_, _ = tls.Dial("tcp", "example.com:443", nil)                // VIOLATION forbidigo AD-7 dial
	_ = &tls.Dialer{}                                             // VIOLATION forbidigo AD-7 dial
	_ = &httputil.ReverseProxy{}                                  // VIOLATION forbidigo AD-7 dial
	_ = httputil.NewSingleHostReverseProxy(&url.URL{})            // VIOLATION forbidigo AD-7 dial
}
