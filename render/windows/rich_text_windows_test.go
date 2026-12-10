package windows

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestWindowRichTextFormatsWrapsAndUpdates(t *testing.T) {
	app := App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: func() string { return "/gallery/rich-text" }, Command: gallerynative.Command}
	w := openTestWindow(t, app)
	t.Cleanup(func() { _ = w.controller.Shutdown() })
	showWindow.Call(w.hwnd, 4) // SW_SHOWNOACTIVATE
	p := w.panes[0]
	hwnd := p.richText
	if hwnd == 0 || !shown(hwnd) || shown(p.text) || p.view.RichText == nil || p.view.Route != "/gallery/rich-text" {
		t.Fatalf("rich text pane did not open: %+v", p.view)
	}
	normalized := func(text string) string {
		return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	}
	read := func(want string) {
		t.Helper()
		if got := normalized(windowText(hwnd)); got != want {
			t.Fatalf("native text = %q, want %q", got, want)
		}
	}
	read(p.view.RichText.PlainText())
	setFocus.Call(hwnd)
	if focused() != hwnd {
		t.Fatal("could not focus the rich text control")
	}
	selection := richRange{start: 1, end: 3}
	sendPtr(hwnd, richSetSelection, 0, unsafe.Pointer(&selection))
	send(hwnd, 0x0102, 'x', 1) // WM_CHAR
	read(p.view.RichText.PlainText())
	w.controller.Action(0, "update")
	pump(t, w)
	var after richRange
	sendPtr(hwnd, richGetSelection, 0, unsafe.Pointer(&after))
	if focused() != hwnd || after != selection || !strings.Contains(p.view.RichText.PlainText(), "Noon to 6 p.m.") {
		t.Fatalf("refresh lost focus or selection, or omitted the update: %#x %+v %+v", focused(), after, p.view)
	}
	read(p.view.RichText.PlainText())

	// A literal RTF prefix, a supplementary character and a line break
	// precede the bold run. Rich Edit indexes the run in UTF-16.
	const prefix = "{\\rtf1\\ansi literal} 🌳\n"
	rich := nativeui.RichText{{Text: prefix}, {Text: "Bold", Bold: true}, {Text: strings.Repeat(" long word", 12)}}
	frame := w.frame
	frame.Panes = slices.Clone(frame.Panes)
	frame.Panes[0].RichText = rich
	w.show(frame)
	read(rich.PlainText())
	checkStyle := func(start, end int32, bold bool) {
		t.Helper()
		selection := richRange{start, end}
		sendPtr(hwnd, richSetSelection, 0, unsafe.Pointer(&selection))
		format := richFormat(0, 0, 0)
		const getCharFormat = 0x043a // EM_GETCHARFORMAT
		sendPtr(hwnd, getCharFormat, richFormatSelection, unsafe.Pointer(&format))
		if format.mask&richBold == 0 || (format.effects&richBold != 0) != bold {
			t.Fatalf("range %d:%d, format %#x/%#x, want bold %v", start, end, format.mask, format.effects, bold)
		}
	}
	at := int32(len([]rune(prefix)) + 1) // the tree takes two UTF-16 units
	checkStyle(0, at-1, false)
	checkStyle(at, at+4, true)
	checkStyle(at+4, at+9, false)

	const getLineCount = 0x00ba // EM_GETLINECOUNT
	move(hwnd, 0, 0, 700, 230)
	wide := send(hwnd, getLineCount, 0, 0)
	move(hwnd, 0, 0, 130, 230)
	if narrow := send(hwnd, getLineCount, 0, 0); narrow <= wide || wide < 2 {
		t.Fatalf("visual lines at narrow and wide widths: %d and %d", narrow, wide)
	}
	attachments := nativeframe.MediaView{Key: "files"}
	for i := range 16 {
		name := fmt.Sprintf("Attachment %d", i+1)
		attachments.Files = append(attachments.Files, nativeframe.MediaFileView{Key: name, Name: name})
	}
	frame.Panes[0].Media = []nativeframe.MediaView{attachments}
	w.show(frame)
	w.layout()
	if p.media == nil || p.media.height >= p.media.total || clientRect(hwnd).height() < w.px(32) {
		t.Fatal("tall attachments must leave room for the rich-text control")
	}
	checkControlUIA(t, w, hwnd, func(element *uiaObject) error {
		const (
			textPattern   = 10014 // UIA_TextPatternId
			documentRange = 7     // IUIAutomationTextPattern::get_DocumentRange
			getText       = 12    // IUIAutomationTextRange::GetText
		)
		pattern, err := element.pattern(textPattern)
		if err != nil {
			return err
		}
		defer pattern.call(uiaRelease)
		var doc *uiaObject
		if err := pattern.call(documentRange, uintptr(unsafe.Pointer(&doc))); err != nil {
			return err
		}
		if doc == nil {
			return fmt.Errorf("UI Automation returned no rich text document range")
		}
		defer doc.call(uiaRelease)
		var value *uint16
		if err := doc.call(getText, uintptr(^uint32(0)), uintptr(unsafe.Pointer(&value))); err != nil {
			return err
		}
		defer freeBSTR.Call(uintptr(unsafe.Pointer(value)))
		if got := normalized(windows.UTF16PtrToString(value)); strings.TrimSuffix(got, "\n") != rich.PlainText() {
			return fmt.Errorf("UI Automation read %q, want %q", got, rich.PlainText())
		}
		return nil
	})
}
