package desktop

import (
	"image"
	"slices"
	"sync"
	"unicode/utf16"

	"github.com/hajimehoshi/ebiten/v2"
)

// secondaryInput collects Win32 window messages on the main UI thread and
// hands per-frame snapshots to a secondary gpuWindow during Update.
type secondaryInput struct {
	mu sync.Mutex

	cursorPx         image.Point
	mouseDown        bool
	mouseJustPressed bool
	wheelDelta       float64

	focused       bool
	pressed       map[ebiten.Key]bool
	justPressed   []ebiten.Key
	chars         []rune
	highSurrogate uint16

	clientPx     image.Point
	dpi          uint32
	minimized    bool
	shown        bool
	closePending bool
	resized      bool
	dirty        bool
	cursorShape  ebiten.CursorShapeType

	frame secondaryFrameInput
	kb    gpuKeyboardSource
}

type secondaryFrameInput struct {
	cursorPx         image.Point
	mouseDown        bool
	mouseJustPressed bool
	wheelDelta       float64
	focused          bool
	pressed          map[ebiten.Key]bool
	justPressed      []ebiten.Key
	chars            []rune
	clientPx         image.Point
	dpi              uint32
	visible          bool
	closePending     bool
	resized          bool
	hasInput         bool
}

func newSecondaryInput(clientPx image.Point, dpi uint32) *secondaryInput {
	if dpi == 0 {
		dpi = 96
	}
	in := &secondaryInput{
		pressed:  make(map[ebiten.Key]bool),
		clientPx: clientPx,
		dpi:      dpi,
	}
	in.kb = gpuKeyboardSource{
		focused: func() bool { return in.frame.focused },
		chars: func(dst []rune) []rune {
			return append(dst, in.frame.chars...)
		},
		justPressed: func(key ebiten.Key) bool {
			return slices.Contains(in.frame.justPressed, key)
		},
		pressed: func(key ebiten.Key) bool {
			return in.frameKeyPressed(key)
		},
		appendJustPressed: func(dst []ebiten.Key) []ebiten.Key {
			return append(dst, in.frame.justPressed...)
		},
		keyName:        ebitenKeyName,
		readClipboard:  readClipboard,
		writeClipboard: writeClipboardText,
		// Secondary windows read WM_CHAR directly instead of sharing
		// Ebitengine's primary-window IME composer.
		update: nil,
	}
	return in
}

func (in *secondaryInput) keyboard() *gpuKeyboardSource {
	return &in.kb
}

func (in *secondaryInput) frameKeyPressed(key ebiten.Key) bool {
	if in.frame.pressed[key] {
		return true
	}
	switch key {
	case ebiten.KeyControl:
		return in.frame.pressed[ebiten.KeyControlLeft] || in.frame.pressed[ebiten.KeyControlRight]
	case ebiten.KeyShift:
		return in.frame.pressed[ebiten.KeyShiftLeft] || in.frame.pressed[ebiten.KeyShiftRight]
	case ebiten.KeyAlt:
		return in.frame.pressed[ebiten.KeyAltLeft] || in.frame.pressed[ebiten.KeyAltRight]
	case ebiten.KeyMeta:
		return in.frame.pressed[ebiten.KeyMetaLeft] || in.frame.pressed[ebiten.KeyMetaRight]
	}
	return false
}

func (in *secondaryInput) snapshot() secondaryFrameInput {
	in.mu.Lock()
	defer in.mu.Unlock()
	pressed := make(map[ebiten.Key]bool, len(in.pressed))
	for k, v := range in.pressed {
		if v {
			pressed[k] = true
		}
	}
	frame := secondaryFrameInput{
		cursorPx:         in.cursorPx,
		mouseDown:        in.mouseDown,
		mouseJustPressed: in.mouseJustPressed,
		wheelDelta:       in.wheelDelta,
		focused:          in.focused,
		pressed:          pressed,
		justPressed:      slices.Clone(in.justPressed),
		chars:            slices.Clone(in.chars),
		clientPx:         in.clientPx,
		dpi:              in.dpi,
		visible:          in.shown && !in.minimized,
		closePending:     in.closePending,
		resized:          in.resized,
		hasInput:         in.dirty,
	}
	in.mouseJustPressed = false
	in.wheelDelta = 0
	in.justPressed = in.justPressed[:0]
	in.chars = in.chars[:0]
	in.closePending = false
	in.resized = false
	in.dirty = false
	in.frame = frame
	return frame
}

func (in *secondaryInput) setMouseMove(x, y int) {
	in.mu.Lock()
	in.cursorPx = image.Pt(x, y)
	in.dirty = true
	in.mu.Unlock()
}

func (in *secondaryInput) setMouseButton(down bool, x, y int) {
	in.mu.Lock()
	in.cursorPx = image.Pt(x, y)
	if down && !in.mouseDown {
		in.mouseJustPressed = true
	}
	in.mouseDown = down
	in.dirty = true
	in.mu.Unlock()
}

func (in *secondaryInput) cancelCapture() {
	in.mu.Lock()
	in.mouseDown = false
	in.dirty = true
	in.mu.Unlock()
}

func (in *secondaryInput) addWheel(delta float64) {
	in.mu.Lock()
	in.wheelDelta += delta
	in.dirty = true
	in.mu.Unlock()
}

func (in *secondaryInput) setFocus(focused bool) {
	in.mu.Lock()
	in.focused = focused
	if !focused {
		clear(in.pressed)
		in.mouseDown = false
		in.highSurrogate = 0
	}
	in.dirty = true
	in.mu.Unlock()
}

func (in *secondaryInput) keyEvent(down bool, vk uint32, lparam uintptr, ctrl, shift, alt, meta bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.syncModifierLocked(ebiten.KeyControl, ebiten.KeyControlLeft, ebiten.KeyControlRight, ctrl)
	in.syncModifierLocked(ebiten.KeyShift, ebiten.KeyShiftLeft, ebiten.KeyShiftRight, shift)
	in.syncModifierLocked(ebiten.KeyAlt, ebiten.KeyAltLeft, ebiten.KeyAltRight, alt)
	in.syncModifierLocked(ebiten.KeyMeta, ebiten.KeyMetaLeft, ebiten.KeyMetaRight, meta)
	key, ok := vkToEbitenKey(vk, lparam)
	if !ok {
		return
	}
	if down {
		repeat := lparam&(1<<30) != 0
		in.pressed[key] = true
		if !repeat || repeatableEditKey(key) {
			in.justPressed = append(in.justPressed, key)
		}
	} else {
		delete(in.pressed, key)
	}
	in.dirty = true
}

func (in *secondaryInput) syncModifierLocked(key, left, right ebiten.Key, held bool) {
	if held {
		in.pressed[key] = true
	} else {
		delete(in.pressed, key)
		delete(in.pressed, left)
		delete(in.pressed, right)
	}
}

func (in *secondaryInput) pushUTF16(code uint16) {
	in.mu.Lock()
	defer in.mu.Unlock()
	switch {
	case code >= 0xd800 && code <= 0xdbff:
		in.highSurrogate = code
		return
	case code >= 0xdc00 && code <= 0xdfff:
		if in.highSurrogate != 0 {
			r := utf16.DecodeRune(rune(in.highSurrogate), rune(code))
			in.highSurrogate = 0
			in.chars = append(in.chars, r)
			in.dirty = true
		}
		return
	default:
		in.highSurrogate = 0
		in.chars = append(in.chars, rune(code))
		in.dirty = true
	}
}

func (in *secondaryInput) setSize(width, height int, minimized bool) {
	in.mu.Lock()
	in.minimized = minimized
	if !minimized && width > 0 && height > 0 {
		next := image.Pt(width, height)
		if next != in.clientPx {
			in.clientPx = next
			in.resized = true
		}
	}
	in.dirty = true
	in.mu.Unlock()
}

func (in *secondaryInput) setDPI(dpi uint32) {
	if dpi == 0 {
		return
	}
	in.mu.Lock()
	if in.dpi != dpi {
		in.dpi = dpi
		in.resized = true
		in.dirty = true
	}
	in.mu.Unlock()
}

func (in *secondaryInput) setShown(shown bool) {
	in.mu.Lock()
	in.shown = shown
	in.dirty = true
	in.mu.Unlock()
}

func (in *secondaryInput) requestClose() {
	in.mu.Lock()
	in.closePending = true
	in.dirty = true
	in.mu.Unlock()
}

func (in *secondaryInput) isVisible() bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.shown && !in.minimized
}

func (in *secondaryInput) metrics() (image.Point, uint32) {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.clientPx, in.dpi
}

func (in *secondaryInput) setCursor(shape ebiten.CursorShapeType) {
	in.mu.Lock()
	in.cursorShape = shape
	in.mu.Unlock()
}

func (in *secondaryInput) cursor() ebiten.CursorShapeType {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.cursorShape
}

func repeatableEditKey(key ebiten.Key) bool {
	switch key {
	case ebiten.KeyArrowLeft, ebiten.KeyArrowRight, ebiten.KeyArrowUp, ebiten.KeyArrowDown,
		ebiten.KeyBackspace, ebiten.KeyDelete, ebiten.KeyPageUp, ebiten.KeyPageDown:
		return true
	}
	return false
}

func vkToEbitenKey(vk uint32, lparam uintptr) (ebiten.Key, bool) {
	if vk >= 'A' && vk <= 'Z' {
		return ebiten.KeyA + ebiten.Key(vk-'A'), true
	}
	if vk >= '0' && vk <= '9' {
		return ebiten.Key0 + ebiten.Key(vk-'0'), true
	}
	extended := lparam&(1<<24) != 0
	switch vk {
	case 0x08: // VK_BACK
		return ebiten.KeyBackspace, true
	case 0x09: // VK_TAB
		return ebiten.KeyTab, true
	case 0x0d: // VK_RETURN
		return ebiten.KeyEnter, true
	case 0x10: // VK_SHIFT
		if (lparam>>16)&0xff == 0x36 {
			return ebiten.KeyShiftRight, true
		}
		return ebiten.KeyShiftLeft, true
	case 0xa0: // VK_LSHIFT
		return ebiten.KeyShiftLeft, true
	case 0xa1: // VK_RSHIFT
		return ebiten.KeyShiftRight, true
	case 0x11: // VK_CONTROL
		if extended {
			return ebiten.KeyControlRight, true
		}
		return ebiten.KeyControlLeft, true
	case 0xa2: // VK_LCONTROL
		return ebiten.KeyControlLeft, true
	case 0xa3: // VK_RCONTROL
		return ebiten.KeyControlRight, true
	case 0x12: // VK_MENU
		if extended {
			return ebiten.KeyAltRight, true
		}
		return ebiten.KeyAltLeft, true
	case 0xa4: // VK_LMENU
		return ebiten.KeyAltLeft, true
	case 0xa5: // VK_RMENU
		return ebiten.KeyAltRight, true
	case 0x1b: // VK_ESCAPE
		return ebiten.KeyEscape, true
	case 0x20: // VK_SPACE
		return ebiten.KeySpace, true
	case 0x21: // VK_PRIOR
		return ebiten.KeyPageUp, true
	case 0x22: // VK_NEXT
		return ebiten.KeyPageDown, true
	case 0x23: // VK_END
		return ebiten.KeyEnd, true
	case 0x24: // VK_HOME
		return ebiten.KeyHome, true
	case 0x25: // VK_LEFT
		return ebiten.KeyArrowLeft, true
	case 0x26: // VK_UP
		return ebiten.KeyArrowUp, true
	case 0x27: // VK_RIGHT
		return ebiten.KeyArrowRight, true
	case 0x28: // VK_DOWN
		return ebiten.KeyArrowDown, true
	case 0x2e: // VK_DELETE
		return ebiten.KeyDelete, true
	case 0x5b: // VK_LWIN
		return ebiten.KeyMetaLeft, true
	case 0x5c: // VK_RWIN
		return ebiten.KeyMetaRight, true
	}
	return 0, false
}

func ebitenKeyName(key ebiten.Key) string {
	if key >= ebiten.KeyA && key <= ebiten.KeyZ {
		return string(rune('a' + (key - ebiten.KeyA)))
	}
	if key >= ebiten.Key0 && key <= ebiten.Key9 {
		return string(rune('0' + (key - ebiten.Key0)))
	}
	return ""
}

// copyRGBAToBGRA converts Ebitengine RGBA pixels to a top-down 32-bit Windows
// DIB buffer (BGRX).
func copyRGBAToBGRA(dst, src []byte) {
	n := min(len(dst), len(src))
	n &^= 3
	for i := 0; i < n; i += 4 {
		dst[i] = src[i+2]
		dst[i+1] = src[i+1]
		dst[i+2] = src[i]
		dst[i+3] = 0xff
	}
}
