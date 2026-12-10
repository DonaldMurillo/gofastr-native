package nativeui

import (
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/brightness"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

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
		{"other renderer", "uikit", brightness.Request{Operation: brightness.Reset}, SupportAvailable, []string{"reset"}, ""},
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
