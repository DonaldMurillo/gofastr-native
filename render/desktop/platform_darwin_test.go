package desktop

import (
	"context"
	"strings"
	"testing"
)

func TestNativeControlsReportAnErrorOnMacOS(t *testing.T) {
	// A canceled context makes a fall-through to the GPU renderer return at
	// once instead of opening a window.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := Host{NativeControls: true, View: func() View { return View{} }}.Run(ctx, nil)
	if err == nil || !strings.Contains(err.Error(), "only on Windows") {
		t.Fatalf("Run with NativeControls = %v, want the Windows-only error", err)
	}
}

func TestClipboardCommandsUseUTF8(t *testing.T) {
	t.Setenv("LANG", "C")
	env := clipboardEnv()
	if last := env[len(env)-1]; last != "LANG=en_US.UTF-8" {
		t.Fatalf("last variable %q: pbcopy and pbpaste would not use UTF-8", last)
	}
}
