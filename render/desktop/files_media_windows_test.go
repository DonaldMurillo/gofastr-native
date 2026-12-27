package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture/shelldrop"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
)

func TestGPUWindowMultiFileImport(t *testing.T) {
	hwnd := openPrivateGPUWindow(t)
	input, dir := t.TempDir(), t.TempDir()
	names, bodies := []string{"second.txt", "first.txt"}, []string{"two", "one"}
	paths := make([]string, len(names))
	for i, name := range names {
		paths[i] = filepath.Join(input, name)
		mustErr(t, os.WriteFile(paths[i], []byte(bodies[i]), 0o600))
	}
	pick := files.MultiPick{Title: "Open files", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 6}
	var snapshots []*files.Handle
	var continuations int
	defer func() {
		for _, handle := range snapshots {
			handle.Close()
		}
	}()
	app, err := nativeui.New("/", nativeui.Route{Path: "/",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			contract, ok := nativeui.RendererContract(ctx)
			mustErrIf(t, !ok || contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileMultiImportOperation) != nativeui.SupportAvailable ||
				contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileStreamOperation) != nativeui.SupportAvailable,
				"GPU file operations are missing: %+v", contract)
			return nativeui.Screen{Title: "Files", Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"},
			}}, Actions: []nativeui.Action{{ID: "import", Label: "Import files", Icon: nativeui.IconFile}}}, nil
		},
		Actions: map[string]nativeui.Handle{"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Files: &nativeui.FileRequest{ID: "import", MultiPick: &pick}}, nil
		}},
		Files: map[string]nativeui.FileRespond{"import": func(_ context.Context, request nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
			continuations++
			if request.Values["body"] != "unsaved draft" || result.Status != nativeui.EffectCompleted {
				t.Fatalf("continuation received draft %q and status %q", request.Values["body"], result.Status)
			}
			snapshots = result.Handles
			return nativeui.Result{Announcement: "Imported files"}, nil
		}},
	})
	mustErr(t, err)
	backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	var outcomes []nativeui.EffectStatus
	binding := nativeframe.App{Name: "Files", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &cmd))
			if cmd.Kind == "file-result" {
				outcomes = append(outcomes, cmd.FileResult.Status)
				mustErrIf(t, cmd.FileID == "" || cmd.FileResult.File != nil || strings.Contains(payload, ".txt"), "file result must carry only the status and ticket: %s", payload)
			}
			return backend.CommandJSON(context.Background(), payload)
		},
	}
	h := &screensHarness{t: t}
	var worker func() func()
	run := func(work func() func()) {
		if h.w.presenting != nil {
			worker = work
			return
		}
		work()()
	}
	dialogs := platformFileDialogs(context.Background())
	mustErrIf(t, dialogs.choose == nil || dialogs.chooseMultiple == nil, "native Windows file pickers are unavailable")
	attempt := 0
	dialogs.choose = func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
		t.Fatal("multi-file import used the single-file picker")
		return "", nativeui.EffectFailed
	}
	dialogs.chooseMultiple = func(id string, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
		return chooseMultiImport(hwnd, id, request, func(owner uintptr, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
			focused, _, _ := user32.NewProc("GetFocus").Call()
			mustErrIf(t, owner != hwnd || focused != hwnd, "Open did not use the active GPU window")
			got := request.MultiPick
			mustErrIf(t, got == nil || got.MaxFiles != pick.MaxFiles || got.MaxBytes != pick.MaxBytes || got.MaxTotalBytes != pick.MaxTotalBytes ||
				got.Title != pick.Title || !slices.Equal(got.Extensions, pick.Extensions),
				"chooser received %+v", request)
			switch attempt {
			case 0:
				return nil, nativeui.EffectCancelled
			case 1:
				return []string{paths[0], filepath.Join(input, "missing.txt")}, nativeui.EffectCompleted
			default:
				return paths, nativeui.EffectCompleted
			}
		})
	}
	h.w = newScreensWithFileDialogs(binding, dir, run, nil, dialogs, nil)
	t.Cleanup(func() { _ = h.w.controller.Shutdown() })
	h.refresh()
	const field = "pane0-field-body"
	h.typeInto(field, "unsaved draft")
	mustErrIf(t, !h.s.request(field), "could not focus the editor")
	want := []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectFailed, nativeui.EffectCancelled, nativeui.EffectCompleted}
	for attempt = range want {
		h.press("pane0-do-import")
		if attempt == 0 {
			mustErrIf(t, worker != nil || h.w.presenting != nil, "dismissing Open started a copy")
		} else {
			mustErrIf(t, worker == nil || h.w.presenting == nil || h.w.presenting.view.Title != "Importing files", "selection did not open the copy dialog")
			done := worker()
			worker = nil
			if attempt == 1 {
				checkGPUImportSnapshots(t, dir, 1)
			}
			if attempt == 2 {
				h.press("present-choice-0")
			}
			done()
			h.refresh()
		}
		if !slices.Equal(outcomes, want[:attempt+1]) || h.w.presenting != nil || h.w.controller.Busy() {
			t.Fatalf("after pick %d, results %v, copy dialog %t, controller busy %t", attempt, outcomes, h.w.presenting != nil, h.w.controller.Busy())
		}
		if state, _ := h.w.controller.State(0); !state.Dirty || state.Values["body"] != "unsaved draft" || h.s.focus != field {
			t.Fatalf("pick %d changed the editor: %+v, focus %q", attempt, state, h.s.focus)
		}
		if attempt < len(want)-1 {
			mustErrIf(t, continuations != 0, "an unsuccessful batch reached the continuation")
			checkGPUImportSnapshots(t, dir, 0)
		}
	}
	mustErrIf(t, continuations != 1 || len(snapshots) != len(names), "got %d continuations and %d handles", continuations, len(snapshots))
	for i, handle := range snapshots {
		mustErr(t, os.Remove(paths[i]))
		if info := handle.Info(); info.Name != names[i] || info.Size != int64(len(bodies[i])) {
			t.Fatalf("snapshot %d metadata: %+v", i, info)
		}
		reader, err := handle.Open()
		mustErr(t, err)
		body, err := io.ReadAll(reader)
		reader.Close()
		mustErrIf(t, err != nil || string(body) != bodies[i], "snapshot %d bytes: %q, %v", i, body, err)
		handle.Close()
	}
	checkGPUImportSnapshots(t, dir, 0)
}

func TestGPUWindowMultiFileImportReleasesDestroyedOwner(t *testing.T) {
	for _, phase := range []string{"in Open", "after copy", "before settlement"} {
		t.Run(phase, func(t *testing.T) {
			hwnd := openPrivateGPUWindow(t)
			input, dir := t.TempDir(), t.TempDir()
			path := filepath.Join(input, "file.txt")
			mustErr(t, os.WriteFile(path, []byte("text"), 0o600))
			pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
			id := t.Name()
			transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
			defer filebridge.Release(id)
			destroy := func() {
				t.Helper()
				if ok, _, err := destroyWindow.Call(hwnd); ok == 0 {
					t.Fatal(err)
				}
			}
			dialogs := fileDialogs{chooseMultiple: func(id string, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
				return chooseMultiImport(hwnd, id, request, func(uintptr, nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
					if phase == "in Open" {
						destroy()
					}
					return []string{path}, nativeui.EffectCompleted
				})
			}}
			run := func(work func() func()) {
				mustErrIf(t, phase == "in Open", "the destroyed chooser owner started a copy")
				done := work()
				checkGPUImportSnapshots(t, dir, 1)
				if phase == "after copy" {
					destroy()
				}
				done()
			}
			w := newScreensWithFileDialogs(nativeframe.App{}, dir, run, nil, dialogs, nil)
			var statuses []nativeui.EffectStatus
			w.StreamFile(id, nativeui.FileRequest{MultiPick: pick}, func(result nativeui.FileResult) { statuses = append(statuses, result.Status) })
			want := nativeui.EffectCancelled
			if phase == "before settlement" {
				destroy()
				want = nativeui.EffectCompleted
			}
			mustErrIf(t, !slices.Equal(statuses, []nativeui.EffectStatus{want}) || filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil,
				"owner destruction left a live batch or bad result: %v", statuses)
			if _, tracked := multiFileOwners.ticket(hwnd); tracked {
				t.Fatal("destroyed owner is still tracked")
			}
			checkGPUImportSnapshots(t, dir, 0)
		})
	}
}

func TestGPUWindowMultiFileImportOwnerKeepsLatestTicket(t *testing.T) {
	hwnd := openPrivateGPUWindow(t)
	pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
	first, second := t.Name()+"-first", t.Name()+"-second"
	for _, id := range []string{first, second} {
		filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
	}
	opens := 0
	choose := func(owner uintptr, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
		opens++
		mustErrIf(t, owner != hwnd || request.MultiPick != pick, "Open received owner %#x and %+v", owner, request)
		return nil, nativeui.EffectCancelled
	}
	if _, status := chooseMultiImport(0, first, nativeui.FileRequest{MultiPick: pick}, choose); status != nativeui.EffectFailed || opens != 0 {
		t.Fatalf("a missing window returned %q after %d opens", status, opens)
	}
	for _, step := range []struct {
		id                    string
		firstLive, secondLive bool
	}{
		{first, true, true},
		{first, true, true},
		{second, false, true},
	} {
		chooseMultiImport(hwnd, step.id, nativeui.FileRequest{MultiPick: pick}, choose)
		if owner, _ := multiFileOwners.ticket(hwnd); owner != step.id {
			t.Fatalf("window tracks %v, want %q", owner, step.id)
		}
		if live := filebridge.Check(first) == nil; live != step.firstLive {
			t.Fatalf("after opening %q the first ticket is live %t", step.id, live)
		}
		if live := filebridge.Check(second) == nil; live != step.secondLive {
			t.Fatalf("after opening %q the second ticket is live %t", step.id, live)
		}
	}
	if ok, _, err := destroyWindow.Call(hwnd); ok == 0 {
		t.Fatal(err)
	}
	if _, tracked := multiFileOwners.ticket(hwnd); tracked || filebridge.Check(second) == nil || opens != 3 {
		t.Fatalf("destroying the window left tracked %t, second live %t, opens %d", tracked, filebridge.Check(second) == nil, opens)
	}
}

func TestUIAClosePreservesMultiFileOwnerSubclass(t *testing.T) {
	hwnd := openPrivateGPUWindow(t)
	provider, err := accAttachProvider(hwnd, accActions{})
	if err != nil {
		t.Skipf("UI Automation provider unavailable: %v", err)
	}
	pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
	id := t.Name()
	filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
	defer filebridge.Release(id)
	_, status := chooseMultiImport(hwnd, id, nativeui.FileRequest{MultiPick: pick}, func(uintptr, nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
		return nil, nativeui.EffectCancelled
	})
	mustErrIf(t, status != nativeui.EffectCancelled, "chooseMultiImport status = %q, want %q", status, nativeui.EffectCancelled)
	if ticket, tracked := multiFileOwners.ticket(hwnd); !tracked || ticket != id || filebridge.Check(id) != nil {
		t.Fatalf("multi-file owner not tracked before UIA close: tracked=%v ticket=%q check=%v", tracked, ticket, filebridge.Check(id))
	}
	provider.Close()
	if ok, _, err := destroyWindow.Call(hwnd); ok == 0 {
		t.Fatal(err)
	}
	if _, tracked := multiFileOwners.ticket(hwnd); tracked {
		t.Fatal("multiFileOwnerProc missed WM_DESTROY after UIA Close; owner remained tracked")
	}
	mustErrIf(t, filebridge.Check(id) == nil, "multiFileOwnerProc missed WM_DESTROY after UIA Close; filebridge ticket remained live")
}

func checkGPUImportSnapshots(t *testing.T, dir string, want int) {
	t.Helper()
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != want {
		t.Fatalf("scratch directory contains %d entries, want %d: %v", len(entries), want, err)
	}
}

func TestGPUWindowDocumentBookmarksRestartReopenAndForget(t *testing.T) {
	docDir, dataDir := t.TempDir(), t.TempDir()
	docPath := filepath.Join(docDir, "report.txt")
	mustErr(t, os.WriteFile(docPath, []byte("gpu initial content"), 0o600))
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
				mustErrIf(t, !ok || contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileBookmarkOperation) != nativeui.SupportAvailable ||
					contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileStreamOperation) != nativeui.SupportAvailable,
					"Windows GPU did not advertise files/v1 bookmarks: %+v", contract)
				return nativeui.Screen{
					Title: "Docs",
					Form: &nativeui.Form{Fields: []nativeui.Field{
						{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"},
					}},
					Actions: []nativeui.Action{{ID: "pick", Label: "Pick"}, {ID: "list", Label: "List"}, {ID: "reopen", Label: "Reopen"}, {ID: "forget", Label: "Forget"}},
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
		mustErr(t, err)
		return app
	}
	openSession := func(selected string) *screensHarness {
		app := buildApp()
		backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
		mustErr(t, err)
		binding := nativeframe.App{
			Name: "Docs", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
			Command: func(payload string) (string, error) {
				var cmd nativeui.Command
				mustErr(t, json.Unmarshal([]byte(payload), &cmd))
				if cmd.Kind == "file-result" {
					lower := strings.ToLower(payload)
					mustErrIf(t, strings.Contains(lower, strings.ToLower(docDir)) || strings.Contains(lower, strings.ToLower(dataDir)) || strings.Contains(payload, `\\`),
						"OS path leaked on GPU wire: %s", payload)
				}
				return backend.CommandJSON(context.Background(), payload)
			},
		}
		dialogs := platformFileDialogs(context.Background())
		mustErrIf(t, dialogs.choose == nil || dialogs.bookmarks == nil, "Windows GPU file dialogs did not wire bookmark handlers")
		dialogs.choose = func(req nativeui.FileRequest) (string, nativeui.EffectStatus) {
			mustErrIf(t, req.PickBookmark == nil, "unexpected non-bookmark choose: %+v", req)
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
		mustErrIf(t, !h.s.request("pane0-field-body"), "could not focus editor field")
		return h
	}
	h1 := openSession(docPath)
	h1.w.controller.Action(0, "pick")
	h1.refresh()
	mustErrIf(t, savedID == "", "GPU pick did not create a bookmark")
	h1.w.controller.Action(0, "list")
	h1.refresh()
	mustErrIf(t, len(listed) != 1 || listed[0].ID != savedID || listed[0].Status != files.BookmarkActive, "GPU list = %+v", listed)
	if state, _ := h1.w.controller.State(0); !state.Dirty || state.Values["body"] != "unsaved draft" || h1.s.focus != "pane0-field-body" {
		t.Fatalf("session 1 disturbed editor: %+v focus=%q", state, h1.s.focus)
	}
	mustErr(t, os.WriteFile(docPath, []byte("gpu updated across restart"), 0o600))
	h2 := openSession("")
	h2.w.controller.Action(0, "reopen")
	h2.refresh()
	mustErrIf(t, reopenedBody != "gpu updated across restart", "reopenedBody = %q", reopenedBody)
	if state, _ := h2.w.controller.State(0); !state.Dirty || state.Values["body"] != "unsaved draft" || h2.s.focus != "pane0-field-body" {
		t.Fatalf("session 2 reopen disturbed editor: %+v focus=%q", state, h2.s.focus)
	}
	mustErr(t, os.Remove(docPath))
	h2.w.controller.Action(0, "list")
	h2.refresh()
	mustErrIf(t, len(listed) != 1 || listed[0].Status != files.BookmarkExpired, "GPU list after delete = %+v", listed)
	h2.w.controller.Action(0, "reopen")
	h2.refresh()
	mustErrIf(t, expiredStatus != files.BookmarkExpired, "expiredStatus = %q, want %q", expiredStatus, files.BookmarkExpired)
	h2.w.controller.Action(0, "forget")
	h2.refresh()
	mustErrIf(t, !forgotten, "GPU forget did not report revoked")
	entries, err := os.ReadDir(dataDir)
	mustErrIf(t, err != nil || len(entries) != 1 || entries[0].Name() != "document_bookmarks.json", "unexpected files left in dataDir: %v (%v)", entries, err)
}

func TestGPUWindowBookmarkPickShutdownLeavesZeroOrphanedBookmarks(t *testing.T) {
	t.Run("primary GPU window close before drain removes persisted bookmark", func(t *testing.T) {
		dataDir, docDir := t.TempDir(), t.TempDir()
		docPath := filepath.Join(docDir, "orphan.txt")
		mustErr(t, os.WriteFile(docPath, []byte("orphan"), 0o600))
		dialogs := platformFileDialogs(context.Background())
		dialogs.choose = func(nativeui.FileRequest) (string, nativeui.EffectStatus) { return docPath, nativeui.EffectCompleted }
		w := newScreensWithFileDialogs(nativeframe.App{}, dataDir, nil, nil, dialogs, nil)
		var got nativeui.FileResult
		w.StreamFile("pick-primary", nativeui.FileRequest{
			PickBookmark: &files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64},
		}, func(res nativeui.FileResult) { got = res })
		w.fileWorkers.Wait()
		if listed := winhost.ListBookmarks(context.Background(), dataDir); listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 {
			t.Fatalf("expected persisted bookmark before shutdown, got %+v", listed)
		}
		mustErr(t, w.stopServices())
		mustErrIf(t, got.Status != nativeui.EffectCancelled || got.Bookmark != nil, "shutdown pick result = %+v, want cancelled", got)
		if listed := winhost.ListBookmarks(context.Background(), dataDir); listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 0 {
			t.Fatalf("orphaned bookmark survived primary GPU stopServices: %+v", listed)
		}
	})
	t.Run("secondary GPU window close before drain removes persisted bookmark", func(t *testing.T) {
		dataDir, docDir := t.TempDir(), t.TempDir()
		docPath := filepath.Join(docDir, "sec-orphan.txt")
		mustErr(t, os.WriteFile(docPath, []byte("sec-orphan"), 0o600))
		f := newGPUSecondaryFixture(t)
		host, err := newWindowsGPUHostWithOptions(context.Background(), f.app, dataDir, windowsGPUHostOptions{
			runMain:   func(fn func()) { fn() },
			hideMain:  func() {},
			setFPS:    func(ebiten.FPSModeType) {},
			wake:      func() {},
			newWindow: newFakeSecondaryWindow,
		})
		mustErr(t, err)
		t.Cleanup(func() { _ = host.finish() })
		host.openSecondary(host.primaryScreens, "/draft")
		mustErrIf(t, len(host.secondary) != 1, "secondary count = %d, want 1", len(host.secondary))
		sec := host.secondary[0]
		sec.screens.fileDialogs.choose = func(nativeui.FileRequest) (string, nativeui.EffectStatus) { return docPath, nativeui.EffectCompleted }
		var got nativeui.FileResult
		sec.screens.StreamFile("pick-secondary", nativeui.FileRequest{
			PickBookmark: &files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64},
		}, func(res nativeui.FileResult) { got = res })
		sec.screens.fileWorkers.Wait()
		if listed := winhost.ListBookmarks(context.Background(), dataDir); listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 {
			t.Fatalf("expected persisted bookmark before secondary close, got %+v", listed)
		}
		host.closeSecondary(sec)
		mustErrIf(t, got.Status != nativeui.EffectCancelled || got.Bookmark != nil, "secondary close pick result = %+v, want cancelled", got)
		if listed := winhost.ListBookmarks(context.Background(), dataDir); listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 0 {
			t.Fatalf("orphaned bookmark survived secondary GPU close: %+v", listed)
		}
	})
}

func TestWindowsFileDrop(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hwnd, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(wide("STATIC"))), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer destroyWindow.Call(hwnd)
	var host fileDropHost
	wakes := 0
	host.attach(hwnd, func() { wakes++ })
	mustErrIf(t, host.hwnd != hwnd, "drop subclass did not attach")
	defer host.close()
	dir, source := t.TempDir(), filepath.Join(t.TempDir(), "private-drop-source")
	mustErr(t, os.Mkdir(source, 0o700))
	payload := strings.Repeat("file", files.MaxBytes/4+1)
	digest := sha256.Sum256([]byte(payload))
	large := filepath.Join(source, "Résumé.txt")
	write := func(path, data string) {
		t.Helper()
		mustErr(t, os.WriteFile(path, []byte(data), 0o600))
	}
	oversized := filepath.Join(source, "large.txt")
	wrongType := filepath.Join(source, "wrong.bin")
	write(large, payload)
	write(oversized, payload+"!")
	write(wrongType, "0000")
	var admissions []nativeui.Command
	var results []nativeui.Command
	var imported []string
	reject, invalid, cancel := false, false, false
	actions := map[string]nativeui.Handle{
		"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			if reject {
				return nativeui.Result{}, &nativeui.ActionError{Code: "forbidden", Message: "Import refused."}
			}
			if invalid {
				return nativeui.Result{Announcement: "Should not apply"}, nil
			}
			return nativeui.Result{Files: &nativeui.FileRequest{ID: "import", StreamPick: &files.StreamPick{
				Title: "Open", MaxBytes: int64(len(payload)), Extensions: []string{".txt"},
			}}}, nil
		},
		"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
		},
	}
	respond := map[string]nativeui.FileRespond{"import": func(_ context.Context, req nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
		mustErrIf(t, result.File != nil || result.Handle == nil, "continuation did not receive a stream handle")
		defer result.Handle.Close()
		in, err := result.Handle.Open()
		if err != nil {
			return nativeui.Result{}, err
		}
		defer in.Close()
		hash := sha256.New()
		size, err := io.Copy(hash, in)
		if err != nil || size != int64(len(payload)) || result.Handle.Info().Name != filepath.Base(large) || !bytes.Equal(hash.Sum(nil), digest[:]) {
			t.Fatalf("stream length %d, metadata %+v, error %v", size, result.Handle.Info(), err)
		}
		imported = append(imported, req.Values["body"])
		return nativeui.Result{Announcement: "Imported"}, nil
	}}
	form := func(path string) nativeui.Route {
		return nativeui.Route{Path: path, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Files", FileDropAction: "import",
				Actions: []nativeui.Action{{ID: "import", Label: "Open", Primary: true}, {ID: "sheet", Label: "Sheet", Icon: nativeui.IconFile}},
				Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Kind: "multiline", Label: "Body"}},
					Draft: &nativeui.Draft{Key: path[1:]}}}, nil
		}, Actions: actions, Files: respond}
	}
	app, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Root", FileDropAction: "import", Actions: []nativeui.Action{{ID: "import", Label: "Open"}},
			List: &nativeui.List{Rows: []nativeui.Row{{ID: "row", Title: "Detail", Destination: "/detail"}}}}, nil
	}, Actions: actions, Files: respond}, form("/detail"), form("/sheet"))
	mustErr(t, err)
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: drafts})
	mustErr(t, err)
	binding := nativeframe.App{Name: "Files", ID: "dev.example.drop", Root: app.Root,
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(wire string) (string, error) {
			mustErrIf(t, strings.Contains(wire, filepath.Base(large)) || strings.Contains(wire, filepath.Base(source)), "selected path or name crossed the command boundary")
			var cmd nativeui.Command
			mustErr(t, json.Unmarshal([]byte(wire), &cmd))
			switch cmd.Kind {
			case "action":
				if cmd.Action == "import" {
					admissions = append(admissions, cmd)
				}
			case "file-result":
				results = append(results, cmd)
			}
			return rt.CommandJSON(context.Background(), wire)
		}}
	h := &screensHarness{t: t}
	run := func(work func() func()) {
		done := work()
		if cancel && h.w.presenting != nil {
			cancel = false
			h.w.presenting.answer("cancel", nil)
		}
		done()
	}
	chooserCalls := 0
	h.w = newScreens(binding, dir, run, func(time.Duration, func()) func() bool { return func() bool { return true } },
		func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			chooserCalls++
			return "", nativeui.EffectCancelled
		}, nil)
	h.refresh()
	h.w.controller.OpenRow(0, 0)
	h.refresh()
	if len(h.s.fileDrops) != 2 {
		t.Fatalf("split has %d drop targets", len(h.s.fileDrops))
	}
	oldLeft := h.s.fileDrops[0].drop
	detail, _ := h.w.controller.State(1)
	const scale = dpiScale(1.25)
	publish := func() { host.publish(h.s.fileDrops, scale) }
	deliver := func() {
		t.Helper()
		event := host.take()
		mustErrIf(t, event.drop == nil, "native drop was not delivered")
		event.drop(event.path)
		h.refresh()
	}
	drop := func(target int, paths ...string) {
		t.Helper()
		publish()
		box := h.s.fileDrops[target].box
		pt := scale.pixel(float64(box.Min.X+1), float64(box.Min.Y+1))
		shelldrop.SendShellDrop(t, hwnd, pt.X, pt.Y, false, paths...)
		deliver()
	}
	mustErrIf(t, !h.s.request("pane1-field-body"), "could not focus the detail editor")
	h.typeInto("pane1-field-body", "draft")
	drop(1, large)
	mustErrIf(t, len(admissions) != 1 || !admissions[0].FileDrop || admissions[0].Instance != detail.Instance ||
		admissions[0].Revision != 1 || !slices.Equal(imported, []string{"draft"}) || chooserCalls != 0,
		"detail drop: admissions %v, imports %v, chooser calls %d", admissions, imported, chooserCalls)
	if after, _ := h.w.controller.State(1); after.Instance != detail.Instance || !after.Dirty ||
		!maps.Equal(after.Values, map[string]string{"body": "draft"}) || h.s.focus != "pane1-field-body" {
		t.Fatalf("detail drop changed editor or focus: %+v, %q", after, h.s.focus)
	}
	publish()
	pt := scale.rect(h.s.fileDrops[1].box).Min
	shelldrop.SendShellDrop(t, hwnd, pt.X, pt.Y, false, large)
	shelldrop.SendShellDrop(t, hwnd, pt.X, pt.Y, false, oversized)
	h.typeInto("pane1-field-body", "edited after drop")
	deliver()
	oldLeft(large)
	mustErrIf(t, len(admissions) != 1, "a drop for an older revision or a replaced instance was admitted")
	left, _ := h.w.controller.State(0)
	drop(0, large)
	mustErrIf(t, len(admissions) != 2 || admissions[1].Instance != left.Instance, "drop in the left pane was routed to the focused pane")
	underSheet := h.s.fileDrops[1].drop
	h.w.controller.Action(1, "sheet")
	h.refresh()
	if len(h.s.fileDrops) != 1 {
		t.Fatalf("modal sheet left %d active drop targets", len(h.s.fileDrops))
	}
	underSheet(large)
	mustErrIf(t, len(admissions) != 2, "drop behind the modal sheet was admitted")
	publish()
	shelldrop.SendShellDrop(t, hwnd, 1, 1, false, large)
	pt = scale.rect(h.s.fileDrops[0].box).Min
	shelldrop.SendShellDrop(t, hwnd, pt.X, pt.Y, true, large)
	mustErrIf(t, host.take().drop != nil, "drop outside the sheet or client area reached a target")
	sheet, _ := h.w.controller.State(2)
	drop(0, large)
	mustErrIf(t, len(admissions) != 3 || admissions[2].Instance != sheet.Instance, "sheet drop was routed to an underlying pane")
	for _, paths := range [][]string{{large, oversized}, {source}, {oversized}, {wrongType}, {"relative.txt"}, {"\\\\.\\NUL"}} {
		drop(0, paths...)
		if results[len(results)-1].FileResult.Status != nativeui.EffectFailed {
			t.Fatalf("invalid drop returned %+v", results[len(results)-1].FileResult)
		}
	}
	cancel = true
	drop(0, large)
	mustErrIf(t, results[len(results)-1].FileResult.Status != nativeui.EffectCancelled || len(imported) != 3, "cancelled drop ran its continuation")
	before := len(results)
	reject = true
	drop(0, large)
	reject, invalid = false, true
	drop(0, large)
	invalid = false
	mustErrIf(t, len(results) != before || chooserCalls != 0 || h.w.controller.Busy(), "a rejected or incompatible action started a file task")
	h.w.controller.Action(2, "import")
	mustErrIf(t, chooserCalls != 1 || admissions[len(admissions)-1].FileDrop || results[len(results)-1].FileResult.Status != nativeui.EffectCancelled,
		"the ordinary Open action did not use the picker")
	for _, cmd := range results {
		mustErrIf(t, cmd.FileResult.File != nil || filebridge.Check(cmd.FileID) == nil, "a stream returned file data or retained its transfer after settlement")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("imports left scratch files: %v, %v", entries, err)
	}
	mustErrIf(t, wakes != len(admissions), "got %d native wakes for %d admissions including picker and stale drop", wakes, len(admissions))
}

type gpuMediaBackend struct {
	mu       sync.Mutex
	sessions map[uintptr]*gpuMediaSession
}

type gpuMediaSession struct {
	mu       sync.Mutex
	hwnd     uintptr
	applied  []mediacontrols.Request
	clears   int
	onButton func(mediacontrols.Action)
	onSeek   func(int64)
}

func (b *gpuMediaBackend) Bind(hwnd uintptr, onButton func(mediacontrols.Action), onSeek func(int64)) (winhost.MediaControlsSession, nativeui.EffectStatus) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sessions == nil {
		b.sessions = make(map[uintptr]*gpuMediaSession)
	}
	s := &gpuMediaSession{hwnd: hwnd, onButton: onButton, onSeek: onSeek}
	b.sessions[hwnd] = s
	return s, ""
}

func (s *gpuMediaSession) Apply(request mediacontrols.Request) nativeui.EffectStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applied = append(s.applied, request)
	return nativeui.EffectCompleted
}

func (s *gpuMediaSession) Clear() nativeui.EffectStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clears++
	return nativeui.EffectCompleted
}

func TestWindowsGPUMediaControlsEndToEndAndTeardown(t *testing.T) {
	if winhost.MediaControlsAvailable() {
		services := platformServices(nil)
		mustErrIf(t, services.MediaControls == nil, "Windows GPU platformServices did not install MediaControls")
	}
	events := new(nativeui.AppEvents)
	t.Cleanup(events.Close)
	published := make(chan *nativeui.MediaControlsPublication, 2)
	playing := mediacontrols.Request{
		Operation:      mediacontrols.Publish,
		Title:          "GPU Track",
		Artist:         "GPU Artist",
		Album:          "GPU Album",
		State:          mediacontrols.StatePlaying,
		PositionMillis: 3000,
		DurationMillis: 120000,
		PlaybackRate:   1.0,
		AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionNext, mediacontrols.ActionSeek},
	}
	uiApp, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "GPU Player",
				Text:    "Windows GPU media controls",
				Actions: []nativeui.Action{{ID: "play", Label: "Play", Primary: true}, {ID: "clear", Label: "Clear"}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"play": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "media", MediaControls: &playing}}, nil
			},
			"clear": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "media", MediaControls: &mediacontrols.Request{Operation: mediacontrols.Clear}}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"media": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				if outcome.MediaControls != nil {
					published <- outcome.MediaControls
				}
				return nativeui.Result{Announcement: outcome.Message}, nil
			},
		},
	})
	mustErr(t, err)
	var rt *nativeui.Runtime
	hostApp := nativeframe.App{
		Name: "GPU Player",
		ID:   "dev.example.gpuplayer",
		Root: uiApp.Root,
		Stop: func() error { return nil },
		Start: func(string) error {
			var err error
			rt, err = nativeui.NewRuntime(uiApp, nativeui.RuntimeOptions{Events: events})
			return err
		},
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	backend := &gpuMediaBackend{}
	const primaryHWND uintptr = 0x5001
	const secondaryHWND uintptr = 0x5002
	primaryMC := winhost.NewMediaControls(winhost.MediaControlsOptions{
		WithOwner:   func(use func(uintptr)) { use(primaryHWND) },
		RunOnThread: func(fn func()) { fn() },
		Backend:     backend,
	})
	h := &screensHarness{t: t}
	h.w = newScreens(hostApp, t.TempDir(), nil, nil, nil, nil)
	h.w.services = nativeframe.DesktopServices{MediaControls: primaryMC}
	waitUntil := func(cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			h.refresh()
			if cond() {
				return
			}
			mustErrIf(t, time.Now().After(deadline), "timed out waiting for GPU screens condition")
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitUntil(func() bool { return h.w.controller.Started() })
	controlsCh, cancelSub := events.SubscribeMediaControls()
	defer cancelSub()
	h.press("pane0-do-play")
	waitUntil(func() bool { return !h.w.controller.Busy() && len(published) == 1 })
	pub := <-published
	mustErrIf(t, pub == nil, "expected publication handle from GPU Publish")
	backend.mu.Lock()
	primarySession := backend.sessions[primaryHWND]
	backend.mu.Unlock()
	mustErrIf(t, primarySession == nil || len(primarySession.applied) != 1 || primarySession.applied[0].Title != "GPU Track", "GPU SMTC session = %+v", primarySession)
	waitUntil(func() bool {
		primarySession.onButton(mediacontrols.ActionNext)
		select {
		case ev := <-controlsCh:
			if ev.Command != mediacontrols.ActionNext {
				t.Errorf("command = %q, want next", ev.Command)
			}
			return true
		default:
			return false
		}
	})
	paused := playing
	paused.State = mediacontrols.StatePaused
	paused.PlaybackRate = 0
	paused.PositionMillis = 45000
	paused.AllowedActions = []mediacontrols.Action{mediacontrols.ActionPlay}
	updateDone := make(chan nativeui.ServiceResult, 1)
	go func() {
		res, err := pub.Update(context.Background(), paused)
		if err != nil {
			t.Error(err)
		}
		updateDone <- res
	}()
	waitUntil(func() bool {
		select {
		case res := <-updateDone:
			if res.Status != nativeui.EffectCompleted {
				t.Errorf("GPU live update = %+v", res)
			}
			return true
		default:
			return false
		}
	})
	primarySession.mu.Lock()
	appliedCount := len(primarySession.applied)
	primarySession.mu.Unlock()
	mustErrIf(t, appliedCount != 2, "primary applied = %d, want 2", appliedCount)
	secMC := winhost.NewMediaControls(winhost.MediaControlsOptions{
		WithOwner:   func(use func(uintptr)) { use(secondaryHWND) },
		RunOnThread: func(fn func()) { fn() },
		Backend:     backend,
	})
	if res := secMC.Publish(mediacontrols.Request{
		Operation: mediacontrols.Publish, Title: "Secondary GPU", State: mediacontrols.StatePaused,
	}, false); res.Status != nativeui.EffectCompleted {
		t.Fatalf("secondary publish = %+v", res)
	}
	secMC.Close()
	backend.mu.Lock()
	secSession := backend.sessions[secondaryHWND]
	backend.mu.Unlock()
	if secSession.clears != 1 || primarySession.clears != 0 {
		t.Fatalf("secondary clears=%d primary clears=%d, want 1, 0", secSession.clears, primarySession.clears)
	}
	mustErr(t, h.w.stopServices())
	primarySession.mu.Lock()
	finalClears := primarySession.clears
	primarySession.mu.Unlock()
	mustErrIf(t, finalClears != 1, "primary clears after stopServices = %d, want 1", finalClears)
}

func TestDesktopGPUStreamShareRoundTripAndTeardownCleanup(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "gpu-export.bin")
	payload := bytes.Repeat([]byte{0x22, 0x88, 0xee, 0x11}, 350_000)
	mustErr(t, os.WriteFile(inputPath, payload, 0o600))
	var snapshot *files.Handle
	defer func() { snapshot.Close() }()
	var outcomes []nativeui.ServiceResult
	uiApp, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "GPU Share",
				Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"}}},
				Actions: []nativeui.Action{{ID: "import", Label: "Import"}, {ID: "share", Label: "Share", Primary: true}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:         "import",
					StreamPick: &files.StreamPick{Title: "Choose file", Extensions: []string{".bin"}, MaxBytes: 4 << 20},
				}}, nil
			},
			"share": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID:    "share",
					Share: &sharing.Request{Title: "GPU large share", Text: "Streamed attachment", StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(snapshot)}},
				}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"import": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				snapshot = result.Handle
				return nativeui.Result{Announcement: "Imported"}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"share": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				outcomes = append(outcomes, outcome)
				return nativeui.Result{Announcement: outcome.Message}, nil
			},
		},
	})
	mustErr(t, err)
	backend, err := nativeui.NewRuntime(uiApp, nativeui.RuntimeOptions{})
	mustErr(t, err)
	var advertised []string
	app := nativeframe.App{
		Name:  "GPUStreamShare",
		ID:    "dev.example.gpushare",
		Root:  uiApp.Root,
		Start: func(string) error { return nil },
		Stop:  func() error { return nil },
		Command: func(encoded string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(encoded), &cmd); err != nil {
				return "", err
			}
			if cmd.Kind == "hello" && cmd.Hello != nil {
				advertised = slices.Clone(cmd.Hello.Operations[nativeui.CapabilitySharing])
			}
			return backend.CommandJSON(context.Background(), encoded)
		},
	}
	stageTemp := t.TempDir()
	h := &screensHarness{t: t}
	h.w = newScreens(app, t.TempDir(), func(work func() func()) { work()() }, func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}, func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
		return inputPath, nativeui.EffectCompleted
	}, nil)
	var mu sync.Mutex
	var mode string
	var gotHash [32]byte
	var gotName string
	var enteredPresenter chan struct{}
	serviceCtx, cancelServices := context.WithCancel(t.Context())
	h.w.cancelServices = cancelServices
	h.w.services = nativeframe.DesktopServices{
		ShareText:  func(string, string, func(nativeui.EffectStatus)) {},
		ShareFiles: func(sharing.Request, func(nativeui.EffectStatus)) {},
		ShareStreamFiles: winhost.StreamFileSharer(
			serviceCtx,
			func(use func(uintptr)) { use(0x4321) },
			h.w.post,
			winhost.ShareStreamOptions{
				TempDir: stageTemp,
				Workers: &h.w.serviceWorkers,
				Present: func(ctx context.Context, owner uintptr, title, text string, paths []string, answer func(nativeui.EffectStatus)) {
					if owner != 0x4321 || len(paths) != 1 || title != "GPU large share" || text != "Streamed attachment" {
						t.Errorf("unexpected GPU share presentation: owner=%#x paths=%v title=%q text=%q", owner, paths, title, text)
						answer(nativeui.EffectFailed)
						return
					}
					data, err := os.ReadFile(paths[0])
					if err != nil {
						t.Errorf("read staged file: %v", err)
						answer(nativeui.EffectFailed)
						return
					}
					mu.Lock()
					gotHash = sha256.Sum256(data)
					gotName = filepath.Base(paths[0])
					curMode := mode
					ready := enteredPresenter
					mu.Unlock()
					if ready != nil {
						close(ready)
					}
					switch curMode {
					case "complete":
						answer(nativeui.EffectCompleted)
					case "teardown":
						go func() {
							<-ctx.Done()
							answer(nativeui.EffectCancelled)
						}()
					}
				},
			},
		),
	}
	h.refresh()
	mustErrIf(t, !slices.Contains(advertised, sharing.ShareStreamFiles), "Windows GPU hello did not advertise stream-files: %v", advertised)
	h.typeInto("pane0-field-body", "unsaved gpu draft")
	h.w.controller.Action(0, "import")
	h.w.drain()
	mustErrIf(t, snapshot == nil || snapshot.Info().Size != int64(len(payload)), "GPU import failed: snapshot=%v", snapshot)
	mustErr(t, os.Remove(inputPath))
	assertStageEmpty := func(label string) {
		t.Helper()
		outgoing := filepath.Join(stageTemp, "gofastr-native-outgoing")
		deadline := time.Now().Add(2 * time.Second)
		for {
			entries, err := os.ReadDir(outgoing)
			if os.IsNotExist(err) || (err == nil && len(entries) == 0) {
				return
			}
			mustErrIf(t, time.Now().After(deadline), "%s left staged files: %v, %v", label, entries, err)
			time.Sleep(10 * time.Millisecond)
		}
	}
	mu.Lock()
	mode, enteredPresenter = "complete", nil
	mu.Unlock()
	h.press("pane0-do-share")
	deadline := time.Now().Add(5 * time.Second)
	for len(outcomes) < 1 && time.Now().Before(deadline) {
		h.w.drain()
		time.Sleep(10 * time.Millisecond)
	}
	mustErrIf(t, len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCompleted || gotName != "gpu-export.bin" || gotHash != sha256.Sum256(payload),
		"GPU stream share failed: outcomes=%+v name=%q", outcomes, gotName)
	assertStageEmpty("completed GPU share")
	state, _ := h.w.controller.State(0)
	mustErrIf(t, !state.Dirty || state.Values["body"] != "unsaved gpu draft", "GPU draft lost after stream share: %+v", state)
	ready := make(chan struct{})
	mu.Lock()
	mode, enteredPresenter = "teardown", ready
	mu.Unlock()
	h.press("pane0-do-share")
	deadline = time.Now().Add(5 * time.Second)
	for {
		h.w.drain()
		select {
		case <-ready:
			goto teardown
		default:
		}
		mustErrIf(t, time.Now().After(deadline), "timed out waiting for GPU presenter")
		time.Sleep(10 * time.Millisecond)
	}
teardown:
	if err := h.w.stopServices(); err != nil {
		t.Fatalf("stopServices: %v", err)
	}
	assertStageEmpty("window teardown")
}
