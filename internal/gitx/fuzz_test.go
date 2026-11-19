package gitx

import (
	"bytes"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/fuzzcheck"
)

// FuzzParseDiff feeds arbitrary text to the git log -p and git diff parser with a
// small per-file limit. It must not panic or hang; an entry has a path, the commit of
// a log entry is a full hex id, and the data of an entry stays within the file limit
// (an entry over it is TooLarge with no data, AD-26).
func FuzzParseDiff(f *testing.F) {
	for _, s := range []string{
		"",
		hdr(id1, "2026-11-03T10:00:00Z", "A") + "\ndiff --git a/f b/f\n--- /dev/null\n+++ b/f\n@@ -0,0 +1,2 @@\n+a\n+b\n",
		hdr(id1, "2026-11-03T10:00:00Z", "A") + "diff --git a/f b/f\n--- a/f\n+++ b/f\n@@ -2 +2 @@\n-old\n+new\n@@ -9,0 +10,1 @@\n+tail\n\\ No newline at end of file\n",
		"diff --git \"a/q\\\"x\" \"b/q\\\"x\"\n--- /dev/null\n+++ \"b/q\\\"x\"\n@@ -0,0 +1 @@\n+z\n",
		"diff --git a/f b/f\n+++ b/f\n@@ -0,0 +1099511627776,3 @@\n+x\n",
		"diff --git a/f b/f\n+++ b/f\n@@ -1,3 +1,3 @@\n a\n-b\n+c\n d\n",
		"diff --git a/f b/f\n+++ b/f\n@@ -0,0 +1 @@\n+" + strings.Repeat("y", 300) + "\n",
		"\x1enot-a-commit\x1fdate\x1fname\ndiff --git a/f b/f\n+++ b/f\n@@ -0,0 +1 @@\n+x\n",
	} {
		f.Add([]byte(s), uint16(64), true)
		f.Add([]byte(s), uint16(64), false)
	}
	f.Fuzz(func(t *testing.T, data []byte, limit uint16, withLog bool) {
		maxBytes := int64(limit%1024) + 1
		files := bytes.Count(data, []byte("diff --git "))
		n := 0
		err := parseDiff(bytes.NewReader(data), maxBytes, withLog, func(e Entry) bool {
			n++
			if e.Path == "" {
				t.Fatal("entry without a path")
			}
			if withLog && !isHex(e.Commit, 40, 64) {
				t.Fatal("log entry without a full commit id")
			}
			if !withLog && e.Commit != "" {
				t.Fatal("staged entry with a commit")
			}
			if e.TooLarge && e.Data != nil {
				t.Fatal("too large entry with data")
			}
			fuzzcheck.Within(t, "entry bytes", len(e.Data), int(maxBytes))
			fuzzcheck.Within(t, "author bytes", len(e.Author), len(data))
			return true
		})
		if err != nil {
			t.Fatalf("parse error %v", err)
		}
		// One entry per file header at most: the parser never invents files.
		fuzzcheck.Within(t, "entries", n, files)
	})
}
