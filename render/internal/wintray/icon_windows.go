package wintray

import (
	"runtime"
	"slices"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const (
	NIMAdd                    = 0
	NIMDelete                 = 2
	nimSetFocus               = 3
	NIMSetVersion             = 4
	notifyIconVersion4        = 4
	notificationMenuSeparator = 0x0800 // MF_SEPARATOR
)

var (
	user32                 = windows.NewLazySystemDLL("user32.dll")
	sendMessage            = user32.NewProc("SendMessageW")
	postMessage            = user32.NewProc("PostMessageW")
	loadIcon               = user32.NewProc("LoadIconW")
	showWindow             = user32.NewProc("ShowWindow")
	isWindowVisible        = user32.NewProc("IsWindowVisible")
	isWindowEnabled        = user32.NewProc("IsWindowEnabled")
	createPopupMenu        = user32.NewProc("CreatePopupMenu")
	appendMenu             = user32.NewProc("AppendMenuW")
	destroyMenu            = user32.NewProc("DestroyMenu")
	trackPopupMenu         = user32.NewProc("TrackPopupMenu")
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

// NotifyIconData matches NOTIFYICONDATAW, including its pointer-sized fields.
type NotifyIconData struct {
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

type point struct{ X, Y int32 }

// Icon owns one shell registration and is used on its window's message thread.
type Icon struct {
	hwnd           uintptr
	name           string
	callback       uint32
	taskbarCreated uint32
	Notify         func(uint32, *NotifyIconData) bool
	added          bool
	menu           *notificationMenu
	generation     uint64
}

func NewIcon(hwnd uintptr, callback uint32, name string) *Icon {
	taskbar := windows.StringToUTF16Ptr("TaskbarCreated")
	message, _, _ := registerWindowMessage.Call(uintptr(unsafe.Pointer(taskbar)))
	runtime.KeepAlive(taskbar)
	return &Icon{hwnd: hwnd, name: name, callback: callback, taskbarCreated: uint32(message), Notify: notifyShell}
}

func (icon *Icon) Registered() bool { return icon.added }

func notifyShell(command uint32, data *NotifyIconData) bool {
	ok, _, _ := shellNotifyIcon.Call(uintptr(command), uintptr(unsafe.Pointer(data)))
	return ok != 0
}

func newNotifyIconData(hwnd uintptr) NotifyIconData {
	return NotifyIconData{Size: uint32(unsafe.Sizeof(NotifyIconData{})), Window: hwnd, ID: IconID}
}

func (icon *Icon) Add() {
	if icon.added {
		return
	}
	data := newNotifyIconData(icon.hwnd)
	data.Flags = 0x01 | 0x02 | 0x04 | 0x80 // NIF_MESSAGE | NIF_ICON | NIF_TIP | NIF_SHOWTIP
	data.Callback = icon.callback
	data.Icon = notificationWindowIcon(icon.hwnd)
	data.Tip = notificationTip(icon.name)
	if !icon.Notify(NIMAdd, &data) {
		return
	}
	icon.added = true
	icon.generation++
	data = newNotifyIconData(icon.hwnd)
	data.Version = notifyIconVersion4
	if !icon.Notify(NIMSetVersion, &data) {
		icon.Remove()
	}
}

func (icon *Icon) Remove() {
	if icon.added {
		icon.added = false
		data := newNotifyIconData(icon.hwnd)
		icon.Notify(NIMDelete, &data)
	}
}

// notificationWindowIcon borrows the existing icon. The window or system
// still owns its handle.
func notificationWindowIcon(hwnd uintptr) uintptr {
	for _, kind := range []uintptr{0, 2, 1} { // ICON_SMALL, ICON_SMALL2, ICON_BIG
		if icon, _, _ := sendMessage.Call(hwnd, 0x007f, kind, 0); icon != 0 { // WM_GETICON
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

// Message handles shell callbacks and recreates the registration after
// TaskbarCreated. Windows also broadcasts it after a primary display DPI change.
func (icon *Icon) Message(msg uint32, lparam uintptr) (Command, bool) {
	if msg == icon.taskbarCreated && msg != 0 {
		icon.Remove()
		icon.Add()
		return None, true
	}
	if msg != icon.callback {
		return None, false
	}
	return notificationEvent(lparam, icon.added, icon.menu != nil), true
}

// Selection retains the menu and shell registration that supplied the choice.
// A host may resolve it after the window procedure returns.
type Selection struct {
	icon       *Icon
	menu       *notificationMenu
	item       uintptr
	generation uint64
}

func (s Selection) Command() Command {
	if s.icon == nil || !s.icon.added || s.icon.generation != s.generation {
		return None
	}
	switch s.item {
	case 0:
		return focusIcon
	case OpenItem:
		return Open
	case CloseItem:
		return Close
	default:
		return ScreenAction
	}
}

func (s Selection) Action(p nativeframe.PaneView, owner uintptr, state winmenu.State) string {
	if s.Command() != ScreenAction {
		return ""
	}
	return s.menu.action(s.item, p, owner, state)
}

// Invalidate remembers a pane or ownership change even if the previous
// state returns before the native popup closes.
func (icon *Icon) Invalidate(p nativeframe.PaneView, owner uintptr, state winmenu.State) {
	if m := icon.menu; m != nil && len(m.entries) > 0 && !m.matches(p, owner, state) {
		m.stale = true
	}
}

// Popup tracks a menu on the owner's thread and releases it before selected
// runs. TrackPopupMenu pumps messages, so the caller must recheck admission.
func (icon *Icon) Popup(owner uintptr, p nativeframe.PaneView, state winmenu.State, track func(menu, owner, iconWindow uintptr) uintptr, selected func(Selection)) {
	if !icon.added || icon.menu != nil {
		return
	}
	popup := &notificationMenu{owner: owner, key: p.Key, level: p.Level}
	if owner == icon.hwnd && state.CanDispatch() {
		popup.entries = slices.Clone(p.NotificationAreaMenu)
	}
	menu := makeNotificationPopup(popup.entries)
	if menu == 0 {
		return
	}
	selection := Selection{icon: icon, menu: popup, generation: icon.generation}
	icon.menu = popup
	defer func() { icon.menu = nil }()
	if track == nil {
		track = trackNotificationMenu
	}
	selection.item = track(menu, owner, icon.hwnd)
	destroyMenu.Call(menu)
	switch selection.Command() {
	case None:
	case focusIcon:
		data := newNotifyIconData(icon.hwnd)
		icon.Notify(nimSetFocus, &data)
	default:
		selected(selection)
	}
}

func makeNotificationPopup(entries []nativeui.MenuEntry) uintptr {
	menu, _, _ := createPopupMenu.Call()
	if menu == 0 {
		return 0
	}
	complete := false
	defer func() {
		if !complete {
			destroyMenu.Call(menu)
		}
	}()
	if !winmenu.AppendText(menu, 0, OpenItem, "&Open") {
		return 0
	}
	if len(entries) > 0 {
		if ok, _, _ := appendMenu.Call(menu, notificationMenuSeparator, 0, 0); ok == 0 {
			return 0
		}
		for i, entry := range entries {
			if !winmenu.AppendLabel(menu, 0, uintptr(FirstActionItem+i), entry.Label) {
				return 0
			}
		}
		if ok, _, _ := appendMenu.Call(menu, notificationMenuSeparator, 0, 0); ok == 0 {
			return 0
		}
	}
	complete = winmenu.AppendText(menu, 0, CloseItem, "&Close")
	if !complete {
		return 0
	}
	return menu
}

func trackNotificationMenu(menu, owner, iconWindow uintptr) uintptr {
	anchor := notificationIconAnchor(iconWindow)
	// TrackPopupMenu requires a foreground owner and a posted message
	// afterward so it dismisses on outside clicks and can reopen.
	setForegroundWindow.Call(owner)
	choice, _, _ := trackPopupMenu.Call(menu, 0x100|0x80|0x20|0x02, // RETURNCMD | NONOTIFY | BOTTOMALIGN | RIGHTBUTTON
		uintptr(anchor.X), uintptr(anchor.Y), 0, owner, 0)
	postMessage.Call(owner, 0, 0, 0) // WM_NULL
	return choice
}

func notificationIconAnchor(hwnd uintptr) point {
	// The version 4 callback leaves wParam undefined for WM_CONTEXTMENU.
	// Query the icon location so a keyboard menu opens next to the icon too.
	id := notifyIconIdentifier{Size: uint32(unsafe.Sizeof(notifyIconIdentifier{})), Window: hwnd, ID: IconID}
	var area struct{ Left, Top, Right, Bottom int32 }
	result, _, _ := shellNotifyIconGetRect.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&area)))
	// For a hidden icon the shell can return S_FALSE with the overflow
	// button's rectangle. It is still a useful anchor.
	if int32(result) >= 0 && area.Right > area.Left && area.Bottom > area.Top {
		return point{X: area.Left + (area.Right-area.Left)/2, Y: area.Top}
	}
	var cursor point
	getCursorPos.Call(uintptr(unsafe.Pointer(&cursor)))
	return cursor
}

func Enabled(hwnd uintptr) bool {
	enabled, _, _ := isWindowEnabled.Call(hwnd)
	return enabled != 0
}

func Restored(hwnd uintptr) bool {
	minimized, _, _ := isIconic.Call(hwnd)
	visible, _, _ := isWindowVisible.Call(hwnd)
	return minimized == 0 && visible != 0
}

func Restore(hwnd uintptr) {
	if minimized, _, _ := isIconic.Call(hwnd); minimized != 0 {
		showWindow.Call(hwnd, 9) // SW_RESTORE
	} else if visible, _, _ := isWindowVisible.Call(hwnd); visible == 0 {
		showWindow.Call(hwnd, 5) // SW_SHOW
	}
}

// Focus activates the enabled dialog when a native modal window owns target.
func Focus(target uintptr) {
	if !Enabled(target) {
		popup, _, _ := getWindow.Call(target, 6) // GW_ENABLEDPOPUP
		if visible, _, _ := isWindowVisible.Call(popup); popup == 0 || popup == target || visible == 0 {
			return
		}
		target = popup
	}
	setForegroundWindow.Call(target)
}
