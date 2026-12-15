package nativeui

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

func extensionEventRuntime(t *testing.T, events *AppEvents) *Runtime {
	t.Helper()
	manifest := extension.Manifest{Name: "example.sensor/v1", API: extension.APIVersion, Kind: extension.ComponentKind,
		Capabilities: []string{"example.sensor/v1"}, IOS: extension.IOS{Factory: "ExampleSensor", Sources: []string{"Sensor.swift"}}}
	content, _ := json.Marshal(manifest)
	definition := extension.Definition{Manifest: manifest, Assets: fstest.MapFS{extension.ManifestName: {Data: content}, "Sensor.swift": {Data: []byte("import UIKit")}},
		ValidateComponent: func(extension.Component) error { return nil }}
	app, err := NewWithExtensions("/", []extension.Definition{definition}, Route{Path: "/", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Home"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{Events: events, IdleTimeout: 11 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return runtime
}

func needExtensionEvent(t *testing.T, ch <-chan ExtensionEvent, name, payload string) {
	t.Helper()
	select {
	case got, ok := <-ch:
		if !ok || got.Name != name || string(got.Payload) != payload {
			t.Fatalf("event = %+v (open %t), want %s %s", got, ok, name, payload)
		}
	default:
		t.Fatalf("no event, want %s %s", name, payload)
	}
}

func TestExtensionEventsReachSubscribers(t *testing.T) {
	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer, func(t *testing.T) {
			events := new(AppEvents)
			defer events.Close()
			runtime := extensionEventRuntime(t, events)
			hello := eventHello(runtime, renderer, true)
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			send := func(name, payload string) Reply {
				return sendAppEvent(runtime, hello.Connection, Command{Kind: "extension-event", ExtensionEvent: &extensionEventWire{Name: name, Payload: payload}})
			}
			first, cancelFirst := events.SubscribeExtension("example.sensor/v1")
			second, cancelSecond := events.SubscribeExtension("example.sensor/v1")
			other, cancelOther := events.SubscribeExtension("example.other/v1")
			defer cancelOther()

			if reply := send("example.sensor/v1", `{"reading":21.5}`); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			needExtensionEvent(t, first, "example.sensor/v1", `{"reading":21.5}`)
			needExtensionEvent(t, second, "example.sensor/v1", `{"reading":21.5}`)
			noEvent(t, other)

			var decoded struct {
				Reading float64 `json:"reading"`
			}
			if err := (ExtensionEvent{Payload: json.RawMessage(`{"reading":3}`)}).Decode(&decoded); err != nil || decoded.Reading != 3 {
				t.Fatalf("Decode = %+v, %v", decoded, err)
			}

			cancelSecond()
			cancelSecond()
			closedEvents(t, second)
			// A slow reader keeps the newest 64 events, in order.
			for index := 1; index <= 70; index++ {
				if reply := send("example.sensor/v1", `{"n":`+strconv.Itoa(index)+`}`); reply.Error != nil {
					t.Fatal(reply.Error)
				}
			}
			for index := 70 - maxEventBuffer + 1; index <= 70; index++ {
				needExtensionEvent(t, first, "example.sensor/v1", `{"n":`+strconv.Itoa(index)+`}`)
			}
			noEvent(t, first)
			cancelFirst()
			closedEvents(t, first)
		})
	}
}

func TestExtensionEventsRejectInvalidInput(t *testing.T) {
	events := new(AppEvents)
	defer events.Close()
	runtime := extensionEventRuntime(t, events)
	hello := eventHello(runtime, "android", true)
	observed, cancel := events.SubscribeExtension("example.sensor/v1")
	defer cancel()
	for _, test := range []struct {
		name  string
		event *extensionEventWire
	}{
		{"missing event", nil},
		{"unregistered extension", &extensionEventWire{Name: "example.other/v1", Payload: `{}`}},
		{"invalid name", &extensionEventWire{Name: "Not A Name", Payload: `{}`}},
		{"array payload", &extensionEventWire{Name: "example.sensor/v1", Payload: `[1]`}},
		{"string payload", &extensionEventWire{Name: "example.sensor/v1", Payload: `"text"`}},
		{"malformed payload", &extensionEventWire{Name: "example.sensor/v1", Payload: `{"a":`}},
		{"empty payload", &extensionEventWire{Name: "example.sensor/v1", Payload: ``}},
		{"oversized payload", &extensionEventWire{Name: "example.sensor/v1", Payload: `{"a":"` + strings.Repeat("x", extension.MaxServiceResult) + `"}`}},
	} {
		reply := sendAppEvent(runtime, hello.Connection, Command{Kind: "extension-event", ExtensionEvent: test.event})
		if reply.Error == nil || reply.Error.Code != "invalid_request" {
			t.Errorf("%s: reply %+v, want invalid_request", test.name, reply)
		}
	}
	noEvent(t, observed)

	// An unknown connection, and a renderer without app events, deliver nothing.
	if reply := sendAppEvent(runtime, "missing", Command{Kind: "extension-event", ExtensionEvent: &extensionEventWire{Name: "example.sensor/v1", Payload: `{}`}}); reply.Error == nil {
		t.Fatalf("unknown connection delivered: %+v", reply)
	}
	plain := eventHello(runtime, "android", false)
	if reply := sendAppEvent(runtime, plain.Connection, Command{Kind: "extension-event", ExtensionEvent: &extensionEventWire{Name: "example.sensor/v1", Payload: `{}`}}); reply.Error == nil || reply.Error.Code != "expired" {
		t.Fatalf("renderer without app events delivered: %+v", reply)
	}
	noEvent(t, observed)
}

func TestSubscribeExtensionEdgeCases(t *testing.T) {
	events := new(AppEvents)
	invalid, cancelInvalid := events.SubscribeExtension("Bad Name")
	closedEvents(t, invalid)
	cancelInvalid()

	open, _ := events.SubscribeExtension("example.sensor/v1")
	events.Close()
	closedEvents(t, open)
	afterClose, cancel := events.SubscribeExtension("example.sensor/v1")
	closedEvents(t, afterClose)
	cancel()
	if len(events.extensions) != 0 {
		t.Fatalf("queues left after Close: %d", len(events.extensions))
	}
}
