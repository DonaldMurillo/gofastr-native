package android_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidNotificationReplyDelivery(t *testing.T) {
	activity, err := android.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	ops := []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.InlineReply, notifications.BadgeCount}
	if !strings.Contains(string(activity), `operations.put("notifications/v1", Arrays.asList("`+strings.Join(ops, `", "`)+`"))`) {
		t.Fatal("Android notification operations diverged")
	}
	app, err := nativeui.New("/messages", nativeui.Route{Path: "/messages", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Messages"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var events nativeui.AppEvents
	defer events.Close()
	ch, cancel := events.SubscribeNotificationReplies()
	defer cancel()
	var traces []nativeui.TraceEvent
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Events: &events, Observer: func(e nativeui.TraceEvent) { traces = append(traces, e) }})
	if err != nil {
		t.Fatal(err)
	}
	hello := nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityNavigation: nativeui.SupportAvailable,
		nativeui.CapabilityNotifications: nativeui.SupportAvailable, nativeui.CapabilityNotificationActions: nativeui.SupportAvailable, nativeui.CapabilityLifecycle: nativeui.SupportAvailable,
	}, Operations: map[nativeui.Capability][]string{nativeui.CapabilityNotifications: ops}}
	connect := func() nativeui.Reply {
		r := runtime.Handle(ctx, nativeui.Command{Version: 1, Kind: "hello", Hello: &hello})
		if r.Error != nil {
			t.Fatal(r.Error)
		}
		return r
	}
	connected := connect()
	for _, op := range ops {
		if connected.Contract.OperationSupport(nativeui.CapabilityNotifications, op) != nativeui.SupportAvailable {
			t.Fatalf("missing %s", op)
		}
	}
	send := func(event notifications.Reply, ok bool) {
		data, err := json.Marshal(nativeui.Command{Version: 1, Kind: "notification-reply", Connection: connected.Connection, NotificationReply: &event})
		if err != nil {
			t.Fatal(err)
		}
		reply, err := runtime.HandleJSON(ctx, string(data))
		if err != nil || (reply.Error == nil) != ok {
			t.Fatalf("delivery: %v, %v", reply.Error, err)
		}
		out, _ := json.Marshal(reply)
		if strings.Contains(string(out), "private") {
			t.Fatal("reply text echoed")
		}
		select {
		case got := <-ch:
			if !ok || got != event {
				t.Fatal("unexpected reply")
			}
		default:
			if ok {
				t.Fatal("missing reply")
			}
		}
	}
	event := notifications.Reply{Identifier: "messages:1", ActionID: "reply", Route: "/messages", Text: "private cold"}
	send(event, true)
	if r := runtime.Handle(ctx, nativeui.Command{Version: 1, Kind: "lifecycle", Connection: connected.Connection, Lifecycle: nativeui.Foreground}); r.Error != nil {
		t.Fatal(r.Error)
	}
	event.Text = "private warm"
	send(event, true)
	bad := event
	bad.Text = strings.Repeat("x", notifications.MaxReplyBytes+1)
	send(bad, false)
	bad = event
	bad.Route = "/missing"
	send(bad, false)
	if _, err := runtime.HandleJSON(ctx, `{"version":1,"kind":"notification-reply","notificationReply":{"extras":"private"}}`); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("accepted or disclosed raw extras")
	}
	hello.Operations = nil
	connected = connect()
	send(event, false)
	log, _ := json.Marshal(traces)
	if strings.Contains(string(log), "private") {
		t.Fatal("reply leaked to observer")
	}
}
