package winhost

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

func TestShareFilesValidateBeforeAcquiringOwner(t *testing.T) {
	owners := 0
	services := Services(func(run func(uintptr)) { owners++; run(0) }, func(run func()) { run() })
	if services.ShareFiles == nil {
		t.Skip("Windows file sharing is unavailable")
	}
	document := func(name string, size int) files.Document {
		return files.Document{Name: name, MediaType: "text/plain", Data: make([]byte, size)}
	}
	assertRejected := func(t *testing.T, documents []files.Document, wantOwners int) {
		t.Helper()
		var results []nativeui.EffectStatus
		services.ShareFiles(sharing.Request{Text: "Caption", Files: documents}, func(status nativeui.EffectStatus) {
			results = append(results, status)
		})
		if owners != wantOwners || !slices.Equal(results, []nativeui.EffectStatus{nativeui.EffectFailed}) {
			t.Fatalf("owner calls %d, statuses %v", owners, results)
		}
	}
	for _, name := range []string{`..\note.txt`, `/note.txt`, `C:note.txt`, `note.txt:secret`, `note?.txt`,
		`note|.txt`, `CON.txt`, `nUl .tar.gz`, "COM\u00b9.txt", `LPT2`, `CONIN$`, "note.txt.", "note.txt ", " note.txt", "a\xff.txt"} {
		t.Run(name, func(t *testing.T) { assertRejected(t, []files.Document{document(name, 1)}, 0) })
	}
	assertRejected(t, nil, 0)
	assertRejected(t, slices.Repeat([]files.Document{document("note.txt", 0)}, sharing.MaxFiles+1), 0)
	assertRejected(t, []files.Document{document("note.txt", sharing.MaxBytes), document("other.txt", 1)}, 0)
	assertRejected(t, []files.Document{document("note.txt", sharing.MaxBytes)}, 1)
}

func TestShareFilesPinThroughHandoffAndExpireAtOriginalRoot(t *testing.T) {
	temp, target := t.TempDir(), t.TempDir()
	doc := files.Document{Name: "note.txt", MediaType: "text/plain", Data: []byte("test")}
	staged, paths, err := stageShareFiles(temp, []files.Document{doc})
	if err != nil {
		t.Fatal(err)
	}
	defer staged.root.Close()
	defer staged.unpin()
	root := staged.root.Name()
	for _, path := range []string{root, filepath.Join(root, staged.name), filepath.Dir(paths[0]), paths[0]} {
		if err := os.Rename(path, path+"-moved"); err == nil {
			t.Fatalf("replaced a staged component before handoff: %s", filepath.Base(path))
		}
	}
	staged.unpin()
	moved := root + "-moved"
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, root); err != nil {
		t.Skipf("OS symlinks unavailable: %v", err)
	}
	sentinel := filepath.Join(target, staged.name)
	if err := os.Mkdir(sentinel, 0700); err != nil {
		t.Fatal(err)
	}
	if err := staged.remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(moved, staged.name)); !os.IsNotExist(err) {
		t.Fatalf("original batch remained after expiry: %v", err)
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("expiry changed the linked directory: %v", err)
	}
}

func TestShareFilesPackageRoundTrip(t *testing.T) {
	if _, supported := shareSupport(); !supported {
		t.Skip("Windows file sharing is unavailable")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := roInitialize.Call(0); int32(hr) < 0 {
		t.Fatalf("initialize STA: %#x", hr)
	}
	defer roUninitialize.Call()
	documents := []files.Document{
		{Name: "r\u00e9sum\u00e9.txt", MediaType: "text/plain", Data: []byte("first")},
		{Name: "R\u00c9SUM\u00c9.txt", MediaType: "text/plain", Data: []byte("second")},
		{Name: "empty.dat", MediaType: "application/octet-stream"},
		{Name: strings.Repeat("a", 196) + ".txt", MediaType: "text/plain", Data: []byte("long name")},
	}
	prep, status := prepareShareFiles(documents)
	if status != "" {
		t.Fatalf("prepare storage files: %s", status)
	}
	defer prep.close()
	var offer *shareFileOffer
	deadline := time.Now().Add(3 * time.Second)
	for offer == nil {
		offer, status = prep.poll()
		if status != "" || time.Now().After(deadline) {
			t.Fatalf("resolve storage files: %s", status)
		}
		if offer == nil {
			time.Sleep(10 * time.Millisecond)
		}
	}
	defer retireStagedShare(offer.dir, false)
	defer offer.items.release()
	for _, caption := range []string{"", "Three bounded files"} {
		func() {
			const (
				packageGetView      = 6
				viewContains        = 10
				viewGetStorageItems = 19
				storageItemsGetAt   = 6
				storageItemsGetSize = 7
				storageItemGetPath  = 12
			)
			data := activateTestSharePackage(t)
			defer data.release()
			if !setSharePackage(data, "Share fixture", caption, offer) {
				t.Fatal("Windows rejected the storage item package")
			}
			view := data.read(packageGetView)
			if view == nil {
				t.Fatal("missing package view")
			}
			defer view.release()
			textFormat := newHString("Text")
			defer windowsDeleteString.Call(textFormat)
			var hasText byte
			hr, _, _ := syscall.SyscallN(view.vtable[viewContains], uintptr(unsafe.Pointer(view)), textFormat, uintptr(unsafe.Pointer(&hasText)))
			if int32(hr) < 0 || (hasText != 0) != (caption != "") {
				t.Fatalf("text format = %v, HRESULT %#x", hasText, hr)
			}
			op := view.read(viewGetStorageItems)
			if op == nil {
				t.Fatal("missing storage item operation")
			}
			defer op.release()
			items := testShareAsyncResult(t, op)
			defer items.release()
			var count uint32
			hr, _, _ = syscall.SyscallN(items.vtable[storageItemsGetSize], uintptr(unsafe.Pointer(items)), uintptr(unsafe.Pointer(&count)))
			if int32(hr) < 0 || count != uint32(len(documents)) {
				t.Fatalf("storage item count = %d, HRESULT %#x", count, hr)
			}
			for i, document := range documents {
				var item *shareCOM
				hr, _, _ = syscall.SyscallN(items.vtable[storageItemsGetAt], uintptr(unsafe.Pointer(items)), uintptr(i), uintptr(unsafe.Pointer(&item)))
				if int32(hr) < 0 || item == nil {
					t.Fatalf("storage item %d, HRESULT %#x", i, hr)
				}
				path := testShareReadString(t, item, storageItemGetPath)
				item.release()
				got, err := os.ReadFile(path)
				if err != nil || filepath.Base(path) != document.Name || !bytes.Equal(got, document.Data) {
					t.Fatalf("item %d path %q, contents %q, error %v", i, path, got, err)
				}
			}
		}()
	}
}

func activateTestSharePackage(t *testing.T) *shareCOM {
	t.Helper()
	name := newHString("Windows.ApplicationModel.DataTransfer.DataPackage")
	defer windowsDeleteString.Call(name)
	var data *shareCOM
	activate := combase.NewProc("RoActivateInstance")
	if hr, _, _ := activate.Call(name, uintptr(unsafe.Pointer(&data))); int32(hr) < 0 || data == nil {
		t.Fatalf("activate DataPackage: %#x", hr)
	}
	return data
}

func testShareAsyncResult(t *testing.T, op *shareCOM) *shareCOM {
	t.Helper()
	info := op.query(&iidAsyncInfo)
	if info == nil {
		t.Fatal("missing IAsyncInfo")
	}
	defer info.release()
	deadline := time.Now().Add(3 * time.Second)
	for {
		status, ok := asyncStatus(info)
		if ok && status == asyncCompleted {
			if result := op.read(asyncGetResults); result != nil {
				return result
			}
		}
		if !ok || status != asyncStarted || time.Now().After(deadline) {
			t.Fatalf("read async result: status %d", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func testShareReadString(t *testing.T, obj *shareCOM, slot int) string {
	t.Helper()
	var value uintptr
	hr, _, _ := syscall.SyscallN(obj.vtable[slot], uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(&value)))
	if int32(hr) < 0 || value == 0 {
		t.Fatalf("read HSTRING: %#x", hr)
	}
	defer windowsDeleteString.Call(value)
	var length uint32
	buffer, _, _ := combase.NewProc("WindowsGetStringRawBuffer").Call(value, uintptr(unsafe.Pointer(&length)))
	if length == 0 {
		return ""
	}
	units := make([]uint16, length)
	shareCopyMemory.Call(uintptr(unsafe.Pointer(&units[0])), buffer, uintptr(length)*2)
	return windows.UTF16ToString(units)
}
