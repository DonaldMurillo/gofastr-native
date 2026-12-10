package nativeui

import (
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/device/settings"
)

func TestAppSettingsValidatesHandoffOnly(t *testing.T) {
	request := ServiceRequest{ID: "device", AppSettings: &settings.Request{Operation: settings.OpenApp}}
	if err := request.Validate(); err != nil || request.capability() != CapabilityAppSettings {
		t.Fatalf("invalid settings request or capability: %v", err)
	}
	invalid := request
	invalid.AppSettings = &settings.Request{Operation: "status"}
	if invalid.Validate() == nil {
		t.Fatal("accepted unsupported settings operation")
	}
	status := ServiceRequest{ID: "device", Notification: &notifications.Request{Operation: notifications.Status, Identifier: "notes:1"}}
	invalid = request
	invalid.Notification = status.Notification
	if invalid.Validate() == nil {
		t.Fatal("combined settings launch and permission status")
	}
	handoff := &settings.Result{HandedOff: true}
	for _, outcome := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, AppSettings: &settings.Result{}},
		{Status: EffectFailed, AppSettings: handoff},
		{Status: EffectCompleted, AppSettings: handoff, Permission: "authorized"},
	} {
		if err := request.accept(outcome); err == nil {
			t.Errorf("accepted invalid outcome %+v", outcome)
		}
	}
	if err := status.accept(ServiceResult{Status: EffectCompleted, AppSettings: handoff}); err == nil {
		t.Fatal("notification status accepted an app settings handoff")
	}
}

func TestAppSettingsRequiresAdvertisedAndroidOperation(t *testing.T) {
	for _, tc := range []struct {
		name, renderer string
		support        Support
		operations     []string
	}{
		{name: "legacy Android", renderer: "android"},
		{name: "missing operation", renderer: "android", support: SupportAvailable},
		{name: "unavailable", renderer: "android", support: SupportUnavailable},
		{name: "fallback", renderer: "android", support: SupportFallback, operations: []string{settings.OpenApp}},
		{name: "other renderer", renderer: "webview", support: SupportAvailable, operations: []string{settings.OpenApp}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hello := serviceHello(tc.renderer)
			if tc.support != "" {
				hello.Capabilities[CapabilityAppSettings] = tc.support
			}
			if tc.operations != nil {
				hello.Operations = map[Capability][]string{CapabilityAppSettings: tc.operations}
			}
			definition := &ServiceRequest{ID: "device", AppSettings: &settings.Request{Operation: settings.OpenApp}}
			runtime, command := serviceFixtureWithHello(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Error("unsupported renderer invoked the settings continuation")
				return Result{}, nil
			}, nil, hello)
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			reply := serviceCommand(t, context.Background(), runtime, command)
			if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" || (reply.Response != nil && reply.Response.Service != nil) {
				t.Fatalf("settings task was not refused: %+v", reply)
			}
		})
	}
}
