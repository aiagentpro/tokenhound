package warnx_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/warnx"
	"github.com/aiagentpro/tokenhound/pkg/model"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

func genKey(t *testing.T) string {
	t.Helper()
	r, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	k, err := keygen.Key(r, "openai", 11)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

type timeoutErr struct{ timeout bool }

func (e timeoutErr) Error() string   { return "i/o timeout" }
func (e timeoutErr) Timeout() bool   { return e.timeout }
func (e timeoutErr) Temporary() bool { return false }

func TestFromTyped(t *testing.T) {
	inner := &fs.PathError{Op: "open", Path: "src/a.go", Err: fs.ErrPermission}
	err := fmt.Errorf("scan: %w", fmt.Errorf("source: %w", warnx.New(model.CodeReadFailed, "src/a.go", inner)))
	got := warnx.From(err)
	want := model.Warning{Code: model.CodeReadFailed, Location: "src/a.go", DetailCode: warnx.DetailPermissionDenied}
	if got != want {
		t.Errorf("From = %+v, want %+v", got, want)
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Error("Unwrap lost the inner error")
	}
}

func TestFromNil(t *testing.T) {
	if got := warnx.From(nil); got != (model.Warning{}) {
		t.Errorf("From(nil) = %+v", got)
	}
}

func TestClassification(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"deadline", context.DeadlineExceeded, warnx.DetailDeadlineExceeded},
		{"wrapped deadline", fmt.Errorf("x: %w", context.DeadlineExceeded), warnx.DetailDeadlineExceeded},
		{"os deadline", os.ErrDeadlineExceeded, warnx.DetailDeadlineExceeded},
		{"net timeout", &net.OpError{Op: "dial", Net: "tcp", Err: timeoutErr{true}}, warnx.DetailDeadlineExceeded},
		{"url timeout", &url.Error{Op: "Get", URL: "https://h", Err: timeoutErr{true}}, warnx.DetailDeadlineExceeded},
		{"canceled", fmt.Errorf("x: %w", context.Canceled), warnx.DetailCanceled},
		{"not found", &fs.PathError{Op: "open", Path: "p", Err: fs.ErrNotExist}, warnx.DetailNotFound},
		{"permission", fs.ErrPermission, warnx.DetailPermissionDenied},
		{"json syntax", jsonSyntaxErr(), warnx.DetailParseError},
		{"strconv syntax", strconvErr("x"), warnx.DetailParseError},
		{"strconv range", strconvErr("99999999999999999999999"), warnx.DetailParseError},
		{"url", &url.Error{Op: "Get", URL: "https://h", Err: errors.New("refused")}, warnx.DetailNetworkError},
		{"net op", &net.OpError{Op: "dial", Net: "tcp", Err: timeoutErr{false}}, warnx.DetailNetworkError},
		{"other", errors.New("boom"), warnx.DetailUnclassified},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := warnx.From(tc.err)
			if got.Code != model.CodeInternalError || got.Location != "" || got.DetailCode != tc.want {
				t.Errorf("From(foreign) = %+v, want detail %s", got, tc.want)
			}
			got = warnx.From(warnx.New(model.CodeReadFailed, "a", tc.err))
			if got.Code != model.CodeReadFailed || got.DetailCode != tc.want {
				t.Errorf("From(typed) = %+v, want detail %s", got, tc.want)
			}
		})
	}
}

func jsonSyntaxErr() error {
	var v any
	return json.Unmarshal([]byte("{bad"), &v)
}

func strconvErr(s string) error {
	_, err := strconv.Atoi(s)
	return err
}

func TestWithDetailAndCodes(t *testing.T) {
	got := warnx.From(warnx.WithDetail(model.CodeTimeout, "stdin", "source_incomplete", context.DeadlineExceeded))
	if got != (model.Warning{Code: model.CodeTimeout, Location: "stdin", DetailCode: "source_incomplete"}) {
		t.Errorf("WithDetail = %+v", got)
	}
	got = warnx.From(warnx.WithDetail(model.CodeTimeout, "", "Bad Detail: text", context.Canceled))
	if got.DetailCode != warnx.DetailCanceled {
		t.Errorf("invalid detail kept: %+v", got)
	}
	got = warnx.From(warnx.New("not_a_documented_code", "a", nil))
	if got != (model.Warning{Code: model.CodeInternalError, Location: "a"}) {
		t.Errorf("unknown code = %+v", got)
	}
	for _, c := range model.WarningCodes() {
		if got := warnx.From(warnx.New(c, "", nil)); got.Code != c {
			t.Errorf("code %s became %s", c, got.Code)
		}
	}
}

func TestErrorText(t *testing.T) {
	inner := errors.New("secret text from a foreign error")
	err := warnx.New(model.CodeReadFailed, "https://u:p@h.example/x?q=1", inner)
	if got := err.Error(); got != "warning read_failed at https://h.example" {
		t.Errorf("Error() = %q", got)
	}
	if got := warnx.New(model.CodeTimeout, "", inner).Error(); got != "warning timeout" {
		t.Errorf("Error() = %q", got)
	}
}

func TestLocationSanitised(t *testing.T) {
	cases := map[string]string{
		"src/a.go":                                "src/a.go",
		"~/.claude/settings.json":                 "~/.claude/settings.json",
		"C:/Users/x/a.txt":                        "C:/Users/x/a.txt",
		"app.zip!/inner/.env":                     "app.zip!/inner/.env",
		"https://user:pass@host.example/p?key=v":  "https://host.example",
		"https://host.example/p?#frag":            "https://host.example",
		"https://host.example:8443/p#frag":        "https://host.example:8443",
		"https://api.example/bot123:tok/getMe":    "https://api.example",
		"git+ssh://git:tok@host.example/org/repo": "git+ssh://host.example",
		"https://host.example:bad port/x?key=v":   "",
	}
	for in, want := range cases {
		got := warnx.From(warnx.New(model.CodeReadFailed, in, nil)).Location
		if got != want {
			t.Errorf("location %q -> %q, want %q", in, got, want)
		}
	}
}

// TestNoLeak feeds errors whose text holds a generated key, a URL query string and a
// proxy password, and asserts none of them reach the Warning or its JSON.
func TestNoLeak(t *testing.T) {
	key := genKey(t)
	const password = "hunter2proxypass"
	const query = "key="
	target := "https://api.example/v1/models?" + query + url.QueryEscape(key)
	proxy := "https://proxyuser:" + password + "@proxy.example:8443"
	const pathToken = "pathtokenT0K3Nvalue"
	webhook := "https://hooks.example/services/" + pathToken + "/bot" + key + "/send"
	foreign := []error{
		&url.Error{Op: "Post", URL: webhook, Err: errors.New("refused " + webhook)},
		&url.Error{Op: "Get", URL: target, Err: &net.OpError{Op: "proxyconnect", Net: "tcp", Err: errors.New("dial " + proxy + " failed for " + key)}},
		fmt.Errorf("verify %s via %s: %w", key, proxy, context.DeadlineExceeded),
		&json.UnmarshalTypeError{Value: key, Field: password},
		errors.New(key + " " + target + " " + proxy),
	}
	var all []error
	for _, e := range foreign {
		all = append(all, e,
			warnx.New(model.CodeReadFailed, target, e),
			warnx.New(model.CodeReadFailed, proxy+"/x?"+query+key, e),
			warnx.New(model.CodeReadFailed, webhook, e),
			fmt.Errorf("wrapped: %w", warnx.WithDetail(model.CodeTimeout, target, "", e)))
	}
	bad := []string{key, password, query, "proxyuser", keygen.Marker, pathToken, "/services/"}
	for i, e := range all {
		w := warnx.From(e)
		b, err := json.Marshal(w)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range bad {
			if strings.Contains(fmt.Sprintf("%+v", w), s) || strings.Contains(string(b), s) {
				t.Errorf("case %d: warning %s leaks %q", i, b, s)
			}
		}
		var we *warnx.Error
		if errors.As(e, &we) {
			for _, s := range bad {
				if strings.Contains(we.Error(), s) {
					t.Errorf("case %d: Error() leaks %q", i, s)
				}
			}
		}
	}
	if got := warnx.From(warnx.New(model.CodeReadFailed, webhook, nil)).Location; got != "https://hooks.example" {
		t.Errorf("webhook location = %q", got)
	}
	got := warnx.From(foreign[1])
	if got != (model.Warning{Code: model.CodeInternalError, DetailCode: warnx.DetailNetworkError}) {
		t.Errorf("bare url.Error = %+v", got)
	}
}

// codedErr is an error that names its own warning code, as netx errors do.
type codedErr struct{ code string }

func (e codedErr) Error() string       { return "coded" }
func (e codedErr) WarningCode() string { return e.code }

func TestFromWarningCoder(t *testing.T) {
	w := warnx.From(fmt.Errorf("wrapped: %w", codedErr{model.CodeBenchmarkNetworkBlocked}))
	if w.Code != model.CodeBenchmarkNetworkBlocked || w.Location != "" || w.DetailCode != "" {
		t.Errorf("From = %+v", w)
	}
	// An undocumented or empty code falls back to internal_error.
	for _, c := range []string{"", "made_up"} {
		if w := warnx.From(codedErr{c}); w.Code != model.CodeInternalError {
			t.Errorf("From(%q) = %+v", c, w)
		}
	}
	// A warnx error in the chain wins.
	if w := warnx.From(warnx.New(model.CodeReadFailed, "a.txt", codedErr{model.CodeBenchmarkNetworkBlocked})); w.Code != model.CodeReadFailed {
		t.Errorf("From = %+v", w)
	}
}
