package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, data := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func call(root string, files ...string) (int, string) {
	var out, errb bytes.Buffer
	code := run(files, root, &out, &errb)
	return code, out.String() + errb.String()
}

const target = "# Guide\n\n## Install `npx` (fast)\n\n## FAQ\n\n## FAQ\n\n### \u00dcber ## \n\n<a name=\"custom\"></a>\n\n```sh\n## Not a heading\n```\n"

func TestResolvingLinksPass(t *testing.T) {
	root := writeFiles(t, map[string]string{
		"docs/guide.md": target,
		"docs/img.png":  "x",
		"LICENSE":       "x",
		"README.md": "# Top\n\n" +
			"[guide](docs/guide.md) [install](docs/guide.md#install-npx-fast) [faq2](docs/guide.md#faq-1)\n" +
			"[umlaut](docs/guide.md#\u00fcber) [custom](docs/guide.md#custom) [self](#top) [dir](docs/)\n" +
			"[root](/LICENSE) [ext](https://example.com/missing) [mail](mailto:a@b.c) [proto](//cdn.example/x)\n" +
			"<img src=\"docs/img.png\" srcset=\"docs/img.png 2x, docs/img.png 3x\"> <a href=\"LICENSE\">L</a>\n" +
			"[ref]: docs/guide.md#faq\n" +
			"`[code](nope.md)` and ``[code2](nope.md)``\n" +
			"```md\n[fenced](nope.md)\n```\n",
	})
	if code, out := call(root, "README.md"); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestBrokenLinksFail(t *testing.T) {
	root := writeFiles(t, map[string]string{
		"docs/guide.md": target,
		"README.md": "# Top\n\n[a](docs/missing.md)\n[b](docs/guide.md#not-there)\n[c](#nowhere)\n" +
			"<img src=\"docs/none.svg\">\n[d](../outside.md)\n[e](docs/guide.md#not-a-heading)\n[f](docs/guide.md#faq-2)\n",
	})
	code, out := call(root, "README.md")
	if code != 1 {
		t.Fatalf("exit %d: %s", code, out)
	}
	for _, want := range []string{
		`README.md:3: link "docs/missing.md": docs/missing.md does not exist`,
		`README.md:4: link "docs/guide.md#not-there": docs/guide.md has no heading or anchor #not-there`,
		`README.md:5: link "#nowhere": README.md has no heading or anchor #nowhere`,
		`README.md:6: link "docs/none.svg": docs/none.svg does not exist`,
		`README.md:7: link "../outside.md" leaves the repository`,
		`README.md:8: link "docs/guide.md#not-a-heading"`,
		`README.md:9: link "docs/guide.md#faq-2"`,
		"linkcheck: 7 broken links in 1 files",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in:\n%s", want, out)
		}
	}
}

func TestUnreadableFile(t *testing.T) {
	if code, out := call(t.TempDir(), "nope.md"); code != 2 || !strings.Contains(out, "cannot read nope.md") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Why not just ask your agent?":                 "why-not-just-ask-your-agent",
		"MCP server and agent skill":                   "mcp-server-and-agent-skill",
		"What it prevents and what it does not":        "what-it-prevents-and-what-it-does-not",
		"`tokenhound fix <id>`":                        "tokenhound-fix-id",
		"[Link](x.md) and **bold**":                    "link-and-bold",
		"snake_case and 1.0 (v1.x)":                    "snake_case-and-10-v1x",
		"Add a provider in 10 minutes":                 "add-a-provider-in-10-minutes",
		"\u65e5\u672c\u8a9e \u306e \u898b\u51fa\u3057": "\u65e5\u672c\u8a9e-\u306e-\u898b\u51fa\u3057",
		"Fix and rotate: revoke, replace & purge":      "fix-and-rotate-revoke-replace--purge",
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
	got := sortedKeys(Anchors(target))
	want := []string{"custom", "faq", "faq-1", "guide", "install-npx-fast", "\u00fcber"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("anchors %v, want %v", got, want)
	}
}

// TestRepositoryLinks is the CI link check over the tracked Markdown files.
func TestRepositoryLinks(t *testing.T) {
	if code, out := call(filepath.Join("..", "..")); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
}
