package desktop

import (
	"context"
	"path/filepath"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/device/speech"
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
	return platformServicesContext(context.Background(), "", post, nil, nil)
}

func (w *screens) platformServices(ctx context.Context) nativeframe.DesktopServices {
	return platformServicesContext(ctx, w.dir, w.post, w.postWork, &w.serviceWorkers)
}

func platformServicesContext(ctx context.Context, dataDir string, post func(func()), postWork func(screensWork) bool, workers *sync.WaitGroup) nativeframe.DesktopServices {
	board := darwinPasteboard("com.apple.pasteboard.clipboard")
	stagingRoot := ""
	if dataDir != "" {
		stagingRoot = filepath.Join(dataDir, "share")
	}
	return (macServiceHost{
		windowCtx:        ctx,
		post:             post,
		postWork:         postWork,
		workers:          workers,
		isForeground:     darwinWindowForeground,
		readText:         board.readText,
		writeText:        board.writeText,
		runOpen:          execMacOpen,
		presentShare:     presentDarwinShare,
		shareState:       newMacShareController(),
		shareStagingRoot: stagingRoot,
	}).services()
}

// darwinWindowForeground is called from the GPU game thread.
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

func (*screens) platformSpeaker(context.Context) func(context.Context, speech.Request, func(nativeui.ServiceResult)) {
	return nil
}
