package cli

import (
	"bytes"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/aiagentpro/tokenhound/internal/registry"
)

// providerRow is one provider in `tokenhound providers`. The JSON wraps rows in an
// object so later flags (--surfaces, --spend) can add keys.
type providerRow struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Detectors  []string `json:"detectors"`
	VerifyHost string   `json:"verify_host"`
	RevokeURL  string   `json:"revoke_url"`
}

type providersOutput struct {
	Providers []providerRow `json:"providers"`
}

func (a *app) providersCmd() *cobra.Command {
	var spend bool
	cmd := &cobra.Command{
		Use:         "providers",
		Short:       "List the providers and detectors in the embedded registry",
		Args:        noArgs,
		Annotations: map[string]string{formatsAnnotation: formatTerminal + "," + formatJSON},
		RunE: func(*cobra.Command, []string) error {
			return a.runProviders(spend)
		},
	}
	cmd.Flags().BoolVar(&spend, "spend", false, "list each provider's spend tiers, limits, model, unit price and as_of date")
	return cmd
}

func (a *app) runProviders(spend bool) error {
	reg, err := a.loadRegistry()
	if err != nil {
		return err
	}
	if spend {
		return a.writeSpend(reg)
	}
	rows := providerRows(reg)
	if a.format == formatJSON {
		return writeJSON(a.stdout, providersOutput{Providers: rows})
	}
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
	writeRow := func(cells ...string) {
		for i, c := range cells {
			cells[i] = asciiText(strings.NewReplacer("\t", " ", "\n", " ").Replace(c))
		}
		_, _ = tw.Write([]byte(strings.Join(cells, "\t") + "\n"))
	}
	writeRow("ID", "NAME", "DETECTORS", "VERIFY HOST", "REVOKE URL")
	for _, r := range rows {
		writeRow(r.ID, r.Name, orDash(strings.Join(r.Detectors, ",")), orDash(r.VerifyHost), orDash(r.RevokeURL))
	}
	_ = tw.Flush() // writes to a bytes.Buffer, which never fails
	return writeOut(a.stdout, buf.Bytes())
}

// providerRows lists providers sorted by id, each with its pattern names in
// detector-id order.
func providerRows(reg *registry.Registry) []providerRow {
	names := map[string][]string{}
	for _, d := range reg.Detectors() {
		names[d.Provider] = append(names[d.Provider], d.Pattern.Name)
	}
	providers := reg.Providers()
	rows := make([]providerRow, 0, len(providers))
	for _, p := range providers {
		row := providerRow{
			ID:        p.ID,
			Name:      p.Name,
			Detectors: names[p.ID],
			RevokeURL: p.RevokeURL,
		}
		if row.Detectors == nil {
			row.Detectors = []string{}
		}
		if p.Verify != nil {
			row.VerifyHost = urlHost(p.Verify.URL)
		}
		rows = append(rows, row)
	}
	return rows
}

// urlHost returns the authority of an https URL without userinfo. It parses by hand
// because registry URLs may carry templated host labels that net/url rejects.
func urlHost(u string) string {
	_, rest, ok := strings.Cut(u, "://")
	if !ok {
		return ""
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		rest = rest[i+1:]
	}
	return rest
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
