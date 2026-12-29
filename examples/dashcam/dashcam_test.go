package dashcam

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/extension/capture"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func TestEveryChoiceIsAValidConfig(t *testing.T) {
	for _, quality := range []string{"720", "1080"} {
		for _, segment := range []int{60, 180, 300} {
			for _, budget := range []int{2048, 4096, 8192, 16384, 32768} {
				for _, impact := range []string{"off", "low", "medium", "high"} {
					settings := Settings{Quality: quality, Segment: segment, Budget: budget, Impact: impact}
					mustErrf(t, settings.valid(), "%+v", settings)
				}
			}
		}
	}
	small := defaults()
	small.Segment, small.Budget = 10, 19
	if err := small.valid(); err == nil {
		t.Fatal("accepted a loop that cannot hold two files")
	}
	small.Budget = 20
	mustErr(t, small.valid())
	config := defaults().Config()
	mustErrIf(t, config.Audio || !config.Record || config.Height != 1080 || config.Impact != 2 || config.Segment != time.Minute || config.Budget != 4<<30, "defaults = %+v", config)
	if got := defaults().Summary(); got != "1080p in 1-minute files, 4 GB loop, locks on impacts over 2 g, no sound." {
		t.Fatalf("summary = %q", got)
	}
}

func TestSettingsPersist(t *testing.T) {
	mustErr(t, capture.Attach(t.TempDir()))
	dir := t.TempDir()
	app, err := New(dir)
	mustErr(t, err)
	ctx := context.Background()
	for _, route := range []string{root, clipsRoute, settingsRoute} {
		if _, err := app.RenderJSON(ctx, route, "{}"); err != nil {
			t.Fatalf("%s: %v", route, err)
		}
	}
	if session := capture.Current(); session != nil && session.State().Active() {
		t.Fatal("without AutoStart, opening the app must not record")
	}
	if _, err := app.DispatchJSON(ctx, settingsRoute, "save", `{"quality":"720","segment":"180","budget":"8192","impact":"high","audio":"true","location":"false","autoStart":"true"}`); err != nil {
		t.Fatal(err)
	}
	reopened := openStore(dir).get()
	want := Settings{Quality: "720", Segment: 180, Budget: 8192, Impact: "high", Audio: true, AutoStart: true}
	mustErrIf(t, reopened != want, "reopened = %+v", reopened)
	app.DispatchJSON(ctx, settingsRoute, "save", `{"quality":"4k"}`)
	mustErrIf(t, openStore(dir).get() != want, "a rejected save changed the file")
	mustErr(t, os.WriteFile(filepath.Join(dir, "dashcam.json"), []byte(`{"quality":"8k"}`), 0o600))
	mustErrIf(t, openStore(dir).get() != defaults(), "an invalid file must give the defaults")
	odd := defaults()
	odd.Segment, odd.Budget = 10, 40
	mustErr(t, openStore(dir).set(odd))
	if app, err = New(dir); err != nil {
		t.Fatal(err)
	}
	screen, err := app.RenderJSON(ctx, settingsRoute, "{}")
	mustErrIf(t, err != nil || !strings.Contains(screen, `"10 seconds"`) || !strings.Contains(screen, `"40 MB"`), "settings with values outside the options = %s %v", screen, err)
}

func TestLiveScreensSettle(t *testing.T) {
	mustErr(t, capture.Attach(t.TempDir()))
	a := &app{settings: openStore("")}
	for _, route := range a.routes() {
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

func device(t *testing.T, session *capture.Session, captureRoot string) {
	t.Helper()
	info, _ := json.Marshal(capture.Info{Width: 1920, Height: 1080, Location: true, Motion: true, Acceleration: true, Clock: 1e9, Wall: time.Now()})
	capture.Event(session.ID(), "started", string(info))
	mustErr(t, os.WriteFile(filepath.Join(captureRoot, session.ID(), "segment-00001.mp4"), make([]byte, 2048), 0o600))
	capture.Event(session.ID(), "segment", `{"index":1,"start":1000000000,"end":61000000000}`)
}

func TestAutoStartLockAndClips(t *testing.T) {
	captureRoot := t.TempDir()
	mustErr(t, capture.Attach(captureRoot))
	dir := t.TempDir()
	saved := defaults()
	saved.AutoStart = true
	mustErr(t, openStore(dir).set(saved))
	app, err := New(dir)
	mustErr(t, err)
	ctx := context.Background()
	screen, err := app.RenderJSON(ctx, root, "{}")
	mustErr(t, err)
	session := capture.Current()
	mustErrIf(t, session == nil || session.State() != capture.Pending || !strings.Contains(screen, session.ID()), "opening the app must start recording: %s", screen)
	t.Cleanup(func() {
		session.Stop()
		capture.Event(session.ID(), "stopped", `{}`)
	})
	device(t, session, captureRoot)
	if _, err := app.RenderJSON(ctx, root, "{}"); err != nil || capture.Current() != session {
		t.Fatalf("a second render must not start again: %v", err)
	}
	screen, _ = app.RenderJSON(ctx, root, "{}")
	mustErrIf(t, !strings.Contains(screen, `"lock"`) || !strings.Contains(screen, "file 2"), "recording screen = %s", screen)
	capture.Event(session.ID(), "acceleration", `{"clock":62000000000,"x":25,"y":0,"z":0}`)
	screen, _ = app.RenderJSON(ctx, root, "{}")
	mustErrIf(t, !strings.Contains(screen, "after a 2.5 g impact") || !strings.Contains(screen, "1 locked clip"), "after impact = %s", screen)
	clips, err := app.RenderJSON(ctx, clipsRoute, "{}")
	mustErrIf(t, err != nil || !strings.Contains(clips, "Impact, 1m0s"), "clips = %s %v", clips, err)
	clipRoute := clipsRoute + "/" + session.ID() + "/1"
	if detail, err := app.RenderJSON(ctx, clipRoute, "{}"); err != nil || !strings.Contains(detail, "segment-00001.mp4") {
		t.Fatalf("clip = %s %v", detail, err)
	}
	if _, err := app.DispatchJSON(ctx, clipRoute, "unlock", "{}"); err != nil {
		t.Fatal(err)
	}
	if clips, _ := app.RenderJSON(ctx, clipsRoute, "{}"); !strings.Contains(clips, "No locked clips") {
		t.Fatalf("after unlock = %s", clips)
	}
	if _, err := app.DispatchJSON(ctx, root, "stop", "{}"); err != nil || session.State() != capture.Stopping {
		t.Fatalf("stop: %v %s", err, session.State())
	}
}

func TestTelemetryPeaksRequireCompleteInput(t *testing.T) {
	sample := "{\"location\":{},\"acceleration\":{}}\n"
	first, peak := telemetryPeaks(strings.NewReader(sample))
	mustErrIf(t, first == nil || peak == nil, "missing complete sample")
	first, peak = telemetryPeaks(strings.NewReader(sample + strings.Repeat("x", 128<<10)))
	mustErrIf(t, first != nil || peak != nil, "reported partial telemetry")
}
