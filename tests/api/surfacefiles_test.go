package api_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

// surfaceFilesScan scans sources offline with test keys kept and returns the Report.
func surfaceFilesScan(t *testing.T, mod func(*tokenhound.Options), sources ...tokenhound.Source) *tokenhound.Report {
	t.Helper()
	opts := tokenhound.Options{Sources: sources, Verify: tokenhound.VerifyOptions{Disabled: true}, IncludeTestKeys: true}
	if mod != nil {
		mod(&opts)
	}
	res, err := tokenhound.Scan(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return res.Wait()
}

// TestSurfaceFiles: SurfaceFiles reads exactly the named files with the surface's
// parser and fields (json settings, jsonl transcripts), skips missing files and
// reads nothing else.
func TestSurfaceFiles(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	key := func(seed uint64) string {
		k, err := keygen.Key(reg, "openai", seed)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	inEnv, inModel, inLine, notListed := key(81), key(82), key(83), key(84)
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// env.* is a claude-code field; "model" is not, so its key is not extracted.
	settings := write("settings.json", `{"env": {"OPENAI_API_KEY": "`+inEnv+`"}, "model": "`+inModel+`"}`)
	transcript := write("projects/p/s.jsonl", `{"type":"user","message":{"content":"hello"}}`+"\n"+
		`{"type":"user","message":{"content":"use `+inLine+`"}}`+"\n")
	other := write("other.json", `{"env": {"K": "`+notListed+`"}}`)
	missing := filepath.Join(dir, "missing.json")

	rep := surfaceFilesScan(t, nil,
		tokenhound.SurfaceFiles("claude-code", settings, missing, settings),
		tokenhound.SurfaceFiles("claude-code-transcripts", transcript))
	if len(rep.Findings) != 2 {
		t.Fatalf("findings %+v", rep.Findings)
	}
	// Generated keys of one provider can share a redacted form, so findings are told
	// apart by their surface.
	bySurface := map[string]tokenhound.Finding{}
	for _, f := range rep.Findings {
		bySurface[f.Locations[0].SurfaceID] = f
	}
	set, ok := bySurface["claude-code"]
	if !ok {
		t.Fatalf("settings key not found: %+v", rep.Findings)
	}
	loc := set.Locations[0]
	if loc.Kind != tokenhound.LocationSurface || loc.SurfaceID != "claude-code" || loc.Path != filepath.ToSlash(settings) ||
		loc.Target.Kind != tokenhound.TargetMachine {
		t.Errorf("settings location %+v", loc)
	}
	if set.Redacted != leakcheck.Redacted(inEnv) || len(set.Locations) != 1 {
		t.Errorf("settings finding %+v", set)
	}
	tr, ok := bySurface["claude-code-transcripts"]
	if !ok {
		t.Fatalf("transcript key not found: %+v", rep.Findings)
	}
	if tr.Redacted != leakcheck.Redacted(inLine) || len(tr.Locations) != 1 {
		t.Errorf("transcript finding %+v", tr)
	}
	if l := tr.Locations[0]; l.SurfaceID != "claude-code-transcripts" || l.Line != 2 || l.Path != filepath.ToSlash(transcript) {
		t.Errorf("transcript location %+v", l)
	}
	if rep.Meta.FilesScanned != 2 {
		t.Errorf("files scanned %d, want 2 (other.json must not be read: %s)", rep.Meta.FilesScanned, other)
	}
	if len(rep.Warnings) != 0 {
		t.Errorf("warnings %+v", rep.Warnings)
	}
	status := map[string]string{}
	for _, s := range rep.SurfacesChecked {
		status[s.SurfaceID] = s.Status
	}
	if len(status) != 2 || status["claude-code"] != tokenhound.SurfaceFound || status["claude-code-transcripts"] != tokenhound.SurfaceFound {
		t.Errorf("surfaces checked %v", status)
	}

	// Only missing files: nothing read, the surface is not installed.
	rep = surfaceFilesScan(t, nil, tokenhound.SurfaceFiles("claude-code", missing))
	if len(rep.Findings) != 0 || rep.Meta.FilesScanned != 0 || len(rep.SurfacesChecked) != 1 ||
		rep.SurfacesChecked[0].Status != tokenhound.SurfaceNotInstalled {
		t.Errorf("missing only: %+v %+v", rep.Findings, rep.SurfacesChecked)
	}

	// A transcript over the file size limit is skipped whole with file_too_large.
	rep = surfaceFilesScan(t, func(o *tokenhound.Options) { o.Limits.MaxFileBytes = 64 },
		tokenhound.SurfaceFiles("claude-code-transcripts", transcript))
	if len(rep.Findings) != 0 || len(rep.Warnings) != 1 || rep.Warnings[0].Code != tokenhound.CodeFileTooLarge {
		t.Errorf("too large: %+v %+v", rep.Findings, rep.Warnings)
	}

	// A path that is not a regular file warns and is not followed.
	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "link.json")
		if err := os.Symlink(other, link); err == nil {
			rep = surfaceFilesScan(t, nil, tokenhound.SurfaceFiles("claude-code", link))
			if len(rep.Findings) != 0 || len(rep.Warnings) != 1 || rep.Warnings[0].Code != tokenhound.CodeFileUnreadable {
				t.Errorf("symlink: %+v %+v", rep.Findings, rep.Warnings)
			}
		}
	}
	if got := tokenhound.SurfaceFiles("claude-code", settings).String(); got != "claude-code" {
		t.Errorf("String() = %q", got)
	}
	if tokenhound.SurfaceFiles("claude-code", settings) != tokenhound.SurfaceFiles("claude-code", settings) {
		t.Error("equal SurfaceFiles sources compare unequal")
	}
}

func TestSurfaceFilesInvalid(t *testing.T) {
	ctx := context.Background()
	f := filepath.Join(t.TempDir(), "settings.json")
	for name, s := range map[string]tokenhound.Source{
		"unknown surface": tokenhound.SurfaceFiles("no-such-surface", f),
		"no files":        tokenhound.SurfaceFiles("claude-code"),
		"empty file":      tokenhound.SurfaceFiles("claude-code", f, ""),
		"empty surface":   tokenhound.SurfaceFiles("", f),
	} {
		_, err := tokenhound.Scan(ctx, tokenhound.Options{Sources: []tokenhound.Source{s}})
		if !errors.Is(err, tokenhound.ErrInvalidOptions) || !errors.Is(err, tokenhound.ErrInvalidSource) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
