package windows

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesnative"
	"github.com/DonaldMurillo/gofastr-native/internal/fixtures"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestWindowNotesPDFPrint(t *testing.T) {
	for _, supported := range []bool{false, true} {
		name := "no provider"
		if supported {
			name = "controlled provider"
		}
		t.Run(name, func(t *testing.T) {
			testNotesPrint(t, supported)
		})
	}
}

func testNotesPrint(t *testing.T, supported bool) {
	usePrivateTestDesktop(t)
	const filename = "two-pages.pdf"
	data := fixtures.TwoPagePDF(500, 250)
	path := filepath.Join(t.TempDir(), filename)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	app := App{ID: "dev.example.notes", Name: "Notes", Root: notesnative.Root, Stop: notesnative.Stop, Command: notesnative.Command,
		Start: func(dir string) error {
			if err := notesnative.Start(dir); err != nil {
				return err
			}
			_, err := notesnative.Save("", "Print fixture", "Saved body")
			return err
		},
	}
	w := newStreamWindow(t, app)
	if installed := w.services.PrintPDF != nil; installed != winhost.PrintAvailable() {
		t.Fatalf("print provider installed = %t, want the Windows API probe result", installed)
	}
	if supported && w.services.PrintPDF == nil {
		t.Skip("Windows PDF or print API unavailable")
	}
	var owner *window
	var focus uintptr
	var outcome nativeui.EffectStatus
	var submits atomic.Int32
	choices := 0
	w.services.PrintPDF = nil
	if supported {
		w.services.PrintPDF = w.pdfPrinter(t.Context(), func(hwnd uintptr, pages uint32) (winhost.SubmitPDF, nativeui.EffectStatus) {
			choices++
			if owner == nil || hwnd != owner.hwnd || pages != 2 || focused() != focus {
				t.Fatalf("print chooser got owner %#x, %d pages and focus %#x", hwnd, pages, focused())
			}
			// Simulate the dialog returning focus to its owner window.
			setFocus.Call(hwnd)
			if outcome == nativeui.EffectCancelled {
				return nil, outcome
			}
			return func(_ context.Context, file *files.Document) error {
				submits.Add(1)
				if file.Name != filename || !bytes.Equal(file.Data, data) {
					t.Error("print submission received a different PDF")
					return errors.New("unexpected print document")
				}
				if outcome == nativeui.EffectFailed {
					return errors.New("controlled submission failure")
				}
				return nil
			}, nativeui.EffectCompleted
		})
	}
	w.chooseFile = func(_ uintptr, request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		if request.Pick == nil || request.Pick.MaxBytes != files.MaxBytes {
			t.Fatalf("unexpected attachment picker request: %+v", request)
		}
		return path, nativeui.EffectCompleted
	}
	dir := t.TempDir()
	w.bindController(dir)
	w.update()
	w.controller.Start(dir)
	pump(t, w)
	w.controller.OpenRow(0, 0)
	pump(t, w)
	w.controller.Action(1, "attach")
	pump(t, w)
	detail := w.panes[len(w.frame.Panes)-1]
	if detail.view.Heading != "Attachment" || detail.media == nil {
		t.Fatal("Notes did not open the PDF attachment detail")
	}
	offered := slices.ContainsFunc(detail.view.More, func(a nativeframe.ActionView) bool { return a.ID == "print" && a.Label == "Print PDF" })
	if offered != supported || choices != 0 || submits.Load() != 0 {
		t.Fatalf("Print PDF offered = %t, want %t, with zero chooser or submission calls on open", offered, supported)
	}
	if !supported {
		return
	}
	owner, focus, outcome = w, detail.more.hwnd, nativeui.EffectCancelled
	setFocus.Call(focus)
	request := func() { w.acting().Action(detail.view.Level, "print") }
	request()
	pump(t, w)
	if choices != 1 || submits.Load() != 0 || windowText(w.status) != "Printing cancelled." || focused() != focus {
		t.Fatal("window-owned cancellation did not settle without submission or preserve focus")
	}
	w.controller.Back()
	pump(t, w)
	editor := w.panes[len(w.frame.Panes)-1]
	body := control(t, editor, "body")
	const draft = "Unsaved note body"
	setText(body, draft)
	send(body, 0x00b1, 2, 6) // EM_SETSEL
	card := mediaItemNamed(t, editor, editor.view.Media[0].Files[0].Key)
	click(w, w.hwnd, card.button)
	pump(t, w)
	if w.sheet == nil || choices != 1 || submits.Load() != 0 {
		t.Fatal("opening the PDF sheet must leave the chooser and submission idle")
	}
	sheet := w.sheet
	index := slices.IndexFunc(sheet.sheetButtons, func(b *button) bool { return b.action == "print" })
	if index < 0 {
		t.Fatal("Print PDF is missing from the sheet")
	}
	button := sheet.sheetButtons[index]
	owner, focus = sheet, button.hwnd
	setFocus.Call(focus)
	before, _ := w.controller.State(editor.view.Level)
	wantSubmits := int32(0)
	for i, trial := range []struct {
		status  nativeui.EffectStatus
		message string
	}{
		{nativeui.EffectCancelled, "Printing cancelled."},
		{nativeui.EffectFailed, "Could not confirm print submission."},
		{nativeui.EffectCompleted, "Print job submitted."},
	} {
		outcome = trial.status
		if outcome != nativeui.EffectCancelled {
			wantSubmits++
		}
		click(sheet, sheet.hwnd, button)
		click(sheet, sheet.hwnd, button) // A second click while busy must not dispatch.
		pump(t, w)
		state, _ := w.controller.State(editor.view.Level)
		if choices != i+2 || submits.Load() != wantSubmits || w.sheet != sheet || isWindowEnabled(w.hwnd) ||
			focused() != focus || !isVisible(sheet.status) || windowText(sheet.status) != trial.message ||
			state.Instance != before.Instance || !state.Dirty || state.Values["body"] != draft {
			t.Fatalf("print outcome %s lost its modal owner, focus, status or draft", trial.status)
		}
	}
	w.controller.CloseSheet()
	pump(t, w)
	var start, end uint32
	send(body, 0x00b0, uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&end))) // EM_GETSEL
	if w.sheet != nil || focused() != card.hwnd || control(t, editor, "body") != body || windowText(body) != draft || start != 2 || end != 6 {
		t.Fatal("closing the printed attachment lost the editor, selection or originating card focus")
	}
}
