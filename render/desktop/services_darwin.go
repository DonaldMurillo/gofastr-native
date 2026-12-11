package desktop

import (
	"context"
	"os"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/ebitengine/purego/objc"
	"github.com/hajimehoshi/ebiten/v2"
)

var (
	selIsActive    = objc.RegisterName("isActive")
	selIsKeyWindow = objc.RegisterName("isKeyWindow")
	selIsVisible   = objc.RegisterName("isVisible")
)

func platformServices(post func(func())) nativeframe.DesktopServices {
	return platformServicesContext(context.Background(), post, nil)
}

func platformServicesContext(ctx context.Context, post func(func()), workers *sync.WaitGroup) nativeframe.DesktopServices {
	return (macServiceHost{
		windowCtx:    ctx,
		post:         post,
		workers:      workers,
		isForeground: darwinWindowForeground,
		run:          execMacCommand,
		env:          os.Environ,
	}).services()
}

func darwinWindowForeground() bool {
	foreground := false
	ebiten.RunOnMainThread(func() {
		foreground = darwinWindowForegroundOnMainThread()
	})
	return foreground
}

func darwinWindowForegroundOnMainThread() bool {
	nsApp := objc.GetClass("NSApplication")
	if nsApp == 0 {
		return false
	}
	app := objc.ID(nsApp).Send(selSharedApplication)
	if app == 0 || !objc.Send[bool](app, selIsActive) {
		return false
	}
	win := axFindWindow()
	if win == 0 {
		return false
	}
	return objc.Send[bool](win, selIsKeyWindow) && objc.Send[bool](win, selIsVisible)
}

func (*screens) platformPDFPrinter(context.Context) func(nativeui.PrintRequest, func(nativeui.EffectStatus)) {
	return nil
}
