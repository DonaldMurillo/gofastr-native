package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/internal/actionorigin"
)

func TestReclaimSettledActionsPreservesSafetyReceiptsAndEffects(t *testing.T) {
	session := &runtimeSession{actions: make(map[string]*runtimeAction), effects: make(map[string]EffectReceipt)}
	record := func(id string, change func(*runtimeAction)) {
		entry := &runtimeAction{finished: true, settled: true, effectIDs: map[string]string{"haptic": id}}
		if change != nil {
			change(entry)
		}
		session.recordAction(id, entry)
		session.effects[id] = EffectReceipt{ID: id}
	}
	record("oldest", nil)
	for _, p := range []struct {
		id     string
		change func(*runtimeAction)
	}{
		{"unsettled", func(r *runtimeAction) { r.settled = false }},
		{"unknown", func(r *runtimeAction) { r.unknown = true }},
		{"editor-commit", func(r *runtimeAction) { r.submitted = &behavior.Submission{} }},
		{"presentation", func(r *runtimeAction) { r.presentationID = "presented" }},
		{"file", func(r *runtimeAction) { r.fileID = "picked" }},
		{"service", func(r *runtimeAction) { r.serviceID = "admitted" }},
		{"continuation", func(r *runtimeAction) { r.resolves = "resolved" }},
		{"service-response", func(r *runtimeAction) { r.response.Service = &ServiceRequest{} }},
		{"append", nil}, {"current-admission", nil}, {"newest", nil},
	} {
		record(p.id, p.change)
	}
	session.appendRequest = "append"
	target := len(session.actions) - 1
	session.active = true
	session.reclaimSettledActions(target, "current-admission")
	session.active, session.uncertain = false, true
	session.reclaimSettledActions(target, "current-admission")
	session.uncertain = false
	if len(session.actions) != target+1 {
		t.Fatal("reclamation ran during an active or uncertain action")
	}
	session.reclaimSettledActions(target, "current-admission")
	if _, ok := session.retiredActionIDs["oldest"]; !ok || session.actions["oldest"] != nil {
		t.Fatal("oldest settled plain receipt was not retired")
	}
	if _, ok := session.effects["oldest"]; ok {
		t.Fatal("effect for reclaimed receipt was not removed")
	}
	session.reclaimSettledActions(0, "current-admission")
	if _, ok := session.retiredActionIDs["newest"]; !ok || len(session.actions) != target-1 {
		t.Fatal("expected only the two plain, unprotected receipts to be retired")
	}
	for id := range session.actions {
		if _, ok := session.effects[id]; !ok {
			t.Fatalf("lost effect for retained receipt %q", id)
		}
	}
	(&Runtime{}).scrubProtected(session)
	if len(session.actions) != 0 || len(session.actionOrder) != 0 || len(session.effects) != 0 || len(session.retiredActionIDs) != 0 || len(session.retiredActionOrder) != 0 {
		t.Fatal("protected-screen scrub retained action or effect state")
	}
}

func TestRetiredActionIdentitiesStayBounded(t *testing.T) {
	const retained = 1024
	session := &runtimeSession{}
	for i := range retained + 2 {
		session.retireActionID(fmt.Sprintf("receipt-%d", i))
	}
	if len(session.retiredActionIDs) != retained || len(session.retiredActionOrder) != retained {
		t.Fatalf("expected %d retired identities, got %d/%d", retained, len(session.retiredActionIDs), len(session.retiredActionOrder))
	}
	for _, id := range []string{"receipt-0", "receipt-1"} {
		if _, ok := session.retiredActionIDs[id]; ok {
			t.Fatalf("old identity %q was not removed in FIFO order", id)
		}
	}
	for _, id := range []string{"receipt-2", fmt.Sprintf("receipt-%d", retained+1)} {
		if _, ok := session.retiredActionIDs[id]; !ok {
			t.Fatalf("in-window identity %q was lost", id)
		}
	}
}

func TestForegroundAdmissionReclaimsSettledReceiptsAtCapacity(t *testing.T) {
	for _, tc := range []struct {
		name string
		cap  int
		show Result
		id   func(Reply) string
	}{
		{"presentation", maxForegroundReceipts, Result{Presentation: &Presentation{ID: "show", Kind: PresentationAlert, Title: "Choose", Choices: []PresentationChoice{{ID: "ok", Label: "OK"}}}}, func(r Reply) string { return r.PresentationID }},
		{"files", maxForegroundReceipts, Result{Files: &FileRequest{ID: "show", Pick: &files.Pick{Title: "Choose", MaxBytes: 16}}}, func(r Reply) string { return r.FileID }},
		{"service", maxActionReceipts, Result{Service: &ServiceRequest{ID: "show", Network: &network.Request{Operation: network.Status}}}, func(r Reply) string { return r.ServiceID }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/limit", Route{
				Path: "/limit",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Limit", Text: "Choose", Actions: []Action{{ID: "show", Label: "Show"}}}, nil
				},
				Actions:       map[string]Handle{"show": func(context.Context, Request) (Result, error) { return tc.show, nil }},
				Presentations: map[string]Respond{"show": func(context.Context, Request, PresentationResult) (Result, error) { return Result{}, nil }},
				Files:         map[string]FileRespond{"show": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil }},
				Services:      map[string]ServiceRespond{"show": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
			})
			if err != nil {
				t.Fatal(err)
			}
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			conn := serviceConnection(t, rt)
			opened := presentationCommand(t, rt, Command{Kind: "open", Connection: conn, Route: "/limit"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			cmd := Command{Kind: "action", Connection: conn, Instance: opened.Instance, RequestID: "show", Action: "show"}
			if reply := presentationCommand(t, rt, cmd); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			session := rt.sessions[opened.Instance]
			for i := 1; i < tc.cap; i++ {
				session.recordAction(fmt.Sprintf("settled-%d", i), &runtimeAction{finished: true, settled: true})
			}
			cmd.Kind = "complete"
			if completed := presentationCommand(t, rt, cmd); completed.Error != nil || tc.id(completed) == "" {
				t.Fatalf("foreground task was refused at a reclaimable limit: %+v", completed)
			}
			if len(session.actions) != maxActionReceipts/2 || session.actions["show"] == nil {
				t.Fatalf("admission did not retain the foreground receipt and recent window (%d receipts)", len(session.actions))
			}
		})
	}
}

func TestReplyAlwaysEncodesZeroRevisionAndEditorFlags(t *testing.T) {
	encoded, err := json.Marshal(Reply{Version: 1, Editor: &EditorState{}})
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &wire); err != nil || string(wire["revision"]) != "0" {
		t.Fatalf("zero revision is part of the renderer contract: %s, %v", encoded, err)
	}
	var editor map[string]json.RawMessage
	if err := json.Unmarshal(wire["editor"], &editor); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"dirty", "pending", "unknown", "restored", "draftStored", "canLeave", "canNavigate"} {
		if string(editor[flag]) != "false" {
			t.Fatalf("missing required editor flag %s: %s", flag, wire["editor"])
		}
	}
}

func TestRuntimeNewEditorOwnsSemanticDraft(t *testing.T) {
	rt, conn, _ := runtimeFixture(t, func(context.Context, Request) (Result, error) { return Result{}, nil })
	store, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rt.options.Drafts = store
	open := Command{Version: 1, Kind: "open", Connection: conn, Route: "/new"}
	first := rt.Handle(context.Background(), open)
	cp := Command{Version: 1, Kind: "checkpoint", Connection: conn, Instance: first.Instance, Revision: 1, Values: map[string]string{"title": "first draft"}}
	if r := rt.Handle(context.Background(), cp); r.Error != nil || !r.Editor.DraftStored {
		t.Fatalf("first checkpoint: %+v", r)
	}
	second := rt.Handle(context.Background(), open)
	if second.Error != nil || !second.Editor.Restored || second.Editor.Values["title"] != "first draft" {
		t.Fatalf("new editor did not recover draft: %+v", second)
	}
	cp.Values["title"], cp.Revision = "obsolete delayed checkpoint", 2
	assertAudioErrCode(t, rt.Handle(context.Background(), cp), "superseded", "obsolete editor checkpoint")
	cp.Instance, cp.Values["title"] = second.Instance, "new owner"
	if r := rt.Handle(context.Background(), cp); r.Error != nil || !r.Editor.DraftStored {
		t.Fatalf("new owner could not checkpoint: %+v", r)
	}
	if stored, found, err := store.Load(context.Background(), "test-draft"); err != nil || !found || stored.Current["title"] != "new owner" {
		t.Fatalf("obsolete work replaced newer draft: %+v, %v", stored, err)
	}
	rt.options.MaxSessions = len(rt.sessions)
	assertAudioErrCode(t, rt.Handle(context.Background(), open), "busy", "screen capacity")
	cp.Revision, cp.Values["title"] = 3, "owner after refused open"
	if r := rt.Handle(context.Background(), cp); r.Error != nil || !r.Editor.DraftStored {
		t.Fatalf("refused open stole the current editor's draft: %+v", r)
	}
}

func runtimeFixture(t *testing.T, save Handle) (*Runtime, string, string) {
	t.Helper()
	editor := func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Editor", Actions: []Action{{ID: "save", Label: "Save", Commit: true}}, Form: &Form{Fields: []Field{{Key: "title", Label: "Title", Kind: "text", Value: "saved"}}, Draft: &Draft{Key: "test-draft"}}}, nil
	}
	app, err := New("/new", Route{Path: "/new", Screen: editor, Actions: map[string]Handle{"save": save}}, Route{Path: "/items/{id}", Screen: editor, Actions: map[string]Handle{"save": save}})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := rt.Handle(context.Background(), Command{Version: 1, Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "webview", Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityShare: SupportFallback}}})
	if hello.Error != nil || hello.Connection == "" {
		t.Fatalf("handshake: %+v", hello)
	}
	opened := rt.Handle(context.Background(), Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/new"})
	if opened.Error != nil || opened.Instance == "" || opened.Editor == nil {
		t.Fatalf("open: %+v", opened)
	}
	return rt, hello.Connection, opened.Instance
}

func TestActionOriginIsScopedToTheAdmittedHandler(t *testing.T) {
	var calls int
	rt, conn, inst := runtimeFixture(t, func(context.Context, Request) (Result, error) {
		calls++
		if got := actionorigin.Current(); got != "start-1" {
			t.Errorf("handler got %q", got)
		}
		return Result{ClearDraft: true}, nil
	})
	cmd := Command{Version: 1, Kind: "action", Connection: conn, Instance: inst, Revision: 1, Action: "save", RequestID: "start-1", Values: map[string]string{"title": "start"}}
	for range 2 {
		if r := rt.Handle(t.Context(), cmd); r.Error != nil {
			t.Fatal(r.Error)
		}
		if actionorigin.Current() != "" {
			t.Fatal("action leaked beyond handler")
		}
	}
	if calls != 1 {
		t.Fatalf("%d calls", calls)
	}
}

func TestRuntimeOpensDestinationOnceAfterSettling(t *testing.T) {
	for _, kind := range []string{"push", "sheet", "replace"} {
		t.Run(kind, func(t *testing.T) {
			var reads, writes int
			app, err := New("/new",
				Route{Path: "/new", Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "New", Form: &Form{Fields: []Field{{Key: "name", Label: "Name", Kind: "text"}}}, Actions: []Action{{ID: "save", Label: "Save", Commit: true}}}, nil
				}, Actions: map[string]Handle{"save": func(context.Context, Request) (Result, error) {
					writes++
					return Result{Navigation: &Navigation{Kind: kind, Route: "/items/42"}}, nil
				}}},
				Route{Path: "/items/{id}", Screen: func(context.Context, Request) (Screen, error) {
					reads++
					return Screen{Title: "Item", Text: "Created"}, nil
				}},
			)
			if err != nil {
				t.Fatal(err)
			}
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			hello := serviceHello("uikit")
			hello.Operations = map[Capability][]string{CapabilityNavigation: {"deferred-open", "replace"}}
			handshake := presentationCommand(t, rt, Command{Kind: "hello", Hello: hello})
			if handshake.Error != nil || !handshake.RetainingOpen {
				t.Fatalf("retaining open not confirmed: %+v", handshake)
			}
			conn := handshake.Connection
			open := Command{Version: 1, Kind: "open", Connection: conn, Route: "/new"}
			first := rt.Handle(t.Context(), open)
			cmd := Command{Version: 1, Kind: "action", Connection: conn, Instance: first.Instance, RequestID: "save-1", Action: "save", Revision: 1, Values: map[string]string{"name": "New item"}}
			if r := rt.Handle(t.Context(), cmd); r.Error != nil || r.Response == nil || r.Response.Screen != nil {
				t.Fatalf("action must leave loading to open: %+v", r)
			}
			cmd.Kind = "complete"
			for range 2 {
				r := rt.Handle(t.Context(), cmd)
				if r.Error != nil || !r.Committed || r.Response == nil || r.Response.Navigation == nil || r.Response.Navigation.Kind != kind || r.Response.Screen != nil || reads != 0 || writes != 1 {
					t.Fatalf("completion with %d reads and %d writes: %+v", reads, writes, r)
				}
				open.Route = r.Response.Navigation.Route
			}
			if r := rt.Handle(t.Context(), open); r.Error != nil || r.Screen == nil || r.Screen.Title != "Item" || reads != 1 {
				t.Fatalf("open with %d reads: %+v", reads, r)
			}
			if r, err := app.Dispatch(t.Context(), "/new", "save", cmd.Values); err != nil || r.Screen == nil || r.Screen.Title != "Item" || reads != 2 {
				t.Fatalf("legacy dispatch did not include the destination: %+v %v", r, err)
			}
			if kind == "replace" {
				old := presentationCommand(t, rt, Command{Kind: "hello", Hello: serviceHello("uikit")})
				if old.Error != nil || old.RetainingOpen {
					t.Fatalf("legacy renderer received an unrequested operation: %+v", old)
				}
				legacy := old.Connection
				open.Connection, open.Route = legacy, "/new"
				cmd.Connection, cmd.Instance, cmd.Kind = legacy, rt.Handle(t.Context(), open).Instance, "action"
				if r := rt.Handle(t.Context(), cmd); r.Error != nil || r.Response == nil || r.Response.Navigation == nil || r.Response.Navigation.Kind != "push" || reads != 3 {
					t.Fatalf("older renderer did not get an eager push: %+v", r)
				}
				cmd.Kind = "complete"
				if r := rt.Handle(t.Context(), cmd); r.Error != nil || r.Response == nil || r.Response.Navigation == nil || r.Response.Navigation.Kind != "push" {
					t.Fatalf("older renderer completed with unsupported navigation: %+v", r)
				}
			}
			contract, err := Negotiate(*hello)
			if err != nil {
				t.Fatal(err)
			}
			nested := withRendererContract(t.Context(), &contract)
			if r, err := app.Dispatch(nested, "/new", "save", cmd.Values); err != nil || r.Screen == nil || r.Screen.Title != "Item" {
				t.Fatalf("nested direct dispatch lost its destination: %+v %v", r, err)
			}
			if _, err := app.commandResult(nested, Route{}, Result{Navigation: &Navigation{Kind: kind, Route: "/missing"}}, nil, true); err == nil {
				t.Fatal("deferred open accepted an unregistered destination")
			}
		})
	}
}

func TestReplacementLeavesTheSourceDraftWritableUntilMounted(t *testing.T) {
	for _, order := range []string{"cancel", "close-source-first", "edit-destination-first"} {
		t.Run(order, func(t *testing.T) {
			rt, conn, _ := runtimeFixture(t, func(context.Context, Request) (Result, error) { return Result{}, nil })
			store, err := behavior.NewFileDraftStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			rt.options.Drafts = store
			open := Command{Version: 1, Kind: "open", Connection: conn, Route: "/new"}
			first := rt.Handle(t.Context(), open)
			open.Instance, open.Route = first.Instance, "/missing"
			if reply := rt.Handle(t.Context(), open); reply.Error == nil || reply.Instance != "" {
				t.Fatalf("a refused open returned the source as its destination: %+v", reply)
			}
			open.Route = "/items/42"
			retain := open
			retain.Instance, retain.Retaining = "", first.Instance
			if r := presentationCommand(t, rt, retain); r.Error == nil || r.Error.Code != "conflict" || r.Instance != "" {
				t.Fatalf("pushing another owner of the retained draft: %+v", r)
			}
			if r := rt.Handle(t.Context(), Command{Version: 1, Kind: "checkpoint", Connection: conn, Instance: first.Instance, Values: map[string]string{"title": "edited"}}); r.Error != nil || !r.Editor.DraftStored {
				t.Fatalf("retained editor lost the draft: %+v", r)
			}
			second := rt.Handle(t.Context(), open)
			if second.Error != nil || second.Instance == "" || second.Instance == first.Instance {
				t.Fatalf("replace: %+v", second)
			}
			closeScreen := func(id string) {
				t.Helper()
				if r := rt.Handle(t.Context(), Command{Version: 1, Kind: "close", Connection: conn, Instance: id}); r.Error != nil {
					t.Fatal(r.Error)
				}
			}
			checkpoint := func(id string, revision uint64) Reply {
				return rt.Handle(t.Context(), Command{Version: 1, Kind: "checkpoint", Connection: conn, Instance: id, Revision: revision, Values: map[string]string{"title": order}})
			}
			retained := second.Instance
			switch order {
			case "cancel":
				retained = first.Instance
				if r := checkpoint(retained, 1); r.Error != nil {
					t.Fatalf("a pending replacement stole newer edits: %+v", r)
				}
				closeScreen(second.Instance)
			case "edit-destination-first":
				if r := checkpoint(retained, 1); r.Error != nil {
					t.Fatal(r.Error)
				}
				assertAudioErrCode(t, checkpoint(first.Instance, 1), "superseded", "retired source")
				closeScreen(first.Instance)
			default:
				closeScreen(first.Instance)
			}
			if r := checkpoint(retained, 2); r.Error != nil || !r.Editor.DraftStored {
				t.Fatalf("surviving editor lost the draft: %+v", r)
			}
			if got, found, err := store.Load(t.Context(), "test-draft"); err != nil || !found || got.Current["title"] != order {
				t.Fatalf("surviving draft = %+v, %v", got, err)
			}
		})
	}
}

func TestRetainedOpenRequiresAnActiveSourceOnTheSameConnection(t *testing.T) {
	rt, conn, source := runtimeFixture(t, func(context.Context, Request) (Result, error) { return Result{}, nil })
	open := Command{Kind: "open", Connection: conn, Retaining: source, Route: "/items/7"}
	if r := presentationCommand(t, rt, open); r.Error != nil || r.Instance == "" || r.Instance == source {
		t.Fatalf("open without a draft collision: %+v", r)
	}
	open.Instance = source
	assertAudioErrCode(t, presentationCommand(t, rt, open), "invalid_request", "both retain and replace")
	open.Instance, open.Connection = "", connectServiceFixture(t, rt, serviceHello("android"))
	assertAudioErrCode(t, presentationCommand(t, rt, open), "expired", "other connection")
	open.Connection = conn
	presentationCommand(t, rt, Command{Kind: "close", Connection: conn, Instance: source})
	assertAudioErrCode(t, presentationCommand(t, rt, open), "expired", "source closed")
}

func TestCommittedContinuationSurvivesDeferredNavigationRecovery(t *testing.T) {
	for _, renderer := range []string{"uikit", "android"} {
		for _, kind := range []string{"push", "sheet", "replace"} {
			t.Run(renderer+"/"+kind, func(t *testing.T) {
				hello := serviceHello(renderer)
				hello.Operations = map[Capability][]string{CapabilityNavigation: {"deferred-open", "replace"}}
				request := &ServiceRequest{ID: "device", Commit: true, Network: &network.Request{Operation: network.Status}}
				writes := 0
				rt, command := serviceFixtureWithHello(t, request, func(context.Context, Request, ServiceResult) (Result, error) {
					writes++
					return Result{Navigation: &Navigation{Kind: kind, Route: "/device"}}, nil
				}, nil, hello)
				command.Values["body"] = "saved"
				asked := admitService(t, rt, command)
				if asked.Committed {
					t.Fatal("the action only requested a service")
				}
				command.Kind, command.RequestID, command.ServiceID = "service-result", "returned", asked.ServiceID
				command.ServiceResult = &ServiceResult{Status: EffectCompleted, Network: &network.Result{Transport: "none"}}
				if r := presentationCommand(t, rt, command); r.Error != nil || r.Committed {
					t.Fatalf("unexpected admission: %+v", r)
				}
				command.Kind, command.ServiceResult = "complete", nil
				for range 2 {
					r := presentationCommand(t, rt, command)
					if r.Error != nil || !r.Committed || writes != 1 || r.Response == nil || r.Response.Saved != nil || r.Response.Navigation == nil || r.Response.Navigation.Kind != kind || r.Response.Screen != nil {
						t.Fatalf("lost commit after %d writes: %+v", writes, r)
					}
				}
			})
		}
	}
}

func TestConfirmedWriteSurvivesRefusedReplacement(t *testing.T) {
	for _, renderer := range []string{"uikit", "android"} {
		t.Run(renderer, func(t *testing.T) {
			rt, _, calls := presentationFixture(t)
			store, err := behavior.NewFileDraftStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			rt.options.Drafts = store
			route := &rt.app.routes[0]
			render, choose := route.Screen, route.Actions["choose"]
			route.Screen = func(ctx context.Context, req Request) (Screen, error) {
				s, err := render(ctx, req)
				s.Text = ""
				s.Form = &Form{Draft: &Draft{Key: "personal"}, Fields: []Field{{Key: "note", Label: "Note", Kind: "text"}}}
				return s, err
			}
			route.Actions["choose"] = func(ctx context.Context, req Request) (Result, error) {
				result, err := choose(ctx, req)
				result.Presentation.Commit = true
				return result, err
			}
			route.Presentations["choose"] = func(context.Context, Request, PresentationResult) (Result, error) {
				calls.Add(1)
				return Result{Navigation: &Navigation{Kind: "replace", Route: "/showcase"}}, nil
			}
			hello := serviceHello(renderer)
			hello.Operations = map[Capability][]string{CapabilityNavigation: {"replace", "deferred-open"}}
			hello.Capabilities[CapabilityDrafts] = SupportAvailable
			conn := connectServiceFixture(t, rt, hello)
			opened := presentationCommand(t, rt, Command{Kind: "open", Connection: conn, Route: "/showcase"})
			cmd := Command{Kind: "action", Connection: conn, Instance: opened.Instance, RequestID: "choose", Action: "choose", Revision: 1, Values: map[string]string{"note": "unsent"}}
			if reply := presentationCommand(t, rt, cmd); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			cmd.Kind = "complete"
			show := presentationCommand(t, rt, cmd)
			cmd.Kind, cmd.RequestID, cmd.PresentationID, cmd.Choice, cmd.Selected = "respond", "confirmed", show.PresentationID, "apply", []string{"first"}
			if reply := presentationCommand(t, rt, cmd); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			cmd.Kind = "complete"
			for range 2 {
				r := presentationCommand(t, rt, cmd)
				if r.Error == nil || r.Error.Code != "unsaved_changes" || !r.Committed || r.Response == nil || r.Response.Navigation != nil ||
					r.Editor == nil || !r.Editor.DraftStored || !r.Editor.Dirty || r.Editor.Values["note"] != "unsent" || calls.Load() != 1 {
					t.Fatalf("refused navigation lost the write or draft after %d writes: %+v", calls.Load(), r)
				}
			}
		})
	}
}

func TestRuntimePreservesNewerInputAndAdoptsCreatedIdentity(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	var finalRoute string
	rt, conn, inst := runtimeFixture(t, func(ctx context.Context, request Request) (Result, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		finalRoute = request.Route
		return Result{ClearDraft: true, Navigation: &Navigation{Kind: "pop"}, Saved: &SavedState{Route: "/items/42", Values: map[string]string{"title": request.Values["title"]}}, Haptic: "success"}, nil
	})
	cmd := Command{Version: 1, Kind: "action", Connection: conn, Instance: inst, RequestID: "save-1", Action: "save", Revision: 1, Values: map[string]string{"title": "submitted"}}
	completed := make(chan Reply, 1)
	go func() { completed <- rt.Handle(context.Background(), cmd) }()
	<-started
	cp := cmd
	cp.Kind, cp.Revision, cp.Values = "checkpoint", 2, map[string]string{"title": "newer typing"}
	if obs := rt.Handle(context.Background(), cp); obs.Error != nil || !obs.Editor.Pending || obs.Editor.Values["title"] != "newer typing" {
		t.Fatalf("checkpoint blocked by business execution: %+v", obs)
	}
	dup := cmd
	dup.Revision = 2
	if r := rt.Handle(context.Background(), dup); r.Error == nil {
		t.Fatal("duplicate pending action admitted")
	}
	close(release)
	if r := <-completed; r.Error != nil {
		t.Fatal(r.Error)
	}
	cp.Kind = "complete"
	if r := rt.Handle(context.Background(), cp); r.Error != nil || r.Response.Navigation != nil || r.Editor.CanNavigate || r.Editor.Pending || r.Editor.Baseline["title"] != "submitted" || r.Editor.Values["title"] != "newer typing" {
		t.Fatalf("completion lost newer input: %+v %+v", r, r.Editor)
	}
	cp.Kind, cp.RequestID = "action", "save-2"
	if r := rt.Handle(context.Background(), cp); r.Error != nil {
		t.Fatal(r.Error)
	}
	cp.Kind = "complete"
	if r := rt.Handle(context.Background(), cp); r.Error != nil || !r.Editor.CanNavigate || r.Response.Navigation == nil || finalRoute != "/items/42" || calls.Load() != 2 {
		t.Fatalf("a second save recreated the entity or failed: route=%q calls=%d reply=%+v", finalRoute, calls.Load(), r)
	}
	cp.Kind = "action"
	if r := rt.Handle(context.Background(), cp); r.Error != nil || calls.Load() != 2 {
		t.Fatalf("completed request replayed the mutation: %+v calls=%d", r, calls.Load())
	}
}

func TestRuntimeForwardNavigationRequiresPreservedDraft(t *testing.T) {
	for _, sc := range []struct {
		name, kind       string
		persist, allowed bool
	}{
		{"push with stored draft", "push", true, true},
		{"sheet with stored draft", "sheet", true, true},
		{"push without draft storage", "push", false, false},
		{"pop does not abandon dirty editor", "pop", true, false},
		{"replace does not abandon dirty editor", "replace", true, false},
	} {
		t.Run(sc.name, func(t *testing.T) {
			app, err := New("/editor",
				Route{Path: "/editor", Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Editor", Actions: []Action{{ID: "next", Label: "Next"}}, Form: &Form{Fields: []Field{{Key: "title", Label: "Title", Kind: "text", Value: "Saved"}}, Draft: &Draft{Key: "draft"}}}, nil
				}, Actions: map[string]Handle{"next": func(context.Context, Request) (Result, error) {
					return Result{Navigation: &Navigation{Kind: sc.kind, Route: "/child"}, ClearDraft: true}, nil
				}}},
				Route{Path: "/child", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Child", Text: "Content"}, nil }},
			)
			if err != nil {
				t.Fatal(err)
			}
			var opts RuntimeOptions
			if sc.persist {
				if opts.Drafts, err = behavior.NewFileDraftStore(t.TempDir()); err != nil {
					t.Fatal(err)
				}
			}
			rt, err := NewRuntime(app, opts)
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			hello := rt.Handle(ctx, Command{Version: 1, Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable}}})
			opened := rt.Handle(ctx, Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/editor"})
			cmd := Command{Version: 1, Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "next", Action: "next", Revision: 1, Values: map[string]string{"title": "Unsaved"}}
			if r := rt.Handle(ctx, cmd); r.Error != nil {
				t.Fatal(r.Error)
			}
			cmd.Kind = "complete"
			r := rt.Handle(ctx, cmd)
			if r.Editor == nil || !r.Editor.Dirty || r.Editor.Values["title"] != "Unsaved" || r.Response == nil || r.Response.ClearDraft {
				t.Fatalf("navigation lost or cleared current edits: %+v", r)
			}
			if sc.allowed {
				if r.Error != nil || r.Response.Navigation == nil || !r.Editor.DraftStored {
					t.Fatalf("stored draft cannot open a child screen: %+v", r)
				}
			} else if r.Response.Navigation != nil || r.Error == nil || r.Error.Code != "unsaved_changes" {
				t.Fatalf("unsafe navigation must fail visibly: %+v", r)
			}
		})
	}
}

func TestRuntimeUnknownSaveIsNotRetried(t *testing.T) {
	var writes atomic.Int32
	rt, conn, inst := runtimeFixture(t, func(context.Context, Request) (Result, error) {
		writes.Add(1)
		return Result{}, errors.New("commit succeeded but response failed")
	})
	cmd := Command{Version: 1, Kind: "action", Connection: conn, Instance: inst, RequestID: "first", Action: "save", Revision: 1, Values: map[string]string{"title": "maybe saved"}}
	assertAudioErrCode(t, rt.Handle(context.Background(), cmd), "unknown", "uncertain mutation")
	cmd.Kind = "complete"
	if r := rt.Handle(context.Background(), cmd); r.Editor == nil || !r.Editor.Unknown || !r.Editor.Dirty {
		t.Fatalf("uncertain outcome lost the buffer: %+v", r)
	}
	cmd.Kind, cmd.RequestID = "action", "retry"
	if r := rt.Handle(context.Background(), cmd); r.Error == nil || writes.Load() != 1 {
		t.Fatalf("unsafe unknown-outcome retry: %+v writes=%d", r, writes.Load())
	}
}

func openRingRuntime(t *testing.T, commit bool) (*Runtime, Command, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	rt, conn, inst := openClipApp(t, Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Home", Text: "Call", Actions: []Action{{ID: "ring", Label: "Ring", Commit: commit}}}, nil
		},
		Actions: map[string]Handle{"ring": func(context.Context, Request) (Result, error) {
			if calls.Add(1) == 1 {
				return Result{}, errors.New("no answer")
			}
			return Result{}, nil
		}},
	}, RuntimeOptions{}, &Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityShare: SupportFallback}})
	return rt, Command{Version: 1, Kind: "action", Connection: conn, Instance: inst, RequestID: "first", Action: "ring"}, &calls
}

func TestRuntimeWorksAfterAnActionFails(t *testing.T) {
	rt, cmd, calls := openRingRuntime(t, false)
	if r := rt.Handle(context.Background(), cmd); r.Error == nil || r.Error.Code != "internal" || (r.Editor != nil && r.Editor.Unknown) {
		t.Fatalf("a failed action must be a known failure: %+v", r)
	}
	cmd.RequestID = "second"
	if r := rt.Handle(context.Background(), cmd); r.Error != nil || calls.Load() != 2 {
		t.Fatalf("the action must work again: %+v calls=%d", r.Error, calls.Load())
	}
}

func TestRuntimeNeverRepeatsAnUnknownCommit(t *testing.T) {
	rt, cmd, calls := openRingRuntime(t, true)
	assertAudioErrCode(t, rt.Handle(context.Background(), cmd), "unknown", "failed commit")
	cmd.RequestID = "second"
	if r := rt.Handle(context.Background(), cmd); r.Error == nil || calls.Load() != 1 {
		t.Fatalf("committed again after an unknown outcome: %+v calls=%d", r.Error, calls.Load())
	}
}

func TestRuntimeRejectsStaleAndForeignInstances(t *testing.T) {
	rt, conn, inst := runtimeFixture(t, func(context.Context, Request) (Result, error) { return Result{}, nil })
	cmd := Command{Version: 1, Kind: "checkpoint", Connection: conn, Instance: inst, Revision: 2, Values: map[string]string{"title": "new"}}
	if r := rt.Handle(context.Background(), cmd); r.Error != nil {
		t.Fatal(r.Error)
	}
	cmd.Revision, cmd.Values = 1, map[string]string{"title": "old"}
	assertAudioErrCode(t, rt.Handle(context.Background(), cmd), "stale", "stale checkpoint")
	cmd.Connection = "another-renderer"
	if r := rt.Handle(context.Background(), cmd); r.Error == nil {
		t.Fatal("accepted another renderer's instance")
	}
	for _, payload := range []string{`{"version":1,"kind":"hello","unexpected":true}`, `{} {}`, stringsOfSize(8<<20 + 1)} {
		if _, err := rt.CommandJSON(context.Background(), payload); err == nil {
			t.Fatal("invalid command escaped the bounded wire decoder")
		}
	}
}

func TestRuntimeExpiresIdleConnections(t *testing.T) {
	rt, conn, inst := runtimeFixture(t, func(context.Context, Request) (Result, error) { return Result{}, nil })
	now := time.Now()
	rt.options.Now = func() time.Time { return now }
	now = now.Add(time.Hour)
	rt.mu.Lock()
	rt.expire()
	rt.mu.Unlock()
	assertAudioErrCode(t, rt.Handle(context.Background(), Command{Version: 1, Kind: "checkpoint", Connection: conn, Instance: inst}), "expired", "expired renderer")
}

func stringsOfSize(size int) string { return string(make([]byte, size)) }

func TestRuntimeRequestInstanceMatchesOpenAndActions(t *testing.T) {
	var renderInstances []string
	var renderForAction []bool
	var renderRefresh []bool
	var actionInstances []string
	var actionForAction []bool
	app, err := New("/edit", Route{
		Path: "/edit",
		Screen: func(_ context.Context, req Request) (Screen, error) {
			renderInstances = append(renderInstances, req.Instance)
			renderForAction = append(renderForAction, req.ForAction)
			renderRefresh = append(renderRefresh, req.Refresh)
			return Screen{
				Title:   "Edit",
				Actions: []Action{{ID: "save", Label: "Save", Commit: true}},
				Form:    &Form{Fields: []Field{{Key: "title", Label: "Title", Kind: "text"}}},
			}, nil
		},
		Actions: map[string]Handle{
			"save": func(_ context.Context, req Request) (Result, error) {
				actionInstances = append(actionInstances, req.Instance)
				actionForAction = append(actionForAction, req.ForAction)
				return Result{}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Render(context.Background(), "/edit", nil); err != nil {
		t.Fatal(err)
	}
	if len(renderInstances) != 1 || renderInstances[0] != "" || renderForAction[0] || renderRefresh[0] {
		t.Fatalf("stateless Render got Instance %q ForAction %v Refresh %v, want empty/false/false", renderInstances, renderForAction, renderRefresh)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := rt.Handle(context.Background(), Command{Version: 1, Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable},
	}})
	open1 := rt.Handle(context.Background(), Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/edit"})
	if open1.Error != nil || open1.Instance == "" {
		t.Fatalf("open1 failed: %+v", open1.Error)
	}
	if media := rt.Handle(context.Background(), Command{Version: 1, Kind: "render-media", Connection: hello.Connection, Instance: open1.Instance}); media.Error != nil {
		t.Fatalf("render-media failed: %+v", media.Error)
	}
	act1 := rt.Handle(context.Background(), Command{Version: 1, Kind: "action", Connection: hello.Connection, Instance: open1.Instance, RequestID: "r1", Action: "save", Values: map[string]string{"title": "A"}})
	if act1.Error != nil {
		t.Fatalf("act1 failed: %+v", act1.Error)
	}
	open2 := rt.Handle(context.Background(), Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/edit"})
	if open2.Error != nil || open2.Instance == "" || open2.Instance == open1.Instance {
		t.Fatalf("open2 instance = %q, open1 = %q, err = %+v", open2.Instance, open1.Instance, open2.Error)
	}
	if len(renderInstances) != 5 || renderInstances[1] != open1.Instance || renderInstances[2] != open1.Instance || renderInstances[3] != open1.Instance || renderInstances[4] != open2.Instance {
		t.Fatalf("renderInstances = %v, want [\"\" %s %s %s %s]", renderInstances, open1.Instance, open1.Instance, open1.Instance, open2.Instance)
	}
	if renderForAction[1] || renderForAction[2] || !renderForAction[3] || renderForAction[4] {
		t.Fatalf("renderForAction = %v, want [false false false true false]", renderForAction)
	}
	if renderRefresh[1] || !renderRefresh[2] || renderRefresh[3] || renderRefresh[4] {
		t.Fatalf("renderRefresh = %v, want [false false true false false]", renderRefresh)
	}
	if len(actionInstances) != 1 || actionInstances[0] != open1.Instance || actionForAction[0] {
		t.Fatalf("actionInstances = %v ForAction = %v, want [%s] [false]", actionInstances, actionForAction, open1.Instance)
	}
}

func TestRuntimeResetTabs(t *testing.T) {
	nav := ResetTabs()
	app, err := New("/", Route{Path: "/", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Home", Text: "Accounts", Actions: []Action{{ID: "switch", Label: "Switch"}}}, nil
	}, Actions: map[string]Handle{"switch": func(context.Context, Request) (Result, error) { return Result{Navigation: nav}, nil }}})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		advertise bool
		route     string
		ok        bool
	}{{true, "", true}, {true, "/", false}, {false, "", false}} {
		hello := serviceHello("uikit")
		if tc.advertise {
			hello.Operations = map[Capability][]string{CapabilityNavigation: {"reset-tabs"}}
		}
		conn := connectServiceFixture(t, rt, hello)
		opened := presentationCommand(t, rt, Command{Connection: conn, Kind: "open", Route: "/"})
		nav.Route = tc.route
		cmd := Command{Connection: conn, Instance: opened.Instance, Kind: "action", RequestID: "switch-1", Action: "switch"}
		r := presentationCommand(t, rt, cmd)
		if r.Error == nil {
			cmd.Kind = "complete"
			r = presentationCommand(t, rt, cmd)
		}
		if !tc.ok {
			if r.Error == nil {
				t.Fatalf("invalid reset accepted: %+v", tc)
			}
			continue
		}
		if r.Error != nil || r.Response == nil || r.Response.Screen != nil || r.Response.Navigation == nil || *r.Response.Navigation != *ResetTabs() || r.EffectIDs["navigation"] == "" {
			t.Fatalf("reset: %+v", r)
		}
		if replay := presentationCommand(t, rt, cmd); replay.EffectIDs["navigation"] != r.EffectIDs["navigation"] {
			t.Fatal("completion generated a second reset")
		}
	}
}

func TestRejectedCommandsPreserveCheckpoint(t *testing.T) {
	for _, kind := range []string{"unrecognized", "action", "complete", "file-result", "service-result", "respond"} {
		t.Run(kind, func(t *testing.T) {
			rt, conn, inst := runtimeFixture(t, func(context.Context, Request) (Result, error) { return Result{}, nil })
			cmd := Command{Version: 1, Kind: "checkpoint", Connection: conn, Instance: inst, Revision: 1, Values: map[string]string{"title": "typed"}}
			if r := rt.Handle(t.Context(), cmd); r.Error != nil {
				t.Fatal(r.Error)
			}
			invalid := cmd
			if kind != "action" {
				invalid.RequestID = "obsolete"
			}
			invalid.Kind, invalid.Revision, invalid.Values = kind, 99, map[string]string{"title": "wrong"}
			if r := rt.Handle(t.Context(), invalid); r.Error == nil {
				t.Fatal("accepted invalid command")
			}
			cmd.Revision, cmd.Values = 2, nil
			if r := rt.Handle(t.Context(), cmd); r.Error != nil || r.Editor.Values["title"] != "typed" {
				t.Fatalf("rejected command changed editor: %+v, %+v", r.Error, r.Editor)
			}
		})
	}
}

func TestRetryLeavesEditorRevisionAlone(t *testing.T) {
	rt, cmd, _ := openRingRuntime(t, false)
	assertAudioErrCode(t, rt.Handle(t.Context(), cmd), "internal", "first attempt")
	retry := cmd
	retry.Revision = 99
	assertAudioErrCode(t, rt.Handle(t.Context(), retry), "internal", "read receipt")
	cmd.Revision, cmd.RequestID = 1, "next"
	if r := rt.Handle(t.Context(), cmd); r.Error != nil {
		t.Fatal(r.Error)
	}
}
