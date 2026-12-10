package nativeframe

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// fileTestApp displays a screen whose "transfer" action issues a file request.
type fileTestApp struct {
	App
	actions int
	results []nativeui.EffectStatus
}

// streamRequests are the two streamed requests the controller must hand to
// the window: an import and an export.
var streamRequests = []struct {
	name    string
	request func() nativeui.FileRequest
}{
	{"pick", func() nativeui.FileRequest {
		return nativeui.FileRequest{ID: "transfer", StreamPick: &files.StreamPick{Title: "Import", MaxBytes: 16}}
	}},
	{"export", func() nativeui.FileRequest {
		return nativeui.FileRequest{ID: "transfer", StreamExport: &files.StreamExport{Name: "out.txt", MediaType: "text/plain",
			Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("saved")), nil }}}
	}},
}

func newFileTestApp(t *testing.T, request func() nativeui.FileRequest) *fileTestApp {
	t.Helper()
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Files", Text: "Transfer", Actions: []nativeui.Action{{ID: "transfer", Label: "Transfer"}}}, nil
		}, Actions: map[string]nativeui.Handle{"transfer": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			file := request()
			return nativeui.Result{Files: &file}, nil
		}}, Files: map[string]nativeui.FileRespond{"transfer": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
			return nativeui.Result{}, nil
		}}})
	if err != nil {
		t.Fatal(err)
	}
	return bindFileTestApp(t, app)
}

func bindFileTestApp(t *testing.T, app *nativeui.App) *fileTestApp {
	t.Helper()
	a := &fileTestApp{}
	var runtime *nativeui.Runtime
	a.App = App{Name: "Files", ID: "dev.example.files",
		Start: func(string) error {
			var err error
			runtime, err = nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
			return err
		},
		Stop: func() error { return nil },
		Root: app.Root,
		Command: func(payload string) (string, error) {
			var command nativeui.Command
			if err := json.Unmarshal([]byte(payload), &command); err != nil {
				t.Fatal(err)
			}
			if command.Kind == "action" {
				a.actions++
			}
			if command.Kind == "file-result" && command.FileResult != nil {
				a.results = append(a.results, command.FileResult.Status)
			}
			return runtime.CommandJSON(context.Background(), payload)
		}}
	return a
}

func fileTestController(t *testing.T, app *fileTestApp, surface Surface) *Controller {
	t.Helper()
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	c := NewController(renderer, app.App, surface, inline)
	c.Start(t.TempDir())
	if !c.Started() {
		t.Fatal("controller did not start")
	}
	return c
}

func TestStreamResponseOpensStreamSurface(t *testing.T) {
	for _, test := range streamRequests {
		t.Run(test.name, func(t *testing.T) {
			app := newFileTestApp(t, test.request)
			surface := &streamRecorder{}
			c := fileTestController(t, app, surface)
			c.Action(0, "transfer")
			if len(surface.streams) != 1 {
				t.Fatalf("stream requests sent to the window: %d", len(surface.streams))
			}
			call := surface.streams[0]
			t.Cleanup(func() { filebridge.Release(call.id) })
			if call.id == "" || filebridge.Check(call.id) != nil {
				t.Fatalf("the window did not receive the claimed transfer ID %q", call.id)
			}
			switch want := test.request(); {
			case want.StreamPick != nil:
				if pick := call.request.StreamPick; pick == nil || call.request.StreamExport != nil || pick.Title != "Import" || pick.MaxBytes != 16 {
					t.Fatalf("the window received %+v", call.request)
				}
			default:
				if export := call.request.StreamExport; export == nil || call.request.StreamPick != nil || export.Name != "out.txt" {
					t.Fatalf("the window received %+v", call.request)
				}
			}
			if !c.filePending {
				t.Fatal("the stream was settled before the window answered")
			}
		})
	}
}

func TestRejectedStreamCompletionSettlesAsFailed(t *testing.T) {
	for _, test := range streamRequests {
		t.Run(test.name, func(t *testing.T) {
			app := newFileTestApp(t, test.request)
			// The window reports success without moving any data, so the
			// runtime rejects the completion for validation.
			surface := &streamRecorder{outcome: func(string) nativeui.FileResult {
				return nativeui.FileResult{Status: nativeui.EffectCompleted}
			}}
			c := fileTestController(t, app, surface)
			c.Action(0, "transfer")
			if len(surface.streams) != 1 {
				t.Fatalf("stream requests sent to the window: %d", len(surface.streams))
			}
			want := []nativeui.EffectStatus{nativeui.EffectCompleted, nativeui.EffectFailed}
			if len(app.results) != len(want) || app.results[0] != want[0] || app.results[1] != want[1] {
				t.Fatalf("file results sent %v, want %v", app.results, want)
			}
			if c.filePending || c.busy {
				t.Fatal("the window stayed busy after the stream failed")
			}
			if filebridge.Check(surface.streams[0].id) == nil {
				t.Fatal("the transfer stayed open after it failed")
			}
		})
	}
}
