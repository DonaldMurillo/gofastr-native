package nativeui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/brightness"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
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
		{"native UIKit", "uikit", SupportAvailable, statusbar.LightIcons, true},
		{"older UIKit", "uikit", SupportAvailable, "", false},
		{"UIKit unlisted operation", "uikit", SupportAvailable, statusbar.Reset, false},
		{"UIKit fallback operation", "uikit", SupportFallback, statusbar.LightIcons, false},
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
			if _, err := app.commandResult(t.Context(), route, Result{Service: request}, nil, false); err == nil ||
				err.Error() != "nativeui: status-bar appearance requires an explicit action that preserves the editor" {
				t.Fatalf("a continuation's status-bar request was not refused: %v", err)
			}
		})
	}
}

func TestWindowBrightnessAdmission(t *testing.T) {
	for _, test := range []struct {
		name, renderer string
		request        brightness.Request
		support        Support
		operations     []string
		status         EffectStatus
	}{
		{"set", "android", brightness.Request{Operation: brightness.Set, Percent: new(0)}, SupportAvailable, []string{"set", "reset"}, EffectCompleted},
		{"reset", "android", brightness.Request{Operation: brightness.Reset}, SupportAvailable, []string{"set", "reset"}, EffectCancelled},
		{"uikit set", "uikit", brightness.Request{Operation: brightness.Set, Percent: new(40)}, SupportAvailable, []string{"set", "reset"}, EffectCompleted},
		{"uikit reset", "uikit", brightness.Request{Operation: brightness.Reset}, SupportAvailable, []string{"set", "reset"}, EffectCancelled},
		{"uikit fallback", "uikit", brightness.Request{Operation: brightness.Reset}, SupportFallback, []string{"reset"}, ""},
		{"uikit missing operation", "uikit", brightness.Request{Operation: brightness.Reset}, SupportAvailable, nil, ""},
		{"other renderer", "webview", brightness.Request{Operation: brightness.Reset}, SupportAvailable, []string{"reset"}, ""},
		{"fallback", "android", brightness.Request{Operation: brightness.Reset}, SupportFallback, []string{"reset"}, ""},
		{"unknown operation support", "android", brightness.Request{Operation: brightness.Reset}, SupportAvailable, nil, ""},
		{"set only", "android", brightness.Request{Operation: brightness.Reset}, SupportAvailable, []string{"set"}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			definition := &ServiceRequest{ID: "device", Brightness: &test.request}
			calls := 0
			runtime, command := serviceFixtureWithConnection(t, definition, func(_ context.Context, request Request, result ServiceResult) (Result, error) {
				calls++
				if request.Values["body"] != "edited while pending" || request.ServiceValues["body"] != "draft" || result.Status != test.status || request.Service.Brightness.Operation != test.request.Operation {
					t.Errorf("brightness continuation lost the operation, draft or result: %+v, %+v", request, result)
				}
				return Result{}, nil
			}, nil, func(runtime *Runtime) string {
				hello := Hello{Minimum: 1, Maximum: 1, Renderer: test.renderer, Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityWindowBrightness: test.support,
				}}
				if len(test.operations) != 0 {
					hello.Operations = map[Capability][]string{CapabilityWindowBrightness: test.operations}
				}
				reply := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &hello})
				if reply.Error != nil || reply.ServiceID != "" || reply.Response != nil {
					t.Fatalf("invalid capability discovery: %+v", reply)
				}
				return reply.Connection
			})
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil || reply.ServiceID != "" {
				t.Fatalf("issued a brightness task ID before Go admission: %+v", reply)
			}
			command.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, command)
			if test.status == "" {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.ServiceID != "" || admitted.Response.Service != nil {
					t.Fatalf("unsupported host admitted brightness: %+v", admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service.Brightness.Operation != test.request.Operation {
				t.Fatalf("missing brightness admission: %+v", admitted)
			}
			command.Kind, command.RequestID, command.ServiceID, command.Revision = "service-result", "observed", admitted.ServiceID, 2
			command.Values = map[string]string{"body": "edited while pending"}
			command.ServiceResult = &ServiceResult{Status: test.status}
			for range 2 {
				if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil {
					t.Fatal(reply.Error)
				}
			}
			command.Kind = "complete"
			if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil || calls != 1 || !reply.Editor.Dirty || reply.Editor.Values["body"] != "edited while pending" {
				t.Fatalf("brightness settlement lost edits or ran twice: %+v, calls=%d", reply, calls)
			}
			command.Kind, command.RequestID = "service-result", "late"
			if reply := serviceCommand(t, ctx, runtime, command); reply.Error == nil || calls != 1 {
				t.Fatal("settled brightness accepted a late receipt")
			}
		})
	}
}

func TestWindowBrightnessServiceValidation(t *testing.T) {
	request := ServiceRequest{ID: "brightness", Brightness: &brightness.Request{Operation: brightness.Reset}}
	if err := request.Validate(); err != nil || request.capability() != CapabilityWindowBrightness {
		t.Fatalf("invalid brightness service: %v", err)
	}
	if err := request.accept(ServiceResult{Status: EffectCompleted, Permission: "authorized"}); err == nil {
		t.Fatal("brightness accepted a permission result")
	}
	request.Commit = true
	if request.Validate() == nil {
		t.Fatal("brightness accepted a commit request")
	}
	request.Commit = false
	request.Clipboard = &sharing.Clipboard{Text: "draft"}
	if request.Validate() == nil {
		t.Fatal("brightness accepted a competing request")
	}
}

func TestKeepAwakeRequest(t *testing.T) {
	request := ServiceRequest{ID: "display", KeepAwake: &keepawake.Request{}}
	if err := request.Validate(); err != nil || request.capability() != CapabilityKeepAwake {
		t.Fatalf("keep-awake release: %v", err)
	}
	wire, err := json.Marshal(request)
	if err != nil || !strings.Contains(string(wire), `"keepAwake":{"enabled":false}`) {
		t.Fatalf("release must send an explicit false: %s (%v)", wire, err)
	}
	request.Clipboard = &sharing.Clipboard{Text: "Copy"}
	if request.Validate() == nil {
		t.Fatal("keep-awake competed with another operation")
	}
}

func TestKeepAwakeAdmission(t *testing.T) {
	for _, tc := range []struct {
		name, renderer string
		support        Support
		operation      string
		admit          bool
	}{
		{"native Android", "android", SupportAvailable, keepawake.Set, true},
		{"native UIKit", "uikit", SupportAvailable, keepawake.Set, true},
		{"older UIKit", "uikit", "", "", false},
		{"UIKit missing operation", "uikit", SupportAvailable, "", false},
		{"UIKit wrong operation", "uikit", SupportAvailable, "other", false},
		{"UIKit fallback", "uikit", SupportFallback, keepawake.Set, false},
		{"Win32", "win32", SupportAvailable, keepawake.Set, true},
		{"GPU", "gpu", SupportAvailable, keepawake.Set, true},
		{"Win32 missing operation", "win32", SupportAvailable, "", false},
		{"GPU missing capability", "gpu", "", "", false},
		{"GTK", "gtk", SupportAvailable, keepawake.Set, false},
		{"AppKit", "appkit", SupportAvailable, keepawake.Set, false},
		{"older Android", "android", "", "", false},
		{"missing operation", "android", SupportAvailable, "", false},
		{"wrong operation", "android", SupportAvailable, "other", false},
		{"fallback", "android", SupportFallback, keepawake.Set, false},
		{"WebView", "webview", SupportAvailable, keepawake.Set, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			calls := 0
			app, err := New("/display", Route{
				Path: "/display",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Display", Text: "Screen timeout", Actions: []Action{{ID: "awake", Label: "Keep screen awake"}}}, nil
				},
				Actions: map[string]Handle{"awake": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "display", KeepAwake: &keepawake.Request{Enabled: true}}}, nil
				}},
				Services: map[string]ServiceRespond{"display": func(_ context.Context, request Request, outcome ServiceResult) (Result, error) {
					calls++
					if request.Service == nil || request.Service.KeepAwake == nil || !request.Service.KeepAwake.Enabled || outcome.Status != EffectCancelled {
						t.Fatalf("lost request or cancellation: %+v, %+v", request.Service, outcome)
					}
					return Result{}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			send := func(command Command) Reply { return serviceCommand(t, ctx, runtime, command) }
			hello := &Hello{Minimum: 1, Maximum: 1, Renderer: tc.renderer, Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
			}}
			if tc.support != "" {
				hello.Capabilities[CapabilityKeepAwake] = tc.support
			}
			if tc.operation != "" {
				hello.Operations = map[Capability][]string{CapabilityKeepAwake: {tc.operation}}
			}
			connected := send(Command{Kind: "hello", Hello: hello})
			if connected.Error != nil || connected.ServiceID != "" {
				t.Fatalf("discovery: %+v", connected)
			}
			opened := send(Command{Kind: "open", Connection: connected.Connection, Route: "/display"})
			if opened.Error != nil || opened.ServiceID != "" {
				t.Fatalf("opening the screen started keep-awake: %+v", opened)
			}
			command := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, Revision: 1, Action: "awake", RequestID: "request"}
			if action := send(command); action.Error != nil || action.ServiceID != "" || calls != 0 {
				t.Fatalf("action before admission: %+v", action)
			}
			command.Kind = "complete"
			admitted := send(command)
			if !tc.admit {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.ServiceID != "" || admitted.Response == nil || admitted.Response.Service != nil {
					t.Fatalf("unsupported service escaped admission: %+v", admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil || admitted.Response.Service.KeepAwake == nil {
				t.Fatalf("keep-awake was not admitted: %+v", admitted)
			}
			settle := command
			settle.Kind, settle.RequestID, settle.ServiceID = "service-result", "outcome", admitted.ServiceID
			settle.ServiceResult = &ServiceResult{Status: EffectCancelled}
			stale := settle
			stale.Revision = 0
			if reply := send(stale); reply.Error == nil || reply.Error.Code != "stale" || calls != 0 {
				t.Fatalf("stale result reached continuation: %+v", reply)
			}
			if reply := send(settle); reply.Error != nil || calls != 1 {
				t.Fatalf("cancellation failed to settle: %+v", reply)
			}
			settle.Kind = "complete"
			if reply := send(settle); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			if reply := send(command); reply.ServiceID != "" || reply.Response == nil || reply.Response.Service != nil || calls != 1 {
				t.Fatalf("settled request was replayed: %+v", reply)
			}
		})
	}
}
