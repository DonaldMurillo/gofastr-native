package desktop

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestGPUBookmarksOmittedWithoutHandlers(t *testing.T) {
	var advertised bool
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			contract, ok := nativeui.RendererContract(ctx)
			advertised = ok && contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileBookmarkOperation) == nativeui.SupportAvailable
			return nativeui.Screen{Title: "Docs", Text: "Home", Actions: []nativeui.Action{{ID: "list", Label: "List"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"list": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "list", ListBookmarks: &files.ListBookmarks{}}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"list": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
				t.Error("continuation ran without bookmark support")
				return nativeui.Result{}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	binding := nativeframe.App{
		Name: "Docs", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	// Chooser present (like Linux portal GPU), but bookmarks handler nil.
	dialogs := fileDialogs{choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
		return "", nativeui.EffectCancelled
	}}
	inline := func(work func() func()) { work()() }
	h := &screensHarness{t: t}
	h.w = newScreensWithFileDialogs(binding, t.TempDir(), inline, nil, dialogs, nil)
	h.refresh()
	if advertised {
		t.Fatal("GPU without bookmark handlers advertised files/v1 bookmarks")
	}
	h.w.controller.Action(0, "list")
	if len(h.w.alerts) == 0 || h.w.alerts[0] != "Persistent document bookmarks are unavailable in this renderer." {
		t.Fatalf("expected unsupported alert, got %v", h.w.alerts)
	}
}

func TestGPUBookmarkReopenCancelStopsTransfer(t *testing.T) {
	const id = "gpu-bookmark-reopen-cancel"
	reopen := &files.ReopenBookmark{BookmarkID: "bm-0123456789abcdef0123456789abcdef", MaxBytes: 64}
	task := filebridge.ClaimImport(id, reopen.MaxBytes, reopen.Accept)
	defer filebridge.Release(id)

	var w *screens
	run := func(work func() func()) {
		if w.presenting == nil || w.presenting.view.Title != "Opening bookmarked file" {
			t.Fatal("reopen progress dialog was not shown")
		}
		w.presenting.answer("cancel", nil)
		work()()
	}
	dialogs := fileDialogs{
		choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) { return "", nativeui.EffectCancelled },
		bookmarks: &bookmarkHandlers{
			reopen: func(_ context.Context, transferID, _, _ string, _ files.ReopenBookmark) nativeui.FileResult {
				if filebridge.Check(transferID) != nil {
					return nativeui.FileResult{Status: nativeui.EffectCancelled}
				}
				return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkActive}
			},
		},
	}
	w = newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), run, nil, dialogs, nil)
	var got nativeui.FileResult
	w.StreamFile(id, nativeui.FileRequest{ReopenBookmark: reopen}, func(res nativeui.FileResult) { got = res })
	w.fileWorkers.Wait()
	if got.Status != nativeui.EffectCancelled || got.GrantStatus != "" || task.TakeImport() != nil || w.presenting != nil {
		t.Fatalf("cancelled reopen result=%+v presenting=%v", got, w.presenting != nil)
	}
}

func TestGPUAsyncBookmarkPickShutdownRollsBack(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var forgotID string
	dialogs := fileDialogs{
		async: true,
		choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			close(entered)
			<-release
			return filepath.Join(t.TempDir(), "late.txt"), nativeui.EffectCompleted
		},
		close: func() { close(release) },
		bookmarks: &bookmarkHandlers{
			canAdd: func(string) bool { return true },
			create: func(context.Context, string, string, files.PickBookmark) nativeui.FileResult {
				return nativeui.FileResult{
					Status:      nativeui.EffectCompleted,
					GrantStatus: files.BookmarkActive,
					Bookmark:    &files.Bookmark{ID: "bm-11112222333344445555666677778888", Name: "late.txt", MediaType: "text/plain", Size: 4},
				}
			},
			forget: func(_ context.Context, _ string, f files.ForgetBookmark) nativeui.FileResult {
				forgotID = f.BookmarkID
				return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkRevoked}
			},
		},
	}
	w := newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), nil, nil, dialogs, nil)
	var got nativeui.FileResult
	err := w.runWindow(context.Background(), func(context.Context, func() View, <-chan struct{}) error {
		w.StreamFile("pick-id", nativeui.FileRequest{PickBookmark: &files.PickBookmark{Title: "Pin", MaxBytes: 64}}, func(res nativeui.FileResult) {
			got = res
		})
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("async chooser did not start")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != nativeui.EffectCancelled || forgotID != "" {
		t.Fatalf("late pick during shutdown: status=%q forgotID=%q", got.Status, forgotID)
	}
	// Verify JSON wire form of cancelled result has no bookmark data.
	raw, _ := json.Marshal(got)
	if string(raw) != `{"status":"cancelled"}` {
		t.Fatalf("unexpected cancelled wire payload: %s", raw)
	}
}

func TestGPUBookmarkPickDroppedOnStopServicesRollsBack(t *testing.T) {
	t.Run("queued completion dropped by stopServices rolls back once", func(t *testing.T) {
		const createdID = "bm-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		created := make(chan struct{})
		var mu sync.Mutex
		var forgot []string
		dialogs := fileDialogs{
			choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
				return filepath.Join(t.TempDir(), "doc.txt"), nativeui.EffectCompleted
			},
			bookmarks: &bookmarkHandlers{
				canAdd: func(string) bool { return true },
				create: func(context.Context, string, string, files.PickBookmark) nativeui.FileResult {
					defer close(created)
					return nativeui.FileResult{
						Status:      nativeui.EffectCompleted,
						GrantStatus: files.BookmarkActive,
						Bookmark:    &files.Bookmark{ID: createdID, Name: "doc.txt", MediaType: "text/plain", Size: 4},
					}
				},
				forget: func(_ context.Context, _ string, f files.ForgetBookmark) nativeui.FileResult {
					mu.Lock()
					forgot = append(forgot, f.BookmarkID)
					mu.Unlock()
					return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkRevoked}
				},
			},
		}
		w := newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), nil, nil, dialogs, nil)
		var got nativeui.FileResult
		var answered atomic.Int32
		w.StreamFile("pick-id", nativeui.FileRequest{PickBookmark: &files.PickBookmark{Title: "Pin", MaxBytes: 64}}, func(res nativeui.FileResult) {
			got = res
			answered.Add(1)
		})
		select {
		case <-created:
		case <-time.After(2 * time.Second):
			t.Fatal("bookmark create worker did not complete")
		}
		// Wait for worker to enqueue completion before stopping without draining frames.
		w.fileWorkers.Wait()
		if err := w.stopServices(); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		gotForgot := append([]string(nil), forgot...)
		mu.Unlock()
		if len(gotForgot) != 1 || gotForgot[0] != createdID {
			t.Fatalf("forgot = %v, want [%s]", gotForgot, createdID)
		}
		if answered.Load() != 1 || got.Status != nativeui.EffectCancelled || got.Bookmark != nil {
			t.Fatalf("answered=%d got=%+v, want single cancelled result without bookmark", answered.Load(), got)
		}
	})

	t.Run("in-flight create racing with stopServices rolls back once", func(t *testing.T) {
		const createdID = "bm-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		entered := make(chan struct{})
		release := make(chan struct{})
		var mu sync.Mutex
		var forgot []string
		dialogs := fileDialogs{
			choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
				return filepath.Join(t.TempDir(), "doc.txt"), nativeui.EffectCompleted
			},
			bookmarks: &bookmarkHandlers{
				canAdd: func(string) bool { return true },
				create: func(context.Context, string, string, files.PickBookmark) nativeui.FileResult {
					close(entered)
					<-release
					return nativeui.FileResult{
						Status:      nativeui.EffectCompleted,
						GrantStatus: files.BookmarkActive,
						Bookmark:    &files.Bookmark{ID: createdID, Name: "doc.txt", MediaType: "text/plain", Size: 4},
					}
				},
				forget: func(_ context.Context, _ string, f files.ForgetBookmark) nativeui.FileResult {
					mu.Lock()
					forgot = append(forgot, f.BookmarkID)
					mu.Unlock()
					return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkRevoked}
				},
			},
		}
		w := newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), nil, nil, dialogs, nil)
		var got nativeui.FileResult
		var answered atomic.Int32
		w.StreamFile("pick-id", nativeui.FileRequest{PickBookmark: &files.PickBookmark{Title: "Pin", MaxBytes: 64}}, func(res nativeui.FileResult) {
			got = res
			answered.Add(1)
		})
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("bookmark create worker did not start")
		}
		stopDone := make(chan error, 1)
		go func() { stopDone <- w.stopServices() }()
		// Wait until stopServices has set stopping before releasing create.
		deadline := time.Now().Add(2 * time.Second)
		for !w.isClosed() && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		close(release)
		select {
		case err := <-stopDone:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("stopServices did not complete")
		}
		mu.Lock()
		gotForgot := append([]string(nil), forgot...)
		mu.Unlock()
		if len(gotForgot) != 1 || gotForgot[0] != createdID {
			t.Fatalf("forgot = %v, want [%s]", gotForgot, createdID)
		}
		if answered.Load() != 1 || got.Status != nativeui.EffectCancelled || got.Bookmark != nil {
			t.Fatalf("answered=%d got=%+v, want single cancelled result without bookmark", answered.Load(), got)
		}
	})

	t.Run("normal delivery does not roll back", func(t *testing.T) {
		const createdID = "bm-cccccccccccccccccccccccccccccccc"
		var forgotCalls atomic.Int32
		dialogs := fileDialogs{
			choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
				return filepath.Join(t.TempDir(), "doc.txt"), nativeui.EffectCompleted
			},
			bookmarks: &bookmarkHandlers{
				canAdd: func(string) bool { return true },
				create: func(context.Context, string, string, files.PickBookmark) nativeui.FileResult {
					return nativeui.FileResult{
						Status:      nativeui.EffectCompleted,
						GrantStatus: files.BookmarkActive,
						Bookmark:    &files.Bookmark{ID: createdID, Name: "doc.txt", MediaType: "text/plain", Size: 4},
					}
				},
				forget: func(_ context.Context, _ string, _ files.ForgetBookmark) nativeui.FileResult {
					forgotCalls.Add(1)
					return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkRevoked}
				},
			},
		}
		w := newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), nil, nil, dialogs, nil)
		var got nativeui.FileResult
		w.StreamFile("pick-id", nativeui.FileRequest{PickBookmark: &files.PickBookmark{Title: "Pin", MaxBytes: 64}}, func(res nativeui.FileResult) {
			got = res
		})
		w.fileWorkers.Wait()
		w.drain()
		if err := w.stopServices(); err != nil {
			t.Fatal(err)
		}
		if got.Status != nativeui.EffectCompleted || got.Bookmark == nil || got.Bookmark.ID != createdID {
			t.Fatalf("normal delivery got = %+v", got)
		}
		if forgotCalls.Load() != 0 {
			t.Fatalf("normal delivery unexpectedly rolled back %d times", forgotCalls.Load())
		}
	})
}
