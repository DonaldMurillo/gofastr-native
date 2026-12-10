package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestScreenFileActions(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input.TXT")
	big := filepath.Join(dir, "big.txt")
	output := filepath.Join(dir, "output.txt")
	for path, data := range map[string]string{input: "file", big: "too large", output: "old bytes"} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var imported []string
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
				imported = append(imported, request.Values["body"]+" "+result.File.Name+" "+string(result.File.Data))
				return nativeui.Result{Announcement: "Imported"}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var results []nativeui.Command
	var runtime *nativeui.Runtime
	binding := nativeframe.App{Name: "Files", ID: "dev.example.files", Root: app.Root,
		Start: func(string) error {
			var err error
			runtime, err = nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
			return err
		},
		Stop: func() error { return nil },
		Command: func(payload string) (string, error) {
			reply, err := runtime.CommandJSON(context.Background(), payload)
			var cmd nativeui.Command
			if decodeErr := json.Unmarshal([]byte(payload), &cmd); decodeErr != nil {
				t.Fatal(decodeErr)
			}
			if cmd.Kind == "file-result" {
				results = append(results, cmd)
				if len(results) == 3 {
					return "", errors.New("lost reply after continuation")
				}
			}
			return reply, err
		},
	}
	inline := func(work func() func()) { work()() }
	noTimer := func(time.Duration, func()) func() bool { return func() bool { return true } }
	h := &screensHarness{t: t}
	var selected string
	h.w = newScreens(binding, dir, inline, noTimer, func(request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		if selected == "" {
			return "", nativeui.EffectCancelled
		}
		if request.Pick != nil && selected == input {
			h.w.controller.Edit(0, "body", "latest draft")
		}
		return selected, nativeui.EffectCompleted
	}, nil)
	h.refresh()
	initial, _ := h.w.controller.State(0)
	h.typeInto("pane0-field-body", "draft")
	h.press("pane0-do-import")
	if status := h.w.controller.Frame(true).Status; status != "File task cancelled" {
		t.Fatalf("status after cancelling: %q", status)
	}
	selected = big
	h.press("pane0-do-import")
	if status := h.w.controller.Frame(true).Status; status != "File access failed" {
		t.Fatalf("status after oversized selection: %q", status)
	}
	selected = input
	h.press("pane0-do-import")
	if !slices.Equal(imported, []string{"latest draft input.TXT file"}) || h.w.controller.Frame(true).Status != "Imported" {
		t.Fatalf("import received %v, status %q", imported, h.w.controller.Frame(true).Status)
	}
	selected = output
	h.press("pane0-do-export")
	data, err := os.ReadFile(output)
	if err != nil || string(data) != "latest draft" || h.w.controller.Frame(true).Status != "File saved" {
		t.Fatalf("export wrote %q (%v), status %q", data, err, h.w.controller.Frame(true).Status)
	}
	state, _ := h.w.controller.State(0)
	if state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != "latest draft" {
		t.Fatalf("editor after file operations: %+v", state)
	}
	want := []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectFailed, nativeui.EffectCompleted, nativeui.EffectCompleted}
	if len(results) != len(want) {
		t.Fatalf("sent %d outcomes, want %d", len(results), len(want))
	}
	fileIDs := map[string]bool{}
	for i, cmd := range results {
		if cmd.FileID == "" || fileIDs[cmd.FileID] || cmd.FileResult.Status != want[i] || (cmd.FileResult.File != nil) != (i == 2) {
			t.Fatalf("outcome %d: %+v, result %+v", i, cmd, cmd.FileResult)
		}
		fileIDs[cmd.FileID] = true
	}

	h.w = newScreens(binding, dir, inline, noTimer, nil, nil)
	h.refresh()
	h.press("pane0-do-import")
	if h.w.controller.Frame(true).Panes[0].Form.Status != "File access is unavailable in this renderer." || len(results) != len(want) {
		t.Fatal("GPU window without a chooser accepted a file request")
	}
}
