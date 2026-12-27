package winhost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

func TestShareRequiresValidTextAndOwner(t *testing.T) {
	owners := 0
	services := Services(func(run func(uintptr)) {
		owners++
		run(0)
	}, func(run func()) { run() })
	if services.ShareText == nil {
		t.Skip("Windows sharing is unavailable")
	}
	calls := 0
	answer := func(status nativeui.EffectStatus) {
		calls++
		mustErrLogIf(t, status != nativeui.EffectFailed, "share reported %q", status)
	}
	services.ShareText("title", "", answer)
	services.ShareText("bad\ntitle", "text", answer)
	services.ShareText("title", strings.Repeat("x", sharing.MaxTextBytes+1), answer)
	mustErrIf(t, owners != 0 || calls != 3, "invalid inputs reached the owner %d times and answered %d times", owners, calls)
	services.ShareText("", strings.Repeat("x", sharing.MaxTextBytes), answer)
	mustErrIf(t, owners != 1 || calls != 4, "missing owner checked %d times and answered %d times", owners, calls)
}

func TestShareRevokesDelegateOnRepeatAndOwnerDestruction(t *testing.T) {
	if supported, _ := shareSupport(); !supported {
		t.Skip("Windows sharing is unavailable")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	class, err := windows.UTF16PtrFromString("STATIC")
	mustErr(t, err)
	create, destroy := shareUser32.NewProc("CreateWindowExW"), shareUser32.NewProc("DestroyWindow")
	hwnd, _, err := create.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 1, 1, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	alive := true
	defer func() {
		if alive {
			destroy.Call(hwnd)
		}
	}()
	begin := func(answer func(nativeui.EffectStatus)) *windowShare {
		t.Helper()
		if hr, _, _ := roInitialize.Call(0); int32(hr) < 0 {
			t.Fatalf("initialize STA: %#x", hr)
		}
		s := &windowShare{shareSettlement: shareSettlement{owner: hwnd, started: time.Now()}, title: "title", text: "text", answer: answer}
		started := false
		defer func() {
			if !started {
				s.close()
			}
		}()
		data := activateTestSharePackage(t)
		defer data.release()
		s.completed = s.watch(data, &iidPackageCompletion, packageAddShareCompleted, iidShareCompleted, nativeui.EffectCompleted)
		mustErrIf(t, s.completed.source == nil, "could not register ShareCompleted")
		if _, busy := windowShares.LoadOrStore(hwnd, s); busy || !s.watchOwner() {
			t.Fatal("could not observe share owner")
		}
		started = true
		return s
	}
	checkReleased := func(s *windowShare) {
		t.Helper()
		if _, active := windowShares.Load(hwnd); active || !s.closed || s.completed.source != nil || s.timer != 0 || s.title != "" || s.text != "" || s.answer != nil {
			t.Fatal("share held resources after it finished")
		}
		shareDelegates.Range(func(_, _ any) bool {
			t.Error("share left a WinRT delegate rooted")
			return false
		})
	}
	first := begin(func(status nativeui.EffectStatus) {
		mustErrLogIf(t, status != nativeui.EffectCancelled, "first share reported %q", status)
	})
	canceledFiles, _, err := stageShareFiles(t.TempDir(), nil)
	mustErr(t, err)
	first.offeredDir = canceledFiles
	first.observe(nativeui.EffectCancelled)
	first.finish(nativeui.EffectCancelled)
	checkReleased(first)
	if _, err := os.Stat(filepath.Join(canceledFiles.root.Name(), canceledFiles.name)); !os.IsNotExist(err) {
		t.Fatalf("cancelled share kept staged files: %v", err)
	}
	seen := 0
	second := begin(func(status nativeui.EffectStatus) {
		seen++
		mustErrLogIf(t, status != nativeui.EffectFailed, "destroyed owner reported %q", status)
	})
	preparingFiles, _, err := stageShareFiles(t.TempDir(), nil)
	mustErr(t, err)
	second.preparing = &fileSharePreparation{dir: preparingFiles}
	if ok, _, err := destroy.Call(hwnd); ok == 0 {
		t.Fatal(err)
	}
	alive = false
	checkReleased(second)
	if _, err := os.Stat(filepath.Join(preparingFiles.root.Name(), preparingFiles.name)); !os.IsNotExist(err) {
		t.Fatalf("destroyed owner kept pending files: %v", err)
	}
	second.finish(nativeui.EffectFailed)
	mustErrIf(t, seen != 1, "owner destruction answered %d times", seen)
}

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
		services.ShareFiles(sharing.Request{Text: "Caption", Files: documents}, func(status nativeui.EffectStatus) { results = append(results, status) })
		mustErrIf(t, owners != wantOwners || !slices.Equal(results, []nativeui.EffectStatus{nativeui.EffectFailed}), "owner calls %d, statuses %v", owners, results)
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
	mustErr(t, err)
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
	mustErr(t, os.Rename(root, moved))
	if err := os.Symlink(target, root); err != nil {
		t.Skipf("OS symlinks unavailable: %v", err)
	}
	sentinel := filepath.Join(target, staged.name)
	mustErr(t, os.Mkdir(sentinel, 0700))
	mustErr(t, staged.remove())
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
	mustErrIf(t, status != "", "prepare storage files: %s", status)
	defer prep.close()
	var offer *shareFileOffer
	deadline := time.Now().Add(3 * time.Second)
	for offer == nil {
		offer, status = prep.poll()
		mustErrIf(t, status != "" || time.Now().After(deadline), "resolve storage files: %s", status)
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
			mustErrIf(t, !setSharePackage(data, "Share fixture", caption, offer), "Windows rejected the storage item package")
			view := data.read(packageGetView)
			mustErrIf(t, view == nil, "missing package view")
			defer view.release()
			textFormat := newHString("Text")
			defer windowsDeleteString.Call(textFormat)
			var hasText byte
			hr, _, _ := syscall.SyscallN(view.vtable[viewContains], uintptr(unsafe.Pointer(view)), textFormat, uintptr(unsafe.Pointer(&hasText)))
			mustErrIf(t, int32(hr) < 0 || (hasText != 0) != (caption != ""), "text format = %v, HRESULT %#x", hasText, hr)
			op := view.read(viewGetStorageItems)
			mustErrIf(t, op == nil, "missing storage item operation")
			defer op.release()
			items := testShareAsyncResult(t, op)
			defer items.release()
			var count uint32
			hr, _, _ = syscall.SyscallN(items.vtable[storageItemsGetSize], uintptr(unsafe.Pointer(items)), uintptr(unsafe.Pointer(&count)))
			mustErrIf(t, int32(hr) < 0 || count != uint32(len(documents)), "storage item count = %d, HRESULT %#x", count, hr)
			for i, document := range documents {
				var item *shareCOM
				hr, _, _ = syscall.SyscallN(items.vtable[storageItemsGetAt], uintptr(unsafe.Pointer(items)), uintptr(i), uintptr(unsafe.Pointer(&item)))
				mustErrIf(t, int32(hr) < 0 || item == nil, "storage item %d, HRESULT %#x", i, hr)
				path := testShareReadString(t, item, storageItemGetPath)
				item.release()
				got, err := os.ReadFile(path)
				mustErrIf(t, err != nil || filepath.Base(path) != document.Name || !bytes.Equal(got, document.Data), "item %d path %q, contents %q, error %v", i, path, got, err)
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
	mustErrIf(t, info == nil, "missing IAsyncInfo")
	defer info.release()
	deadline := time.Now().Add(3 * time.Second)
	for {
		status, ok := asyncStatus(info)
		if ok && status == asyncCompleted {
			if result := op.read(asyncGetResults); result != nil {
				return result
			}
		}
		mustErrIf(t, !ok || status != asyncStarted || time.Now().After(deadline), "read async result: status %d", status)
		time.Sleep(10 * time.Millisecond)
	}
}

func testShareReadString(t *testing.T, obj *shareCOM, slot int) string {
	t.Helper()
	var value uintptr
	hr, _, _ := syscall.SyscallN(obj.vtable[slot], uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(&value)))
	mustErrIf(t, int32(hr) < 0 || value == 0, "read HSTRING: %#x", hr)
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

func testImportedHandle(t *testing.T, name, mediaType string, data []byte) *files.Handle {
	t.Helper()
	id := t.Name() + "-" + name
	transfer := filebridge.ClaimImport(id, max(int64(len(data)), 1), func(string, string) error { return nil })
	t.Cleanup(func() { filebridge.Release(id) })
	mustErr(t, filebridge.BeginImport(id, t.TempDir(), name, mediaType))
	for offset := 0; offset < len(data); offset += filebridge.ChunkSize {
		end := min(offset+filebridge.ChunkSize, len(data))
		mustErr(t, filebridge.WriteImport(id, data[offset:end]))
	}
	mustErr(t, filebridge.FinishImport(id))
	h := transfer.TakeImport()
	filebridge.Release(id)
	mustErrIf(t, h == nil, "missing imported handle")
	t.Cleanup(func() { h.Close() })
	return h
}

func TestStreamFileSharerMultiMiBFidelityAndCleanup(t *testing.T) {
	data1 := bytes.Repeat([]byte{0x13, 0x57, 0x9b, 0xdf, 0x00, 0xfe}, (1536*1024)/6)
	data2 := bytes.Repeat([]byte{0xa1, 0xb2, 0xc3, 0xd4}, (1228*1024)/4)
	h1 := testImportedHandle(t, "Report.BIN", "application/octet-stream", data1)
	h2 := testImportedHandle(t, "report.bin", "application/octet-stream", data2)
	temp := t.TempDir()
	var wg sync.WaitGroup
	var gotTitle, gotText string
	var gotNames []string
	var gotHashes [][32]byte
	var gotDirs []string
	sharer := StreamFileSharer(
		t.Context(),
		func(use func(uintptr)) { use(0x1234) },
		func(fn func()) { fn() },
		ShareStreamOptions{
			TempDir: temp,
			Workers: &wg,
			Present: func(_ context.Context, owner uintptr, title, text string, paths []string, answer func(nativeui.EffectStatus)) {
				if owner != 0x1234 || len(paths) != 2 {
					t.Errorf("unexpected owner=%#x paths=%v", owner, paths)
					answer(nativeui.EffectFailed)
					return
				}
				gotTitle, gotText = title, text
				for _, p := range paths {
					b, err := os.ReadFile(p)
					if err != nil {
						t.Errorf("read staged %s: %v", p, err)
						answer(nativeui.EffectFailed)
						return
					}
					gotNames = append(gotNames, filepath.Base(p))
					gotHashes = append(gotHashes, sha256.Sum256(b))
					gotDirs = append(gotDirs, filepath.Dir(filepath.Dir(p)))
				}
				answer(nativeui.EffectCompleted)
			},
		},
	)
	done := make(chan nativeui.EffectStatus, 1)
	sharer(t.Context(), sharing.Request{
		Title:       "Quarterly bundle",
		Text:        "Two large snapshots",
		StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h1), sharing.StreamFileFromHandle(h2)},
	}, func(status nativeui.EffectStatus) { done <- status })
	status := <-done
	wg.Wait()
	mustErrIf(t, status != nativeui.EffectCompleted, "status = %s, want completed", status)
	mustErrIf(t, gotTitle != "Quarterly bundle" || gotText != "Two large snapshots" || !slices.Equal(gotNames, []string{"Report.BIN", "report.bin"}) ||
		gotHashes[0] != sha256.Sum256(data1) || gotHashes[1] != sha256.Sum256(data2),
		"staged payload mismatch: title=%q text=%q names=%v", gotTitle, gotText, gotNames)
	if _, err := os.Stat(gotDirs[0]); !os.IsNotExist(err) {
		t.Fatalf("staging batch directory survived completion: %v", err)
	}
	outgoing := filepath.Join(temp, "gofastr-native-outgoing")
	if entries, err := os.ReadDir(outgoing); err != nil || len(entries) != 0 {
		t.Fatalf("outgoing dir not empty after completion: entries=%v err=%v", entries, err)
	}
}

func TestStreamFileSharerValidationBeforeOwnerAndDisk(t *testing.T) {
	temp := t.TempDir()
	owners := 0
	sharer := StreamFileSharer(t.Context(), func(use func(uintptr)) { owners++; use(0) }, func(fn func()) { fn() }, ShareStreamOptions{TempDir: temp})
	for _, badName := range []string{"CON.txt", "nul.pdf", "COM1", "LPT9.bin", "trailing.", " leading.txt", "a?b.txt"} {
		h := testImportedHandle(t, badName, "text/plain", []byte("x"))
		var got nativeui.EffectStatus
		sharer(t.Context(), sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h)}}, func(s nativeui.EffectStatus) { got = s })
		mustErrIf(t, got != nativeui.EffectFailed || owners != 0, "%q: status=%s owners=%d", badName, got, owners)
	}
	revoked := testImportedHandle(t, "revoked.bin", "application/octet-stream", []byte("data"))
	sf := sharing.StreamFileFromHandle(revoked)
	_ = revoked.Close()
	var got nativeui.EffectStatus
	sharer(t.Context(), sharing.Request{StreamFiles: []sharing.StreamFile{sf}}, func(s nativeui.EffectStatus) { got = s })
	mustErrIf(t, got != nativeui.EffectFailed || owners != 0, "revoked handle: status=%s owners=%d", got, owners)
	if entries, err := os.ReadDir(temp); err != nil || len(entries) != 0 {
		t.Fatalf("invalid requests touched temp dir: %v, %v", entries, err)
	}
}

func TestStreamFileSharerCancellationAndTeardownCleanup(t *testing.T) {
	payload := bytes.Repeat([]byte{0x77}, 1536*1024)
	for _, mode := range []string{"pre-cancelled", "cancel-in-presenter", "window-teardown-drops-post", "presenter-error"} {
		t.Run(mode, func(t *testing.T) {
			h := testImportedHandle(t, "big.bin", "application/octet-stream", payload)
			temp := t.TempDir()
			winCtx, cancelWin := context.WithCancel(t.Context())
			defer cancelWin()
			opCtx, cancelOp := context.WithCancel(t.Context())
			defer cancelOp()
			var wg sync.WaitGroup
			inPresenter := make(chan string, 1)
			dropPost := mode == "window-teardown-drops-post"
			sharer := StreamFileSharer(
				winCtx,
				func(use func(uintptr)) { use(0x9999) },
				func(fn func()) {
					if dropPost {
						cancelWin()
						return
					}
					fn()
				},
				ShareStreamOptions{
					TempDir: temp,
					Workers: &wg,
					Present: func(ctx context.Context, _ uintptr, _, _ string, paths []string, answer func(nativeui.EffectStatus)) {
						batchDir := filepath.Dir(filepath.Dir(paths[0]))
						inPresenter <- batchDir
						switch mode {
						case "cancel-in-presenter":
							cancelOp()
							<-ctx.Done()
							answer(nativeui.EffectCancelled)
						case "presenter-error":
							answer(nativeui.EffectFailed)
						}
					},
				},
			)
			if mode == "pre-cancelled" {
				cancelOp()
			}
			done := make(chan nativeui.EffectStatus, 1)
			sharer(opCtx, sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h)}}, func(s nativeui.EffectStatus) { done <- s })
			wg.Wait()
			if !dropPost {
				status := <-done
				want := nativeui.EffectCancelled
				if mode == "presenter-error" {
					want = nativeui.EffectFailed
				}
				mustErrIf(t, status != want, "status = %s, want %s", status, want)
			}
			if mode == "cancel-in-presenter" || mode == "presenter-error" {
				batchDir := <-inPresenter
				if _, err := os.Stat(batchDir); !os.IsNotExist(err) {
					t.Fatalf("staging batch survived %s: %v", mode, err)
				}
			}
			outgoing := filepath.Join(temp, "gofastr-native-outgoing")
			entries, err := os.ReadDir(outgoing)
			mustErrIf(t, err != nil && !os.IsNotExist(err), "read outgoing dir after %s: %v", mode, err)
			mustErrIf(t, len(entries) != 0, "staging files remained immediately after Workers.Wait() in %s: %v", mode, entries)
		})
	}
}

func TestStreamFileSharerHandleRevocationLifecycle(t *testing.T) {
	t.Run("mid-copy", func(t *testing.T) {
		payload := bytes.Repeat([]byte{0x5a}, 4*filebridge.ChunkSize)
		h := testImportedHandle(t, "midcopy.bin", "application/octet-stream", payload)
		temp := t.TempDir()
		var wg sync.WaitGroup
		var presentCalls atomic.Int32
		prev := testOnStreamChunk
		testOnStreamChunk = func(index int, _ sharing.StreamFile, chunk int) {
			if index == 0 && chunk == 1 {
				_ = h.Close()
			}
		}
		t.Cleanup(func() { testOnStreamChunk = prev })
		sharer := StreamFileSharer(
			t.Context(),
			func(use func(uintptr)) { use(0x1111) },
			func(fn func()) { fn() },
			ShareStreamOptions{
				TempDir: temp,
				Workers: &wg,
				Present: func(_ context.Context, _ uintptr, _, _ string, _ []string, answer func(nativeui.EffectStatus)) {
					presentCalls.Add(1)
					answer(nativeui.EffectCompleted)
				},
			},
		)
		done := make(chan nativeui.EffectStatus, 1)
		sharer(t.Context(), sharing.Request{
			StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h)},
		}, func(status nativeui.EffectStatus) { done <- status })
		status := <-done
		wg.Wait()
		mustErrIf(t, status != nativeui.EffectCancelled, "mid-copy revoke status = %s, want cancelled", status)
		if presentCalls.Load() != 0 {
			t.Fatalf("Present called %d times after mid-copy revoke", presentCalls.Load())
		}
		outgoing := filepath.Join(temp, "gofastr-native-outgoing")
		if entries, err := os.ReadDir(outgoing); err != nil && !os.IsNotExist(err) || len(entries) != 0 {
			t.Fatalf("staging dir remained after mid-copy revoke: entries=%v err=%v", entries, err)
		}
	})
	t.Run("mid-copy-direct-err-revoked", func(t *testing.T) {
		payload := bytes.Repeat([]byte{0x3c}, 4*filebridge.ChunkSize)
		h := testImportedHandle(t, "direct-revoke.bin", "application/octet-stream", payload)
		temp := t.TempDir()
		prev := testOnStreamChunk
		testOnStreamChunk = func(index int, _ sharing.StreamFile, chunk int) {
			if index == 0 && chunk == 1 {
				_ = h.Close()
			}
		}
		t.Cleanup(func() { testOnStreamChunk = prev })
		_, _, err := stageStreamShareFiles(t.Context(), temp, []sharing.StreamFile{sharing.StreamFileFromHandle(h)})
		mustErrIf(t, !errors.Is(err, filebridge.ErrRevoked), "stageStreamShareFiles err = %v, want ErrRevoked", err)
		outgoing := filepath.Join(temp, "gofastr-native-outgoing")
		if entries, err := os.ReadDir(outgoing); err != nil && !os.IsNotExist(err) || len(entries) != 0 {
			t.Fatalf("staging dir remained after direct ErrRevoked: entries=%v err=%v", entries, err)
		}
	})
	t.Run("handle-1-revoked-while-copying-handle-2", func(t *testing.T) {
		payload1 := bytes.Repeat([]byte{0x11}, 2*filebridge.ChunkSize)
		payload2 := bytes.Repeat([]byte{0x22}, 4*filebridge.ChunkSize)
		h1 := testImportedHandle(t, "first.bin", "application/octet-stream", payload1)
		h2 := testImportedHandle(t, "second.bin", "application/octet-stream", payload2)
		temp := t.TempDir()
		var wg sync.WaitGroup
		var presentCalls atomic.Int32
		prev := testOnStreamChunk
		testOnStreamChunk = func(index int, _ sharing.StreamFile, chunk int) {
			if index == 1 && chunk == 1 {
				_ = h1.Close()
			}
		}
		t.Cleanup(func() { testOnStreamChunk = prev })
		sharer := StreamFileSharer(
			t.Context(),
			func(use func(uintptr)) { use(0x2222) },
			func(fn func()) { fn() },
			ShareStreamOptions{
				TempDir: temp,
				Workers: &wg,
				Present: func(_ context.Context, _ uintptr, _, _ string, _ []string, answer func(nativeui.EffectStatus)) {
					presentCalls.Add(1)
					answer(nativeui.EffectCompleted)
				},
			},
		)
		done := make(chan nativeui.EffectStatus, 1)
		sharer(t.Context(), sharing.Request{
			StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h1), sharing.StreamFileFromHandle(h2)},
		}, func(status nativeui.EffectStatus) { done <- status })
		status := <-done
		wg.Wait()
		mustErrIf(t, status != nativeui.EffectCancelled, "multi-file revoke status = %s, want cancelled", status)
		if presentCalls.Load() != 0 {
			t.Fatalf("Present called %d times after handle-1 revoke during handle-2 copy", presentCalls.Load())
		}
		mustErrIf(t, !filebridge.HandleActive(h2), "revoking handle-1 unexpectedly closed handle-2")
		outgoing := filepath.Join(temp, "gofastr-native-outgoing")
		if entries, err := os.ReadDir(outgoing); err != nil && !os.IsNotExist(err) || len(entries) != 0 {
			t.Fatalf("staging dir remained after multi-file revoke: entries=%v err=%v", entries, err)
		}
	})
	t.Run("revoked-after-staging-before-ui-callback", func(t *testing.T) {
		payload := bytes.Repeat([]byte{0x44}, 3*filebridge.ChunkSize)
		h := testImportedHandle(t, "post-stage.bin", "application/octet-stream", payload)
		temp := t.TempDir()
		var wg sync.WaitGroup
		var presentCalls atomic.Int32
		posted := make(chan func(), 1)
		sharer := StreamFileSharer(
			t.Context(),
			func(use func(uintptr)) { use(0x3333) },
			func(fn func()) { posted <- fn },
			ShareStreamOptions{
				TempDir: temp,
				Workers: &wg,
				Present: func(_ context.Context, _ uintptr, _, _ string, _ []string, answer func(nativeui.EffectStatus)) {
					presentCalls.Add(1)
					answer(nativeui.EffectCompleted)
				},
			},
		)
		done := make(chan nativeui.EffectStatus, 1)
		sharer(t.Context(), sharing.Request{
			StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h)},
		}, func(status nativeui.EffectStatus) { done <- status })
		uiCallback := <-posted
		outgoing := filepath.Join(temp, "gofastr-native-outgoing")
		if entries, err := os.ReadDir(outgoing); err != nil || len(entries) != 1 {
			t.Fatalf("expected 1 staged batch before revoke, got entries=%v err=%v", entries, err)
		}
		mustErr(t, h.Close())
		wg.Wait()
		if entries, err := os.ReadDir(outgoing); err != nil || len(entries) != 0 {
			t.Fatalf("staging dir was not removed immediately on post-staging revoke: entries=%v err=%v", entries, err)
		}
		uiCallback()
		status := <-done
		mustErrIf(t, status != nativeui.EffectCancelled, "post-staging revoke status = %s, want cancelled", status)
		if presentCalls.Load() != 0 {
			t.Fatalf("Present was invoked %d times after post-staging revoke", presentCalls.Load())
		}
	})
	t.Run("revoked-while-present-open", func(t *testing.T) {
		payload := bytes.Repeat([]byte{0x66}, 3*filebridge.ChunkSize)
		h := testImportedHandle(t, "open-chooser.bin", "application/octet-stream", payload)
		temp := t.TempDir()
		var wg sync.WaitGroup
		entered := make(chan string, 1)
		presentCtxCh := make(chan context.Context, 1)
		sharer := StreamFileSharer(
			t.Context(),
			func(use func(uintptr)) { use(0x4444) },
			func(fn func()) { fn() },
			ShareStreamOptions{
				TempDir: temp,
				Workers: &wg,
				Present: func(ctx context.Context, _ uintptr, _, _ string, paths []string, answer func(nativeui.EffectStatus)) {
					batchDir := filepath.Dir(filepath.Dir(paths[0]))
					presentCtxCh <- ctx
					entered <- batchDir
					go func() {
						<-ctx.Done()
						answer(nativeui.EffectCompleted)
					}()
				},
			},
		)
		done := make(chan nativeui.EffectStatus, 1)
		sharer(t.Context(), sharing.Request{
			StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h)},
		}, func(status nativeui.EffectStatus) { done <- status })
		presentCtx := <-presentCtxCh
		batchDir := <-entered
		if _, err := os.Stat(batchDir); err != nil {
			t.Fatalf("staged batch missing while Present open: %v", err)
		}
		mustErr(t, h.Close())
		mustErrIf(t, presentCtx.Err() == nil, "Present ctx was not cancelled synchronously on Handle.Close()")
		status := <-done
		wg.Wait()
		mustErrIf(t, status != nativeui.EffectCancelled, "revoke-in-present status = %s, want cancelled", status)
		if _, err := os.Stat(batchDir); !os.IsNotExist(err) {
			t.Fatalf("staging batch survived revoke during Present: %v", err)
		}
	})
}

type fakeProvideStub struct {
	args    shareCOM
	req     shareCOM
	data    shareCOM
	props   shareCOM
	onWatch func()
	watched bool
}

var (
	fakeProvideMu     sync.Mutex
	activeProvideStub *fakeProvideStub
	fakeProvideOnce   sync.Once
	fakeArgsVTable    [packageSetStorageItems + 1]uintptr
	fakeReqVTable     [packageSetStorageItems + 1]uintptr
	fakeDataVTable    [packageSetStorageItems + 1]uintptr
	fakePropsVTable   [packageSetStorageItems + 1]uintptr
)

func initFakeProvideVTables() {
	fakeProvideOnce.Do(func() {
		nop := syscall.NewCallback(func(_ *shareCOM) uintptr { return 0 })
		nop2 := syscall.NewCallback(func(_ *shareCOM, _ uintptr) uintptr { return 0 })
		nop3 := syscall.NewCallback(func(_ *shareCOM, _, _ uintptr) uintptr { return 0 })
		fakeArgsVTable[2] = nop
		fakeArgsVTable[eventArgsGetRequest] = syscall.NewCallback(func(_ *shareCOM, out **shareCOM) uintptr {
			*out = &activeProvideStub.req
			return 0
		})
		fakeReqVTable[2] = nop
		fakeReqVTable[requestGetData] = syscall.NewCallback(func(_ *shareCOM, out **shareCOM) uintptr {
			*out = &activeProvideStub.data
			return 0
		})
		fakeReqVTable[requestFailWithText] = nop2
		fakePropsVTable[2] = nop
		fakePropsVTable[propertiesSetTitle] = nop2
		fakeDataVTable[0] = syscall.NewCallback(func(_ *shareCOM, _ *windows.GUID, out **shareCOM) uintptr {
			*out = nil
			if !activeProvideStub.watched {
				activeProvideStub.watched = true
				if activeProvideStub.onWatch != nil {
					activeProvideStub.onWatch()
				}
			}
			return 0x80004002
		})
		fakeDataVTable[2] = nop
		fakeDataVTable[packageGetProperties] = syscall.NewCallback(func(_ *shareCOM, out **shareCOM) uintptr {
			*out = &activeProvideStub.props
			return 0
		})
		fakeDataVTable[packageSetOperation] = nop2
		fakeDataVTable[packageSetText] = nop2
		fakeDataVTable[packageSetStorageItems] = nop3
	})
}

func TestWindowShareProvideAfterCloseRetentionPolicy(t *testing.T) {
	initFakeProvideVTables()
	fakeProvideMu.Lock()
	defer fakeProvideMu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	class, err := windows.UTF16PtrFromString("STATIC")
	mustErr(t, err)
	create, destroy := shareUser32.NewProc("CreateWindowExW"), shareUser32.NewProc("DestroyWindow")
	hwnd, _, err := create.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 1, 1, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer destroy.Call(hwnd)
	cases := []struct {
		name       string
		wantRetain bool
		onClose    func(s *windowShare, cancel context.CancelFunc)
	}{
		{
			name:       "cancelled-close",
			wantRetain: false,
			onClose: func(s *windowShare, _ context.CancelFunc) {
				s.observe(nativeui.EffectCancelled)
				s.close()
			},
		},
		{
			name:       "revoked-context-close",
			wantRetain: false,
			onClose: func(s *windowShare, cancel context.CancelFunc) {
				cancel()
				s.close()
			},
		},
		{
			name:       "failed-close",
			wantRetain: false,
			onClose: func(s *windowShare, _ context.CancelFunc) {
				s.observe(nativeui.EffectFailed)
				s.close()
			},
		},
		{
			name:       "completed-close",
			wantRetain: true,
			onClose: func(s *windowShare, _ context.CancelFunc) {
				s.observe(nativeui.EffectCompleted)
				s.close()
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := testImportedHandle(t, "provide.bin", "application/octet-stream", []byte("staged payload"))
			temp := t.TempDir()
			staged, _, err := stageStreamShareFiles(t.Context(), temp, []sharing.StreamFile{sharing.StreamFileFromHandle(h)})
			mustErr(t, err)
			batchDir := filepath.Join(staged.root.Name(), staged.name)
			if tc.wantRetain {
				t.Cleanup(func() { _ = os.RemoveAll(batchDir) })
			}
			if hr, _, _ := roInitialize.Call(0); int32(hr) < 0 {
				t.Fatalf("initialize STA: %#x", hr)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			offer := &shareFileOffer{dir: staged, items: newStorageCollection(&storageIterableSlots, iidStorageIterable, nil)}
			s := &windowShare{shareSettlement: shareSettlement{owner: hwnd, started: time.Now()}, ctx: ctx, title: "Test share", offer: offer}
			stub := &fakeProvideStub{
				args:    shareCOM{vtable: &fakeArgsVTable},
				req:     shareCOM{vtable: &fakeReqVTable},
				data:    shareCOM{vtable: &fakeDataVTable},
				props:   shareCOM{vtable: &fakePropsVTable},
				onWatch: func() { tc.onClose(s, cancel) },
			}
			var pin runtime.Pinner
			pin.Pin(stub)
			defer pin.Unpin()
			activeProvideStub = stub
			defer func() { activeProvideStub = nil }()
			s.provide(&stub.args)
			_, statErr := os.Stat(batchDir)
			if tc.wantRetain {
				mustErrf(t, statErr, "completed concurrent provide did not retain staged dir")
			} else if !os.IsNotExist(statErr) {
				t.Fatalf("%s retained staged dir instead of deleting immediately: %v", tc.name, statErr)
			}
		})
	}
}

func TestStreamShareFilesWinRTPackageRoundTrip(t *testing.T) {
	if _, supported := shareSupport(); !supported {
		t.Skip("Windows file sharing is unavailable")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := roInitialize.Call(0); int32(hr) < 0 {
		t.Fatalf("initialize STA: %#x", hr)
	}
	defer roUninitialize.Call()
	large := bytes.Repeat([]byte{0xde, 0xad, 0xbe, 0xef}, (1280*1024)/4)
	h := testImportedHandle(t, "streamed.bin", "application/octet-stream", large)
	staged, paths, err := stageStreamShareFiles(t.Context(), t.TempDir(), []sharing.StreamFile{sharing.StreamFileFromHandle(h)})
	mustErr(t, err)
	prep, status := prepareStagedShareFiles(staged, paths)
	mustErrIf(t, status != "", "prepareStagedShareFiles: %s", status)
	defer prep.close()
	var offer *shareFileOffer
	deadline := time.Now().Add(3 * time.Second)
	for offer == nil {
		offer, status = prep.poll()
		mustErrIf(t, status != "" || time.Now().After(deadline), "resolve streamed storage files: %s", status)
		if offer == nil {
			time.Sleep(10 * time.Millisecond)
		}
	}
	batchDir := filepath.Join(offer.dir.root.Name(), offer.dir.name)
	defer func() {
		offer.items.release()
		retireStagedShare(offer.dir, false)
		if _, err := os.Stat(batchDir); !os.IsNotExist(err) {
			t.Errorf("batch dir remained after retire: %v", err)
		}
	}()
	const (
		packageGetView      = 6
		viewGetStorageItems = 19
		storageItemsGetAt   = 6
		storageItemsGetSize = 7
		storageItemGetPath  = 12
	)
	data := activateTestSharePackage(t)
	defer data.release()
	mustErrIf(t, !setSharePackage(data, "Streamed share", "Large file", offer), "Windows rejected streamed storage item package")
	view := data.read(packageGetView)
	mustErrIf(t, view == nil, "missing package view")
	defer view.release()
	op := view.read(viewGetStorageItems)
	mustErrIf(t, op == nil, "missing storage items op")
	defer op.release()
	items := testShareAsyncResult(t, op)
	defer items.release()
	var count uint32
	hr, _, _ := syscall.SyscallN(items.vtable[storageItemsGetSize], uintptr(unsafe.Pointer(items)), uintptr(unsafe.Pointer(&count)))
	mustErrIf(t, int32(hr) < 0 || count != 1, "storage item count = %d, HRESULT %#x", count, hr)
	var item *shareCOM
	hr, _, _ = syscall.SyscallN(items.vtable[storageItemsGetAt], uintptr(unsafe.Pointer(items)), 0, uintptr(unsafe.Pointer(&item)))
	mustErrIf(t, int32(hr) < 0 || item == nil, "storage item 0 HRESULT %#x", hr)
	gotPath := testShareReadString(t, item, storageItemGetPath)
	item.release()
	gotBytes, err := os.ReadFile(gotPath)
	mustErrIf(t, err != nil || filepath.Base(gotPath) != "streamed.bin" || sha256.Sum256(gotBytes) != sha256.Sum256(large),
		"round-trip mismatch: path=%q len=%d err=%v", gotPath, len(gotBytes), err)
}
