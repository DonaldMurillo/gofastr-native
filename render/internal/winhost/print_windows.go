package winhost

import (
	"context"
	"image"
	"image/draw"
	"math"
	"sync"
	"syscall"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"golang.org/x/sys/windows"
)

const (
	printNoSelection  = 0x00000004 // PD_NOSELECTION
	printReturnDC     = 0x00000100 // PD_RETURNDC
	printDriverCopies = 0x00040000 // PD_USEDEVMODECOPIESANDCOLLATE
	printHideFile     = 0x00100000 // PD_HIDEPRINTTOFILE
	printNoCurrent    = 0x00800000 // PD_NOCURRENTPAGE
	printGeneralPage  = 0xffffffff // START_PAGE_GENERAL
)

var (
	printDlgEx     = windows.NewLazySystemDLL("comdlg32.dll").NewProc("PrintDlgExW")
	printGDI       = windows.NewLazySystemDLL("gdi32.dll")
	printDeleteDC  = printGDI.NewProc("DeleteDC")
	printGetCaps   = printGDI.NewProc("GetDeviceCaps")
	printStartDoc  = printGDI.NewProc("StartDocW")
	printStartPage = printGDI.NewProc("StartPage")
	printStretch   = printGDI.NewProc("StretchDIBits")
	printEndPage   = printGDI.NewProc("EndPage")
	printEndDoc    = printGDI.NewProc("EndDoc")
	printAbortDoc  = printGDI.NewProc("AbortDoc")
)

// PrintAvailable checks the local APIs. Printer selection belongs to
// the dialog and may change after the window starts.
func PrintAvailable() bool {
	for _, proc := range []*windows.LazyProc{printDlgEx, globalFree, printDeleteDC, printGetCaps, printStartDoc, printStartPage, printStretch, printEndPage, printEndDoc, printAbortDoc} {
		if proc.Find() != nil {
			return false
		}
	}
	// The caller's OS thread may already have an STA. Probe WinRT on an MTA.
	ready := make(chan error, 1)
	go func() {
		ready <- withWindowsPDFThread(func() error {
			factory, err := windowsPDFFactory()
			if err != nil {
				return err
			}
			factory.release()
			options, err := windowsPDFRenderOptions()
			if err == nil {
				options.release()
			}
			return err
		})
	}()
	return <-ready == nil
}

// PDFPrinter prepares and submits a PDF on workers. It calls choose and
// answers on the controller thread, after validating the snapshot.
func PDFPrinter(ctx context.Context, run nativeframe.Runner, workers *sync.WaitGroup, choose func(uint32) (SubmitPDF, nativeui.EffectStatus)) func(nativeui.PrintRequest, func(nativeui.EffectStatus)) {
	return pdfPrinter(ctx, run, workers, inspectPrintPDF, choose)
}

// ChoosePDFPrinter opens the Windows print dialog on the owner's thread.
// A returned SubmitPDF must run once, even when the context was cancelled.
func ChoosePDFPrinter(owner uintptr, count uint32) (SubmitPDF, nativeui.EffectStatus) {
	job, status := chooseWindowsPrinter(owner, count)
	if status != nativeui.EffectCompleted {
		return nil, status
	}
	return func(ctx context.Context, file *files.Document) error {
		defer printDeleteDC.Call(job.dc)
		return submitWindowsPDF(ctx, job, file)
	}, status
}

func inspectPrintPDF(ctx context.Context, file *files.Document) (count uint32, err error) {
	err = withWindowsPDF(ctx, file, func(document *pdfCOM, pages uint32) error {
		if !validPrintRange(printPageRange{1, pages}, pages) {
			return errPrintFailed
		}
		for index := range pages {
			if err := ctx.Err(); err != nil {
				return err
			}
			page, err := windowsPDFPage(document, index)
			if err != nil {
				return err
			}
			_, _, err = windowsPDFPageDimensions(page)
			page.release()
			if err != nil {
				return err
			}
		}
		count = pages
		return ctx.Err()
	})
	return count, err
}

func chooseWindowsPrinter(owner uintptr, pageCount uint32) (windowsPrintJob, nativeui.EffectStatus) {
	if owner == 0 {
		return windowsPrintJob{}, nativeui.EffectUnsupported
	}
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err != nil && err != syscall.Errno(windows.S_FALSE) {
		return windowsPrintJob{}, nativeui.EffectUnsupported
	}
	defer windows.CoUninitialize()
	pages := printPageRange{}
	dialog := printDialog{
		owner: owner, flags: printReturnDC | printNoSelection | printNoCurrent | printDriverCopies | printHideFile,
		rangeCapacity: 1, pageRange: &pages, minPage: 1, maxPage: pageCount, copies: 1, startPage: printGeneralPage,
	}
	dialog.size = uint32(unsafe.Sizeof(dialog))
	hr, _, _ := printDlgEx.Call(uintptr(unsafe.Pointer(&dialog)))
	if dialog.devMode != 0 {
		defer globalFree.Call(dialog.devMode)
	}
	if dialog.devNames != 0 {
		defer globalFree.Call(dialog.devNames)
	}
	job, status := printSelection(hr, dialog, pages, pageCount)
	if job.dc == 0 && dialog.dc != 0 {
		printDeleteDC.Call(dialog.dc)
	}
	return job, status
}

func submitWindowsPDF(ctx context.Context, job windowsPrintJob, file *files.Document) error {
	load, cancel := context.WithTimeout(ctx, printPDFTimeout)
	defer cancel()
	return withWindowsPDF(load, file, func(document *pdfCOM, count uint32) error {
		if !validPrintRange(job.printPageRange, count) {
			return errPrintFailed
		}
		if err := load.Err(); err != nil {
			return err
		}
		name, err := windows.UTF16PtrFromString(file.Name)
		if err != nil {
			return err
		}
		// DOCINFOW. The printer selected in the dialog supplies the destination.
		info := struct {
			size                   int32
			name, output, dataType *uint16
			flags                  uint32
		}{name: name}
		info.size = int32(unsafe.Sizeof(info))
		r, _, lastErr := printStartDoc.Call(job.dc, uintptr(unsafe.Pointer(&info)))
		if err := gdiPrintError(r, lastErr); err != nil {
			return err
		}
		finished := false
		defer func() {
			if !finished {
				printAbortDoc.Call(job.dc)
			}
		}()
		for number := job.first; number <= job.last; number++ {
			if err := printWindowsPDFPage(ctx, job.dc, document, number-1); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		r, _, lastErr = printEndDoc.Call(job.dc)
		err = gdiPrintError(r, lastErr)
		finished = err == nil
		return err
	})
}

func printWindowsPDFPage(ctx context.Context, dc uintptr, document *pdfCOM, index uint32) error {
	page, err := windowsPDFPage(document, index)
	if err != nil {
		return err
	}
	defer page.release()
	render, cancel := context.WithTimeout(ctx, printPDFTimeout)
	defer cancel()
	bitmap, err := renderPDFPage(render, page)
	if err != nil {
		return err
	}
	if err := render.Err(); err != nil {
		return err
	}
	r, _, lastErr := printStartPage.Call(dc)
	if err := gdiPrintError(r, lastErr); err != nil {
		return err
	}
	if err := drawPrintBitmap(dc, bitmap); err != nil {
		return err
	}
	r, _, lastErr = printEndPage.Call(dc)
	return gdiPrintError(r, lastErr)
}

func drawPrintBitmap(dc uintptr, bitmap image.Image) error {
	capability := func(index uintptr) int {
		value, _, _ := printGetCaps.Call(dc, index)
		return int(int32(value))
	}
	size := bitmap.Bounds().Size()
	area := image.Pt(capability(8), capability(10)) // HORZRES, VERTRES
	dpi := image.Pt(capability(88), capability(90)) // LOGPIXELSX, LOGPIXELSY
	if area.X <= 0 || area.Y <= 0 || dpi.X <= 0 || dpi.Y <= 0 || size.X <= 0 || size.Y <= 0 {
		return errPrintFailed
	}
	scale := min(float64(area.X)/float64(dpi.X)/float64(size.X), float64(area.Y)/float64(dpi.Y)/float64(size.Y))
	width := min(area.X, max(1, int(math.Round(float64(size.X)*float64(dpi.X)*scale))))
	height := min(area.Y, max(1, int(math.Round(float64(size.Y)*float64(dpi.Y)*scale))))
	// GDI expects top-down 32-bit BGRX for BI_RGB. Composite transparency on white.
	pixels := image.NewRGBA(image.Rectangle{Max: size})
	draw.Draw(pixels, pixels.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(pixels, pixels.Bounds(), bitmap, bitmap.Bounds().Min, draw.Over)
	for offset := 0; offset < len(pixels.Pix); offset += 4 {
		pixels.Pix[offset], pixels.Pix[offset+2] = pixels.Pix[offset+2], pixels.Pix[offset]
	}
	// BITMAPINFOHEADER. A negative height declares top-down scanlines.
	header := struct {
		size                             uint32
		width, height                    int32
		planes, bits                     uint16
		compression, bytes               uint32
		xPixelsPerMeter, yPixelsPerMeter int32
		colorsUsed, colorsImportant      uint32
	}{width: int32(size.X), height: -int32(size.Y), planes: 1, bits: 32}
	header.size = uint32(unsafe.Sizeof(header))
	r, _, err := printStretch.Call(dc, uintptr((area.X-width)/2), uintptr((area.Y-height)/2), uintptr(width), uintptr(height),
		0, 0, uintptr(size.X), uintptr(size.Y), uintptr(unsafe.Pointer(&pixels.Pix[0])), uintptr(unsafe.Pointer(&header)),
		0, 0x00CC0020) // DIB_RGB_COLORS, SRCCOPY
	return gdiPrintError(r, err)
}
