//go:build !windows

package desktop

import "github.com/DonaldMurillo/gofastr-native/render/nativeframe"

func platformServices() nativeframe.DesktopServices { return nativeframe.DesktopServices{} }
