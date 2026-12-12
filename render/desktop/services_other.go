//go:build !windows && !linux

package desktop

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func platformServices(func(func())) nativeframe.DesktopServices { return nativeframe.DesktopServices{} }

func (*screens) platformServices(context.Context) nativeframe.DesktopServices {
	return nativeframe.DesktopServices{}
}

func (*screens) platformPDFPrinter(context.Context) func(nativeui.PrintRequest, func(nativeui.EffectStatus)) {
	return nil
}
