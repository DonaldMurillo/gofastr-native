package windows

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Win32 messages, styles and notification codes used by the window.
const (
	wmDestroy         = 0x0002
	wmQuit            = 0x0012
	wmSize            = 0x0005
	wmShowWindow      = 0x0018
	wmPaint           = 0x000f
	wmClose           = 0x0010
	wmEraseBackground = 0x0014
	wmSettingChange   = 0x001a
	wmGetMinMaxInfo   = 0x0024
	wmSetFont         = 0x0030
	wmDrawItem        = 0x002b
	wmMeasureItem     = 0x002c
	wmNotify          = 0x004e
	wmKeyDown         = 0x0100
	wmSysKeyDown      = 0x0104
	wmCommand         = 0x0111
	wmHScroll         = 0x0114
	wmCtlColorEdit    = 0x0133
	wmCtlColorList    = 0x0134
	wmCtlColorStatic  = 0x0138
	wmMouseMove       = 0x0200
	wmXButtonUp       = 0x020c
	wmMouseLeave      = 0x02a3
	wmDPIChanged      = 0x02e0
	wmThemeChanged    = 0x031a
	dmGetDefID        = 0x0400
	wmWork            = 0x8001 // WM_APP + 1: run queued work results

	wsChild           = 0x40000000
	wsVisible         = 0x10000000
	wsTabStop         = 0x00010000
	wsVScroll         = 0x00200000
	wsClipChildren    = 0x02000000
	wsOverlapped      = 0x00cf0000 // WS_OVERLAPPEDWINDOW
	wsExControlParent = 0x00010000

	bsOwnerDraw   = 0x000b
	ssNoPrefix    = 0x0080
	ssCenter      = 0x0001
	ssEndEllipsis = 0x4000
	ssNotify      = 0x0100
	esMultiline   = 0x0004
	esReadOnly    = 0x0800
	esAutoVScroll = 0x0040

	lbsNotify           = 0x0001
	lbsOwnerDrawFixed   = 0x0010
	lbsHasStrings       = 0x0040
	lbsNoIntegralHeight = 0x0100
	lbAddString         = 0x0180
	lbResetContent      = 0x0184
	lbSetCurSel         = 0x0186
	lbGetCurSel         = 0x0188
	lbSetItemHeight     = 0x01a0
	lbnSelChange        = 1

	lvsReport           = 0x0001
	lvsSingleSel        = 0x0004
	lvsShowSelAlways    = 0x0008
	lvsOwnerData        = 0x1000
	lvsNoColumnHeader   = 0x4000
	lvmFirst            = 0x1000
	lvmSetBkColor       = lvmFirst + 1
	lvmSetImageList     = lvmFirst + 3
	lvmGetItemRect      = lvmFirst + 14
	lvmGetNextItem      = lvmFirst + 12
	lvmHitTest          = lvmFirst + 18
	lvmEnsureVisible    = lvmFirst + 19
	lvmRedrawItems      = lvmFirst + 21
	lvmSetColumnWidth   = lvmFirst + 30
	lvmSetTextBkColor   = lvmFirst + 38
	lvmSetItemState     = lvmFirst + 43
	lvmGetItemState     = lvmFirst + 44
	lvmSetItemCount     = lvmFirst + 47
	lvmSetExtendedStyle = lvmFirst + 54
	lvmInsertColumn     = lvmFirst + 97
	lvsExFullRowSelect  = 0x0020
	lvsExDoubleBuffer   = 0x00010000
	lvisFocused         = 0x0001
	lvisSelected        = 0x0002
	lvifText            = 0x0001
	lvnItemChanged      = -101
	lvnItemActivate     = -114
	lvnGetDispInfo      = -177
	nmClick             = -2
	nmCustomDraw        = -12
	cddsPrePaint        = 0x00000001
	cddsItemPrePaint    = 0x00010001
	cdrfNotifyItemDraw  = 0x00000020
	cdrfSkipDefault     = 0x00000004

	odtListBox     = 2
	odtButton      = 4
	odsSelected    = 0x0001
	odsDisabled    = 0x0004
	odsFocus       = 0x0010
	odsNoFocusRect = 0x0200

	ttsAlwaysTip      = 0x01
	ttsNoPrefix       = 0x02
	ttfIDIsHwnd       = 0x0001
	ttfSubclass       = 0x0010
	ttmAddTool        = 0x0432
	ttmDelTool        = 0x0433
	ttmSetMaxTipWidth = 0x0418

	dtCenter      = 0x0001
	dtVCenter     = 0x0004
	dtSingleLine  = 0x0020
	dtWordBreak   = 0x0010
	dtCalcRect    = 0x0400
	dtNoPrefix    = 0x0800
	dtEndEllipsis = 0x8000
	dtLeft        = 0x0000
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	comctl32 = windows.NewLazySystemDLL("comctl32.dll")
	uxtheme  = windows.NewLazySystemDLL("uxtheme.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")

	registerClass       = user32.NewProc("RegisterClassExW")
	createWindow        = user32.NewProc("CreateWindowExW")
	destroyWindow       = user32.NewProc("DestroyWindow")
	defWindowProc       = user32.NewProc("DefWindowProcW")
	showWindow          = user32.NewProc("ShowWindow")
	getMessage          = user32.NewProc("GetMessageW")
	peekMessage         = user32.NewProc("PeekMessageW")
	dispatchMessage     = user32.NewProc("DispatchMessageW")
	translateMessage    = user32.NewProc("TranslateMessage")
	isDialogMessage     = user32.NewProc("IsDialogMessageW")
	setFocus            = user32.NewProc("SetFocus")
	getFocus            = user32.NewProc("GetFocus")
	postMessage         = user32.NewProc("PostMessageW")
	sendMessage         = user32.NewProc("SendMessageW")
	postQuitMessage     = user32.NewProc("PostQuitMessage")
	setWindowPos        = user32.NewProc("SetWindowPos")
	beginDeferWindowPos = user32.NewProc("BeginDeferWindowPos")
	deferWindowPos      = user32.NewProc("DeferWindowPos")
	endDeferWindowPos   = user32.NewProc("EndDeferWindowPos")
	moveWindow          = user32.NewProc("MoveWindow")
	getClientRect       = user32.NewProc("GetClientRect")
	getWindowRect       = user32.NewProc("GetWindowRect")
	setWindowText       = user32.NewProc("SetWindowTextW")
	getWindowText       = user32.NewProc("GetWindowTextW")
	getDoubleClickTime  = user32.NewProc("GetDoubleClickTime")
	getWindowTextLength = user32.NewProc("GetWindowTextLengthW")
	invalidateRect      = user32.NewProc("InvalidateRect")
	redrawWindow        = user32.NewProc("RedrawWindow")
	loadCursor          = user32.NewProc("LoadCursorW")
	loadIcon            = user32.NewProc("LoadIconW")
	isWindowVisible     = user32.NewProc("IsWindowVisible")
	messageBox          = user32.NewProc("MessageBoxW")
	getDC               = user32.NewProc("GetDC")
	releaseDC           = user32.NewProc("ReleaseDC")
	fillRect            = user32.NewProc("FillRect")
	drawText            = user32.NewProc("DrawTextW")
	beginPaint          = user32.NewProc("BeginPaint")
	endPaint            = user32.NewProc("EndPaint")
	createPopupMenu     = user32.NewProc("CreatePopupMenu")
	appendMenu          = user32.NewProc("AppendMenuW")
	trackPopupMenu      = user32.NewProc("TrackPopupMenu")
	destroyMenu         = user32.NewProc("DestroyMenu")
	getSysColor         = user32.NewProc("GetSysColor")
	systemParameters    = user32.NewProc("SystemParametersInfoW")
	trackMouseEvent     = user32.NewProc("TrackMouseEvent")
	getKeyState         = user32.NewProc("GetKeyState")
	showScrollBar       = user32.NewProc("ShowScrollBar")
	getDPIForWindow     = user32.NewProc("GetDpiForWindow")
	getDPIForSystem     = user32.NewProc("GetDpiForSystem")
	setDPIAwareness     = user32.NewProc("SetProcessDpiAwarenessContext")

	createFont       = gdi32.NewProc("CreateFontW")
	deleteObject     = gdi32.NewProc("DeleteObject")
	selectObject     = gdi32.NewProc("SelectObject")
	setTextColor     = gdi32.NewProc("SetTextColor")
	setBkColor       = gdi32.NewProc("SetBkColor")
	setBkMode        = gdi32.NewProc("SetBkMode")
	createSolidBrush = gdi32.NewProc("CreateSolidBrush")
	createPen        = gdi32.NewProc("CreatePen")
	roundRect        = gdi32.NewProc("RoundRect")
	getTextFace      = gdi32.NewProc("GetTextFaceW")
	getTextExtent    = gdi32.NewProc("GetTextExtentPoint32W")
	getStockObject   = gdi32.NewProc("GetStockObject")

	initCommonControls = comctl32.NewProc("InitCommonControlsEx")
	setWindowSubclass  = comctl32.NewProc("SetWindowSubclass")
	defSubclassProc    = comctl32.NewProc("DefSubclassProc")
	imageListCreate    = comctl32.NewProc("ImageList_Create")
	imageListDestroy   = comctl32.NewProc("ImageList_Destroy")

	setWindowTheme        = uxtheme.NewProc("SetWindowTheme")
	dwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
)

type rect struct{ Left, Top, Right, Bottom int32 }

func (r rect) width() int  { return int(r.Right - r.Left) }
func (r rect) height() int { return int(r.Bottom - r.Top) }

type point struct{ X, Y int32 }

type size struct{ CX, CY int32 }

type message struct {
	Window  uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Point   point
	Private uint32
}

type windowClass struct {
	Size, Style                   uint32
	Proc                          uintptr
	ClassExtra, WindowExtra       int32
	Instance, Icon, Cursor, Brush uintptr
	Menu, Name                    *uint16
	SmallIcon                     uintptr
}

type notification struct {
	From, ID uintptr
	Code     int32
}

type listItem struct {
	Mask             uint32
	Index, Column    int32
	State, StateMask uint32
	Text             *uint16
	TextLimit, Image int32
	Param            uintptr
	Indent, Group    int32
	ColumnCount      uint32
	Columns, Formats uintptr
	GroupIndex       int32
}

type displayInfo struct {
	Header notification
	Item   listItem
}

type listColumn struct {
	Mask          uint32
	Format, Width int32
	Text          *uint16
	TextLimit     int32
	SubItem       int32
	Image, Order  int32
	Min, Default  int32
	Ideal         int32
}

type itemActivate struct {
	Header        notification
	Item, SubItem int32
}

type listChange struct {
	Header             notification
	Item, SubItem      int32
	NewState, OldState uint32
	Changed            uint32
	Point              point
	Param              uintptr
}

type hitTest struct {
	Point         point
	Flags         uint32
	Item, SubItem int32
	Group         int32
}

type customDraw struct {
	Header    notification
	Stage     uint32
	DC        uintptr
	Rect      rect
	ItemSpec  uintptr
	ItemState uint32
	ItemParam uintptr
}

type drawItem struct {
	ControlType, ControlID, ItemID, ItemAction, ItemState uint32
	Item, DC                                              uintptr
	Rect                                                  rect
	Data                                                  uintptr
}

type measureItem struct {
	ControlType, ControlID, ItemID, ItemWidth, ItemHeight uint32
	Data                                                  uintptr
}

type paintStruct struct {
	DC       uintptr
	Erase    int32
	Paint    rect
	Restore  int32
	Update   int32
	Reserved [32]byte
}

type toolInfo struct {
	Size     uint32
	Flags    uint32
	Window   uintptr
	ID       uintptr
	Rect     rect
	Instance uintptr
	Text     *uint16
	Param    uintptr
	Reserved uintptr
}

type mouseTrack struct {
	Size, Flags uint32
	Window      uintptr
	HoverTime   uint32
}

type minMaxInfo struct {
	Reserved, MaxSize, MaxPosition, MinTrack, MaxTrack point
}

func send(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	result, _, _ := sendMessage.Call(hwnd, uintptr(msg), wparam, lparam)
	return result
}

func sendPtr(hwnd uintptr, msg uint32, wparam uintptr, lparam unsafe.Pointer) uintptr {
	result, _, _ := sendMessage.Call(hwnd, uintptr(msg), wparam, uintptr(lparam))
	return result
}

func wide(value string) *uint16 {
	result, err := windows.UTF16PtrFromString(value)
	if err != nil {
		// A NUL inside app text: show it up to the NUL rather than nothing.
		result, _ = windows.UTF16PtrFromString(value[:indexNUL(value)])
	}
	return result
}

func indexNUL(value string) int {
	for i := 0; i < len(value); i++ {
		if value[i] == 0 {
			return i
		}
	}
	return len(value)
}

func setText(hwnd uintptr, text string) {
	pointer := wide(text)
	setWindowText.Call(hwnd, uintptr(unsafe.Pointer(pointer)))
}

func windowText(hwnd uintptr) string {
	length, _, _ := getWindowTextLength.Call(hwnd)
	buffer := make([]uint16, length+1)
	n, _, _ := getWindowText.Call(hwnd, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	return windows.UTF16ToString(buffer[:n])
}

// move places a control without copying its old pixels to the new
// position, which would leave text from a previous screen behind.
func move(hwnd uintptr, x, y, width, height int) {
	setWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), uintptr(max(0, width)), uintptr(max(0, height)), 0x0004|0x0010|0x0100) // NOZORDER|NOACTIVATE|NOCOPYBITS
}

func visible(hwnd uintptr, show bool) {
	command := uintptr(0) // SW_HIDE
	if show {
		command = 8 // SW_SHOWNA
	}
	showWindow.Call(hwnd, command)
}

func isVisible(hwnd uintptr) bool {
	ok, _, _ := isWindowVisible.Call(hwnd)
	return ok != 0
}

// hasVisibleStyle reports a control's own WS_VISIBLE style, which holds
// while its top-level window is hidden or minimized.
func hasVisibleStyle(hwnd uintptr) bool {
	style, _, _ := getWindowLongPtr.Call(hwnd, gwlStyle)
	return style&wsVisible != 0
}

func boolArg(value bool) uintptr {
	if value {
		return 1
	}
	return 0
}

func clientRect(hwnd uintptr) rect {
	var area rect
	getClientRect.Call(hwnd, uintptr(unsafe.Pointer(&area)))
	return area
}

func screenRect(hwnd uintptr) rect {
	var area rect
	getWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&area)))
	return area
}

func focused() uintptr {
	hwnd, _, _ := getFocus.Call()
	return hwnd
}
