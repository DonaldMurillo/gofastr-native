package winhost

import (
	"context"
	"errors"
	"sync"
	"syscall"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// PrintPageLimit is the maximum PDF page count accepted by desktop print hosts.
const PrintPageLimit = 64

const (
	printPageLimit         = PrintPageLimit
	printPDFTimeout        = 10 * time.Second
	printPageNumbers       = 0x00000002          // PD_PAGENUMS
	printDialogCancel      = 0                   // PD_RESULT_CANCEL
	printDialogPrint       = 1                   // PD_RESULT_PRINT
	printDialogApply       = 2                   // PD_RESULT_APPLY
	winPrintCancelled      = syscall.Errno(1223) // ERROR_CANCELLED
	winPrintSpoolCancelled = syscall.Errno(63)   // ERROR_PRINT_CANCELLED
)

var (
	errPrintCancelled = errors.New("print cancelled")
	errPrintFailed    = errors.New("print submission failed")
)

func validPrintRange(pages printPageRange, count uint32) bool {
	return pages.first > 0 && pages.last >= pages.first && pages.last <= count && count <= printPageLimit
}

type printPageRange struct{ first, last uint32 }

// Win32 PRINTDLGEXW. Pages in the dialog are numbered starting at 1.
type printDialog struct {
	size                          uint32
	owner, devMode, devNames, dc  uintptr
	flags, flags2, exclusionFlags uint32
	rangeCount, rangeCapacity     uint32
	pageRange                     *printPageRange
	minPage, maxPage, copies      uint32
	instance, template, callback  uintptr
	propertyPageCount             uint32
	propertyPages                 uintptr
	startPage, resultAction       uint32
}

type windowsPrintJob struct {
	dc uintptr
	printPageRange
}

func printSelection(hr uintptr, dialog printDialog, pages printPageRange, count uint32) (windowsPrintJob, nativeui.EffectStatus) {
	if hr != 0 {
		return windowsPrintJob{}, nativeui.EffectFailed
	}
	switch dialog.resultAction {
	case printDialogCancel, printDialogApply:
		return windowsPrintJob{}, nativeui.EffectCancelled
	case printDialogPrint:
		if dialog.flags&printPageNumbers == 0 {
			pages = printPageRange{1, count}
		} else if dialog.rangeCount != 1 {
			return windowsPrintJob{}, nativeui.EffectFailed
		}
		if dialog.dc != 0 && validPrintRange(pages, count) {
			return windowsPrintJob{dc: dialog.dc, printPageRange: pages}, nativeui.EffectCompleted
		}
	}
	return windowsPrintJob{}, nativeui.EffectFailed
}

// SubmitPDF submits to the selected printer and releases its device context.
type SubmitPDF func(context.Context, *files.Document) error

func pdfPrinter(ctx context.Context, run nativeframe.Runner, workers *sync.WaitGroup, inspect func(context.Context, *files.Document) (uint32, error), choose func(uint32) (SubmitPDF, nativeui.EffectStatus)) func(nativeui.PrintRequest, func(nativeui.EffectStatus)) {
	return func(request nativeui.PrintRequest, answer func(nativeui.EffectStatus)) {
		workers.Add(1)
		run(func() func() {
			defer workers.Done()
			prep, cancel := context.WithTimeout(ctx, printPDFTimeout)
			defer cancel()
			count, err := inspect(prep, &request.PDF)
			return func() {
				if err == nil {
					err = ctx.Err()
				}
				if err != nil {
					answer(windowsPrintStatus(err))
					return
				}
				submit, status := choose(count)
				if submit == nil {
					answer(status)
					return
				}
				workers.Add(1)
				run(func() func() {
					defer workers.Done()
					status := windowsPrintStatus(submit(ctx, &request.PDF))
					return func() { answer(status) }
				})
			}
		})
	}
}

func gdiPrintError(result uintptr, err error) error {
	if int32(result) > 0 {
		return nil
	}
	if int32(result) == -3 || err == winPrintCancelled || err == winPrintSpoolCancelled { // SP_USERABORT
		return errPrintCancelled
	}
	return errPrintFailed
}

func windowsPrintStatus(err error) nativeui.EffectStatus {
	switch {
	case err == nil:
		return nativeui.EffectCompleted
	case errors.Is(err, ErrPDFUnavailable):
		return nativeui.EffectUnsupported
	case errors.Is(err, context.Canceled), errors.Is(err, errPrintCancelled):
		return nativeui.EffectCancelled
	default:
		return nativeui.EffectFailed
	}
}
