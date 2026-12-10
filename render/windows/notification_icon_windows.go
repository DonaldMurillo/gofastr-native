package windows

import (
	"strconv"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmNotificationIcon = 0x8002 // WM_APP + 2
	notificationIconID = 1
	nimAdd             = 0
	nimDelete          = 2
	nimSetFocus        = 3
	nimSetVersion      = 4
	notifyIconVersion4 = 4
	ninSelect          = 0x0400
	ninKeySelect       = 0x0401
	wmLeftButtonUp     = 0x0202
	wmContextMenu      = 0x007b

	notificationOpen  = 1
	notificationClose = 2
)

var (
	shell32                = windows.NewLazySystemDLL("shell32.dll")
	shellNotifyIcon        = shell32.NewProc("Shell_NotifyIconW")
	shellNotifyIconGetRect = shell32.NewProc("Shell_NotifyIconGetRect")
	registerWindowMessage  = user32.NewProc("RegisterWindowMessageW")
	getClassLongPtr        = user32.NewProc("GetClassLongPtrW")
	getClassLong           = user32.NewProc("GetClassLongW")
	getCursorPos           = user32.NewProc("GetCursorPos")
	getWindow              = user32.NewProc("GetWindow")
	isIconic               = user32.NewProc("IsIconic")
	setForegroundWindow    = user32.NewProc("SetForegroundWindow")
)

// notifyIconData matches NOTIFYICONDATAW, including its pointer-sized fields.
type notifyIconData struct {
	Size                uint32
	Window              uintptr
	ID, Flags, Callback uint32
	Icon                uintptr
	Tip                 [128]uint16
	State, StateMask    uint32
	Info                [256]uint16
	Version             uint32 // union with the unused notification timeout
	InfoTitle           [64]uint16
	InfoFlags           uint32
	GUID                windows.GUID
	BalloonIcon         uintptr
}

type notifyIconIdentifier struct {
	Size   uint32
	Window uintptr
	ID     uint32
	GUID   windows.GUID
}

// notificationIcon is owned by the main window and used on its UI thread.
type notificationIcon struct {
	taskbarCreated uint32
	notify         func(uint32, *notifyIconData) bool
	added          bool
	menuOpen       bool
}

func (w *window) startNotificationIcon() {
	message, _, _ := registerWindowMessage.Call(uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
	w.notificationIcon = &notificationIcon{taskbarCreated: uint32(message), notify: notifyShell}
	w.notificationIcon.add(w.hwnd, w.app.Name)
}

func notifyShell(command uint32, data *notifyIconData) bool {
	ok, _, _ := shellNotifyIcon.Call(uintptr(command), uintptr(unsafe.Pointer(data)))
	return ok != 0
}

func newNotifyIconData(hwnd uintptr) notifyIconData {
	return notifyIconData{Size: uint32(unsafe.Sizeof(notifyIconData{})), Window: hwnd, ID: notificationIconID}
}

func (icon *notificationIcon) add(hwnd uintptr, name string) {
	if icon.added {
		return
	}
	data := newNotifyIconData(hwnd)
	data.Flags = 0x01 | 0x02 | 0x04 | 0x80 // NIF_MESSAGE | NIF_ICON | NIF_TIP | NIF_SHOWTIP
	data.Callback = wmNotificationIcon
	data.Icon = notificationWindowIcon(hwnd)
	end := copy(data.Tip[:len(data.Tip)-1], utf16.Encode([]rune(strings.TrimSpace(name))))
	if end > 0 && data.Tip[end-1] >= 0xd800 && data.Tip[end-1] <= 0xdbff {
		data.Tip[end-1] = 0 // the last surrogate pair did not fit
	}
	if !icon.notify(nimAdd, &data) {
		return
	}
	icon.added = true
	data = newNotifyIconData(hwnd)
	data.Version = notifyIconVersion4
	if !icon.notify(nimSetVersion, &data) {
		icon.remove(hwnd)
	}
}

func (icon *notificationIcon) remove(hwnd uintptr) {
	if icon.added {
		icon.added = false
		data := newNotifyIconData(hwnd)
		icon.notify(nimDelete, &data)
	}
}

func (w *window) removeNotificationIcon() {
	if icon := w.notificationIcon; icon != nil {
		w.notificationIcon = nil
		icon.remove(w.hwnd)
	}
}

// notificationWindowIcon borrows the existing icon. The window or system
// still owns its handle.
func notificationWindowIcon(hwnd uintptr) uintptr {
	for _, kind := range []uintptr{0, 2, 1} { // ICON_SMALL, ICON_SMALL2, ICON_BIG
		if icon := send(hwnd, 0x007f, kind, 0); icon != 0 { // WM_GETICON
			return icon
		}
	}
	classIcon := getClassLongPtr
	if strconv.IntSize == 32 {
		classIcon = getClassLong
	}
	for _, index := range []int{-34, -14} { // GCLP_HICONSM, GCLP_HICON
		if icon, _, _ := classIcon.Call(hwnd, uintptr(index)); icon != 0 {
			return icon
		}
	}
	icon, _, _ := loadIcon.Call(0, 32512) // shared IDI_APPLICATION
	return icon
}

func (w *window) notificationIconMessage(msg uint32, lparam uintptr) bool {
	icon := w.notificationIcon
	if msg == icon.taskbarCreated && msg != 0 {
		// Windows 10 also sends this when the primary display DPI changes.
		// Remove any surviving icon before adding the same window/ID again.
		icon.remove(w.hwnd)
		icon.add(w.hwnd, w.app.Name)
		return true
	}
	if msg != wmNotificationIcon {
		return false
	}
	if !icon.added || icon.menuOpen || uint16(lparam>>16) != notificationIconID {
		return true
	}
	// Version 4 puts the icon ID in HIWORD and the event in LOWORD.
	switch uint16(lparam) {
	case ninSelect, ninKeySelect, wmLeftButtonUp:
		w.notificationIconCommand(notificationOpen)
	case wmContextMenu:
		w.notificationIconMenu()
	}
	return true
}

func (w *window) notificationIconMenu() {
	owner := w.dialogOwner()
	if !isWindowEnabled(owner) {
		w.activateFromNotificationIcon()
		return
	}
	menu, _, _ := createPopupMenu.Call()
	if menu == 0 {
		return
	}
	appendMenu.Call(menu, 0, notificationOpen, uintptr(unsafe.Pointer(wide("&Open"))))
	appendMenu.Call(menu, 0, notificationClose, uintptr(unsafe.Pointer(wide("&Close"))))
	anchor := notificationIconAnchor(w.hwnd)
	icon := w.notificationIcon
	icon.menuOpen = true
	// TrackPopupMenu requires a foreground owner and a posted message
	// afterward so it dismisses on outside clicks and can reopen.
	setForegroundWindow.Call(owner)
	choice, _, _ := trackPopupMenu.Call(menu, 0x100|0x80|0x20|0x02, // RETURNCMD | NONOTIFY | BOTTOMALIGN | RIGHTBUTTON
		uintptr(anchor.X), uintptr(anchor.Y), 0, owner, 0)
	postMessage.Call(owner, 0, 0, 0) // WM_NULL
	destroyMenu.Call(menu)
	icon.menuOpen = false
	if w.notificationIcon != icon || !icon.added {
		return
	}
	if choice == 0 {
		data := newNotifyIconData(w.hwnd)
		icon.notify(nimSetFocus, &data)
		return
	}
	w.notificationIconCommand(choice)
}

func notificationIconAnchor(hwnd uintptr) point {
	// The version 4 callback leaves wParam undefined for WM_CONTEXTMENU.
	// Query the icon location so a keyboard menu opens next to the icon too.
	id := notifyIconIdentifier{Size: uint32(unsafe.Sizeof(notifyIconIdentifier{})), Window: hwnd, ID: notificationIconID}
	var area rect
	result, _, _ := shellNotifyIconGetRect.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&area)))
	// For a hidden icon the shell can return S_FALSE with the overflow
	// button's rectangle. It is still a useful anchor.
	if int32(result) >= 0 && area.width() > 0 && area.height() > 0 {
		return point{X: area.Left + (area.Right-area.Left)/2, Y: area.Top}
	}
	var cursor point
	getCursorPos.Call(uintptr(unsafe.Pointer(&cursor)))
	return cursor
}

func (w *window) notificationIconCommand(choice uintptr) {
	w.activateFromNotificationIcon()
	if choice == notificationClose {
		// A sheet participates in the main window's close guard. A native
		// dialog over either window must finish before another close request.
		if isWindowEnabled(w.dialogOwner()) {
			w.requestClose()
		}
	}
}

func (w *window) activateFromNotificationIcon() {
	if minimized, _, _ := isIconic.Call(w.hwnd); minimized != 0 {
		showWindow.Call(w.hwnd, 9) // SW_RESTORE
	} else if visible, _, _ := isWindowVisible.Call(w.hwnd); visible == 0 {
		showWindow.Call(w.hwnd, 5) // SW_SHOW
	}
	target := w.dialogOwner()
	if !isWindowEnabled(target) {
		popup, _, _ := getWindow.Call(target, 6) // GW_ENABLEDPOPUP
		if visible, _, _ := isWindowVisible.Call(popup); popup == 0 || popup == target || visible == 0 {
			return
		}
		target = popup
	}
	setForegroundWindow.Call(target)
}
