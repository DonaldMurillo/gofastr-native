//go:build !windows

package desktop

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func runPlatformScreens(ctx context.Context, app nativeframe.App, dir string) error {
	fileContext, cancelFiles := context.WithCancel(ctx)
	defer cancelFiles()
	w := newScreensWithFileDialogs(app, dir, nil, nil, platformFileDialogs(fileContext), platformPDFDecoder())
	w.bindServices = func(serviceCtx context.Context) {
		w.services = w.platformServices(serviceCtx)
	}
	return w.runWindow(ctx, Run)
}
