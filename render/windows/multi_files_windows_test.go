package windows

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestWindowMultiFileImport(t *testing.T) {
	usePrivateTestDesktop(t)
	input, private := t.TempDir(), t.TempDir()
	wantNames := []string{"second.txt", "first.txt"}
	wantBodies := []string{"abc", "wxyz"}
	var paths []string
	for i, name := range wantNames {
		path := filepath.Join(input, name)
		if err := os.WriteFile(path, []byte(wantBodies[i]), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	var snapshots []*files.Handle
	var issues, calls int
	var draft string
	defer func() {
		for _, handle := range snapshots {
			handle.Close()
		}
	}()
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Files", Text: "Files", Actions: []nativeui.Action{{ID: "sheet", Label: "Edit"}}}, nil
			},
			Actions: map[string]nativeui.Handle{"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/edit"}}, nil
			}},
		},
		nativeui.Route{Path: "/edit",
			Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
				if contract, ok := nativeui.RendererContract(ctx); !ok ||
					contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileMultiImportOperation) != nativeui.SupportAvailable {
					t.Error("Win32 did not advertise multi-file import")
				}
				return nativeui.Screen{Title: "Edit", Form: &nativeui.Form{Fields: []nativeui.Field{
					{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"},
				}}, Actions: []nativeui.Action{{ID: "import", Label: "Import files"}}}, nil
			},
			Actions: map[string]nativeui.Handle{"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "import",
					MultiPick: &files.MultiPick{Title: "Open files", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 7},
				}}, nil
			}},
			Files: map[string]nativeui.FileRespond{"import": func(_ context.Context, request nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				calls++
				snapshots, draft = result.Handles, request.Values["body"]
				return nativeui.Result{Announcement: "Imported files"}, nil
			}},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var outcomes []nativeui.EffectStatus
	binding := App{Name: "Files", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			if cmd.Kind == "file-result" {
				outcomes = append(outcomes, cmd.FileResult.Status)
				if cmd.FileID == "" || cmd.FileResult.File != nil || strings.Contains(payload, ".txt") {
					t.Errorf("file result crossed the wire with content or missing identity: %s", payload)
				}
			}
			return backend.CommandJSON(context.Background(), payload)
		},
	}
	w := newStreamWindow(t, binding)
	w.controller = nativeframe.NewController(renderer, binding, &fileWindow{window: w, dataDir: private}, w.runner)
	w.update()
	w.controller.Start(private)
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
	w.chooseFiles = func(owner uintptr, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
		issues++
		if owner != sheet.hwnd || isWindowEnabled(w.hwnd) || request.MultiPick == nil || focused() != body {
			t.Error("multi-file picker did not start from the focused sheet editor")
		}
		setFocus.Call(owner) // Model a dialog returning focus to its owner.
		switch issues {
		case 1:
			return nil, nativeui.EffectCancelled
		case 2:
			return []string{paths[0], filepath.Join(input, "missing.txt")}, nativeui.EffectCompleted
		default:
			return paths, nativeui.EffectCompleted
		}
	}
	for range 3 {
		sheet.acting().Action(1, "import")
		pump(t, w)
		state, _ := w.controller.State(1)
		if w.sheet != sheet || !state.Dirty || state.Values["body"] != "unsaved draft" || focused() != body {
			t.Fatalf("picker changed the sheet draft or focus: %+v, focus %#x, want %#x", state, focused(), body)
		}
	}
	if !slices.Equal(outcomes, []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectFailed, nativeui.EffectCompleted}) ||
		calls != 1 || draft != "unsaved draft" || len(snapshots) != 2 {
		t.Fatalf("outcomes %v, continuations %d, draft %q, snapshots %d", outcomes, calls, draft, len(snapshots))
	}
	for _, path := range paths {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	for i, snapshot := range snapshots {
		if info := snapshot.Info(); info.Name != wantNames[i] || info.Size != int64(len(wantBodies[i])) {
			t.Fatalf("snapshot %d metadata: %+v", i, info)
		}
		reader, err := snapshot.Open()
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(reader)
		reader.Close()
		if err != nil || string(got) != wantBodies[i] {
			t.Fatalf("snapshot %d bytes: %q, %v", i, got, err)
		}
		snapshot.Close()
	}
	if entries, err := os.ReadDir(private); err != nil || len(entries) != 0 {
		t.Fatalf("private snapshots survived Close: %v, %v", entries, err)
	}
}

func TestWindowMultiFileImportOwnerDestroyedInChooser(t *testing.T) {
	usePrivateTestDesktop(t)
	w := newStreamWindow(t, App{Name: "Files"})
	private := t.TempDir()
	pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
	id := t.Name()
	transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
	defer filebridge.Release(id)
	w.chooseFiles = func(uintptr, nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
		w.destroy()
		return []string{"first.txt", "second.txt"}, nativeui.EffectCompleted
	}
	adapter := &fileWindow{window: w, dataDir: private}
	adapter.StreamFile(id, nativeui.FileRequest{MultiPick: pick}, func(nativeui.FileResult) {
		t.Error("destroyed window received a result")
	})
	if filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil {
		t.Fatal("owner destruction left an accessible transfer")
	}
	if entries, err := os.ReadDir(private); err != nil || len(entries) != 0 {
		t.Fatalf("owner destruction left snapshots: %v, %v", entries, err)
	}
}

func TestWindowMultiFileImportCancelsAfterFirstCopy(t *testing.T) {
	usePrivateTestDesktop(t)
	w := newStreamWindow(t, App{Name: "Files"})
	input, private := t.TempDir(), t.TempDir()
	var paths []string
	for _, name := range []string{"first.txt", "second.txt"} {
		path := filepath.Join(input, name)
		if err := os.WriteFile(path, []byte("abc"), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	w.chooseFiles = func(uintptr, nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
		return paths, nativeui.EffectCompleted
	}
	pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
	id := t.Name()
	cancelled := make(chan struct{})
	transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, func(name, mediaType string) error {
		if name == "second.txt" {
			w.post(func() {
				cancelStreamPopup(t, w, id)
				close(cancelled)
			})
			select {
			case <-cancelled:
			case <-time.After(5 * time.Second):
				t.Error("the copy dialog did not receive Cancel")
			}
		}
		return pick.Accept(name, mediaType)
	})
	defer filebridge.Release(id)
	adapter := &fileWindow{window: w, dataDir: private}
	var status nativeui.EffectStatus
	adapter.StreamFile(id, nativeui.FileRequest{MultiPick: pick}, func(result nativeui.FileResult) { status = result.Status })
	if status != nativeui.EffectCancelled || transfer.BorrowMultiImport() != nil || filebridge.Check(id) == nil {
		t.Fatalf("cancelled selection left an accessible transfer: %q", status)
	}
	if entries, err := os.ReadDir(private); err != nil || len(entries) != 0 {
		t.Fatalf("cancelled selection left snapshots: %v, %v", entries, err)
	}
}
