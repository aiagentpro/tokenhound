package netx

import (
	"strings"
	"testing"
)

func TestNewAllowlistBadPatterns(t *testing.T) {
	for _, p := range []string{
		"*.com", "a.*.*.b.com", "*", "exa_mple.com", "1.2.3.4", "", "com", "api.example.test.",
		".example.test", "*x.example.test", "::1", "[::1]", "a..b.com", "example.123",
		"x.0x7f", "*.0x7f.1", strings.Repeat("a", 64) + ".com", "api.example.test:443",
		"\u00e4pi.example.test",
	} {
		a, err := NewAllowlist(p)
		if a != nil || err == nil {
			t.Errorf("NewAllowlist(%q) accepted", p)
			continue
		}
		wantCode(t, err, CodeConfig)
	}
}

func TestAllowlistAllowed(t *testing.T) {
	a := mustAllow(t, "API.Example.Test", "*.openai.azure.com", "bedrock.*.amazonaws.com")
	cases := map[string]bool{
		"api.example.test":                            true,
		"API.EXAMPLE.TEST":                            true,
		"res-1.openai.azure.com":                      true,
		"bedrock.us-east-1.amazonaws.com":             true,
		"openai.azure.com":                            false,
		"a.b.openai.azure.com":                        false,
		"res_1.openai.azure.com":                      false,
		strings.Repeat("a", 64) + ".openai.azure.com": false,
		strings.Repeat("a", 63) + ".openai.azure.com": true,
		"x.openai.azure.com.evil.example":             false,
		"bedrock.us-east-1.amazonaws.com.evil":        false,
		"api.example.test.":                           false,
		"":                                            false,
		"127.0.0.1":                                   false,
		"::1":                                         false,
		"0x7f.1":                                      false,
		"xn--pi-7ma.example.test":                     false,
		"\u00e4pi.example.test":                       false,
		"other.example.test":                          false,
	}
	for host, want := range cases {
		if got := a.Allowed(host); got != want {
			t.Errorf("Allowed(%q) = %v, want %v", host, got, want)
		}
	}
	var nilList *Allowlist
	if nilList.Allowed("api.example.test") {
		t.Error("nil allowlist allowed a host")
	}
	if mustAllow(t).Allowed("api.example.test") {
		t.Error("empty allowlist allowed a host")
	}
}

func TestIPLike(t *testing.T) {
	for h, want := range map[string]bool{
		"127.0.0.1": true, "::1": true, "0x7f.1": true, "2130706433": true, "a.0x1f": true,
		"example.test": false, "a.0xzz": false, "a.1b": false,
	} {
		if got := ipLike(h); got != want {
			t.Errorf("ipLike(%q) = %v, want %v", h, got, want)
		}
	}
}
