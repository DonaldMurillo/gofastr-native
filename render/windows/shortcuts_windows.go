package windows

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	getForegroundWindow = user32.NewProc("GetForegroundWindow")
	isChild             = user32.NewProc("IsChild")
	imm32               = windows.NewLazySystemDLL("imm32.dll")
	immGetContext       = imm32.NewProc("ImmGetContext")
	immReleaseContext   = imm32.NewProc("ImmReleaseContext")
	immComposition      = imm32.NewProc("ImmGetCompositionStringW")
	immCandidateLists   = imm32.NewProc("ImmGetCandidateListCountW")
)

func keyDown(virtualKey uintptr) bool {
	state, _, _ := getKeyState.Call(virtualKey)
	return state&0x8000 != 0
}

func (w *window) translateShortcut(msg *message) bool {
	if msg.WParam < 'A' || msg.WParam > 'Z' || msg.LParam&(1<<30) != 0 { // previous key state
		return false
	}
	if !keyDown(0x11) || keyDown(0x12) || keyDown(0x5b) || keyDown(0x5c) { // Ctrl, Alt, left/right Windows
		return false
	}
	foreground, _, _ := getForegroundWindow.Call()
	if foreground != w.hwnd || focused() != msg.Window || !isWindowEnabled(w.hwnd) {
		return false
	}
	return w.pressShortcut(msg.Window, byte(msg.WParam), keyDown(0x10)) // Shift
}

func (w *window) pressShortcut(hwnd uintptr, letter byte, shift bool) bool {
	if w.controller == nil || w.sheet != nil || hwnd == 0 {
		return false
	}
	root, _, _ := getAncestor.Call(hwnd, 2) // GA_ROOT
	if root != w.hwnd {
		return false
	}
	p := w.shortcutPane(hwnd)
	if p == nil {
		return false
	}
	id := w.controller.ShortcutAction(p.view, letter, shift)
	if id == "" || nativeCompositionActive(hwnd) {
		return false
	}
	w.acting().Action(p.view.Level, id)
	return true
}

func (w *window) shortcutPane(hwnd uintptr) *pane {
	if b := w.byHandle[hwnd]; b != nil && w.panes[b.pane].shown {
		return w.panes[b.pane]
	}
	if p, tile := w.gridControl(hwnd); tile != nil && p.shown {
		return p
	}
	for i := range w.frame.Panes {
		p := w.panes[i]
		if hwnd == p.list || hwnd == p.search || hwnd == p.text {
			return p
		}
		if p.form == nil {
			continue
		}
		for _, field := range p.form.fields {
			if hwnd != field.control {
				child, _, _ := isChild.Call(field.control, hwnd)
				if child == 0 {
					continue
				}
			}
			if isSelectKind(field.field.Kind) && send(field.control, 0x0157, 0, 0) != 0 || // CB_GETDROPPEDSTATE
				field.field.Kind == "date" && send(field.control, 0x1008, 0, 0) != 0 { // DTM_GETMONTHCAL
				return nil
			}
			return p
		}
	}
	if len(w.frame.Panes) == 1 {
		return w.panes[0]
	}
	return nil
}

func nativeCompositionActive(hwnd uintptr) bool {
	context, _, _ := immGetContext.Call(hwnd)
	if context == 0 {
		return false
	}
	defer immReleaseContext.Call(hwnd, context)
	length, _, _ := immComposition.Call(context, 0x0008, 0, 0) // GCS_COMPSTR
	if int32(length) > 0 {
		return true
	}
	var count uint32
	immCandidateLists.Call(context, uintptr(unsafe.Pointer(&count)))
	return count > 0
}
