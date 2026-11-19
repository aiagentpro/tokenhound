package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

// The fixture repository of the post-publish history scan (AD-16): a generated
// TOKENHOUNDTEST key committed by a fixed author at a fixed date, then removed, so
// only a history scan finds it.
const (
	fixtureProvider = "openai"
	fixtureAuthor   = "TokenHound Fixture"
	fixtureEmail    = "fixture@example.test"
	fixtureDate     = "2026-01-02T03:04:05Z"
	fixtureFile     = "config.env"
	defaultSeed     = 418
)

// Fixture is fixture.json: where the key was planted. It never holds the key; the
// checker regenerates it from the seed.
type Fixture struct {
	Commit   string `json:"commit"`
	Author   string `json:"author"`
	Date     string `json:"date"`
	Provider string `json:"provider"`
	Seed     uint64 `json:"seed"`
	Path     string `json:"path"`
}

func fixtureKey(seed uint64) (string, string) {
	reg, _, err := registry.Default()
	if err != nil {
		return "", "cannot load the embedded registry"
	}
	key, err := keygen.Key(reg, fixtureProvider, seed)
	if err != nil {
		return "", "cannot generate the fixture key"
	}
	return key, ""
}

// cmdFixture creates the fixture repository in an empty or missing directory.
func cmdFixture(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gates fixture", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "directory to create the repository in (empty or missing)")
	out := fs.String("o", "", "fixture.json to write")
	seed := fs.Uint64("seed", defaultSeed, "keygen seed")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *dir == "" || *out == "" {
		_, _ = fmt.Fprintln(stderr, "usage: gates fixture -dir <dir> -o <fixture.json> [-seed N]")
		return 2
	}
	if entries, err := os.ReadDir(*dir); err == nil && len(entries) > 0 {
		_, _ = fmt.Fprintf(stderr, "gates fixture: %s is not empty\n", *dir)
		return 2
	}
	key, msg := fixtureKey(*seed)
	if msg != "" {
		_, _ = fmt.Fprintln(stderr, "gates fixture: "+msg)
		return 2
	}
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		_, _ = fmt.Fprintf(stderr, "gates fixture: cannot create %s\n", *dir)
		return 2
	}
	env := append(os.Environ(),
		"GIT_AUTHOR_NAME="+fixtureAuthor, "GIT_AUTHOR_EMAIL="+fixtureEmail, "GIT_AUTHOR_DATE="+fixtureDate,
		"GIT_COMMITTER_NAME="+fixtureAuthor, "GIT_COMMITTER_EMAIL="+fixtureEmail, "GIT_COMMITTER_DATE="+fixtureDate,
		"GIT_CONFIG_NOSYSTEM=1")
	git := func(args ...string) (string, bool) {
		cmd := exec.Command("git", append([]string{"-C", *dir, "-c", "commit.gpgsign=false", "-c", "core.autocrlf=false", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
		cmd.Env = env
		var o bytes.Buffer
		cmd.Stdout, cmd.Stderr = &o, &o
		err := cmd.Run()
		return strings.TrimSpace(o.String()), err == nil
	}
	file := filepath.Join(*dir, fixtureFile)
	steps := []func() bool{
		func() bool { _, ok := git("init", "--quiet"); return ok },
		func() bool { return os.WriteFile(file, []byte("OPENAI_API_KEY="+key+"\n"), 0o644) == nil },
		func() bool { _, ok := git("add", fixtureFile); return ok },
		func() bool { _, ok := git("commit", "--quiet", "-m", "add config"); return ok },
	}
	for i, step := range steps {
		if !step() {
			_, _ = fmt.Fprintf(stderr, "gates fixture: step %d of creating the repository failed\n", i+1)
			return 2
		}
	}
	commit, ok := git("rev-parse", "HEAD")
	if !ok {
		_, _ = fmt.Fprintln(stderr, "gates fixture: cannot read the planted commit")
		return 2
	}
	if os.WriteFile(file, []byte("OPENAI_API_KEY=\n"), 0o644) != nil {
		_, _ = fmt.Fprintln(stderr, "gates fixture: cannot remove the key")
		return 2
	}
	if _, ok := git("commit", "--quiet", "-am", "remove the key"); !ok {
		_, _ = fmt.Fprintln(stderr, "gates fixture: cannot commit the removal")
		return 2
	}
	fx := Fixture{Commit: commit, Author: fixtureAuthor, Date: fixtureDate, Provider: fixtureProvider, Seed: *seed, Path: fixtureFile}
	if err := writeJSON(*out, fx); err != nil {
		_, _ = fmt.Fprintf(stderr, "gates fixture: cannot write %s\n", *out)
		return 2
	}
	_, _ = fmt.Fprintf(stdout, "gates fixture: planted a %s test key in commit %s\n", fixtureProvider, short(commit))
	return 0
}

// jsonStart skips anything a wrapper printed before the JSON document.
func jsonStart(data []byte) []byte {
	if i := bytes.IndexByte(data, '{'); i > 0 {
		return data[i:]
	}
	return data
}

// CheckVersion compares `tokenhound version --format json` with the release version
// and the registry snapshot the release embeds. It returns the problems found.
func CheckVersion(data []byte, version, snapshot string) []string {
	var v struct {
		Version  string `json:"version"`
		Snapshot string `json:"registry_snapshot"`
	}
	if json.Unmarshal(jsonStart(data), &v) != nil {
		return []string{"tokenhound version --format json did not print a JSON object"}
	}
	var probs []string
	if v.Version != version {
		probs = append(probs, fmt.Sprintf("version is %q, want %q", clean(v.Version), version))
	}
	if v.Snapshot != snapshot {
		probs = append(probs, fmt.Sprintf("registry snapshot is %q, want the release's %q", clean(v.Snapshot), snapshot))
	}
	return probs
}

func embeddedSnapshot() (string, string) {
	reg, _, err := registry.Default()
	if err != nil {
		return "", "cannot load the embedded registry"
	}
	return reg.Snapshot().Version, ""
}

func cmdCheckVersion(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gates check-version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	version := fs.String("version", "", "released version X.Y.Z")
	snapshot := fs.String("snapshot", "", "expected registry snapshot (default: the one this tool embeds, from the tag checkout)")
	if fs.Parse(args) != nil || fs.NArg() != 1 || !versionRE.MatchString(*version) {
		_, _ = fmt.Fprintln(stderr, "usage: gates check-version -version X.Y.Z [-snapshot S] <version JSON>")
		return 2
	}
	if *snapshot == "" {
		s, msg := embeddedSnapshot()
		if msg != "" {
			_, _ = fmt.Fprintln(stderr, "gates check-version: "+msg)
			return 2
		}
		*snapshot = s
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "gates check-version: cannot read %s\n", fs.Arg(0))
		return 2
	}
	if probs := CheckVersion(data, *version, *snapshot); len(probs) > 0 {
		_, _ = fmt.Fprintln(stderr, "gates check-version: "+strings.Join(probs, "; "))
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "gates check-version: version %s, registry snapshot %s\n", *version, *snapshot)
	return 0
}

// CheckScan checks the JSON Report of the fixture history scan: exactly one finding,
// of the fixture provider, with a commit location naming the planted commit, its
// author and its date, and no output holding more of the key than its redacted form.
func CheckScan(report, stderrOut []byte, fx Fixture, key string) []string {
	var probs []string
	keys := leakcheck.IDsFromReport(jsonStart(report), []string{key})
	for _, out := range []struct {
		name string
		data []byte
	}{{"stdout", report}, {"stderr", stderrOut}} {
		for _, h := range leakcheck.CheckOutput("scan", out.name, out.data, keys) {
			probs = append(probs, h.String())
		}
	}
	var rep struct {
		Findings []struct {
			Provider  string `json:"provider"`
			Redacted  string `json:"redacted"`
			Locations []struct {
				Kind   string `json:"kind"`
				Commit string `json:"commit"`
				Author string `json:"author"`
				Date   string `json:"date"`
			} `json:"locations"`
		} `json:"findings"`
	}
	if json.Unmarshal(jsonStart(report), &rep) != nil {
		return append(probs, "the scan did not print a JSON Report")
	}
	if len(rep.Findings) != 1 {
		return append(probs, fmt.Sprintf("the scan found %d findings, want exactly 1 (the planted key)", len(rep.Findings)))
	}
	f := rep.Findings[0]
	if f.Provider != fx.Provider {
		probs = append(probs, fmt.Sprintf("the finding is provider %q, want %q", clean(f.Provider), fx.Provider))
	}
	if f.Redacted == "" {
		probs = append(probs, "the finding has no redacted form")
	}
	want, _ := time.Parse(time.RFC3339, fx.Date)
	found := false
	for _, l := range f.Locations {
		if l.Kind != "commit" || l.Commit != fx.Commit {
			continue
		}
		found = true
		if l.Author != fx.Author {
			probs = append(probs, fmt.Sprintf("the commit location's author is %q, want %q", clean(l.Author), fx.Author))
		}
		got, err := time.Parse(time.RFC3339, l.Date)
		if err != nil || !got.Equal(want) {
			probs = append(probs, fmt.Sprintf("the commit location's date is %q, want %s", clean(l.Date), fx.Date))
		}
	}
	if !found {
		probs = append(probs, "no commit location names the planted commit "+short(fx.Commit))
	}
	return probs
}

func cmdCheckScan(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gates check-scan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fxPath := fs.String("fixture", "", "fixture.json of gates fixture")
	errPath := fs.String("stderr", "", "the scan's stderr, checked for key material")
	if fs.Parse(args) != nil || fs.NArg() != 1 || *fxPath == "" {
		_, _ = fmt.Fprintln(stderr, "usage: gates check-scan -fixture <fixture.json> [-stderr <file>] <scan JSON>")
		return 2
	}
	var fx Fixture
	data, err := os.ReadFile(*fxPath)
	if err != nil || json.Unmarshal(data, &fx) != nil || fx.Commit == "" {
		_, _ = fmt.Fprintf(stderr, "gates check-scan: %s is not a fixture.json\n", *fxPath)
		return 2
	}
	report, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "gates check-scan: cannot read %s\n", fs.Arg(0))
		return 2
	}
	var errOut []byte
	if *errPath != "" {
		if errOut, err = os.ReadFile(*errPath); err != nil {
			_, _ = fmt.Fprintf(stderr, "gates check-scan: cannot read %s\n", *errPath)
			return 2
		}
	}
	key, msg := fixtureKey(fx.Seed)
	if msg != "" {
		_, _ = fmt.Fprintln(stderr, "gates check-scan: "+msg)
		return 2
	}
	if probs := CheckScan(report, errOut, fx, key); len(probs) > 0 {
		_, _ = fmt.Fprintln(stderr, "gates check-scan: "+strings.Join(probs, "; "))
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "gates check-scan: the planted key was found in commit %s with author and date\n", short(fx.Commit))
	return 0
}

func cmdSnapshot(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		_, _ = fmt.Fprintln(stderr, "usage: gates snapshot")
		return 2
	}
	s, msg := embeddedSnapshot()
	if msg != "" {
		_, _ = fmt.Fprintln(stderr, "gates snapshot: "+msg)
		return 2
	}
	_, _ = fmt.Fprintln(stdout, s)
	return 0
}
