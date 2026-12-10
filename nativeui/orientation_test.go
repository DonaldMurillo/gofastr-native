package nativeui

import (
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/orientation"
)

func TestOrientationRequestValidation(t *testing.T) {
	request := ServiceRequest{ID: "orientation", Orientation: &orientation.Request{}}
	for _, operation := range []orientation.Operation{orientation.Portrait, orientation.Landscape, orientation.Reset} {
		request.Orientation.Operation = operation
		if err := request.Validate(); err != nil || request.capability() != CapabilityScreenOrientation {
			t.Fatalf("%q: %v", operation, err)
		}
	}
	if err := request.accept(ServiceResult{Status: EffectCompleted, Permission: "granted"}); err == nil {
		t.Fatal("accepted permission data for orientation")
	}
	request.Commit = true
	if err := request.Validate(); err == nil {
		t.Fatal("accepted a committing service")
	}
	request.Commit = false
	request.Orientation.Operation = "sensor"
	if err := request.Validate(); err == nil {
		t.Fatal("accepted an operation outside the orientation contract")
	}
}

func TestOrientationAdmissionAndSettlement(t *testing.T) {
	for _, test := range []struct {
		name, renderer string
		support        Support
		operations     []string
		admitted       bool
	}{
		{name: "missing capability", renderer: "android"},
		{name: "missing operation", renderer: "android", support: SupportAvailable, operations: []string{"portrait"}},
		{name: "fallback", renderer: "android", support: SupportFallback, operations: []string{"reset"}},
		{name: "webview", renderer: "webview", support: SupportAvailable, operations: []string{"reset"}},
		{name: "native Android", renderer: "android", support: SupportAvailable, operations: []string{"portrait", "landscape", "reset"}, admitted: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Editor", Actions: []Action{{ID: "reset", Label: "Restore preference"}},
						Form: &Form{Fields: []Field{{Key: "body", Kind: "text", Label: "Draft"}}}}, nil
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
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			send := func(command Command) Reply { return serviceCommand(t, t.Context(), runtime, command) }
			hello := &Hello{Minimum: 1, Maximum: 1, Renderer: test.renderer,
				Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable}}
			if test.support != "" {
				hello.Capabilities[CapabilityScreenOrientation] = test.support
				hello.Operations = map[Capability][]string{CapabilityScreenOrientation: test.operations}
			}
			connected := send(Command{Kind: "hello", Hello: hello})
			if connected.Error != nil || connected.ServiceID != "" || connected.Contract.OperationSupport(CapabilityScreenOrientation, "sensor") != SupportUnavailable {
				t.Fatalf("hello issued work or exposed an unexpected operation: %+v", connected)
			}
			opened := send(Command{Kind: "open", Connection: connected.Connection, Route: "/"})
			if opened.Error != nil || opened.ServiceID != "" {
				t.Fatalf("open: %+v", opened)
			}
			action := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, Revision: 1,
				Action: "reset", RequestID: "reset", Values: map[string]string{"body": "Unsaved text"}}
			if reply := send(action); reply.Error != nil || reply.ServiceID != "" || reply.Response.Service != nil {
				t.Fatalf("action issued an unadmitted orientation request: %+v", reply)
			}
			action.Kind = "complete"
			admitted := send(action)
			if !test.admitted {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.ServiceID != "" {
					t.Fatalf("unsupported orientation request: %+v", admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service.Orientation.Operation != orientation.Reset {
				t.Fatalf("orientation admission: %+v", admitted)
			}
			result := action
			result.Kind, result.RequestID, result.ServiceID = "service-result", "result", admitted.ServiceID
			result.ServiceResult = &ServiceResult{Status: EffectCompleted}
			if reply := send(result); reply.Error != nil || reply.Editor.Values["body"] != "Unsaved text" || !reply.Editor.Dirty {
				t.Fatalf("orientation result changed the draft: %+v", reply)
			}
			result.Kind = "complete"
			if reply := send(result); reply.Error != nil || reply.Response.Announcement != "App orientation request accepted." || calls != 1 {
				t.Fatalf("orientation settlement: %+v, calls=%d", reply, calls)
			}
			if reply := send(action); reply.ServiceID != "" || reply.Response.Service != nil {
				t.Fatalf("settled orientation request was issued again: %+v", reply)
			}
			result.Kind, result.RequestID = "service-result", "late-result"
			if reply := send(result); reply.Error == nil || calls != 1 {
				t.Fatalf("stale result reached the continuation: %+v, calls=%d", reply, calls)
			}
		})
	}
}

func TestOrientationRequiresAnExplicitNonCommittingAction(t *testing.T) {
	request := &ServiceRequest{ID: "orientation", Orientation: &orientation.Request{Operation: orientation.Portrait}}
	for _, test := range []struct {
		name   string
		commit bool
		clear  bool
	}{
		{name: "commit", commit: true},
		{name: "clear draft", clear: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			route := Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Orientation", Text: "Choose an orientation.",
						Actions: []Action{{ID: "request", Label: "Request portrait", Commit: test.commit}}}, nil
				},
				Actions: map[string]Handle{"request": func(context.Context, Request) (Result, error) {
					return Result{Service: request, ClearDraft: test.clear}, nil
				}},
				Services: map[string]ServiceRespond{"orientation": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{}, nil
				}},
			}
			app, err := New("/", route)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.Dispatch(t.Context(), "/", "request", nil); err == nil {
				t.Fatal("admitted an orientation request that could modify an editor")
			}
			if _, err := app.result(t.Context(), route, Result{Service: request}, nil, false); err == nil {
				t.Fatal("admitted an orientation request from a continuation")
			}
		})
	}
}

func TestOrientationContinuationRejectsDraftChangesAndOtherTasks(t *testing.T) {
	request := &ServiceRequest{ID: "orientation", Orientation: &orientation.Request{Operation: orientation.Landscape}}
	export := files.Document{Name: "notes.txt", MediaType: "text/plain", Data: []byte("notes")}
	for _, test := range []struct {
		name   string
		result Result
	}{
		{"clear draft", Result{ClearDraft: true}},
		{"navigate", Result{Navigation: &Navigation{Kind: "push", Route: "/other"}}},
		{"request another service", Result{Service: &ServiceRequest{ID: "network", Network: &network.Request{Operation: network.Status}}}},
		{"request files", Result{Files: &FileRequest{ID: "files", Export: &export}}},
		{"show a presentation", Result{Presentation: &Presentation{ID: "confirm", Kind: PresentationConfirmation,
			Title: "Continue?", Choices: []PresentationChoice{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}}}}},
		{"share text", Result{Share: "A new share"}},
		{"announce", Result{Announcement: "App orientation request accepted."}},
	} {
		t.Run(test.name, func(t *testing.T) {
			allowed := test.result.Announcement != ""
			continuations := 0
			app, err := New("/", Route{Path: "/", Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Orientation", Actions: []Action{{ID: "landscape", Label: "Request landscape"}},
					Form: &Form{Fields: []Field{{Key: "body", Kind: "text", Label: "Draft"}}}}, nil
			}, Actions: map[string]Handle{"landscape": func(context.Context, Request) (Result, error) {
				return Result{Service: request}, nil
			}},
				Files: map[string]FileRespond{"files": func(context.Context, Request, FileResult) (Result, error) {
					return Result{}, nil
				}},
				Presentations: map[string]Respond{"confirm": func(context.Context, Request, PresentationResult) (Result, error) {
					return Result{}, nil
				}},
				Services: map[string]ServiceRespond{
					"orientation": func(context.Context, Request, ServiceResult) (Result, error) {
						continuations++
						return test.result, nil
					},
					"network": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil },
				}}, Route{Path: "/other", Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Other", Text: "Other screen."}, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			send := func(cmd Command) Reply { return serviceCommand(t, t.Context(), runtime, cmd) }
			hello := send(Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "android",
				Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
					CapabilityScreenOrientation: SupportAvailable},
				Operations: map[Capability][]string{CapabilityScreenOrientation: {string(orientation.Landscape)}}}})
			opened := send(Command{Kind: "open", Connection: hello.Connection, Route: "/"})
			if hello.Error != nil || opened.Error != nil {
				t.Fatalf("hello: %+v, open: %+v", hello.Error, opened.Error)
			}
			action := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "landscape",
				Action: "landscape", Revision: 1, Values: map[string]string{"body": "Unsaved text"}}
			if got := send(action); got.Error != nil {
				t.Fatal(got.Error)
			}
			action.Kind = "complete"
			admitted := send(action)
			if admitted.Error != nil || admitted.ServiceID == "" {
				t.Fatalf("orientation admission failed: %+v", admitted)
			}
			action.Kind, action.RequestID, action.ServiceID = "service-result", "settle", admitted.ServiceID
			action.ServiceResult = &ServiceResult{Status: EffectCompleted}
			got := send(action)
			if continuations != 1 || (got.Error == nil) != allowed {
				t.Fatalf("orientation continuation result: %+v, calls=%d", got, continuations)
			}
			if !allowed {
				return
			}
			action.Kind = "complete"
			if settled := send(action); settled.Error != nil || settled.Response.Announcement != test.result.Announcement ||
				settled.Editor.Values["body"] != "Unsaved text" || !settled.Editor.Dirty {
				t.Fatalf("orientation announcement changed the draft: %+v", settled)
			}
		})
	}
}
