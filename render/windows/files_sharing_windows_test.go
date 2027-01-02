package windows

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture/shelldrop"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"golang.org/x/sys/windows"
)

func TestWindowFileActions(t *testing.T) {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	dir := t.TempDir()
	input, big, output := filepath.Join(dir, "input.TXT"), filepath.Join(dir, "big.txt"), filepath.Join(dir, "output.txt")
	for path, data := range map[string]string{input: "file", big: "too large", output: "old bytes"} {
		mustErr(t, os.WriteFile(path, []byte(data), 0o600))
	}
	type importedFile struct{ name, data, draft string }
	var imported []importedFile
	var results []nativeui.Command
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Files", Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"},
			}}, Actions: []nativeui.Action{
				{ID: "import", Label: "Import", Icon: nativeui.IconFile},
				{ID: "export", Label: "Export", Primary: true},
			}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "import", Commit: true,
					Pick: &files.Pick{Title: "Import text", Extensions: []string{".txt"}, MaxBytes: 4}}}, nil
			},
			"export": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "export",
					Export: &files.Document{Name: "output.txt", MediaType: "text/plain", Data: []byte(request.Values["body"])}}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"import": func(_ context.Context, request nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				imported = append(imported, importedFile{result.File.Name, string(result.File.Data), request.Values["body"]})
				return nativeui.Result{Announcement: "Imported"}, nil
			},
		},
	})
	mustErr(t, err)
	backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	binding := App{Name: "Files", ID: "dev.example.files", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			reply, err := backend.CommandJSON(context.Background(), payload)
			if cmd.Kind == "file-result" {
				results = append(results, cmd)
				if cmd.FileResult.File != nil {
					return "", errors.New("lost reply after import")
				}
			}
			return reply, err
		},
	}
	w, err := newWindow(binding)
	mustErr(t, err)
	t.Cleanup(w.close)
	var selected string
	var choices int
	w.chooseFile = func(owner uintptr, request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		choices++
		mustErrLogIf(t, owner != w.hwnd, "chooser owner %#x, want %#x", owner, w.hwnd)
		w.controller.Action(0, request.ID)
		w.controller.Close(func() { t.Error("allowed close while choosing a file") })
		if selected == "" {
			return "", nativeui.EffectCancelled
		}
		return selected, nativeui.EffectCompleted
	}
	w.controller = nativeframe.NewController(renderer, binding, w, w.runner)
	w.update()
	w.controller.Start(dir)
	pump(t, w)
	initial, _ := w.controller.State(0)
	pane := w.panes[0]
	if choices != 0 || len(pane.commands) != 1 || !shown(pane.primary.hwnd) {
		t.Fatalf("initial file controls, %d dialogs and %d icon commands", choices, len(pane.commands))
	}
	setText(control(t, pane, "body"), "unsaved draft")
	importButton, exportButton := pane.commands[0], pane.primary
	seen := map[string]bool{}
	for i, step := range []struct {
		button *button
		path   string
		status nativeui.EffectStatus
		text   string
	}{
		{importButton, "", nativeui.EffectCancelled, "File task cancelled"},
		{importButton, big, nativeui.EffectFailed, "File access failed"},
		{importButton, input, nativeui.EffectCompleted, "Imported"},
		{exportButton, "", nativeui.EffectCancelled, "File task cancelled"},
		{exportButton, dir, nativeui.EffectFailed, "File access failed"},
		{exportButton, output, nativeui.EffectCompleted, "File saved"},
	} {
		selected = step.path
		send(w.hwnd, wmCommand, uintptr(step.button.id), step.button.hwnd)
		pump(t, w)
		mustErrIf(t, choices != i+1 || len(results) != i+1, "after action %d, got %d dialogs and %d results", i, choices, len(results))
		cmd := results[i]
		mustErrIf(t, cmd.FileID == "" || seen[cmd.FileID] || cmd.FileResult == nil || cmd.FileResult.Status != step.status || (cmd.FileResult.File != nil) != (i == 2),
			"action %d file result %+v (%+v)", i, cmd.FileResult, cmd)
		seen[cmd.FileID] = true
		state, _ := w.controller.State(0)
		if state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != "unsaved draft" || windowText(w.status) != step.text {
			t.Fatalf("after action %d, editor %+v, status %q", i, state, windowText(w.status))
		}
	}
	if want := []importedFile{{"input.TXT", "file", "unsaved draft"}}; !slices.Equal(imported, want) {
		t.Fatalf("imported %+v, want %+v", imported, want)
	}
	if data, err := os.ReadFile(output); err != nil || string(data) != "unsaved draft" {
		t.Fatalf("export wrote %q (%v)", data, err)
	}
}

func TestWindowMultiFileImport(t *testing.T) {
	usePrivateTestDesktop(t)
	input, private := t.TempDir(), t.TempDir()
	wantNames := []string{"second.txt", "first.txt"}
	wantBodies := []string{"abc", "wxyz"}
	var paths []string
	for i, name := range wantNames {
		path := filepath.Join(input, name)
		mustErr(t, os.WriteFile(path, []byte(wantBodies[i]), 0o600))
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
	app, err := nativeui.New("/", nativeui.Route{Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Files", Text: "Files", Actions: []nativeui.Action{{ID: "sheet", Label: "Edit"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/edit"}}, nil
		}},
	},
		nativeui.Route{Path: "/edit",
			Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
				if contract, ok := nativeui.RendererContract(ctx); !ok || contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileMultiImportOperation) != nativeui.SupportAvailable {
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
	mustErr(t, err)
	backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	var outcomes []nativeui.EffectStatus
	binding := App{Name: "Files", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			if cmd.Kind == "file-result" {
				outcomes = append(outcomes, cmd.FileResult.Status)
				mustErrLogIf(t, cmd.FileID == "" || cmd.FileResult.File != nil || strings.Contains(payload, ".txt"),
					"file result crossed the wire with content or missing identity: %s", payload)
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
	mustErrIf(t, sheet == nil, "editor sheet did not open")
	body := control(t, sheet.panes[0], "body")
	setText(body, "unsaved draft")
	setFocus.Call(body)
	w.chooseFiles = func(owner uintptr, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
		issues++
		mustErrLogIf(t, owner != sheet.hwnd || isWindowEnabled(w.hwnd) || request.MultiPick == nil || focused() != body, "multi-file picker did not start from the focused sheet editor")
		setFocus.Call(owner)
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
	mustErrIf(t, !slices.Equal(outcomes, []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectFailed, nativeui.EffectCompleted}) ||
		calls != 1 || draft != "unsaved draft" || len(snapshots) != 2,
		"outcomes %v, continuations %d, draft %q, snapshots %d", outcomes, calls, draft, len(snapshots))
	for _, path := range paths {
		mustErr(t, os.Remove(path))
	}
	for i, snapshot := range snapshots {
		if info := snapshot.Info(); info.Name != wantNames[i] || info.Size != int64(len(wantBodies[i])) {
			t.Fatalf("snapshot %d metadata: %+v", i, info)
		}
		reader, err := snapshot.Open()
		mustErr(t, err)
		got, err := io.ReadAll(reader)
		reader.Close()
		mustErrIf(t, err != nil || string(got) != wantBodies[i], "snapshot %d bytes: %q, %v", i, got, err)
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
	adapter.StreamFile(id, nativeui.FileRequest{MultiPick: pick}, func(nativeui.FileResult) { t.Error("destroyed window received a result") })
	mustErrIf(t, filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil, "owner destruction left an accessible transfer")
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
		mustErr(t, os.WriteFile(path, []byte("abc"), 0o600))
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
	mustErrIf(t, status != nativeui.EffectCancelled || transfer.BorrowMultiImport() != nil || filebridge.Check(id) == nil,
		"cancelled selection left an accessible transfer: %q", status)
	if entries, err := os.ReadDir(private); err != nil || len(entries) != 0 {
		t.Fatalf("cancelled selection left snapshots: %v, %v", entries, err)
	}
}

func TestWindowStreamFilesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	input, output := filepath.Join(dir, "input.bin"), filepath.Join(dir, "output.bin")
	data := bytes.Repeat([]byte{0x93, 0xa7, 0x00, 0xff, 0x1b}, 275_003)
	for path, contents := range map[string][]byte{input: data, output: []byte("previous output")} {
		mustErr(t, os.WriteFile(path, contents, 0o600))
	}
	var snapshot *files.Handle
	var draft string
	defer func() { snapshot.Close() }()
	form := &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"}}}
	app, err := nativeui.New("/", nativeui.Route{Path: "/",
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
	mustErr(t, err)
	backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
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
		mustErrLogIf(t, owner != sheet.hwnd || isWindowEnabled(w.hwnd), "chooser owner %#x, want enabled sheet %#x over disabled window", owner, sheet.hwnd)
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
	mustErrIf(t, snapshot == nil || snapshot.Info().Name != "input.bin" || snapshot.Info().Size != int64(len(data)) || draft != "sheet draft",
		"imported snapshot %v with draft %q", snapshot, draft)
	mustErr(t, os.Remove(input))
	selected = output
	sheet.acting().Action(1, "export")
	pump(t, w)
	got, err := os.ReadFile(output)
	if err != nil || sha256.Sum256(got) != sha256.Sum256(data) {
		t.Fatalf("round trip wrote %d bytes, hash %x: %v", len(got), sha256.Sum256(got), err)
	}
	want := []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectCompleted, nativeui.EffectCompleted}
	mustErrIf(t, choices != len(want) || !slices.Equal(outcomes, want), "%d chooser calls, outcomes %v, want %v", choices, outcomes, want)
	afterRoot, _ := w.controller.State(0)
	sheetState, _ := w.controller.State(1)
	mustErrIf(t, w.sheet != sheet || afterRoot.Instance != rootState.Instance || afterRoot.Values["body"] != "baseline" ||
		!sheetState.Dirty || sheetState.Values["body"] != "sheet draft",
		"file tasks changed the window or sheet: root %+v, sheet %+v", afterRoot, sheetState)
	mustErr(t, snapshot.Close())
	if entries, err := os.ReadDir(privateDir); err != nil || len(entries) != 0 {
		t.Fatalf("private copy survived Close: %v, %v", entries, err)
	}
}

func TestWindowStreamExportInterrupted(t *testing.T) {
	for _, mode := range []string{"cancel", "read error", "owner destroyed", "dialog closed by Windows"} {
		t.Run(mode, func(t *testing.T) {
			var logged bytes.Buffer
			log.SetOutput(io.MultiWriter(os.Stderr, &logged))
			defer log.SetOutput(os.Stderr)
			dir := t.TempDir()
			destination := filepath.Join(dir, "output.bin")
			prior := []byte("previous output")
			mustErr(t, os.WriteFile(destination, prior, 0o600))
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
						switch mode {
						case "owner destroyed":
							w.close()
						case "dialog closed by Windows":
							postQuitMessage.Call(0)
						default:
							cancelStreamPopup(t, w, id)
						}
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
				"dialog closed by Windows": {nativeui.EffectFailed},
			}[mode]
			discardQuit()
			if got := strings.Contains(logged.String(), "progress dialog closed before the file transfer ended: HRESULT 0x"); got != (mode == "dialog closed by Windows") {
				t.Errorf("%s: dialog result logged %t: %q", mode, got, logged.String())
			}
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

func TestDiscardQuitWithQueuedMessage(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var msg message
	next := func() bool {
		got, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1)
		return got != 0
	}
	for next() {
	}
	queued, _, err := user32.NewProc("PostThreadMessageW").Call(uintptr(windows.GetCurrentThreadId()), 0x8001, 0, 0)
	mustErrIf(t, queued == 0, "queue a thread message: %v", err)
	postQuitMessage.Call(0)
	discardQuit()
	for next() {
		mustErrLogIf(t, msg.Message == wmQuit, "WM_QUIT survived behind a queued message and would close the next dialog")
	}
}

func TestStreamCancelAfterRename(t *testing.T) {
	dir := t.TempDir()
	source, destination := filepath.Join(dir, "source"), filepath.Join(dir, "destination")
	mustErr(t, os.WriteFile(source, []byte("committed"), 0o600))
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
	mustErrIf(t, !task.cancelClicked() || ctx.Err() != nil, "Cancel interrupted an already committed export")
	if content, err := os.ReadFile(destination); err != nil || string(content) != "committed" {
		t.Fatalf("destination = %q, error = %v", content, err)
	}
}

func TestWindowStreamImportInterrupted(t *testing.T) {
	for _, mode := range []string{"cancel", "cancel drop", "sheet destroyed in chooser"} {
		t.Run(mode, func(t *testing.T) {
			input := filepath.Join(t.TempDir(), "input.bin")
			mustErr(t, os.WriteFile(input, []byte("input"), 0o600))
			privateDir := t.TempDir()
			w := newStreamWindow(t, App{Name: "Files"})
			instance, err := initWindowClass()
			mustErr(t, err)
			sheet, err := newTopLevel(w.app, w, instance, 0)
			mustErr(t, err)
			w.sheet = sheet
			enableWindow.Call(w.hwnd, 0)
			showWindow.Call(sheet.hwnd, 1)
			w.chooseFile = func(owner uintptr, _ nativeui.FileRequest) (string, nativeui.EffectStatus) {
				mustErrLogIf(t, mode == "cancel drop", "the dropped file opened a chooser")
				mustErrLogIf(t, owner != sheet.hwnd, "chooser owner %#x, want sheet %#x", owner, sheet.hwnd)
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
			answer := func(result nativeui.FileResult) { outcomes = append(outcomes, result.Status) }
			if mode == "cancel drop" {
				adapter.streamFile(sheet.hwnd, id, input, request, answer)
			} else {
				adapter.StreamFile(id, request, answer)
			}
			mustErrIf(t, !slices.Equal(outcomes, []nativeui.EffectStatus{nativeui.EffectCancelled}) || started != (mode != "sheet destroyed in chooser"),
				"outcomes %v, import opened %t", outcomes, started)
			if handle := transfer.TakeImport(); handle != nil {
				handle.Close()
				t.Fatal("interrupted import published a handle")
			}
			if entries, err := os.ReadDir(privateDir); err != nil || len(entries) != 0 {
				t.Fatalf("partial import survived: %v, %v", entries, err)
			}
			mustErrf(t, os.Remove(input), "selected input is still open")
		})
	}
}

func newStreamWindow(t *testing.T, app App) *window {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	// A fixture that closed on this thread may have left WM_QUIT.
	discardQuit()
	w, err := newWindow(app)
	mustErr(t, err)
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
	if got, _, _ := getWindow.Call(dialog, 4); got != owner.hwnd {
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
		mustErr(t, os.MkdirAll(filepath.Dir(full), 0o700))
		mustErr(t, os.WriteFile(full, []byte(body), 0o600))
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
				if contract, ok := nativeui.RendererContract(ctx); !ok || contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileFolderImportOperation) != nativeui.SupportAvailable {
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
					ID:         "folder",
					FolderPick: &files.FolderPick{Title: "Choose folder", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 64, Recursive: true},
				}}, nil
			}},
			Files: map[string]nativeui.FileRespond{"folder": func(_ context.Context, request nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				calls++
				snapshots, draft = slices.Clone(result.Handles), request.Values["body"]
				return nativeui.Result{Announcement: "Imported folder"}, nil
			}},
		},
	)
	mustErr(t, err)
	backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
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
				mustErrLogIf(t, cmd.FileID == "" || cmd.FileResult.File != nil || strings.Contains(payload, ".txt") || strings.Contains(payload, input),
					"file result crossed the wire with content, path, or missing identity: %s", payload)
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
	mustErrIf(t, sheet == nil, "editor sheet did not open")
	body := control(t, sheet.panes[0], "body")
	setText(body, "unsaved draft")
	setFocus.Call(body)
	w.chooseFolder = func(owner uintptr, request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		issues++
		mustErrLogIf(t, owner != sheet.hwnd || isWindowEnabled(w.hwnd) || request.FolderPick == nil || focused() != body, "folder picker did not start from the focused sheet editor")
		setFocus.Call(owner)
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
	mustErrIf(t, !slices.Equal(outcomes, []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectFailed, nativeui.EffectCompleted}) ||
		calls != 1 || draft != "unsaved draft" || len(snapshots) != 3,
		"outcomes %v, continuations %d, draft %q, snapshots %d", outcomes, calls, draft, len(snapshots))
	mustErr(t, os.RemoveAll(input))
	wantNames := []string{"alpha.txt", "sub/mid.txt", "zeta.txt"}
	wantBodies := []string{"first", "mid", "last"}
	for i, snapshot := range snapshots {
		if info := snapshot.Info(); info.Name != wantNames[i] || info.Size != int64(len(wantBodies[i])) {
			t.Fatalf("snapshot %d metadata: %+v", i, info)
		}
		reader, err := snapshot.Open()
		mustErr(t, err)
		got, err := io.ReadAll(reader)
		reader.Close()
		mustErrIf(t, err != nil || string(got) != wantBodies[i], "snapshot %d bytes: %q, %v", i, got, err)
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
	mustErr(t, os.WriteFile(filepath.Join(input, "a.txt"), []byte("abc"), 0o600))
	pick := &files.FolderPick{Title: "Choose folder", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}
	id := t.Name()
	transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
	defer filebridge.Release(id)
	w.chooseFolder = func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus) {
		w.destroy()
		return input, nativeui.EffectCompleted
	}
	adapter := &fileWindow{window: w, dataDir: private}
	adapter.StreamFile(id, nativeui.FileRequest{FolderPick: pick}, func(nativeui.FileResult) { t.Error("destroyed window received a folder result") })
	mustErrIf(t, filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil, "owner destruction left an accessible folder transfer")
	if entries, err := os.ReadDir(private); err != nil || len(entries) != 0 {
		t.Fatalf("owner destruction left snapshots: %v, %v", entries, err)
	}
}

func TestWindowFolderImportCancelsAfterFirstCopy(t *testing.T) {
	usePrivateTestDesktop(t)
	w := newStreamWindow(t, App{Name: "Files"})
	input, private := t.TempDir(), t.TempDir()
	for _, name := range []string{"a.txt", "b.txt"} {
		mustErr(t, os.WriteFile(filepath.Join(input, name), []byte("abc"), 0o600))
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
	mustErrIf(t, status != nativeui.EffectCancelled || transfer.BorrowMultiImport() != nil || filebridge.Check(id) == nil,
		"cancelled folder import left an accessible transfer: %q", status)
	if entries, err := os.ReadDir(private); err != nil || len(entries) != 0 {
		t.Fatalf("cancelled folder import left snapshots: %v, %v", entries, err)
	}
}

func TestWindowDocumentBookmarksRestartReopenAndForget(t *testing.T) {
	usePrivateTestDesktop(t)
	docDir, dataDir := t.TempDir(), t.TempDir()
	docPath := filepath.Join(docDir, "notes.txt")
	bigPath := filepath.Join(docDir, "big.txt")
	badExtPath := filepath.Join(docDir, "wrong.bin")
	mustErr(t, os.WriteFile(docPath, []byte("initial bookmark text"), 0o600))
	mustErr(t, os.WriteFile(bigPath, []byte(strings.Repeat("x", 100)), 0o600))
	mustErr(t, os.WriteFile(badExtPath, []byte("bin"), 0o600))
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
					mustErrLogIf(t, !ok || contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileBookmarkOperation) != nativeui.SupportAvailable,
						"Win32 did not advertise files/v1 bookmarks")
					return nativeui.Screen{
						Title: "Edit",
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
		mustErr(t, err)
		return app
	}
	openSession := func() (*window, *window, uintptr) {
		app := buildApp()
		backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
		mustErr(t, err)
		binding := App{
			Name: "Docs", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
			Command: func(payload string) (string, error) {
				var cmd nativeui.Command
				if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
					return "", err
				}
				if cmd.Kind == "file-result" {
					lower := strings.ToLower(payload)
					mustErrLogIf(t, strings.Contains(lower, strings.ToLower(docDir)) || strings.Contains(lower, strings.ToLower(dataDir)) || strings.Contains(payload, `\\`),
						"OS path leaked on wire: %s", payload)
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
		mustErrIf(t, sheet == nil, "editor sheet did not open")
		body := control(t, sheet.panes[0], "body")
		setText(body, "unsaved draft")
		setFocus.Call(body)
		return w, sheet, body
	}
	w1, sheet1, body1 := openSession()
	pickAttempt := 0
	w1.chooseFile = func(owner uintptr, request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		pickAttempt++
		mustErrLogIf(t, owner != sheet1.hwnd || request.PickBookmark == nil, "unexpected pick owner or request: %#x %+v", owner, request)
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
	mustErrIf(t, savedID == "", "bookmark was not created")
	sheet1.acting().Action(1, "list")
	pump(t, w1)
	mustErrIf(t, len(listed) != 1 || listed[0].ID != savedID || listed[0].Status != files.BookmarkActive, "session 1 list = %+v", listed)
	w1.close()
	mustErr(t, os.WriteFile(docPath, []byte("updated across restart"), 0o600))
	w2, sheet2, body2 := openSession()
	sheet2.acting().Action(1, "reopen")
	pump(t, w2)
	mustErrIf(t, reopenedBody != "updated across restart", "reopenedBody = %q, want %q", reopenedBody, "updated across restart")
	if state, _ := w2.controller.State(1); !state.Dirty || state.Values["body"] != "unsaved draft" || focused() != body2 {
		t.Fatalf("reopen changed draft or focus: %+v focus=%#x want=%#x", state, focused(), body2)
	}
	mustErr(t, os.Remove(docPath))
	sheet2.acting().Action(1, "reopen")
	pump(t, w2)
	mustErrIf(t, expiredGrant != files.BookmarkExpired, "expiredGrant = %q, want %q", expiredGrant, files.BookmarkExpired)
	doc2 := filepath.Join(docDir, "second.txt")
	mustErr(t, os.WriteFile(doc2, []byte("second"), 0o600))
	w2.chooseFile = func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus) {
		return doc2, nativeui.EffectCompleted
	}
	sheet2.acting().Action(1, "pick")
	pump(t, w2)
	sheet2.acting().Action(1, "forget")
	pump(t, w2)
	mustErrIf(t, !forgotten, "forget did not settle with revoked status")
	entries, err := os.ReadDir(dataDir)
	mustErrIf(t, err != nil || len(entries) != 1 || entries[0].Name() != "document_bookmarks.json", "unexpected files in dataDir: %v (%v)", entries, err)
}

func TestWindowBookmarkPickOwnerDestroyedStoresNothing(t *testing.T) {
	usePrivateTestDesktop(t)
	w := newStreamWindow(t, App{Name: "Docs"})
	docPath := filepath.Join(t.TempDir(), "doc.txt")
	dataDir := t.TempDir()
	mustErr(t, os.WriteFile(docPath, []byte("abc"), 0o600))
	w.chooseFile = func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus) {
		w.destroy()
		return docPath, nativeui.EffectCompleted
	}
	adapter := &fileWindow{window: w, dataDir: dataDir}
	adapter.StreamFile(t.Name(), nativeui.FileRequest{
		PickBookmark: &files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64},
	}, func(nativeui.FileResult) { t.Error("destroyed window received a bookmark result") })
	listed := winhost.ListBookmarks(context.Background(), dataDir)
	mustErrIf(t, listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 0, "destroyed owner stored a bookmark: %+v", listed)
}

func TestWindowBookmarkReopenCancelStopsTransfer(t *testing.T) {
	usePrivateTestDesktop(t)
	w := newStreamWindow(t, App{Name: "Docs"})
	dataDir := t.TempDir()
	docPath := filepath.Join(t.TempDir(), "doc.txt")
	mustErr(t, os.WriteFile(docPath, []byte("hello world"), 0o600))
	created := winhost.CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64})
	mustErrIf(t, created.Status != nativeui.EffectCompleted || created.Bookmark == nil, "CreateBookmark = %+v", created)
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
	adapter.StreamFile(id, nativeui.FileRequest{ReopenBookmark: reopen}, func(result nativeui.FileResult) { got = result })
	mustErrIf(t, got.Status != nativeui.EffectCancelled || got.GrantStatus != "" || transfer.TakeImport() != nil || filebridge.Check(id) == nil,
		"cancelled reopen left a live transfer or bad result: %+v", got)
}

func TestWindowBookmarkPickDestroyedBeforeDrainRollsBackOnDisk(t *testing.T) {
	usePrivateTestDesktop(t)
	w := newStreamWindow(t, App{Name: "Docs"})
	docPath := filepath.Join(t.TempDir(), "orphan.txt")
	dataDir := t.TempDir()
	mustErr(t, os.WriteFile(docPath, []byte("orphan"), 0o600))
	w.chooseFile = func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus) {
		return docPath, nativeui.EffectCompleted
	}
	answered := false
	adapter := &fileWindow{window: w, dataDir: dataDir}
	adapter.StreamFile(t.Name(), nativeui.FileRequest{
		PickBookmark: &files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64},
	}, func(nativeui.FileResult) { answered = true })
	w.fileWorkers.Wait()
	w.work.Lock()
	queued := len(w.work.queue)
	w.work.Unlock()
	mustErrIf(t, queued == 0, "expected queued bookmark completion callback before destroy")
	if listed := winhost.ListBookmarks(context.Background(), dataDir); listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 {
		t.Fatalf("expected persisted bookmark before destroy, got %+v", listed)
	}
	w.destroy()
	mustErrIf(t, answered, "destroyed window unexpectedly delivered bookmark completion")
	if listed := winhost.ListBookmarks(context.Background(), dataDir); listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 0 {
		t.Fatalf("orphaned bookmark survived Win32 destroy: %+v", listed)
	}
}

func TestWindowBookmarkPickClosingDrainRollsBackOnDisk(t *testing.T) {
	usePrivateTestDesktop(t)
	w := newStreamWindow(t, App{Name: "Docs"})
	docPath := filepath.Join(t.TempDir(), "closing.txt")
	dataDir := t.TempDir()
	mustErr(t, os.WriteFile(docPath, []byte("closing"), 0o600))
	w.chooseFile = func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus) {
		return docPath, nativeui.EffectCompleted
	}
	answered := false
	adapter := &fileWindow{window: w, dataDir: dataDir}
	adapter.StreamFile(t.Name(), nativeui.FileRequest{
		PickBookmark: &files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64},
	}, func(nativeui.FileResult) { answered = true })
	w.fileWorkers.Wait()
	if listed := winhost.ListBookmarks(context.Background(), dataDir); listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 {
		t.Fatalf("expected persisted bookmark before closing drain, got %+v", listed)
	}
	w.closing = true
	w.drain()
	w.destroy()
	mustErrIf(t, answered, "closing window unexpectedly delivered bookmark completion")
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
	mustErrIf(t, applyRan || !cancelRan, "postCancelable after close: applyRan=%v cancelRan=%v, want false/true", applyRan, cancelRan)
}

func TestWindowShellFileDrop(t *testing.T) {
	source, scratch := t.TempDir(), t.TempDir()
	input, tooBig := filepath.Join(source, "private-drop-\u00e9.bin"), filepath.Join(source, "too-big.bin")
	data := bytes.Repeat([]byte{0x91, 0x00, 0xff}, files.MaxBytes/3+1)
	for path, contents := range map[string][]byte{input: data, tooBig: append(slices.Clone(data), 0)} {
		mustErr(t, os.WriteFile(path, contents, 0o600))
	}
	var admissions, results []nativeui.Command
	var imported []string
	const importID = "import"
	importAction := nativeui.Action{ID: importID, Label: "Import"}
	handlers := map[string]nativeui.Handle{importID: func(context.Context, nativeui.Request) (nativeui.Result, error) {
		return nativeui.Result{Files: &nativeui.FileRequest{ID: importID, StreamPick: &files.StreamPick{
			Title: "Open data", Extensions: []string{".bin"}, MaxBytes: int64(len(data)),
		}}}, nil
	}, "sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
		return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
	}}
	respond := map[string]nativeui.FileRespond{importID: func(_ context.Context, req nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
		defer result.Handle.Close()
		if result.File != nil || result.Handle == nil || result.Handle.Info().Name != filepath.Base(input) {
			return nativeui.Result{}, fmt.Errorf("import did not receive the expected stream handle")
		}
		r, err := result.Handle.Open()
		if err != nil {
			return nativeui.Result{}, err
		}
		defer r.Close()
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, data) {
			return nativeui.Result{}, fmt.Errorf("import read %d bytes: %v", len(got), err)
		}
		imported = append(imported, req.Values["body"])
		return nativeui.Result{Announcement: "Imported"}, nil
	}}
	editor := func(path string) nativeui.Route {
		return nativeui.Route{Path: path, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Files", FileDropAction: importID,
				Actions: []nativeui.Action{importAction},
				Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "multiline"}}}}, nil
		}, Actions: handlers, Files: respond}
	}
	app, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Root", FileDropAction: importID,
			Actions: []nativeui.Action{importAction, {ID: "sheet", Label: "Open sheet"}},
			List:    &nativeui.List{Rows: []nativeui.Row{{ID: "detail", Title: "Detail", Destination: "/detail"}}}}, nil
	}, Actions: handlers, Files: respond}, editor("/detail"), editor("/sheet"))
	mustErr(t, err)
	backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	binding := App{Name: "Files", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(wire string) (string, error) {
			mustErrLogIf(t, strings.Contains(wire, filepath.Base(input)) || strings.Contains(wire, filepath.Base(tooBig)), "selected filename crossed the command boundary")
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(wire), &cmd); err != nil {
				return "", err
			}
			switch cmd.Kind {
			case "hello":
				if ops := cmd.Hello.Operations[nativeui.CapabilityFiles]; !slices.Equal(ops, []string{nativeui.FileStreamOperation, nativeui.FileDropOperation, nativeui.FileMultiImportOperation, nativeui.FileFolderImportOperation, nativeui.FileBookmarkOperation}) {
					t.Errorf("advertised file operations %v", ops)
				}
			case "action":
				if cmd.Action == importID {
					admissions = append(admissions, cmd)
				}
			case "file-result":
				results = append(results, cmd)
			}
			return backend.CommandJSON(context.Background(), wire)
		}}
	w := newStreamWindow(t, binding)
	setWindowPos.Call(w.hwnd, 0, 0, 0, uintptr(w.px(1040)), uintptr(w.px(680)), 0x0016)
	w.bindController(scratch)
	w.update()
	w.controller.Start(scratch)
	pump(t, w)
	w.controller.OpenRow(0, 0)
	pump(t, w)
	mustErrIf(t, len(w.frame.Panes) != 2 || !shellDropsRegistered(w), "the split window did not register for file drops")
	choices := 0
	w.chooseFile = func(owner uintptr, _ nativeui.FileRequest) (string, nativeui.EffectStatus) {
		choices++
		mustErrLogIf(t, w.sheet == nil || owner != w.sheet.hwnd || isWindowEnabled(w.hwnd), "Open was not owned by the modal sheet")
		return "", nativeui.EffectCancelled
	}
	drop := func(target *window, p *pane, paths ...string) {
		t.Helper()
		shelldrop.SendShellDrop(t, target.hwnd, int(p.bounds.Left)+1, int(p.bounds.Top)+1, false, paths...)
	}
	detail := w.panes[1]
	edit := control(t, detail, "body")
	setFocus.Call(edit)
	setText(edit, "detail draft")
	drop(w, detail, input, tooBig)
	drop(w, w.panes[0], input)
	shelldrop.SendShellDrop(t, w.hwnd, int(detail.bounds.Left)+1, 1, true, input)
	pump(t, w)
	mustErrIf(t, len(admissions) != 0, "a multiple-file, inactive-pane or non-client drop reached the app")
	if focused() != edit {
		t.Fatalf("detail editor could not take focus: got %#x, want %#x", focused(), edit)
	}
	drop(w, detail, input)
	pump(t, w)
	if !slices.Equal(imported, []string{"detail draft"}) {
		t.Fatalf("detail drop imported drafts %v, file outcomes %+v, status %q", imported, results, w.frame.Status)
	}
	state, _ := w.controller.State(1)
	if len(admissions) != 1 || !admissions[0].FileDrop || admissions[0].Instance != state.Instance ||
		admissions[0].Values["body"] != "detail draft" || !state.Dirty || state.Values["body"] != "detail draft" || focused() != edit {
		t.Fatalf("detail drop changed its editor or focus: admissions %+v, state %+v, focus %#x, want %#x", admissions, state, focused(), edit)
	}
	drop(w, detail, input)
	setText(edit, "new detail draft")
	w.act()
	pump(t, w)
	mustErrIf(t, len(admissions) != 1, "a drop captured before the edit reached the app")
	w.controller.Action(0, "sheet")
	pump(t, w)
	sheet := w.sheet
	if sheet == nil {
		t.Fatalf("the sheet did not open: %+v", w.frame)
	}
	if shellDropsRegistered(w) || isWindowEnabled(w.hwnd) || !shellDropsRegistered(sheet) {
		t.Fatalf("drop registration: root registered %t, root enabled %t, sheet registered %t, sheet pane %+v",
			shellDropsRegistered(w), isWindowEnabled(w.hwnd), shellDropsRegistered(sheet), sheet.frame.Panes[0])
	}
	drop(w, detail, input)
	edit = control(t, sheet.panes[0], "body")
	setFocus.Call(edit)
	setText(edit, "sheet draft")
	drop(sheet, sheet.panes[0], input)
	pump(t, w)
	if !slices.Equal(imported, []string{"detail draft", "sheet draft"}) {
		t.Fatalf("sheet drop imported drafts %v, file outcomes %+v, status %q", imported, results, w.frame.Status)
	}
	rootState, _ := w.controller.State(1)
	sheetState, _ := w.controller.State(2)
	if len(admissions) != 2 || admissions[1].Instance != sheetState.Instance || !admissions[1].FileDrop || w.sheet != sheet ||
		!sheetState.Dirty || sheetState.Values["body"] != "sheet draft" || rootState.Instance != state.Instance || rootState.Values["body"] != "new detail draft" || focused() != edit {
		t.Fatalf("sheet drop changed the owner, draft or focus: admissions %+v, detail %+v, sheet %+v, focus %#x", admissions, rootState, sheetState, focused())
	}
	drop(sheet, sheet.panes[0], tooBig)
	pump(t, w)
	mustErrIf(t, choices != 0, "drops used %d choosers", choices)
	sheet.acting().Action(2, importID)
	pump(t, w)
	mustErrIf(t, len(admissions) != 4 || choices != 1 || admissions[3].FileDrop, "ordinary Open did not use the chooser")
	want := []nativeui.EffectStatus{nativeui.EffectCompleted, nativeui.EffectCompleted, nativeui.EffectFailed, nativeui.EffectCancelled}
	mustErrIf(t, len(results) != len(want), "got %d file results, want %d", len(results), len(want))
	for i, result := range results {
		if result.FileID == "" || result.FileResult.Status != want[i] || result.FileResult.File != nil || filebridge.Check(result.FileID) == nil {
			t.Fatalf("file result %d did not settle as %s: %+v", i, want[i], result)
		}
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Fatalf("imports left scratch files: %v, %v", entries, err)
	}
}

func shellDropsRegistered(w *window) bool {
	style, _, _ := getWindowLong.Call(w.hwnd, ^uintptr(19))
	return style&0x10 != 0
}

func TestWindowStreamShareRoundTripAndCleanup(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "large-report.bin")
	payload := bytes.Repeat([]byte{0x41, 0x9c, 0x00, 0xfe, 0x73}, 300_000)
	mustErr(t, os.WriteFile(inputPath, payload, 0o600))
	var snapshot *files.Handle
	defer func() { snapshot.Close() }()
	var outcomes []nativeui.ServiceResult
	uiApp, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Stream Share",
				Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"}}},
				Actions: []nativeui.Action{{ID: "import", Label: "Import"}, {ID: "share", Label: "Share", Primary: true}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:         "import",
					StreamPick: &files.StreamPick{Title: "Choose large file", Extensions: []string{".bin"}, MaxBytes: 4 << 20},
				}}, nil
			},
			"share": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID:    "share",
					Share: &sharing.Request{Title: "Win32 large share", Text: "Attached binary", StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(snapshot)}},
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
	binding := App{
		Name:  "StreamShare",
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
	w := newStreamWindow(t, binding)
	mustErrIf(t, w.services.ShareFiles != nil && w.services.ShareStreamFiles == nil, "Win32 platformServices omitted ShareStreamFiles while ShareFiles is available")
	stageTemp := t.TempDir()
	var mu sync.Mutex
	var mode string
	var gotHash [32]byte
	var gotName string
	var presentedReady chan struct{}
	if w.cancelShare != nil {
		w.cancelShare()
		w.shareWorkers.Wait()
	}
	shareCtx, cancelShare := context.WithCancel(t.Context())
	w.cancelShare = cancelShare
	w.services.ShareStreamFiles = winhost.StreamFileSharer(
		shareCtx,
		func(use func(uintptr)) { use(w.dialogOwner()) },
		w.post,
		winhost.ShareStreamOptions{
			TempDir: stageTemp,
			Workers: &w.shareWorkers,
			Present: func(ctx context.Context, owner uintptr, title, text string, paths []string, answer func(nativeui.EffectStatus)) {
				if owner != w.hwnd || len(paths) != 1 || title != "Win32 large share" || text != "Attached binary" {
					t.Errorf("unexpected Win32 share presentation: owner=%#x paths=%v title=%q text=%q", owner, paths, title, text)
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
				currentMode := mode
				ready := presentedReady
				mu.Unlock()
				if ready != nil {
					close(ready)
				}
				switch currentMode {
				case "complete":
					answer(nativeui.EffectCompleted)
				case "fail":
					answer(nativeui.EffectFailed)
				case "cancel":
					go func() {
						<-ctx.Done()
						answer(nativeui.EffectCancelled)
					}()
				}
			},
		},
	)
	w.chooseFile = func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus) {
		return inputPath, nativeui.EffectCompleted
	}
	privateDir := t.TempDir()
	w.controller = nativeframe.NewController(renderer, binding, &fileWindow{window: w, dataDir: privateDir}, w.runner)
	w.update()
	w.controller.Start(privateDir)
	pump(t, w)
	mustErrIf(t, !slices.Contains(advertised, sharing.ShareStreamFiles), "Win32 hello did not advertise stream-files: %v", advertised)
	body := control(t, w.panes[0], "body")
	setText(body, "unsaved win32 draft")
	w.act().Action(0, "import")
	pump(t, w)
	mustErrIf(t, snapshot == nil || snapshot.Info().Size != int64(len(payload)), "import failed: snapshot=%v", snapshot)
	mustErr(t, os.Remove(inputPath))
	waitOutcomes := func(want int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for len(outcomes) < want && time.Now().Before(deadline) {
			pump(t, w)
			time.Sleep(10 * time.Millisecond)
		}
		mustErrIf(t, len(outcomes) != want, "outcomes = %d, want %d (%+v)", len(outcomes), want, outcomes)
	}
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
	mode, presentedReady = "complete", nil
	mu.Unlock()
	w.controller.Action(0, "share")
	waitOutcomes(1)
	if outcomes[0].Status != nativeui.EffectCompleted || gotName != "large-report.bin" || gotHash != sha256.Sum256(payload) {
		t.Fatalf("win32 stream share mismatch: outcome=%+v name=%q", outcomes[0], gotName)
	}
	assertStageEmpty("completed share")
	state, _ := w.controller.State(0)
	mustErrIf(t, !state.Dirty || state.Values["body"] != "unsaved win32 draft", "draft not preserved after win32 stream share: %+v", state)
	mu.Lock()
	mode, presentedReady = "fail", nil
	mu.Unlock()
	w.controller.Action(0, "share")
	waitOutcomes(2)
	if outcomes[1].Status != nativeui.EffectFailed {
		t.Fatalf("expected failed outcome, got %+v", outcomes[1])
	}
	assertStageEmpty("failed share")
	ready := make(chan struct{})
	mu.Lock()
	mode, presentedReady = "cancel", ready
	mu.Unlock()
	w.controller.Action(0, "share")
	pumpUntil(t, w, func() bool {
		select {
		case <-ready:
			return true
		default:
			return false
		}
	})
	w.controller.CancelStreamShare()
	waitOutcomes(3)
	if outcomes[2].Status != nativeui.EffectCancelled {
		t.Fatalf("expected cancelled outcome, got %+v", outcomes[2])
	}
	assertStageEmpty("cancelled share")
	closeReady := make(chan struct{})
	mu.Lock()
	mode, presentedReady = "cancel", closeReady
	mu.Unlock()
	w.controller.Action(0, "share")
	pumpUntil(t, w, func() bool {
		select {
		case <-closeReady:
			return true
		default:
			return false
		}
	})
	if !w.controller.Busy() || !w.controller.SharingStreamFiles() {
		t.Fatalf("expected active streamed share: busy=%t sharing=%t", w.controller.Busy(), w.controller.SharingStreamFiles())
	}
	mustErrIf(t, w.busyForClose(), "busyForClose returned true during active streamed share")
	w.appWindows = &appWindows{main: &window{}, secondary: w}
	t.Cleanup(func() { w.appWindows = nil })
	w.ask = func(nativeframe.LeavePrompt) string { return "discard" }
	proceeded, cancelledClose := false, false
	w.checkClose(func() { proceeded = true }, func() { cancelledClose = true })
	pumpUntil(t, w, func() bool { return proceeded || cancelledClose })
	mustErrIf(t, cancelledClose || !proceeded, "checkClose during active streamed share: proceeded=%t cancelled=%t", proceeded, cancelledClose)
	waitOutcomes(4)
	if outcomes[3].Status != nativeui.EffectCancelled || w.controller.SharingStreamFiles() {
		t.Fatalf("expected checkClose to cancel streamed share: outcome=%+v sharing=%t", outcomes[3], w.controller.SharingStreamFiles())
	}
	assertStageEmpty("checkClose cancelled share")
}
