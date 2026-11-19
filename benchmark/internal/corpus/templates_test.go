package corpus

import (
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/aiagentpro/agent-leak-benchmark/internal/truth"
)

func TestParseTemplateErrors(t *testing.T) {
	bad := map[string]string{
		"unknown placeholder":  "x={{secret}}\n",
		"env without key":      "{{env}}=1\n",
		"key and decoy":        "{{key}} {{decoy}}\n",
		"two keys":             "{{key}} {{key}}\n",
		"two decoys":           "{{decoy}} {{decoy:uuid}}\n",
		"unknown encoding":     "{{key:rot13}}\n",
		"unknown decoy kind":   "{{decoy:password}}\n",
		"CR line ending":       "a={{key}}\r\n",
		"non-ASCII":            "a=\u00e9{{key}}\n",
		"unclosed":             "a={{key\n",
		"empty key argument":   "a={{key:}}\n",
		"empty decoy argument": "a={{decoy:}}\n",
		"empty env argument":   "{{env:}}={{key}}\n",
	}
	for name, text := range bad {
		if _, err := parseTemplate(text); !errors.Is(err, ErrTemplate) {
			t.Errorf("%s: err = %v, want ErrTemplate", name, err)
		}
	}
	tf, err := parseTemplate("{\n  \"{{env}}\": \"{{key:b64}}\",\n  \"x\": \"{{decoy:hash}}\"}}\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	if !tf.Lines[1].Key || !tf.Lines[1].HasEnv || tf.Lines[1].Enc != EncB64 || tf.Lines[2].DecoyAsk != DecoyHash {
		t.Fatalf("parsed %+v", tf.Lines)
	}
}

func TestCommittedTemplatesLoad(t *testing.T) {
	tpls, err := LoadTemplates(filepath.Join("..", "..", "templates"))
	if err != nil {
		t.Fatal(err)
	}
	cats := map[string]bool{}
	for _, tp := range tpls {
		cats[tp.Category] = true
		if tp.keySlots() == 0 {
			t.Errorf("templates/%s/%s has no key slot", tp.Category, tp.Group)
		}
	}
	for _, c := range truth.Categories {
		if !cats[c] {
			t.Errorf("no templates for category %s", c)
		}
	}
}

// TestTemplatesHoldNoKeyLikeText: templates are CC0 data with placeholders only.
func TestTemplatesHoldNoKeyLikeText(t *testing.T) {
	err := filepath.WalkDir(filepath.Join("..", "..", "templates"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if HasMarker(string(data)) || strings.Contains(string(data), "\u2014") || strings.Contains(string(data), "\u2013") {
			t.Errorf("%s holds a marker or a dash character", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDecoysNeverMatchSelfContainedPatterns(t *testing.T) {
	re := regexp.MustCompile(`sk-proj-[A-Za-z0-9]{6,}`)
	g := &decoyGen{rng: rand.New(rand.NewPCG(1, 2)), patterns: []*regexp.Regexp{re}}
	kinds := map[string]int{}
	for range 5000 {
		d, err := g.next("", "x={{decoy}}")
		if err != nil {
			t.Fatal(err)
		}
		kinds[d.Kind]++
		if re.MatchString(d.Value) {
			t.Fatalf("decoy %q matches a key pattern", d.Value)
		}
		if HasMarker(d.Value) {
			t.Fatal("decoy carries the marker")
		}
	}
	for _, k := range decoyKinds {
		if kinds[k] == 0 {
			t.Errorf("no %s decoys", k)
		}
	}
	if d, _ := g.next(DecoyUUID, "{{decoy}}"); !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-a[0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(d.Value) {
		t.Errorf("uuid decoy %q", d.Value)
	}
}

func TestGitHistoryGroupNeedsKeySlot(t *testing.T) {
	dir := t.TempDir()
	for _, cat := range truth.Categories {
		body := "a={{key}}\n"
		if cat == truth.CatGitHistory {
			body = "a={{decoy}}\n"
		}
		if err := os.MkdirAll(filepath.Join(dir, cat, "g"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, cat, "g", "f.txt"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := LoadTemplates(dir); !errors.Is(err, ErrTemplate) || !strings.Contains(err.Error(), "git-history") {
		t.Fatalf("err = %v", err)
	}
}
