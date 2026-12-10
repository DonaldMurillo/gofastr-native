package winhost

import (
	"context"
	"errors"
	"fmt"
	"image"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"golang.org/x/sys/windows"
)

var (
	pdfCombase              = windows.NewLazySystemDLL("combase.dll")
	pdfRoInitialize         = pdfCombase.NewProc("RoInitialize")
	pdfRoUninitialize       = pdfCombase.NewProc("RoUninitialize")
	pdfCreateString         = pdfCombase.NewProc("WindowsCreateString")
	pdfDeleteString         = pdfCombase.NewProc("WindowsDeleteString")
	pdfGetActivationFactory = pdfCombase.NewProc("RoGetActivationFactory")
	pdfActivateInstance     = pdfCombase.NewProc("RoActivateInstance")
	pdfCreateStream         = windows.NewLazySystemDLL("ole32.dll").NewProc("CreateStreamOnHGlobal")
	pdfWrapStream           = windows.NewLazySystemDLL("shcore.dll").NewProc("CreateRandomAccessStreamOverStream")

	iidPDFDocumentStatics = windows.GUID{Data1: 0x433a0b5f, Data2: 0xc007, Data3: 0x4788, Data4: [8]byte{0x90, 0xf2, 0x08, 0x14, 0x3d, 0x92, 0x25, 0x99}}
	iidPDFRenderOptions   = windows.GUID{Data1: 0x3c98056f, Data2: 0xb7cf, Data3: 0x4c29, Data4: [8]byte{0x9a, 0x04, 0x52, 0xd9, 0x02, 0x67, 0xf4, 0x25}}
	iidRandomAccessStream = windows.GUID{Data1: 0x905a0fe1, Data2: 0xbc53, Data3: 0x11df, Data4: [8]byte{0x8c, 0x49, 0x00, 0x1e, 0x4f, 0xc6, 0x86, 0xda}}
	iidAsyncInfo          = windows.GUID{Data1: 0x00000036, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// PDFAvailable checks the Windows PDF classes from an MTA worker.
func PDFAvailable() bool {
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

// DecodePDF rasterizes one page on a Windows PDF worker.
func DecodePDF(ctx context.Context, file *files.Document, index uint32) (bitmap image.Image, total uint32, err error) {
	err = withWindowsPDF(ctx, file, func(document *pdfCOM, count uint32) error {
		if index >= count {
			return errors.New("PDF page does not exist")
		}
		page, err := windowsPDFPage(document, index)
		if err != nil {
			return err
		}
		defer page.release()
		total = count
		bitmap, err = renderPDFPage(ctx, page)
		return err
	})
	return bitmap, total, err
}

func withWindowsPDF(ctx context.Context, file *files.Document, use func(*pdfCOM, uint32) error) error {
	if err := validatePDFDocument(file); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return withWindowsPDFThread(func() error {
		document, err := loadPDF(ctx, file.Data)
		if err != nil {
			return err
		}
		defer document.release()
		var count uint32
		if err := document.call(7, uintptr(unsafe.Pointer(&count))); err != nil { // IPdfDocument.PageCount
			return err
		}
		return use(document, count)
	})
}

func withWindowsPDFThread(use func() error) error {
	for _, proc := range []*windows.LazyProc{pdfRoInitialize, pdfRoUninitialize, pdfCreateString, pdfDeleteString, pdfGetActivationFactory, pdfActivateInstance, pdfCreateStream, pdfWrapStream} {
		if err := proc.Find(); err != nil {
			return fmt.Errorf("%w: %v", ErrPDFUnavailable, err)
		}
	}
	// WinRT initialization and all interface calls stay on the worker's MTA thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := pdfRoInitialize.Call(1); int32(hr) < 0 { // RO_INIT_MULTITHREADED
		return fmt.Errorf("%w: RoInitialize HRESULT %#08x", ErrPDFUnavailable, uint32(hr))
	}
	defer pdfRoUninitialize.Call()

	return use()
}

func windowsPDFPage(document *pdfCOM, index uint32) (*pdfCOM, error) {
	var page *pdfCOM
	if err := document.call(6, uintptr(index), uintptr(unsafe.Pointer(&page))); err != nil { // IPdfDocument.GetPage
		return nil, err
	}
	return page, nil
}

func windowsPDFFactory() (*pdfCOM, error) {
	name, err := pdfClass("Windows.Data.Pdf.PdfDocument")
	if err != nil {
		return nil, err
	}
	defer pdfDeleteString.Call(name)
	var factory *pdfCOM
	hr, _, _ := pdfGetActivationFactory.Call(name, uintptr(unsafe.Pointer(&iidPDFDocumentStatics)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("%w: PdfDocument activation HRESULT %#08x", ErrPDFUnavailable, uint32(hr))
	}
	return factory, nil
}

func loadPDF(ctx context.Context, data []byte) (*pdfCOM, error) {
	factory, err := windowsPDFFactory()
	if err != nil {
		return nil, err
	}
	defer factory.release()
	stream, input, err := pdfMemoryStream(data)
	if err != nil {
		return nil, err
	}
	defer stream.release()
	defer input.release()

	var operation, document *pdfCOM
	if err := factory.call(8, uintptr(unsafe.Pointer(input)), uintptr(unsafe.Pointer(&operation))); err != nil { // IPdfDocumentStatics.LoadFromStreamAsync
		return nil, err
	}
	defer operation.release()
	if err := operation.await(ctx, uintptr(unsafe.Pointer(&document))); err != nil {
		return nil, err
	}
	return document, nil
}

func windowsPDFPageDimensions(page *pdfCOM) (uint32, uint32, error) {
	var size struct{ width, height float32 }
	if err := page.call(10, uintptr(unsafe.Pointer(&size))); err != nil { // IPdfPage.Size
		return 0, 0, err
	}
	return pdfRasterDimensions(float64(size.width), float64(size.height))
}

func windowsPDFRenderOptions() (*pdfCOM, error) {
	name, err := pdfClass("Windows.Data.Pdf.PdfPageRenderOptions")
	if err != nil {
		return nil, err
	}
	defer pdfDeleteString.Call(name)
	var instance *pdfCOM
	if hr, _, _ := pdfActivateInstance.Call(name, uintptr(unsafe.Pointer(&instance))); int32(hr) < 0 {
		return nil, fmt.Errorf("%w: PdfPageRenderOptions activation HRESULT %#08x", ErrPDFUnavailable, uint32(hr))
	}
	defer instance.release()
	return instance.query(&iidPDFRenderOptions)
}

func renderPDFPage(ctx context.Context, page *pdfCOM) (image.Image, error) {
	width, height, err := windowsPDFPageDimensions(page)
	if err != nil {
		return nil, err
	}
	options, err := windowsPDFRenderOptions()
	if err != nil {
		return nil, err
	}
	defer options.release()
	if err := options.call(9, uintptr(width)); err != nil { // IPdfPageRenderOptions.DestinationWidth
		return nil, err
	}
	if err := options.call(11, uintptr(height)); err != nil { // IPdfPageRenderOptions.DestinationHeight
		return nil, err
	}
	stream, output, err := pdfMemoryStream(nil)
	if err != nil {
		return nil, err
	}
	defer stream.release()
	defer output.release()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var action *pdfCOM
	if err := page.call(7, uintptr(unsafe.Pointer(output)), uintptr(unsafe.Pointer(options)), uintptr(unsafe.Pointer(&action))); err != nil { // IPdfPage.RenderWithOptionsToStreamAsync
		return nil, err
	}
	defer action.release()
	if err := action.await(ctx); err != nil {
		return nil, err
	}
	return readPDFBitmap(stream, output)
}

func readPDFBitmap(stream, output *pdfCOM) (image.Image, error) {
	var size uint64
	if err := output.call(6, uintptr(unsafe.Pointer(&size))); err != nil { // IRandomAccessStream.Size
		return nil, err
	}
	return readPDFRaster(size, func(data []byte) error {
		if err := stream.rewind(); err != nil {
			return err
		}
		var read uint32
		if err := stream.call(3, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), uintptr(unsafe.Pointer(&read))); err != nil { // IStream.Read
			return err
		}
		if uint64(read) != size {
			return errors.New("incomplete PDF bitmap")
		}
		return nil
	})
}

// pdfCOM is the Windows SDK COM/WinRT interface layout. Method numbers below
// are zero-based vtable slots, including the inherited interface methods.
type pdfCOM struct{ vtable *[16]uintptr }

//go:uintptrescapes
func (p *pdfCOM) call(slot int, args ...uintptr) error {
	hr, _, _ := syscall.SyscallN(p.vtable[slot], append([]uintptr{uintptr(unsafe.Pointer(p))}, args...)...)
	if int32(hr) < 0 {
		return fmt.Errorf("PDF COM method %d HRESULT %#08x", slot, uint32(hr))
	}
	return nil
}

func (p *pdfCOM) release() { syscall.SyscallN(p.vtable[2], uintptr(unsafe.Pointer(p))) }

func (p *pdfCOM) query(iid *windows.GUID) (*pdfCOM, error) {
	var result *pdfCOM
	err := p.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&result))) // IUnknown.QueryInterface
	return result, err
}

func (p *pdfCOM) rewind() error {
	if runtime.GOARCH == "386" {
		return p.call(5, 0, 0, 0, 0) // IStream.Seek, two stack words for LARGE_INTEGER
	}
	return p.call(5, 0, 0, 0)
}

//go:uintptrescapes
func (p *pdfCOM) await(ctx context.Context, result ...uintptr) error {
	info, err := p.query(&iidAsyncInfo)
	if err != nil {
		return err
	}
	defer info.release()
	err = waitForPDF(ctx, func() (bool, error) {
		var status int32
		err := info.call(7, uintptr(unsafe.Pointer(&status))) // IAsyncInfo.Status
		return status != 0, err                               // AsyncStatus.Started
	}, func() { _ = info.call(9) }) // IAsyncInfo.Cancel
	if err != nil {
		return err
	}
	defer info.call(10)         // IAsyncInfo.Close
	return p.call(8, result...) // IAsyncOperation<T> or IAsyncAction.GetResults
}

func pdfClass(class string) (uintptr, error) {
	name, err := windows.UTF16FromString(class)
	if err != nil {
		return 0, err
	}
	var handle uintptr
	hr, _, _ := pdfCreateString.Call(uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)-1), uintptr(unsafe.Pointer(&handle)))
	if int32(hr) < 0 {
		return 0, fmt.Errorf("%w: WindowsCreateString HRESULT %#08x", ErrPDFUnavailable, uint32(hr))
	}
	return handle, nil
}

func pdfMemoryStream(data []byte) (*pdfCOM, *pdfCOM, error) {
	var stream, random *pdfCOM
	if hr, _, _ := pdfCreateStream.Call(0, 1, uintptr(unsafe.Pointer(&stream))); int32(hr) < 0 { // free the HGLOBAL on release
		return nil, nil, fmt.Errorf("CreateStreamOnHGlobal HRESULT %#08x", uint32(hr))
	}
	if len(data) != 0 {
		var written uint32
		err := stream.call(4, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), uintptr(unsafe.Pointer(&written))) // IStream.Write
		if err != nil || int(written) != len(data) {
			stream.release()
			return nil, nil, errors.New("could not copy PDF to memory stream")
		}
		if err := stream.rewind(); err != nil {
			stream.release()
			return nil, nil, err
		}
	}
	hr, _, _ := pdfWrapStream.Call(uintptr(unsafe.Pointer(stream)), 0, uintptr(unsafe.Pointer(&iidRandomAccessStream)), uintptr(unsafe.Pointer(&random))) // BSOS_DEFAULT
	if int32(hr) < 0 {
		stream.release()
		return nil, nil, fmt.Errorf("%w: CreateRandomAccessStreamOverStream HRESULT %#08x", ErrPDFUnavailable, uint32(hr))
	}
	return stream, random, nil
}
