//go:build windows || darwin || linux

package desktop

import "testing"

func TestCloseRequestGoesThroughTheView(t *testing.T) {
	if !(&gpuWindow{}).closeRequested(true) {
		t.Fatal("a view without Close kept the window open")
	}
	asked := 0
	w := &gpuWindow{current: View{Close: func(func()) { asked++ }}}
	if w.closeRequested(true) || w.closeRequested(false) || asked != 1 {
		t.Fatalf("a view that keeps the window open: closed, or asked %d times", asked)
	}
	w = &gpuWindow{current: View{Close: func(close func()) { close() }}}
	if !w.closeRequested(true) {
		t.Fatal("a view that lets the window close kept it open")
	}
}
