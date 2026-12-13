//go:build windows

package desktop

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
)

func TestGPUWindowDocumentBookmarksRestartReopenAndForget(t *testing.T) {
	docDir, dataDir := t.TempDir(), t.TempDir()
	docPath := filepath.Join(docDir, "report.txt")
	if err := os.WriteFile(docPath, []byte("gpu initial content"), 0o600); err != nil {
		t.Fatal(err)
	}

	var savedID string
	var listed []files.Bookmark
	var reopenedBody string
	var expiredStatus files.BookmarkStatus
	var forgotten bool

	buildApp := func() *nativeui.App {
		app, err := nativeui.New("/", nativeui.Route{
			Path: "/",
			Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
				contract, ok := nativeui.RendererContract(ctx)
				if !ok || contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileBookmarkOperation) != nativeui.SupportAvailable ||
					contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileStreamOperation) != nativeui.SupportAvailable {
					t.Fatalf("Windows GPU did not advertise files/v1 bookmarks: %+v", contract)
				}
				return nativeui.Screen{
					Title: "Docs",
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
						PickBookmark: &files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 128},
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
						ReopenBookmark: &files.ReopenBookmark{BookmarkID: savedID, MaxBytes: 128},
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
						expiredStatus = result.GrantStatus
						return nativeui.Result{Announcement: "Expired"}, nil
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
		})
		if err != nil {
			t.Fatal(err)
		}
		return app
	}

	openSession := func(selected string) *screensHarness {
		app := buildApp()
		backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		binding := nativeframe.App{
			Name: "Docs", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
			Command: func(payload string) (string, error) {
				var cmd nativeui.Command
				if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
					t.Fatal(err)
				}
				if cmd.Kind == "file-result" {
					lower := strings.ToLower(payload)
					if strings.Contains(lower, strings.ToLower(docDir)) || strings.Contains(lower, strings.ToLower(dataDir)) || strings.Contains(payload, `\\`) {
						t.Fatalf("OS path leaked on GPU wire: %s", payload)
					}
				}
				return backend.CommandJSON(context.Background(), payload)
			},
		}
		dialogs := platformFileDialogs(context.Background())
		if dialogs.choose == nil || dialogs.bookmarks == nil {
			t.Fatal("Windows GPU file dialogs did not wire bookmark handlers")
		}
		dialogs.choose = func(req nativeui.FileRequest) (string, nativeui.EffectStatus) {
			if req.PickBookmark == nil {
				t.Fatalf("unexpected non-bookmark choose: %+v", req)
			}
			if selected == "" {
				return "", nativeui.EffectCancelled
			}
			return selected, nativeui.EffectCompleted
		}
		inline := func(work func() func()) { work()() }
		h := &screensHarness{t: t}
		h.w = newScreensWithFileDialogs(binding, dataDir, inline, nil, dialogs, nil)
		t.Cleanup(func() { _ = h.w.controller.Shutdown() })
		h.refresh()
		h.typeInto("pane0-field-body", "unsaved draft")
		if !h.s.request("pane0-field-body") {
			t.Fatal("could not focus editor field")
		}
		return h
	}

	// Session 1: pick and list.
	h1 := openSession(docPath)
	h1.w.controller.Action(0, "pick")
	h1.refresh()
	if savedID == "" {
		t.Fatal("GPU pick did not create a bookmark")
	}
	h1.w.controller.Action(0, "list")
	h1.refresh()
	if len(listed) != 1 || listed[0].ID != savedID || listed[0].Status != files.BookmarkActive {
		t.Fatalf("GPU list = %+v", listed)
	}
	if state, _ := h1.w.controller.State(0); !state.Dirty || state.Values["body"] != "unsaved draft" || h1.s.focus != "pane0-field-body" {
		t.Fatalf("session 1 disturbed editor: %+v focus=%q", state, h1.s.focus)
	}

	// Update file in-place and restart into a brand new Runtime + GPU window.
	if err := os.WriteFile(docPath, []byte("gpu updated across restart"), 0o600); err != nil {
		t.Fatal(err)
	}
	h2 := openSession("")
	h2.w.controller.Action(0, "reopen")
	h2.refresh()
	if reopenedBody != "gpu updated across restart" {
		t.Fatalf("reopenedBody = %q", reopenedBody)
	}
	if state, _ := h2.w.controller.State(0); !state.Dirty || state.Values["body"] != "unsaved draft" || h2.s.focus != "pane0-field-body" {
		t.Fatalf("session 2 reopen disturbed editor: %+v focus=%q", state, h2.s.focus)
	}

	// Delete file -> list reports expired, reopen reports expired and prunes entry.
	if err := os.Remove(docPath); err != nil {
		t.Fatal(err)
	}
	h2.w.controller.Action(0, "list")
	h2.refresh()
	if len(listed) != 1 || listed[0].Status != files.BookmarkExpired {
		t.Fatalf("GPU list after delete = %+v", listed)
	}
	h2.w.controller.Action(0, "reopen")
	h2.refresh()
	if expiredStatus != files.BookmarkExpired {
		t.Fatalf("expiredStatus = %q, want %q", expiredStatus, files.BookmarkExpired)
	}

	// Forget idempotently settles revoked.
	h2.w.controller.Action(0, "forget")
	h2.refresh()
	if !forgotten {
		t.Fatal("GPU forget did not report revoked")
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "document_bookmarks.json" {
		t.Fatalf("unexpected files left in dataDir: %v (%v)", entries, err)
	}
}

func TestGPUWindowBookmarkPickShutdownLeavesZeroOrphanedBookmarks(t *testing.T) {
	t.Run("primary GPU window close before drain removes persisted bookmark", func(t *testing.T) {
		dataDir, docDir := t.TempDir(), t.TempDir()
		docPath := filepath.Join(docDir, "orphan.txt")
		if err := os.WriteFile(docPath, []byte("orphan"), 0o600); err != nil {
			t.Fatal(err)
		}
		dialogs := platformFileDialogs(context.Background())
		dialogs.choose = func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			return docPath, nativeui.EffectCompleted
		}
		w := newScreensWithFileDialogs(nativeframe.App{}, dataDir, nil, nil, dialogs, nil)
		var got nativeui.FileResult
		w.StreamFile("pick-primary", nativeui.FileRequest{
			PickBookmark: &files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64},
		}, func(res nativeui.FileResult) {
			got = res
		})
		// Wait until winhost.CreateBookmark has persisted the entry and queued the callback.
		w.fileWorkers.Wait()
		if listed := winhost.ListBookmarks(context.Background(), dataDir); listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 {
			t.Fatalf("expected persisted bookmark before shutdown, got %+v", listed)
		}
		// Close without draining posted callbacks.
		if err := w.stopServices(); err != nil {
			t.Fatal(err)
		}
		if got.Status != nativeui.EffectCancelled || got.Bookmark != nil {
			t.Fatalf("shutdown pick result = %+v, want cancelled", got)
		}
		if listed := winhost.ListBookmarks(context.Background(), dataDir); listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 0 {
			t.Fatalf("orphaned bookmark survived primary GPU stopServices: %+v", listed)
		}
	})

	t.Run("secondary GPU window close before drain removes persisted bookmark", func(t *testing.T) {
		dataDir, docDir := t.TempDir(), t.TempDir()
		docPath := filepath.Join(docDir, "sec-orphan.txt")
		if err := os.WriteFile(docPath, []byte("sec-orphan"), 0o600); err != nil {
			t.Fatal(err)
		}
		f := newGPUSecondaryFixture(t)
		host, err := newWindowsGPUHostWithOptions(context.Background(), f.app, dataDir, windowsGPUHostOptions{
			runMain:   func(fn func()) { fn() },
			hideMain:  func() {},
			setFPS:    func(ebiten.FPSModeType) {},
			wake:      func() {},
			newWindow: newFakeSecondaryWindow,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = host.finish() })
		host.openSecondary(host.primaryScreens, "/draft")
		if len(host.secondary) != 1 {
			t.Fatalf("secondary count = %d, want 1", len(host.secondary))
		}
		sec := host.secondary[0]
		sec.screens.fileDialogs.choose = func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			return docPath, nativeui.EffectCompleted
		}
		var got nativeui.FileResult
		sec.screens.StreamFile("pick-secondary", nativeui.FileRequest{
			PickBookmark: &files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64},
		}, func(res nativeui.FileResult) {
			got = res
		})
		sec.screens.fileWorkers.Wait()
		if listed := winhost.ListBookmarks(context.Background(), dataDir); listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 {
			t.Fatalf("expected persisted bookmark before secondary close, got %+v", listed)
		}
		host.closeSecondary(sec)
		if got.Status != nativeui.EffectCancelled || got.Bookmark != nil {
			t.Fatalf("secondary close pick result = %+v, want cancelled", got)
		}
		if listed := winhost.ListBookmarks(context.Background(), dataDir); listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 0 {
			t.Fatalf("orphaned bookmark survived secondary GPU close: %+v", listed)
		}
	})
}
