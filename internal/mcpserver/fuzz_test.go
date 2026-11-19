package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"

	"github.com/aiagentpro/tokenhound/internal/fuzzcheck"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// lockedBuffer is a bytes.Buffer safe for the SDK's writer goroutines.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// errFuzzConfig makes every scan stop at the config step: the fuzz target exercises
// request decoding and the tool handlers, never a real scan.
var errFuzzConfig = errors.New("fuzz: no scan")

// fuzzInitialize opens an MCP session.
const fuzzInitialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}` + "\n" +
	`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}` + "\n"

// FuzzServe feeds arbitrary bytes to the stdio MCP server as the client's side of the
// connection. It must not panic or hang (a clean end of input ends it); it writes only
// JSON-RPC lines; every tool error and every JSON-RPC error a client sees is one of the
// fixed lines and carries no data; and no error repeats 8 or more bytes of the input
// (AD-3), never SDK text that could echo a method name or an argument.
func FuzzServe(f *testing.F) {
	initialize := fuzzInitialize
	for _, s := range []string{
		"", "\n", "{}\n", "not json\n", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n",
		initialize,
		initialize + `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}` + "\n",
		initialize + `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"verify_status","arguments":{"ids":["th_0123456789abcdef"],"refresh":true}}}` + "\n",
		initialize + `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"scan","arguments":{"path":"sub","verify":false,"history":true}}}` + "\n",
		initialize + `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"fix_plan","arguments":{"id":"not-an-id"}}}` + "\n",
		initialize + `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"report","arguments":{"format":"html"}}}` + "\n",
		initialize + `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"unknown_tool","arguments":{"x":1}}}` + "\n",
		initialize + `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"scan","arguments":{"path":7,"image":"x"}}}` + "\n",
		`{"jsonrpc":"2.0","id":[1],"method":"initialize","params":` + strings.Repeat("[", 100) + "\n",
		// Review regressions: SDK errors that echoed the method, the prompt or the uri.
		initialize + `{"jsonrpc":"2.0","id":9,"method":"no/such/method/abcdefgh","params":{}}` + "\n",
		initialize + `{"jsonrpc":"2.0","id":10,"method":"prompts/get","params":{"name":"no-such-prompt-abcdefgh"}}` + "\n",
		initialize + `{"jsonrpc":"2.0","id":11,"method":"resources/read","params":{"uri":"file:///no/such/resource/abcdefgh"}}` + "\n",
		initialize + `{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"scan","arguments":"not-an-object-abcdefgh"}}` + "\n",
		initialize + `[{"jsonrpc":"2.0","id":13,"method":"batched/unknown/abcdefgh","params":{}}]` + "\n",
	} {
		f.Add([]byte(s))
	}
	cfg := fuzzConfig(f.TempDir())
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, line := range strings.Split(serveFuzz(t, data, cfg), "\n") {
			if line != "" {
				checkMessage(t, data, []byte(line))
			}
		}
	})
}

// fuzzConfig is the server configuration of FuzzServe: every scan stops at the config
// step, so the target exercises request decoding and the tool handlers only.
func fuzzConfig(cwd string) Config {
	return Config{
		LoadOptions: func(string, *bool, *bool) (tokenhound.Options, error) { return tokenhound.Options{}, errFuzzConfig },
		Scan: func(context.Context, tokenhound.Options) (*tokenhound.Results, error) {
			return nil, errFuzzConfig
		},
		Getwd:         func() (string, error) { return cwd, nil },
		Deterministic: true,
	}
}

// serveFuzz runs one session over data and returns what the server wrote. The input
// stays open until every request has its answer (or a short wait passes), so the
// handlers run instead of being cut off by the end of input. The fuzz engine reuses
// the memory of data after the call, so the writer works on a copy and is waited for.
func serveFuzz(t *testing.T, data []byte, cfg Config) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out lockedBuffer
	in := bytes.Clone(data)
	want := requests(in)
	inR, inW := io.Pipe()
	written := make(chan struct{})
	go func() {
		defer close(written)
		_, _ = inW.Write(in)
		for wait := 0; wait < 200 && strings.Count(out.String(), "\n") < want; wait++ {
			time.Sleep(5 * time.Millisecond)
		}
		_ = inW.Close()
	}()
	err := Serve(ctx, inR, &out, cfg)
	_ = inR.Close() // unblocks the writer when the server ended early
	<-written
	if ctx.Err() != nil {
		t.Fatal("the server did not end at the end of input")
	}
	if err != nil && !errors.Is(err, errServe) {
		t.Fatalf("Serve error %T", err)
	}
	return out.String()
}

// TestServeFuzzHarness proves FuzzServe reaches the tool handlers: a seed session gets
// the answers of its tool calls, not just an early end of input.
func TestServeFuzzHarness(t *testing.T) {
	in := fuzzInitialize +
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"verify_status","arguments":{}}}` + "\n" +
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"scan","arguments":{}}}` + "\n"
	out := serveFuzz(t, []byte(in), fuzzConfig(t.TempDir()))
	for _, want := range []string{string(errNoScan), string(errConfig)} {
		if !strings.Contains(out, want) {
			t.Errorf("answer %q missing from %q", want, out)
		}
	}
}

// fixedVocab is every fixed line the server may write in an error.
var fixedVocab = func() []string {
	out := []string{errParse, errInvalidRequest, errMethodNotFound, errInvalidParams, errInternal}
	for e := range fixedErrors {
		out = append(out, e)
	}
	return out
}()

// checkMessage fails t when line is not a JSON-RPC message (or batch), when a tool
// error result carries text that is not one of the fixed lines, or when a JSON-RPC
// error is not a fixed line, carries data or repeats input.
func checkMessage(t *testing.T, input, line []byte) {
	t.Helper()
	if bytes.HasPrefix(line, []byte("[")) {
		var batch []json.RawMessage
		if err := json.Unmarshal(line, &batch); err != nil {
			t.Fatalf("not a JSON-RPC batch: %q", line)
		}
		for _, m := range batch {
			checkMessage(t, input, m)
		}
		return
	}
	var msg struct {
		JSONRPC string `json:"jsonrpc"`
		Result  *struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error *struct {
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		} `json:"error"`
	}
	if err := json.Unmarshal(line, &msg); err != nil || msg.JSONRPC != "2.0" {
		t.Fatalf("not a JSON-RPC line: %q", line)
	}
	if e := msg.Error; e != nil {
		if !slices.Contains(fixedVocab, e.Message) && !unknownIDText.MatchString(e.Message) {
			t.Fatalf("JSON-RPC error is not a fixed line: %q", e.Message)
		}
		if len(e.Data) != 0 {
			t.Fatalf("JSON-RPC error carries data: %s", e.Data)
		}
		fuzzcheck.NoInput(t, input, "JSON-RPC error message", e.Message, fixedVocab...)
		fuzzcheck.NoInput(t, input, "JSON-RPC error data", string(e.Data), fixedVocab...)
	}
	if msg.Result == nil || !msg.Result.IsError {
		return
	}
	for _, c := range msg.Result.Content {
		if !fixedErrors[c.Text] && !unknownIDText.MatchString(c.Text) {
			t.Fatalf("tool error is not a fixed line: %q", c.Text)
		}
		fuzzcheck.NoInput(t, input, "tool error", c.Text, fixedVocab...)
	}
}

// TestFixedErrorWriter: every JSON-RPC error the server writes, single or batched,
// leaves as a fixed line without data; other messages pass through byte for byte.
func TestFixedErrorWriter(t *testing.T) {
	tests := []struct{ in, want string }{
		{`{"jsonrpc":"2.0","id":1,"result":{}}` + "\n", `{"jsonrpc":"2.0","id":1,"result":{}}` + "\n"},
		{`{"jsonrpc":"2.0","id":2,"error":{"code":-32601,"message":"method not found: \"secret-ish\""}}` + "\n",
			`{"error":{"code":-32601,"message":"` + errMethodNotFound + `"},"id":2,"jsonrpc":"2.0"}` + "\n"},
		{`{"jsonrpc":"2.0","id":3,"error":{"code":-32002,"message":"x","data":{"uri":"file:///k"}}}` + "\n",
			`{"error":{"code":-32002,"message":"` + errInternal + `"},"id":3,"jsonrpc":"2.0"}` + "\n"},
		{`{"jsonrpc":"2.0","id":4,"error":{"code":-32602,"message":"` + string(errInvalidArguments) + `"}}` + "\n",
			`{"error":{"code":-32602,"message":"` + string(errInvalidArguments) + `"},"id":4,"jsonrpc":"2.0"}` + "\n"},
		{`[{"jsonrpc":"2.0","id":5,"error":{"code":-32600,"message":"bad \"m\""}},{"jsonrpc":"2.0","id":6,"result":{}}]` + "\n",
			`[{"error":{"code":-32600,"message":"` + errInvalidRequest + `"},"id":5,"jsonrpc":"2.0"},{"jsonrpc":"2.0","id":6,"result":{}}]` + "\n"},
		{"not json\n", "not json\n"},
	}
	for _, tt := range tests {
		var b bytes.Buffer
		n, err := fixedErrorWriter{&b}.Write([]byte(tt.in))
		if err != nil || n != len(tt.in) {
			t.Fatalf("Write = %d, %v", n, err)
		}
		if b.String() != tt.want {
			t.Errorf("Write(%q) wrote %q, want %q", tt.in, b.String(), tt.want)
		}
	}
	if got := fixedErrorText(jsonrpc.CodeParseError, "x"); got != errParse {
		t.Errorf("parse error text %q", got)
	}
}

// requests counts the input lines that are JSON-RPC requests (they have an id and a
// method), each of which gets one answer line.
func requests(data []byte) int {
	n := 0
	for _, line := range bytes.Split(data, []byte("\n")) {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(line, &m) == nil && len(m.ID) > 0 && m.Method != "" {
			n++
		}
	}
	return n
}
