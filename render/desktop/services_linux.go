package desktop

import (
	"context"
	"os"
	"os/exec"

	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
)

func platformServices(post func(func())) nativeframe.DesktopServices {
	return newLinuxDesktopServices(context.Background(), post, nil, defaultLinuxServiceHost())
}

func (w *screens) platformServices(ctx context.Context) nativeframe.DesktopServices {
	return newLinuxDesktopServices(ctx, w.post, &w.serviceWorkers, defaultLinuxServiceHost())
}

func (*screens) platformPDFPrinter(context.Context) func(nativeui.PrintRequest, func(nativeui.EffectStatus)) {
	return nil
}

func (*screens) platformSpeaker(context.Context) func(context.Context, speech.Request, func(nativeui.ServiceResult)) {
	return nil
}

func defaultLinuxServiceHost() linuxServiceHost {
	return linuxServiceHost{
		getenv:     os.Getenv,
		lookPath:   exec.LookPath,
		foreground: linuxWindowForeground,
		run:        execLinuxCommand,
	}
}

// linuxWindowForeground probes window foreground state safely without calling
// ebiten.RunOnMainThread (which deadlocks if invoked on the main thread).
// These Ebitengine queries are concurrent-safe and invoked on the window thread
// at request start and right before result delivery.
func linuxWindowForeground() bool {
	return ebiten.IsFocused() && ebiten.IsWindowVisible() && !ebiten.IsWindowMinimized()
}
