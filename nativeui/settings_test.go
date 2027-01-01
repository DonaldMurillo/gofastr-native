package nativeui

import (
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/links"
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

func TestAppSettingsRequiresAdvertisedOperation(t *testing.T) {
	for _, tc := range []struct {
		name, renderer string
		support        Support
		operations     []string
	}{
		{name: "legacy Android", renderer: "android"},
		{name: "missing operation", renderer: "android", support: SupportAvailable},
		{name: "unavailable", renderer: "android", support: SupportUnavailable},
		{name: "fallback", renderer: "android", support: SupportFallback, operations: []string{settings.OpenApp}},
		{name: "unadvertised WebView", renderer: "webview", support: SupportAvailable},
		{name: "UIKit without operation", renderer: "uikit", support: SupportAvailable},
		{name: "other renderer", renderer: "appkit", support: SupportAvailable, operations: []string{settings.OpenApp}},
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

func TestAppSettingsRefusesFileDrop(t *testing.T) {
	hello := serviceHello("uikit")
	hello.Capabilities[CapabilityAppSettings] = SupportAvailable
	hello.Operations = map[Capability][]string{CapabilityAppSettings: {settings.OpenApp}}
	request := &ServiceRequest{ID: "device", AppSettings: &settings.Request{Operation: settings.OpenApp}}
	rt, cmd := serviceFixtureWithHello(t, request, func(context.Context, Request, ServiceResult) (Result, error) {
		t.Fatal("file drop invoked the settings continuation")
		return Result{}, nil
	}, nil, hello)
	assertPresentServiceRefusesDrop(t, rt, cmd.Instance, "start", request)
}

func TestAppSettingsRefusesServiceContinuation(t *testing.T) {
	hello := serviceHello("android")
	hello.Capabilities[CapabilityAppSettings] = SupportAvailable
	hello.Operations = map[Capability][]string{
		CapabilityOpenURL:     {links.OpenOperation},
		CapabilityAppSettings: {settings.OpenApp},
	}
	definition := &ServiceRequest{ID: "device", OpenURL: &links.Open{URL: "https://example.com"}}
	runtime, command := serviceFixtureWithHello(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
		return Result{Service: &ServiceRequest{ID: "device", AppSettings: &settings.Request{Operation: settings.OpenApp}}}, nil
	}, nil, hello)
	command.Kind, command.RequestID, command.Action = "action", "start", "start"
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	command.Kind = "complete"
	openReply := serviceCommand(t, context.Background(), runtime, command)
	if openReply.Error != nil || openReply.ServiceID == "" {
		t.Fatalf("openURL action failed: %+v", openReply)
	}
	settle := command
	settle.Kind, settle.RequestID, settle.Action = "service-result", "settle-open", ""
	settle.ServiceID, settle.ServiceResult = openReply.ServiceID, &ServiceResult{Status: EffectCompleted}
	if reply := serviceCommand(t, context.Background(), runtime, settle); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	settle.Kind = "complete"
	reply := serviceCommand(t, context.Background(), runtime, settle)
	if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" || (reply.Response != nil && reply.Response.Service != nil) {
		t.Fatalf("service continuation was allowed to open app settings: %+v", reply)
	}
}
