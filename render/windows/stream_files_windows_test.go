package windows

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestWindowStreamFilesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	input, output := filepath.Join(dir, "input.bin"), filepath.Join(dir, "output.bin")
	data := bytes.Repeat([]byte{0x93, 0xa7, 0x00, 0xff, 0x1b}, 275_003)
	for path, contents := range map[string][]byte{input: data, output: []byte("previous output")} {
		if err := os.WriteFile(path, contents, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var snapshot *files.Handle
	var draft string
	defer func() { snapshot.Close() }()
	form := &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"}}}
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Files", Form: form, Actions: []nativeui.Action{{ID: "sheet", Label: "Files"}}}, nil
			},
			Actions: map[string]nativeui.Handle{"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/files"}}, nil
			}},
		},
		nativeui.Route{Path: "/files",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Pick or save", Form: form, Actions: []nativeui.Action{
					{ID: "import", Label: "Import"}, {ID: "export", Label: "Export", Primary: true},
				}}, nil
			},
			Actions: map[string]nativeui.Handle{
				"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{ID: "import",
						StreamPick: &files.StreamPick{Title: "Open data", Extensions: []string{".bin"}, MaxBytes: 2 << 20}}}, nil
				},
				"export": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{ID: "export", StreamExport: &files.StreamExport{
						Name: "output.bin", MediaType: "application/octet-stream",
						Open: func(context.Context) (io.ReadCloser, error) { return snapshot.Open() },
					}}}, nil
				},
			},
			Files: map[string]nativeui.FileRespond{"import": func(_ context.Context, request nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				snapshot, draft = result.Handle, request.Values["body"]
				return nativeui.Result{Announcement: "Imported"}, nil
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
			switch cmd.Kind {
			case "hello":
				if ops := cmd.Hello.Operations; !slices.Equal(ops[nativeui.CapabilityFiles], []string{nativeui.FileStreamOperation, nativeui.FileMultiImportOperation, nativeui.FileFolderImportOperation, nativeui.FileBookmarkOperation}) {
					t.Errorf("advertised operations %v", ops)
				}
			case "file-result":
				outcomes = append(outcomes, cmd.FileResult.Status)
				if cmd.FileID == "" || cmd.FileResult.File != nil {
					t.Errorf("stream returned data, or had no transfer ID: %+v", cmd)
				}
			}
			return backend.CommandJSON(context.Background(), payload)
		},
	}
	privateDir := t.TempDir()
	w := newStreamWindow(t, binding)
	w.controller = nativeframe.NewController(renderer, binding, &fileWindow{window: w, dataDir: privateDir}, w.runner)
	w.update()
	w.controller.Start(privateDir)
	pump(t, w)
	rootState, _ := w.controller.State(0)
	w.controller.Action(0, "sheet")
	pump(t, w)
	sheet := w.sheet
	if sheet == nil {
		t.Fatalf("sheet did not open: %+v", w.controller.Frame(false))
	}
	setText(control(t, sheet.panes[0], "body"), "sheet draft")

	var selected string
	var choices int
	w.chooseFile = func(owner uintptr, request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		choices++
		if owner != sheet.hwnd || isWindowEnabled(w.hwnd) {
			t.Errorf("chooser owner %#x, want enabled sheet %#x over disabled window", owner, sheet.hwnd)
		}
		w.controller.CloseSheet()
		w.controller.Action(1, request.ID)
		if selected == "" {
			return "", nativeui.EffectCancelled
		}
		return selected, nativeui.EffectCompleted
	}
	sheet.acting().Action(1, "import")
	pump(t, w)
	selected = input
	sheet.acting().Action(1, "import")
	pump(t, w)
	if snapshot == nil || snapshot.Info().Name != "input.bin" || snapshot.Info().Size != int64(len(data)) || draft != "sheet draft" {
		t.Fatalf("imported snapshot %v with draft %q", snapshot, draft)
	}
	// Export the private copy after deleting the original.
	if err := os.Remove(input); err != nil {
		t.Fatal(err)
	}
	selected = output
	sheet.acting().Action(1, "export")
	pump(t, w)
	got, err := os.ReadFile(output)
	if err != nil || sha256.Sum256(got) != sha256.Sum256(data) {
		t.Fatalf("round trip wrote %d bytes, hash %x: %v", len(got), sha256.Sum256(got), err)
	}
	want := []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectCompleted, nativeui.EffectCompleted}
	if choices != len(want) || !slices.Equal(outcomes, want) {
		t.Fatalf("%d chooser calls, outcomes %v, want %v", choices, outcomes, want)
	}
	afterRoot, _ := w.controller.State(0)
	sheetState, _ := w.controller.State(1)
	if w.sheet != sheet || afterRoot.Instance != rootState.Instance || afterRoot.Values["body"] != "baseline" ||
		!sheetState.Dirty || sheetState.Values["body"] != "sheet draft" {
		t.Fatalf("file tasks changed the window or sheet: root %+v, sheet %+v", afterRoot, sheetState)
	}
	if err := snapshot.Close(); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(privateDir); err != nil || len(entries) != 0 {
		t.Fatalf("private copy survived Close: %v, %v", entries, err)
	}
}

func TestWindowStreamExportInterrupted(t *testing.T) {
	for _, mode := range []string{"cancel", "read error", "owner destroyed"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			destination := filepath.Join(dir, "output.bin")
			prior := []byte("previous output")
			if err := os.WriteFile(destination, prior, 0o600); err != nil {
				t.Fatal(err)
			}
			w := newStreamWindow(t, App{Name: "Files"})
			w.chooseFile = func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus) {
				return destination, nativeui.EffectCompleted
			}
			id := t.Name()
			source := &interruptedFileSource{Reader: bytes.NewReader(make([]byte, 2*filebridge.ChunkSize))}
			filebridge.ClaimExport(id, func(ctx context.Context) (io.ReadCloser, error) {
				source.interrupt = func() error {
					if mode == "read error" {
						return errors.New("source failed")
					}
					w.post(func() {
						if mode == "owner destroyed" {
							w.close()
							return
						}
						cancelStreamPopup(t, w, id)
					})
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(5 * time.Second):
						t.Error("the export context was not cancelled")
						return errors.New("timed out waiting for cancellation")
					}
				}
				return source, nil
			})
			defer filebridge.Release(id)
			var outcomes []nativeui.EffectStatus
			adapter := &fileWindow{window: w}
			adapter.StreamFile(id, nativeui.FileRequest{StreamExport: &files.StreamExport{Name: "output.bin", MediaType: "application/octet-stream"}}, func(result nativeui.FileResult) {
				outcomes = append(outcomes, result.Status)
			})
			want := map[string][]nativeui.EffectStatus{
				"cancel": {nativeui.EffectCancelled}, "read error": {nativeui.EffectFailed},
			}[mode]
			if !slices.Equal(outcomes, want) || source.closed != 1 || filebridge.Check(id) == nil {
				t.Fatalf("%s: outcomes %v, closed %d times, transfer live %t", mode, outcomes, source.closed, filebridge.Check(id) == nil)
			}
			if got, err := os.ReadFile(destination); err != nil || !bytes.Equal(got, prior) {
				t.Fatalf("destination changed to %q: %v", got, err)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Fatalf("partial export survived: %v, %v", entries, err)
			}
		})
	}
}

func TestStreamCancelAfterRename(t *testing.T) {
	dir := t.TempDir()
	source, destination := filepath.Join(dir, "source"), filepath.Join(dir, "destination")
	if err := os.WriteFile(source, []byte("committed"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	task := &streamTask{ctx: ctx, cancel: cancel, commit: make(chan func())}
	result := make(chan error, 1)
	go func() { result <- task.replace(func() error { return os.Rename(source, destination) }) }()
	select {
	case commit := <-task.commit:
		commit()
	case <-time.After(5 * time.Second):
		t.Fatal("rename did not reach the window thread")
	}
	if err := <-result; err != nil || !task.committed {
		t.Fatalf("rename was not committed: %v", err)
	}
	if !task.cancelClicked() || ctx.Err() != nil {
		t.Fatal("Cancel interrupted an already committed export")
	}
	if content, err := os.ReadFile(destination); err != nil || string(content) != "committed" {
		t.Fatalf("destination = %q, error = %v", content, err)
	}
}

func TestWindowStreamImportInterrupted(t *testing.T) {
	for _, mode := range []string{"cancel", "cancel drop", "sheet destroyed in chooser"} {
		t.Run(mode, func(t *testing.T) {
			input := filepath.Join(t.TempDir(), "input.bin")
			if err := os.WriteFile(input, []byte("input"), 0o600); err != nil {
				t.Fatal(err)
			}
			privateDir := t.TempDir()
			w := newStreamWindow(t, App{Name: "Files"})
			instance, err := initWindowClass()
			if err != nil {
				t.Fatal(err)
			}
			sheet, err := newTopLevel(w.app, w, instance, 0)
			if err != nil {
				t.Fatal(err)
			}
			w.sheet = sheet
			enableWindow.Call(w.hwnd, 0)
			showWindow.Call(sheet.hwnd, 1)
			w.chooseFile = func(owner uintptr, _ nativeui.FileRequest) (string, nativeui.EffectStatus) {
				if mode == "cancel drop" {
					t.Error("the dropped file opened a chooser")
				}
				if owner != sheet.hwnd {
					t.Errorf("chooser owner %#x, want sheet %#x", owner, sheet.hwnd)
				}
				if mode == "sheet destroyed in chooser" {
					w.updateSheet(nil, "")
				}
				return input, nativeui.EffectCompleted
			}
			id := t.Name()
			var started bool
			transfer := filebridge.ClaimImport(id, 1<<20, func(string, string) error {
				started = true
				cancelled := make(chan struct{})
				w.post(func() {
					cancelStreamPopup(t, sheet, id)
					close(cancelled)
				})
				select {
				case <-cancelled:
					return nil
				case <-time.After(5 * time.Second):
					return errors.New("timed out waiting for cancellation")
				}
			})
			defer filebridge.Release(id)
			var outcomes []nativeui.EffectStatus
			adapter := &fileWindow{window: w, dataDir: privateDir}
			request := nativeui.FileRequest{StreamPick: &files.StreamPick{Title: "Open data", MaxBytes: 1 << 20}}
			answer := func(result nativeui.FileResult) {
				outcomes = append(outcomes, result.Status)
			}
			if mode == "cancel drop" {
				adapter.streamFile(sheet.hwnd, id, input, request, answer)
			} else {
				adapter.StreamFile(id, request, answer)
			}
			if !slices.Equal(outcomes, []nativeui.EffectStatus{nativeui.EffectCancelled}) || started != (mode != "sheet destroyed in chooser") {
				t.Fatalf("outcomes %v, import opened %t", outcomes, started)
			}
			if handle := transfer.TakeImport(); handle != nil {
				handle.Close()
				t.Fatal("interrupted import published a handle")
			}
			if entries, err := os.ReadDir(privateDir); err != nil || len(entries) != 0 {
				t.Fatalf("partial import survived: %v, %v", entries, err)
			}
			if err := os.Remove(input); err != nil {
				t.Fatalf("selected input is still open: %v", err)
			}
		})
	}
}

func newStreamWindow(t *testing.T, app App) *window {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	// A fixture that closed on this thread may have left WM_QUIT.
	var msg message
	peekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0x12, 0x12, 1)
	w, err := newWindow(app)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.close)
	showWindow.Call(w.hwnd, 1)
	return w
}

func cancelStreamPopup(t *testing.T, owner *window, id string) {
	t.Helper()
	task := streamsByOwner[owner.hwnd]
	if task == nil || task.hwnd == 0 {
		t.Error("no active popup owned by the file window or sheet")
		filebridge.Cancel(id)
		return
	}
	dialog := task.hwnd
	getWindow := user32.NewProc("GetWindow")
	if got, _, _ := getWindow.Call(dialog, 4); got != owner.hwnd { // GW_OWNER
		t.Errorf("progress dialog owner %#x, want %#x", got, owner.hwnd)
	}
	send(dialog, tdmClickButton, idCancel, 0)
}

type interruptedFileSource struct {
	*bytes.Reader
	interrupt func() error
	closed    int
}

func (source *interruptedFileSource) Read(p []byte) (int, error) {
	if source.Len() == 0 {
		return 0, source.interrupt()
	}
	return source.Reader.Read(p)
}

func (source *interruptedFileSource) Close() error {
	source.closed++
	return nil
}
