package windows

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture/shelldrop"
)

func TestWindowShellFileDrop(t *testing.T) {
	source, scratch := t.TempDir(), t.TempDir()
	input, tooBig := filepath.Join(source, "private-drop-\u00e9.bin"), filepath.Join(source, "too-big.bin")
	data := bytes.Repeat([]byte{0x91, 0x00, 0xff}, files.MaxBytes/3+1)
	for path, contents := range map[string][]byte{input: data, tooBig: append(slices.Clone(data), 0)} {
		if err := os.WriteFile(path, contents, 0o600); err != nil {
			t.Fatal(err)
		}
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
	if err != nil {
		t.Fatal(err)
	}
	backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	binding := App{Name: "Files", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(wire string) (string, error) {
			if strings.Contains(wire, filepath.Base(input)) || strings.Contains(wire, filepath.Base(tooBig)) {
				t.Error("selected filename crossed the command boundary")
			}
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
	setWindowPos.Call(w.hwnd, 0, 0, 0, uintptr(w.px(1040)), uintptr(w.px(680)), 0x0016) // NOMOVE|NOZORDER|NOACTIVATE
	w.bindController(scratch)
	w.update()
	w.controller.Start(scratch)
	pump(t, w)
	w.controller.OpenRow(0, 0)
	pump(t, w)
	if len(w.frame.Panes) != 2 || !shellDropsRegistered(w) {
		t.Fatal("the split window did not register for file drops")
	}
	choices := 0
	w.chooseFile = func(owner uintptr, _ nativeui.FileRequest) (string, nativeui.EffectStatus) {
		choices++
		if w.sheet == nil || owner != w.sheet.hwnd || isWindowEnabled(w.hwnd) {
			t.Error("Open was not owned by the modal sheet")
		}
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
	if len(admissions) != 0 {
		t.Fatal("a multiple-file, inactive-pane or non-client drop reached the app")
	}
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
	w.act() // flush WM_SETTEXT changes before the queued drop is dispatched
	pump(t, w)
	if len(admissions) != 1 {
		t.Fatal("a drop captured before the edit reached the app")
	}
	// Open from the master list so the unsaved detail remains under the sheet.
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
		!sheetState.Dirty || sheetState.Values["body"] != "sheet draft" || rootState.Instance != state.Instance ||
		rootState.Values["body"] != "new detail draft" || focused() != edit {
		t.Fatalf("sheet drop changed the owner, draft or focus: admissions %+v, detail %+v, sheet %+v, focus %#x", admissions, rootState, sheetState, focused())
	}
	drop(sheet, sheet.panes[0], tooBig)
	pump(t, w)
	if choices != 0 {
		t.Fatalf("drops used %d choosers", choices)
	}
	sheet.acting().Action(2, importID)
	pump(t, w)
	if len(admissions) != 4 || choices != 1 || admissions[3].FileDrop {
		t.Fatal("ordinary Open did not use the chooser")
	}
	want := []nativeui.EffectStatus{nativeui.EffectCompleted, nativeui.EffectCompleted, nativeui.EffectFailed, nativeui.EffectCancelled}
	if len(results) != len(want) {
		t.Fatalf("got %d file results, want %d", len(results), len(want))
	}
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
	style, _, _ := getWindowLong.Call(w.hwnd, ^uintptr(19)) // GWL_EXSTYLE
	return style&0x10 != 0                                  // WS_EX_ACCEPTFILES
}
