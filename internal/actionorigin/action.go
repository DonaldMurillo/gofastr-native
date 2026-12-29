// Package actionorigin associates a synchronous action handler with the
// renderer request that triggered it. Legacy extension APIs have no context
// argument. When handlers overlap, those APIs must decline automatic effects.
package actionorigin

import "sync"

var (
	mu     sync.Mutex
	active = make(map[*string]struct{})
)

// Begin scopes id to a handler invocation. Defer the returned cleanup.
func Begin(id string) func() {
	mu.Lock()
	active[&id] = struct{}{}
	mu.Unlock()
	return func() {
		mu.Lock()
		delete(active, &id)
		mu.Unlock()
	}
}

// Current returns an empty string if the origin is missing or ambiguous.
func Current() string {
	mu.Lock()
	defer mu.Unlock()
	if len(active) == 1 {
		for id := range active {
			return *id
		}
	}
	return ""
}
