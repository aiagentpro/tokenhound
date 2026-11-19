package detect

import (
	"bytes"
	"slices"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/fuzzcheck"
)

// FuzzInlineAllow feeds an arbitrary file and match offset to the inline
// tokenhound:allow parser. It must not panic or hang; it allows nothing without a
// marker in the two lines it reads; every id it records is a valid finding id taken
// from those lines, sorted and unique; and it records at most one id per marker.
func FuzzInlineAllow(f *testing.F) {
	for _, s := range []string{
		"",
		"k = v # tokenhound:allow\n",
		"# tokenhound:allow th_0123456789abcdef\nKEY=v\n",
		"x // tokenhound:allow: th_0123456789abcdef tokenhound:allow  th_fedcba9876543210\r\n",
		"tokenhound:allowed\ntokenhound:allow th_XYZ\ntokenhound:allow TH-0123\n",
		"tokenhound:allowtokenhound:allow\n\n\n",
		"\xff\xfetokenhound:allow\x00th_0123456789abcdef0\n",
	} {
		f.Add([]byte(s), uint16(0))
		f.Add([]byte(s), uint16(len(s)/2))
	}
	f.Fuzz(func(t *testing.T, root []byte, at uint16) {
		off := int(at)
		fact := allowAt(root, off)
		if off < 0 || off > len(root) {
			if !fact.zero() {
				t.Fatal("offset outside the file allowed something")
			}
			return
		}
		// The match line and the line above it.
		ls := bytes.LastIndexByte(root[:off], '\n') + 1
		if ls > 0 {
			ls = bytes.LastIndexByte(root[:ls-1], '\n') + 1
		}
		le := len(root)
		if i := bytes.IndexByte(root[off:], '\n'); i >= 0 {
			le = off + i
		}
		lines := root[ls:le]
		markers := bytes.Count(lines, []byte(allowMarker))
		if markers == 0 && !fact.zero() {
			t.Fatal("allowed without a marker")
		}
		fuzzcheck.Within(t, "allowed ids", len(fact.ids), markers)
		if !slices.IsSorted(fact.ids) || len(slices.Compact(slices.Clone(fact.ids))) != len(fact.ids) {
			t.Fatal("ids not sorted and unique")
		}
		for _, id := range fact.ids {
			if !validID(id) || !bytes.Contains(lines, []byte(id)) {
				t.Fatal("recorded an id that is not a valid id from the lines read")
			}
		}
	})
}
