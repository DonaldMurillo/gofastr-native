//go:build !windows

package desktop

import "github.com/DonaldMurillo/gofastr-native/render/nativeframe"

func platformServices(func(func())) nativeframe.DesktopServices { return nativeframe.DesktopServices{} }
