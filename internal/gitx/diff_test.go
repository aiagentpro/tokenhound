package gitx

import (
	"bufio"
	"strings"
	"testing"
	"time"
)

const (
	id1 = "1111111111111111111111111111111111111111"
	id2 = "2222222222222222222222222222222222222222"
)

func hdr(id, date, name string) string { return "\x1e" + id + "\x1f" + date + "\x1f" + name + "\n" }

func collect(t *testing.T, in string, max int64, withLog bool) []Entry {
	t.Helper()
	var got []Entry
	err := parseDiff(strings.NewReader(in), max, withLog, func(e Entry) bool {
		got = append(got, e)
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestParseDiff(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []Entry
	}{
		{
			name: "single hunk pads lines before the added one",
			in: hdr(id1, "2026-11-03T10:00:00+02:00", "Ann Lee") + "\n" +
				"diff --git a/a.env b/a.env\nnew file mode 100644\nindex 0000000..1111111\n--- /dev/null\n+++ b/a.env\n" +
				"@@ -0,0 +3,2 @@\n+KEY=one\n+KEY=two\n",
			want: []Entry{{Commit: id1, Author: "Ann Lee", Date: time.Date(2026, 11, 3, 8, 0, 0, 0, time.UTC),
				Path: "a.env", Data: []byte("\n\nKEY=one\nKEY=two\n")}},
		},
		{
			name: "two hunks and removed lines",
			in: hdr(id1, "2026-11-03T10:00:00Z", "A") +
				"diff --git a/f b/f\n--- a/f\n+++ b/f\n@@ -2 +2 @@\n-old\n+new2\n@@ -9,0 +10,1 @@\n+tail\n\\ No newline at end of file\n",
			want: []Entry{{Commit: id1, Author: "A", Date: time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC),
				Path: "f", Data: []byte("\nnew2\n\n\n\n\n\n\n\ntail\n")}},
		},
		{
			name: "content that looks like diff syntax stays content",
			in: hdr(id1, "2026-11-03T10:00:00Z", "A") +
				"diff --git a/f b/f\n--- /dev/null\n+++ b/f\n@@ -0,0 +1,3 @@\n+++ b/evil\n+@@ -1 +9 @@\n+diff --git a/x b/x\n",
			want: []Entry{{Commit: id1, Author: "A", Date: time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC),
				Path: "f", Data: []byte("++ b/evil\n@@ -1 +9 @@\ndiff --git a/x b/x\n")}},
		},
		{
			name: "deleted and binary files give nothing",
			in: hdr(id1, "2026-11-03T10:00:00Z", "A") +
				"diff --git a/gone b/gone\ndeleted file mode 100644\n--- a/gone\n+++ /dev/null\n@@ -1,2 +0,0 @@\n-x\n-y\n" +
				"diff --git a/bin b/bin\nindex 1..2\nBinary files a/bin and b/bin differ\n",
		},
		{
			name: "paths with spaces and quotes",
			in: hdr(id1, "2026-11-03T10:00:00Z", "A") +
				"diff --git a/my file b/my file\n--- /dev/null\n+++ b/my file\t\n@@ -0,0 +1 @@\n+k\n" +
				"diff --git \"a/q\\\"x\" \"b/q\\\"x\"\n--- /dev/null\n+++ \"b/q\\\"x\"\n@@ -0,0 +1 @@\n+z\n",
			want: []Entry{
				{Commit: id1, Author: "A", Date: time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC), Path: "my file", Data: []byte("k\n")},
				{Commit: id1, Author: "A", Date: time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC), Path: `q"x`, Data: []byte("z\n")},
			},
		},
		{
			name: "two commits",
			in: hdr(id1, "2026-11-03T10:00:00Z", "A") + "\ndiff --git a/f b/f\n--- /dev/null\n+++ b/f\n@@ -0,0 +1 @@\n+a\n" +
				hdr(id2, "2026-11-04T10:00:00Z", "B") + "\ndiff --git a/g b/g\n--- /dev/null\n+++ b/g\n@@ -0,0 +4 @@\n+b\n",
			want: []Entry{
				{Commit: id1, Author: "A", Date: time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC), Path: "f", Data: []byte("a\n")},
				{Commit: id2, Author: "B", Date: time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC), Path: "g", Data: []byte("\n\n\nb\n")},
			},
		},
		{
			name: "bad header drops the commit's files",
			in:   "\x1enothex\x1fx\x1fy\ndiff --git a/f b/f\n--- /dev/null\n+++ b/f\n@@ -0,0 +1 @@\n+a\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := collect(t, tt.in, 0, true)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d entries %+v, want %d", len(got), got, len(tt.want))
			}
			for i, w := range tt.want {
				g := got[i]
				if g.Commit != w.Commit || g.Author != w.Author || !g.Date.Equal(w.Date) || g.Path != w.Path || string(g.Data) != string(w.Data) || g.TooLarge {
					t.Errorf("entry %d = %+v (data %q), want %+v (data %q)", i, g, g.Data, w, w.Data)
				}
			}
		})
	}
}

func TestParseDiffStaged(t *testing.T) {
	in := "diff --git a/s.txt b/s.txt\nnew file mode 100644\n--- /dev/null\n+++ b/s.txt\n@@ -0,0 +2 @@\n+KEY\n"
	got := collect(t, in, 0, false)
	if len(got) != 1 || got[0].Commit != "" || got[0].Path != "s.txt" || string(got[0].Data) != "\nKEY\n" {
		t.Errorf("got %+v", got)
	}
}

func TestParseDiffTooLarge(t *testing.T) {
	big := strings.Repeat("x", 100)
	in := hdr(id1, "2026-11-03T10:00:00Z", "A") +
		"diff --git a/big b/big\n--- /dev/null\n+++ b/big\n@@ -0,0 +1 @@\n+" + big + "\n" +
		"diff --git a/far b/far\n--- /dev/null\n+++ b/far\n@@ -0,0 +900000 @@\n+k\n" +
		"diff --git a/ok b/ok\n--- /dev/null\n+++ b/ok\n@@ -0,0 +1 @@\n+k\n"
	got := collect(t, in, 50, true)
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
	for i, wantBig := range []bool{true, true, false} {
		if got[i].TooLarge != wantBig || (wantBig && got[i].Data != nil) {
			t.Errorf("entry %d TooLarge=%v data=%q", i, got[i].TooLarge, got[i].Data)
		}
	}
}

func TestParseDiffStops(t *testing.T) {
	in := hdr(id1, "2026-11-03T10:00:00Z", "A") +
		"diff --git a/f b/f\n--- /dev/null\n+++ b/f\n@@ -0,0 +1 @@\n+a\n" +
		"diff --git a/g b/g\n--- /dev/null\n+++ b/g\n@@ -0,0 +1 @@\n+b\n"
	n := 0
	err := parseDiff(strings.NewReader(in), 0, true, func(Entry) bool { n++; return false })
	if err == nil || n != 1 {
		t.Errorf("err = %v after %d entries; want errStopped after 1", err, n)
	}
}

func TestReadLineBounds(t *testing.T) {
	r := bufio.NewReaderSize(strings.NewReader(strings.Repeat("a", 100)+"\nshort\nlast"), 16)
	var buf []byte
	line, over, err := readLine(r, 10, &buf)
	if err != nil || !over || len(line) != 10 {
		t.Errorf("long line: %q over=%v err=%v", line, over, err)
	}
	line, over, err = readLine(r, 10, &buf)
	if err != nil || over || string(line) != "short" {
		t.Errorf("short line: %q over=%v err=%v", line, over, err)
	}
	line, over, err = readLine(r, 10, &buf)
	if err != nil || over || string(line) != "last" {
		t.Errorf("unterminated line: %q over=%v err=%v", line, over, err)
	}
	if _, _, err = readLine(r, 10, &buf); err == nil {
		t.Error("want EOF")
	}
}

func TestParseRange(t *testing.T) {
	for in, want := range map[string][3]int64{"3": {3, 1, 1}, "3,0": {3, 0, 1}, "10,4": {10, 4, 1}} {
		s, c, ok := parseRange(in)
		if !ok || s != want[0] || c != want[1] {
			t.Errorf("parseRange(%q) = %d %d %v", in, s, c, ok)
		}
	}
	for _, in := range []string{"", "x", "1,x", "-1", "99999999999999999999"} {
		if _, _, ok := parseRange(in); ok {
			t.Errorf("parseRange(%q) ok", in)
		}
	}
}

func TestParseDiffContextLinesAndOddAuthor(t *testing.T) {
	in := hdr(id1, "2026-11-03T10:00:00Z", "A\x1fB") +
		"diff --git a/f b/f\n--- a/f\n+++ b/f\n@@ -1,2 +1,4 @@\n+first\n ctx\n+third\n+fourth\n"
	got := collect(t, in, 0, true)
	if len(got) != 1 || got[0].Author != "A\x1fB" || string(got[0].Data) != "first\n\nthird\nfourth\n" {
		t.Errorf("got %+v", got)
	}
}

func TestParseDiffCountsCommitHeaders(t *testing.T) {
	in := "\x1e" + strings.Repeat("a", 40) + "\x1f2026-11-01T12:00:00Z\x1fAnn\n\n" +
		"\x1e" + strings.Repeat("b", 40) + "\x1f2026-11-01T13:00:00Z\x1fBob\n"
	n := 0
	if err := parseDiffCommits(strings.NewReader(in), 0, true, func() { n++ }, func(Entry) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("commits = %d, want 2", n)
	}
}
