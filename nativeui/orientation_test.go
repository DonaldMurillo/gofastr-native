package nativeui

import (
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/orientation"
)

func TestOrientationRequestValidation(t *testing.T) {
	req := ServiceRequest{ID: "orientation", Orientation: &orientation.Request{}}
	for _, op := range []orientation.Operation{orientation.Portrait, orientation.Landscape, orientation.Reset} {
		req.Orientation.Operation = op
		if err := req.Validate(); err != nil || req.capability() != CapabilityScreenOrientation {
			t.Fatalf("%q: %v", op, err)
		}
	}
	if req.accept(ServiceResult{Status: EffectCompleted, Permission: "granted"}) == nil {
		t.Fatal("accepted permission data for orientation")
	}
	req.Commit = true
	if req.Validate() == nil {
		t.Fatal("accepted a committing service")
	}
	req.Commit, req.Orientation.Operation = false, "sensor"
	if req.Validate() == nil {
		t.Fatal("accepted an operation outside the orientation contract")
	}
}

func TestOrientationAdmissionAndSettlement(t *testing.T) {
	for _, tc := range []struct {
		name, renderer string
		support        Support
		operations     []string
		admitted       bool
	}{
		{"missing capability", "android", "", nil, false},
		{"missing operation", "android", SupportAvailable, []string{"portrait"}, false},
		{"fallback", "android", SupportFallback, []string{"reset"}, false},
		{"webview", "webview", SupportAvailable, []string{"reset"}, false},
		{"native Android", "android", SupportAvailable, []string{"portrait", "landscape", "reset"}, true},
		{"native UIKit", "uikit", SupportAvailable, []string{"portrait", "landscape", "reset"}, true},
		{"UIKit missing capability", "uikit", "", nil, false},
		{"UIKit missing operation", "uikit", SupportAvailable, []string{"portrait"}, false},
		{"UIKit fallback", "uikit", SupportFallback, []string{"reset"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Editor", Actions: []Action{{ID: "reset", Label: "Restore preference"}}, Form: &Form{Fields: []Field{{Key: "body", Kind: "text", Label: "Draft"}}}}, nil
				},
				Actions: map[string]Handle{"reset": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "orientation", Orientation: &orientation.Request{Operation: orientation.Reset}}}, nil
				}},
				Services: map[string]ServiceRespond{"orientation": func(_ context.Context, req Request, outcome ServiceResult) (Result, error) {
					calls++
					if req.Service.Orientation.Operation != orientation.Reset || req.Values["body"] != "Unsaved text" || outcome.Status != EffectCompleted {
						t.Fatalf("continuation: %+v, %+v", req, outcome)
					}
					return Result{Announcement: "App orientation request accepted."}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			send := func(cmd Command) Reply { return serviceCommand(t, t.Context(), rt, cmd) }
			hello := &Hello{Minimum: 1, Maximum: 1, Renderer: tc.renderer, Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable}}
			if tc.support != "" {
				hello.Capabilities[CapabilityScreenOrientation] = tc.support
				hello.Operations = map[Capability][]string{CapabilityScreenOrientation: tc.operations}
			}
			conn := send(Command{Kind: "hello", Hello: hello})
			if conn.Error != nil || conn.ServiceID != "" || conn.Contract.OperationSupport(CapabilityScreenOrientation, "sensor") != SupportUnavailable {
				t.Fatalf("hello issued work or exposed an unexpected operation: %+v", conn)
			}
			opened := send(Command{Kind: "open", Connection: conn.Connection, Route: "/"})
			if opened.Error != nil || opened.ServiceID != "" {
				t.Fatalf("open: %+v", opened)
			}
			action := Command{Kind: "action", Connection: conn.Connection, Instance: opened.Instance, Revision: 1, Action: "reset", RequestID: "reset", Values: map[string]string{"body": "Unsaved text"}}
			if r := send(action); r.Error != nil || r.ServiceID != "" || r.Response.Service != nil {
				t.Fatalf("action issued an unadmitted orientation request: %+v", r)
			}
			action.Kind = "complete"
			admitted := send(action)
			if !tc.admitted {
				assertRefusedCode(t, admitted, "unsupported", "orientation")
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service.Orientation.Operation != orientation.Reset {
				t.Fatalf("orientation admission: %+v", admitted)
			}
			res := action
			res.Kind, res.RequestID, res.ServiceID, res.ServiceResult = "service-result", "result", admitted.ServiceID, &ServiceResult{Status: EffectCompleted}
			if r := send(res); r.Error != nil || r.Editor.Values["body"] != "Unsaved text" || !r.Editor.Dirty {
				t.Fatalf("orientation result changed the draft: %+v", r)
			}
			res.Kind = "complete"
			if r := send(res); r.Error != nil || r.Response.Announcement != "App orientation request accepted." || calls != 1 {
				t.Fatalf("orientation settlement: %+v, calls=%d", r, calls)
			}
			if r := send(action); r.ServiceID != "" || r.Response.Service != nil {
				t.Fatalf("settled orientation request was issued again: %+v", r)
			}
			res.Kind, res.RequestID = "service-result", "late-result"
			if r := send(res); r.Error == nil || calls != 1 {
				t.Fatalf("stale result reached the continuation: %+v, calls=%d", r, calls)
			}
		})
	}
}

func TestOrientationRequiresAnExplicitNonCommittingAction(t *testing.T) {
	req := &ServiceRequest{ID: "orientation", Orientation: &orientation.Request{Operation: orientation.Portrait}}
	for _, tc := range []struct {
		name          string
		commit, clear bool
	}{{"commit", true, false}, {"clear draft", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			route := Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Orientation", Text: "Choose an orientation.", Actions: []Action{{ID: "request", Label: "Request portrait", Commit: tc.commit}}}, nil
				},
				Actions:  map[string]Handle{"request": func(context.Context, Request) (Result, error) { return Result{Service: req, ClearDraft: tc.clear}, nil }},
				Services: map[string]ServiceRespond{"orientation": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
			}
			app, err := New("/", route)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.Dispatch(t.Context(), "/", "request", nil); err == nil {
				t.Fatal("admitted an orientation request that could modify an editor")
			}
			if _, err := app.commandResult(t.Context(), route, Result{Service: req}, nil, false); err == nil {
				t.Fatal("admitted an orientation request from a continuation")
			}
		})
	}
}

func TestOrientationContinuationRejectsDraftChangesAndOtherTasks(t *testing.T) {
	req := &ServiceRequest{ID: "orientation", Orientation: &orientation.Request{Operation: orientation.Landscape}}
	export := files.Document{Name: "notes.txt", MediaType: "text/plain", Data: []byte("notes")}
	for _, tc := range []struct {
		name   string
		result Result
	}{
		{"clear draft", Result{ClearDraft: true}},
		{"navigate", Result{Navigation: &Navigation{Kind: "push", Route: "/other"}}},
		{"request another service", Result{Service: &ServiceRequest{ID: "network", Network: &network.Request{Operation: network.Status}}}},
		{"request files", Result{Files: &FileRequest{ID: "files", Export: &export}}},
		{"show a presentation", Result{Presentation: &Presentation{ID: "confirm", Kind: PresentationConfirmation, Title: "Continue?", Choices: []PresentationChoice{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}}}}},
		{"share text", Result{Share: "A new share"}},
		{"announce", Result{Announcement: "App orientation request accepted."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allowed, continuations := tc.result.Announcement != "", 0
			app, err := New("/",
				Route{
					Path: "/",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{Title: "Orientation", Actions: []Action{{ID: "landscape", Label: "Request landscape"}}, Form: &Form{Fields: []Field{{Key: "body", Kind: "text", Label: "Draft"}}}}, nil
					},
					Actions:       map[string]Handle{"landscape": func(context.Context, Request) (Result, error) { return Result{Service: req}, nil }},
					Files:         map[string]FileRespond{"files": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil }},
					Presentations: map[string]Respond{"confirm": func(context.Context, Request, PresentationResult) (Result, error) { return Result{}, nil }},
					Services: map[string]ServiceRespond{
						"orientation": func(context.Context, Request, ServiceResult) (Result, error) { continuations++; return tc.result, nil },
						"network":     func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil },
					},
				},
				Route{Path: "/other", Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Other", Text: "Other screen."}, nil
				}},
			)
			if err != nil {
				t.Fatal(err)
			}
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			send := func(cmd Command) Reply { return serviceCommand(t, t.Context(), rt, cmd) }
			hello := send(Command{Kind: "hello", Hello: &Hello{
				Minimum: 1, Maximum: 1, Renderer: "android",
				Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityScreenOrientation: SupportAvailable},
				Operations:   map[Capability][]string{CapabilityScreenOrientation: {string(orientation.Landscape)}},
			}})
			opened := send(Command{Kind: "open", Connection: hello.Connection, Route: "/"})
			if hello.Error != nil || opened.Error != nil {
				t.Fatalf("open: %+v %+v", hello.Error, opened.Error)
			}
			action := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "landscape", Action: "landscape", Revision: 1, Values: map[string]string{"body": "Unsaved text"}}
			if got := send(action); got.Error != nil {
				t.Fatal(got.Error)
			}
			action.Kind = "complete"
			admitted := send(action)
			if admitted.Error != nil || admitted.ServiceID == "" {
				t.Fatalf("orientation admission failed: %+v", admitted)
			}
			action.Kind, action.RequestID, action.ServiceID, action.ServiceResult = "service-result", "settle", admitted.ServiceID, &ServiceResult{Status: EffectCompleted}
			if got := send(action); continuations != 1 || (got.Error == nil) != allowed {
				t.Fatalf("orientation continuation result: %+v, calls=%d", got, continuations)
			}
			if !allowed {
				return
			}
			action.Kind = "complete"
			if settled := send(action); settled.Error != nil || settled.Response.Announcement != tc.result.Announcement || settled.Editor.Values["body"] != "Unsaved text" || !settled.Editor.Dirty {
				t.Fatalf("orientation announcement changed the draft: %+v", settled)
			}
		})
	}
}
