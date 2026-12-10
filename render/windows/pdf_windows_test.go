package windows

import (
	"context"
	"errors"
	"image"
	"image/color"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
)

const pdfControl = "screen/preview/pdf"

func TestWindowPDFPagesKeepDraftFocusAndSelection(t *testing.T) {
	if !winhost.PDFAvailable() {
		t.Skip("Windows PDF runtime is unavailable")
	}
	usePrivateTestDesktop(t)
	w, fixture := openMediaFixtureWithPDF(t, false, winhost.DecodePDF)
	editor, card := pdfFixtureEditor(t, w)
	body := control(t, editor, "body")
	const unsaved = "Draft with an open PDF"
	setText(body, unsaved)
	send(body, 0x00b1, 3, 9) // EM_SETSEL
	before, _ := w.controller.State(editor.view.Level)
	sheet := openPDFSheet(t, w, card)
	p := sheet.panes[0]
	press := func(suffix string) {
		t.Helper()
		button := mediaItemNamed(t, p, pdfControl+suffix)
		setFocus.Call(button.hwnd)
		mediaKeyDown(t, sheet, button.hwnd, 0x0d, 0) // Enter
		waitFor(t, w, func() bool { return !w.pdf.working })
	}
	checkPage := func(label string, ink color.RGBA, previous, next bool) {
		t.Helper()
		item := mediaItemNamed(t, p, pdfControl+"/page")
		if item.spec.title != label {
			t.Fatalf("displayed %q, want %q", item.spec.title, label)
		}
		assertMediaPixelColor(t, sheet, p, item, ink)
		prevButton := mediaItemNamed(t, p, pdfControl+"/previous")
		nextButton := mediaItemNamed(t, p, pdfControl+"/next")
		if isWindowEnabled(prevButton.hwnd) != previous || isWindowEnabled(nextButton.hwnd) != next {
			t.Fatalf("wrong page button state for %s", label)
		}
	}
	red, blue := color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}
	press("/open")
	checkPage("Page 1 of 2", red, false, true)
	if next := mediaItemNamed(t, p, pdfControl+"/next"); focused() != next.hwnd {
		t.Fatal("the first page did not move focus to Next page")
	}
	press("/next")
	checkPage("Page 2 of 2", blue, true, false)
	if prev := mediaItemNamed(t, p, pdfControl+"/previous"); focused() != prev.hwnd {
		t.Fatal("the last page did not move focus to Previous page")
	}
	press("/previous")
	checkPage("Page 1 of 2", red, false, true)
	page := mediaItemNamed(t, p, pdfControl+"/page")
	mediaKeyDown(t, sheet, focused(), 0x1b, 0) // Escape
	pump(t, w)
	after, _ := w.controller.State(editor.view.Level)
	draft, stored, err := fixture.drafts.Load(t.Context(), "note")
	var first, last uint32
	sendPtr(body, 0x00b0, uintptr(unsafe.Pointer(&first)), unsafe.Pointer(&last)) // EM_GETSEL
	if w.sheet != nil || w.pdf.current != nil || page.bitmap != 0 || !isWindowEnabled(w.hwnd) || focused() != card.hwnd ||
		after.Instance != before.Instance || !after.Dirty || after.Values["body"] != unsaved ||
		control(t, editor, "body") != body || windowText(body) != unsaved || first != 3 || last != 9 ||
		err != nil || !stored || draft.Current["body"] != unsaved {
		t.Fatalf("closing PDF lost the editor, draft, card focus or selection: %+v, selection %d:%d, stored %v, %v", after, first, last, stored, err)
	}
}

func TestWindowPDFCancelsWhenSheetOrWindowCloses(t *testing.T) {
	usePrivateTestDesktop(t)
	started := make(chan context.Context, 1)
	resume := make(chan struct{}, 1)
	t.Cleanup(func() { close(resume) })
	w, _ := openMediaFixtureWithPDF(t, false, func(ctx context.Context, _ *files.Document, _ uint32) (image.Image, uint32, error) {
		started <- ctx
		<-resume
		return image.NewRGBA(image.Rect(0, 0, 50, 50)), 1, nil
	})
	_, card := pdfFixtureEditor(t, w)
	start := func(sheet *window) context.Context {
		t.Helper()
		button := mediaItemNamed(t, sheet.panes[0], pdfControl+"/open")
		send(button.hwnd, bmClick, 0, 0)
		select {
		case ctx := <-started:
			return ctx
		case <-time.After(5 * time.Second):
			t.Fatal("PDF worker did not start")
			return nil
		}
	}
	sheet := openPDFSheet(t, w, card)
	ctx := start(sheet)
	send(sheet.hwnd, wmClose, 0, 0)
	pump(t, w)
	if !errors.Is(ctx.Err(), context.Canceled) || w.sheet != nil || w.pdf.current != nil || !w.pdf.working {
		t.Fatal("closing the sheet did not cancel and release its page")
	}
	sheet = openPDFSheet(t, w, card)
	button := mediaItemNamed(t, sheet.panes[0], pdfControl+"/open")
	if isWindowEnabled(button.hwnd) {
		t.Fatal("the reopened sheet admitted work before the first decode returned")
	}
	resume <- struct{}{}
	waitFor(t, w, func() bool { return !w.pdf.working })
	if w.sheet != sheet || w.pdf.current != nil || !isWindowEnabled(button.hwnd) {
		t.Fatal("the late page reached the new sheet or kept its button disabled")
	}
	ctx = start(sheet)
	w.close()
	if !errors.Is(ctx.Err(), context.Canceled) || w.pdf.current != nil || w.sheet != nil {
		t.Fatal("destroying the owner did not cancel the page")
	}
}

func pdfFixtureEditor(t *testing.T, w *window) (*pane, *mediaControl) {
	t.Helper()
	w.controller.OpenRow(0, 0)
	pump(t, w)
	editor := w.panes[len(w.frame.Panes)-1]
	return editor, mediaItemNamed(t, editor, "component/files/file/map")
}

func openPDFSheet(t *testing.T, w *window, card *mediaControl) *window {
	t.Helper()
	send(card.hwnd, bmClick, 0, 0)
	pump(t, w)
	sheet := w.sheet
	if sheet == nil || sheet.owner != w || isWindowEnabled(w.hwnd) {
		t.Fatal("the PDF card did not open an owned modal sheet")
	}
	return sheet
}
