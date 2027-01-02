package nativeframe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

type streamingDocumentSurface struct {
	streamRecorder
	choose func(nativeui.FileRequest, func(nativeui.FileResult))
}

func (s *streamingDocumentSurface) File(request nativeui.FileRequest, respond func(nativeui.FileResult)) {
	s.choose(request, respond)
}

func TestLegacyHelloRetryKeepsBoundedFiles(t *testing.T) {
	app := newFileTestApp(t, func() nativeui.FileRequest {
		return nativeui.FileRequest{ID: "transfer", Pick: &files.Pick{Title: "Import", MaxBytes: 16}}
	})
	command := app.Command
	var hellos int
	app.Command = func(payload string) (string, error) {
		var cmd nativeui.Command
		var raw struct{ Hello map[string]json.RawMessage }
		mustErr(t, json.Unmarshal([]byte(payload), &cmd))
		if cmd.Kind != "hello" {
			return command(payload)
		}
		hellos++
		mustErr(t, json.Unmarshal([]byte(payload), &raw))
		if _, advertised := raw.Hello["operations"]; advertised {
			return "", errors.New("nativeui: invalid command")
		}
		if hellos != 2 || cmd.Hello.Capabilities[nativeui.CapabilityFiles] != nativeui.SupportAvailable {
			t.Fatalf("retry hello %d = %+v", hellos, cmd.Hello)
		}
		return command(payload)
	}
	surface := &streamingDocumentSurface{choose: func(request nativeui.FileRequest, answer func(nativeui.FileResult)) {
		mustErrIf(t, request.Pick == nil || request.Pick.MaxBytes != 16, "bounded file request = %+v", request)
		answer(nativeui.FileResult{Status: nativeui.EffectCompleted, File: &files.Document{Name: "note.txt", MediaType: "text/plain", Data: []byte("abc")}})
	}}
	c := fileTestController(t, app, surface)
	t.Cleanup(func() { _ = c.Shutdown() })
	c.Action(0, "transfer")
	if hellos != 2 || len(surface.streams) != 0 || len(app.results) != 1 || app.results[0] != nativeui.EffectCompleted {
		t.Fatalf("hello calls = %d, streams = %d, file results = %v", hellos, len(surface.streams), app.results)
	}
}

type documentSurface struct {
	recorder
	choose func(nativeui.FileRequest, func(nativeui.FileResult))
}

func (s *documentSurface) File(request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	s.choose(request, answer)
}

func TestPendingFileBlocksCloseAndAction(t *testing.T) {
	app := newFileTestApp(t, func() nativeui.FileRequest {
		return nativeui.FileRequest{ID: "transfer", Pick: &files.Pick{Title: "Import", MaxBytes: 16}}
	})
	surface := &documentSurface{}
	c := fileTestController(t, app, surface)
	var answer func(nativeui.FileResult)
	var choices int
	surface.choose = func(request nativeui.FileRequest, respond func(nativeui.FileResult)) {
		choices++
		mustErrIf(t, choices != 1, "a second picker opened while the first was pending")
		answer = respond
		c.Action(0, request.ID)
		c.Close(func() { t.Error("window could close before the picker answered") })
	}
	c.Action(0, "transfer")
	if answer == nil || app.actions != 1 || len(app.results) != 0 {
		t.Fatalf("pending picker = %t, actions = %d, results = %v", answer != nil, app.actions, app.results)
	}
	answer(nativeui.FileResult{Status: nativeui.EffectCancelled})
	mustErrIf(t, len(app.results) != 1 || app.results[0] != nativeui.EffectCancelled, "file results = %v, want one cancellation", app.results)
	closed := false
	c.Close(func() { closed = true })
	mustErrIf(t, !closed, "window could not close after the picker settled")
}

type fileTestApp struct {
	App
	actions int
	results []nativeui.EffectStatus
}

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
	mustErr(t, err)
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
			mustErr(t, json.Unmarshal([]byte(payload), &command))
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
	mustErrIf(t, !c.Started(), "controller did not start")
	return c
}

func TestStreamResponseOpensStreamSurface(t *testing.T) {
	for _, test := range streamRequests {
		t.Run(test.name, func(t *testing.T) {
			app := newFileTestApp(t, test.request)
			surface := &streamRecorder{}
			c := fileTestController(t, app, surface)
			c.Action(0, "transfer")
			mustErrIf(t, len(surface.streams) != 1, "stream requests sent to the window: %d", len(surface.streams))
			call := surface.streams[0]
			t.Cleanup(func() { filebridge.Release(call.id) })
			mustErrIf(t, call.id == "" || filebridge.Check(call.id) != nil, "the window did not receive the claimed transfer ID %q", call.id)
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
			mustErrIf(t, !c.filePending, "the stream was settled before the window answered")
		})
	}
}

func TestRejectedStreamCompletionSettlesAsFailed(t *testing.T) {
	for _, test := range streamRequests {
		t.Run(test.name, func(t *testing.T) {
			app := newFileTestApp(t, test.request)
			surface := &streamRecorder{outcome: func(string) nativeui.FileResult {
				return nativeui.FileResult{Status: nativeui.EffectCompleted}
			}}
			c := fileTestController(t, app, surface)
			c.Action(0, "transfer")
			mustErrIf(t, len(surface.streams) != 1, "stream requests sent to the window: %d", len(surface.streams))
			want := []nativeui.EffectStatus{nativeui.EffectCompleted, nativeui.EffectFailed}
			mustErrIf(t, len(app.results) != len(want) || app.results[0] != want[0] || app.results[1] != want[1], "file results sent %v, want %v", app.results, want)
			mustErrIf(t, c.filePending || c.busy, "the window stayed busy after the stream failed")
			mustErrIf(t, filebridge.Check(surface.streams[0].id) == nil, "the transfer stayed open after it failed")
		})
	}
}

type streamRecorder struct {
	recorder
	streams []streamCall
	outcome func(id string) nativeui.FileResult
}

type streamCall struct {
	id      string
	request nativeui.FileRequest
}

func (r *streamRecorder) StreamFile(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	r.streams = append(r.streams, streamCall{id, request})
	if r.outcome != nil {
		answer(r.outcome(id))
	}
}

func TestHelloAdvertisesStreamsOnlyWithAChooser(t *testing.T) {
	for _, test := range []struct {
		name      string
		surface   Surface
		files     nativeui.Support
		multiPick bool
		want      []string
	}{
		{"stream surface with files", &streamRecorder{}, nativeui.SupportAvailable, false, []string{nativeui.FileStreamOperation}},
		{"stream surface with multi-file picker", &streamRecorder{}, nativeui.SupportAvailable, true, []string{nativeui.FileStreamOperation, nativeui.FileMultiImportOperation}},
		{"stream surface without files", &streamRecorder{}, nativeui.SupportUnavailable, true, nil},
		{"stream surface with fallback files", &streamRecorder{}, nativeui.SupportFallback, true, nil},
		{"plain surface with files", &recorder{}, nativeui.SupportAvailable, true, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := framefixture.New(t)
			var hello *nativeui.Hello
			app := appOf(f)
			app.Command = func(payload string) (string, error) {
				var command nativeui.Command
				mustErr(t, json.Unmarshal([]byte(payload), &command))
				if command.Kind == "hello" {
					hello = command.Hello
				}
				return f.Command(payload)
			}
			renderer := testRenderer
			renderer.MultiFilePick = test.multiPick
			renderer.Capabilities = maps.Clone(renderer.Capabilities)
			if test.files != nativeui.SupportUnavailable {
				renderer.Capabilities[nativeui.CapabilityFiles] = test.files
			}
			NewController(renderer, app, test.surface, inline).Start(t.TempDir())
			mustErrIf(t, hello == nil, "no hello was sent")
			if advertised := hello.Operations[nativeui.CapabilityFiles]; !slices.Equal(advertised, test.want) {
				t.Fatalf("advertised file operations %v, want %v", advertised, test.want)
			}
		})
	}
}

func TestHelloDowngradesLegacyRuntimeRejectingOperations(t *testing.T) {
	f := framefixture.New(t)
	var hellos []*nativeui.Hello
	app := appOf(f)
	app.Command = func(payload string) (string, error) {
		var command nativeui.Command
		mustErr(t, json.Unmarshal([]byte(payload), &command))
		if command.Kind == "hello" {
			hellos = append(hellos, command.Hello)
			if len(command.Hello.Operations) > 0 {
				return "", errors.New("nativeui: invalid command")
			}
		}
		return f.Command(payload)
	}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	c := NewController(renderer, app, &streamRecorder{}, inline)
	c.Start(t.TempDir())
	mustErrIf(t, !c.Started(), "controller did not start after legacy hello downgrade")
	mustErrIf(t, len(hellos) != 2 || !slices.Equal(hellos[0].Operations[nativeui.CapabilityFiles], []string{nativeui.FileStreamOperation}) || len(hellos[1].Operations) != 0,
		"hello sequence = %+v", hellos)
}

func TestHelloDoesNotDowngradeAfterUnusableReply(t *testing.T) {
	lostReply := errors.New("hello reply was lost")
	for _, test := range []struct {
		name    string
		reply   string
		err     error
		message string
	}{
		{name: "lost reply", err: lostReply, message: lostReply.Error()},
		{name: "truncated reply", reply: `{"connection":`, message: "the app's reply is not valid"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := framefixture.New(t)
			app := appOf(f)
			var hellos, opens int
			app.Command = func(payload string) (string, error) {
				var command nativeui.Command
				mustErr(t, json.Unmarshal([]byte(payload), &command))
				switch command.Kind {
				case "hello":
					hellos++
				case "open":
					opens++
				}
				raw, err := f.Command(payload)
				if command.Kind != "hello" || hellos != 1 {
					return raw, err
				}
				mustErr(t, err)
				var admitted nativeui.Reply
				mustErr(t, json.Unmarshal([]byte(raw), &admitted))
				mustErrIf(t, admitted.Connection == "" || admitted.Error != nil || admitted.Contract == nil ||
					admitted.Contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileStreamOperation) != nativeui.SupportAvailable,
					"runtime did not admit the first hello with streaming: %s", raw)
				return test.reply, test.err
			}
			renderer := testRenderer
			renderer.Capabilities = maps.Clone(renderer.Capabilities)
			renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
			mustErr(t, app.Start(t.TempDir()))
			t.Cleanup(func() { _ = app.Stop() })
			c := NewController(renderer, app, &streamRecorder{}, inline)
			var readyErr error
			c.Connect(app.Root(), func(err error) { readyErr = err })
			if readyErr == nil || !strings.Contains(readyErr.Error(), test.message) || hellos != 1 || opens != 0 || c.Started() {
				t.Fatalf("hello error=%v, hellos=%d, opens=%d, started=%t", readyErr, hellos, opens, c.Started())
			}
		})
	}
}

func assertHelloFileOpAdvertised(t *testing.T, label, op string, configure func(*Renderer, bool)) {
	t.Helper()
	for _, tc := range []struct {
		name    string
		surface Surface
		files   nativeui.Support
		wired   bool
		want    bool
	}{
		{"wired stream surface", &streamRecorder{}, nativeui.SupportAvailable, true, true},
		{"unwired flag", &streamRecorder{}, nativeui.SupportAvailable, false, false},
		{"files unavailable", &streamRecorder{}, nativeui.SupportUnavailable, true, false},
		{"files fallback", &streamRecorder{}, nativeui.SupportFallback, true, false},
		{"plain surface", &recorder{}, nativeui.SupportAvailable, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := framefixture.New(t)
			var hello *nativeui.Hello
			app := appOf(f)
			app.Command = func(payload string) (string, error) {
				var command nativeui.Command
				mustErr(t, json.Unmarshal([]byte(payload), &command))
				if command.Kind == "hello" {
					hello = command.Hello
				}
				return f.Command(payload)
			}
			renderer := testRenderer
			configure(&renderer, tc.wired)
			renderer.Capabilities = maps.Clone(renderer.Capabilities)
			if tc.files != nativeui.SupportUnavailable {
				renderer.Capabilities[nativeui.CapabilityFiles] = tc.files
			}
			NewController(renderer, app, tc.surface, inline).Start(t.TempDir())
			mustErrIf(t, hello == nil, "no hello was sent")
			advertised := slices.Contains(hello.Operations[nativeui.CapabilityFiles], op)
			if advertised != tc.want {
				t.Fatalf("%s advertised = %t, want %t: %+v", label, advertised, tc.want, hello.Operations)
			}
		})
	}
}

func TestHelloAdvertisesFolderImportOnlyWhenWired(t *testing.T) {
	assertHelloFileOpAdvertised(t, "folder-import", nativeui.FileFolderImportOperation, func(r *Renderer, wired bool) { r.FolderPick = wired })
}

func TestControllerFolderImportPreservesDraftAndSettlesHandles(t *testing.T) {
	scratch := t.TempDir()
	var imported []string
	var draftSeen string
	var snapshots []*files.Handle
	defer func() {
		for _, h := range snapshots {
			h.Close()
		}
	}()
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Notes",
				Form: &nativeui.Form{Fields: []nativeui.Field{
					{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"},
				}},
				Actions: []nativeui.Action{{ID: "folder", Label: "Import folder"}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"folder": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:         "folder",
					FolderPick: &files.FolderPick{Title: "Choose folder", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 32, Recursive: true},
				}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"folder": func(_ context.Context, request nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				draftSeen = request.Values["body"]
				snapshots = slices.Clone(result.Handles)
				for _, h := range result.Handles {
					imported = append(imported, h.Info().Name)
				}
				return nativeui.Result{Announcement: "Imported folder"}, nil
			},
		},
	})
	mustErr(t, err)
	bound := bindFileTestApp(t, app)
	attempt := 0
	surface := &streamRecorder{outcome: func(id string) nativeui.FileResult {
		attempt++
		switch attempt {
		case 1:
			return nativeui.FileResult{Status: nativeui.EffectCancelled}
		case 2:
			return nativeui.FileResult{Status: nativeui.EffectCompleted}
		default:
			for _, item := range []struct{ name, body string }{{"a.txt", "one"}, {"sub/b.txt", "two"}} {
				mustErr(t, filebridge.BeginImport(id, scratch, item.name, "text/plain"))
				mustErr(t, filebridge.WriteImport(id, []byte(item.body)))
				mustErr(t, filebridge.FinishImport(id))
			}
			if err := filebridge.FinishMultiImport(id); err != nil {
				t.Fatal(err)
			}
			return nativeui.FileResult{Status: nativeui.EffectCompleted}
		}
	}}
	renderer := testRenderer
	renderer.FolderPick = true
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	c := NewController(renderer, bound.App, surface, inline)
	c.Start(t.TempDir())
	mustErrIf(t, !c.Started(), "controller did not start")
	c.Edit(0, "body", "unsaved draft")
	for range 3 {
		c.Action(0, "folder")
		state, ok := c.State(0)
		mustErrIf(t, !ok || !state.Dirty || state.Values["body"] != "unsaved draft", "folder import disturbed form draft: %+v", state)
	}
	mustErrIf(t, draftSeen != "unsaved draft" || !slices.Equal(imported, []string{"a.txt", "sub/b.txt"}), "continuation saw draft=%q, imported=%v", draftSeen, imported)
	wantResults := []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectCompleted, nativeui.EffectFailed, nativeui.EffectCompleted}
	mustErrIf(t, !slices.Equal(bound.results, wantResults), "file-result statuses = %v, want %v", bound.results, wantResults)
	for _, h := range snapshots {
		r, err := h.Open()
		mustErr(t, err)
		_, _ = io.ReadAll(r)
		r.Close()
		h.Close()
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Fatalf("scratch files survived Close: %v, %v", entries, err)
	}
}

func TestHelloAdvertisesBookmarksOnlyWhenWired(t *testing.T) {
	assertHelloFileOpAdvertised(t, "bookmarks", nativeui.FileBookmarkOperation, func(r *Renderer, wired bool) { r.Bookmarks = wired })
}

func TestHelloDowngradesLegacyBookmarkOperation(t *testing.T) {
	ui, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Home", Text: "OK"}, nil
		},
	})
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
	mustErr(t, err)
	var seenOps [][]string
	app := App{
		Name: "Legacy", Start: func(string) error { return nil }, Stop: func() error { return nil },
		Root: func() string { return "/" },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err == nil && cmd.Kind == "hello" && cmd.Hello != nil {
				ops := slices.Clone(cmd.Hello.Operations[nativeui.CapabilityFiles])
				seenOps = append(seenOps, ops)
				if slices.Contains(ops, nativeui.FileBookmarkOperation) {
					raw, _ := json.Marshal(nativeui.Reply{
						Version: nativeui.ProtocolVersion,
						Error:   &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid operation for capability "files/v1"`},
					})
					return string(raw), nil
				}
			}
			return rt.CommandJSON(t.Context(), payload)
		},
	}
	r := testRenderer
	r.Bookmarks = true
	r.MultiFilePick = true
	r.Capabilities = maps.Clone(testRenderer.Capabilities)
	r.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	surface := &streamRecorder{}
	c := NewController(r, app, surface, inline)
	c.Start(t.TempDir())
	if !c.Started() || len(surface.alerts) != 0 || len(seenOps) != 2 {
		t.Fatalf("started=%v alerts=%v seenOps=%v", c.Started(), surface.alerts, seenOps)
	}
	mustErrIf(t, !slices.Equal(seenOps[0], []string{nativeui.FileStreamOperation, nativeui.FileMultiImportOperation, nativeui.FileBookmarkOperation}) ||
		!slices.Equal(seenOps[1], []string{nativeui.FileStreamOperation, nativeui.FileMultiImportOperation}),
		"unexpected hello downgrade sequence: %v", seenOps)
	mustErrIf(t, c.renderer.Bookmarks, "controller kept Bookmarks enabled after legacy downgrade")
}

func TestControllerBookmarkLifecyclePreservesDraft(t *testing.T) {
	const bookmarkID = "bm-0123456789abcdef0123456789abcdef"
	scratch := t.TempDir()
	var pickedID, reopenedBody string
	var listed []files.Bookmark
	var revokedStatus files.BookmarkStatus
	var forgotten bool
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Docs",
				Form: &nativeui.Form{Fields: []nativeui.Field{
					{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"},
				}},
				Actions: []nativeui.Action{
					{ID: "pick", Label: "Pick"},
					{ID: "list", Label: "List"},
					{ID: "reopen", Label: "Reopen"},
					{ID: "reopen-revoked", Label: "Reopen revoked"},
					{ID: "forget", Label: "Forget"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "pick", PickBookmark: &files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64}}}, nil
			},
			"list": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "list", ListBookmarks: &files.ListBookmarks{}}}, nil
			},
			"reopen": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "reopen", ReopenBookmark: &files.ReopenBookmark{BookmarkID: bookmarkID, MaxBytes: 64}}}, nil
			},
			"reopen-revoked": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "reopen-revoked", ReopenBookmark: &files.ReopenBookmark{BookmarkID: bookmarkID, MaxBytes: 64}}}, nil
			},
			"forget": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "forget", ForgetBookmark: &files.ForgetBookmark{BookmarkID: bookmarkID}}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"pick": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				pickedID = result.Bookmark.ID
				return nativeui.Result{Announcement: "Pinned"}, nil
			},
			"list": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				listed = result.Bookmarks
				return nativeui.Result{Announcement: "Listed"}, nil
			},
			"reopen": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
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
			"reopen-revoked": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				revokedStatus = result.GrantStatus
				return nativeui.Result{Announcement: "Revoked"}, nil
			},
			"forget": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				forgotten = result.GrantStatus == files.BookmarkRevoked
				return nativeui.Result{Announcement: "Forgotten"}, nil
			},
		},
	})
	mustErr(t, err)
	bound := bindFileTestApp(t, app)
	step := 0
	surface := &streamRecorder{outcome: func(id string) nativeui.FileResult {
		step++
		switch step {
		case 1:
			return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkActive, Bookmark: &files.Bookmark{ID: bookmarkID, Name: "note.txt", MediaType: "text/plain", Size: 5, Status: files.BookmarkActive}}
		case 2:
			return nativeui.FileResult{Status: nativeui.EffectCompleted, Bookmarks: []files.Bookmark{{ID: bookmarkID, Name: "note.txt", MediaType: "text/plain", Size: 5, Status: files.BookmarkActive}}}
		case 3:
			if err := filebridge.BeginImport(id, scratch, "note.txt", "text/plain"); err != nil {
				t.Fatal(err)
			}
			if err := filebridge.WriteImport(id, []byte("hello")); err != nil {
				t.Fatal(err)
			}
			if err := filebridge.FinishImport(id); err != nil {
				t.Fatal(err)
			}
			return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkActive, Bookmark: &files.Bookmark{ID: bookmarkID, Name: "note.txt", MediaType: "text/plain", Size: 5, Status: files.BookmarkActive}}
		case 4:
			return nativeui.FileResult{Status: nativeui.EffectDenied, GrantStatus: files.BookmarkRevoked}
		default:
			return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkRevoked}
		}
	}}
	renderer := testRenderer
	renderer.Bookmarks = true
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	c := NewController(renderer, bound.App, surface, inline)
	c.Start(t.TempDir())
	mustErrIf(t, !c.Started(), "controller did not start")
	c.Edit(0, "body", "unsaved draft")
	for _, action := range []string{"pick", "list", "reopen", "reopen-revoked", "forget"} {
		c.Action(0, action)
		state, ok := c.State(0)
		mustErrIf(t, !ok || !state.Dirty || state.Values["body"] != "unsaved draft", "bookmark action %s disturbed draft: %+v", action, state)
	}
	mustErrIf(t, pickedID != bookmarkID || len(listed) != 1 || reopenedBody != "hello" || revokedStatus != files.BookmarkRevoked || !forgotten,
		"unexpected bookmark outcomes: picked=%q listed=%+v body=%q revoked=%q forgotten=%t", pickedID, listed, reopenedBody, revokedStatus, forgotten)
}

func dropTestController(t *testing.T) (*Controller, *fileTestApp, *streamRecorder, *queue) {
	t.Helper()
	route := func(path string) nativeui.Route {
		return nativeui.Route{Path: path, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Files", FileDropAction: "transfer",
				Actions: []nativeui.Action{{ID: "transfer", Label: "Open"}, {ID: "sheet", Label: "Sheet"}},
				Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Kind: "text", Label: "Text"}}},
			}, nil
		}, Actions: map[string]nativeui.Handle{
			"transfer": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "transfer",
					StreamPick: &files.StreamPick{Title: "Choose file", MaxBytes: 16}}}, nil
			},
			"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
			},
		}, Files: map[string]nativeui.FileRespond{"transfer": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
			return nativeui.Result{}, nil
		}}}
	}
	app, err := nativeui.New("/", route("/"), route("/sheet"))
	mustErr(t, err)
	binding := bindFileTestApp(t, app)
	surface := &streamRecorder{}
	q := &queue{}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	renderer.FileDrop = true
	c := NewController(renderer, binding.App, surface, q.run)
	c.Start(t.TempDir())
	q.drain(t)
	return c, binding, surface, q
}

func TestFileDropRequiresTheDisplayedTarget(t *testing.T) {
	c, app, surface, q := dropTestController(t)
	pane := c.Frame(true).Panes[0]
	mustErrIf(t, pane.FileDrop == nil, "no file drop target")
	c.busy = true
	mustErrIf(t, c.Frame(true).Panes[0].FileDrop != nil, "busy pane offered a drop target")
	c.busy, c.asking = false, true
	mustErrIf(t, c.Frame(true).Panes[0].FileDrop != nil, "pane with a leave prompt offered a drop target")
	c.asking = false
	target := *pane.FileDrop
	unexpected := func(string, nativeui.FileRequest, func(nativeui.FileResult)) {
		t.Fatal("an ineligible pane read a dropped file")
	}
	tests := []struct {
		name   string
		change func(*FileDropTarget)
	}{
		{"level", func(p *FileDropTarget) { p.level++ }},
		{"serial", func(p *FileDropTarget) { p.serial++ }},
		{"revision", func(p *FileDropTarget) { p.revision++ }},
		{"action", func(p *FileDropTarget) { p.action = "sheet" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			wrong := target
			test.change(&wrong)
			c.DropFile(wrong, unexpected)
			mustErrIf(t, len(q.work) != 0, "an ineligible target queued a drop action")
		})
	}
	c.Action(0, "sheet")
	q.drain(t)
	frame := c.Frame(true)
	mustErrIf(t, frame.Sheet == nil || frame.Sheet.Pane.FileDrop == nil, "no file drop target on the sheet")
	c.DropFile(target, unexpected)
	mustErrIf(t, len(q.work) != 0, "drop started on the pane behind the sheet")
	streamed := false
	c.DropFile(*frame.Sheet.Pane.FileDrop, func(id string, r nativeui.FileRequest, answer func(nativeui.FileResult)) {
		streamed = id != "" && r.StreamPick != nil
		answer(nativeui.FileResult{Status: nativeui.EffectCancelled})
	})
	q.drain(t)
	if !streamed || len(surface.streams) != 0 || len(app.results) != 1 || app.results[0] != nativeui.EffectCancelled {
		t.Fatalf("sheet drop streamed=%t, picker calls=%d, outcomes=%v", streamed, len(surface.streams), app.results)
	}
}

func TestFileDropBlockedByUnresolvedSave(t *testing.T) {
	c, _, _, q := dropTestController(t)
	c.Edit(0, "body", "draft")
	target := c.Frame(true).Panes[0].FileDrop
	mustErrIf(t, target == nil, "ordinary draft lost its drop target")
	for _, editor := range []*nativeui.EditorState{{Dirty: true, Pending: true}, {Dirty: true, Unknown: true}} {
		c.stack[0].editor = editor
		mustErrIf(t, c.Frame(true).Panes[0].FileDrop != nil, "unresolved save offered a target: %+v", editor)
		c.DropFile(*target, func(string, nativeui.FileRequest, func(nativeui.FileResult)) {
			t.Fatal("read a file during an unresolved save")
		})
		mustErrIf(t, len(q.work) != 0, "stale target queued an import")
	}
}

func TestFileDropCancelsWhenAnEditSupersedesIt(t *testing.T) {
	for _, when := range []string{"before stream", "during completion read", "before stream answer"} {
		t.Run(when, func(t *testing.T) {
			c, app, surface, q := dropTestController(t)
			target := c.Frame(true).Panes[0].FileDrop
			mustErrIf(t, target == nil, "no file drop target")
			var answer func(nativeui.FileResult)
			c.DropFile(*target, func(_ string, _ nativeui.FileRequest, finish func(nativeui.FileResult)) { answer = finish })
			switch when {
			case "before stream":
				c.Edit(0, "body", "New text")
			case "during completion read":
				q.step(t)
				deliver := q.work[0]()
				q.work = q.work[1:]
				c.Edit(0, "body", "New text")
				deliver()
				if !c.filePending {
					t.Fatal("stale completion did not begin cancelling the admitted transfer")
				}
			case "before stream answer":
				q.drain(t)
				if answer == nil {
					t.Fatal("drop did not reach the selected stream")
				}
				c.Edit(0, "body", "New text")
				answer(nativeui.FileResult{Status: nativeui.EffectCompleted})
			}
			q.drain(t)
			mustErrIf(t, when != "before stream answer" && answer != nil, "drop reached the host after its source revision changed")
			if len(app.results) != 1 || app.results[0] != nativeui.EffectCancelled || len(surface.streams) != 0 || c.Busy() {
				t.Fatalf("outcomes=%v, picker calls=%d, busy=%t", app.results, len(surface.streams), c.Busy())
			}
		})
	}
}

func TestStreamShareAdvertisementAndLegacyDowngrade(t *testing.T) {
	services := DesktopServices{
		ShareText:        func(string, string, func(nativeui.EffectStatus)) {},
		ShareFiles:       func(sharing.Request, func(nativeui.EffectStatus)) {},
		ShareStreamFiles: func(context.Context, sharing.Request, func(nativeui.EffectStatus)) {},
	}
	for _, renderer := range []string{"win32", "gpu", "gtk", "appkit"} {
		hello := &nativeui.Hello{Renderer: renderer}
		services.advertise(hello)
		want := []string{sharing.ShareText, sharing.ShareFiles}
		if renderer == "win32" || renderer == "gpu" {
			want = append(want, sharing.ShareStreamFiles)
		}
		if got := hello.Operations[nativeui.CapabilitySharing]; !slices.Equal(got, want) {
			t.Fatalf("%s sharing operations = %v, want %v", renderer, got, want)
		}
	}
	hello := &nativeui.Hello{
		Renderer:     "win32",
		Capabilities: map[nativeui.Capability]nativeui.Support{nativeui.CapabilitySharing: nativeui.SupportAvailable},
		Operations:   map[nativeui.Capability][]string{nativeui.CapabilitySharing: {sharing.ShareText, sharing.ShareFiles, sharing.ShareStreamFiles}},
	}
	rejected := nativeui.Reply{Error: &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid operation "stream-files" for capability "sharing/v1"`}}
	mustErrIf(t, !omitLegacyOperation(hello, rejected), "omitLegacyOperation did not strip stream-files")
	if got := hello.Operations[nativeui.CapabilitySharing]; !slices.Equal(got, []string{sharing.ShareText, sharing.ShareFiles}) {
		t.Fatalf("after legacy downgrade: %v", got)
	}
}

func TestControllerStreamShareLifecycleAndCancellation(t *testing.T) {
	payload := bytes.Repeat([]byte{0x33, 0x77}, 768*1024)
	var imported *files.Handle
	var outcomes []nativeui.ServiceResult
	uiApp, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Stream Share",
				Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "draft"}}},
				Actions: []nativeui.Action{{ID: "pick", Label: "Pick"}, {ID: "share", Label: "Share"}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:         "pick",
					StreamPick: &files.StreamPick{Title: "Pick", MaxBytes: 4 << 20},
				}}, nil
			},
			"share": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID:    "share",
					Share: &sharing.Request{Title: "Large share", Text: "Attached", StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(imported)}},
				}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"pick": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				imported = result.Handle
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
	rt, err := nativeui.NewRuntime(uiApp, nativeui.RuntimeOptions{})
	mustErr(t, err)
	var activeCtx context.Context
	var activeAnswer func(nativeui.EffectStatus)
	var receivedSize int64
	surf := &streamShareTestSurface{
		t:       t,
		payload: payload,
		services: DesktopServices{
			ShareStreamFiles: func(ctx context.Context, req sharing.Request, answer func(nativeui.EffectStatus)) {
				activeCtx = ctx
				activeAnswer = answer
				if len(req.StreamFiles) == 1 {
					receivedSize = req.StreamFiles[0].Size
				}
			},
		},
	}
	app := App{
		Name:  "Test",
		Root:  uiApp.Root,
		Start: func(string) error { return nil },
		Stop:  func() error { return nil },
		Command: func(encoded string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(encoded), &cmd); err != nil {
				return "", err
			}
			return rt.CommandJSON(context.Background(), encoded)
		},
	}
	r := Renderer{
		Name: "gpu",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
			nativeui.CapabilityFiles:      nativeui.SupportAvailable,
		},
	}
	ctrl := NewController(r, app, surf, func(work func() func()) { work()() })
	ctrl.Start(t.TempDir())
	defer ctrl.Shutdown()
	ctrl.Action(0, "pick")
	mustErrIf(t, imported == nil, "pick did not import handle")
	t.Cleanup(func() { imported.Close() })
	ctrl.Action(0, "share")
	if !ctrl.SharingStreamFiles() || activeAnswer == nil || receivedSize != int64(len(payload)) {
		t.Fatalf("stream share did not start: active=%t size=%d", ctrl.SharingStreamFiles(), receivedSize)
	}
	activeAnswer(nativeui.EffectCompleted)
	if ctrl.SharingStreamFiles() || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCompleted {
		t.Fatalf("stream share did not settle completed: active=%t outcomes=%+v", ctrl.SharingStreamFiles(), outcomes)
	}
	activeCtx, activeAnswer = nil, nil
	ctrl.Action(0, "share")
	mustErrIf(t, !ctrl.SharingStreamFiles() || activeCtx == nil, "second stream share did not start")
	ctrl.CancelStreamShare()
	if activeCtx.Err() == nil || ctrl.SharingStreamFiles() || len(outcomes) != 2 || outcomes[1].Status != nativeui.EffectCancelled {
		t.Fatalf("cancel failed: ctxErr=%v active=%t outcomes=%+v", activeCtx.Err(), ctrl.SharingStreamFiles(), outcomes)
	}
	activeAnswer(nativeui.EffectCompleted)
	mustErrIf(t, len(outcomes) != 2, "late callback settled twice: %+v", outcomes)
}

type streamShareTestSurface struct {
	t        *testing.T
	payload  []byte
	services DesktopServices
}

func (s *streamShareTestSurface) Changed() {}

func (s *streamShareTestSurface) Alert(string) {}

func (s *streamShareTestSurface) Ask(LeavePrompt, func(string)) {}

func (s *streamShareTestSurface) After(time.Duration, func()) func() { return func() {} }

func (s *streamShareTestSurface) DesktopServices() DesktopServices { return s.services }

func (s *streamShareTestSurface) Present(PresentView, func(string, []string)) {
}

func (s *streamShareTestSurface) StreamFile(id string, _ nativeui.FileRequest, answer func(nativeui.FileResult)) {
	if err := filebridge.BeginImport(id, s.t.TempDir(), "large.bin", "application/octet-stream"); err != nil {
		s.t.Fatal(err)
	}
	for offset := 0; offset < len(s.payload); offset += filebridge.ChunkSize {
		end := min(offset+filebridge.ChunkSize, len(s.payload))
		if err := filebridge.WriteImport(id, s.payload[offset:end]); err != nil {
			s.t.Fatal(err)
		}
	}
	if err := filebridge.FinishImport(id); err != nil {
		s.t.Fatal(err)
	}
	answer(nativeui.FileResult{Status: nativeui.EffectCompleted})
}

func TestClipboardFileRouting(t *testing.T) {
	services := DesktopServices{
		ReadClipboard:      func() nativeui.ServiceResult { t.Fatal("unexpected text read"); return nativeui.ServiceResult{} },
		WriteClipboard:     func(string) bool { t.Fatal("unexpected text write"); return false },
		ReadClipboardImage: func() nativeui.ServiceResult { t.Fatal("unexpected image read"); return nativeui.ServiceResult{} },
		WriteClipboardImage: func(sharing.ClipboardImage) nativeui.ServiceResult {
			t.Fatal("unexpected image write")
			return nativeui.ServiceResult{}
		},
	}
	docs := []files.Document{{Name: "note.txt", MediaType: "text/plain", Data: []byte("draft")}}
	read := sharing.Clipboard{Operation: sharing.ClipboardReadFiles}
	write := sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: docs}
	check := func(req sharing.Clipboard, want nativeui.EffectStatus, content *sharing.ClipboardResult) {
		t.Helper()
		var results []nativeui.ServiceResult
		services.perform(nativeui.ServiceRequest{ID: "clipboard", Clipboard: &req}, func(result nativeui.ServiceResult) { results = append(results, result) })
		if len(results) != 1 || results[0].Status != want || !reflect.DeepEqual(results[0].Clipboard, content) {
			t.Fatalf("wrong %s result: %+v", req.Operation, results)
		}
	}
	check(read, nativeui.EffectUnsupported, nil)
	check(write, nativeui.EffectUnsupported, nil)
	content := &sharing.ClipboardResult{Files: docs}
	outcome := nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: content}
	reads, writes := 0, 0
	services.ReadClipboardFiles = func() nativeui.ServiceResult { reads++; return outcome }
	var hello nativeui.Hello
	services.advertise(&hello)
	mustErrIf(t, reads != 0 || !slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage, sharing.ClipboardReadFiles}),
		"discovery read clipboard data or advertised unavailable operations")
	check(read, nativeui.EffectCompleted, content)
	check(write, nativeui.EffectUnsupported, nil)
	outcome.Status = nativeui.EffectDenied
	check(read, nativeui.EffectDenied, nil)
	outcome = nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "wrong type"}}
	check(read, nativeui.EffectFailed, nil)
	services.WriteClipboardFiles = func(got []files.Document) nativeui.ServiceResult {
		writes++
		mustErrIf(t, !reflect.DeepEqual(got, docs), "write changed documents")
		return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: content}
	}
	hello = nativeui.Hello{}
	services.advertise(&hello)
	mustErrIf(t, !slices.Contains(hello.Operations[nativeui.CapabilityClipboard], sharing.ClipboardWriteFiles), "missing write-files")
	check(write, nativeui.EffectCompleted, nil)
	check(sharing.Clipboard{Operation: sharing.ClipboardWriteFiles}, nativeui.EffectFailed, nil)
	mustErrIf(t, reads != 3 || writes != 1, "reads %d, writes %d", reads, writes)
}

func testClipboardPNG(t *testing.T) *sharing.ClipboardImage {
	t.Helper()
	var data bytes.Buffer
	mustErr(t, png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 2, 3))))
	return &sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: data.Bytes()}
}

func TestClipboardImageReadSettlesOnceWithCurrentDraft(t *testing.T) {
	checkClipboardReadSettlement(t, sharing.ClipboardReadImage, &sharing.ClipboardResult{Image: testClipboardPNG(t)})
}

func TestClipboardFileReadSettlesOnceWithCurrentDraft(t *testing.T) {
	docs := []files.Document{{Name: "note.txt", MediaType: "text/plain", Data: []byte("private")}}
	checkClipboardReadSettlement(t, sharing.ClipboardReadFiles, &sharing.ClipboardResult{Files: docs})
}

func checkClipboardReadSettlement(t *testing.T, operation string, content *sharing.ClipboardResult) {
	t.Helper()
	f := framefixture.NewServices(t)
	f.ReadOperation = operation
	const before, current = "admitted draft", "current draft"
	var controller *Controller
	var hello *nativeui.Hello
	reads, results := 0, 0
	app := App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root}
	app.Command = func(payload string) (string, error) {
		var command nativeui.Command
		mustErr(t, json.Unmarshal([]byte(payload), &command))
		if command.Kind == "hello" {
			hello = command.Hello
		}
		reply, err := f.Command(payload)
		if command.Kind == "service-result" {
			results++
			if err == nil {
				return "", errors.New("lost service-result acknowledgement")
			}
		}
		return reply, err
	}
	read := func() nativeui.ServiceResult {
		reads++
		controller.Edit(0, "body", current)
		return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: content}
	}
	surface := &serviceSurface{}
	if operation == sharing.ClipboardReadFiles {
		surface.services.ReadClipboardFiles = read
	} else {
		surface.services.ReadClipboardImage = read
	}
	controller = NewController(testRenderer, app, surface, inline)
	controller.Start(t.TempDir())
	t.Cleanup(func() {
		if err := controller.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	mustErrIf(t, hello == nil || !slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{operation}), "unexpected clipboard operations: %+v", hello)
	controller.Edit(0, "body", before)
	surface.fire()
	mustErrIf(t, reads != 0, "editing read the clipboard")
	controller.Action(0, "read")
	state, _ := controller.State(0)
	if reads != 1 || results != 1 || len(f.Calls) != 1 || controller.Busy() || !state.Dirty || state.Values["body"] != current {
		t.Fatalf("reads %d, result commands %d, continuations %d, editor %+v", reads, results, len(f.Calls), state)
	}
	call := f.Calls[0]
	mustErrIf(t, call.Request.Values["body"] != current || call.Request.ServiceValues["body"] != before || !reflect.DeepEqual(call.Outcome.Clipboard, content),
		"clipboard result or draft changed in transit: %+v", call)
}

func TestClipboardImageWriteRoutesOnlyToImageHandler(t *testing.T) {
	content := testClipboardPNG(t)
	services := DesktopServices{WriteClipboard: func(string) bool {
		t.Error("image operation invoked the text writer")
		return false
	}}
	request := nativeui.ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: content}}
	results := 0
	services.perform(request, func(result nativeui.ServiceResult) {
		results++
		mustErrIf(t, result.Status != nativeui.EffectUnsupported, "unavailable image write settled as %q", result.Status)
	})
	writes := 0
	services.WriteClipboardImage = func(image sharing.ClipboardImage) nativeui.ServiceResult {
		writes++
		mustErrIf(t, !reflect.DeepEqual(image, *content), "image bytes changed before Clipboard write")
		return nativeui.ServiceResult{Status: nativeui.EffectCompleted}
	}
	services.perform(request, func(result nativeui.ServiceResult) {
		results++
		mustErrIf(t, result.Status != nativeui.EffectCompleted || result.Clipboard != nil, "unexpected image write result: %+v", result)
	})
	for _, invalid := range []*sharing.ClipboardImage{nil, {MediaType: sharing.ClipboardPNGMediaType, Data: []byte("invalid PNG")}} {
		request.Clipboard.Image = invalid
		services.perform(request, func(result nativeui.ServiceResult) {
			results++
			mustErrIf(t, result.Status != nativeui.EffectFailed, "invalid image write settled as %q", result.Status)
		})
	}
	mustErrIf(t, writes != 1 || results != 4, "writes %d, results %d", writes, results)
}

func TestClipboardImageReadAsync(t *testing.T) {
	content := testClipboardPNG(t)
	var deliver func(nativeui.ServiceResult)
	services := DesktopServices{
		ReadClipboardImageAsync: func(_ context.Context, answer func(nativeui.ServiceResult)) {
			deliver = answer
		},
	}
	var hello nativeui.Hello
	services.advertise(&hello)
	mustErrIf(t, !slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardReadImage}),
		"clipboard ops = %v", hello.Operations[nativeui.CapabilityClipboard])
	req := nativeui.ServiceRequest{ID: "read", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}}
	mustErrIf(t, !services.runsAsync(req), "expected ReadClipboardImageAsync to run async")

	var got nativeui.ServiceResult
	services.perform(req, func(res nativeui.ServiceResult) { got = res })
	mustErrIf(t, deliver == nil, "async image read did not start")
	deliver(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Image: content}})
	mustErrIf(t, got.Status != nativeui.EffectCompleted || got.Clipboard == nil || !reflect.DeepEqual(got.Clipboard.Image, content),
		"async image read result = %+v", got)

	deliver = nil
	services.perform(req, func(res nativeui.ServiceResult) { got = res })
	deliver(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "not an image"}})
	mustErrIf(t, got.Status != nativeui.EffectFailed || got.Clipboard != nil, "invalid async image result = %+v", got)
}
