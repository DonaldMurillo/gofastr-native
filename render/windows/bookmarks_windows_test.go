package windows

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestWindowDocumentBookmarksRestartReopenAndForget(t *testing.T) {
	usePrivateTestDesktop(t)
	docDir, dataDir := t.TempDir(), t.TempDir()
	docPath := filepath.Join(docDir, "notes.txt")
	bigPath := filepath.Join(docDir, "big.txt")
	badExtPath := filepath.Join(docDir, "wrong.bin")
	if err := os.WriteFile(docPath, []byte("initial bookmark text"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bigPath, []byte(strings.Repeat("x", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badExtPath, []byte("bin"), 0o600); err != nil {
		t.Fatal(err)
	}

	var savedID string
	var listed []files.Bookmark
	var reopenedBody string
	var expiredGrant files.BookmarkStatus
	var forgotten bool

	buildApp := func() *nativeui.App {
		app, err := nativeui.New("/",
			nativeui.Route{
				Path: "/",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Docs", Text: "Home", Actions: []nativeui.Action{{ID: "sheet", Label: "Edit"}}}, nil
				},
				Actions: map[string]nativeui.Handle{
					"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
						return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/edit"}}, nil
					},
				},
			},
			nativeui.Route{
				Path: "/edit",
				Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
					contract, ok := nativeui.RendererContract(ctx)
					if !ok || contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileBookmarkOperation) != nativeui.SupportAvailable {
						t.Error("Win32 did not advertise files/v1 bookmarks")
					}
					return nativeui.Screen{
						Title: "Edit",
						Form: &nativeui.Form{Fields: []nativeui.Field{
							{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"},
						}},
						Actions: []nativeui.Action{
							{ID: "pick", Label: "Pick"},
							{ID: "list", Label: "List"},
							{ID: "reopen", Label: "Reopen"},
							{ID: "forget", Label: "Forget"},
						},
					}, nil
				},
				Actions: map[string]nativeui.Handle{
					"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
						return nativeui.Result{Files: &nativeui.FileRequest{
							ID:           "pick",
							PickBookmark: &files.PickBookmark{Title: "Pin note", Extensions: []string{".txt"}, MaxBytes: 64},
						}}, nil
					},
					"list": func(context.Context, nativeui.Request) (nativeui.Result, error) {
						return nativeui.Result{Files: &nativeui.FileRequest{
							ID:            "list",
							ListBookmarks: &files.ListBookmarks{},
						}}, nil
					},
					"reopen": func(context.Context, nativeui.Request) (nativeui.Result, error) {
						return nativeui.Result{Files: &nativeui.FileRequest{
							ID:             "reopen",
							ReopenBookmark: &files.ReopenBookmark{BookmarkID: savedID, MaxBytes: 64},
						}}, nil
					},
					"forget": func(context.Context, nativeui.Request) (nativeui.Result, error) {
						return nativeui.Result{Files: &nativeui.FileRequest{
							ID:             "forget",
							ForgetBookmark: &files.ForgetBookmark{BookmarkID: savedID},
						}}, nil
					},
				},
				Files: map[string]nativeui.FileRespond{
					"pick": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
						savedID = result.Bookmark.ID
						return nativeui.Result{Announcement: "Pinned"}, nil
					},
					"list": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
						listed = result.Bookmarks
						return nativeui.Result{Announcement: "Listed"}, nil
					},
					"reopen": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
						if result.Status != nativeui.EffectCompleted {
							expiredGrant = result.GrantStatus
							return nativeui.Result{Announcement: "Grant ended"}, nil
						}
						defer result.Handle.Close()
						r, err := result.Handle.Open()
						if err != nil {
							return nativeui.Result{}, err
						}
						data, err := io.ReadAll(r)
						_ = r.Close()
						if err != nil {
							return nativeui.Result{}, err
						}
						reopenedBody = string(data)
						return nativeui.Result{Announcement: "Reopened"}, nil
					},
					"forget": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
						forgotten = result.GrantStatus == files.BookmarkRevoked
						return nativeui.Result{Announcement: "Forgotten"}, nil
					},
				},
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return app
	}

	openSession := func() (*window, *window, uintptr) {
		app := buildApp()
		backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		binding := App{
			Name: "Docs", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
			Command: func(payload string) (string, error) {
				var cmd nativeui.Command
				if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
					return "", err
				}
				if cmd.Kind == "file-result" {
					lower := strings.ToLower(payload)
					if strings.Contains(lower, strings.ToLower(docDir)) || strings.Contains(lower, strings.ToLower(dataDir)) || strings.Contains(payload, `\\`) {
						t.Errorf("OS path leaked on wire: %s", payload)
					}
				}
				return backend.CommandJSON(context.Background(), payload)
			},
		}
		w := newStreamWindow(t, binding)
		w.controller = nativeframe.NewController(renderer, binding, &fileWindow{window: w, dataDir: dataDir}, w.runner)
		w.update()
		w.controller.Start(dataDir)
		pump(t, w)
		w.controller.Action(0, "sheet")
		pump(t, w)
		sheet := w.sheet
		if sheet == nil {
			t.Fatal("editor sheet did not open")
		}
		body := control(t, sheet.panes[0], "body")
		setText(body, "unsaved draft")
		setFocus.Call(body)
		return w, sheet, body
	}

	// Session 1: pick (cancel, oversized, bad extension, valid) and list.
	w1, sheet1, body1 := openSession()
	pickAttempt := 0
	w1.chooseFile = func(owner uintptr, request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		pickAttempt++
		if owner != sheet1.hwnd || request.PickBookmark == nil {
			t.Errorf("unexpected pick owner or request: %#x %+v", owner, request)
		}
		setFocus.Call(owner)
		switch pickAttempt {
		case 1:
			return "", nativeui.EffectCancelled
		case 2:
			return bigPath, nativeui.EffectCompleted
		case 3:
			return badExtPath, nativeui.EffectCompleted
		default:
			return docPath, nativeui.EffectCompleted
		}
	}
	for range 4 {
		sheet1.acting().Action(1, "pick")
		pump(t, w1)
		state, _ := w1.controller.State(1)
		if !state.Dirty || state.Values["body"] != "unsaved draft" || focused() != body1 {
			t.Fatalf("pick changed draft or focus: %+v focus=%#x want=%#x", state, focused(), body1)
		}
	}
	if savedID == "" {
		t.Fatal("bookmark was not created")
	}
	sheet1.acting().Action(1, "list")
	pump(t, w1)
	if len(listed) != 1 || listed[0].ID != savedID || listed[0].Status != files.BookmarkActive {
		t.Fatalf("session 1 list = %+v", listed)
	}

	// Close session 1, update file in-place, and restart into a brand new Runtime + Win32 window.
	w1.close()
	if err := os.WriteFile(docPath, []byte("updated across restart"), 0o600); err != nil {
		t.Fatal(err)
	}
	w2, sheet2, body2 := openSession()
	sheet2.acting().Action(1, "reopen")
	pump(t, w2)
	if reopenedBody != "updated across restart" {
		t.Fatalf("reopenedBody = %q, want %q", reopenedBody, "updated across restart")
	}
	if state, _ := w2.controller.State(1); !state.Dirty || state.Values["body"] != "unsaved draft" || focused() != body2 {
		t.Fatalf("reopen changed draft or focus: %+v focus=%#x want=%#x", state, focused(), body2)
	}

	// Delete file -> reopen reports expired and prunes entry.
	if err := os.Remove(docPath); err != nil {
		t.Fatal(err)
	}
	sheet2.acting().Action(1, "reopen")
	pump(t, w2)
	if expiredGrant != files.BookmarkExpired {
		t.Fatalf("expiredGrant = %q, want %q", expiredGrant, files.BookmarkExpired)
	}

	// Pick another file and explicitly forget it.
	doc2 := filepath.Join(docDir, "second.txt")
	if err := os.WriteFile(doc2, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	w2.chooseFile = func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus) {
		return doc2, nativeui.EffectCompleted
	}
	sheet2.acting().Action(1, "pick")
	pump(t, w2)
	sheet2.acting().Action(1, "forget")
	pump(t, w2)
	if !forgotten {
		t.Fatal("forget did not settle with revoked status")
	}
	// Only document_bookmarks.json should remain in dataDir (no leaked scratch snapshots).
	entries, err := os.ReadDir(dataDir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "document_bookmarks.json" {
		t.Fatalf("unexpected files in dataDir: %v (%v)", entries, err)
	}
}

func TestWindowBookmarkPickOwnerDestroyedStoresNothing(t *testing.T) {
	usePrivateTestDesktop(t)
	w := newStreamWindow(t, App{Name: "Docs"})
	docPath := filepath.Join(t.TempDir(), "doc.txt")
	dataDir := t.TempDir()
	if err := os.WriteFile(docPath, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.chooseFile = func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus) {
		w.destroy()
		return docPath, nativeui.EffectCompleted
	}
	adapter := &fileWindow{window: w, dataDir: dataDir}
	adapter.StreamFile(t.Name(), nativeui.FileRequest{
		PickBookmark: &files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64},
	}, func(nativeui.FileResult) {
		t.Error("destroyed window received a bookmark result")
	})
	listed := winhost.ListBookmarks(context.Background(), dataDir)
	if listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 0 {
		t.Fatalf("destroyed owner stored a bookmark: %+v", listed)
	}
}

func TestWindowBookmarkReopenCancelStopsTransfer(t *testing.T) {
	usePrivateTestDesktop(t)
	w := newStreamWindow(t, App{Name: "Docs"})
	dataDir := t.TempDir()
	docPath := filepath.Join(t.TempDir(), "doc.txt")
	if err := os.WriteFile(docPath, []byte("hello world"), 0o600); err != nil {
		t.Fatal(err)
	}
	created := winhost.CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64})
	if created.Status != nativeui.EffectCompleted || created.Bookmark == nil {
		t.Fatalf("CreateBookmark = %+v", created)
	}
	reopen := &files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 64}
	id := t.Name()
	cancelled := make(chan struct{})
	transfer := filebridge.ClaimImport(id, reopen.MaxBytes, func(name, mediaType string) error {
		select {
		case <-cancelled:
		default:
			w.post(func() {
				cancelStreamPopup(t, w, id)
				close(cancelled)
			})
			select {
			case <-cancelled:
			case <-time.After(5 * time.Second):
				t.Error("reopen dialog did not receive Cancel")
			}
		}
		return reopen.Accept(name, mediaType)
	})
	defer filebridge.Release(id)
	adapter := &fileWindow{window: w, dataDir: dataDir}
	var got nativeui.FileResult
	adapter.StreamFile(id, nativeui.FileRequest{ReopenBookmark: reopen}, func(result nativeui.FileResult) {
		got = result
	})
	if got.Status != nativeui.EffectCancelled || got.GrantStatus != "" || transfer.TakeImport() != nil || filebridge.Check(id) == nil {
		t.Fatalf("cancelled reopen left a live transfer or bad result: %+v", got)
	}
}

func TestWindowBookmarkPickDestroyedBeforeDrainRollsBackOnDisk(t *testing.T) {
	usePrivateTestDesktop(t)
	w := newStreamWindow(t, App{Name: "Docs"})
	docPath := filepath.Join(t.TempDir(), "orphan.txt")
	dataDir := t.TempDir()
	if err := os.WriteFile(docPath, []byte("orphan"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.chooseFile = func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus) {
		return docPath, nativeui.EffectCompleted
	}
	answered := false
	adapter := &fileWindow{window: w, dataDir: dataDir}
	adapter.StreamFile(t.Name(), nativeui.FileRequest{
		PickBookmark: &files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64},
	}, func(nativeui.FileResult) {
		answered = true
	})

	// Wait deterministically until CreateBookmark has persisted the bookmark and queued the completion callback.
	w.fileWorkers.Wait()
	w.work.Lock()
	queued := len(w.work.queue)
	w.work.Unlock()
	if queued == 0 {
		t.Fatal("expected queued bookmark completion callback before destroy")
	}
	if listed := winhost.ListBookmarks(context.Background(), dataDir); listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 {
		t.Fatalf("expected persisted bookmark before destroy, got %+v", listed)
	}

	// Destroy the window without pumping wmWork; queued completion must roll back on disk.
	w.destroy()
	if answered {
		t.Fatal("destroyed window unexpectedly delivered bookmark completion")
	}
	if listed := winhost.ListBookmarks(context.Background(), dataDir); listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 0 {
		t.Fatalf("orphaned bookmark survived Win32 destroy: %+v", listed)
	}
}

func TestWindowBookmarkPickClosingDrainRollsBackOnDisk(t *testing.T) {
	usePrivateTestDesktop(t)
	w := newStreamWindow(t, App{Name: "Docs"})
	docPath := filepath.Join(t.TempDir(), "closing.txt")
	dataDir := t.TempDir()
	if err := os.WriteFile(docPath, []byte("closing"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.chooseFile = func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus) {
		return docPath, nativeui.EffectCompleted
	}
	answered := false
	adapter := &fileWindow{window: w, dataDir: dataDir}
	adapter.StreamFile(t.Name(), nativeui.FileRequest{
		PickBookmark: &files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64},
	}, func(nativeui.FileResult) {
		answered = true
	})

	w.fileWorkers.Wait()
	if listed := winhost.ListBookmarks(context.Background(), dataDir); listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 {
		t.Fatalf("expected persisted bookmark before closing drain, got %+v", listed)
	}

	// Simulate w.close() setting w.closing=true before wmWork runs w.drain().
	w.closing = true
	w.drain()
	w.destroy()
	if answered {
		t.Fatal("closing window unexpectedly delivered bookmark completion")
	}
	if listed := winhost.ListBookmarks(context.Background(), dataDir); listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 0 {
		t.Fatalf("orphaned bookmark survived Win32 closing drain: %+v", listed)
	}
}

func TestWindowPostCancelableAfterCloseRunsCancel(t *testing.T) {
	w := &window{}
	w.work.closed = true
	applyRan := false
	cancelRan := false
	w.postCancelable(func() { applyRan = true }, func() { cancelRan = true })
	if applyRan || !cancelRan {
		t.Fatalf("postCancelable after close: applyRan=%v cancelRan=%v, want false/true", applyRan, cancelRan)
	}
}
