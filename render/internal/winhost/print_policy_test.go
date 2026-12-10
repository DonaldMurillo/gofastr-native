package winhost

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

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
		// The documented limit is exactly 64 pages.
		{printPageRange{1, 64}, 64, true},
		{printPageRange{64, 64}, 64, true},
		{printPageRange{1, 65}, 65, false},
		{printPageRange{1, 1}, 65, false},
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

// printQueue runs a print request one step at a time: work on a worker, then
// its continuation on the controller thread.
type printQueue struct {
	t        *testing.T
	work     []func() func()
	inWorker bool
	inUI     bool
}

func (q *printQueue) run(work func() func()) { q.work = append(q.work, work) }

func (q *printQueue) step() {
	q.t.Helper()
	if len(q.work) != 1 {
		q.t.Fatalf("%d queued print workers, want 1", len(q.work))
	}
	work := q.work[0]
	q.work = q.work[1:]
	q.inWorker = true
	then := work()
	q.inWorker = false
	q.inUI = true
	then()
	q.inUI = false
}

// waitFor starts workers.Wait and reports when it returns.
func waitFor(workers *sync.WaitGroup) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		workers.Wait()
		close(done)
	}()
	return done
}

func assertWaiting(t *testing.T, done <-chan struct{}, stage string) {
	t.Helper()
	select {
	case <-done:
		t.Fatalf("Wait returned before %s finished", stage)
	case <-time.After(50 * time.Millisecond):
	}
}

func assertWaited(t *testing.T, done <-chan struct{}, stage string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("Wait did not return after %s finished", stage)
	}
}

func TestPDFPrinterTracksWorkersAndSubmitsOffTheControllerThread(t *testing.T) {
	var workers sync.WaitGroup
	q := &printQueue{t: t}
	var steps []string
	file := files.Document{Name: "fixture.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.4")}
	print := pdfPrinter(t.Context(), q.run, &workers, func(context.Context, *files.Document) (uint32, error) {
		if !q.inWorker {
			t.Error("inspection ran on the controller thread")
		}
		steps = append(steps, "inspect")
		return 2, nil
	}, func(uint32) (SubmitPDF, nativeui.EffectStatus) {
		if q.inWorker {
			t.Error("chooser ran on a worker")
		}
		steps = append(steps, "choose")
		return func(context.Context, *files.Document) error {
			if !q.inWorker || q.inUI {
				t.Error("submission ran on the controller thread")
			}
			steps = append(steps, "submit")
			return nil
		}, nativeui.EffectCompleted
	})
	var answers []nativeui.EffectStatus
	print(nativeui.PrintRequest{PDF: file}, func(status nativeui.EffectStatus) {
		if q.inWorker {
			t.Error("answered from a worker")
		}
		answers = append(answers, status)
	})

	inspection := waitFor(&workers)
	assertWaiting(t, inspection, "inspection")
	work := q.work[0]
	q.work = nil
	q.inWorker = true
	then := work()
	q.inWorker = false
	assertWaited(t, inspection, "inspection")

	q.inUI = true
	then()
	q.inUI = false
	if !slices.Equal(steps, []string{"inspect", "choose"}) || len(answers) != 0 {
		t.Fatalf("after the chooser: steps=%v answers=%v, want submission left to a worker", steps, answers)
	}
	submission := waitFor(&workers)
	assertWaiting(t, submission, "submission")
	q.step()
	assertWaited(t, submission, "submission")
	if !slices.Equal(steps, []string{"inspect", "choose", "submit"}) || !slices.Equal(answers, []nativeui.EffectStatus{nativeui.EffectCompleted}) {
		t.Fatalf("steps=%v answers=%v", steps, answers)
	}
}

func TestPDFPrinterCancelledDuringInspectionDoesNotChoose(t *testing.T) {
	var workers sync.WaitGroup
	q := &printQueue{t: t}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var steps []string
	print := pdfPrinter(ctx, q.run, &workers, func(context.Context, *files.Document) (uint32, error) {
		steps = append(steps, "inspect")
		// Inspection finished before the owner went away.
		return 2, nil
	}, func(uint32) (SubmitPDF, nativeui.EffectStatus) {
		steps = append(steps, "choose")
		return nil, nativeui.EffectCancelled
	})
	var answers []nativeui.EffectStatus
	print(nativeui.PrintRequest{PDF: files.Document{Name: "fixture.pdf"}}, func(status nativeui.EffectStatus) { answers = append(answers, status) })
	then := q.work[0]()
	q.work = nil
	cancel()
	then()
	if !slices.Equal(steps, []string{"inspect"}) || !slices.Equal(answers, []nativeui.EffectStatus{nativeui.EffectCancelled}) || len(q.work) != 0 {
		t.Fatalf("steps=%v answers=%v queued=%d, want cancellation without the chooser", steps, answers, len(q.work))
	}
}

func TestWindowsPrintStatusTreatsContextCancellationAsCancelled(t *testing.T) {
	for _, err := range []error{context.Canceled, fmt.Errorf("print page: %w", context.Canceled)} {
		if got := windowsPrintStatus(err); got != nativeui.EffectCancelled {
			t.Errorf("windowsPrintStatus(%v) = %s, want cancelled", err, got)
		}
	}
}
