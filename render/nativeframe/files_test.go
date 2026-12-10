package nativeframe

import (
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

type documentSurface struct {
	recorder
	choose func(nativeui.FileRequest, func(nativeui.FileResult))
}

func (s *documentSurface) File(request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	s.choose(request, answer)
}

func TestPendingFileBlocksCloseAndAction(t *testing.T) {
	app := newFileTestApp(t, func() nativeui.FileRequest {
		return nativeui.FileRequest{ID: "transfer", Pick: &files.Pick{Title: "Import", MaxBytes: 16}}
	})
	surface := &documentSurface{}
	c := fileTestController(t, app, surface)
	var answer func(nativeui.FileResult)
	var choices int
	surface.choose = func(request nativeui.FileRequest, respond func(nativeui.FileResult)) {
		choices++
		if choices != 1 {
			t.Fatal("a second picker opened while the first was pending")
		}
		answer = respond
		// A modal chooser can dispatch window commands while it waits.
		c.Action(0, request.ID)
		c.Close(func() { t.Error("window could close before the picker answered") })
	}
	c.Action(0, "transfer")
	if answer == nil || app.actions != 1 || len(app.results) != 0 {
		t.Fatalf("pending picker = %t, actions = %d, results = %v", answer != nil, app.actions, app.results)
	}
	answer(nativeui.FileResult{Status: nativeui.EffectCancelled})
	if len(app.results) != 1 || app.results[0] != nativeui.EffectCancelled {
		t.Fatalf("file results = %v, want one cancellation", app.results)
	}
	closed := false
	c.Close(func() { closed = true })
	if !closed {
		t.Fatal("window could not close after the picker settled")
	}
}
