package winhost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func testImportedHandle(t *testing.T, name, mediaType string, data []byte) *files.Handle {
	t.Helper()
	id := t.Name() + "-" + name
	transfer := filebridge.ClaimImport(id, max(int64(len(data)), 1), func(string, string) error { return nil })
	t.Cleanup(func() { filebridge.Release(id) })
	if err := filebridge.BeginImport(id, t.TempDir(), name, mediaType); err != nil {
		t.Fatal(err)
	}
	for offset := 0; offset < len(data); offset += filebridge.ChunkSize {
		end := min(offset+filebridge.ChunkSize, len(data))
		if err := filebridge.WriteImport(id, data[offset:end]); err != nil {
			t.Fatal(err)
		}
	}
	if err := filebridge.FinishImport(id); err != nil {
		t.Fatal(err)
	}
	h := transfer.TakeImport()
	filebridge.Release(id)
	if h == nil {
		t.Fatal("missing imported handle")
	}
	t.Cleanup(func() { h.Close() })
	return h
}

func TestStreamFileSharerMultiMiBFidelityAndCleanup(t *testing.T) {
	// Two files exceeding the 1 MiB inline limit (1.5 MiB + 1.2 MiB = 2.7 MiB)
	// with case-equivalent filenames to verify collision-safe separate subdirs.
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
		Title: "Quarterly bundle",
		Text:  "Two large snapshots",
		StreamFiles: []sharing.StreamFile{
			sharing.StreamFileFromHandle(h1),
			sharing.StreamFileFromHandle(h2),
		},
	}, func(status nativeui.EffectStatus) {
		done <- status
	})

	status := <-done
	wg.Wait()
	if status != nativeui.EffectCompleted {
		t.Fatalf("status = %s, want completed", status)
	}
	if gotTitle != "Quarterly bundle" || gotText != "Two large snapshots" ||
		!slices.Equal(gotNames, []string{"Report.BIN", "report.bin"}) ||
		gotHashes[0] != sha256.Sum256(data1) || gotHashes[1] != sha256.Sum256(data2) {
		t.Fatalf("staged payload mismatch: title=%q text=%q names=%v", gotTitle, gotText, gotNames)
	}
	// Staging batch directory must be completely removed (also proving zero leaked Windows handles).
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
	sharer := StreamFileSharer(
		t.Context(),
		func(use func(uintptr)) { owners++; use(0) },
		func(fn func()) { fn() },
		ShareStreamOptions{TempDir: temp},
	)
	for _, badName := range []string{"CON.txt", "nul.pdf", "COM1", "LPT9.bin", "trailing.", " leading.txt", "a?b.txt"} {
		h := testImportedHandle(t, badName, "text/plain", []byte("x"))
		var got nativeui.EffectStatus
		sharer(t.Context(), sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h)}}, func(s nativeui.EffectStatus) {
			got = s
		})
		if got != nativeui.EffectFailed || owners != 0 {
			t.Fatalf("%q: status=%s owners=%d", badName, got, owners)
		}
	}
	// Revoked handle rejected before touching owner or disk.
	revoked := testImportedHandle(t, "revoked.bin", "application/octet-stream", []byte("data"))
	sf := sharing.StreamFileFromHandle(revoked)
	_ = revoked.Close()
	var got nativeui.EffectStatus
	sharer(t.Context(), sharing.Request{StreamFiles: []sharing.StreamFile{sf}}, func(s nativeui.EffectStatus) {
		got = s
	})
	if got != nativeui.EffectFailed || owners != 0 {
		t.Fatalf("revoked handle: status=%s owners=%d", got, owners)
	}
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
						// Simulate a closing window whose message loop no longer runs posted callbacks.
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
			sharer(opCtx, sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h)}}, func(s nativeui.EffectStatus) {
				done <- s
			})
			wg.Wait()

			if !dropPost {
				status := <-done
				want := nativeui.EffectCancelled
				if mode == "presenter-error" {
					want = nativeui.EffectFailed
				}
				if status != want {
					t.Fatalf("status = %s, want %s", status, want)
				}
			}
			if mode == "cancel-in-presenter" || mode == "presenter-error" {
				batchDir := <-inPresenter
				if _, err := os.Stat(batchDir); !os.IsNotExist(err) {
					t.Fatalf("staging batch survived %s: %v", mode, err)
				}
			}
			// Wait briefly for AfterFunc cleanup in dropPost mode.
			outgoing := filepath.Join(temp, "gofastr-native-outgoing")
			deadline := time.Now().Add(2 * time.Second)
			for {
				entries, err := os.ReadDir(outgoing)
				if os.IsNotExist(err) || (err == nil && len(entries) == 0) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("staging files remained after %s: %v, %v", mode, entries, err)
				}
				time.Sleep(10 * time.Millisecond)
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

	large := bytes.Repeat([]byte{0xde, 0xad, 0xbe, 0xef}, (1280*1024)/4) // 1.25 MiB (> 1 MiB)
	h := testImportedHandle(t, "streamed.bin", "application/octet-stream", large)

	staged, paths, err := stageStreamShareFiles(t.Context(), t.TempDir(), []sharing.StreamFile{sharing.StreamFileFromHandle(h)})
	if err != nil {
		t.Fatal(err)
	}
	prep, status := prepareStagedShareFiles(staged, paths)
	if status != "" {
		t.Fatalf("prepareStagedShareFiles: %s", status)
	}
	defer prep.close()
	var offer *shareFileOffer
	deadline := time.Now().Add(3 * time.Second)
	for offer == nil {
		offer, status = prep.poll()
		if status != "" || time.Now().After(deadline) {
			t.Fatalf("resolve streamed storage files: %s", status)
		}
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
	if !setSharePackage(data, "Streamed share", "Large file", offer) {
		t.Fatal("Windows rejected streamed storage item package")
	}
	view := data.read(packageGetView)
	if view == nil {
		t.Fatal("missing package view")
	}
	defer view.release()
	op := view.read(viewGetStorageItems)
	if op == nil {
		t.Fatal("missing storage items op")
	}
	defer op.release()
	items := testShareAsyncResult(t, op)
	defer items.release()
	var count uint32
	hr, _, _ := syscall.SyscallN(items.vtable[storageItemsGetSize], uintptr(unsafe.Pointer(items)), uintptr(unsafe.Pointer(&count)))
	if int32(hr) < 0 || count != 1 {
		t.Fatalf("storage item count = %d, HRESULT %#x", count, hr)
	}
	var item *shareCOM
	hr, _, _ = syscall.SyscallN(items.vtable[storageItemsGetAt], uintptr(unsafe.Pointer(items)), 0, uintptr(unsafe.Pointer(&item)))
	if int32(hr) < 0 || item == nil {
		t.Fatalf("storage item 0 HRESULT %#x", hr)
	}
	gotPath := testShareReadString(t, item, storageItemGetPath)
	item.release()
	gotBytes, err := os.ReadFile(gotPath)
	if err != nil || filepath.Base(gotPath) != "streamed.bin" || sha256.Sum256(gotBytes) != sha256.Sum256(large) {
		t.Fatalf("round-trip mismatch: path=%q len=%d err=%v", gotPath, len(gotBytes), err)
	}
}
