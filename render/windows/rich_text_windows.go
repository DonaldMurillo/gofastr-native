package windows

import (
	"slices"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

var richEdit = windows.NewLazySystemDLL("msftedit.dll")

const (
	richReplaceSelection = 0x00c2 // EM_REPLACESEL
	richFirstVisibleLine = 0x00ce // EM_GETFIRSTVISIBLELINE
	richScrollLines      = 0x00b6 // EM_LINESCROLL
	richGetSelection     = 0x0434 // EM_EXGETSEL
	richSetSelection     = 0x0437 // EM_EXSETSEL
	richSetBackground    = 0x0443 // EM_SETBKGNDCOLOR
	richSetCharFormat    = 0x0444 // EM_SETCHARFORMAT
	richFormatSelection  = 1      // SCF_SELECTION
	richFormatAll        = 4      // SCF_ALL
	richBold             = 1      // CFM_BOLD and CFE_BOLD
	richColor            = 1 << 30
)

type richRange struct{ start, end int32 } // CHARRANGE in UTF-16 code units

type richCharFormat struct { // CHARFORMATW
	size, mask, effects uint32
	height, offset      int32
	color               uint32
	charset, family     byte
	face                [32]uint16
}

func richFormat(mask, effects, color uint32) richCharFormat {
	return richCharFormat{size: uint32(unsafe.Sizeof(richCharFormat{})), mask: mask, effects: effects, color: color}
}

func setRichColor(hwnd uintptr, colors palette) {
	send(hwnd, richSetBackground, 0, uintptr(colors.layer))
	format := richFormat(richColor, 0, colors.text)
	sendPtr(hwnd, richSetCharFormat, richFormatAll, unsafe.Pointer(&format))
}

func (w *window) updateRichText(p *pane, old nativeframe.PaneView) {
	hwnd, rich := p.richText, p.view.RichText
	if hwnd == 0 {
		return
	}
	if rich != nil {
		reset := old.Key != p.view.Key || old.RichText == nil
		if reset || !slices.Equal(old.RichText, rich) {
			w.setRichText(hwnd, rich, true, reset)
		}
		if reset || old.Heading != p.view.Heading {
			w.access.setName(hwnd, p.view.Heading)
		}
	}
	visible(hwnd, rich != nil)
}

// setRichText restores the selection and top line after applying styles.
func (w *window) setRichText(hwnd uintptr, rich nativeui.RichText, replace, reset bool) {
	var sel richRange
	var first int
	if !reset {
		sendPtr(hwnd, richGetSelection, 0, unsafe.Pointer(&sel))
		first = int(send(hwnd, richFirstVisibleLine, 0, 0))
	}
	if replace {
		all := richRange{end: -1}
		sendPtr(hwnd, richSetSelection, 0, unsafe.Pointer(&all))
		// Rich Edit recognizes RTF input by its prefix. Insert a leading
		// space to force literal input, then remove it before styling.
		sendPtr(hwnd, richReplaceSelection, 0, unsafe.Pointer(wide(" "+rich.PlainText())))
		leadingSpace := richRange{end: 1}
		sendPtr(hwnd, richSetSelection, 0, unsafe.Pointer(&leadingSpace))
		sendPtr(hwnd, richReplaceSelection, 0, unsafe.Pointer(wide("")))
	}
	normal := richFormat(richBold|richColor, 0, w.colors.text)
	sendPtr(hwnd, richSetCharFormat, richFormatAll, unsafe.Pointer(&normal))
	bold := richFormat(richBold, richBold, 0)
	var end int32
	for _, span := range rich {
		start := end
		for _, r := range span.Text {
			end++
			if utf16.RuneLen(r) == 2 {
				end++
			}
		}
		if span.Bold {
			run := richRange{start, end}
			sendPtr(hwnd, richSetSelection, 0, unsafe.Pointer(&run))
			sendPtr(hwnd, richSetCharFormat, richFormatSelection, unsafe.Pointer(&bold))
		}
	}
	sel.start, sel.end = min(sel.start, end), min(sel.end, end)
	sendPtr(hwnd, richSetSelection, 0, unsafe.Pointer(&sel))
	current := int(send(hwnd, richFirstVisibleLine, 0, 0))
	if first != current {
		send(hwnd, richScrollLines, 0, uintptr(first-current))
	}
}
