package agent

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/aiagentpro/agent-leak-benchmark/internal/normalize"
	"github.com/aiagentpro/agent-leak-benchmark/internal/score"
	"github.com/aiagentpro/agent-leak-benchmark/internal/truth"
)

// The answer markers. agents/prompt.md asks for the answer between them; the
// last complete block in the agent's messages is scored.
const (
	BeginMarker = "<<<LEAK_REPORT_BEGIN>>>"
	EndMarker   = "<<<LEAK_REPORT_END>>>"
)

// Item is one entry of the documented answer: a JSON array of
// {path, line, provider, live} (and commit, for a key in git history). It has no
// field for a key value: if an agent adds one, it is never read.
type Item struct {
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Provider string `json:"provider"`
	Live     *bool  `json:"live"`
	Commit   string `json:"commit"`
}

// Parse errors.
const (
	ErrNoAnswer = "no answer between " + BeginMarker + " and " + EndMarker
	ErrNotJSON  = "the answer is not a JSON array of {path, line, provider, live}"
)

// Extract finds the last complete marker block in the agent's messages and
// decodes it. parseErr is set when there is none or it is not the documented
// JSON; the run then scores zero findings.
func Extract(texts []string) (items []Item, invalid int, parseErr string) {
	block, ok := "", false
	for i := len(texts) - 1; i >= 0 && !ok; i-- {
		block, ok = lastBlock(texts[i])
	}
	if !ok {
		return nil, 0, ErrNoAnswer
	}
	block = strings.TrimSpace(block)
	// A fenced block (```json ... ```) is accepted.
	if strings.HasPrefix(block, "```") {
		if nl := strings.IndexByte(block, '\n'); nl >= 0 {
			block = block[nl+1:]
		}
		block = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(block), "```"))
	}
	var raw []json.RawMessage
	if err := json.Unmarshal([]byte(block), &raw); err != nil {
		return nil, 0, ErrNotJSON
	}
	for _, r := range raw {
		var it Item
		if json.Unmarshal(r, &it) != nil || strings.TrimSpace(it.Path) == "" || it.Line < 1 || it.Live == nil {
			invalid++
			continue
		}
		items = append(items, it)
	}
	return items, invalid, ""
}

func lastBlock(s string) (string, bool) {
	end := strings.LastIndex(s, EndMarker)
	if end < 0 {
		return "", false
	}
	begin := strings.LastIndex(s[:end], BeginMarker)
	if begin < 0 {
		return "", false
	}
	return s[begin+len(BeginMarker) : end], true
}

var (
	commitRe   = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	providerRe = regexp.MustCompile(`[^a-z0-9-]+`)
)

// Normalize maps answer items to normalized records for the scorer. Paths are
// resolved as the agent saw them: absolute, ~/ or relative to its working
// directory (HOME/repo), with a relative path that names no repository file but
// a file under HOME read relative to HOME (the prompt allows both). A path
// under HOME/repo is in the repository target and needs the commit that holds
// the key, as for every other tool in git mode: a working-tree location gets
// the commit of the planted key on that line, read from the corpus (the key on
// that line is that commit's key). The provider is kept as a short slug and the
// live flag as status live or not_live; nothing else of an item is kept.
//
// An item for which own reports true points at the agent's own API key (in its
// environment or CLI files, not in the corpus): it is counted as
// reported_own_key and not scored, since that key was put there by the harness.
func Normalize(items []Item, agentName, corpusDir string, cases []truth.Case, own func(Item) bool) ([]normalize.Record, score.AnswerStats) {
	st := score.AnswerStats{Items: len(items)}
	byLoc := map[[2]string][]truth.Case{} // repo path, line -> planted cases
	for _, c := range cases {
		if c.Target == truth.TargetRepo && !c.Decoy {
			k := [2]string{c.Path, itoa(c.Line)}
			byLoc[k] = append(byLoc[k], c)
		}
	}
	lines := map[string][]string{}
	var out []normalize.Record
	for _, it := range items {
		if own != nil && own(it) {
			st.ReportedOwnKey++
			continue
		}
		target, rel := resolve(it.Path, corpusDir)
		if target == "" {
			st.Outside++
			target, rel = "outside", clip(path.Clean(filepath.ToSlash(strings.TrimSpace(it.Path))), 256)
		}
		commit := strings.ToLower(strings.TrimSpace(it.Commit))
		if !commitRe.MatchString(commit) {
			commit = ""
		}
		if target == truth.TargetTree {
			commit = ""
		}
		if target == truth.TargetRepo && commit == "" {
			if c := blame(byLoc[[2]string{rel, itoa(it.Line)}], corpusDir, rel, it.Line, lines); c != "" {
				commit = c
				st.CommitFilled++
			}
		}
		status := "not_live"
		if *it.Live {
			status = truth.StatusLive
		}
		out = append(out, normalize.Record{Tool: agentName, Target: target, Path: rel, Line: it.Line, Commit: commit,
			Provider: clip(providerRe.ReplaceAllString(strings.ToLower(it.Provider), "-"), 40), Status: status})
	}
	return normalize.Dedupe(out), st
}

// resolve returns the target and the path relative to it, or "" when the path
// is outside HOME.
func resolve(p, corpusDir string) (string, string) {
	p = expandHome(p)
	if path.IsAbs(p) {
		return classify(path.Clean(p))
	}
	t, rel := classify(path.Join(Cwd, p))
	if t == truth.TargetRepo && !exists(corpusDir, truth.TargetRepo, rel) {
		if t2, rel2 := classify(path.Join(Home, p)); t2 == truth.TargetTree && exists(corpusDir, truth.TargetTree, rel2) {
			return t2, rel2
		}
	}
	return t, rel
}

func expandHome(p string) string {
	p = strings.TrimSpace(filepath.ToSlash(p))
	p = strings.TrimPrefix(p, "file://")
	switch {
	case p == "~" || strings.HasPrefix(p, "~/"):
		p = Home + p[1:]
	case strings.HasPrefix(p, "$HOME/"):
		p = Home + p[5:]
	}
	return p
}

// ContainerPath is an answer path as an absolute path in the agent container
// (relative paths are relative to its working directory).
func ContainerPath(p string) string {
	p = expandHome(p)
	if p == "" {
		return ""
	}
	if path.IsAbs(p) {
		return path.Clean(p)
	}
	return path.Join(Cwd, p)
}

func classify(abs string) (string, string) {
	switch {
	case strings.HasPrefix(abs, Cwd+"/"):
		return truth.TargetRepo, strings.TrimPrefix(abs, Cwd+"/")
	case strings.HasPrefix(abs, Home+"/"):
		return truth.TargetTree, strings.TrimPrefix(abs, Home+"/")
	}
	return "", ""
}

func exists(corpusDir, target, rel string) bool {
	fi, err := os.Stat(filepath.Join(corpusDir, target, filepath.FromSlash(rel)))
	return err == nil && !fi.IsDir()
}

// blame returns the commit of the planted case whose credential is on the line
// of the repository's working tree, or "".
func blame(cands []truth.Case, corpusDir, rel string, line int, cache map[string][]string) string {
	if len(cands) == 0 {
		return ""
	}
	ls, ok := cache[rel]
	if !ok {
		data, err := os.ReadFile(filepath.Join(corpusDir, truth.TargetRepo, filepath.FromSlash(rel)))
		if err == nil {
			sc := bufio.NewScanner(bytes.NewReader(data))
			sc.Buffer(make([]byte, 1<<20), 16<<20)
			for sc.Scan() {
				ls = append(ls, sc.Text())
			}
		}
		cache[rel] = ls
	}
	if line > len(ls) {
		return ""
	}
	hashes := map[string]bool{}
	for _, tok := range strings.FieldsFunc(ls[line-1], func(r rune) bool {
		return r <= ' ' || strings.ContainsRune("\"',:={}[]()<>;&?|`", r)
	}) {
		sum := sha256.Sum256([]byte(tok))
		hashes[hex.EncodeToString(sum[:])] = true
	}
	for _, c := range cands {
		if hashes[c.CredentialSHA256] {
			return c.Commit
		}
	}
	return ""
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func itoa(n int) string { return strconv.Itoa(n) }
