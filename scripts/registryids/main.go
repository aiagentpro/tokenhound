// Command registryids is the registry id stability check (AD-4).
//
// Provider ids and detector ids ("<provider>.<pattern>") are permanent once
// released. The check compares registry/providers/*.yaml in the working tree with a
// baseline: the latest v* tag by version order, else the local main branch, else
// origin/main. It fails listing every baseline id that is missing from the working
// tree. A provider id still counts as present when it appears in some provider's
// aliases[]; its detectors then must exist under the new provider id. Marking an
// entry deprecated: true keeps it present. With no baseline it exits 0 with a note.
//
// Usage: go run ./scripts/registryids
//
// Exit codes: 0 no id removed, 1 ids removed or renamed, 2 the check could not run.
package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
)

const providersDir = "registry/providers"

func main() {
	os.Exit(run(".", os.Stdout, os.Stderr))
}

// git runs git in dir with fixed arguments and returns stdout.
type git func(dir string, args ...string) ([]byte, bool)

func runGit(dir string, args ...string) ([]byte, bool) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return nil, false
	}
	return out.Bytes(), true
}

func run(dir string, stdout, stderr io.Writer) int {
	return check(dir, runGit, stdout, stderr)
}

func check(dir string, g git, stdout, stderr io.Writer) int {
	top, ok := g(dir, "rev-parse", "--show-toplevel")
	if !ok {
		_, _ = fmt.Fprintln(stderr, "registryids: not a git repository or git not found")
		return 2
	}
	root := strings.TrimSpace(string(top))
	ref := baseline(root, g)
	if ref == "" {
		_, _ = fmt.Fprintln(stdout, "registryids: no v* tag, main or origin/main to compare against; nothing to check")
		return 0
	}
	base, ok := baselineIDs(root, ref, g, stderr)
	if !ok {
		return 2
	}
	cur, ok := workingIDs(root, stderr)
	if !ok {
		return 2
	}
	missing := compare(base, cur)
	if len(missing) > 0 {
		_, _ = fmt.Fprintf(stderr, "registryids: %d id(s) present in %s are missing; ids are permanent (AD-4):\n", len(missing), ref)
		for _, id := range missing {
			_, _ = fmt.Fprintln(stderr, "  "+id)
		}
		_, _ = fmt.Fprintln(stderr, "registryids: keep the id, add the old provider id to aliases[], or mark it deprecated: true")
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "registryids: all %d provider and detector ids from %s are still present\n", base.count(), ref)
	return 0
}

// baseline returns the ref to compare against, or "" when none exists.
func baseline(root string, g git) string {
	// versionsort.suffix=- ranks v1.0.0-rc.1 below v1.0.0.
	if out, ok := g(root, "-c", "versionsort.suffix=-", "tag", "--list", "v*", "--sort=-version:refname"); ok {
		for _, line := range strings.Split(string(out), "\n") {
			if t := strings.TrimSpace(line); t != "" {
				return t
			}
		}
	}
	for _, ref := range []string{"main", "origin/main"} {
		if _, ok := g(root, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); ok {
			return ref
		}
	}
	return ""
}

// providerFile is the part of a provider file the check reads.
type providerFile struct {
	ID       string   `yaml:"id"`
	Aliases  []string `yaml:"aliases"`
	Patterns []struct {
		Name string `yaml:"name"`
	} `yaml:"patterns"`
}

// ids is the id set of one registry tree.
type ids struct {
	providers map[string]bool   // provider ids
	aliases   map[string]string // alias -> provider id
	detectors map[string]bool   // "<provider>.<pattern>"
}

func newIDs() ids {
	return ids{providers: map[string]bool{}, aliases: map[string]string{}, detectors: map[string]bool{}}
}

func (s ids) count() int { return len(s.providers) + len(s.aliases) + len(s.detectors) }

func (s ids) add(pf providerFile) {
	if pf.ID == "" {
		return
	}
	s.providers[pf.ID] = true
	for _, a := range pf.Aliases {
		s.aliases[a] = pf.ID
	}
	for _, p := range pf.Patterns {
		if p.Name != "" {
			s.detectors[pf.ID+"."+p.Name] = true
		}
	}
}

func isProviderFile(name string) bool {
	base := path.Base(name)
	ext := path.Ext(base)
	return (ext == ".yaml" || ext == ".yml") && !strings.HasPrefix(base, "_") && !strings.HasPrefix(base, ".")
}

func baselineIDs(root, ref string, g git, stderr io.Writer) (ids, bool) {
	s := newIDs()
	out, ok := g(root, "ls-tree", "--name-only", ref, "--", providersDir+"/")
	if !ok {
		_, _ = fmt.Fprintf(stderr, "registryids: cannot list %s at %s\n", providersDir, ref)
		return s, false
	}
	for _, name := range strings.Split(string(out), "\n") {
		name = strings.TrimSpace(name)
		if name == "" || !isProviderFile(name) {
			continue
		}
		data, ok := g(root, "show", ref+":"+name)
		if !ok {
			_, _ = fmt.Fprintf(stderr, "registryids: cannot read %s at %s\n", name, ref)
			return s, false
		}
		var pf providerFile
		if yaml.Unmarshal(data, &pf) != nil {
			_, _ = fmt.Fprintf(stderr, "registryids: cannot parse %s at %s\n", name, ref)
			return s, false
		}
		s.add(pf)
	}
	return s, true
}

func workingIDs(root string, stderr io.Writer) (ids, bool) {
	s := newIDs()
	dir := filepath.Join(root, filepath.FromSlash(providersDir))
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return s, true
		}
		_, _ = fmt.Fprintln(stderr, "registryids: cannot read "+providersDir)
		return s, false
	}
	for _, e := range entries {
		if e.IsDir() || !isProviderFile(e.Name()) {
			continue
		}
		name := providersDir + "/" + e.Name()
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "registryids: cannot read "+name)
			return s, false
		}
		var pf providerFile
		if yaml.Unmarshal(data, &pf) != nil {
			_, _ = fmt.Fprintln(stderr, "registryids: cannot parse "+name)
			return s, false
		}
		s.add(pf)
	}
	return s, true
}

// compare returns every baseline id missing from cur, sorted. A provider id (or a
// baseline alias) is present when it is a current provider id or alias. A detector
// "<p>.<n>" is present as is, or as "<q>.<n>" when p is now an alias of q.
func compare(base, cur ids) []string {
	var missing []string
	present := func(id string) bool {
		_, aliased := cur.aliases[id]
		return cur.providers[id] || aliased
	}
	for id := range base.providers {
		if !present(id) {
			missing = append(missing, id)
		}
	}
	for id := range base.aliases {
		if !present(id) {
			missing = append(missing, id)
		}
	}
	for id := range base.detectors {
		if cur.detectors[id] {
			continue
		}
		p, n, _ := strings.Cut(id, ".")
		if q, ok := cur.aliases[p]; ok && cur.detectors[q+"."+n] {
			continue
		}
		missing = append(missing, id)
	}
	slices.Sort(missing)
	return slices.Compact(missing)
}
