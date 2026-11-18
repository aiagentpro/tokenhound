package mcpserver

import (
	"bytes"
	"context"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aiagentpro/tokenhound/pkg/report"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// VerifyStatusInput are the arguments of verify_status.
type VerifyStatusInput struct {
	IDs     []string `json:"ids,omitempty" jsonschema:"finding ids from the last scan; empty means every unsuppressed finding"`
	Refresh bool     `json:"refresh,omitempty" jsonschema:"run the last scan again first and keep its results"`
}

// VerifyStatusResult is the structured result of verify_status.
type VerifyStatusResult struct {
	Findings []StatusRow `json:"findings" jsonschema:"one entry per requested finding"`
}

// StatusRow is the verification status of one finding.
type StatusRow struct {
	ID           string `json:"id" jsonschema:"finding id"`
	Status       string `json:"status" jsonschema:"live, dead, unknown, rate-limited or not-verified"`
	StatusReason string `json:"status_reason" jsonschema:"why the status was given, for example unpaired or verification_off"`
	Verified     bool   `json:"verified" jsonschema:"true when a verification call answered"`
}

func (s *server) verifyStatus(ctx context.Context, req *mcp.CallToolRequest, in VerifyStatusInput) (*mcp.CallToolResult, VerifyStatusResult, error) {
	st := s.state(req.Session)
	rep, args := st.last()
	if rep == nil {
		return nil, VerifyStatusResult{}, errNoScan
	}
	if in.Refresh {
		var err error
		if rep, err = s.run(ctx, req, st, args); err != nil {
			return nil, VerifyStatusResult{}, err
		}
	}
	out := VerifyStatusResult{Findings: []StatusRow{}}
	row := func(f tokenhound.Finding) StatusRow {
		return StatusRow{ID: ascii(f.ID), Status: ascii(string(f.Status)), StatusReason: ascii(f.StatusReason), Verified: f.Verified}
	}
	if len(in.IDs) == 0 {
		for _, f := range rep.Findings {
			if !f.Suppressed {
				out.Findings = append(out.Findings, row(f))
			}
		}
	}
	for _, id := range in.IDs {
		f, ok := findingByID(rep, id)
		if !ok {
			return nil, VerifyStatusResult{}, unknownID(id)
		}
		out.Findings = append(out.Findings, row(f))
	}
	lines := headline(rep)
	for i, r := range out.Findings {
		lines += "\n" + strconv.Itoa(i+1) + ". " + r.ID + " " + r.Status
		if r.StatusReason != "" {
			lines += " (" + r.StatusReason + ")"
		}
	}
	return textResult(lines), out, nil
}

// findingByID returns the finding of rep with id.
func findingByID(rep *tokenhound.Report, id string) (tokenhound.Finding, bool) {
	for _, f := range rep.Findings {
		if f.ID == id {
			return f, true
		}
	}
	return tokenhound.Finding{}, false
}

// FixPlanInput are the arguments of fix_plan.
type FixPlanInput struct {
	ID string `json:"id" jsonschema:"finding id from the last scan (th_ plus 16 hex characters)"`
}

// FixPlanResult is the structured result of fix_plan.
type FixPlanResult struct {
	ID       string    `json:"id" jsonschema:"finding id"`
	Provider string    `json:"provider" jsonschema:"provider id"`
	Status   string    `json:"status" jsonschema:"verification status"`
	Redacted string    `json:"redacted" jsonschema:"redacted form of the key"`
	Steps    []FixStep `json:"steps" jsonschema:"the steps to contain the key, in order"`
}

// FixStep is one step of a fix plan.
type FixStep struct {
	N         int      `json:"n" jsonschema:"1-based step number"`
	Kind      string   `json:"kind" jsonschema:"revoke, replace, purge, check_usage or scopekeeper"`
	Title     string   `json:"title" jsonschema:"what to do"`
	Detail    string   `json:"detail,omitempty" jsonschema:"plain-text detail; lines separated by newlines"`
	URL       string   `json:"url,omitempty" jsonschema:"provider page for the step"`
	Command   string   `json:"command,omitempty" jsonschema:"plain-text command to run"`
	Locations []string `json:"locations,omitempty" jsonschema:"path:line of each place the step applies to"`
}

func (s *server) fixPlan(_ context.Context, req *mcp.CallToolRequest, in FixPlanInput) (*mcp.CallToolResult, FixPlanResult, error) {
	rep, _ := s.state(req.Session).last()
	if rep == nil {
		return nil, FixPlanResult{}, errNoScan
	}
	f, ok := findingByID(rep, in.ID)
	if !ok {
		return nil, FixPlanResult{}, unknownID(in.ID)
	}
	plan := tokenhound.FixPlan(f)
	var buf bytes.Buffer
	if err := report.RenderFix(&buf, report.FormatTerminal, rep, f, plan, report.TerminalOptions{}); err != nil {
		return nil, FixPlanResult{}, errRender
	}
	out := FixPlanResult{
		ID: ascii(f.ID), Provider: ascii(f.Provider), Status: ascii(string(f.Status)), Redacted: ascii(f.Redacted),
		Steps: []FixStep{},
	}
	for _, st := range plan.Steps {
		step := FixStep{
			N: st.N, Kind: ascii(string(st.Kind)), Title: ascii(st.Title), Detail: asciiLines(st.Detail),
			URL: ascii(st.URL), Command: ascii(st.Command),
		}
		for _, l := range st.Locations {
			step.Locations = append(step.Locations, locationText(l))
		}
		out.Steps = append(out.Steps, step)
	}
	return textResult(buf.String()), out, nil
}

// ReportInput are the arguments of report.
type ReportInput struct {
	Format string `json:"format" jsonschema:"json, sarif, badge (SVG) or card (PNG image)"`
}

// ReportResult is the structured result of report.
type ReportResult struct {
	Format   string `json:"format" jsonschema:"the rendered format"`
	MIMEType string `json:"mime_type" jsonschema:"media type of the rendered output"`
	Bytes    int    `json:"bytes" jsonschema:"size of the rendered output in bytes"`
}

// reportFormats are the formats report renders, with their media types.
var reportFormats = map[string]string{
	report.FormatJSON:  "application/json",
	report.FormatSARIF: "application/sarif+json",
	report.FormatBadge: "image/svg+xml",
	report.FormatCard:  "image/png",
}

func (s *server) report(_ context.Context, req *mcp.CallToolRequest, in ReportInput) (*mcp.CallToolResult, ReportResult, error) {
	mime, ok := reportFormats[in.Format]
	if !ok {
		return nil, ReportResult{}, errFormat
	}
	rep, _ := s.state(req.Session).last()
	if rep == nil {
		return nil, ReportResult{}, errNoScan
	}
	var buf bytes.Buffer
	out := ReportResult{Format: in.Format, MIMEType: mime}
	if in.Format == report.FormatCard {
		card := report.CardDataFrom(rep, "")
		if err := report.RenderCard(&buf, card); err != nil {
			return nil, ReportResult{}, errRender
		}
		out.Bytes = buf.Len()
		return &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.ImageContent{Data: buf.Bytes(), MIMEType: mime},
			&mcp.TextContent{Text: ascii(report.CardAltText(card))},
		}}, out, nil
	}
	if err := report.Render(&buf, in.Format, rep); err != nil {
		return nil, ReportResult{}, errRender
	}
	out.Bytes = buf.Len()
	return textResult(buf.String()), out, nil
}
