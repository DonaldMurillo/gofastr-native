package desktop

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestGPUWindowMultiFileImport(t *testing.T) {
	hwnd := openPrivateGPUWindow(t)
	input, dir := t.TempDir(), t.TempDir()
	names, bodies := []string{"second.txt", "first.txt"}, []string{"two", "one"}
	paths := make([]string, len(names))
	for i, name := range names {
		paths[i] = filepath.Join(input, name)
		if err := os.WriteFile(paths[i], []byte(bodies[i]), 0o600); err != nil {
			t.Fatal(err)
		}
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
			if !ok || contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileMultiImportOperation) != nativeui.SupportAvailable ||
				contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileStreamOperation) != nativeui.SupportAvailable {
				t.Fatalf("GPU file operations are missing: %+v", contract)
			}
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
	if err != nil {
		t.Fatal(err)
	}
	backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var outcomes []nativeui.EffectStatus
	binding := nativeframe.App{Name: "Files", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				t.Fatal(err)
			}
			if cmd.Kind == "file-result" {
				outcomes = append(outcomes, cmd.FileResult.Status)
				if cmd.FileID == "" || cmd.FileResult.File != nil || strings.Contains(payload, ".txt") {
					t.Fatalf("file result must carry only the status and ticket: %s", payload)
				}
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
	if dialogs.choose == nil || dialogs.chooseMultiple == nil {
		t.Fatal("native Windows file pickers are unavailable")
	}
	attempt := 0
	dialogs.choose = func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
		t.Fatal("multi-file import used the single-file picker")
		return "", nativeui.EffectFailed
	}
	dialogs.chooseMultiple = func(id string, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
		return chooseMultiImport(hwnd, id, request, func(owner uintptr, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
			focused, _, _ := user32.NewProc("GetFocus").Call()
			if owner != hwnd || focused != hwnd {
				t.Fatal("Open did not use the active GPU window")
			}
			got := request.MultiPick
			if got == nil || got.MaxFiles != pick.MaxFiles || got.MaxBytes != pick.MaxBytes || got.MaxTotalBytes != pick.MaxTotalBytes ||
				got.Title != pick.Title || !slices.Equal(got.Extensions, pick.Extensions) {
				t.Fatalf("chooser received %+v", request)
			}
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
	if !h.s.request(field) {
		t.Fatal("could not focus the editor")
	}
	want := []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectFailed, nativeui.EffectCancelled, nativeui.EffectCompleted}
	for attempt = range want {
		h.press("pane0-do-import")
		if attempt == 0 {
			if worker != nil || h.w.presenting != nil {
				t.Fatal("dismissing Open started a copy")
			}
		} else {
			if worker == nil || h.w.presenting == nil || h.w.presenting.view.Title != "Importing files" {
				t.Fatal("selection did not open the copy dialog")
			}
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
			if continuations != 0 {
				t.Fatal("an unsuccessful batch reached the continuation")
			}
			checkGPUImportSnapshots(t, dir, 0)
		}
	}
	if continuations != 1 || len(snapshots) != len(names) {
		t.Fatalf("got %d continuations and %d handles", continuations, len(snapshots))
	}
	for i, handle := range snapshots {
		if err := os.Remove(paths[i]); err != nil {
			t.Fatal(err)
		}
		if info := handle.Info(); info.Name != names[i] || info.Size != int64(len(bodies[i])) {
			t.Fatalf("snapshot %d metadata: %+v", i, info)
		}
		reader, err := handle.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(reader)
		reader.Close()
		if err != nil || string(body) != bodies[i] {
			t.Fatalf("snapshot %d bytes: %q, %v", i, body, err)
		}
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
			if err := os.WriteFile(path, []byte("text"), 0o600); err != nil {
				t.Fatal(err)
			}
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
				if phase == "in Open" {
					t.Fatal("the destroyed chooser owner started a copy")
				}
				done := work()
				checkGPUImportSnapshots(t, dir, 1)
				if phase == "after copy" {
					destroy()
				}
				done()
			}
			w := newScreensWithFileDialogs(nativeframe.App{}, dir, run, nil, dialogs, nil)
			var statuses []nativeui.EffectStatus
			w.StreamFile(id, nativeui.FileRequest{MultiPick: pick}, func(result nativeui.FileResult) {
				statuses = append(statuses, result.Status)
			})
			want := nativeui.EffectCancelled
			if phase == "before settlement" {
				destroy()
				want = nativeui.EffectCompleted
			}
			if !slices.Equal(statuses, []nativeui.EffectStatus{want}) || filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil {
				t.Fatalf("owner destruction left a live batch or bad result: %v", statuses)
			}
			if _, tracked := multiFileOwners.ticket(hwnd); tracked {
				t.Fatal("destroyed owner is still tracked")
			}
			checkGPUImportSnapshots(t, dir, 0)
		})
	}
}

// A window keeps one multi-file ticket at a time. A later pick from the same
// window revokes an earlier ticket that has not settled.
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
		if owner != hwnd || request.MultiPick != pick {
			t.Fatalf("Open received owner %#x and %+v", owner, request)
		}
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
		{first, true, true}, // The same ticket opening again stays live.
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
	if status != nativeui.EffectCancelled {
		t.Fatalf("chooseMultiImport status = %q, want %q", status, nativeui.EffectCancelled)
	}
	if ticket, tracked := multiFileOwners.ticket(hwnd); !tracked || ticket != id || filebridge.Check(id) != nil {
		t.Fatalf("multi-file owner not tracked before UIA close: tracked=%v ticket=%q check=%v", tracked, ticket, filebridge.Check(id))
	}

	// Simulate teardownResources() closing UIA before DestroyWindow runs.
	provider.Close()
	if ok, _, err := destroyWindow.Call(hwnd); ok == 0 {
		t.Fatal(err)
	}
	if _, tracked := multiFileOwners.ticket(hwnd); tracked {
		t.Fatal("multiFileOwnerProc missed WM_DESTROY after UIA Close; owner remained tracked")
	}
	if filebridge.Check(id) == nil {
		t.Fatal("multiFileOwnerProc missed WM_DESTROY after UIA Close; filebridge ticket remained live")
	}
}

func checkGPUImportSnapshots(t *testing.T, dir string, want int) {
	t.Helper()
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != want {
		t.Fatalf("scratch directory contains %d entries, want %d: %v", len(entries), want, err)
	}
}
