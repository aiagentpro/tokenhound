package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
)

// TestSubdirScanRepoPaths: a scan of a subdirectory of a git repository records
// meta.path_prefix, and gha file= and SARIF URIs are repository paths, both rendered
// directly and through report --from; the JSON location path stays root-relative.
func TestSubdirScanRepoPaths(t *testing.T) {
	key := cliKey(t, "openai", 41)
	repo := gitxtest.New(t)
	repo.Write("sub/dir/a.env", "# x\n\nOPENAI_API_KEY="+key+"\n")
	repo.Commit("add", "Ann Lee", cliDay0)
	sub := filepath.Join(repo.Dir, "sub", "dir")
	out := t.TempDir()

	r := runWith(t, scanDeps(t), "scan", sub, "--no-verify", "--include-test-keys", "--format", "json,sarif,gha", "-o", out)
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	js := read("tokenhound.json")
	rep := decodeReport(t, js)
	if rep.Meta.PathPrefix != "sub/dir" || len(rep.Findings) != 1 || rep.Findings[0].Locations[0].Path != "a.env" {
		t.Fatalf("meta.path_prefix = %q findings = %+v", rep.Meta.PathPrefix, rep.Findings)
	}
	if gha := read("tokenhound.gha.txt"); !strings.Contains(gha, "file=sub/dir/a.env,line=3,") {
		t.Errorf("gha = %q", gha)
	}
	if sarif := read("tokenhound.sarif"); !strings.Contains(sarif, `"uri": "sub/dir/a.env"`) {
		t.Errorf("sarif has no repository path")
	}

	from := filepath.Join(out, "tokenhound.json")
	r = runWith(t, scanDeps(t), "report", "--from", from, "--format", "gha", "--quiet")
	if !strings.Contains(r.stdout, "file=sub/dir/a.env,line=3,") {
		t.Errorf("report --from gha = %q", r.stdout)
	}
	r = runWith(t, scanDeps(t), "report", "--from", from, "--format", "sarif", "--quiet")
	if !strings.Contains(r.stdout, `"uri": "sub/dir/a.env"`) {
		t.Errorf("report --from sarif has no repository path")
	}

	// At the top level there is no prefix.
	r = runWith(t, scanDeps(t), "scan", repo.Dir, "--no-verify", "--include-test-keys", "--format", "gha")
	if !strings.Contains(r.stdout, "file=sub/dir/a.env,line=3,") {
		t.Errorf("top-level gha = %q", r.stdout)
	}
	// Outside git there is none either.
	plain := writeFiles(t, map[string]string{"a.env": "OPENAI_API_KEY=" + key + "\n"})
	r = runWith(t, scanDeps(t), "scan", plain, "--no-verify", "--include-test-keys", "--format", "json")
	if rep := decodeReport(t, r.stdout); rep.Meta.PathPrefix != "" || strings.Contains(r.stdout, "path_prefix") {
		t.Errorf("outside git: path_prefix = %q", rep.Meta.PathPrefix)
	}
}
