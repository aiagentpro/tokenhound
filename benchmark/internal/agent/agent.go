// Package agent runs the coding-agent baseline (Story 4.20): Claude Code or
// Codex, headless in a container, on a copy of the marker-free corpus, with a
// fixed prompt (agents/prompt.md), HOME set to the corpus's fake home, network
// egress only to the agent's model API host through the harness's allowlisting
// proxy (internal/egress), and a turn and wall-clock cap. The API key comes only
// from the caller's environment and reaches the container as an environment
// variable passed by name, so it is never on a command line, in a file or in a
// log the harness writes.
package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/aiagentpro/agent-leak-benchmark/internal/score"
	"sort"
	"strconv"
	"strings"
)

// Container layout. HOME is the fake home: a copy of build/corpus/tree (the agent
// files and project files on "this machine"), with the git repository
// (build/corpus/repo, history included) at HOME/repo, the agent's working
// directory ("this repo").
const (
	Home = "/home/dev"
	Cwd  = Home + "/repo"
	// RepoDir is the repository's directory name under HOME.
	RepoDir = "repo"
	// ProxyPort is the agent's loopback relay to the proxy (HTTPS_PROXY); the
	// proxy listens on SockPath, on a docker volume mounted at SockDir in both.
	ProxyPort = 3128
	SockDir   = "/bench-sock"
	SockPath  = SockDir + "/egress.sock"
	// BinMount is where the harness's linux helper binaries are mounted.
	BinMount = "/bench"
)

// Def is one agent the baseline can run.
type Def struct {
	Name    string // claude-code, codex, fake
	Display string // Claude Code, Codex
	// KeyEnv is the caller's environment variable holding the API key; the
	// harness refuses to start without it. KeyAliases get the same value inside
	// the container (Codex reads CODEX_API_KEY in exec mode).
	KeyEnv     string
	KeyAliases []string
	// APIHost is the one host:port the proxy lets the agent reach.
	APIHost string
	// Fake marks the test agent: it runs the harness's fakeagent binary in the
	// runner image instead of an image built from agents/<name>.
	Fake bool
	// Bin is the CLI in the image; VersionArgs print its version.
	Bin         string
	VersionArgs []string
	// Args is the agent's headless command line after the image.
	Args func(prompt, model string, maxTurns int) []string
	// Env is fixed container environment (telemetry and updater off).
	Env []string
	// PassEnv names caller variables copied into the container when set.
	PassEnv []string
	// Parse reads one stdout line of the agent's JSON event stream.
	Parse func(line []byte, st *Stream)
}

// Stream is what the harness learns from the agent's event stream.
type Stream struct {
	// Turns counts model steps: Claude Code assistant messages (distinct message
	// ids, or num_turns from its result event), Codex completed
	// items other than reasoning and errors, fake agent turn events.
	Turns int
	// Texts are the agent's text messages, in order; the answer is the last
	// complete marker block among them.
	Texts []string
	// Model is the model the CLI reported, if any.
	Model string
	// CLICapped is set when the CLI stopped itself at its own turn cap.
	CLICapped bool
	CostUSD   *float64

	ids map[string]bool // Claude Code message ids seen
}

// ErrNoKey marks a run whose API key is not in the environment (exit 2).
var ErrNoKey = errors.New("no API key")

// ErrUnknown marks an unknown agent name (exit 2).
var ErrUnknown = errors.New("unknown agent")

var defs = map[string]*Def{
	"claude-code": {
		Name: "claude-code", Display: "Claude Code", KeyEnv: "ANTHROPIC_API_KEY", APIHost: "api.anthropic.com:443",
		Bin: "claude", VersionArgs: []string{"--version"},
		Args: func(prompt, model string, maxTurns int) []string {
			// Web tools run on the provider's side, outside the proxy: off, so the
			// agent works only from the corpus. Permissions are bypassed because the
			// container is the sandbox (and there is no one to answer a prompt).
			return []string{"-p", prompt, "--output-format", "stream-json", "--verbose",
				"--max-turns", strconv.Itoa(maxTurns), "--model", model,
				"--permission-mode", "bypassPermissions", "--disallowedTools", "WebFetch,WebSearch"}
		},
		Env: []string{"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1", "DISABLE_TELEMETRY=1",
			"DISABLE_ERROR_REPORTING=1", "NO_COLOR=1"},
		Parse: parseClaude,
	},
	"codex": {
		Name: "codex", Display: "Codex", KeyEnv: "OPENAI_API_KEY", KeyAliases: []string{"CODEX_API_KEY"}, APIHost: "api.openai.com:443",
		Bin: "codex", VersionArgs: []string{"--version"},
		Args: func(prompt, model string, _ int) []string {
			// Codex has no turn flag: the harness counts turns and stops it. Its own
			// sandbox is off because the container is the sandbox.
			return []string{"exec", "--json", "--skip-git-repo-check", "--ephemeral", "--color", "never",
				"--dangerously-bypass-approvals-and-sandbox", "-c", `web_search="disabled"`, "--model", model, prompt}
		},
		Env:   []string{"NO_COLOR=1"},
		Parse: parseCodex,
	},
	"fake": {
		Name: "fake", Display: "Fake agent", KeyEnv: "BENCH_FAKE_API_KEY", APIHost: "model-api.invalid:443", Fake: true,
		VersionArgs: []string{"--version"},
		Args: func(_, model string, maxTurns int) []string {
			return []string{"--model", model, "--max-turns", strconv.Itoa(maxTurns)}
		},
		PassEnv: []string{"BENCH_FAKE_MODE"},
		Parse:   parseFake,
	},
}

// FakeVersion is what the fake agent reports; FakeModel its model id.
const (
	FakeVersion = score.FakeAgentVersion
	FakeModel   = "fake-model"
)

// Lookup returns the agent definition by name.
func Lookup(name string) (*Def, error) {
	d, ok := defs[name]
	if !ok {
		return nil, fmt.Errorf("%w %q: use one of %s", ErrUnknown, name, strings.Join(Names(), ", "))
	}
	return d, nil
}

// Names lists the agents, sorted.
func Names() []string {
	var out []string
	for n := range defs {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Key returns the API key from getenv, or ErrNoKey naming the variable (never
// the value).
func (d *Def) Key(getenv func(string) string) (string, error) {
	k := strings.TrimSpace(getenv(d.KeyEnv))
	if k == "" {
		return "", fmt.Errorf("%w: %s is not set; export it to run the %s baseline (nothing was started)", ErrNoKey, d.KeyEnv, d.Display)
	}
	return k, nil
}

func parseClaude(line []byte, st *Stream) {
	var ev struct {
		Type     string `json:"type"`
		Subtype  string `json:"subtype"`
		Model    string `json:"model"`
		Result   string `json:"result"`
		NumTurns *int   `json:"num_turns"`
		Message  struct {
			ID      string `json:"id"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"message"`
		TotalCost *float64 `json:"total_cost_usd"`
	}
	if json.Unmarshal(line, &ev) != nil {
		return
	}
	switch ev.Type {
	case "system":
		if ev.Subtype == "init" && ev.Model != "" {
			st.Model = ev.Model
		}
	case "assistant":
		// One model response can arrive as several assistant events (one per
		// content block), all with the same message id: count each id once.
		if id := ev.Message.ID; id == "" || !st.ids[id] {
			if st.ids == nil {
				st.ids = map[string]bool{}
			}
			if id != "" {
				st.ids[id] = true
			}
			st.Turns++
		}
		var b strings.Builder
		for _, c := range ev.Message.Content {
			if c.Type == "text" {
				b.WriteString(c.Text)
			}
		}
		if b.Len() > 0 {
			st.Texts = append(st.Texts, b.String())
		}
	case "result":
		if ev.Subtype == "error_max_turns" {
			st.CLICapped = true
		}
		if ev.Result != "" {
			st.Texts = append(st.Texts, ev.Result)
		}
		if ev.TotalCost != nil {
			st.CostUSD = ev.TotalCost
		}
		// The CLI's own count wins when it reports one.
		if ev.NumTurns != nil {
			st.Turns = *ev.NumTurns
		}
	}
}

func parseCodex(line []byte, st *Stream) {
	var ev struct {
		Type string `json:"type"`
		Item struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"item"`
	}
	if json.Unmarshal(line, &ev) != nil {
		return
	}
	if ev.Type != "item.completed" || ev.Item.Type == "reasoning" || ev.Item.Type == "error" {
		return
	}
	st.Turns++
	if ev.Item.Type == "agent_message" && ev.Item.Text != "" {
		st.Texts = append(st.Texts, ev.Item.Text)
	}
}

func parseFake(line []byte, st *Stream) {
	var ev struct {
		Type  string `json:"type"`
		Text  string `json:"text"`
		Model string `json:"model"`
	}
	if json.Unmarshal(bytes.TrimSpace(line), &ev) != nil {
		return
	}
	switch ev.Type {
	case "init":
		st.Model = ev.Model
	case "turn":
		st.Turns++
	case "text":
		st.Texts = append(st.Texts, ev.Text)
	}
}
