package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// TestGHAPathPrefix: with Meta.PathPrefix set (a scan of a subdirectory), file= of a
// file location is the repository path; staged paths and line-less kinds are
// unchanged.
func TestGHAPathPrefix(t *testing.T) {
	f := liveF("th_0000000000000001", "openai", 310, fileLoc("a.env", 3),
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationStaged, Path: "sub/dir/a.env", Line: 3},
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationCommit, Path: "sub/dir/a.env", Line: 3, Commit: "0123456789abcdef"})
	r := ghaReport(f)
	r.Meta.PathPrefix = "sub/dir"
	var b bytes.Buffer
	if err := GHA(&b, r, GHAOptions{}); err != nil {
		t.Fatal(err)
	}
	want := "::error file=sub/dir/a.env,line=3,title=Live OpenAI key ($310/day at risk)::sk-pro...a1b2 (164).\n" +
		"::error file=sub/dir/a.env,line=3,title=Live OpenAI key ($310/day at risk)::sk-pro...a1b2 (164).\n" +
		"::error title=Live OpenAI key ($310/day at risk)::sk-pro...a1b2 (164) in commit 0123456789ab sub/dir/a.env:3.\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
	// Render through the registry takes the same prefix (report --from).
	var viaRender bytes.Buffer
	if err := Render(&viaRender, FormatGHA, r); err != nil || viaRender.String() != want {
		t.Errorf("Render = %q %v", viaRender.String(), err)
	}
	r.Meta.PathPrefix = ""
	b.Reset()
	_ = GHA(&b, r, GHAOptions{})
	if !strings.HasPrefix(b.String(), "::error file=a.env,line=3,") {
		t.Errorf("no prefix: %q", b.String())
	}
}

// TestSARIFPathPrefix: file and notebook artifact URIs join Meta.PathPrefix; staged
// and commit URIs are already repository paths.
func TestSARIFPathPrefix(t *testing.T) {
	f := liveF("th_0000000000000001", "openai", 310, fileLoc("a b.env", 3),
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationNotebook, Path: "nb.ipynb", Line: 2, Cell: 1},
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationStaged, Path: "sub/dir/c.env", Line: 1},
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationCommit, Path: "sub/dir/d.env", Line: 1, Commit: "0123456789abcdef"})
	r := ghaReport(f)
	r.Meta.PathPrefix = "sub/dir"
	var b bytes.Buffer
	if err := Render(&b, FormatSARIF, r); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Runs []struct {
			Results []struct {
				Locations []struct {
					PhysicalLocation struct {
						ArtifactLocation struct {
							URI string `json:"uri"`
						} `json:"artifactLocation"`
					} `json:"physicalLocation"`
				} `json:"locations"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(b.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, run := range doc.Runs {
		for _, res := range run.Results {
			for _, l := range res.Locations {
				got = append(got, l.PhysicalLocation.ArtifactLocation.URI)
			}
		}
	}
	want := []string{"sub/dir/a%20b.env", "sub/dir/nb.ipynb", "sub/dir/c.env", "sub/dir/d.env"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("uris = %q, want %q", got, want)
	}
}

// capFindings returns n live findings (one location each) with ids from start.
func capFindings(start, n int, mk func(id string, loc tokenhound.Location) tokenhound.Finding) []tokenhound.Finding {
	out := make([]tokenhound.Finding, n)
	for i := range n {
		out[i] = mk(fmt.Sprintf("th_%016x", start+i), fileLoc(fmt.Sprintf("f%02d.env", start+i), 1))
	}
	return out
}

func liveAt(id string, l tokenhound.Location) tokenhound.Finding { return liveF(id, "openai", 1, l) }
func deadAt(id string, l tokenhound.Location) tokenhound.Finding {
	f := deadF(id)
	f.Locations = []tokenhound.Location{l}
	return f
}

// TestGHACap: at most 10 lines per level in Report order; when any line is left out,
// notices keep 9 slots and one closing notice counts what was not shown.
func TestGHACap(t *testing.T) {
	count := func(s, level string) int { return strings.Count(s, "::"+level+" ") }
	render := func(fs []tokenhound.Finding) string {
		var b bytes.Buffer
		if err := GHA(&b, ghaReport(fs...), GHAOptions{}); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}

	// 25 errors: the first 10 in order, then the summary for 15.
	out := render(capFindings(1, 25, liveAt))
	golden(t, "gha-capped.txt.golden", out)
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 11 || count(out, "error") != 10 || !strings.Contains(lines[0], "file=f01.env") || !strings.Contains(lines[9], "file=f10.env") ||
		lines[10] != "::notice title=TokenHound::15 more annotations not shown (GitHub shows 10 per level per step); see tokenhound.sarif or the code scanning results." {
		t.Errorf("25 errors:\n%s", out)
	}

	// Exactly 10 per level: nothing left out, no summary.
	out = render(append(capFindings(1, 10, liveAt), capFindings(11, 10, deadAt)...))
	if count(out, "error") != 10 || count(out, "notice") != 10 || strings.Contains(out, "TokenHound") {
		t.Errorf("10+10:\n%s", out)
	}

	// 11 notices: 9 shown plus the summary for 2.
	out = render(capFindings(1, 11, deadAt))
	if count(out, "notice") != 10 || !strings.HasSuffix(out, "::notice title=TokenHound::2 more annotations not shown (GitHub shows 10 per level per step); see tokenhound.sarif or the code scanning results.\n") {
		t.Errorf("11 notices:\n%s", out)
	}

	// 11 errors and 10 notices: the notice slot goes to the summary (1 error + 1 notice hidden).
	out = render(append(capFindings(1, 11, liveAt), capFindings(12, 10, deadAt)...))
	if count(out, "error") != 10 || count(out, "notice") != 10 ||
		!strings.Contains(out, "::notice title=TokenHound::2 more annotations not shown") {
		t.Errorf("11+10:\n%s", out)
	}
	// One hidden line is singular.
	out = render(capFindings(1, 11, liveAt))
	if !strings.Contains(out, "::notice title=TokenHound::1 more annotation not shown") {
		t.Errorf("11 errors:\n%s", out)
	}
}
