package desktop

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	darwinPasteboardTextType = "public.utf8-plain-text"
	// kPasteboardFlavorSystemTranslated marks representations supplied by macOS.
	pasteboardSystemTranslated = 1 << 8
	// kPasteboardFlavorPromised marks data the clipboard owner still has to supply.
	pasteboardPromised = 1 << 9
)

var (
	selDataLength         = objc.RegisterName("length")
	selDataBytes          = objc.RegisterName("bytes")
	selDataWithBytes      = objc.RegisterName("dataWithBytes:length:")
	selNewAutoreleasePool = objc.RegisterName("new")
	selDrainPool          = objc.RegisterName("drain")
	selPasteboardWithName = objc.RegisterName("pasteboardWithName:")
	selPasteboardChange   = objc.RegisterName("changeCount")
	selPasteboardClear    = objc.RegisterName("clearContents")

	// The system Pasteboard Manager API is not thread safe.
	darwinPasteboardMu sync.Mutex
)

type darwinPasteboardAPI struct {
	open        func(name objc.ID, board *uintptr) int32
	release     func(uintptr)
	synchronize func(board uintptr) uint32
	count       func(board uintptr, count *int) int32
	item        func(board uintptr, index int, item *uintptr) int32
	flags       func(board, item uintptr, kind objc.ID, flags *uint32) int32
	copyData    func(board, item uintptr, kind objc.ID, data *objc.ID) int32
	clear       func(board uintptr) int32
	putData     func(board, item uintptr, kind, data objc.ID, flags uint32) int32
}

var loadDarwinPasteboardAPI = sync.OnceValues(func() (darwinPasteboardAPI, error) {
	var api darwinPasteboardAPI
	lib, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_LOCAL|purego.RTLD_NOW)
	if err != nil {
		return api, err
	}
	purego.RegisterLibFunc(&api.open, lib, "PasteboardCreate")
	purego.RegisterLibFunc(&api.release, lib, "CFRelease")
	purego.RegisterLibFunc(&api.synchronize, lib, "PasteboardSynchronize")
	purego.RegisterLibFunc(&api.count, lib, "PasteboardGetItemCount")
	purego.RegisterLibFunc(&api.item, lib, "PasteboardGetItemIdentifier")
	purego.RegisterLibFunc(&api.flags, lib, "PasteboardGetItemFlavorFlags")
	purego.RegisterLibFunc(&api.copyData, lib, "PasteboardCopyItemFlavorData")
	purego.RegisterLibFunc(&api.clear, lib, "PasteboardClear")
	purego.RegisterLibFunc(&api.putData, lib, "PasteboardPutItemFlavor")
	return api, nil
})

type darwinPasteboard string

func (name darwinPasteboard) withBoard(ctx context.Context, use func(darwinPasteboardAPI, uintptr) error) error {
	darwinPasteboardMu.Lock()
	defer darwinPasteboardMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(selNewAutoreleasePool)
	defer pool.Send(selDrainPool)

	api, err := loadDarwinPasteboardAPI()
	if err != nil {
		return err
	}
	var board uintptr
	if api.open(axString(string(name)), &board) != 0 || board == 0 {
		return errors.New("could not open the pasteboard")
	}
	defer api.release(board)
	api.synchronize(board)
	return use(api, board)
}

func (name darwinPasteboard) readText(ctx context.Context) ([]byte, error) {
	var result []byte
	err := name.withBoard(ctx, func(api darwinPasteboardAPI, board uintptr) error {
		var err error
		result, err = readDarwinPasteboardText(ctx, api, board, axString(darwinPasteboardTextType))
		return err
	})
	return result, err
}

func readDarwinPasteboardText(ctx context.Context, api darwinPasteboardAPI, board uintptr, plainText objc.ID) ([]byte, error) {
	var count int
	if api.count(board, &count) != 0 {
		return nil, errors.New("could not enumerate the pasteboard")
	}
	for index := 1; index <= count; index++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var item uintptr
		var flags uint32
		// Require original text whose bytes are already available. Requesting
		// promised data can block on another process inside the Pasteboard API.
		if api.item(board, index, &item) != 0 ||
			api.flags(board, item, plainText, &flags) != 0 || flags&(pasteboardSystemTranslated|pasteboardPromised) != 0 {
			continue
		}
		var data objc.ID
		if api.copyData(board, item, plainText, &data) != 0 || data == 0 {
			return nil, errors.New("could not read plain text from the pasteboard")
		}
		defer api.release(uintptr(data))
		size := objc.Send[uint](data, selDataLength)
		if size > sharing.MaxTextBytes {
			return nil, errMacClipboardTooLarge
		}
		// Copy before releasing the CFData so the result owns its bytes.
		return append([]byte(nil), unsafe.Slice(objc.Send[*byte](data, selDataBytes), size)...), nil
	}
	return nil, errors.New("pasteboard has no available original plain text")
}

func (name darwinPasteboard) writeText(ctx context.Context, text string) error {
	return name.withBoard(ctx, func(api darwinPasteboardAPI, board uintptr) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if text == "" {
			// AppKit's clear removes the published items and their declared types.
			pasteboard := objc.ID(objc.GetClass("NSPasteboard")).Send(selPasteboardWithName, axString(string(name)))
			if pasteboard == 0 {
				return errors.New("could not open the pasteboard")
			}
			before := objc.Send[int](pasteboard, selPasteboardChange)
			if objc.Send[int](pasteboard, selPasteboardClear) == before {
				return errors.New("could not clear the pasteboard")
			}
			return nil
		}
		if api.clear(board) != 0 {
			return errors.New("could not clear the pasteboard")
		}
		data := objc.ID(objc.GetClass("NSData")).Send(selDataWithBytes, unsafe.StringData(text), len(text))
		runtime.KeepAlive(text)
		const itemID = 1
		if data == 0 || api.putData(board, itemID, axString(darwinPasteboardTextType), data, 0) != 0 {
			return errors.New("could not write plain text to the pasteboard")
		}
		return nil
	})
}
