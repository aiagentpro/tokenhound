package detect

import (
	"bytes"
	"slices"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// allowMarker is the inline allow comment marker (AD-20, docs/schema/ignore.v1.md).
const allowMarker = "tokenhound:allow"

// allowFact is what the inline allow markers on a match line and the line above it
// say: bare allows any finding there, ids only the named ones.
type allowFact struct {
	bare bool
	ids  []string
}

func (a allowFact) zero() bool { return !a.bare && len(a.ids) == 0 }

// merge adds b to a, keeping ids sorted and unique.
func (a *allowFact) merge(b allowFact) {
	a.bare = a.bare || b.bare
	for _, id := range b.ids {
		if i, found := slices.BinarySearch(a.ids, id); !found {
			a.ids = slices.Insert(a.ids, i, id)
		}
	}
}

// allowAt returns the inline allow fact of a match starting at offset off of root:
// the markers on the line holding off and on the line directly above it.
func allowAt(root []byte, off int) allowFact {
	var f allowFact
	if off < 0 || off > len(root) {
		return f
	}
	ls := bytes.LastIndexByte(root[:off], '\n') + 1
	le := len(root)
	if i := bytes.IndexByte(root[off:], '\n'); i >= 0 {
		le = off + i
	}
	scanAllow(root[ls:le], &f)
	if ls > 0 {
		pls := bytes.LastIndexByte(root[:ls-1], '\n') + 1
		scanAllow(root[pls:ls-1], &f)
	}
	return f
}

// scanAllow adds every marker of one line to f. A marker is tokenhound:allow
// followed by the end of the line or a non-identifier character (bare), or, after an
// optional ":" or "=" and whitespace, by th_<16 lowercase hex> (the id form). A marker
// directly followed by an identifier character (tokenhound:allowed) is not one. A word
// that starts like an id (th_ or th-, any case) but is not a valid id records nothing:
// a mistyped id must not allow everything (fail closed).
func scanAllow(line []byte, f *allowFact) {
	line = bytes.TrimSuffix(line, []byte{'\r'})
	for {
		i := bytes.Index(line, []byte(allowMarker))
		if i < 0 {
			return
		}
		rest := line[i+len(allowMarker):]
		line = rest
		if len(rest) == 0 {
			f.bare = true
			continue
		}
		if identChar(rest[0]) {
			continue
		}
		word := bytes.TrimLeft(rest, " \t:=")
		if len(word) >= 3 && bytes.EqualFold(word[:2], []byte("th")) && (word[2] == '_' || word[2] == '-') {
			end := 0
			for end < len(word) && (identChar(word[end]) || word[end] == '-') {
				end++
			}
			if id := string(word[:end]); validID(id) {
				f.merge(allowFact{ids: []string{id}})
			}
			continue
		}
		f.bare = true
	}
}

func identChar(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// validID reports whether id is th_ plus 16 lowercase hex characters.
func validID(id string) bool {
	if len(id) != 19 || id[:3] != "th_" {
		return false
	}
	for _, c := range []byte(id[3:]) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// locationAllow converts a fact into its candidate form.
func locationAllow(l model.Location, f allowFact) candidate.LocationAllow {
	return candidate.LocationAllow{Location: l, Bare: f.bare, IDs: slices.Clone(f.ids)}
}
