// Package ocrbridge hands off admitted OCR images within the app process.
package ocrbridge

import (
	"context"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/device/ocr"
)

type task struct {
	ctx    context.Context
	cancel context.CancelFunc
	source ocr.Request
}

var (
	mu    sync.Mutex
	tasks = make(map[string]*task)
)

// Claim associates an immutable source with an opaque service ID.
func Claim(id string, source ocr.Request) {
	ctx, cancel := context.WithCancel(context.Background())
	mu.Lock()
	defer mu.Unlock()
	tasks[id] = &task{ctx: ctx, cancel: cancel, source: source}
}

// Take transfers the image at most once. Release still cancels the worker.
func Take(id string) (context.Context, ocr.Request, bool) {
	mu.Lock()
	defer mu.Unlock()
	t := tasks[id]
	if t == nil || t.source.Image.Data == nil {
		return nil, ocr.Request{}, false
	}
	source := t.source
	t.source = ocr.Request{}
	return t.ctx, source, true
}

// Release drops the source and cancels work for this ID.
func Release(id string) {
	mu.Lock()
	t := tasks[id]
	delete(tasks, id)
	mu.Unlock()
	if t != nil {
		t.cancel()
	}
}
