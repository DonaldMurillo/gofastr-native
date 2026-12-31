//go:build darwin

package desktop

import (
	"math"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/ebitengine/purego/objc"
	"github.com/hajimehoshi/ebiten/v2"
)

const (
	nsWindowStyleMaskFullScreen          = uint(1 << 14)
	nsWindowStyleMaskFullSizeContentView = uint(1 << 15)

	nsWindowTitleVisible = int(0)
	nsWindowTitleHidden  = int(1)

	nsWindowTitlebarSeparatorAutomatic = int(0)
	nsWindowTitlebarSeparatorNone      = int(1)

	nsWindowCloseButton       = uint(0)
	nsWindowMiniaturizeButton = uint(1)
	nsWindowZoomButton        = uint(2)

	nsLayoutDirectionRightToLeft = int(1)
)

var (
	selStyleMask                     = objc.RegisterName("styleMask")
	selSetStyleMask                  = objc.RegisterName("setStyleMask:")
	selSetTitlebarAppearsTransparent = objc.RegisterName("setTitlebarAppearsTransparent:")
	selSetTitleVisibility            = objc.RegisterName("setTitleVisibility:")
	selSetTitlebarSeparatorStyle     = objc.RegisterName("setTitlebarSeparatorStyle:")
	selFrame                         = objc.RegisterName("frame")
	selContentLayoutRect             = objc.RegisterName("contentLayoutRect")
	selStandardWindowButton          = objc.RegisterName("standardWindowButton:")
	selIsHidden                      = objc.RegisterName("isHidden")
	selWindowTitlebarLayoutDirection = objc.RegisterName("windowTitlebarLayoutDirection")
	selCurrentEvent                  = objc.RegisterName("currentEvent")
	selPerformWindowDragWithEvent    = objc.RegisterName("performWindowDragWithEvent:")
	selPerformZoom                   = objc.RegisterName("performZoom:")
	selPerformMiniaturize            = objc.RegisterName("performMiniaturize:")
	selStandardUserDefaults          = objc.RegisterName("standardUserDefaults")
	selStringForKey                  = objc.RegisterName("stringForKey:")
	selSetNeedsLayout                = objc.RegisterName("setNeedsLayout:")
	selRespondsToSelector            = objc.RegisterName("respondsToSelector:")
)

// applyPlatformTitlebar configures the macOS host window for full-bleed
// content extending under a transparent hidden title bar, or restores the
// standard title bar, and returns the current overlaid titlebar insets.
func applyPlatformTitlebar(fullBleed bool) nativeui.TitlebarInsets {
	var insets nativeui.TitlebarInsets
	ebiten.RunOnMainThread(func() {
		win := axFindWindow()
		if win == 0 {
			return
		}
		insets = applyDarwinTitlebarOnWindow(win, fullBleed)
	})
	return insets
}

func applyDarwinTitlebarOnWindow(win objc.ID, fullBleed bool) nativeui.TitlebarInsets {
	if win == 0 {
		return nativeui.TitlebarInsets{}
	}
	mask := objc.Send[uint](win, selStyleMask)
	hasFull := mask&nsWindowStyleMaskFullSizeContentView != 0
	if fullBleed != hasFull {
		if fullBleed {
			mask |= nsWindowStyleMaskFullSizeContentView
		} else {
			mask &^= nsWindowStyleMaskFullSizeContentView
		}
		win.Send(selSetStyleMask, mask)
	}
	win.Send(selSetTitlebarAppearsTransparent, fullBleed)
	if fullBleed {
		win.Send(selSetTitleVisibility, nsWindowTitleHidden)
	} else {
		win.Send(selSetTitleVisibility, nsWindowTitleVisible)
	}
	if objc.Send[bool](win, selRespondsToSelector, selSetTitlebarSeparatorStyle) {
		if fullBleed {
			win.Send(selSetTitlebarSeparatorStyle, nsWindowTitlebarSeparatorNone)
		} else {
			win.Send(selSetTitlebarSeparatorStyle, nsWindowTitlebarSeparatorAutomatic)
		}
	}
	if content := win.Send(selContentView); content != 0 {
		content.Send(selSetNeedsLayout, true)
	}
	return darwinTitlebarInsetsOnWindow(win, fullBleed)
}

func darwinTitlebarInsetsOnWindow(win objc.ID, fullBleed bool) nativeui.TitlebarInsets {
	if !fullBleed || win == 0 {
		return nativeui.TitlebarInsets{}
	}
	mask := objc.Send[uint](win, selStyleMask)
	if mask&nsWindowStyleMaskFullScreen != 0 {
		return nativeui.TitlebarInsets{}
	}
	frame := objc.Send[cgRect](win, selFrame)
	layout := objc.Send[cgRect](win, selContentLayoutRect)
	height := math.Round(max(0, frame.Size.H-layout.Size.H))
	leading := 78.0
	rtl := objc.Send[int](win, selWindowTitlebarLayoutDirection) == nsLayoutDirectionRightToLeft
	found := false
	edge := 0.0
	for _, kind := range [...]uint{nsWindowCloseButton, nsWindowMiniaturizeButton, nsWindowZoomButton} {
		btn := win.Send(selStandardWindowButton, kind)
		if btn == 0 || objc.Send[bool](btn, selIsHidden) {
			continue
		}
		bounds := objc.Send[cgRect](btn, selBounds)
		rect := objc.Send[cgRect](btn, selConvertRectToView, bounds, objc.ID(0))
		if rtl {
			if !found || rect.Origin.X < edge {
				edge = rect.Origin.X
				found = true
			}
		} else {
			right := rect.Origin.X + rect.Size.W
			if !found || right > edge {
				edge = right
				found = true
			}
		}
	}
	if found {
		if rtl {
			leading = math.Ceil(max(0, frame.Size.W-edge+12))
		} else {
			leading = math.Ceil(max(0, edge+12))
		}
	}
	return nativeui.TitlebarInsets{Height: height, Leading: leading}
}

func startPlatformWindowDrag() {
	ebiten.RunOnMainThread(func() {
		win := axFindWindow()
		if win == 0 {
			return
		}
		app := objc.ID(objc.GetClass("NSApplication")).Send(selSharedApplication)
		if app == 0 {
			return
		}
		event := app.Send(selCurrentEvent)
		if event == 0 {
			return
		}
		win.Send(selPerformWindowDragWithEvent, event)
	})
}

func handlePlatformTitlebarDoubleClick() {
	ebiten.RunOnMainThread(func() {
		win := axFindWindow()
		if win == 0 {
			return
		}
		action := darwinTitlebarDoubleClickAction()
		switch action {
		case "Minimize":
			win.Send(selPerformMiniaturize, objc.ID(0))
		case "None":
		default:
			win.Send(selPerformZoom, objc.ID(0))
		}
	})
}

func darwinTitlebarDoubleClickAction() string {
	defaults := objc.ID(objc.GetClass("NSUserDefaults")).Send(selStandardUserDefaults)
	if defaults == 0 {
		return ""
	}
	key := objc.ID(objc.GetClass("NSString")).Send(selStringWithUTF8, "AppleActionOnDoubleClick")
	if key == 0 {
		return ""
	}
	val := defaults.Send(selStringForKey, key)
	if val == 0 {
		return ""
	}
	return objc.Send[string](val, selUTF8String)
}
