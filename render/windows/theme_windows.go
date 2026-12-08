package windows

import (
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// palette holds the window's colors as COLORREF values (0x00BBGGRR). The
// light and dark values follow the Windows 11 neutral ramp; high contrast
// uses the system colors instead.
type palette struct {
	dark, highContrast bool

	base      uint32 // window background: navigation pane and status line
	layer     uint32 // content surface
	stroke    uint32 // divider between panes
	text      uint32
	secondary uint32
	hover     uint32
	selected  uint32
	pressed   uint32
	accent    uint32
	onAccent  uint32
	critical  uint32 // error messages
}

func rgb(r, g, b uint8) uint32 { return uint32(r) | uint32(g)<<8 | uint32(b)<<16 }

func sysColor(index uintptr) uint32 {
	color, _, _ := getSysColor.Call(index)
	return uint32(color)
}

// currentPalette reads the app mode, accent color and high contrast
// setting from the system.
func currentPalette() palette {
	if highContrast() {
		window, text, highlight, highlightText, gray := sysColor(5), sysColor(8), sysColor(13), sysColor(14), sysColor(17)
		return palette{highContrast: true, base: window, layer: window, stroke: text, text: text, secondary: gray,
			hover: window, selected: highlight, pressed: highlight, accent: highlight, onAccent: highlightText, critical: text}
	}
	return paletteFor(darkMode(), accentColor())
}

// paletteFor is the light or dark palette around accent.
func paletteFor(dark bool, accent uint32) palette {
	if dark {
		return palette{dark: true,
			base: rgb(0x20, 0x20, 0x20), layer: rgb(0x28, 0x28, 0x28), stroke: rgb(0x1c, 0x1c, 0x1c),
			text: rgb(0xff, 0xff, 0xff), secondary: rgb(0xc5, 0xc5, 0xc5),
			hover: rgb(0x32, 0x32, 0x32), selected: rgb(0x38, 0x38, 0x38), pressed: rgb(0x2c, 0x2c, 0x2c),
			accent: lighten(accent, 45), onAccent: rgb(0, 0, 0), critical: rgb(0xff, 0x99, 0xa4)}
	}
	return palette{
		base: rgb(0xf3, 0xf3, 0xf3), layer: rgb(0xfb, 0xfb, 0xfb), stroke: rgb(0xe5, 0xe5, 0xe5),
		text: rgb(0x1a, 0x1a, 0x1a), secondary: rgb(0x5f, 0x5f, 0x5f),
		hover: rgb(0xf0, 0xf0, 0xf0), selected: rgb(0xea, 0xea, 0xea), pressed: rgb(0xe3, 0xe3, 0xe3),
		accent: accent, onAccent: rgb(0xff, 0xff, 0xff), critical: rgb(0xc4, 0x2b, 0x1c)}
}

// lighten mixes color toward white by percent.
func lighten(color uint32, percent uint32) uint32 {
	mix := func(shift uint) uint32 {
		c := color >> shift & 0xff
		return (c + (0xff-c)*percent/100) << shift
	}
	return mix(0) | mix(8) | mix(16)
}

// darkMode reports the "Choose your default app mode" setting.
func darkMode() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	light, _, err := key.GetIntegerValue("AppsUseLightTheme")
	return err == nil && light == 0
}

// accentColor is the user's accent color, or the selection color when the
// accent cannot be read.
func accentColor() uint32 {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\DWM`, registry.QUERY_VALUE)
	if err == nil {
		defer key.Close()
		// AccentColor is 0xAABBGGRR, so its low bytes are already a COLORREF.
		if value, _, err := key.GetIntegerValue("AccentColor"); err == nil {
			return uint32(value) & 0xffffff
		}
	}
	return sysColor(13) // COLOR_HIGHLIGHT
}

func highContrast() bool {
	var settings struct {
		Size, Flags uint32
		Scheme      uintptr
	}
	settings.Size = uint32(unsafe.Sizeof(settings))
	ok, _, _ := systemParameters.Call(0x0042, uintptr(settings.Size), uintptr(unsafe.Pointer(&settings)), 0) // SPI_GETHIGHCONTRAST
	return ok != 0 && settings.Flags&1 != 0                                                                  // HCF_HIGHCONTRASTON
}

// windowsBuild is the running Windows build number.
func windowsBuild() uint32 {
	return windows.RtlGetVersion().BuildNumber
}

var preferDarkMenus = sync.OnceFunc(func() {
	// SetPreferredAppMode(AllowDark) is uxtheme ordinal 135 from build
	// 18362 on. It has no import name, so it is called by ordinal; it
	// makes popup menus follow the app mode.
	if windowsBuild() < 18362 {
		return
	}
	module, err := windows.LoadLibraryEx("uxtheme.dll", 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return
	}
	if proc, err := windows.GetProcAddressByOrdinal(module, 135); err == nil {
		syscallN(proc, 1)
	}
	if proc, err := windows.GetProcAddressByOrdinal(module, 136); err == nil { // FlushMenuThemes
		syscallN(proc)
	}
})

// applyFrame sets the title bar to the app mode and, on Windows 11 22H2
// and later, the Mica backdrop. The client area stays opaque, so Mica shows
// in the title bar only.
func applyFrame(hwnd uintptr, colors palette) {
	if dwmSetWindowAttribute.Find() != nil {
		return
	}
	build := windowsBuild()
	dark := int32(boolArg(colors.dark))
	attribute := uintptr(20) // DWMWA_USE_IMMERSIVE_DARK_MODE
	if build < 18985 {
		attribute = 19
	}
	if build >= 17763 {
		dwmSetWindowAttribute.Call(hwnd, attribute, uintptr(unsafe.Pointer(&dark)), 4)
	}
	if build >= 22621 {
		backdrop := int32(2) // DWMSBT_MAINWINDOW (Mica)
		dwmSetWindowAttribute.Call(hwnd, 38, uintptr(unsafe.Pointer(&backdrop)), 4)
	}
}

// themeControl gives a control's scroll bars and focus visuals the app mode.
func themeControl(hwnd uintptr, colors palette) {
	if setWindowTheme.Find() != nil {
		return
	}
	name := "Explorer"
	if colors.dark {
		name = "DarkMode_Explorer"
	}
	setWindowTheme.Call(hwnd, uintptr(unsafe.Pointer(wide(name))), 0)
}

// fonts are the window's GDI fonts at one DPI, on the Windows type ramp:
// Caption 12, Body 14, Subtitle 20 and Title 28 effective pixels.
type fonts struct {
	caption, body, bodyStrong, subtitle, title, icon, iconSmall uintptr
	glyphFace                                                   string
}

var (
	textFace    = sync.OnceValue(func() string { return firstFace("Segoe UI Variable Text", "Segoe UI") })
	displayFace = sync.OnceValue(func() string { return firstFace("Segoe UI Variable Display", "Segoe UI") })
	glyphFace   = sync.OnceValue(func() string { return firstFace("Segoe Fluent Icons", "Segoe MDL2 Assets") })
)

func newFonts(dpi int) fonts {
	font := func(px, weight int, face string) uintptr {
		height := int32(-(px*dpi + 48) / 96)
		handle, _, _ := createFont.Call(uintptr(height), 0, 0, 0, uintptr(weight), 0, 0, 0,
			1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide(face)))) // DEFAULT_CHARSET, CLEARTYPE_QUALITY
		return handle
	}
	return fonts{
		caption:    font(12, 400, textFace()),
		body:       font(14, 400, textFace()),
		bodyStrong: font(14, 600, textFace()),
		subtitle:   font(20, 600, displayFace()),
		title:      font(28, 600, displayFace()),
		icon:       font(16, 400, glyphFace()),
		iconSmall:  font(16, 400, glyphFace()),
		glyphFace:  glyphFace(),
	}
}

func (f fonts) release() {
	for _, font := range []uintptr{f.caption, f.body, f.bodyStrong, f.subtitle, f.title, f.icon, f.iconSmall} {
		if font != 0 {
			deleteObject.Call(font)
		}
	}
}

// firstFace returns the first installed font face of names, checked by
// asking GDI which face it actually selected.
func firstFace(names ...string) string {
	dc, _, _ := getDC.Call(0)
	defer releaseDC.Call(0, dc)
	for _, name := range names {
		height := int32(-16)
		font, _, _ := createFont.Call(uintptr(height), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 0, 0, uintptr(unsafe.Pointer(wide(name))))
		if font == 0 {
			continue
		}
		old, _, _ := selectObject.Call(dc, font)
		buffer := make([]uint16, 64)
		getTextFace.Call(dc, uintptr(len(buffer)), uintptr(unsafe.Pointer(&buffer[0])))
		selectObject.Call(dc, old)
		deleteObject.Call(font)
		if strings.EqualFold(windows.UTF16ToString(buffer), name) {
			return name
		}
	}
	return names[len(names)-1]
}
