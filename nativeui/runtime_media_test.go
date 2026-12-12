package nativeui

import (
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
)

func TestRuntimeScreenRefreshLeavesDestinationDraftOwnerIntact(t *testing.T) {
	for _, command := range []string{"render-screen", "open-collection"} {
		t.Run(command, func(t *testing.T) {
			testRuntimeRefreshLeavesDestinationDraftOwnerIntact(t, command)
		})
	}
}

func testRuntimeRefreshLeavesDestinationDraftOwnerIntact(t *testing.T, kind string) {
	t.Helper()
	store, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	form := func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Editor", Form: &Form{Draft: &Draft{Key: "note"},
			Fields: []Field{{Key: "title", Kind: "text", Label: "Title", Value: "Baseline"}}}}, nil
	}
	var openDestination func()
	app, err := New("/source",
		Route{Path: "/source", Screen: func(ctx context.Context, request Request) (Screen, error) {
			if openDestination == nil {
				if kind == "open-collection" {
					return Screen{Title: "Source", List: &List{Rows: []Row{{ID: "note", Title: "Note", Destination: "/destination"}}}}, nil
				}
				return Screen{Title: "Source", Text: "Read only"}, nil
			}
			openDestination()
			return form(ctx, request)
		}},
		Route{Path: "/destination", Screen: form},
	)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{Drafts: store})
	if err != nil {
		t.Fatal(err)
	}
	call := func(command Command) Reply {
		command.Version = ProtocolVersion
		reply := runtime.Handle(t.Context(), command)
		if reply.Error != nil {
			t.Fatalf("%s: %+v", command.Kind, reply.Error)
		}
		return reply
	}
	connected := call(Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "webview", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityDrafts: SupportAvailable,
	}}})
	source := call(Command{Kind: "open", Connection: connected.Connection, Route: "/source"})
	var destination Reply
	openDestination = func() {
		// The destination wins while the source refresh is still rendering.
		destination = call(Command{Kind: "open", Connection: connected.Connection, Route: "/destination"})
	}
	refresh := Command{Kind: kind, Connection: connected.Connection, Instance: source.Instance}
	wantInstance := source.Instance
	if kind == "open-collection" {
		refresh.Instance, refresh.Route = "", "/source"
		wantInstance = ""
	}
	refreshed := call(refresh)
	shot := call(Command{Kind: "checkpoint", Connection: connected.Connection, Instance: destination.Instance,
		Revision: 1, Values: map[string]string{"title": "New draft"}})
	if shot.Editor == nil || !shot.Editor.DraftStored || shot.Editor.Values["title"] != "New draft" {
		t.Fatalf("destination retained its draft ownership but could not store its draft: %+v", shot.Editor)
	}
	if refreshed.Instance != wantInstance || refreshed.Editor != nil || refreshed.Screen == nil ||
		refreshed.Screen.Form == nil || refreshed.Screen.Form.Draft != nil || len(refreshed.Screen.Form.Fields) != 0 {
		t.Fatalf("refresh must identify the editor without opening or exposing it: %+v", refreshed)
	}
}

func TestRuntimeMediaRefresh(t *testing.T) {
	for _, test := range []struct{ name, wantError string }{
		{"current screen", ""},
		{"unsupported requirement", "unsupported"},
		{"closed screen", "stale"},
		{"changed route", "stale"},
		{"superseded draft", "stale"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var duringRender func()
			var requires []Requirement
			draft := &Draft{Key: "note"}
			if test.name == "closed screen" {
				// Closing a draft owner also loses ownership. Use an
				// editor without a draft to isolate the closed guard.
				draft = nil
			}
			file := Attachment{ID: "note", Name: "note.txt", MediaType: "text/plain", Size: 4, Destination: "/saved"}
			render := func(context.Context, Request) (Screen, error) {
				if duringRender != nil {
					change := duringRender
					duringRender = nil
					change()
				}
				return Screen{Title: "Editor", Form: &Form{Fields: []Field{{Key: "title", Label: "Title", Kind: "text", Value: "Baseline"}}, Draft: draft},
					Actions: []Action{{ID: "save", Label: "Save", Commit: true}}, Requires: requires, Attachments: []Attachment{file}}, nil
			}
			save := map[string]Handle{"save": func(context.Context, Request) (Result, error) {
				return Result{ClearDraft: true, Saved: &SavedState{Route: "/saved", Values: map[string]string{"title": "Saved"}}}, nil
			}}
			app, err := New("/new", Route{Path: "/new", Screen: render, Actions: save}, Route{Path: "/saved", Screen: render, Actions: save})
			if err != nil {
				t.Fatal(err)
			}
			store, err := behavior.NewFileDraftStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{Drafts: store})
			if err != nil {
				t.Fatal(err)
			}
			call := func(command Command) Reply {
				command.Version = ProtocolVersion
				return runtime.Handle(t.Context(), command)
			}
			hello := call(Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "gpu", Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityDrafts: SupportAvailable,
			}}})
			if hello.Error != nil || hello.Connection == "" {
				t.Fatalf("attach renderer: %+v", hello)
			}
			open := Command{Kind: "open", Connection: hello.Connection, Route: "/new"}
			opened := call(open)
			if opened.Error != nil || opened.Instance == "" {
				t.Fatalf("open editor: %+v", opened)
			}
			media := Command{Kind: "render-media", Connection: hello.Connection, Instance: opened.Instance}
			checkpoint := Command{Kind: "checkpoint", Connection: hello.Connection, Instance: opened.Instance, Revision: 1}
			switch test.name {
			case "current screen":
				checkpoint.Values = map[string]string{"title": "Edited"}
				if reply := call(checkpoint); reply.Error != nil || reply.Editor == nil || !reply.Editor.DraftStored {
					t.Fatalf("checkpoint editor: %+v", reply)
				}
				media.Revision = 2
			case "unsupported requirement":
				requires = []Requirement{{Capability: CapabilityShare}}
			case "closed screen":
				duringRender = func() {
					if reply := call(Command{Kind: "close", Connection: hello.Connection, Instance: opened.Instance}); reply.Error != nil {
						t.Fatalf("close editor: %+v", reply)
					}
				}
			case "changed route":
				duringRender = func() {
					command := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance,
						Revision: 1, Action: "save", RequestID: "save", Values: map[string]string{"title": "Saved"}}
					if reply := call(command); reply.Error != nil {
						t.Fatalf("save editor: %+v", reply)
					}
					command.Kind = "complete"
					if reply := call(command); reply.Error != nil || reply.Response == nil || reply.Response.Saved == nil || reply.Response.Saved.Route != "/saved" {
						t.Fatalf("adopt saved route: %+v", reply)
					}
				}
			case "superseded draft":
				duringRender = func() {
					if reply := call(open); reply.Error != nil || reply.Instance == "" || reply.Instance == opened.Instance {
						t.Fatalf("open replacement editor: %+v", reply)
					}
				}
			}
			reply := call(media)
			if test.wantError != "" {
				if reply.Error == nil || reply.Error.Code != test.wantError || reply.Screen != nil {
					t.Fatalf("media refresh = %+v, want %s with no screen", reply, test.wantError)
				}
				return
			}
			if reply.Error != nil || reply.Screen == nil || reply.Screen.Route != "/new" || reply.Screen.Form != nil || reply.Editor != nil ||
				len(reply.Screen.Attachments) != 1 || reply.Screen.Attachments[0] != file {
				t.Fatalf("valid refresh must return only media: %+v", reply)
			}
			checkpoint.Values = nil
			if reply := call(checkpoint); reply.Error != nil || reply.Editor == nil ||
				reply.Editor.Values["title"] != "Edited" || !reply.Editor.DraftStored {
				t.Fatalf("media refresh changed the checkpoint revision or draft: %+v", reply)
			}
		})
	}
}
