package detect

import (
	"regexp"
	"testing"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

// TestGenericValueClass proves model.GenericValueClass, which fix plans use to purge
// generic findings, accepts exactly the bytes the generic detector takes as a value.
func TestGenericValueClass(t *testing.T) {
	class := regexp.MustCompile(`^` + model.GenericValueClass + `$`)
	for b := range 256 {
		in := class.Match([]byte{byte(b)})
		if want := isGenericValueByte(byte(b)); in != want {
			t.Errorf("byte %#x: in GenericValueClass %v, generic value byte %v", b, in, want)
		}
	}
}
