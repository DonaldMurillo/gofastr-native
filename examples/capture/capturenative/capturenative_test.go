package capturenative

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/extension/capture"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestScreensRender(t *testing.T) {
	if err := capture.Attach(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	app, err := New()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, route := range []string{root, settingsRoute, recordings} {
		if _, err := app.RenderJSON(ctx, route, "{}"); err != nil {
			t.Fatalf("%s: %v", route, err)
		}
	}
	before := version()
	if _, err := app.DispatchJSON(ctx, settingsRoute, "save", `{"camera":"front","quality":"480","record":"true","stream":"false","endpoint":"","token":"","audio":"true","location":"true","motion":"true"}`); err != nil {
		t.Fatal(err)
	}
	waiting, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if next, err := watch(waiting, nativeui.Request{}, before); err != nil || next == before {
		t.Fatalf("a settings save must refresh live screens: %q %v", next, err)
	}
	result, err := app.DispatchJSON(ctx, root, "start", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	session := capture.Current()
	if session == nil || session.State() != capture.Pending || session.Config().Camera != capture.Front || session.Config().Height != 480 {
		t.Fatalf("start did not register the session: %s", result)
	}
	defer session.Stop()
	screen, err := app.RenderJSON(ctx, root, "{}")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(screen, session.ID()) || !strings.Contains(screen, `"stop"`) {
		t.Fatalf("running screen lacks the session or Stop: %s", screen)
	}
}

func TestReadyTextMatchesTheRenderer(t *testing.T) {
	if text := describe(nil, true); !strings.Contains(text, "keeps running") {
		t.Fatalf("native ready text = %q", text)
	}
	if text := describe(nil, false); strings.Contains(text, "keeps running") || !strings.Contains(text, "pauses") {
		t.Fatalf("foreground ready text = %q", text)
	}
}

func TestBearingsRoundIntoACircle(t *testing.T) {
	for bearing, want := range map[float64]float64{359.6: 0, 0.4: 0, 180.5: 181, -0.2: 0, -10: 350, 720.2: 0} {
		if got := degrees(bearing); got != want {
			t.Errorf("degrees(%v) = %v, want %v", bearing, got, want)
		}
	}
}

// A live screen's version must be the one its watch compares against, or
// the watch reports a change every time and the screen reloads nonstop.
func TestLiveScreensSettle(t *testing.T) {
	if err := capture.Attach(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	for _, route := range routes(false) {
		if route.Watch == nil {
			continue
		}
		screen, err := route.Screen(context.Background(), nativeui.Request{})
		if err != nil || screen.Live == nil {
			t.Fatalf("%s: %+v %v", route.Path, screen.Live, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		version, err := route.Watch(ctx, nativeui.Request{}, screen.Live.Version)
		cancel()
		if err == nil {
			t.Fatalf("%s: nothing changed, but its watch returned %q for %q", route.Path, version, screen.Live.Version)
		}
	}
}

func TestUIKitCaptureUsesOnlyAdvertisedModes(t *testing.T) {
	app, err := New()
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	send := func(command nativeui.Command) nativeui.Reply {
		t.Helper()
		command.Version = nativeui.ProtocolVersion
		reply := runtime.Handle(context.Background(), command)
		if reply.Error != nil {
			t.Fatal(reply.Error)
		}
		return reply
	}
	connect := func(support nativeui.Support, modes ...string) string {
		hello := nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "uikit",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation:     nativeui.SupportAvailable,
				nativeui.CapabilityEditor:         nativeui.SupportAvailable,
				nativeui.Capability(capture.Name): support,
			},
		}
		if len(modes) > 0 {
			hello.Operations = map[nativeui.Capability][]string{nativeui.Capability(capture.Name): modes}
		}
		return send(nativeui.Command{Kind: "hello", Hello: &hello}).Connection
	}
	unavailable := send(nativeui.Command{Kind: "open", Connection: connect(nativeui.SupportUnavailable), Route: root}).Screen
	if len(unavailable.Components) != 0 || len(unavailable.Actions) != 1 || unavailable.Actions[0].ID != "recordings" {
		t.Fatalf("unavailable screen = %+v", unavailable)
	}
	connection := connect(nativeui.SupportAvailable, "record", "front-camera", "location")
	settings := send(nativeui.Command{Kind: "open", Connection: connection, Route: settingsRoute}).Screen
	if fields := settings.Form.Fields; len(fields) != 2 || fields[0].Key != "quality" || fields[1].Key != "location" {
		t.Fatalf("UIKit fields = %+v", fields)
	}
	opened := send(nativeui.Command{Kind: "open", Connection: connection, Route: root})
	if !strings.Contains(opened.Screen.Text, "front camera") || !strings.Contains(opened.Screen.Text, "ends when you leave") {
		t.Fatalf("UIKit capture screen = %+v", opened.Screen)
	}
	send(nativeui.Command{Kind: "action", Connection: connection, Instance: opened.Instance, Revision: opened.Revision,
		RequestID: "capture-start", Action: "start"})
	session := capture.Current()
	if session == nil || !session.State().Active() {
		t.Fatal("Start did not enqueue a session")
	}
	defer session.Stop()
	config := session.Config()
	if config.Camera != capture.Front || !config.Record || !config.Location || config.Stream || config.Audio || config.Motion {
		t.Fatalf("UIKit session = %+v", config)
	}
}
