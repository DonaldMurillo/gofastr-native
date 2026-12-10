package winhost

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestPrintSelection(t *testing.T) {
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
}

func TestPrintRangeMustFitTheDocumentAndPageLimit(t *testing.T) {
	for _, test := range []struct {
		rangeToPrint printPageRange
		count        uint32
		valid        bool
	}{
		{printPageRange{2, 3}, 4, true},
		{printPageRange{1, printPageLimit}, printPageLimit, true},
		{printPageRange{0, 1}, 4, false},
		{printPageRange{3, 2}, 4, false},
		{printPageRange{1, 5}, 4, false},
		{printPageRange{1, 4}, printPageLimit + 1, false},
	} {
		if got := validPrintRange(test.rangeToPrint, test.count); got != test.valid {
			t.Errorf("validPrintRange(%+v, %d) = %v, want %v", test.rangeToPrint, test.count, got, test.valid)
		}
	}
}

func TestPDFPrinterValidatesBeforeChoosingAndSubmitsAfterPrint(t *testing.T) {
	for _, test := range []struct {
		name      string
		inspect   error
		selection nativeui.EffectStatus
		submit    error
		want      nativeui.EffectStatus
		steps     []string
	}{
		{"unreadable PDF", errPrintFailed, "", nil, nativeui.EffectFailed, []string{"inspect"}},
		{"PDF runtime unavailable", ErrPDFUnavailable, "", nil, nativeui.EffectUnsupported, []string{"inspect"}},
		{"cancel chooser", nil, nativeui.EffectCancelled, nil, nativeui.EffectCancelled, []string{"inspect", "choose"}},
		{"cancel submission", nil, nativeui.EffectCompleted, gdiPrintError(0, winPrintSpoolCancelled), nativeui.EffectCancelled, []string{"inspect", "choose", "submit"}},
		{"print", nil, nativeui.EffectCompleted, nil, nativeui.EffectCompleted, []string{"inspect", "choose", "submit"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var steps []string
			var workers sync.WaitGroup
			run := func(work func() func()) { work()() }
			file := files.Document{Name: "fixture.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.4")}
			print := pdfPrinter(t.Context(), run, &workers, func(ctx context.Context, doc *files.Document) (uint32, error) {
				steps = append(steps, "inspect")
				if _, bounded := ctx.Deadline(); !bounded || doc.Name != file.Name {
					t.Fatal("PDF inspection did not receive the requested document and a deadline")
				}
				return 2, test.inspect
			}, func(count uint32) (SubmitPDF, nativeui.EffectStatus) {
				steps = append(steps, "choose")
				if count != 2 {
					t.Fatalf("chooser received %d pages", count)
				}
				if test.selection != nativeui.EffectCompleted {
					return nil, test.selection
				}
				return func(_ context.Context, doc *files.Document) error {
					steps = append(steps, "submit")
					if !slices.Equal(doc.Data, file.Data) {
						t.Fatal("printer received different bytes")
					}
					return test.submit
				}, test.selection
			})
			var answers []nativeui.EffectStatus
			print(nativeui.PrintRequest{PDF: file}, func(status nativeui.EffectStatus) { answers = append(answers, status) })
			if !slices.Equal(answers, []nativeui.EffectStatus{test.want}) || !slices.Equal(steps, test.steps) {
				t.Fatalf("answers=%v steps=%v, want %s and %v", answers, steps, test.want, test.steps)
			}
		})
	}
}

func TestWindowsPrintStatusMappings(t *testing.T) {
	for _, err := range []error{winPrintCancelled, winPrintSpoolCancelled} {
		if windowsPrintStatus(gdiPrintError(0, err)) != nativeui.EffectCancelled {
			t.Errorf("Windows cancellation %v was lost", err)
		}
	}
	for _, test := range []struct {
		result uintptr
		err    error
		want   nativeui.EffectStatus
	}{
		{^uintptr(2), nil, nativeui.EffectCancelled},
		{1, errors.New("old error"), nativeui.EffectCompleted},
		{0, errors.New("printer unavailable"), nativeui.EffectFailed},
	} {
		if got := windowsPrintStatus(gdiPrintError(test.result, test.err)); got != test.want {
			t.Errorf("GDI result %d, %v gave %s, want %s", test.result, test.err, got, test.want)
		}
	}
}
