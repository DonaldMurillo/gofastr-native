package winhost

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"runtime"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"golang.org/x/sys/windows"
)

var (
	getStringRawBuffer = combase.NewProc("WindowsGetStringRawBuffer")
	iidOCREngine       = windows.GUID{Data1: 0x5bffa85a, Data2: 0x3384, Data3: 0x3540, Data4: [8]byte{0x99, 0x40, 0x69, 0x91, 0x20, 0xd4, 0x28, 0xa8}}
	iidSoftwareBitmap  = windows.GUID{Data1: 0xdf0385db, Data2: 0x672f, Data3: 0x4a9d, Data4: [8]byte{0x80, 0x6e, 0xc2, 0x44, 0x2f, 0x34, 0x3e, 0x86}}
	iidBufferFactory   = windows.GUID{Data1: 0x71af914d, Data2: 0xc10f, Data3: 0x484b, Data4: [8]byte{0xbc, 0x50, 0x14, 0xbc, 0x62, 0x3b, 0x3a, 0x27}}
	iidBufferBytes     = windows.GUID{Data1: 0x905a0fef, Data2: 0xbc53, Data3: 0x11df, Data4: [8]byte{0x8c, 0x49, 0x00, 0x1e, 0x4f, 0xc6, 0x86, 0xda}}
	iidOCRAsyncInfo    = windows.GUID{Data1: 0x00000036, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// OCRAvailable checks WinRT activation and the installed profile languages.
func OCRAvailable() bool { return withWindowsOCR(nil) == nil }

// RecognizeText decodes one image and runs the local Windows OCR engine.
func RecognizeText(ctx context.Context, request ocr.Request) (ocr.Result, error) {
	if err := ctx.Err(); err != nil {
		return ocr.Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var result ocr.Result
	err := withWindowsOCR(func(engine, bitmaps, buffers *ocrCOM, maxEdge uint32) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		decoded, err := request.Decode()
		if err != nil {
			return err
		}
		size := decoded.Bounds().Size()
		if uint32(max(size.X, size.Y)) > maxEdge {
			return fmt.Errorf("ocr: image exceeds the Windows recognizer's size limit")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		bitmap, err := ocrBitmap(bitmaps, buffers, decoded)
		if err != nil {
			return err
		}
		defer bitmap.release()
		if err := ctx.Err(); err != nil {
			return err
		}
		var op *ocrCOM
		if err := engine.call(6, uintptr(unsafe.Pointer(bitmap)), uintptr(unsafe.Pointer(&op))); err != nil { // IOcrEngine.RecognizeAsync
			return err
		}
		defer op.release()
		result, err = readOCRResult(ctx, op)
		return err
	})
	return result, err
}

func withWindowsOCR(run func(engine, bitmaps, buffers *ocrCOM, maxEdge uint32) error) error {
	for _, proc := range []*windows.LazyProc{roInitialize, roUninitialize, roGetFactory, windowsCreateString, windowsDeleteString, getStringRawBuffer} {
		if proc.Find() != nil {
			return ocr.ErrUnavailable
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := roInitialize.Call(1) // RO_INIT_MULTITHREADED
	if int32(hr) >= 0 {
		defer roUninitialize.Call()
	} else if run != nil || uint32(hr) != 0x80010106 { // RPC_E_CHANGED_MODE: discovery can use an existing apartment.
		return ocr.ErrUnavailable
	}
	statics := ocrFactory("Windows.Media.Ocr.OcrEngine", &iidOCREngine)
	if statics == nil {
		return ocr.ErrUnavailable
	}
	defer statics.release()
	var engine *ocrCOM
	if err := statics.call(10, uintptr(unsafe.Pointer(&engine))); err != nil || engine == nil { // TryCreateFromUserProfileLanguages
		return ocr.ErrUnavailable
	}
	defer engine.release()
	var maxEdge uint32
	if err := statics.call(6, uintptr(unsafe.Pointer(&maxEdge))); err != nil || maxEdge == 0 { // MaxImageDimension
		return ocr.ErrUnavailable
	}
	bitmaps := ocrFactory("Windows.Graphics.Imaging.SoftwareBitmap", &iidSoftwareBitmap)
	if bitmaps == nil {
		return ocr.ErrUnavailable
	}
	defer bitmaps.release()
	buffers := ocrFactory("Windows.Storage.Streams.Buffer", &iidBufferFactory)
	if buffers == nil {
		return ocr.ErrUnavailable
	}
	defer buffers.release()
	if run == nil {
		return nil
	}
	return run(engine, bitmaps, buffers, maxEdge)
}

func ocrBitmap(bitmaps, buffers *ocrCOM, decoded image.Image) (*ocrCOM, error) {
	size := decoded.Bounds().Size()
	length := size.X * size.Y
	var buffer *ocrCOM
	if err := buffers.call(6, uintptr(length), uintptr(unsafe.Pointer(&buffer))); err != nil { // IBufferFactory.Create
		return nil, err
	}
	defer buffer.release()
	access, err := buffer.query(&iidBufferBytes)
	if err != nil {
		return nil, err
	}
	defer access.release()
	var data *byte
	if err := access.call(3, uintptr(unsafe.Pointer(&data))); err != nil { // IBufferByteAccess.Buffer
		return nil, err
	}
	gray := &image.Gray{Pix: unsafe.Slice(data, length), Stride: size.X, Rect: image.Rectangle{Max: size}}
	draw.Draw(gray, gray.Rect, image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(gray, gray.Rect, decoded, decoded.Bounds().Min, draw.Over)
	if err := buffer.call(8, uintptr(length)); err != nil { // IBuffer.put_Length
		return nil, err
	}
	var bitmap *ocrCOM
	const gray8, ignoreAlpha = 62, 2
	err = bitmaps.call(10, uintptr(unsafe.Pointer(buffer)), gray8, uintptr(size.X), uintptr(size.Y), ignoreAlpha, uintptr(unsafe.Pointer(&bitmap))) // CreateCopyWithAlphaFromBuffer
	return bitmap, err
}

func readOCRResult(ctx context.Context, op *ocrCOM) (ocr.Result, error) {
	info, err := op.query(&iidOCRAsyncInfo)
	if err != nil {
		return ocr.Result{}, err
	}
	defer info.release()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var status int32
		if err := info.call(7, uintptr(unsafe.Pointer(&status))); err != nil { // IAsyncInfo.Status
			return ocr.Result{}, err
		}
		if status != 0 { // AsyncStatus.Started
			break
		}
		select {
		case <-ctx.Done():
			_ = info.call(9) // IAsyncInfo.Cancel
			return ocr.Result{}, ctx.Err()
		case <-ticker.C:
		}
	}
	defer info.call(10) // IAsyncInfo.Close
	if err := ctx.Err(); err != nil {
		return ocr.Result{}, err
	}
	var result *ocrCOM
	if err := op.call(8, uintptr(unsafe.Pointer(&result))); err != nil { // IAsyncOperation.GetResults
		return ocr.Result{}, err
	}
	defer result.release()
	var text uintptr
	if err := result.call(8, uintptr(unsafe.Pointer(&text))); err != nil { // IOcrResult.Text
		return ocr.Result{}, err
	}
	defer windowsDeleteString.Call(text)
	var length uint32
	raw, _, _ := getStringRawBuffer.Call(text, uintptr(unsafe.Pointer(&length)))
	if length > ocr.MaxTextBytes {
		return ocr.Result{}, fmt.Errorf("ocr: Windows returned too much text")
	}
	// Windows owns this UTF-16 buffer until WindowsDeleteString.
	units := unsafe.Slice(*(**uint16)(unsafe.Pointer(&raw)), int(length))
	outcome := ocr.Result{Text: string(utf16.Decode(units))}
	if err := outcome.Validate(); err != nil {
		return ocr.Result{}, err
	}
	return outcome, nil
}

// ocrCOM calls the IUnknown, IInspectable, and WinRT interface slots from the SDK.
type ocrCOM struct{ vtable *[11]uintptr }

//go:uintptrescapes
func (p *ocrCOM) call(slot int, args ...uintptr) error {
	hr, _, _ := syscall.SyscallN(p.vtable[slot], append([]uintptr{uintptr(unsafe.Pointer(p))}, args...)...)
	if int32(hr) < 0 {
		return fmt.Errorf("ocr: WinRT HRESULT %#08x", uint32(hr))
	}
	return nil
}

func (p *ocrCOM) release() { syscall.SyscallN(p.vtable[2], uintptr(unsafe.Pointer(p))) }

func (p *ocrCOM) query(iid *windows.GUID) (*ocrCOM, error) {
	var result *ocrCOM
	err := p.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&result)))
	return result, err
}

func ocrFactory(class string, iid *windows.GUID) *ocrCOM {
	name := newHString(class)
	if name == 0 {
		return nil
	}
	defer windowsDeleteString.Call(name)
	var factory *ocrCOM
	hr, _, _ := roGetFactory.Call(name, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 {
		return nil
	}
	return factory
}
