// Package sharebridge hands off admitted streamed file shares within the app process.
package sharebridge

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

// ErrUnavailable reports that the streamed share claim is missing or revoked.
var ErrUnavailable = errors.New("sharing: streamed share is unavailable")

type task struct {
	ctx    context.Context
	cancel context.CancelFunc
	source sharing.Request
	taken  bool
}

var (
	mu    sync.Mutex
	tasks = make(map[string]*task)
)

// Claim associates an immutable streamed share request with an opaque service ID.
func Claim(id string, source sharing.Request) {
	ctx, cancel := context.WithCancel(context.Background())
	source.StreamFiles = slices.Clone(source.StreamFiles)
	mu.Lock()
	defer mu.Unlock()
	if previous := tasks[id]; previous != nil {
		previous.cancel()
	}
	tasks[id] = &task{ctx: ctx, cancel: cancel, source: source}
}

// Take transfers the claimed streamed share at most once. Release still cancels
// the returned context while staging or presentation runs.
func Take(id string) (context.Context, sharing.Request, bool) {
	mu.Lock()
	defer mu.Unlock()
	t := tasks[id]
	if t == nil || t.taken || len(t.source.StreamFiles) == 0 || t.ctx.Err() != nil {
		return nil, sharing.Request{}, false
	}
	t.taken = true
	source := t.source
	t.source = sharing.Request{}
	return t.ctx, source, true
}

// Check reports whether id is still active and uncancelled.
func Check(id string) error {
	mu.Lock()
	t := tasks[id]
	mu.Unlock()
	if t == nil {
		return ErrUnavailable
	}
	return t.ctx.Err()
}

// Release drops any unclaimed request and cancels in-flight work for this ID.
func Release(id string) {
	mu.Lock()
	t := tasks[id]
	delete(tasks, id)
	mu.Unlock()
	if t != nil {
		t.cancel()
	}
}
