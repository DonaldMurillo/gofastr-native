package windows

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestWindowFileActions(t *testing.T) {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	dir := t.TempDir()
	input, big, output := filepath.Join(dir, "input.TXT"), filepath.Join(dir, "big.txt"), filepath.Join(dir, "output.txt")
	for path, data := range map[string]string{input: "file", big: "too large", output: "old bytes"} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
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
	if err != nil {
		t.Fatal(err)
	}
	backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.close)
	var selected string
	var choices int
	w.chooseFile = func(owner uintptr, request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		choices++
		if owner != w.hwnd {
			t.Errorf("chooser owner %#x, want %#x", owner, w.hwnd)
		}
		// A modal dialog pumps messages while it is open. A repeated action
		// or close request must leave the current request and draft in place.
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
		if choices != i+1 || len(results) != i+1 {
			t.Fatalf("after action %d, got %d dialogs and %d results", i, choices, len(results))
		}
		cmd := results[i]
		if cmd.FileID == "" || seen[cmd.FileID] || cmd.FileResult == nil || cmd.FileResult.Status != step.status || (cmd.FileResult.File != nil) != (i == 2) {
			t.Fatalf("action %d file result %+v (%+v)", i, cmd.FileResult, cmd)
		}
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
