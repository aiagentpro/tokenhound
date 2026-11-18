//go:build !benchmark

// A benchmark build (-tags benchmark) has no real transport, so these tests of its
// error paths run in default builds only.

package netx

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/warnx"
	"github.com/aiagentpro/tokenhound/model"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// leakWindow matches the CLI leak test: no output may hold more than 10 characters
// of a key.
const leakWindow = 10

func generatedKeys(t *testing.T) (key, pw string) {
	t.Helper()
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	key, err = keygen.Key(reg, "openai", 1)
	if err != nil {
		t.Fatal(err)
	}
	pw, err = keygen.Key(reg, "anthropic", 2)
	if err != nil {
		t.Fatal(err)
	}
	return key, pw
}

func leaked(s string, secrets ...string) (string, bool) {
	for _, k := range secrets {
		if len(k) <= leakWindow {
			if strings.Contains(s, k) {
				return k, true
			}
			continue
		}
		for i := 0; i+leakWindow+1 <= len(k); i++ {
			if w := k[i : i+leakWindow+1]; strings.Contains(s, w) {
				return w, true
			}
		}
	}
	return "", false
}

func TestLeakEveryErrorPath(t *testing.T) {
	key, pw := generatedKeys(t)
	q := "?api_key=" + key + "&x=" + pw
	f := newFixture(t, nil)
	var hits atomic.Int32
	redir := newFixture(t, redirectHandler("https://other.example.test/next"+q, &hits))
	slow := newFixture(t, blockingHandler(t))
	px := netxtest.NewProxy(t, f.addrs, netxtest.BasicAuth("u", "right"))

	type path struct {
		name string
		run  func() error
	}
	do := func(c *Client, ctx context.Context, raw string) error {
		_, err := c.Do(get(t, ctx, raw))
		return err
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	paths := []path{
		{"purpose", func() error { _, err := New(Purpose(key), Config{}, mustAllow(t, apiHost)); return err }},
		{"allowlist pattern", func() error { _, err := NewAllowlist(key); return err }},
		{"bad proxy", func() error {
			_, err := New(PurposeVerify, Config{HTTPSProxy: "socks5://u:" + pw + "@x"}, mustAllow(t, apiHost))
			return err
		}},
		{"unparseable proxy", func() error {
			_, err := New(PurposeVerify, Config{HTTPSProxy: "http://u:" + pw + "@[::1"}, mustAllow(t, apiHost))
			return err
		}},
		{"http scheme", func() error { return do(mustClient(t, PurposeVerify, f.config()), nil, "http://"+apiHost+"/v1"+q) }},
		{"host not allowed", func() error {
			return do(mustClient(t, PurposeVerify, f.config()), nil, "https://evil.example.test/v1"+q)
		}},
		{"userinfo", func() error {
			return do(mustClient(t, PurposeVerify, f.config()), nil, "https://u:"+key+"@"+apiHost+"/v1"+q)
		}},
		{"redirect", func() error { return do(mustClient(t, PurposeVerify, redir.config()), nil, "https://"+apiHost+"/r"+q) }},
		{"redirect hop refused", func() error {
			return do(mustClient(t, PurposeRegistry, redir.config()), nil, "https://"+apiHost+"/r"+q)
		}},
		{"tls", func() error {
			cfg := f.config()
			cfg.CABundle = nil
			return do(mustClient(t, PurposeVerify, cfg), nil, "https://"+apiHost+"/v1"+q)
		}},
		{"timeout", func() error {
			cfg := slow.config()
			cfg.Timeout = 50e6
			return do(mustClient(t, PurposeVerify, cfg), nil, "https://"+apiHost+"/v1"+q)
		}},
		{"canceled", func() error {
			return do(mustClient(t, PurposeVerify, f.config()), canceled, "https://"+apiHost+"/v1"+q)
		}},
		{"refused", func() error {
			cfg := Config{DialAddrs: map[string]string{apiHost + ":443": closedAddr(t)}}
			return do(mustClient(t, PurposeVerify, cfg), nil, "https://"+apiHost+"/v1"+q)
		}},
		{"dns", func() error {
			cfg := Config{dial: func(context.Context, string, string) (net.Conn, error) {
				return nil, &net.DNSError{Err: "no such host " + key, Name: apiHost + "?" + key, IsNotFound: true}
			}}
			return do(mustClient(t, PurposeVerify, cfg), nil, "https://"+apiHost+"/v1"+q)
		}},
		{"proxy auth refused", func() error {
			cfg := f.config()
			cfg.HTTPSProxy = px.URL("u", pw)
			return do(mustClient(t, PurposeVerify, cfg), nil, "https://"+apiHost+"/v1"+q)
		}},
		{"proxy refused", func() error {
			cfg := f.config()
			cfg.HTTPSProxy = "http://u:" + pw + "@" + closedAddr(t)
			return do(mustClient(t, PurposeVerify, cfg), nil, "https://"+apiHost+"/v1"+q)
		}},
	}
	for _, p := range paths {
		t.Run(p.name, func(t *testing.T) {
			err := p.run()
			if err == nil {
				t.Fatal("no error")
			}
			outs := map[string]string{
				"Error()": err.Error(),
				"%v":      fmt.Sprintf("%v", err),
				"%+v":     fmt.Sprintf("%+v", err),
				"%#v":     fmt.Sprintf("%#v", err),
				"%s":      fmt.Sprintf("%s", err),
			}
			w1, _ := json.Marshal(warnx.From(err))
			w2, _ := json.Marshal(warnx.From(warnx.WithDetail(model.CodeInternalError, "https://"+apiHost+"/v1"+q, "network_error", err)))
			w3, _ := json.Marshal(warnx.From(warnx.New(model.CodeInternalError, "netx", err)))
			outs["warnx.From"], outs["warnx.WithDetail"], outs["warnx.New"] = string(w1), string(w2), string(w3)
			for where, s := range outs {
				if w, ok := leaked(s, key, pw); ok {
					t.Errorf("%s leaks %q: %s", where, w, s)
				}
			}
		})
	}
}
