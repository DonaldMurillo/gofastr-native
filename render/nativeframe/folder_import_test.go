package nativeframe

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"os"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

func TestHelloAdvertisesFolderImportOnlyWhenWired(t *testing.T) {
	for _, tc := range []struct {
		name       string
		surface    Surface
		files      nativeui.Support
		folderPick bool
		want       bool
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
				if err := json.Unmarshal([]byte(payload), &command); err != nil {
					t.Fatal(err)
				}
				if command.Kind == "hello" {
					hello = command.Hello
				}
				return f.Command(payload)
			}
			renderer := testRenderer
			renderer.FolderPick = tc.folderPick
			renderer.Capabilities = maps.Clone(renderer.Capabilities)
			if tc.files != nativeui.SupportUnavailable {
				renderer.Capabilities[nativeui.CapabilityFiles] = tc.files
			}
			NewController(renderer, app, tc.surface, inline).Start(t.TempDir())
			if hello == nil {
				t.Fatal("no hello was sent")
			}
			advertised := slices.Contains(hello.Operations[nativeui.CapabilityFiles], nativeui.FileFolderImportOperation)
			if advertised != tc.want {
				t.Fatalf("folder-import advertised = %t, want %t: %+v", advertised, tc.want, hello.Operations)
			}
		})
	}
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
					ID: "folder",
					FolderPick: &files.FolderPick{
						Title: "Choose folder", Extensions: []string{".txt"},
						MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 32, Recursive: true,
					},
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
	if err != nil {
		t.Fatal(err)
	}
	bound := bindFileTestApp(t, app)
	attempt := 0
	surface := &streamRecorder{outcome: func(id string) nativeui.FileResult {
		attempt++
		switch attempt {
		case 1:
			return nativeui.FileResult{Status: nativeui.EffectCancelled}
		case 2:
			// Complete without writing any snapshots -> runtime validation rejects -> controller settles failed.
			return nativeui.FileResult{Status: nativeui.EffectCompleted}
		default:
			for _, item := range []struct{ name, body string }{{"a.txt", "one"}, {"sub/b.txt", "two"}} {
				if err := filebridge.BeginImport(id, scratch, item.name, "text/plain"); err != nil {
					t.Fatal(err)
				}
				if err := filebridge.WriteImport(id, []byte(item.body)); err != nil {
					t.Fatal(err)
				}
				if err := filebridge.FinishImport(id); err != nil {
					t.Fatal(err)
				}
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
	if !c.Started() {
		t.Fatal("controller did not start")
	}

	c.Edit(0, "body", "unsaved draft")
	for range 3 {
		c.Action(0, "folder")
		state, ok := c.State(0)
		if !ok || !state.Dirty || state.Values["body"] != "unsaved draft" {
			t.Fatalf("folder import disturbed form draft: %+v", state)
		}
	}

	if draftSeen != "unsaved draft" || !slices.Equal(imported, []string{"a.txt", "sub/b.txt"}) {
		t.Fatalf("continuation saw draft=%q, imported=%v", draftSeen, imported)
	}
	wantResults := []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectCompleted, nativeui.EffectFailed, nativeui.EffectCompleted}
	if !slices.Equal(bound.results, wantResults) {
		t.Fatalf("file-result statuses = %v, want %v", bound.results, wantResults)
	}
	for _, h := range snapshots {
		r, err := h.Open()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.ReadAll(r)
		r.Close()
		h.Close()
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Fatalf("scratch files survived Close: %v, %v", entries, err)
	}
}
