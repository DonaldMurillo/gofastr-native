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
			// Workers.Wait() guarantees staging removal has already completed,
			// including when a dropped UI callback falls back to AfterFunc cleanup.
			outgoing := filepath.Join(temp, "gofastr-native-outgoing")
			entries, err := os.ReadDir(outgoing)
			if err != nil && !os.IsNotExist(err) {
				t.Fatalf("read outgoing dir after %s: %v", mode, err)
			}
			if len(entries) != 0 {
				t.Fatalf("staging files remained immediately after Workers.Wait() in %s: %v", mode, entries)
			}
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
		}, func(status nativeui.EffectStatus) {
			done <- status
		})

		status := <-done
		wg.Wait()
		if status != nativeui.EffectCancelled {
			t.Fatalf("mid-copy revoke status = %s, want cancelled", status)
		}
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
		if !errors.Is(err, filebridge.ErrRevoked) {
			t.Fatalf("stageStreamShareFiles err = %v, want ErrRevoked", err)
		}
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
			StreamFiles: []sharing.StreamFile{
				sharing.StreamFileFromHandle(h1),
				sharing.StreamFileFromHandle(h2),
			},
		}, func(status nativeui.EffectStatus) {
			done <- status
		})

		status := <-done
		wg.Wait()
		if status != nativeui.EffectCancelled {
			t.Fatalf("multi-file revoke status = %s, want cancelled", status)
		}
		if presentCalls.Load() != 0 {
			t.Fatalf("Present called %d times after handle-1 revoke during handle-2 copy", presentCalls.Load())
		}
		if !filebridge.HandleActive(h2) {
			t.Fatal("revoking handle-1 unexpectedly closed handle-2")
		}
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
		}, func(status nativeui.EffectStatus) {
			done <- status
		})

		uiCallback := <-posted
		outgoing := filepath.Join(temp, "gofastr-native-outgoing")
		if entries, err := os.ReadDir(outgoing); err != nil || len(entries) != 1 {
			t.Fatalf("expected 1 staged batch before revoke, got entries=%v err=%v", entries, err)
		}

		// Revoke after staging finished and before the posted UI callback runs.
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		wg.Wait()
		if entries, err := os.ReadDir(outgoing); err != nil || len(entries) != 0 {
			t.Fatalf("staging dir was not removed immediately on post-staging revoke: entries=%v err=%v", entries, err)
		}

		uiCallback()
		status := <-done
		if status != nativeui.EffectCancelled {
			t.Fatalf("post-staging revoke status = %s, want cancelled", status)
		}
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
						// Deliberately pass EffectCompleted to verify revocation forces EffectCancelled.
						answer(nativeui.EffectCompleted)
					}()
				},
			},
		)

		done := make(chan nativeui.EffectStatus, 1)
		sharer(t.Context(), sharing.Request{
			StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(h)},
		}, func(status nativeui.EffectStatus) {
			done <- status
		})

		presentCtx := <-presentCtxCh
		batchDir := <-entered
		if _, err := os.Stat(batchDir); err != nil {
			t.Fatalf("staged batch missing while Present open: %v", err)
		}

		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		if presentCtx.Err() == nil {
			t.Fatal("Present ctx was not cancelled synchronously on Handle.Close()")
		}

		status := <-done
		wg.Wait()
		if status != nativeui.EffectCancelled {
			t.Fatalf("revoke-in-present status = %s, want cancelled", status)
		}
		if _, err := os.Stat(batchDir); !os.IsNotExist(err) {
			t.Fatalf("staging batch survived revoke during Present: %v", err)
		}
	})
}

type fakeProvideStub struct {
	args  shareCOM
	req   shareCOM
	data  shareCOM
	props shareCOM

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
			return 0x80004002 // E_NOINTERFACE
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
	if err != nil {
		t.Fatal(err)
	}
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
			if err != nil {
				t.Fatal(err)
			}
			batchDir := filepath.Join(staged.root.Name(), staged.name)
			if tc.wantRetain {
				t.Cleanup(func() { _ = os.RemoveAll(batchDir) })
			}

			if hr, _, _ := roInitialize.Call(0); int32(hr) < 0 {
				t.Fatalf("initialize STA: %#x", hr)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			offer := &shareFileOffer{
				dir:   staged,
				items: newStorageCollection(&storageIterableSlots, iidStorageIterable, nil),
			}
			s := &windowShare{
				shareSettlement: shareSettlement{owner: hwnd, started: time.Now()},
				ctx:             ctx,
				title:           "Test share",
				offer:           offer,
			}

			stub := &fakeProvideStub{
				args:  shareCOM{vtable: &fakeArgsVTable},
				req:   shareCOM{vtable: &fakeReqVTable},
				data:  shareCOM{vtable: &fakeDataVTable},
				props: shareCOM{vtable: &fakePropsVTable},
				onWatch: func() {
					tc.onClose(s, cancel)
				},
			}
			var pin runtime.Pinner
			pin.Pin(stub)
			defer pin.Unpin()
			activeProvideStub = stub
			defer func() { activeProvideStub = nil }()

			s.provide(&stub.args)

			_, statErr := os.Stat(batchDir)
			if tc.wantRetain {
				if statErr != nil {
					t.Fatalf("completed concurrent provide did not retain staged dir: %v", statErr)
				}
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
