package hook

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/registry"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

func finding(provider string, st tokenhound.Status, conf tokenhound.Confidence, redacted string) tokenhound.Finding {
	return tokenhound.Finding{Provider: provider, Status: st, Confidence: conf, Redacted: redacted}
}

func report(fs ...tokenhound.Finding) *tokenhound.Report {
	return &tokenhound.Report{
		Providers: map[string]tokenhound.ProviderInfo{
			"openai":  {Name: "OpenAI", EnvVar: "OPENAI_API_KEY"},
			"mistral": {Name: "Mistral", EnvVar: "MISTRAL_API_KEY"},
			"generic": {Name: "Generic"},
		},
		Findings: fs,
	}
}

func TestClassifyTable(t *testing.T) {
	statuses := []tokenhound.Status{
		tokenhound.StatusLive, tokenhound.StatusDead, tokenhound.StatusUnknown,
		tokenhound.StatusRateLimited, tokenhound.StatusNotVerified, tokenhound.Status("bogus"),
	}
	confs := []tokenhound.Confidence{tokenhound.ConfidenceHigh, tokenhound.ConfidenceMedium, tokenhound.ConfidenceLow}
	want := func(st tokenhound.Status, c tokenhound.Confidence, mode string) Action {
		var act Action
		switch {
		case st == tokenhound.StatusLive:
			act = ActionBlock
		case st == tokenhound.StatusDead:
			act = ActionWarn
		case c == tokenhound.ConfidenceHigh:
			act = ActionBlock
		default:
			act = ActionWarn
		}
		if mode == ModeWarn && act == ActionBlock {
			act = ActionWarn
		}
		return act
	}
	for _, mode := range []string{"", ModeBlock, ModeWarn} {
		for _, st := range statuses {
			for _, c := range confs {
				f := finding("openai", st, c, "x")
				if got, w := Classify(f, mode), want(st, c, mode); got != w {
					t.Errorf("mode %q %s/%s: got %s want %s", mode, st, c, got, w)
				}
				f.Suppressed = true
				if got := Classify(f, mode); got != ActionAllow {
					t.Errorf("suppressed %s/%s: %s", st, c, got)
				}
				f.Suppressed = false
				old := false
				f.NewVsBaseline = &old
				if got := Classify(f, mode); got != ActionAllow {
					t.Errorf("baselined %s/%s: %s", st, c, got)
				}
				isNew := true
				f.NewVsBaseline = &isNew
				if got, w := Classify(f, mode), want(st, c, mode); got != w {
					t.Errorf("new vs baseline %s/%s: %s", st, c, got)
				}
			}
		}
	}
}

func TestDecideOrderAndMore(t *testing.T) {
	dead := finding("openai", tokenhound.StatusDead, tokenhound.ConfidenceHigh, "dead")
	unver := finding("openai", tokenhound.StatusNotVerified, tokenhound.ConfidenceHigh, "unver")
	live := finding("openai", tokenhound.StatusLive, tokenhound.ConfidenceHigh, "live")
	live2 := finding("openai", tokenhound.StatusLive, tokenhound.ConfidenceHigh, "live2")
	sup := finding("openai", tokenhound.StatusLive, tokenhound.ConfidenceHigh, "sup")
	sup.Suppressed = true

	d := Decide(report(dead, unver, live, live2, sup), ModeBlock)
	if d.Action != ActionBlock || d.Finding.Redacted != "live" || d.More != 3 {
		t.Errorf("block: %s %q +%d", d.Action, d.Finding.Redacted, d.More)
	}
	d = Decide(report(dead, unver), ModeBlock)
	if d.Action != ActionBlock || d.Finding.Redacted != "unver" || d.More != 1 {
		t.Errorf("unverified first among blocks: %s %q +%d", d.Action, d.Finding.Redacted, d.More)
	}
	d = Decide(report(dead, unver, live), ModeWarn)
	if d.Action != ActionWarn || d.Finding.Redacted != "live" || d.More != 2 {
		t.Errorf("warn mode, live first: %s %q +%d", d.Action, d.Finding.Redacted, d.More)
	}
	d = Decide(report(sup), ModeBlock)
	if d.Action != ActionAllow || d.Finding != nil || d.More != 0 {
		t.Errorf("suppressed only: %+v", d)
	}
	if d := Decide(nil, ModeBlock); d.Action != ActionAllow {
		t.Errorf("nil report: %+v", d)
	}
	if Message(Decision{}, KindBash, nil) != "" {
		t.Error("message of allow is not empty")
	}
}

func TestMessages(t *testing.T) {
	tests := []struct {
		name string
		f    tokenhound.Finding
		mode string
		kind string
		more int
		want string
	}{
		{"live", finding("openai", tokenhound.StatusLive, tokenhound.ConfidenceHigh, "sk-pro...a1b2 (51)"), ModeBlock, KindBash, 0,
			"Blocked: this Bash command contains a live OpenAI key (sk-pro...a1b2 (51)). Use $OPENAI_API_KEY instead and keep the key in your shell env or a secret manager."},
		{"unverified", finding("openai", tokenhound.StatusUnknown, tokenhound.ConfidenceHigh, "c"), ModeBlock, KindFileWrite, 0,
			"Blocked: this file write contains an unverified OpenAI key (c). Use $OPENAI_API_KEY instead and keep the key in your shell env or a secret manager."},
		{"dead", finding("openai", tokenhound.StatusDead, tokenhound.ConfidenceHigh, "c"), ModeBlock, KindFileEdit, 0,
			"Warning: this file edit contains a dead OpenAI key (c). Use $OPENAI_API_KEY instead and keep the key in your shell env or a secret manager."},
		{"medium", finding("mistral", tokenhound.StatusNotVerified, tokenhound.ConfidenceMedium, "c"), ModeBlock, KindMCP, 2,
			"Warning: this MCP call contains an unverified Mistral key (c) (+2 more). Use $MISTRAL_API_KEY instead and keep the key in your shell env or a secret manager."},
		{"no env var", finding("generic", tokenhound.StatusNotVerified, tokenhound.ConfidenceLow, "c"), ModeBlock, KindBash, 0,
			"Warning: this Bash command contains an unverified Generic key (c). Use an environment variable instead and keep the key in your shell env or a secret manager."},
		{"unknown provider", finding("nope", tokenhound.StatusLive, tokenhound.ConfidenceHigh, "c\ndé"), ModeWarn, KindBash, 0,
			"Warning: this Bash command contains a live nope key (c d?). Use an environment variable instead and keep the key in your shell env or a secret manager."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := tt.f
			d := Decision{Action: Classify(f, tt.mode), Finding: &f, More: tt.more}
			if got := Message(d, tt.kind, report(f)); got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestErrorMessage(t *testing.T) {
	if got := ErrorMessage(CodeConfigInvalid, false); got != "TokenHound hook error: config invalid (config_invalid). Tool call allowed." {
		t.Errorf("got %q", got)
	}
	if got := ErrorMessage(CodeScanFailed, true); got != "TokenHound hook error: scan failed (scan_failed). Tool call blocked." {
		t.Errorf("got %q", got)
	}
	if got := ErrorMessage("other", false); !strings.Contains(got, "internal error (other)") {
		t.Errorf("got %q", got)
	}
	for _, a := range []Action{ActionAllow, ActionWarn, ActionBlock} {
		if a.String() == "" {
			t.Errorf("action %d has no name", a)
		}
	}
}

// fakeAdapter records the decision.
type fakeAdapter struct {
	prop     Proposal
	parseErr error
	panicky  bool
	got      []string
}

func (f *fakeAdapter) Name() string { return "fake" }
func (f *fakeAdapter) Parse(r io.Reader) (Proposal, error) {
	if f.panicky {
		panic("boom")
	}
	_, _ = io.ReadAll(r)
	return f.prop, f.parseErr
}
func (f *fakeAdapter) Allow()            { f.got = append(f.got, "allow") }
func (f *fakeAdapter) Warn(msg string)   { f.got = append(f.got, "warn: "+msg) }
func (f *fakeAdapter) Block(msg string)  { f.got = append(f.got, "block: "+msg) }
func (f *fakeAdapter) Error(msg string)  { f.got = append(f.got, "error: "+msg) }
func (f *fakeAdapter) Notice(msg string) { f.got = append(f.got, "notice: "+msg) }
func (f *fakeAdapter) ExitCode() int     { return 7 }

func scanReturning(rep *tokenhound.Report, err error) ScanFunc {
	return func(context.Context, tokenhound.Options) (*tokenhound.Report, error) { return rep, err }
}

func TestRunOutcomes(t *testing.T) {
	bash := Proposal{Tool: "Bash", Kind: KindBash, Content: "x"}
	live := report(finding("openai", tokenhound.StatusLive, tokenhound.ConfidenceHigh, "c"))
	timedOut := report()
	timedOut.Warnings = []tokenhound.Warning{{Code: tokenhound.CodeTimeout}}
	tooLarge := report()
	tooLarge.Warnings = []tokenhound.Warning{{Code: tokenhound.CodeFileTooLarge}}
	benign := report()
	benign.Warnings = []tokenhound.Warning{{Code: tokenhound.CodeUntrustedConfigKey}}
	tests := []struct {
		name string
		ad   *fakeAdapter
		cfg  Config
		want []string
	}{
		{"not checked", &fakeAdapter{prop: Proposal{Tool: "Read"}}, Config{Scan: func(context.Context, tokenhound.Options) (*tokenhound.Report, error) {
			panic("scanned a tool that is not checked")
		}}, []string{"allow"}},
		{"clean", &fakeAdapter{prop: bash}, Config{Scan: scanReturning(report(), nil)}, []string{"allow"}},
		{"benign warning", &fakeAdapter{prop: bash}, Config{Scan: scanReturning(benign, nil)}, []string{"allow"}},
		{"block", &fakeAdapter{prop: bash}, Config{Scan: scanReturning(live, nil)}, []string{"block: Blocked: this Bash command contains a live OpenAI key (c). Use $OPENAI_API_KEY instead and keep the key in your shell env or a secret manager."}},
		{"warn mode", &fakeAdapter{prop: bash}, Config{Mode: ModeWarn, Scan: scanReturning(live, nil)}, []string{"warn: Warning: this Bash command contains a live OpenAI key (c). Use $OPENAI_API_KEY instead and keep the key in your shell env or a secret manager."}},
		{"notices first", &fakeAdapter{prop: bash}, Config{Notices: []string{"n1"}, Scan: scanReturning(report(), nil)}, []string{"notice: n1", "allow"}},
		{"config invalid", &fakeAdapter{prop: bash}, Config{ConfigInvalid: true}, []string{"error: " + ErrorMessage(CodeConfigInvalid, false)}},
		{"config invalid block", &fakeAdapter{prop: bash}, Config{ConfigInvalid: true, OnError: OnErrorBlock}, []string{"block: " + ErrorMessage(CodeConfigInvalid, true)}},
		{"payload invalid", &fakeAdapter{parseErr: errors.New("x")}, Config{}, []string{"error: " + ErrorMessage(CodePayloadInvalid, false)}},
		{"panic", &fakeAdapter{panicky: true}, Config{OnError: OnErrorBlock}, []string{"block: " + ErrorMessage(CodeInternalPanic, true)}},
		{"scan error", &fakeAdapter{prop: bash}, Config{Scan: scanReturning(nil, errors.New("secret detail"))}, []string{"error: " + ErrorMessage(CodeScanFailed, false)}},
		{"nil report", &fakeAdapter{prop: bash}, Config{Scan: scanReturning(nil, nil)}, []string{"error: " + ErrorMessage(CodeScanFailed, false)}},
		{"no scan func", &fakeAdapter{prop: bash}, Config{}, []string{"error: " + ErrorMessage(CodeScanFailed, false)}},
		{"timeout warning", &fakeAdapter{prop: bash}, Config{Scan: scanReturning(timedOut, nil)}, []string{"error: " + ErrorMessage(CodeScanFailed, false)}},
		{"too large", &fakeAdapter{prop: bash}, Config{Scan: scanReturning(tooLarge, nil)}, []string{"error: " + ErrorMessage(CodeScanFailed, false)}},
		{"scan panic", &fakeAdapter{prop: bash}, Config{Scan: func(context.Context, tokenhound.Options) (*tokenhound.Report, error) {
			panic("in scan")
		}}, []string{"error: " + ErrorMessage(CodeInternalPanic, false)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if code := Run(context.Background(), tt.ad, strings.NewReader("{}"), tt.cfg); code != 7 {
				t.Errorf("code %d, want the adapter's", code)
			}
			if strings.Join(tt.ad.got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("got  %q\nwant %q", tt.ad.got, tt.want)
			}
		})
	}
}

// TestRunBackstop: a scan that never returns is cut at the backstop as scan_failed.
func TestRunBackstop(t *testing.T) {
	ad := &fakeAdapter{prop: Proposal{Tool: "Bash", Kind: KindBash}}
	hang := func(ctx context.Context, _ tokenhound.Options) (*tokenhound.Report, error) {
		<-ctx.Done()
		time.Sleep(time.Second) // ignores the context for a while
		return report(), nil
	}
	start := time.Now()
	Run(context.Background(), ad, strings.NewReader(""), Config{Backstop: 100 * time.Millisecond, Scan: hang})
	if el := time.Since(start); el > 900*time.Millisecond {
		t.Errorf("took %v", el)
	}
	if len(ad.got) != 1 || ad.got[0] != "error: "+ErrorMessage(CodeScanFailed, false) {
		t.Errorf("got %q", ad.got)
	}
}

// TestScanOptions: the hook scans one Reader source with the hook target, inline
// allow off, the verify deadline and no timeout of its own.
func TestScanOptions(t *testing.T) {
	base := tokenhound.Options{Timeout: time.Second, IncludeTestKeys: true}
	var seen tokenhound.Options
	ad := &fakeAdapter{prop: Proposal{Tool: "Bash", Kind: KindBash, Content: "echo hi"}}
	Run(context.Background(), ad, strings.NewReader(""), Config{Options: base, Scan: func(_ context.Context, o tokenhound.Options) (*tokenhound.Report, error) {
		seen = o
		return report(), nil
	}})
	if len(seen.Sources) != 1 || seen.Sources[0].String() != "hook:fake" || !seen.NoInlineAllow ||
		seen.Verify.Deadline != VerifyDeadline || seen.Timeout != 0 || !seen.IncludeTestKeys {
		t.Errorf("options %+v", seen)
	}
}

// TestRunRealScan runs the real public scan offline on a proposal with an inline
// allow marker: the key is still blocked, reported under the hook target.
func TestRunRealScan(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	key, err := keygen.Key(reg, "openai", 21)
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	payload := `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"export K=` + key + ` # tokenhound:allow"}}`
	var rep *tokenhound.Report
	cfg := Config{
		Options: tokenhound.Options{IncludeTestKeys: true, Verify: tokenhound.VerifyOptions{Disabled: true}},
		Scan: func(ctx context.Context, o tokenhound.Options) (*tokenhound.Report, error) {
			res, err := tokenhound.Scan(ctx, o)
			if err != nil {
				return nil, err
			}
			rep = res.Wait()
			return rep, nil
		},
	}
	if code := Run(context.Background(), NewClaudeCode(&out, &errOut), strings.NewReader(payload), cfg); code != 0 {
		t.Errorf("code %d", code)
	}
	if !strings.Contains(out.String(), `"permissionDecision":"deny"`) || !strings.Contains(out.String(), "unverified OpenAI key") {
		t.Errorf("stdout %q", out.String())
	}
	if strings.Contains(out.String(), key) || errOut.Len() != 0 {
		t.Errorf("leak or stderr: %q %q", out.String(), errOut.String())
	}
	if rep == nil || len(rep.Findings) != 1 || rep.Findings[0].Locations[0].Target.ID != "hook:claude-code" {
		t.Fatalf("report %+v", rep)
	}
}

// TestMessageDetectorEnvVar (Story 4.25): the suggested variable comes from the
// detector when its registry pattern names one (a Claude Code OAuth token belongs in
// CLAUDE_CODE_OAUTH_TOKEN, not ANTHROPIC_API_KEY); a session key gets no variable; an
// Anthropic API key keeps the provider's.
func TestMessageDetectorEnvVar(t *testing.T) {
	rep := &tokenhound.Report{
		Providers: map[string]tokenhound.ProviderInfo{"anthropic": {Name: "Anthropic", EnvVar: "ANTHROPIC_API_KEY"}},
		Detectors: map[string]tokenhound.DetectorInfo{
			"anthropic.api-key":     {Provider: "anthropic", Name: "api-key"},
			"anthropic.oauth-token": {Provider: "anthropic", Name: "oauth-token", EnvVar: "CLAUDE_CODE_OAUTH_TOKEN"},
			"anthropic.session-key": {Provider: "anthropic", Name: "session-key", NoEnvVar: true},
		},
	}
	for det, want := range map[string]string{
		"anthropic.api-key":     "Blocked: this file write contains an unverified Anthropic key (c). Use $ANTHROPIC_API_KEY instead and keep the key in your shell env or a secret manager.",
		"anthropic.oauth-token": "Blocked: this file write contains an unverified Anthropic key (c). Use $CLAUDE_CODE_OAUTH_TOKEN instead and keep the key in your shell env or a secret manager.",
		"anthropic.session-key": "Blocked: this file write contains an unverified Anthropic key (c). Remove it and keep the key out of commands, files and chats.",
	} {
		f := finding("anthropic", tokenhound.StatusNotVerified, tokenhound.ConfidenceHigh, "c")
		f.Detector = det
		if got := Message(Decision{Action: ActionBlock, Finding: &f}, KindFileWrite, rep); got != want {
			t.Errorf("%s:\ngot  %q\nwant %q", det, got, want)
		}
	}
}
