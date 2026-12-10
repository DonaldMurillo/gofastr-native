package desktop

import (
	"bytes"
	"context"
	"testing"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

func TestWindowsPrintSelection(t *testing.T) {
	const count = 4
	for _, example := range []struct {
		name   string
		hr     uintptr
		dialog printDialog
		pages  printPageRange
		status nativeui.EffectStatus
		chosen printPageRange
	}{
		{name: "cancel", dialog: printDialog{dc: 1}, status: nativeui.EffectCancelled},
		{name: "apply", dialog: printDialog{resultAction: printDialogApply, dc: 1}, status: nativeui.EffectCancelled},
		{name: "dialog error", hr: 0x80004005, dialog: printDialog{resultAction: printDialogPrint, dc: 1}, status: nativeui.EffectFailed},
		{name: "missing device context", dialog: printDialog{resultAction: printDialogPrint}, status: nativeui.EffectFailed},
		{name: "all", dialog: printDialog{resultAction: printDialogPrint, dc: 1}, status: nativeui.EffectCompleted, chosen: printPageRange{1, count}},
		{name: "range", dialog: printDialog{resultAction: printDialogPrint, dc: 1, flags: printPageNumbers, rangeCount: 1}, pages: printPageRange{2, 3}, status: nativeui.EffectCompleted, chosen: printPageRange{2, 3}},
		{name: "range outside document", dialog: printDialog{resultAction: printDialogPrint, dc: 1, flags: printPageNumbers, rangeCount: 1}, pages: printPageRange{1, count + 1}, status: nativeui.EffectFailed},
	} {
		t.Run(example.name, func(t *testing.T) {
			job, status := printSelection(example.hr, example.dialog, example.pages, count)
			if status != example.status || (job.dc != 0) != (status == nativeui.EffectCompleted) || job.printPageRange != example.chosen {
				t.Fatalf("dialog gave job %+v and status %s", job, status)
			}
		})
	}
	if _, status := chooseWindowsPrinter(0, count); status != nativeui.EffectUnsupported {
		t.Errorf("chooser without a window reported %s", status)
	}
	// PRINTDLGEXW includes 12 DWORDs and 9 pointers, with native padding.
	wantSize := uintptr(84)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		wantSize = 136
	}
	if got := unsafe.Sizeof(printDialog{}); got != wantSize {
		t.Errorf("PRINTDLGEXW layout is %d bytes, want %d", got, wantSize)
	}
}

func TestWindowsPDFPrinterWithControlledChooser(t *testing.T) {
	if !windowsPrintAvailable() {
		t.Skip("Windows PDF or print API unavailable")
	}
	valid := pdfFixture(500, 250)
	for _, example := range []struct {
		name    string
		data    []byte
		choice  nativeui.EffectStatus
		spool   error
		outcome nativeui.EffectStatus
	}{
		{"wrong signature", []byte("not a PDF"), "", nil, nativeui.EffectFailed},
		{"unparseable PDF", []byte("%PDF-1.4\ninvalid objects\n%%EOF\n"), "", nil, nativeui.EffectFailed},
		{"oversized page", pdfFixture(20000, 300), "", nil, nativeui.EffectFailed},
		{"cancel chooser", valid, nativeui.EffectCancelled, nil, nativeui.EffectCancelled},
		{"unavailable chooser", valid, nativeui.EffectUnsupported, nil, nativeui.EffectUnsupported},
		{"cancel submission", valid, nativeui.EffectCompleted, gdiPrintError(0, windows.ERROR_PRINT_CANCELLED), nativeui.EffectCancelled},
		{"submission failed", valid, nativeui.EffectCompleted, gdiPrintError(0, windows.ERROR_ACCESS_DENIED), nativeui.EffectFailed},
		{"submission confirmed", valid, nativeui.EffectCompleted, gdiPrintError(1, nil), nativeui.EffectCompleted},
	} {
		t.Run(example.name, func(t *testing.T) {
			var queue []func() func()
			w := &screens{run: func(work func() func()) { queue = append(queue, work) }}
			chooseCalls, submitCalls := 0, 0
			printer := w.windowsPDFPrinter(t.Context(), func(count uint32) (submitPDF, nativeui.EffectStatus) {
				chooseCalls++
				if count != 2 || example.choice == "" {
					t.Fatalf("unexpected chooser for %d pages", count)
				}
				if example.choice != nativeui.EffectCompleted {
					return nil, example.choice
				}
				return func(_ context.Context, file *files.Document) error {
					submitCalls++
					if !bytes.Equal(file.Data, valid) {
						t.Error("selected printer received different PDF bytes")
					}
					return example.spool
				}, example.choice
			})
			request := nativeui.PrintRequest{PDF: files.Document{Name: "fixture.pdf", MediaType: "application/pdf", Data: example.data}}
			var status nativeui.EffectStatus
			printer(request, func(outcome nativeui.EffectStatus) {
				if status != "" {
					t.Fatal("print settled twice")
				}
				status = outcome
			})
			if len(queue) != 1 || chooseCalls != 0 || submitCalls != 0 || status != "" {
				t.Fatal("chooser or submission ran before the PDF worker")
			}
			prepared := queue[0]()
			if chooseCalls != 0 || status != "" {
				t.Fatal("preparation worker opened the chooser or settled the task")
			}
			prepared()
			if (chooseCalls == 1) != (example.choice != "") || submitCalls != 0 {
				t.Fatal("selection did not follow PDF validation")
			}
			if example.choice == nativeui.EffectCompleted {
				if len(queue) != 2 || status != "" {
					t.Fatal("chooser confirmation was treated as a submission")
				}
				queue[1]()()
			} else if len(queue) != 1 {
				t.Fatal("a submission ran without the Print choice")
			}
			if status != example.outcome || (submitCalls == 1) != (example.choice == nativeui.EffectCompleted) {
				t.Fatalf("got %s with %d submission calls, want %s", status, submitCalls, example.outcome)
			}
		})
	}
}
