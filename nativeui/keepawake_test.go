package nativeui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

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
