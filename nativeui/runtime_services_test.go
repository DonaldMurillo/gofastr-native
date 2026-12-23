package nativeui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/authentication"
	"github.com/DonaldMurillo/gofastr-native/device/bluetoothle"
	"github.com/DonaldMurillo/gofastr-native/device/calendar"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/handoff"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/device/settings"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/internal/fixtures"
)

func serviceCommand(t *testing.T, ctx context.Context, runtime *Runtime, command Command) Reply {
	t.Helper()
	command.Version = ProtocolVersion
	encoded, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := runtime.CommandJSON(ctx, string(encoded))
	if err != nil {
		t.Fatal(err)
	}
	var reply Reply
	if err := json.Unmarshal([]byte(observed), &reply); err != nil {
		t.Fatal(err)
	}
	return reply
}

func TestCalendarEditOutcomes(t *testing.T) {
	begin := time.Date(2028, 1, 1, 9, 0, 0, 0, time.UTC)
	event := calendar.Event{Title: "Event", Start: begin, End: begin.Add(time.Hour)}
	request := ServiceRequest{ID: "calendar", Calendar: &calendar.Request{Operation: calendar.Edit, Event: &event}}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	if request.capability() != CapabilityCalendar {
		t.Fatal("wrong capability")
	}
	for _, result := range []ServiceResult{{Status: EffectCompleted}, {Status: EffectCompleted, Calendar: &calendar.Result{}}, {Status: EffectCompleted, Calendar: &calendar.Result{EditorOutcome: calendar.EditorSaved}}, {Status: EffectCancelled}, {Status: EffectUnsupported}, {Status: EffectFailed}} {
		if err := request.accept(result); err != nil {
			t.Fatal(result, err)
		}
	}
	for _, result := range []ServiceResult{
		{Status: EffectCompleted, Calendar: &calendar.Result{Identifier: "event"}},
		{Status: EffectCompleted, Calendar: &calendar.Result{Authorization: "full"}},
		{Status: EffectCompleted, Calendar: &calendar.Result{Events: []calendar.Event{}}},
		{Status: EffectCompleted, Identifier: "event"}, {Status: EffectCompleted, File: &files.Document{}},
		{Status: EffectCancelled, Calendar: &calendar.Result{EditorOutcome: calendar.EditorSaved}},
	} {
		if request.accept(result) == nil {
			t.Fatal("calendar editor content accepted", result)
		}
	}
	add := ServiceRequest{ID: "calendar", Calendar: &calendar.Request{Operation: calendar.Add, Event: &event}}
	if add.accept(ServiceResult{Status: EffectCompleted}) == nil {
		t.Fatal("add accepted a completion without an identifier")
	}
	request.Clipboard = &sharing.Clipboard{}
	if request.Validate() == nil {
		t.Fatal("competing operation accepted")
	}
}

func serviceConnection(t *testing.T, runtime *Runtime) string {
	t.Helper()
	return serviceConnectionForRenderer(t, runtime, "webview")
}

func serviceConnectionForRenderer(t *testing.T, runtime *Runtime, renderer string, clipboardOperations ...string) string {
	t.Helper()
	return connectServiceFixture(t, runtime, serviceHello(renderer, clipboardOperations...))
}

func serviceHello(renderer string, clipboardOperations ...string) *Hello {
	hello := &Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityNotifications: SupportUnavailable,
		CapabilityCalendar: SupportAvailable, CapabilitySharing: SupportFallback, CapabilityClipboard: SupportFallback, CapabilityAudio: SupportFallback, CapabilityLive: SupportAvailable,
		CapabilityOpenURL:  SupportAvailable,
		CapabilityContacts: SupportAvailable, CapabilityPresentation: SupportAvailable, CapabilityFiles: SupportFallback, CapabilityNetwork: SupportAvailable,
		CapabilityAR: SupportAvailable,
	}}
	if len(clipboardOperations) != 0 {
		hello.Operations = map[Capability][]string{CapabilityClipboard: clipboardOperations}
	}
	return hello
}

func connectServiceFixture(t *testing.T, runtime *Runtime, hello *Hello) string {
	t.Helper()
	reply := serviceCommand(t, context.Background(), runtime, Command{Kind: "hello", Hello: hello})
	if reply.Error != nil {
		t.Fatal(reply.Error)
	}
	return reply.Connection
}

func serviceFixture(t *testing.T, definition *ServiceRequest, handler ServiceRespond, disabled *atomic.Bool) (*Runtime, Command) {
	t.Helper()
	return serviceFixtureForRenderer(t, definition, handler, disabled, "webview")
}

func serviceFixtureForRenderer(t *testing.T, definition *ServiceRequest, handler ServiceRespond, disabled *atomic.Bool, renderer string, clipboardOperations ...string) (*Runtime, Command) {
	t.Helper()
	return serviceFixtureWithHello(t, definition, handler, disabled, serviceHello(renderer, clipboardOperations...))
}

func serviceFixtureWithHello(t *testing.T, definition *ServiceRequest, handler ServiceRespond, disabled *atomic.Bool, hello *Hello) (*Runtime, Command) {
	t.Helper()
	return serviceFixtureWithConnection(t, definition, handler, disabled, func(runtime *Runtime) string {
		return connectServiceFixture(t, runtime, hello)
	})
}

func serviceFixtureWithConnection(t *testing.T, definition *ServiceRequest, handler ServiceRespond, disabled *atomic.Bool, connect func(*Runtime) string) (*Runtime, Command) {
	t.Helper()
	app, err := New("/device", Route{Path: "/device", Screen: func(context.Context, Request) (Screen, error) {
		actions := []Action{{ID: "start", Label: "Start"}}
		if disabled != nil && disabled.Load() {
			actions = nil
		}
		return Screen{Title: "Device", Actions: actions, Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "saved"}}}}, nil
	}, Actions: map[string]Handle{"start": func(context.Context, Request) (Result, error) { return Result{Service: definition}, nil }}, Services: map[string]ServiceRespond{"device": handler}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	connection := connect(runtime)
	opened := serviceCommand(t, context.Background(), runtime, Command{Kind: "open", Connection: connection, Route: "/device"})
	if opened.Error != nil {
		t.Fatal(opened.Error)
	}
	return runtime, Command{Connection: connection, Instance: opened.Instance, Revision: 1, Values: map[string]string{"body": "draft"}}
}

func admitService(t *testing.T, runtime *Runtime, command Command) Reply {
	t.Helper()
	command.Kind, command.RequestID, command.Action = "action", "start", "start"
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	command.Kind = "complete"
	reply := serviceCommand(t, context.Background(), runtime, command)
	if reply.Error != nil || reply.ServiceID == "" || reply.Response.Service == nil {
		t.Fatalf("service not admitted: %+v", reply)
	}
	return reply
}

func TestServicesAllOutcomesUseOneShotPublicCommands(t *testing.T) {
	clipboardText := strings.Repeat("😃", sharing.MaxTextBytes/4)
	definitions := map[string]ServiceRequest{
		"bluetooth": {ID: "device", BluetoothLE: &bluetoothle.Request{Operation: bluetoothle.Scan, ServiceUUIDs: []string{"0000180d-0000-1000-8000-00805f9b34fb"}, DurationMillis: 500, MaxResults: 1}},
		"network":   {ID: "device", Network: &network.Request{Operation: network.Status}},
		"calendar":  {ID: "device", Calendar: &calendar.Request{Operation: calendar.Edit, Event: &calendar.Event{Title: "Event", Start: time.Unix(1000, 0), End: time.Unix(2000, 0)}}},
		"schedule":  {ID: "device", Notification: &notifications.Request{Operation: "schedule", Identifier: "notes:1", Title: "Remember", Route: "/device", Date: "2028-02-29", Time: "10:00"}},
		"cancel":    {ID: "device", Notification: &notifications.Request{Operation: "cancel", Identifier: "notes:1"}},
		"status":    {ID: "device", Notification: &notifications.Request{Operation: "status", Identifier: "notes:1"}},
		"share":     {ID: "device", Share: &sharing.Request{Text: "Private text"}},
		"clipboard": {ID: "device", Clipboard: &sharing.Clipboard{Text: "Copy"}},
		"read":      {ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}},
		"open-url":  {ID: "device", OpenURL: &links.Open{URL: "https://example.org/"}},
		"mail":      {ID: "device", Handoff: &handoff.Request{Operation: handoff.Mail, Recipient: "demo@example.invalid"}},
		"sms":       {ID: "device", Handoff: &handoff.Request{Operation: handoff.SMS, Number: "+12025550101"}},
		"dial":      {ID: "device", Handoff: &handoff.Request{Operation: handoff.Dial, Number: "+12025550101"}},
		"settings":  {ID: "device", AppSettings: &settings.Request{Operation: settings.OpenApp}},
		"oauth": {ID: "device", Authentication: &authentication.Request{
			Operation: authentication.OAuth, AuthorizationURL: "https://example.org/authorize", RedirectURI: "dev.example.login://signin/return", State: "fixture-state",
		}},
		"audio":     {ID: "device", Audio: &audio.Request{Title: "Record"}, Commit: true},
		"speak":     {ID: "device", Speech: &speech.Request{Operation: speech.Speak, Text: "Hello", Language: "en-US"}},
		"recognize": {ID: "device", Speech: &speech.Request{Operation: speech.Recognize}},
	}
	for name, definition := range definitions {
		renderer := "webview"
		var clipboardOperations []string
		if definition.Speech != nil || definition.Handoff != nil || definition.AppSettings != nil || definition.BluetoothLE != nil || definition.Authentication != nil {
			renderer = "android"
		}
		if name == "read" {
			renderer, clipboardOperations = "android", []string{sharing.ClipboardRead, sharing.ClipboardWrite}
		}
		hello := serviceHello(renderer, clipboardOperations...)
		if definition.AppSettings != nil {
			hello.Capabilities[CapabilityAppSettings] = SupportAvailable
			hello.Operations = map[Capability][]string{CapabilityAppSettings: {settings.OpenApp}}
		}
		if definition.BluetoothLE != nil {
			hello.Capabilities[CapabilityBluetoothLE] = SupportAvailable
			hello.Capabilities[CapabilityBluetoothLEGATT] = SupportAvailable
			hello.Operations = map[Capability][]string{CapabilityBluetoothLE: {
				bluetoothle.Scan, bluetoothle.Connect, bluetoothle.Disconnect,
				bluetoothle.Read, bluetoothle.Write, bluetoothle.ReadNotifications,
			}}
		}
		for _, status := range []EffectStatus{EffectCompleted, EffectCancelled, EffectDenied, EffectUnsupported, EffectFailed} {
			t.Run(name+"/"+string(status), func(t *testing.T) {
				var calls atomic.Int32
				runtime, command := serviceFixtureWithHello(t, &definition, func(_ context.Context, request Request, outcome ServiceResult) (Result, error) {
					calls.Add(1)
					if request.Values["body"] != "newer draft" || outcome.Status != status {
						t.Error("continuation lost current draft or observed outcome")
					}
					if name == "recognize" && status == EffectCompleted && outcome.Transcript != "Recognized speech" {
						t.Error("continuation lost the transcript")
					}
					if name == "read" && status == EffectCompleted && (outcome.Clipboard == nil || outcome.Clipboard.Text != clipboardText) {
						t.Error("continuation lost the clipboard text")
					}
					if name == "settings" && status == EffectCompleted && (outcome.AppSettings == nil || !outcome.AppSettings.HandedOff || outcome.Permission != "") {
						t.Error("continuation did not receive a handoff-only result")
					}
					if name == "status" && status == EffectCompleted && (outcome.Permission != "denied" || outcome.AppSettings != nil) {
						t.Error("notification status did not report permission independently")
					}
					if name == "bluetooth" && status == EffectCompleted && (outcome.BluetoothLE == nil || outcome.BluetoothLE.Devices == nil) {
						t.Error("continuation lost the completed scan")
					}
					if name == "oauth" && status == EffectCompleted && (outcome.Authentication == nil ||
						outcome.Authentication.AuthorizationCode != "fixture-code" || outcome.Authentication.State != "fixture-state") {
						t.Error("continuation lost the validated OAuth code or state")
					}
					return Result{Announcement: string(outcome.Status)}, nil
				}, nil, hello)
				shown := admitService(t, runtime, command)
				command.Kind, command.Action, command.RequestID = "complete", "start", "start"
				if replay := serviceCommand(t, context.Background(), runtime, command); replay.ServiceID != shown.ServiceID {
					t.Fatal("completion recovery issued a new OS task")
				}
				command.Kind, command.RequestID, command.ServiceID, command.Revision = "service-result", "observed", shown.ServiceID, 2
				command.Values = map[string]string{"body": "newer draft"}
				command.ServiceResult = &ServiceResult{Status: status}
				if definition.Network != nil && status == EffectCompleted {
					command.ServiceResult.Network = &network.Result{Transport: "none"}
				}
				if name == "audio" && status == EffectCompleted {
					file := serviceWAV()
					command.ServiceResult.File, command.ServiceResult.DurationMillis = &file, 1000
				}
				if name == "recognize" && status == EffectCompleted {
					command.ServiceResult.Transcript = "Recognized speech"
				}
				if name == "read" && status == EffectCompleted {
					command.ServiceResult.Clipboard = &sharing.ClipboardResult{Text: clipboardText}
				}
				if name == "bluetooth" && status == EffectCompleted {
					command.ServiceResult.BluetoothLE = &bluetoothle.Result{Devices: []bluetoothle.Device{}}
				}
				if name == "settings" && status == EffectCompleted {
					command.ServiceResult.AppSettings = &settings.Result{HandedOff: true}
				}
				if name == "status" && status == EffectCompleted {
					command.ServiceResult.Permission, command.ServiceResult.Identifier = "denied", definition.Notification.Identifier
				}
				if name == "oauth" && status == EffectCompleted {
					command.ServiceResult.Authentication = &authentication.Result{AuthorizationCode: "fixture-code", State: "late-state"}
					if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil || reply.Error.Code != "validation" || calls.Load() != 0 {
						t.Fatal("wrong OAuth state reached the continuation")
					}
					command.ServiceResult.Authentication.State = "fixture-state"
				}
				for attempt := 0; attempt < 2; attempt++ {
					if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil || reply.Response.Announcement != string(status) {
						t.Fatalf("service result: %+v", reply)
					}
				}
				command.Kind = "complete"
				settled := serviceCommand(t, context.Background(), runtime, command)
				if settled.Error != nil || calls.Load() != 1 || settled.Editor.Values["body"] != "newer draft" || !settled.Editor.Dirty {
					t.Fatalf("one-shot settlement or draft preservation failed: %+v, calls %d", settled, calls.Load())
				}
				command.RequestID = "start"
				if replay := serviceCommand(t, context.Background(), runtime, command); replay.ServiceID != "" || replay.Response.Service != nil {
					t.Fatal("settled service was replayed")
				}
				command.Kind, command.RequestID = "service-result", "forged-again"
				if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil {
					t.Fatal("old result ID was admitted again")
				}
			})
		}
	}
}

func TestRepeatingReminderRequiresAdvertisedSupportAndRegisteredRoute(t *testing.T) {
	for _, test := range []struct {
		name, renderer, route string
		support               Support
		repeat                notifications.Repeat
	}{
		{"one-shot on an older host", "uikit", "/device", "", ""},
		{"repeat on Android", "android", "/device", SupportAvailable, notifications.RepeatEvery7Days},
		{"repeat without support", "uikit", "/device", "", notifications.RepeatEvery24Hours},
		{"repeat with fallback only", "android", "/device", SupportFallback, notifications.RepeatEvery24Hours},
		{"repeat to unregistered route", "android", "/missing", SupportAvailable, notifications.RepeatEvery24Hours},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			definition := ServiceRequest{ID: "device", Notification: &notifications.Request{
				Operation: notifications.Schedule, Identifier: "notes:1", Title: "Reminder",
				Route: test.route, Date: "2028-02-29", Time: "09:00", Repeat: test.repeat,
			}}
			app, err := New("/device", Route{Path: "/device",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Device", Text: "Reminders", Actions: []Action{{ID: "start", Label: "Start"}}}, nil
				},
				Actions: map[string]Handle{"start": func(context.Context, Request) (Result, error) {
					return Result{Service: &definition}, nil
				}},
				Services: map[string]ServiceRespond{"device": func(context.Context, Request, ServiceResult) (Result, error) {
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
			capabilities := map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityNotifications: SupportAvailable,
			}
			if test.support != "" {
				capabilities[CapabilityRepeatingNotifications] = test.support
			}
			connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &Hello{
				Minimum: 1, Maximum: 1, Renderer: test.renderer, Capabilities: capabilities,
			}})
			if connected.Error != nil {
				t.Fatal(connected.Error)
			}
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/device"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			command := Command{Kind: "action", Action: "start", RequestID: "start", Connection: connected.Connection, Instance: opened.Instance, Revision: opened.Revision}
			acted := serviceCommand(t, ctx, runtime, command)
			if test.route == "/missing" {
				if acted.Error == nil || acted.Response != nil && acted.Response.Service != nil {
					t.Fatalf("unregistered route accepted: %+v", acted)
				}
				return
			}
			if acted.Error != nil {
				t.Fatal(acted.Error)
			}
			command.Kind = "complete"
			reply := serviceCommand(t, ctx, runtime, command)
			if test.repeat != "" && test.support != SupportAvailable {
				if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" ||
					reply.Response != nil && reply.Response.Service != nil {
					t.Fatalf("unsupported repeat was admitted: %+v", reply)
				}
				return
			}
			if reply.Error != nil || reply.ServiceID == "" || reply.Response == nil || reply.Response.Service == nil ||
				reply.Response.Service.Notification == nil || !reflect.DeepEqual(reply.Response.Service.Notification, definition.Notification) {
				t.Fatalf("schedule was not admitted: %+v", reply)
			}
		})
	}
}

func TestNotificationActionsRequireAdvertisedSupportAndRegisteredRoutes(t *testing.T) {
	validActions := []notifications.Action{
		{ID: "open", Label: "Open note", Route: "/device"},
		{ID: "snooze", Label: "Snooze", Route: "/snooze"},
	}
	replyActions := []notifications.Action{{ID: "reply", Label: "Reply", Route: "/device", Reply: &notifications.ReplyInput{Placeholder: "Message"}}}
	for _, test := range []struct {
		name           string
		renderer       string
		actions        []notifications.Action
		repeat         notifications.Repeat
		badge          *int
		operations     []string
		events         bool
		actionsSupport Support
		repeatSupport  Support
		wantActionErr  bool
		wantCode       string
	}{
		{name: "badge clear", renderer: "android", badge: new(int), operations: []string{notifications.BadgeCount}},
		{name: "badge without operation", renderer: "android", badge: new(int), wantCode: "unsupported"},
		{name: "badge clear on uikit", renderer: "uikit", badge: new(int), operations: []string{notifications.BadgeCount}},
		{name: "badge without operation on uikit", renderer: "uikit", badge: new(int), wantCode: "unsupported"},
		{name: "badge on webview", renderer: "webview", badge: new(int), operations: []string{notifications.BadgeCount}, wantCode: "unsupported"},
		{name: "inline reply", renderer: "android", actions: replyActions, actionsSupport: SupportAvailable, operations: []string{notifications.InlineReply}, events: true},
		{name: "reply without event owner", renderer: "android", actions: replyActions, actionsSupport: SupportAvailable, operations: []string{notifications.InlineReply}, wantCode: "unsupported"},
		{name: "reply without operation", renderer: "android", actions: replyActions, actionsSupport: SupportAvailable, events: true, wantCode: "unsupported"},
		{name: "inline reply on uikit", renderer: "uikit", actions: replyActions, actionsSupport: SupportAvailable, operations: []string{notifications.InlineReply}, events: true},
		{name: "reply without event owner on uikit", renderer: "uikit", actions: replyActions, actionsSupport: SupportAvailable, operations: []string{notifications.InlineReply}, wantCode: "unsupported"},
		{name: "reply without operation on uikit", renderer: "uikit", actions: replyActions, actionsSupport: SupportAvailable, events: true, wantCode: "unsupported"},
		{name: "plain reminder on webview", renderer: "webview"},
		{name: "plain reminder on uikit", renderer: "uikit"},
		{name: "actions on Android", renderer: "android", actions: validActions, actionsSupport: SupportAvailable},
		{name: "actions on uikit", renderer: "uikit", actions: validActions, actionsSupport: SupportAvailable},
		{name: "actions without support on uikit", renderer: "uikit", actions: validActions, wantCode: "unsupported"},
		{name: "actions without support on webview", renderer: "webview", actions: validActions, wantCode: "unsupported"},
		{name: "actions with fallback only", renderer: "android", actions: validActions, actionsSupport: SupportFallback, wantCode: "unsupported"},
		{name: "actions with unavailable support", renderer: "android", actions: validActions, actionsSupport: SupportUnavailable, wantCode: "unsupported"},
		{name: "unregistered action route", renderer: "android", actions: []notifications.Action{{ID: "open", Label: "Open", Route: "/missing"}}, actionsSupport: SupportAvailable, wantActionErr: true},
		{name: "repeating with actions when both available", renderer: "android", actions: validActions, repeat: notifications.RepeatEvery24Hours, actionsSupport: SupportAvailable, repeatSupport: SupportAvailable},
		{name: "repeating with actions missing actions support", renderer: "android", actions: validActions, repeat: notifications.RepeatEvery24Hours, repeatSupport: SupportAvailable, wantCode: "unsupported"},
		{name: "repeating with actions missing repeat support", renderer: "android", actions: validActions, repeat: notifications.RepeatEvery24Hours, actionsSupport: SupportAvailable, wantCode: "unsupported"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			definition := ServiceRequest{ID: "device", Notification: &notifications.Request{
				Operation: notifications.Schedule, Identifier: "notes:1", Title: "Reminder",
				Route: "/device", Date: "2028-02-29", Time: "09:00", Repeat: test.repeat, Actions: test.actions, BadgeCount: test.badge,
			}}
			if len(test.actions) > 0 && definition.capability() != CapabilityNotificationActions {
				t.Fatalf("capability() = %q, want %q", definition.capability(), CapabilityNotificationActions)
			}
			var settled ServiceResult
			var settledCalls int
			app, err := New("/device",
				Route{Path: "/device",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{Title: "Device", Text: "Reminders", Actions: []Action{{ID: "start", Label: "Start"}}}, nil
					},
					Actions: map[string]Handle{"start": func(context.Context, Request) (Result, error) {
						return Result{Service: &definition}, nil
					}},
					Services: map[string]ServiceRespond{"device": func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
						settled = outcome
						settledCalls++
						return Result{Announcement: outcome.Message}, nil
					}},
				},
				Route{Path: "/snooze",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{Title: "Snooze", Text: "Snoozed"}, nil
					},
				},
			)
			if err != nil {
				t.Fatal(err)
			}
			options := RuntimeOptions{}
			if test.events {
				options.Events = &AppEvents{}
				defer options.Events.Close()
			}
			runtime, err := NewRuntime(app, options)
			if err != nil {
				t.Fatal(err)
			}
			capabilities := map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityNotifications: SupportAvailable,
			}
			if test.actionsSupport != "" {
				capabilities[CapabilityNotificationActions] = test.actionsSupport
			}
			if test.repeatSupport != "" {
				capabilities[CapabilityRepeatingNotifications] = test.repeatSupport
			}
			var ops map[Capability][]string
			if test.operations != nil {
				ops = map[Capability][]string{CapabilityNotifications: test.operations}
			}
			if test.events {
				capabilities[CapabilityLifecycle] = SupportAvailable
			}
			connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &Hello{
				Minimum: 1, Maximum: 1, Renderer: test.renderer, Capabilities: capabilities, Operations: ops,
			}})
			if connected.Error != nil {
				t.Fatal(connected.Error)
			}
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/device"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			command := Command{Kind: "action", Action: "start", RequestID: "start", Connection: connected.Connection, Instance: opened.Instance, Revision: opened.Revision}
			acted := serviceCommand(t, ctx, runtime, command)
			if test.wantActionErr {
				if acted.Error == nil || acted.Response != nil && acted.Response.Service != nil {
					t.Fatalf("unregistered action route accepted: %+v", acted)
				}
				return
			}
			if acted.Error != nil {
				t.Fatal(acted.Error)
			}
			command.Kind = "complete"
			reply := serviceCommand(t, ctx, runtime, command)
			if test.wantCode != "" {
				if reply.Error == nil || reply.Error.Code != test.wantCode || reply.ServiceID != "" ||
					reply.Response != nil && reply.Response.Service != nil {
					t.Fatalf("expected %s refusal, got: %+v", test.wantCode, reply)
				}
				return
			}
			if reply.Error != nil || reply.ServiceID == "" || reply.Response == nil || reply.Response.Service == nil ||
				reply.Response.Service.Notification == nil || !reflect.DeepEqual(reply.Response.Service.Notification, definition.Notification) {
				t.Fatalf("schedule was not admitted: %+v", reply)
			}
			outcome := serviceCommand(t, ctx, runtime, Command{
				Kind: "service-result", RequestID: "settle", Connection: connected.Connection,
				Instance: opened.Instance, Revision: opened.Revision, ServiceID: reply.ServiceID,
				ServiceResult: &ServiceResult{Status: EffectCompleted, Identifier: "notes:1", Permission: "authorized", Message: "Reminder scheduled."},
			})
			if outcome.Error != nil || settledCalls != 1 || settled.Status != EffectCompleted || settled.Identifier != "notes:1" {
				t.Fatalf("service settlement failed: reply=%+v settled=%+v calls=%d", outcome, settled, settledCalls)
			}
			if outcome.Response == nil || outcome.Response.Announcement != "Reminder scheduled." {
				t.Fatalf("unexpected settlement announcement: %+v", outcome)
			}
		})
	}
}

func TestSpeechServiceRejectsUnexpectedContent(t *testing.T) {
	speak := ServiceRequest{ID: "speak", Speech: &speech.Request{Operation: speech.Speak, Text: "Hello"}}
	recognize := ServiceRequest{ID: "dictate", Speech: &speech.Request{Operation: speech.Recognize}}
	clipboard := ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Text: "Copy"}}
	multiple := speak
	multiple.Clipboard = clipboard.Clipboard
	if multiple.Validate() == nil {
		t.Fatal("speech cannot be combined with another operation")
	}
	for _, test := range []struct {
		request ServiceRequest
		outcome ServiceResult
	}{
		{recognize, ServiceResult{Status: EffectCompleted}},
		{recognize, ServiceResult{Status: EffectCompleted, Transcript: " \n "}},
		{recognize, ServiceResult{Status: EffectCompleted, Transcript: strings.Repeat("é", 2001)}},
		{recognize, ServiceResult{Status: EffectCompleted, Transcript: "Hello", File: &files.Document{}}},
		{recognize, ServiceResult{Status: EffectCancelled, Transcript: "Hello"}},
		{recognize, ServiceResult{Status: EffectFailed, Transcript: "Hello"}},
		{speak, ServiceResult{Status: EffectCompleted, Transcript: "Hello"}},
		{clipboard, ServiceResult{Status: EffectCompleted, Transcript: "Hello"}},
	} {
		if err := test.request.accept(test.outcome); err == nil {
			t.Errorf("accepted invalid speech result for %s/%s", test.request.ID, test.outcome.Status)
		}
	}
}

func TestSpeechServiceRefusesWebViewAndUnconfiguredUIKit(t *testing.T) {
	for _, renderer := range []string{"uikit", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			definition := &ServiceRequest{ID: "device", Speech: &speech.Request{Operation: speech.Recognize}}
			runtime, command := serviceFixtureForRenderer(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Error("unsupported renderer invoked speech continuation")
				return Result{}, nil
			}, nil, renderer)
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			reply := serviceCommand(t, context.Background(), runtime, command)
			if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" {
				t.Fatalf("speech task was not refused: %+v", reply)
			}
		})
	}
}

func TestSystemHandoffRequiresANativeScreenAction(t *testing.T) {
	definition := &ServiceRequest{ID: "device", Handoff: &handoff.Request{Operation: handoff.Dial, Number: "+12025550101"}}
	t.Run("webview", func(t *testing.T) {
		runtime, command := serviceFixture(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
			t.Error("unsupported renderer invoked the handoff continuation")
			return Result{}, nil
		}, nil)
		command.Kind, command.RequestID, command.Action = "action", "start", "start"
		if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		command.Kind = "complete"
		reply := serviceCommand(t, context.Background(), runtime, command)
		if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" || reply.Response.Service != nil {
			t.Fatalf("handoff task was not refused: %+v", reply)
		}
	})
	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer, func(t *testing.T) {
			runtime, command := serviceFixtureForRenderer(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{}, nil
			}, nil, renderer)
			if shown := admitService(t, runtime, command); shown.ServiceID == "" {
				t.Fatalf("handoff task was not admitted: %+v", shown)
			}
		})
	}
	t.Run("continuation", func(t *testing.T) {
		first := &ServiceRequest{ID: "device", OpenURL: &links.Open{URL: "https://example.org/"}}
		runtime, command := serviceFixtureForRenderer(t, first, func(context.Context, Request, ServiceResult) (Result, error) {
			return Result{Service: definition}, nil
		}, nil, "android")
		shown := admitService(t, runtime, command)
		command.Kind, command.RequestID, command.ServiceID = "service-result", "observed", shown.ServiceID
		command.ServiceResult = &ServiceResult{Status: EffectCompleted}
		if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		command.Kind = "complete"
		reply := serviceCommand(t, context.Background(), runtime, command)
		if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" || reply.Response.Service != nil {
			t.Fatalf("continuation issued a handoff: %+v", reply)
		}
	})
}

func TestClipboardReadAndOpenURLRequireExplicitScreenAction(t *testing.T) {
	for name, definition := range map[string]*ServiceRequest{
		"clipboard read": {ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}},
		"external link":  {ID: "device", OpenURL: &links.Open{URL: "https://example.org/"}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			respond := func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{}, nil
			}
			t.Run("direct", func(t *testing.T) {
				runtime, command := serviceFixtureForRenderer(t, definition, respond, nil, "gtk", sharing.ClipboardRead, sharing.ClipboardWrite)
				admitService(t, runtime, command)
			})

			t.Run("continuation", func(t *testing.T) {
				initial := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Text: "Copy"}}
				runtime, command := serviceFixtureForRenderer(t, initial, func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{Service: definition}, nil
				}, nil, "gtk", sharing.ClipboardRead, sharing.ClipboardWrite)
				shown := admitService(t, runtime, command)
				command.Kind, command.RequestID, command.ServiceID = "service-result", "reply", shown.ServiceID
				command.ServiceResult = &ServiceResult{Status: EffectCompleted}
				if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil {
					t.Fatal(reply.Error)
				}
				command.Kind = "complete"
				reply := serviceCommand(t, ctx, runtime, command)
				if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" || reply.Response == nil || reply.Response.Service != nil {
					t.Fatalf("service admission from a continuation returned %+v", reply)
				}
			})

			t.Run("file drop", func(t *testing.T) {
				runtime, command := serviceFixtureForRenderer(t, definition, respond, nil, "gtk", sharing.ClipboardRead, sharing.ClipboardWrite)
				command.Kind, command.RequestID, command.Action = "action", "start", "start"
				if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil {
					t.Fatal(reply.Error)
				}
				// File-drop submission already requires a stream pick. Exercise service
				// admission with the same record marker and otherwise valid inputs.
				record := runtime.sessions[command.Instance].actions[command.RequestID]
				record.dropRevision = &command.Revision
				command.Kind = "complete"
				reply := serviceCommand(t, ctx, runtime, command)
				if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" || reply.Response == nil || reply.Response.Service != nil {
					t.Fatalf("service admission from a file-drop record returned %+v", reply)
				}
			})
		})
	}
}

func TestServiceResultRejectsContentIdentityAndTargetDrift(t *testing.T) {
	var calls atomic.Int32
	definition := &ServiceRequest{ID: "device", Audio: &audio.Request{Title: "Record", MaxSeconds: 1}, Commit: true}
	runtime, command := serviceFixture(t, definition, func(context.Context, Request, ServiceResult) (Result, error) { calls.Add(1); return Result{}, nil }, nil)
	shown := admitService(t, runtime, command)
	command.Kind, command.RequestID, command.ServiceID = "service-result", "outcome", shown.ServiceID
	file := serviceWAV()
	for _, outcome := range []ServiceResult{
		{Status: EffectCancelled, File: &file}, {Status: EffectDenied, DurationMillis: 1}, {Status: EffectCompleted},
		{Status: EffectCompleted, File: &file, DurationMillis: 1001}, {Status: "invented"},
		{Status: EffectCompleted, File: &files.Document{Name: "fake.wav", MediaType: "audio/wav", Data: []byte("not audio")}, DurationMillis: 1},
		{Status: EffectCancelled, Message: strings.Repeat("x", 513)}, {Status: EffectCancelled, Permission: "bad\npermission"},
	} {
		command.ServiceResult = &outcome
		if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil || calls.Load() != 0 {
			t.Fatalf("invalid audio reached continuation: %+v", reply)
		}
	}
	command.ServiceResult = &ServiceResult{Status: EffectCancelled}
	command.Values["owner"] = "foreign"
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil {
		t.Fatal("changed non-editor target accepted")
	}
	delete(command.Values, "owner")
	other := serviceConnection(t, runtime)
	command.Connection, command.ServiceID = other, shown.ServiceID
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil {
		t.Fatal("foreign connection accepted")
	}
	command.Connection = shown.Connection
	command.ServiceID = "foreign"
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil {
		t.Fatal("foreign service ID accepted")
	}
	command.ServiceID = shown.ServiceID
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil || calls.Load() != 1 {
		t.Fatal("honest cancellation did not reach continuation")
	}
	command.ServiceResult.Message = "changed outcome"
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil || reply.Error.Code != "conflict" || calls.Load() != 1 {
		t.Fatal("result fingerprint drift accepted")
	}
}

func TestServiceRequestAndPlaybackValidationThroughCommands(t *testing.T) {
	for name, request := range map[string]ServiceRequest{
		"empty":                       {ID: "device"},
		"competing":                   {ID: "device", Share: &sharing.Request{Text: "Share"}, Clipboard: &sharing.Clipboard{Text: "Copy"}},
		"large clipboard":             {ID: "device", Clipboard: &sharing.Clipboard{Text: strings.Repeat("x", (64<<10)+1)}},
		"invalid URL":                 {ID: "device", OpenURL: &links.Open{URL: "intent://example.org"}},
		"competing URL and clipboard": {ID: "device", OpenURL: &links.Open{URL: "https://example.org"}, Clipboard: &sharing.Clipboard{Text: "Copy"}},
		"handoff commit":              {ID: "device", Handoff: &handoff.Request{Operation: handoff.Mail}, Commit: true},
		"competing URL and handoff":   {ID: "device", OpenURL: &links.Open{URL: "https://example.org"}, Handoff: &handoff.Request{Operation: handoff.Mail}},
		"unregistered reminder route": {ID: "device", Notification: &notifications.Request{Operation: "schedule", Identifier: "notes:1", Title: "Reminder", Route: "/foreign", Date: "2028-01-01", Time: "10:00"}},
	} {
		t.Run(name, func(t *testing.T) {
			runtime, command := serviceFixture(t, &request, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Error("invalid service reached continuation")
				return Result{}, nil
			}, nil)
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil {
				t.Fatal("invalid request accepted")
			}
			command.Kind = "complete"
			if reply := serviceCommand(t, context.Background(), runtime, command); reply.ServiceID != "" || reply.Response.Service != nil {
				t.Fatal("invalid request issued OS work")
			}
		})
	}
	file := serviceWAV()
	attachment := Attachment{ID: "audio", Name: file.Name, MediaType: file.MediaType, Size: len(file.Data), Destination: "/play", Audio: &audio.Document{File: file, DurationMillis: 1000}}
	app, err := New("/play", Route{Path: "/play", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Playback", Text: "Local bytes", Attachments: []Attachment{attachment}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	command := Command{Kind: "open", Connection: serviceConnection(t, runtime), Route: "/play"}
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil || reply.Screen.Attachments[0].Audio == nil {
		t.Fatal("validated playback unavailable", reply.Error)
	}
	attachment.Size++
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil {
		t.Fatal("mismatched playback bytes accepted")
	}
	attachment.Size--
	attachment.Audio.DurationMillis = 60001
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil {
		t.Fatal("unbounded playback duration accepted")
	}
}

func TestServiceAdmissionReservesItsResultIdentity(t *testing.T) {
	runtime, command := serviceFixture(t, &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Text: "Copy"}}, func(context.Context, Request, ServiceResult) (Result, error) {
		t.Error("unadmitted continuation ran")
		return Result{}, nil
	}, nil)
	command.Kind, command.Action = "action", "start"
	for index := 0; index < 64; index++ {
		command.RequestID = fmt.Sprintf("deferred-%d", index)
		if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
			t.Fatal(reply.Error)
		}
	}
	command.Kind = "complete"
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil || reply.Error.Code != "pending" || reply.ServiceID != "" || reply.Response.Service != nil {
		t.Fatal("issued OS work without capacity for its one-shot result")
	}
}

func TestServiceReauthorizesAtAdmissionAndContinuation(t *testing.T) {
	for _, beforeAdmission := range []bool{true, false} {
		t.Run(map[bool]string{true: "admission", false: "continuation"}[beforeAdmission], func(t *testing.T) {
			var disabled atomic.Bool
			var calls atomic.Int32
			definition := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Text: "original"}}
			runtime, command := serviceFixture(t, definition, func(context.Context, Request, ServiceResult) (Result, error) { calls.Add(1); return Result{}, nil }, &disabled)
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			serviceCommand(t, context.Background(), runtime, command)
			definition.Clipboard.Text = "mutated after dispatch"
			if beforeAdmission {
				disabled.Store(true)
			}
			command.Kind = "complete"
			shown := serviceCommand(t, context.Background(), runtime, command)
			if beforeAdmission {
				if shown.Error == nil || shown.ServiceID != "" {
					t.Fatal("revoked source issued an OS task")
				}
				return
			}
			if shown.Response.Service.Clipboard.Text != "original" {
				t.Fatal("request was not immutable")
			}
			disabled.Store(true)
			command.Kind, command.RequestID, command.ServiceID = "service-result", "observed", shown.ServiceID
			command.ServiceResult = &ServiceResult{Status: EffectCompleted}
			if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil || calls.Load() != 0 {
				t.Fatal("revoked action reached its continuation")
			}
		})
	}
}

func TestServiceAdmissionRejectsInputDriftAndUnknownMutationLocks(t *testing.T) {
	var calls atomic.Int32
	definition := &ServiceRequest{ID: "device", Audio: &audio.Request{Title: "Record"}, Commit: true}
	runtime, command := serviceFixture(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
		calls.Add(1)
		return Result{}, errors.New("lost write response")
	}, nil)
	command.Kind, command.RequestID, command.Action = "action", "start", "start"
	serviceCommand(t, context.Background(), runtime, command)
	command.Kind, command.Values = "complete", map[string]string{"body": "changed before OS"}
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil || reply.ServiceID != "" {
		t.Fatal("input drift silently issued stale service request")
	}
	command.Values = map[string]string{"body": "draft"}
	shown := serviceCommand(t, context.Background(), runtime, command)
	if shown.ServiceID == "" {
		t.Fatal(shown.Error)
	}
	command.Kind, command.RequestID, command.ServiceID = "service-result", "outcome", shown.ServiceID
	file := serviceWAV()
	command.ServiceResult = &ServiceResult{Status: EffectCompleted, File: &file, DurationMillis: 1}
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil || reply.Error.Code != "unknown" || !reply.Editor.Unknown {
		t.Fatalf("mutation uncertainty was not retained: %+v", reply)
	}
	command.Kind = "complete"
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil || reply.Error.Code != "unknown" {
		t.Fatal("completion hid uncertain write")
	}
	command.Kind, command.RequestID = "action", "retry-write"
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil || reply.Error.Code != "pending" || calls.Load() != 1 {
		t.Fatal("unknown service mutation replayed")
	}
}

func TestServicesShareForegroundOwnerUntilSettlement(t *testing.T) {
	runtime, command := serviceFixture(t, &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Text: "Copy"}}, func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }, nil)
	shown := admitService(t, runtime, command)
	other := serviceCommand(t, context.Background(), runtime, Command{Kind: "open", Connection: command.Connection, Route: "/device"})
	second := command
	second.Instance, second.Kind, second.Action, second.RequestID = other.Instance, "action", "start", "other"
	serviceCommand(t, context.Background(), runtime, second)
	second.Kind = "complete"
	if reply := serviceCommand(t, context.Background(), runtime, second); reply.Error == nil || reply.Error.Code != "pending" || reply.ServiceID != "" {
		t.Fatal("two simultaneous foreground services admitted")
	}
	command.Kind, command.RequestID, command.ServiceID = "service-result", "cancel", shown.ServiceID
	command.ServiceResult = &ServiceResult{Status: EffectCancelled}
	serviceCommand(t, context.Background(), runtime, command)
	if reply := serviceCommand(t, context.Background(), runtime, second); reply.ServiceID != "" {
		t.Fatal("foreground released before result complete")
	}
	command.Kind = "complete"
	serviceCommand(t, context.Background(), runtime, command)
	if reply := serviceCommand(t, context.Background(), runtime, second); reply.Error != nil || reply.ServiceID == "" {
		t.Fatal("settlement leaked foreground ownership")
	}
}

func TestServiceCoordinatesWithFilesAndPresentations(t *testing.T) {
	for _, competing := range []string{"files", "presentation"} {
		t.Run(competing, func(t *testing.T) {
			app, err := New("/foreground", Route{Path: "/foreground", Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Foreground", Text: "One owner", Actions: []Action{{ID: "service", Label: "Service"}, {ID: "other", Label: "Other"}}}, nil
			}, Actions: map[string]Handle{
				"service": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Text: "Copy"}}}, nil
				},
				"other": func(context.Context, Request) (Result, error) {
					if competing == "files" {
						return Result{Files: &FileRequest{ID: "pick", Pick: &files.Pick{Title: "Choose", MaxBytes: files.MaxBytes}}}, nil
					}
					return Result{Presentation: &Presentation{ID: "present", Kind: PresentationAlert, Title: "Choose", Choices: []PresentationChoice{{ID: "ok", Label: "OK"}}, Dismissible: true}}, nil
				},
			}, Services: map[string]ServiceRespond{"device": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
				Files:         map[string]FileRespond{"pick": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil }},
				Presentations: map[string]Respond{"present": func(context.Context, Request, PresentationResult) (Result, error) { return Result{}, nil }}})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			connection := serviceConnection(t, runtime)
			first := serviceCommand(t, context.Background(), runtime, Command{Kind: "open", Connection: connection, Route: "/foreground"})
			second := serviceCommand(t, context.Background(), runtime, Command{Kind: "open", Connection: connection, Route: "/foreground"})
			service := Command{Kind: "action", Action: "service", RequestID: "service", Connection: connection, Instance: first.Instance}
			serviceCommand(t, context.Background(), runtime, service)
			service.Kind = "complete"
			if reply := serviceCommand(t, context.Background(), runtime, service); reply.Error != nil || reply.ServiceID == "" {
				t.Fatal("service not presented", reply.Error)
			}
			other := Command{Kind: "action", Action: "other", RequestID: "other", Connection: connection, Instance: second.Instance}
			serviceCommand(t, context.Background(), runtime, other)
			other.Kind = "complete"
			if reply := serviceCommand(t, context.Background(), runtime, other); reply.Error == nil || reply.Error.Code != "pending" {
				t.Fatal("competing foreground task was admitted")
			}
			service.Kind = "close"
			serviceCommand(t, context.Background(), runtime, service)
			if reply := serviceCommand(t, context.Background(), runtime, other); reply.Error != nil || reply.FileID == "" && reply.PresentationID == "" {
				t.Fatal("closing service did not release shared foreground owner", reply.Error)
			}
			service.Kind = "service-result"
			service.RequestID = "late"
			service.ServiceResult = &ServiceResult{Status: EffectCompleted}
			if reply := serviceCommand(t, context.Background(), runtime, service); reply.Error == nil {
				t.Fatal("closed service result accepted")
			}
		})
	}
}

func serviceWAV() files.Document {
	return fixtures.WAV(8000, 2)
}

func makeNotificationTestImage(t *testing.T, mediaType string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 6))
	img.Set(0, 0, color.RGBA{R: 0x33, G: 0x77, B: 0xbb, A: 0xff})
	var buf bytes.Buffer
	var err error
	if mediaType == "image/png" {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85})
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestNotificationAttachmentRequiresAdvertisedOperation(t *testing.T) {
	pngBytes := makeNotificationTestImage(t, "image/png")
	jpegBytes := makeNotificationTestImage(t, "image/jpeg")
	secretAlt := "Private receipt preview"
	b64PNG := base64.StdEncoding.EncodeToString(pngBytes)

	for _, tc := range []struct {
		name           string
		renderer       string
		operations     []string
		attachment     *notifications.Attachment
		wantActionErr  bool
		wantCode       string
		wantNegotiated bool
	}{
		{
			name:           "android with attachment operation PNG",
			renderer:       "android",
			operations:     []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.RichAttachment},
			attachment:     &notifications.Attachment{MediaType: "image/png", Data: pngBytes, AltText: secretAlt},
			wantNegotiated: true,
		},
		{
			name:           "android with attachment operation JPEG",
			renderer:       "android",
			operations:     []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.RichAttachment},
			attachment:     &notifications.Attachment{MediaType: "image/jpeg", Data: jpegBytes},
			wantNegotiated: true,
		},
		{
			name:       "android without attachment operation",
			renderer:   "android",
			operations: []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.InlineReply, notifications.BadgeCount},
			attachment: &notifications.Attachment{MediaType: "image/png", Data: pngBytes},
			wantCode:   "unsupported",
		},
		{
			name:       "android without operations map",
			renderer:   "android",
			attachment: &notifications.Attachment{MediaType: "image/png", Data: pngBytes},
			wantCode:   "unsupported",
		},
		{
			name:           "uikit with attachment operation PNG",
			renderer:       "uikit",
			operations:     []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.RichAttachment},
			attachment:     &notifications.Attachment{MediaType: "image/png", Data: pngBytes, AltText: secretAlt},
			wantNegotiated: true,
		},
		{
			name:           "uikit with attachment operation JPEG",
			renderer:       "uikit",
			operations:     []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.RichAttachment},
			attachment:     &notifications.Attachment{MediaType: "image/jpeg", Data: jpegBytes},
			wantNegotiated: true,
		},
		{
			name:       "uikit without attachment operation",
			renderer:   "uikit",
			operations: []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.InlineReply, notifications.BadgeCount},
			attachment: &notifications.Attachment{MediaType: "image/png", Data: pngBytes},
			wantCode:   "unsupported",
		},
		{
			name:       "uikit without operations map",
			renderer:   "uikit",
			attachment: &notifications.Attachment{MediaType: "image/png", Data: pngBytes},
			wantCode:   "unsupported",
		},
		{
			name:       "webview strips attachment operation and refuses",
			renderer:   "webview",
			operations: []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.RichAttachment},
			attachment: &notifications.Attachment{MediaType: "image/png", Data: pngBytes},
			wantCode:   "unsupported",
		},
		{
			name:       "win32 refuses attachment",
			renderer:   "win32",
			operations: []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.RichAttachment},
			attachment: &notifications.Attachment{MediaType: "image/png", Data: pngBytes},
			wantCode:   "unsupported",
		},
		{
			name:       "appkit refuses attachment",
			renderer:   "appkit",
			operations: []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.RichAttachment},
			attachment: &notifications.Attachment{MediaType: "image/png", Data: pngBytes},
			wantCode:   "unsupported",
		},
		{
			name:          "invalid attachment fails validation in action",
			renderer:      "android",
			operations:    []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.RichAttachment},
			attachment:    &notifications.Attachment{MediaType: "image/png", Data: jpegBytes},
			wantActionErr: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			definition := ServiceRequest{
				ID: "device",
				Notification: &notifications.Request{
					Operation:  notifications.Schedule,
					Identifier: "notes:img-1",
					Title:      "Reminder with image",
					Body:       "See preview",
					Route:      "/device",
					Date:       "2030-06-15",
					Time:       "09:00",
					Attachment: tc.attachment,
				},
			}
			var settled ServiceResult
			var settledCalls int
			app, err := New("/device", Route{
				Path: "/device",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Device", Text: "Reminders", Actions: []Action{{ID: "start", Label: "Start"}}}, nil
				},
				Actions: map[string]Handle{
					"start": func(context.Context, Request) (Result, error) {
						return Result{Service: &definition}, nil
					},
				},
				Services: map[string]ServiceRespond{
					"device": func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
						settled = outcome
						settledCalls++
						return Result{Announcement: outcome.Message}, nil
					},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			var traces []TraceEvent
			runtime, err := NewRuntime(app, RuntimeOptions{
				Observer: func(ev TraceEvent) { traces = append(traces, ev) },
			})
			if err != nil {
				t.Fatal(err)
			}
			capabilities := map[Capability]Support{
				CapabilityNavigation:    SupportAvailable,
				CapabilityEditor:        SupportAvailable,
				CapabilityNotifications: SupportAvailable,
			}
			var ops map[Capability][]string
			if tc.operations != nil {
				ops = map[Capability][]string{CapabilityNotifications: tc.operations}
			}
			connected := serviceCommand(t, ctx, runtime, Command{
				Kind: "hello",
				Hello: &Hello{
					Minimum:      1,
					Maximum:      1,
					Renderer:     tc.renderer,
					Capabilities: capabilities,
					Operations:   ops,
				},
			})
			if connected.Error != nil {
				t.Fatal(connected.Error)
			}
			gotSupport := connected.Contract.OperationSupport(CapabilityNotifications, notifications.RichAttachment)
			if tc.wantNegotiated && gotSupport != SupportAvailable {
				t.Fatalf("expected attachment operation available, got %q", gotSupport)
			}
			if !tc.wantNegotiated && !tc.wantActionErr && gotSupport == SupportAvailable {
				t.Fatalf("expected attachment operation unavailable for %s, got %q", tc.renderer, gotSupport)
			}

			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/device"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			cmd := Command{
				Kind: "action", Action: "start", RequestID: "start",
				Connection: connected.Connection, Instance: opened.Instance, Revision: opened.Revision,
			}
			acted := serviceCommand(t, ctx, runtime, cmd)
			if tc.wantActionErr {
				if acted.Error == nil || (acted.Response != nil && acted.Response.Service != nil) {
					t.Fatalf("invalid attachment accepted in action: %+v", acted)
				}
				return
			}
			if acted.Error != nil {
				t.Fatal(acted.Error)
			}
			if acted.Response != nil && acted.Response.Service != nil {
				t.Fatalf("attachment payload leaked before complete admission: %+v", acted.Response.Service)
			}

			cmd.Kind = "complete"
			reply := serviceCommand(t, ctx, runtime, cmd)
			if tc.wantCode != "" {
				if reply.Error == nil || reply.Error.Code != tc.wantCode || reply.ServiceID != "" ||
					(reply.Response != nil && reply.Response.Service != nil) {
					t.Fatalf("expected %s refusal, got: %+v", tc.wantCode, reply)
				}
				session := runtime.sessions[opened.Instance]
				if rec := session.actions[cmd.RequestID]; rec == nil || rec.response.Service != nil || session.service != nil {
					t.Fatalf("refused notification attachment retained service bytes: rec=%+v active=%+v", rec, session.service)
				}
				// Replaying complete after refusal must preserve the same refusal without retained bytes.
				replay := serviceCommand(t, ctx, runtime, cmd)
				if replay.Error == nil || replay.Error.Code != tc.wantCode || replay.Error.Message != reply.Error.Message ||
					replay.ServiceID != "" || (replay.Response != nil && replay.Response.Service != nil) {
					t.Fatalf("replayed refused complete changed: first=%+v replay=%+v", reply, replay)
				}
				return
			}
			if reply.Error != nil || reply.ServiceID == "" || reply.Response == nil || reply.Response.Service == nil ||
				reply.Response.Service.Notification == nil ||
				!reflect.DeepEqual(reply.Response.Service.Notification.Attachment, tc.attachment) {
				t.Fatalf("attachment schedule not admitted cleanly: %+v", reply)
			}
			if rec := runtime.sessions[opened.Instance].actions[cmd.RequestID]; rec == nil || rec.response.Service != nil {
				t.Fatalf("admitted notification attachment retained duplicate bytes on action record: %+v", rec)
			}

			// Replaying complete before settlement returns the same active ServiceID.
			replay := serviceCommand(t, ctx, runtime, cmd)
			if replay.Error != nil || replay.ServiceID != reply.ServiceID || replay.Response == nil || replay.Response.Service == nil {
				t.Fatalf("pre-settlement replay failed: %+v", replay)
			}

			// Settle the scheduled reminder.
			outcome := serviceCommand(t, ctx, runtime, Command{
				Kind: "service-result", RequestID: "settle",
				Connection: connected.Connection, Instance: opened.Instance, Revision: opened.Revision,
				ServiceID: reply.ServiceID,
				ServiceResult: &ServiceResult{
					Status: EffectCompleted, Identifier: "notes:img-1", Permission: "authorized", Message: "Scheduled.",
				},
			})
			if outcome.Error != nil || settledCalls != 1 || settled.Status != EffectCompleted {
				t.Fatalf("settlement failed: %+v settled=%+v calls=%d", outcome, settled, settledCalls)
			}

			// Settled complete replay does not re-emit attachment bytes.
			afterSettle := serviceCommand(t, ctx, runtime, cmd)
			if afterSettle.ServiceID != "" || (afterSettle.Response != nil && afterSettle.Response.Service != nil) {
				t.Fatalf("settled attachment service replayed bytes: %+v", afterSettle)
			}

			// Traces never leak alt text or base64 image payload.
			traceJSON, _ := json.Marshal(traces)
			if strings.Contains(string(traceJSON), secretAlt) || strings.Contains(string(traceJSON), b64PNG) {
				t.Fatalf("trace leaked attachment content: %s", traceJSON)
			}
		})
	}
}

func TestNotificationAttachmentCompleteReplayAndPendingInvariants(t *testing.T) {
	pngBytes := makeNotificationTestImage(t, "image/png")
	b64PNG := base64.StdEncoding.EncodeToString(pngBytes)
	attachment := &notifications.Attachment{MediaType: "image/png", Data: pngBytes, AltText: "Receipt preview"}

	assertNoAttachmentLeak := func(t *testing.T, label string, reply Reply) {
		t.Helper()
		encoded, err := json.Marshal(reply)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), b64PNG) {
			t.Fatalf("%s leaked base64 attachment bytes", label)
		}
	}

	t.Run("refused complete replays error and scrubs bytes", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			renderer   string
			operations []string
			conflict   bool
			wantCode   string
		}{
			{
				name:       "webview strips attachment",
				renderer:   "webview",
				operations: []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.RichAttachment},
				wantCode:   "unsupported",
			},
			{
				name:       "uikit omits attachment",
				renderer:   "uikit",
				operations: []string{notifications.Status, notifications.Schedule, notifications.Cancel},
				wantCode:   "unsupported",
			},
			{
				name:       "uikit input conflict before admission",
				renderer:   "uikit",
				operations: []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.RichAttachment},
				conflict:   true,
				wantCode:   "conflict",
			},
			{
				name:       "android omits attachment",
				renderer:   "android",
				operations: []string{notifications.Status, notifications.Schedule, notifications.Cancel},
				wantCode:   "unsupported",
			},
			{
				name:       "android input conflict before admission",
				renderer:   "android",
				operations: []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.RichAttachment},
				conflict:   true,
				wantCode:   "conflict",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := context.Background()
				app, err := New("/device", Route{
					Path: "/device",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{
							Title:   "Device",
							Form:    &Form{Fields: []Field{{Key: "body", Kind: "multiline", Label: "Body", Value: "draft-1"}}},
							Actions: []Action{{ID: "start", Label: "Start"}},
						}, nil
					},
					Actions: map[string]Handle{
						"start": func(context.Context, Request) (Result, error) {
							return Result{Service: &ServiceRequest{
								ID: "device",
								Notification: &notifications.Request{
									Operation:  notifications.Schedule,
									Identifier: "notes:img-refuse",
									Title:      "Reminder",
									Body:       "Preview",
									Route:      "/device",
									Date:       "2030-06-15",
									Time:       "09:00",
									Attachment: attachment,
								},
							}}, nil
						},
					},
					Services: map[string]ServiceRespond{
						"device": func(context.Context, Request, ServiceResult) (Result, error) {
							t.Fatal("refused notification attachment reached continuation")
							return Result{}, nil
						},
					},
				})
				if err != nil {
					t.Fatal(err)
				}
				runtime, err := NewRuntime(app, RuntimeOptions{})
				if err != nil {
					t.Fatal(err)
				}
				conn := serviceCommand(t, ctx, runtime, Command{
					Kind: "hello",
					Hello: &Hello{
						Minimum:  1,
						Maximum:  1,
						Renderer: tc.renderer,
						Capabilities: map[Capability]Support{
							CapabilityNavigation:    SupportAvailable,
							CapabilityEditor:        SupportAvailable,
							CapabilityNotifications: SupportAvailable,
						},
						Operations: map[Capability][]string{
							CapabilityNotifications: tc.operations,
						},
					},
				})
				if conn.Error != nil {
					t.Fatal(conn.Error)
				}
				opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: conn.Connection, Route: "/device"})
				if opened.Error != nil {
					t.Fatal(opened.Error)
				}
				cmd := Command{
					Kind: "action", Action: "start", RequestID: "start",
					Connection: conn.Connection, Instance: opened.Instance, Revision: opened.Revision,
					Values: map[string]string{"body": "draft-1"},
				}
				acted := serviceCommand(t, ctx, runtime, cmd)
				if acted.Error != nil {
					t.Fatal(acted.Error)
				}
				assertNoAttachmentLeak(t, "pre-admission action reply", acted)

				cmd.Kind = "complete"
				if tc.conflict {
					cmd.Values = map[string]string{"body": "draft-2"}
				}
				refused := serviceCommand(t, ctx, runtime, cmd)
				if refused.Error == nil || refused.Error.Code != tc.wantCode || refused.ServiceID != "" ||
					(refused.Response != nil && refused.Response.Service != nil) {
					t.Fatalf("expected %s refusal, got: %+v", tc.wantCode, refused)
				}
				assertNoAttachmentLeak(t, "refused complete reply", refused)
				session := runtime.sessions[opened.Instance]
				if session.actions[cmd.RequestID].response.Service != nil || session.service != nil {
					t.Fatal("refused notification attachment retained bytes in session")
				}

				if tc.conflict {
					cmd.Values = map[string]string{"body": "draft-1"}
				}
				replay := serviceCommand(t, ctx, runtime, cmd)
				if replay.Error == nil || replay.Error.Code != tc.wantCode || replay.Error.Message != refused.Error.Message ||
					replay.ServiceID != "" || (replay.Response != nil && replay.Response.Service != nil) {
					t.Fatalf("replayed refused complete changed: first=%+v replay=%+v", refused, replay)
				}
				assertNoAttachmentLeak(t, "replayed refused complete reply", replay)
			})
		}
	})

	t.Run("transient pending foreground owner preserves withheld attachment for replay", func(t *testing.T) {
		ctx := context.Background()
		settledCalls := 0
		app, err := New("/device", Route{
			Path: "/device",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{
					Title:   "Device",
					Text:    "Reminders",
					Actions: []Action{{ID: "hold", Label: "Hold"}, {ID: "attach", Label: "Attach"}},
				}, nil
			},
			Actions: map[string]Handle{
				"hold": func(context.Context, Request) (Result, error) {
					return Result{Presentation: &Presentation{
						ID: "alert", Kind: PresentationAlert, Title: "Busy",
						Choices: []PresentationChoice{{ID: "ok", Label: "OK"}}, Dismissible: true,
					}}, nil
				},
				"attach": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{
						ID: "device",
						Notification: &notifications.Request{
							Operation:  notifications.Schedule,
							Identifier: "notes:img-pending",
							Title:      "Reminder",
							Body:       "Preview",
							Route:      "/device",
							Date:       "2030-06-15",
							Time:       "09:00",
							Attachment: attachment,
						},
					}}, nil
				},
			},
			Presentations: map[string]Respond{
				"alert": func(context.Context, Request, PresentationResult) (Result, error) { return Result{}, nil },
			},
			Services: map[string]ServiceRespond{
				"device": func(context.Context, Request, ServiceResult) (Result, error) {
					settledCalls++
					return Result{Announcement: "Scheduled."}, nil
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		runtime, err := NewRuntime(app, RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		conn := serviceCommand(t, ctx, runtime, Command{
			Kind: "hello",
			Hello: &Hello{
				Minimum:  1,
				Maximum:  1,
				Renderer: "android",
				Capabilities: map[Capability]Support{
					CapabilityNavigation:    SupportAvailable,
					CapabilityEditor:        SupportAvailable,
					CapabilityPresentation:  SupportAvailable,
					CapabilityNotifications: SupportAvailable,
				},
				Operations: map[Capability][]string{
					CapabilityNotifications: {notifications.Status, notifications.Schedule, notifications.Cancel, notifications.RichAttachment},
				},
			},
		})
		if conn.Error != nil {
			t.Fatal(conn.Error)
		}
		holder := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: conn.Connection, Route: "/device"})
		target := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: conn.Connection, Route: "/device"})
		if holder.Error != nil || target.Error != nil {
			t.Fatalf("open failed: holder=%+v target=%+v", holder, target)
		}

		// Present a competing foreground task on the same connection.
		holdCmd := Command{Kind: "action", Action: "hold", RequestID: "hold", Connection: conn.Connection, Instance: holder.Instance, Revision: holder.Revision}
		if reply := serviceCommand(t, ctx, runtime, holdCmd); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		holdCmd.Kind = "complete"
		if reply := serviceCommand(t, ctx, runtime, holdCmd); reply.Error != nil || reply.PresentationID == "" {
			t.Fatalf("holder presentation not admitted: %+v", reply)
		}

		// Start the attachment action on the second screen.
		attachCmd := Command{Kind: "action", Action: "attach", RequestID: "attach", Connection: conn.Connection, Instance: target.Instance, Revision: target.Revision}
		acted := serviceCommand(t, ctx, runtime, attachCmd)
		if acted.Error != nil {
			t.Fatal(acted.Error)
		}
		assertNoAttachmentLeak(t, "pending pre-admission action reply", acted)

		// First and second complete attempts hit transient pending without wiping or leaking bytes.
		attachCmd.Kind = "complete"
		for attempt := 1; attempt <= 2; attempt++ {
			pending := serviceCommand(t, ctx, runtime, attachCmd)
			if pending.Error == nil || pending.Error.Code != "pending" || pending.ServiceID != "" ||
				(pending.Response != nil && pending.Response.Service != nil) {
				t.Fatalf("attempt %d: expected pending without service, got: %+v", attempt, pending)
			}
			assertNoAttachmentLeak(t, fmt.Sprintf("transient pending attempt %d", attempt), pending)
		}

		// Close the competing screen so the foreground owner is released.
		if closed := serviceCommand(t, ctx, runtime, Command{Kind: "close", Connection: conn.Connection, Instance: holder.Instance}); closed.Error != nil {
			t.Fatal(closed.Error)
		}

		// Replaying complete now admits the withheld notification attachment cleanly.
		admitted := serviceCommand(t, ctx, runtime, attachCmd)
		if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil ||
			admitted.Response.Service.Notification == nil ||
			!reflect.DeepEqual(admitted.Response.Service.Notification.Attachment, attachment) {
			t.Fatalf("replay after pending did not admit notification attachment: %+v", admitted)
		}
		if rec := runtime.sessions[target.Instance].actions[attachCmd.RequestID]; rec == nil || rec.response.Service != nil {
			t.Fatalf("admitted attachment retained bytes on action record: %+v", rec)
		}

		// Settle and verify post-settlement replay does not re-emit bytes.
		settled := serviceCommand(t, ctx, runtime, Command{
			Kind: "service-result", RequestID: "settle-pending",
			Connection: conn.Connection, Instance: target.Instance, Revision: target.Revision,
			ServiceID: admitted.ServiceID,
			ServiceResult: &ServiceResult{
				Status: EffectCompleted, Identifier: "notes:img-pending", Permission: "authorized", Message: "Scheduled.",
			},
		})
		if settled.Error != nil || settledCalls != 1 {
			t.Fatalf("settlement after pending failed: %+v calls=%d", settled, settledCalls)
		}
		afterSettle := serviceCommand(t, ctx, runtime, attachCmd)
		if afterSettle.Error != nil || afterSettle.ServiceID != "" || (afterSettle.Response != nil && afterSettle.Response.Service != nil) {
			t.Fatalf("settled replay after pending re-emitted bytes: %+v", afterSettle)
		}
		assertNoAttachmentLeak(t, "post-settlement replay", afterSettle)
	})

	t.Run("concurrent in-flight complete returns pending without wiping withheld attachment", func(t *testing.T) {
		ctx := context.Background()
		var screenCalls atomic.Int32
		entered := make(chan struct{})
		release := make(chan struct{})
		app, err := New("/device", Route{
			Path: "/device",
			Screen: func(context.Context, Request) (Screen, error) {
				// Call 1: open; Call 2: action dispatch; Call 3: complete admission check.
				if screenCalls.Add(1) == 3 {
					close(entered)
					<-release
				}
				return Screen{
					Title:   "Device",
					Text:    "Reminders",
					Actions: []Action{{ID: "attach", Label: "Attach"}},
				}, nil
			},
			Actions: map[string]Handle{
				"attach": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{
						ID: "device",
						Notification: &notifications.Request{
							Operation:  notifications.Schedule,
							Identifier: "notes:img-inflight",
							Title:      "Reminder",
							Body:       "Preview",
							Route:      "/device",
							Date:       "2030-06-15",
							Time:       "09:00",
							Attachment: attachment,
						},
					}}, nil
				},
			},
			Services: map[string]ServiceRespond{
				"device": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil },
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		runtime, err := NewRuntime(app, RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		conn := serviceCommand(t, ctx, runtime, Command{
			Kind: "hello",
			Hello: &Hello{
				Minimum:  1,
				Maximum:  1,
				Renderer: "android",
				Capabilities: map[Capability]Support{
					CapabilityNavigation:    SupportAvailable,
					CapabilityEditor:        SupportAvailable,
					CapabilityPresentation:  SupportAvailable,
					CapabilityNotifications: SupportAvailable,
				},
				Operations: map[Capability][]string{
					CapabilityNotifications: {notifications.Status, notifications.Schedule, notifications.Cancel, notifications.RichAttachment},
				},
			},
		})
		if conn.Error != nil {
			t.Fatal(conn.Error)
		}
		opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: conn.Connection, Route: "/device"})
		if opened.Error != nil {
			t.Fatal(opened.Error)
		}
		cmd := Command{Kind: "action", Action: "attach", RequestID: "inflight", Connection: conn.Connection, Instance: opened.Instance, Revision: opened.Revision}
		if acted := serviceCommand(t, ctx, runtime, cmd); acted.Error != nil {
			t.Fatal(acted.Error)
		}

		cmd.Kind = "complete"
		firstDone := make(chan Reply, 1)
		go func() {
			firstDone <- serviceCommand(t, ctx, runtime, cmd)
		}()

		<-entered
		concurrent := serviceCommand(t, ctx, runtime, cmd)
		if concurrent.Error == nil || concurrent.Error.Code != "pending" || concurrent.ServiceID != "" ||
			(concurrent.Response != nil && concurrent.Response.Service != nil) {
			close(release)
			t.Fatalf("concurrent complete during admission did not return pending: %+v", concurrent)
		}
		assertNoAttachmentLeak(t, "concurrent in-flight complete reply", concurrent)

		close(release)
		first := <-firstDone
		if first.Error != nil || first.ServiceID == "" || first.Response == nil || first.Response.Service == nil ||
			first.Response.Service.Notification == nil ||
			!reflect.DeepEqual(first.Response.Service.Notification.Attachment, attachment) {
			t.Fatalf("in-flight complete failed after concurrent pending: %+v", first)
		}
		if rec := runtime.sessions[opened.Instance].actions[cmd.RequestID]; rec == nil || rec.response.Service != nil {
			t.Fatalf("admitted attachment retained bytes on action record: %+v", rec)
		}
	})
}
