package channel

import (
	"strings"
	"testing"
)

func TestCheckVersion(t *testing.T) {
	for _, v := range []string{"1.2.3", "0.0.1-snapshot+bcd8e60", "1.0.0-rc.1"} {
		if p := CheckVersion(v); p != "" {
			t.Errorf("CheckVersion(%q) = %q", v, p)
		}
	}
	for _, v := range []string{"v1.2.3", "1.2", "01.2.3", "1.2.3 ", "1.2.3\"x", ""} {
		if p := CheckVersion(v); p == "" {
			t.Errorf("CheckVersion(%q) = \"\", want a problem", v)
		}
	}
}

func TestArchiveAndURL(t *testing.T) {
	if got := Archive("1.2.3", "windows", "arm64"); got != "tokenhound_1.2.3_windows_arm64.zip" {
		t.Errorf("Archive = %q", got)
	}
	if got := Archive("1.2.3", "darwin", "amd64"); got != "tokenhound_1.2.3_darwin_amd64.tar.gz" {
		t.Errorf("Archive = %q", got)
	}
	if got := URL("1.2.3", "a.zip"); got != "https://github.com/aiagentpro/tokenhound/releases/download/v1.2.3/a.zip" {
		t.Errorf("URL = %q", got)
	}
}

func TestParseChecksums(t *testing.T) {
	h := strings.Repeat("a", 64)
	sums, err := ParseChecksums([]byte(h + "  x.zip\n\n" + strings.Repeat("b", 64) + " *y.tar.gz\n"))
	if err != "" || sums["x.zip"] != h || sums["y.tar.gz"] != strings.Repeat("b", 64) {
		t.Fatalf("ParseChecksums = %v, %q", sums, err)
	}
	for name, in := range map[string]string{
		"short hash": "abc  x.zip\n",
		"one field":  h + "\n",
		"duplicate":  h + "  x.zip\n" + h + "  x.zip\n",
		"empty":      "\n",
		"upper hex":  strings.Repeat("A", 64) + "  x.zip\n",
	} {
		if _, p := ParseChecksums([]byte(in)); p == "" {
			t.Errorf("%s: ParseChecksums found no problem", name)
		}
	}
}
