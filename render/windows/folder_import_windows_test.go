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

func TestWindowFolderImport(t *testing.T) {
	usePrivateTestDesktop(t)
	input, emptyDir, private := t.TempDir(), t.TempDir(), t.TempDir()
	for rel, body := range map[string]string{
		"zeta.txt":    "last",
		"alpha.txt":   "first",
		"sub/mid.txt": "mid",
		"ignore.bin":  "skip",
	} {
		full := filepath.Join(input, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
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
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Files", Text: "Files", Actions: []nativeui.Action{{ID: "sheet", Label: "Edit"}}}, nil
			},
			Actions: map[string]nativeui.Handle{"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/edit"}}, nil
			}},
		},
		nativeui.Route{
			Path: "/edit",
			Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
				if contract, ok := nativeui.RendererContract(ctx); !ok ||
					contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileFolderImportOperation) != nativeui.SupportAvailable {
					t.Error("Win32 did not advertise folder import")
				}
				return nativeui.Screen{
					Title: "Edit",
					Form: &nativeui.Form{Fields: []nativeui.Field{
						{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"},
					}},
					Actions: []nativeui.Action{{ID: "folder", Label: "Import folder"}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{"folder": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID: "folder",
					FolderPick: &files.FolderPick{
						Title: "Choose folder", Extensions: []string{".txt"},
						MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 64, Recursive: true,
					},
				}}, nil
			}},
			Files: map[string]nativeui.FileRespond{"folder": func(_ context.Context, request nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				calls++
				snapshots, draft = slices.Clone(result.Handles), request.Values["body"]
				return nativeui.Result{Announcement: "Imported folder"}, nil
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
	binding := App{
		Name: "Files", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			if cmd.Kind == "file-result" {
				outcomes = append(outcomes, cmd.FileResult.Status)
				if cmd.FileID == "" || cmd.FileResult.File != nil || strings.Contains(payload, ".txt") || strings.Contains(payload, input) {
					t.Errorf("file result crossed the wire with content, path, or missing identity: %s", payload)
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
	w.chooseFolder = func(owner uintptr, request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		issues++
		if owner != sheet.hwnd || isWindowEnabled(w.hwnd) || request.FolderPick == nil || focused() != body {
			t.Error("folder picker did not start from the focused sheet editor")
		}
		setFocus.Call(owner) // Model a modal dialog returning focus to its owner.
		switch issues {
		case 1:
			return "", nativeui.EffectCancelled
		case 2:
			return emptyDir, nativeui.EffectCompleted
		default:
			return input, nativeui.EffectCompleted
		}
	}

	for range 3 {
		sheet.acting().Action(1, "folder")
		pump(t, w)
		state, _ := w.controller.State(1)
		if w.sheet != sheet || !state.Dirty || state.Values["body"] != "unsaved draft" || focused() != body {
			t.Fatalf("folder picker changed sheet draft or focus: %+v, focus %#x, want %#x", state, focused(), body)
		}
	}
	if !slices.Equal(outcomes, []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectFailed, nativeui.EffectCompleted}) ||
		calls != 1 || draft != "unsaved draft" || len(snapshots) != 3 {
		t.Fatalf("outcomes %v, continuations %d, draft %q, snapshots %d", outcomes, calls, draft, len(snapshots))
	}

	if err := os.RemoveAll(input); err != nil {
		t.Fatal(err)
	}
	wantNames := []string{"alpha.txt", "sub/mid.txt", "zeta.txt"}
	wantBodies := []string{"first", "mid", "last"}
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

func TestWindowFolderImportOwnerDestroyedInChooser(t *testing.T) {
	usePrivateTestDesktop(t)
	w := newStreamWindow(t, App{Name: "Files"})
	input, private := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(input, "a.txt"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	pick := &files.FolderPick{Title: "Choose folder", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}
	id := t.Name()
	transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
	defer filebridge.Release(id)
	w.chooseFolder = func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus) {
		w.destroy()
		return input, nativeui.EffectCompleted
	}
	adapter := &fileWindow{window: w, dataDir: private}
	adapter.StreamFile(id, nativeui.FileRequest{FolderPick: pick}, func(nativeui.FileResult) {
		t.Error("destroyed window received a folder result")
	})
	if filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil {
		t.Fatal("owner destruction left an accessible folder transfer")
	}
	if entries, err := os.ReadDir(private); err != nil || len(entries) != 0 {
		t.Fatalf("owner destruction left snapshots: %v, %v", entries, err)
	}
}

func TestWindowFolderImportCancelsAfterFirstCopy(t *testing.T) {
	usePrivateTestDesktop(t)
	w := newStreamWindow(t, App{Name: "Files"})
	input, private := t.TempDir(), t.TempDir()
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(input, name), []byte("abc"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w.chooseFolder = func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus) {
		return input, nativeui.EffectCompleted
	}
	pick := &files.FolderPick{Title: "Choose folder", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}
	id := t.Name()
	cancelled := make(chan struct{})
	transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, func(name, mediaType string) error {
		if name == "b.txt" && filebridge.Check(id) == nil {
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
					t.Error("the folder copy dialog did not receive Cancel")
				}
			}
		}
		return pick.Accept(name, mediaType)
	})
	defer filebridge.Release(id)
	adapter := &fileWindow{window: w, dataDir: private}
	var status nativeui.EffectStatus
	adapter.StreamFile(id, nativeui.FileRequest{FolderPick: pick}, func(result nativeui.FileResult) { status = result.Status })
	if status != nativeui.EffectCancelled || transfer.BorrowMultiImport() != nil || filebridge.Check(id) == nil {
		t.Fatalf("cancelled folder import left an accessible transfer: %q", status)
	}
	if entries, err := os.ReadDir(private); err != nil || len(entries) != 0 {
		t.Fatalf("cancelled folder import left snapshots: %v, %v", entries, err)
	}
}
