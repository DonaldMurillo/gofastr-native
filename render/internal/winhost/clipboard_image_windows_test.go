package winhost

import (
	"bytes"
	"image"
	"image/png"
	"runtime"
	"slices"
	"testing"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

func clipboardPNGFixture(t *testing.T) sharing.ClipboardImage {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 2, 5))); err != nil {
		t.Fatal(err)
	}
	return sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: data.Bytes()}
}

func TestClipboardPNGRead(t *testing.T) {
	sample := clipboardPNGFixture(t)
	padded := append(bytes.Clone(sample.Data), 0, 0, 7)
	var oversize bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&oversize, image.NewNRGBA(image.Rect(0, 0, 600, 600))); err != nil || oversize.Len() <= sharing.MaxImageBytes {
		t.Fatalf("large PNG fixture has %d bytes, %v", oversize.Len(), err)
	}
	for _, test := range []struct {
		name     string
		data     []byte
		busy     bool
		ownerErr error
		loss     bool
		want     nativeui.EffectStatus
		calls    []string
	}{
		{name: "allowed", data: padded, want: nativeui.EffectCompleted, calls: []string{"owner", "open", "available", "get", "close", "owner"}},
		{name: "missing", want: nativeui.EffectUnsupported, calls: []string{"owner", "open", "available", "close"}},
		{name: "invalid", data: sample.Data[:len(sample.Data)-1], want: nativeui.EffectFailed, calls: []string{"owner", "open", "available", "get", "close"}},
		{name: "oversized PNG", data: oversize.Bytes(), want: nativeui.EffectFailed, calls: []string{"owner", "open", "available", "get", "close"}},
		{name: "busy", busy: true, want: nativeui.EffectFailed, calls: []string{"owner", "open"}},
		{name: "denied", ownerErr: errClipboardBackground, want: nativeui.EffectDenied, calls: []string{"owner"}},
		{name: "owner lost", data: padded, loss: true, want: nativeui.EffectUnsupported, calls: []string{"owner", "open", "available", "get", "close", "owner"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls []string
			ownerErr := test.ownerErr
			clipboard := binaryClipboard{
				checkOwner: func(uintptr) error { calls = append(calls, "owner"); return ownerErr },
				open:       func(uintptr) bool { calls = append(calls, "open"); return !test.busy },
				close:      func() { calls = append(calls, "close") },
				available:  func() bool { calls = append(calls, "available"); return test.data != nil },
				get: func() uintptr {
					calls = append(calls, "get")
					if test.loss {
						ownerErr = errClipboardOwner
					}
					block := allocClipboardBytes(test.data)
					if block == 0 {
						t.Fatal("could not allocate a fixture block")
					}
					t.Cleanup(func() { globalFree.Call(block) })
					return block
				},
			}
			result := clipboard.readPNG(1)
			if result.Status != test.want || !slices.Equal(calls, test.calls) {
				t.Fatalf("result %+v, calls %v", result, calls)
			}
			if test.want == nativeui.EffectCompleted {
				if result.Clipboard == nil || result.Clipboard.Image == nil || !bytes.Equal(result.Clipboard.Image.Data, sample.Data) {
					t.Fatal("read returned incorrect PNG bytes")
				}
			} else if result.Clipboard != nil {
				t.Fatal("unsuccessful read returned clipboard content")
			}
		})
	}
}

func TestClipboardPNGWrite(t *testing.T) {
	image := clipboardPNGFixture(t)
	for _, test := range []struct {
		name     string
		invalid  bool
		busy     bool
		denied   bool
		loss     bool
		rejected bool
		want     nativeui.EffectStatus
		calls    []string
	}{
		{name: "allowed", want: nativeui.EffectCompleted, calls: []string{"owner", "open", "empty", "owner", "set", "close"}},
		{name: "invalid", invalid: true, want: nativeui.EffectFailed},
		{name: "busy", busy: true, want: nativeui.EffectFailed, calls: []string{"owner", "open"}},
		{name: "denied", denied: true, want: nativeui.EffectDenied, calls: []string{"owner"}},
		{name: "owner lost", loss: true, want: nativeui.EffectUnsupported, calls: []string{"owner", "open", "empty", "owner", "close"}},
		{name: "rejected", rejected: true, want: nativeui.EffectFailed, calls: []string{"owner", "open", "empty", "owner", "set", "close"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls []string
			var published uintptr
			lost := false
			clipboard := binaryClipboard{
				checkOwner: func(uintptr) error {
					calls = append(calls, "owner")
					switch {
					case lost:
						return errClipboardOwner
					case test.denied:
						return errClipboardBackground
					}
					return nil
				},
				open:  func(uintptr) bool { calls = append(calls, "open"); return !test.busy },
				close: func() { calls = append(calls, "close") },
				empty: func() bool { calls = append(calls, "empty"); lost = test.loss; return true },
				set: func(block uintptr) bool {
					calls = append(calls, "set")
					published = block
					return !test.rejected
				},
			}
			outgoing := image
			if test.invalid {
				outgoing.Data = []byte("invalid")
			}
			result := clipboard.writePNG(1, outgoing)
			if result.Status == nativeui.EffectCompleted {
				t.Cleanup(func() { globalFree.Call(published) })
				replay := binaryClipboard{checkOwner: func(uintptr) error { return nil }, open: func(uintptr) bool { return true },
					close: func() {}, available: func() bool { return true }, get: func() uintptr { return published }}
				received := replay.readPNG(1)
				if received.Status != nativeui.EffectCompleted || !bytes.Equal(received.Clipboard.Image.Data, image.Data) {
					t.Fatalf("published block cannot be read: %+v", received)
				}
			}
			if test.rejected {
				if size, _, _ := globalSize.Call(published); published == 0 || size != 0 {
					t.Fatal("a rejected write kept its global memory block")
				}
			}
			if result.Status != test.want || result.Clipboard != nil || !slices.Equal(calls, test.calls) {
				t.Fatalf("result %+v, calls %v", result, calls)
			}
		})
	}
}

func TestBinaryClipboardServicesWithHiddenOrDestroyedOwner(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	class, _ := windows.UTF16PtrFromString("STATIC")
	create, destroy := user32.NewProc("CreateWindowExW"), user32.NewProc("DestroyWindow")
	hwnd, _, err := create.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 1, 1, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	owner := hwnd
	defer func() {
		if owner != 0 {
			destroy.Call(owner)
		}
	}()
	services := Services(func(run func(uintptr)) { run(hwnd) }, func(func()) {})
	if services.ReadClipboardImage == nil || services.WriteClipboardImage == nil {
		t.Fatal("Windows PNG clipboard operations were not registered")
	}
	if result := services.ReadClipboardImage(); result.Status != nativeui.EffectDenied || result.Clipboard != nil {
		t.Fatalf("read with a background owner: %+v", result)
	}
	if result := services.ReadClipboardFiles(); result.Status != nativeui.EffectDenied || result.Clipboard != nil {
		t.Fatalf("file read with a background owner: %+v", result)
	}
	if ok, _, err := destroy.Call(owner); ok == 0 {
		t.Fatal(err)
	}
	owner = 0
	if result := services.WriteClipboardImage(clipboardPNGFixture(t)); result.Status != nativeui.EffectUnsupported || result.Clipboard != nil {
		t.Fatalf("write with a destroyed owner: %+v", result)
	}
	docs := []files.Document{{Name: "note.txt", MediaType: "text/plain", Data: []byte("note")}}
	if result := services.WriteClipboardFiles(docs); result.Status != nativeui.EffectUnsupported || result.Clipboard != nil {
		t.Fatalf("file write with a destroyed owner: %+v", result)
	}
}
