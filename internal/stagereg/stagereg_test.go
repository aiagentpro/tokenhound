package stagereg

import (
	"slices"
	"testing"
)

func TestRegistry(t *testing.T) {
	var r Registry[func() int]
	if _, ok := r.Lookup("a"); ok {
		t.Fatal("empty registry found a factory")
	}
	r.Register("b", func() int { return 2 })
	r.Register("a", func() int { return 1 })
	f, ok := r.Lookup("a")
	if !ok || f() != 1 {
		t.Fatal("lookup a failed")
	}
	if got := r.Names(); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("Names() = %v", got)
	}
	for _, name := range []string{"", "a"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Register(%q) did not panic", name)
				}
			}()
			r.Register(name, func() int { return 0 })
		}()
	}
}
