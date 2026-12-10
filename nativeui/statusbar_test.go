package nativeui

import (
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/statusbar"
)

func TestStatusBarServiceValidation(t *testing.T) {
	for _, operation := range []statusbar.Operation{statusbar.LightIcons, statusbar.DarkIcons, statusbar.Reset, "", "hide"} {
		request := ServiceRequest{ID: "appearance", StatusBar: &statusbar.Request{Operation: operation}}
		valid := operation != "" && operation != "hide"
		if (request.Validate() == nil) != valid || request.capability() != CapabilityStatusBar {
			t.Fatalf("unexpected validation for %q", operation)
		}
	}
	request := ServiceRequest{ID: "appearance", StatusBar: &statusbar.Request{Operation: statusbar.Reset}, Commit: true}
	if request.Validate() == nil {
		t.Fatal("status-bar service can commit a draft")
	}
	request.Commit, request.Clipboard = false, &sharing.Clipboard{Text: "Copy"}
	if request.Validate() == nil {
		t.Fatal("competing device service was accepted")
	}
}

func TestStatusBarServiceAdmissionAndDraft(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		name, renderer string
		support        Support
		operation      statusbar.Operation
		want           bool
	}{
		{"native Android", "android", SupportAvailable, statusbar.LightIcons, true},
		{"older Android", "android", SupportAvailable, "", false},
		{"unlisted operation", "android", SupportAvailable, statusbar.Reset, false},
		{"fallback operation", "android", SupportFallback, statusbar.LightIcons, false},
		{"WebView", "webview", SupportAvailable, statusbar.LightIcons, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var actions, continuations int
			app, err := New("/editor", Route{Path: "/editor", Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Editor", Actions: []Action{{ID: "icons", Label: "Use light icons"}},
					Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "saved"}}}}, nil
			}, Actions: map[string]Handle{"icons": func(context.Context, Request) (Result, error) {
				actions++
				return Result{Service: &ServiceRequest{ID: "appearance", StatusBar: &statusbar.Request{Operation: statusbar.LightIcons}}}, nil
			}}, Services: map[string]ServiceRespond{"appearance": func(_ context.Context, request Request, outcome ServiceResult) (Result, error) {
				continuations++
				if request.Values["body"] != "newer draft" || request.Service.StatusBar.Operation != statusbar.LightIcons || outcome.Status != EffectCompleted {
					t.Errorf("continuation received %v, %v", request.Values, outcome)
				}
				return Result{Announcement: "Set light icons."}, nil
			}}})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			hello := &Hello{Minimum: 1, Maximum: 1, Renderer: test.renderer, Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityStatusBar: test.support,
			}}
			if test.operation != "" {
				hello.Operations = map[Capability][]string{CapabilityStatusBar: {string(test.operation)}}
			}
			connection := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
			if connection.Error != nil {
				t.Fatal(connection.Error)
			}
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connection.Connection, Route: "/editor"})
			if opened.Error != nil || actions != 0 || continuations != 0 {
				t.Fatalf("opening a screen ran an action or failed: %+v", opened)
			}
			command := Command{Kind: "action", Action: "icons", RequestID: "icons", Connection: connection.Connection, Instance: opened.Instance, Revision: 1, Values: map[string]string{"body": "draft"}}
			if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil || reply.ServiceID != "" {
				t.Fatalf("action response: %+v", reply)
			}
			command.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, command)
			if !test.want {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.ServiceID != "" || admitted.Response.Service != nil || continuations != 0 {
					t.Fatalf("unsupported operation was admitted: %+v", admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service == nil || admitted.Response.Service.StatusBar.Operation != statusbar.LightIcons {
				t.Fatalf("operation was refused: %+v", admitted)
			}
			if recovered := serviceCommand(t, ctx, runtime, command); recovered.ServiceID != admitted.ServiceID || actions != 1 {
				t.Fatal("completion recovery reissued the action or the task")
			}
			command.Kind, command.RequestID, command.ServiceID, command.Revision = "service-result", "observed", admitted.ServiceID, 2
			command.Values["body"] = "newer draft"
			command.ServiceResult = &ServiceResult{Status: EffectCompleted}
			for range 2 {
				if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil || reply.Response.Announcement != "Set light icons." {
					t.Fatalf("status-bar result: %+v", reply)
				}
			}
			command.Kind = "complete"
			if settled := serviceCommand(t, ctx, runtime, command); settled.Error != nil || continuations != 1 || !settled.Editor.Dirty || settled.Editor.Values["body"] != "newer draft" {
				t.Fatalf("settlement lost the draft or replayed the continuation: %+v", settled)
			}
			command.RequestID = "icons"
			if recovered := serviceCommand(t, ctx, runtime, command); recovered.ServiceID != "" || recovered.Response.Service != nil {
				t.Fatalf("settled operation was reissued: %+v", recovered)
			}
		})
	}
}

func TestStatusBarRequiresAnExplicitNonCommittingAction(t *testing.T) {
	request := &ServiceRequest{ID: "appearance", StatusBar: &statusbar.Request{Operation: statusbar.DarkIcons}}
	for _, test := range []struct {
		name          string
		commit, clear bool
		want          string
	}{
		{name: "non-committing action"},
		{name: "commit", commit: true, want: "nativeui: status-bar appearance requires a non-committing action"},
		{name: "clear draft", clear: true, want: "nativeui: status-bar appearance requires an explicit action that preserves the editor"},
	} {
		t.Run(test.name, func(t *testing.T) {
			route := Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Status bar", Text: "Choose the icon color.",
						Actions: []Action{{ID: "icons", Label: "Use dark icons", Commit: test.commit}}}, nil
				},
				Actions: map[string]Handle{"icons": func(context.Context, Request) (Result, error) {
					return Result{Service: request, ClearDraft: test.clear}, nil
				}},
				Services: map[string]ServiceRespond{"appearance": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{}, nil
				}},
			}
			app, err := New("/", route)
			if err != nil {
				t.Fatal(err)
			}
			response, err := app.Dispatch(t.Context(), "/", "icons", nil)
			if test.want == "" {
				if err != nil || response.Service == nil || response.Service.StatusBar == nil {
					t.Fatalf("refused a non-committing status-bar action: %+v, %v", response, err)
				}
			} else if err == nil || err.Error() != test.want {
				t.Fatalf("Dispatch error = %v, want %q", err, test.want)
			}
			if _, err := app.result(t.Context(), route, Result{Service: request}, nil, false); err == nil ||
				err.Error() != "nativeui: status-bar appearance requires an explicit action that preserves the editor" {
				t.Fatalf("a continuation's status-bar request was not refused: %v", err)
			}
		})
	}
}
