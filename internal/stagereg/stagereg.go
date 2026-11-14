// Package stagereg is the adapter registry every pipeline stage package uses: adapters
// register a factory under a name at init(), and the engine looks factories up by
// name. It imports nothing from TokenHound.
package stagereg

import (
	"slices"
	"sync"
)

// Registry maps adapter names to factories of type F. The zero value is ready to use
// and safe for concurrent use.
type Registry[F any] struct {
	mu        sync.RWMutex
	factories map[string]F
}

// Register adds factory under name. It panics when name is empty or already
// registered: both are programming errors caught at init().
func (r *Registry[F]) Register(name string, factory F) {
	if name == "" {
		panic("stagereg: empty adapter name")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.factories[name]; dup {
		panic("stagereg: adapter " + name + " registered twice")
	}
	if r.factories == nil {
		r.factories = map[string]F{}
	}
	r.factories[name] = factory
}

// Lookup returns the factory registered under name.
func (r *Registry[F]) Lookup(name string) (F, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	f, ok := r.factories[name]
	return f, ok
}

// Names returns every registered adapter name, sorted.
func (r *Registry[F]) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.factories))
	for n := range r.factories {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}
