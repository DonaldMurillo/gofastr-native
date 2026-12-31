//go:build !darwin

package desktop

import "github.com/DonaldMurillo/gofastr-native/nativeui"

func applyPlatformTitlebar(bool) nativeui.TitlebarInsets { return nativeui.TitlebarInsets{} }
func startPlatformWindowDrag()                           {}
func handlePlatformTitlebarDoubleClick()                 {}
