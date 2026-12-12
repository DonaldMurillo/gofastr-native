//go:build !windows && !darwin

package desktop

import (
	"context"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func platformServices(func(func())) nativeframe.DesktopServices { return nativeframe.DesktopServices{} }

func platformServicesContext(_ context.Context, post func(func()), _ *sync.WaitGroup) nativeframe.DesktopServices {
	return platformServices(post)
}

func (*screens) platformPDFPrinter(context.Context) func(nativeui.PrintRequest, func(nativeui.EffectStatus)) {
	return nil
}
