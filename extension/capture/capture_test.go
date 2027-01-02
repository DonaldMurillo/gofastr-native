package capture

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/extension"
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

func reset(t *testing.T) string {
	t.Helper()
	hub.mu.Lock()
	previous := hub.current
	hub.current, hub.root = nil, ""
	hub.mu.Unlock()
	if previous != nil {
		previous.finish(Stopped, "test", "")
	}
	root := t.TempDir()
	mustErr(t, Attach(root))
	return root
}

func started(t *testing.T, session *Session) {
	t.Helper()
	info := Info{Width: 1280, Height: 720, Rotation: 90, Location: true, Motion: true, Clock: 5_000_000_000, Wall: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	payload, _ := json.Marshal(info)
	if directives := Event(session.ID(), "started", string(payload)); strings.Contains(directives, "stop") {
		t.Fatalf("started got directives %q", directives)
	}
	if session.State() != Running {
		t.Fatalf("state = %s, want running", session.State())
	}
	t.Cleanup(func() { session.finish(Stopped, "test", "") })
}

func TestConfigDefaultsAndValidation(t *testing.T) {
	mustErrf(t, (Config{Record: true}).Validate(), "zero values with Record must be valid")
	config := Config{Stream: true, Motion: true}.withDefaults()
	mustErrIf(t, config.Camera != Back || config.Width != 1280 || config.Height != 720 || config.FrameRate != 30 || config.Bitrate != 4_000_000 || config.MotionRate != 30,
		"defaults = %+v", config)
	for name, bad := range map[string]Config{
		"no destination": {},
		"camera":         {Record: true, Camera: "side"},
		"size":           {Record: true, Width: 8000, Height: 4000},
		"frame rate":     {Record: true, FrameRate: 240},
		"bitrate":        {Record: true, Bitrate: 10},
		"motion rate":    {Record: true, Motion: true, MotionRate: 500},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%s: accepted %+v", name, bad)
		}
		if _, err := Start(bad); err == nil {
			t.Errorf("%s: Start accepted %+v", name, bad)
		}
	}
}

func TestDefinitionHasNativeAndWebViewAdapters(t *testing.T) {
	definition := Definition()
	manifest := definition.Manifest
	mustErrIf(t, manifest.Name != Name || manifest.Kind != extension.ComponentKind || manifest.Android == nil, "manifest = %+v", manifest)
	mustErrIf(t, !manifest.HasIOS() || !manifest.HasWebView() || strings.Join(manifest.IOS.Bind, ",") != "capturebind", "capture adapter declarations = %+v", manifest)
	if got := strings.Join(manifest.WebView.Permissions, ","); got != "camera,geolocation" {
		t.Fatalf("WebView permissions = %s", got)
	}
	if _, err := definition.Assets.Open(manifest.WebView.Script); err != nil {
		t.Fatalf("WebView script is not embedded: %v", err)
	}
	if len(manifest.Android.Bind) != 1 || manifest.Android.Bind[0] != "capturebind" {
		t.Fatalf("bind = %v", manifest.Android.Bind)
	}
	registry, err := extension.New(definition)
	mustErr(t, err)
	definition.Manifest.IOS.Bind[0] = "other"
	registry.Definitions()[0].Manifest.IOS.Bind[0] = "changed"
	if got := registry.Definitions()[0].Manifest.IOS.Bind[0]; got != "capturebind" {
		t.Fatalf("registry exposed mutable iOS binding metadata: %q", got)
	}
	for _, source := range append(manifest.Android.Sources, manifest.IOS.Sources...) {
		if _, err := definition.Assets.Open(source); err != nil {
			t.Errorf("source %s is not embedded: %v", source, err)
		}
	}
}

func TestBlockCarriesActiveSessionOnly(t *testing.T) {
	reset(t)
	preview, err := Block("camera", View{Preview: true})
	mustErr(t, err)
	mustErrIf(t, preview.Payload != `{"preview":true,"camera":"back"}`, "preview payload = %s", preview.Payload)
	session, err := Start(Config{Record: true, Camera: Front, Location: true})
	mustErr(t, err)
	block, err := Block("camera", View{Session: session})
	mustErr(t, err)
	var wire wireView
	mustErr(t, json.Unmarshal([]byte(block.Payload), &wire))
	if wire.Session == nil || wire.Session.ID != session.ID() || wire.Camera != Front || !wire.Session.Config.Location || wire.Session.Config.Width != 1280 {
		t.Fatalf("session payload = %s", block.Payload)
	}
	mustErr(t, validate(block))
	session.Stop()
	ended, err := Block("camera", View{Session: session})
	mustErr(t, err)
	mustErrIf(t, strings.Contains(ended.Payload, "session"), "an ended session must not reach the device again: %s", ended.Payload)
	for name, bad := range map[string]extension.Component{
		"name":         {ID: "camera", Name: "other/v1", Payload: `{"camera":"back"}`},
		"destinations": {ID: "camera", Name: Name, Payload: `{"camera":"back"}`, Destinations: map[string]string{"x": "/x"}},
		"camera":       {ID: "camera", Name: Name, Payload: `{"camera":"up"}`},
		"session id":   {ID: "camera", Name: Name, Payload: `{"camera":"back","session":{"id":"../x","config":{"camera":"back","record":true}}}`},
		"config":       {ID: "camera", Name: Name, Payload: `{"camera":"back","session":{"id":"0123456789abcdef0123456789abcdef","config":{"camera":"back"}}}`},
	} {
		if err := validate(bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestStartReplacesPendingButNotRunning(t *testing.T) {
	reset(t)
	first, err := Start(Config{Record: true})
	mustErr(t, err)
	second, err := Start(Config{Record: true})
	mustErr(t, err)
	if first.State() != Stopped || first.Status().Reason != "replaced" || Current() != second {
		t.Fatalf("pending session was not replaced: %s %s", first.State(), first.Status().Reason)
	}
	mustErrIf(t, Event(first.ID(), "started", `{}`) != "stop", "the device must stop a replaced session")
	started(t, second)
	if _, err := Start(Config{Record: true}); err == nil {
		t.Fatal("Start replaced a running session")
	}
}

func TestRecordedSessionLifecycle(t *testing.T) {
	root := reset(t)
	version := Version()
	session, err := Start(Config{Record: true, Location: true, Motion: true})
	mustErr(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if next, err := Watch(ctx, version); err != nil || next == version {
		t.Fatalf("Watch after Start = %q, %v", next, err)
	}
	started(t, session)
	directory := filepath.Join(root, session.ID())
	if _, err := os.Stat(filepath.Join(directory, manifestFile)); err != nil {
		t.Fatalf("no manifest while running: %v", err)
	}
	Event(session.ID(), "location", `{"clock":6000000000,"time":"2026-01-02T03:04:06Z","provider":"gps","latitude":51.5,"longitude":-0.12,"accuracy":4.5,"altitude":11}`)
	Event(session.ID(), "orientation", `{"clock":6000000001,"azimuth":271.5,"heading":270.25,"pitch":-3,"roll":1.5,"quaternion":[0,0,0.7071,0.7071]}`)
	Event(session.ID(), "rotation", `{"clock":6000000002,"x":0.1,"y":0,"z":-0.2}`)
	Event(session.ID(), "orientation", `not json`)
	if directives := Event(session.ID(), "heartbeat", `{}`); directives != "" {
		t.Fatalf("heartbeat directives = %q", directives)
	}
	if directives := Sample(session.ID(), int(Video), 1, 6_000_000_000, []byte{0, 0, 0, 1, 0x65}); directives != "" {
		t.Fatalf("sample directives = %q", directives)
	}
	status := session.Status()
	mustErrIf(t, status.Location == nil || status.Location.Latitude != 51.5 || *status.Location.Altitude != 11, "location = %+v", status.Location)
	mustErrIf(t, status.Orientation == nil || status.Orientation.Azimuth != 271.5 || *status.Orientation.Heading != 270.25, "orientation = %+v", status.Orientation)
	mustErrIf(t, status.Frames != 1 || status.Bytes != 5, "frames %d bytes %d", status.Frames, status.Bytes)
	if got := status.Info.WallTime(6_000_000_000); !got.Equal(time.Date(2026, 1, 2, 3, 4, 6, 0, time.UTC)) {
		t.Fatalf("WallTime = %v", got)
	}
	session.Stop()
	if session.State() != Stopping {
		t.Fatalf("state after Stop = %s", session.State())
	}
	if directives := Event(session.ID(), "heartbeat", `{}`); directives != "stop" {
		t.Fatalf("directives while stopping = %q", directives)
	}
	mustErr(t, os.WriteFile(filepath.Join(directory, segmentFile(1, ".mp4")), []byte("mp4"), 0o600))
	Event(session.ID(), "segment", `{"index":1,"start":6000000000,"end":7000000000}`)
	Event(session.ID(), "stopped", `{"reason":"requested"}`)
	if session.State() != Stopped || session.Status().Reason != "requested" {
		t.Fatalf("final = %s %s", session.State(), session.Status().Reason)
	}
	file, err := os.Open(filepath.Join(directory, segmentFile(1, ".jsonl")))
	mustErr(t, err)
	var lines []Telemetry
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var sample Telemetry
		if err := json.Unmarshal(scanner.Bytes(), &sample); err != nil {
			t.Fatalf("sidecar line %q: %v", scanner.Text(), err)
		}
		lines = append(lines, sample)
	}
	mustErr(t, scanner.Err())
	file.Close()
	mustErrIf(t, len(lines) != 3 || lines[0].Location == nil || lines[1].Orientation == nil || lines[2].Rotation == nil || lines[2].Rotation.Z != -0.2, "sidecar = %+v", lines)
	recordings, err := Recordings()
	mustErrIf(t, err != nil || len(recordings) != 1, "Recordings = %v, %v", recordings, err)
	recording := recordings[0]
	mustErrIf(t, recording.ID != session.ID() || recording.State != Stopped || recording.Ended.IsZero() || recording.Info.Rotation != 90 || !recording.Complete(),
		"recording = %+v", recording)
	mustErrIf(t, len(recording.Segments) != 1 || recording.Segments[0].Bytes != 3 || recording.Segments[0].Duration() != time.Second || recording.Bytes() != 3,
		"segments = %+v", recording.Segments)
	mustErr(t, recording.Remove())
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Fatal("Remove left the directory")
	}
}

func TestRecordingsMarksOrphansAndRefusesActiveRemove(t *testing.T) {
	root := reset(t)
	session, err := Start(Config{Record: true})
	mustErr(t, err)
	started(t, session)
	recordings, err := Recordings()
	mustErrIf(t, err != nil || len(recordings) != 1 || recordings[0].State != Running, "Recordings = %+v, %v", recordings, err)
	if err := recordings[0].Remove(); err == nil {
		t.Fatal("removed an active recording")
	}
	hub.mu.Lock()
	hub.current = nil
	hub.mu.Unlock()
	recordings, err = Recordings()
	mustErrIf(t, err != nil || len(recordings) != 1 || recordings[0].State != Stopped || recordings[0].Reason != "interrupted", "orphan = %+v, %v", recordings, err)
	mustErr(t, os.MkdirAll(filepath.Join(root, "not-a-session"), 0o700))
	if recordings, _ := Recordings(); len(recordings) != 1 {
		t.Fatalf("listed a foreign directory: %+v", recordings)
	}
}

func TestDeviceFailureAndUnknownSessions(t *testing.T) {
	reset(t)
	mustErrIf(t, Event("0123456789abcdef0123456789abcdef", "location", `{}`) != "stop", "unknown session must be told to stop")
	mustErrIf(t, Sample("0123456789abcdef0123456789abcdef", 0, 1, 0, nil) != "stop", "unknown session sample must be told to stop")
	session, err := Start(Config{Record: true})
	mustErr(t, err)
	Event(session.ID(), "failed", `{"reason":"denied","message":"Camera permission was denied."}`)
	status := session.Status()
	mustErrIf(t, status.State != Failed || status.Reason != "denied" || status.Message == "", "status = %+v", status)
	other, _ := Start(Config{Record: true})
	Event(other.ID(), "started", `not json`)
	if other.State() != Failed || other.Status().Reason != "protocol" {
		t.Fatalf("garbled start = %s %s", other.State(), other.Status().Reason)
	}
	if err := Attach("relative/dir"); err == nil {
		t.Fatal("Attach accepted a relative root")
	}
}

func TestDirectives(t *testing.T) {
	reset(t)
	session, _ := Start(Config{Stream: true})
	started(t, session)
	session.RequestKeyframe()
	session.SetBitrate(2_000_000)
	session.SetBitrate(1)
	if got := Event(session.ID(), "heartbeat", ""); got != "keyframe,bitrate:2000000" {
		t.Fatalf("directives = %q", got)
	}
	if got := Event(session.ID(), "heartbeat", ""); got != "" {
		t.Fatalf("directives repeat: %q", got)
	}
}

type recordingSink struct {
	mu        sync.Mutex
	media     []Media
	telemetry []Telemetry
	closed    bool
	block     chan struct{}
	fail      error
}

func (s *recordingSink) WriteMedia(media Media) error {
	if s.block != nil {
		<-s.block
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	s.media = append(s.media, media)
	return nil
}

func (s *recordingSink) WriteTelemetry(sample Telemetry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.telemetry = append(s.telemetry, sample)
	return nil
}

func (s *recordingSink) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}

func TestSinksStartAtKeyframeAndCloseWithSession(t *testing.T) {
	reset(t)
	session, _ := Start(Config{Stream: true, Motion: true})
	started(t, session)
	sink := &recordingSink{}
	mustErr(t, session.AddSink(sink))
	if got := Event(session.ID(), "heartbeat", ""); got != "keyframe" {
		t.Fatalf("a new sink must request a keyframe, got %q", got)
	}
	Sample(session.ID(), int(Video), 0, 1, []byte{1})
	Sample(session.ID(), int(Video), 1, 2, []byte{2})
	Sample(session.ID(), int(Audio), 0, 3, []byte{3})
	Sample(session.ID(), int(Video), 0, 4, []byte{4})
	Sample(session.ID(), 9, 0, 5, []byte{5})
	Event(session.ID(), "orientation", `{"clock":6,"azimuth":10,"pitch":0,"roll":0,"quaternion":[0,0,0,1]}`)
	session.Stop()
	Event(session.ID(), "stopped", `{}`)
	sink.mu.Lock()
	defer sink.mu.Unlock()
	mustErrIf(t, !sink.closed, "sink not closed when the session ended")
	mustErrIf(t, len(sink.media) != 3 || sink.media[0].Clock != 2 || !sink.media[0].Key || sink.media[0].Codec != "h264" || sink.media[1].Codec != "opus" || sink.media[2].Key,
		"media = %+v", sink.media)
	mustErrIf(t, len(sink.telemetry) != 1 || sink.telemetry[0].Orientation.Azimuth != 10, "telemetry = %+v", sink.telemetry)
	if err := session.AddSink(&recordingSink{}); err == nil {
		t.Fatal("AddSink accepted an ended session")
	}
}

func TestSlowSinkDropsUntilKeyframe(t *testing.T) {
	reset(t)
	session, _ := Start(Config{Stream: true})
	started(t, session)
	Event(session.ID(), "heartbeat", "")
	sink := &recordingSink{block: make(chan struct{})}
	mustErr(t, session.AddSink(sink))
	Event(session.ID(), "heartbeat", "")
	Sample(session.ID(), int(Video), 1, 0, []byte{0})
	defer func() {
		select {
		case <-sink.block:
		default:
			close(sink.block)
		}
	}()
	requested := false
	for i := 1; i <= sinkQueueLength+10; i++ {
		if strings.Contains(Sample(session.ID(), int(Video), 0, int64(i), []byte{1}), "keyframe") {
			requested = true
		}
	}
	mustErrIf(t, session.Status().Dropped == 0, "overflow was not counted")
	mustErrIf(t, !requested, "overflow must request a keyframe")
	Sample(session.ID(), int(Video), 0, 9999, []byte{2})
	close(sink.block)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sink.mu.Lock()
		n := len(sink.media)
		sink.mu.Unlock()
		if n == sinkQueueLength+1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	Sample(session.ID(), int(Video), 1, 10000, []byte{3})
	session.Stop()
	Event(session.ID(), "stopped", `{}`)
	sink.mu.Lock()
	defer sink.mu.Unlock()
	last := sink.media[len(sink.media)-1]
	mustErrIf(t, last.Clock != 10000 || !last.Key, "after overflow the sink resumes at a keyframe, got %+v", last)
	for _, media := range sink.media {
		mustErrIf(t, media.Clock == 9999, "a delta frame reached the sink before the recovery keyframe")
	}
}

func TestFailingSinkIsDetached(t *testing.T) {
	reset(t)
	session, _ := Start(Config{Stream: true})
	started(t, session)
	sink := &recordingSink{fail: errors.New("peer gone")}
	mustErr(t, session.AddSink(sink))
	Sample(session.ID(), int(Video), 1, 1, []byte{1})
	deadline := time.Now().Add(2 * time.Second)
	for session.Status().SinkError == "" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if session.Status().SinkError != "peer gone" {
		t.Fatalf("sink error = %q", session.Status().SinkError)
	}
	sink.mu.Lock()
	closed := sink.closed
	sink.mu.Unlock()
	mustErrIf(t, !closed, "failed sink not closed")
	mustErrIf(t, session.State() != Running, "a failed sink must not end the session")
}

func TestWatchHonorsCancellation(t *testing.T) {
	reset(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Watch(ctx, Version()); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestStuckSinkDoesNotHoldTheDevice(t *testing.T) {
	reset(t)
	previous := sinkCloseTimeout
	sinkCloseTimeout = 50 * time.Millisecond
	defer func() { sinkCloseTimeout = previous }()
	session, _ := Start(Config{Stream: true})
	started(t, session)
	sink := &recordingSink{block: make(chan struct{})}
	defer close(sink.block)
	mustErr(t, session.AddSink(sink))
	Sample(session.ID(), int(Video), 1, 1, []byte{1})
	done := make(chan struct{})
	go func() {
		Event(session.ID(), "stopped", `{}`)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a stuck sink held the device's stopped report")
	}
	if session.State() != Stopped {
		t.Fatalf("state = %s", session.State())
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		sink.mu.Lock()
		closed := sink.closed
		sink.mu.Unlock()
		if closed {
			break
		}
		mustErrIf(t, time.Now().After(deadline), "a stuck sink was never closed")
		time.Sleep(5 * time.Millisecond)
	}
}

func TestFinishKeepsTheSessionActiveUntilFilesClose(t *testing.T) {
	reset(t)
	previous := sinkCloseTimeout
	sinkCloseTimeout = 200 * time.Millisecond
	defer func() { sinkCloseTimeout = previous }()
	session, _ := Start(Config{Stream: true, Record: true})
	started(t, session)
	sink := &recordingSink{block: make(chan struct{})}
	defer close(sink.block)
	mustErr(t, session.AddSink(sink))
	Sample(session.ID(), int(Video), 1, 1, []byte{1})
	reported := make(chan struct{})
	go func() {
		Event(session.ID(), "stopped", `{}`)
		close(reported)
	}()
	time.Sleep(50 * time.Millisecond)
	if state := session.State(); state != Stopping {
		t.Fatalf("while sinks close, state = %s", state)
	}
	if _, err := Start(Config{Record: true}); err == nil {
		t.Fatal("a new session replaced one still closing its files")
	}
	if err := (Recording{ID: session.ID(), dir: session.directory()}).Remove(); err == nil {
		t.Fatal("removed a recording still closing its files")
	}
	<-reported
}

func TestFinishPublishesFinalManifestBeforeStopped(t *testing.T) {
	for _, withSegment := range []bool{false, true} {
		name := "empty"
		if withSegment {
			name = "recorded"
		}
		t.Run(name, func(t *testing.T) {
			reset(t)
			session, err := Start(Config{Record: true})
			mustErr(t, err)
			started(t, session)
			if withSegment {
				writeSegment(t, session, 1, 100)
			}
			session.Stop()
			session.writeManifest()
			store.Lock()
			var unlock sync.Once
			release := func() { unlock.Do(store.Unlock) }
			done := make(chan struct{})
			go func() {
				Event(session.ID(), "stopped", `{"reason":"requested"}`)
				close(done)
			}()
			defer func() { release(); <-done }()
			timer := time.NewTimer(100 * time.Millisecond)
			defer timer.Stop()
		waiting:
			for {
				if status := session.Status(); status.State != Stopping {
					recordings, err := Recordings()
					t.Fatalf("while the manifest writer is blocked: status = %+v, recordings = %+v, %v", status, recordings, err)
				}
				select {
				case <-timer.C:
					break waiting
				default:
					runtime.Gosched()
				}
			}
			release()
			<-done
			status := session.Status()
			recordings, err := Recordings()
			mustErrIf(t, status.State != Stopped || err != nil || len(recordings) != 1, "status = %+v, recordings = %+v, %v", status, recordings, err)
			recording := recordings[0]
			mustErrIf(t, recording.State != status.State || recording.Reason != "requested" || recording.Ended.IsZero() || recording.Complete() != withSegment,
				"stopped before the manifest was finalized: %+v", recording)
		})
	}
}

func TestFinishReportsFinalManifestFailure(t *testing.T) {
	reset(t)
	session, err := Start(Config{Record: true})
	mustErr(t, err)
	started(t, session)
	writeSegment(t, session, 1, 100)
	mustErr(t, os.Mkdir(filepath.Join(session.directory(), manifestFile+".tmp"), 0o700))
	Event(session.ID(), "stopped", `{"reason":"requested"}`)
	if status := session.Status(); status.State != Failed || status.Reason != "storage" || status.Message == "" {
		t.Fatalf("manifest write failure was published as a successful stop: %+v", status)
	}
}

func TestHeartbeatReportsRecordedVideoAndRefreshes(t *testing.T) {
	reset(t)
	session, err := Start(Config{Record: true})
	mustErr(t, err)
	started(t, session)
	session.mu.Lock()
	session.lastTick = time.Time{}
	session.mu.Unlock()
	before := Version()
	Event(session.ID(), "heartbeat", `{"frames":90,"bytes":450000}`)
	if status := session.Status(); status.Frames != 90 || status.Bytes != 450000 {
		t.Fatalf("frames, bytes = %d, %d", status.Frames, status.Bytes)
	}
	mustErrIf(t, Version() == before, "a heartbeat must refresh watching screens")
	Sample(session.ID(), int(Video), 1, 1, make([]byte, 10))
	Event(session.ID(), "heartbeat", `{}`)
	if status := session.Status(); status.Frames != 91 || status.Bytes != 450010 {
		t.Fatalf("after a sample: frames, bytes = %d, %d", status.Frames, status.Bytes)
	}
}

func TestVideoSamplesRefreshWatchingScreens(t *testing.T) {
	reset(t)
	session, err := Start(Config{Stream: true})
	mustErr(t, err)
	defer session.Stop()
	started(t, session)
	session.mu.Lock()
	session.lastTick = time.Time{}
	session.mu.Unlock()
	before := Version()
	Sample(session.ID(), int(Video), 1, 1, make([]byte, 10))
	after := Version()
	mustErrIf(t, after == before, "a video sample must refresh watching screens when no telemetry arrives")
	Sample(session.ID(), int(Video), 0, 2, make([]byte, 10))
	mustErrIf(t, Version() != after, "samples must refresh watching screens at most once a second")
}

const iosStarted = `{"width":720,"height":1280,"audio":true,"location":true,"clock":5,"wall":"2026-01-02T00:00:00Z"}`

func TestIOSCaptureSettlesFinalSegmentAndReleasesSession(t *testing.T) {
	root := reset(t)
	session, err := Start(Config{Record: true, Audio: true, Location: true})
	mustErr(t, err)
	id := session.ID()
	mustErrIf(t, !IOSPending(id) || IOSRecordingPath(id) != "", "authorization must precede granting a recording path")
	IOSEvent(id, "started", iosStarted)
	path := IOSRecordingPath(id)
	mustErrIf(t, path != filepath.Join(root, id, "segment-00001.mp4") || IOSPending(id), "running session output = %q", path)
	mustErr(t, os.WriteFile(path, []byte("finished writer fixture"), 0o600))
	IOSEvent(id, "location", `{"clock":6,"time":"2026-01-02T00:00:00Z","provider":"corelocation","accuracy":2}`)
	IOSEvent(id, "heartbeat", `{"frames":10,"bytes":23}`)
	session.Stop()
	session.Stop()
	if session.State() != Stopping || !strings.Contains(IOSEvent(id, "heartbeat", ""), "stop") || IOSRecordingPath(id) != "" {
		t.Fatalf("stop was not carried to the recorder: %+v", session.Status())
	}
	IOSEvent(id, "segment", `{"index":1,"start":5,"end":9,"final":true}`)
	IOSEvent(id, "stopped", `{"reason":"requested"}`)
	recordings, err := Recordings()
	mustErrIf(t, err != nil || len(recordings) != 1 || !recordings[0].Complete() || len(recordings[0].Segments) != 1, "recordings = %+v, error = %v", recordings, err)
	status := session.Status()
	mustErrIf(t, status.State != Stopped || !status.Info.Audio || !status.Info.Location || status.Info.Motion || status.Frames != 10, "status = %+v", status)
	telemetry, err := os.ReadFile(filepath.Join(root, id, "segment-00001.jsonl"))
	mustErrIf(t, err != nil || !strings.Contains(string(telemetry), "corelocation"), "telemetry = %s, error = %v", telemetry, err)
	if _, err := os.Stat(filepath.Join(root, id, "segment-00002.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("final segment opened another sidecar: %v", err)
	}
	if next, err := Start(Config{Record: true}); err != nil || !IOSPending(next.ID()) || IOSPending(id) {
		t.Fatalf("new start = %v, %v", next, err)
	} else {
		next.Stop()
	}
}

func TestIOSCaptureDeviceEndedFinalSegmentClosesSidecar(t *testing.T) {
	root := reset(t)
	session, err := Start(Config{Record: true})
	mustErr(t, err)
	t.Cleanup(func() { session.finish(Stopped, "test", "") })
	id := session.ID()
	IOSEvent(id, "started", iosStarted)
	if session.State() != Running {
		t.Fatalf("state = %s, want running", session.State())
	}
	mustErr(t, os.WriteFile(IOSRecordingPath(id), []byte("finished writer fixture"), 0o600))
	IOSEvent(id, "segment", `{"index":1,"start":5,"end":9,"final":true}`)
	IOSEvent(id, "stopped", `{"reason":"limit"}`)
	if status := session.Status(); status.State != Stopped || status.Reason != "limit" {
		t.Fatalf("device stop did not settle: %+v", status)
	}
	if _, err := os.Stat(filepath.Join(root, id, "segment-00002.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("final segment opened another sidecar: %v", err)
	}
	recordings, err := Recordings()
	mustErrIf(t, err != nil || len(recordings) != 1 || !recordings[0].Complete() || len(recordings[0].Segments) != 1 || recordings[0].Segments[0].Index != 1,
		"recordings = %+v, error = %v", recordings, err)
}

func TestIOSCaptureDiscardsPartialAndIgnoresCancelledStart(t *testing.T) {
	root := reset(t)
	cancelled, err := Start(Config{Record: true})
	mustErr(t, err)
	cancelled.Stop()
	cancelled.Stop()
	mustErrIf(t, IOSPending(cancelled.ID()) || !strings.Contains(IOSEvent(cancelled.ID(), "started", iosStarted), "stop"), "late permission/start escaped cancellation")
	if _, err := os.Stat(filepath.Join(root, cancelled.ID())); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled authorization acquired storage: %v", err)
	}
	for _, config := range []Config{
		{Record: true, Stream: true},
		{Record: true, Segment: 5 * time.Second},
		{Record: true, Impact: 2},
		{Record: true},
	} {
		session, err := Start(config)
		mustErr(t, err)
		id := session.ID()
		IOSEvent(id, "started", iosStarted)
		path := IOSRecordingPath(id)
		if config.Stream || config.Segment != 0 || config.Impact != 0 {
			mustErrIf(t, path != "", "unsupported mode acquired an output path: %+v", config)
		} else if err := os.WriteFile(path, []byte("partial"), 0o600); err != nil {
			t.Fatal(err)
		}
		IOSEvent(id, "segment", `{"index":1,"failed":true,"final":true}`)
		IOSEvent(id, "stopped", `{"reason":"interrupted"}`)
		if session.Status().Reason != "interrupted" {
			t.Fatalf("session did not settle as interrupted: %+v", session.Status())
		}
		if _, err := os.Stat(filepath.Join(root, id)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("partial recording remained in private storage: %v", err)
		}
	}
}

func TestIOSCaptureSwiftContract(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS Swift")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("Swift toolchain unavailable")
	}
	directory := t.TempDir()
	main := filepath.Join(directory, "main.swift")
	binary := filepath.Join(directory, "capture-checks")
	mustErr(t, os.WriteFile(main, []byte(iosCaptureSwiftChecks), 0o600))
	if output, err := exec.Command("xcrun", "--sdk", "macosx", "swiftc", "-o", binary, "GofastrCaptureState.swift", main).CombinedOutput(); err != nil {
		t.Fatalf("compile Swift capture checks: %v\n%s", err, output)
	}
	if output, err := exec.Command(binary).CombinedOutput(); err != nil {
		t.Fatalf("Swift capture checks: %v\n%s", err, output)
	}
}

const iosCaptureSwiftChecks = `
import Foundation

func request(_ modes: String) throws -> IOSCaptureRequest.Run {
    let json = """
        {"preview":true,"session":{"id":"abcdefghijklmnopqrstuv0000000000","config":{
            "camera":"back","width":1280,"height":720,"frameRate":30,"bitrate":4000000,\(modes)
        }}}
        """
    return try JSONDecoder().decode(IOSCaptureRequest.self, from: Data(json.utf8)).session!
}

let local = try request(#""record":true,"audio":true,"location":true"#)
precondition(local.config.canRecord && !local.validID)
for modes in [#""stream":true"#, #""record":true,"stream":true"#,
              #""record":true,"segment":5000000000"#, #""record":true,"impact":2"#] {
    let invalid = try request(modes)
    precondition(!invalid.config.canRecord)
}
let frontOnly = IOSCaptureCapabilities(back: false, front: true, audio: false, location: true)
precondition(frontOnly.operations == ["record", "front-camera", "location"])
precondition(frontOnly.hasCamera(.front) && !frontOnly.hasCamera(.back))
precondition(IOSCaptureCapabilities(back: false, front: false, audio: true, location: true).operations.isEmpty)

var cancelled = IOSCaptureLifetime()
precondition(!cancelled.begin(sceneActive: false, pending: true))
precondition(cancelled.phase == .authorizing)
precondition(cancelled.stop() && !cancelled.stop())
precondition(!cancelled.begin(sceneActive: true, pending: true))
precondition(cancelled.settle() && !cancelled.settle())

var interrupted = IOSCaptureLifetime()
precondition(!interrupted.begin(sceneActive: true, pending: false))
precondition(interrupted.begin(sceneActive: true, pending: true))
precondition(!interrupted.begin(sceneActive: true, pending: true))
precondition(interrupted.stop() && interrupted.settle())

precondition(!IOSCaptureLimits.reached(elapsed: 10, written: 10))
precondition(IOSCaptureLimits.reached(elapsed: IOSCaptureLimits.duration, written: 0))
precondition(IOSCaptureLimits.reached(elapsed: 0, written: IOSCaptureLimits.bytes))
var eventNames: [String] = []
let bridge = IOSCaptureBridge(pending: { _ in true }, path: { _ in nil }, event: { id, event, body in
    precondition(id == "run")
    precondition((try? JSONSerialization.jsonObject(with: Data(body.utf8))) != nil)
    eventNames.append(event)
    return "segment,stop"
})
precondition(bridge.send("run", "heartbeat", ["frames": 3]))
precondition(eventNames == ["heartbeat"])
`

func TestSegmentImpactAndBudgetValidation(t *testing.T) {
	config := Config{Record: true, Impact: 2}.withDefaults()
	mustErrIf(t, !config.Acceleration || config.MotionRate != 30, "Impact must turn on acceleration at the default rate: %+v", config)
	for name, bad := range map[string]Config{
		"impact":  {Record: true, Impact: 0.1},
		"segment": {Record: true, Segment: time.Second},
		"long":    {Record: true, Segment: 2 * time.Hour},
		"budget":  {Record: true, Budget: -1},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%s: accepted %+v", name, bad)
		}
	}
	mustErr(t, (Config{Record: true, Segment: time.Minute, Budget: 1 << 30, Impact: 2.5}).Validate())
}

func writeSegment(t *testing.T, session *Session, index, size int) {
	t.Helper()
	path := filepath.Join(session.directory(), segmentFile(index, ".mp4"))
	mustErr(t, os.WriteFile(path, make([]byte, size), 0o600))
	start := int64(index) * 10_000_000_000
	payload, _ := json.Marshal(map[string]int64{"index": int64(index), "start": start, "end": start + 9_000_000_000})
	Event(session.ID(), "segment", string(payload))
}

func indexes(segments []Segment) []int {
	var out []int
	for _, segment := range segments {
		out = append(out, segment.Index)
	}
	return out
}

func manifest(t *testing.T, session *Session) Recording {
	t.Helper()
	recording, err := readRecording(session.directory())
	mustErr(t, err)
	return recording
}

func TestDeviceSegmentsLockAndLoop(t *testing.T) {
	reset(t)
	session, err := Start(Config{Record: true, Segment: 5 * time.Second, Budget: 2500, Impact: 2})
	mustErr(t, err)
	started(t, session)
	if got := session.Status().Segment; got != 1 {
		t.Fatalf("segment = %d", got)
	}
	if directives := Event(session.ID(), "heartbeat", `{}`); directives != "" {
		t.Fatalf("early heartbeat = %q", directives)
	}
	session.mu.Lock()
	session.segmentStarted = time.Now().Add(-6 * time.Second)
	session.mu.Unlock()
	if directives := Event(session.ID(), "heartbeat", `{}`); directives != "segment" {
		t.Fatalf("due heartbeat = %q", directives)
	}
	if directives := Event(session.ID(), "heartbeat", `{}`); directives != "" {
		t.Fatalf("a pending cut must not repeat: %q", directives)
	}
	writeSegment(t, session, 1, 1000)
	Event(session.ID(), "location", `{"clock":15000000000,"latitude":1,"longitude":2,"accuracy":3}`)
	if content, err := os.ReadFile(filepath.Join(session.directory(), segmentFile(2, ".jsonl"))); err != nil || !strings.Contains(string(content), `"latitude":1`) {
		t.Fatalf("telemetry after a cut goes to the next sidecar: %q %v", content, err)
	}
	writeSegment(t, session, 2, 1000)
	writeSegment(t, session, 3, 1000)
	if got := indexes(segmentsOf(session)); !slices.Equal(got, []int{2, 3}) {
		t.Fatalf("after the budget: %v", got)
	}
	if _, err := os.Stat(filepath.Join(session.directory(), segmentFile(1, ".mp4"))); !os.IsNotExist(err) {
		t.Fatal("loop recording left the oldest segment's file")
	}
	if _, err := os.Stat(filepath.Join(session.directory(), segmentFile(1, ".jsonl"))); !os.IsNotExist(err) {
		t.Fatal("loop recording left the oldest segment's sidecar")
	}
	if directives := Event(session.ID(), "acceleration", `{"clock":41000000000,"x":0,"y":25,"z":0}`); directives != "segment" {
		t.Fatalf("an impact must cut the current segment: %q", directives)
	}
	status := session.Status()
	mustErrIf(t, status.Impact == nil || status.Impact.Y != 25 || status.LockReason != LockImpact || status.Locked.IsZero(), "status after impact = %+v", status)
	if got := manifest(t, session).Segments; got[1].Index != 3 || got[1].Lock != LockImpact || got[0].Locked() {
		t.Fatalf("finished segments after impact = %+v", got)
	}
	if directives := Event(session.ID(), "acceleration", `{"clock":41100000000,"x":0,"y":30,"z":0}`); directives != "" {
		t.Fatalf("second impact = %q", directives)
	}
	if directives := Event(session.ID(), "acceleration", `{"clock":41200000000,"x":0,"y":5,"z":0}`); directives != "" {
		t.Fatalf("half a g = %q", directives)
	}
	writeSegment(t, session, 4, 1000)
	writeSegment(t, session, 5, 1000)
	writeSegment(t, session, 6, 1000)
	writeSegment(t, session, 7, 1000)
	recording := manifest(t, session)
	if got := indexes(recording.Segments); !slices.Equal(got, []int{3, 4, 5, 6, 7}) {
		t.Fatalf("segments = %v", got)
	}
	for _, segment := range recording.Segments {
		mustErrIf(t, segment.Locked() != (segment.Index <= 5), "segment %d lock %q", segment.Index, segment.Lock)
	}
	Event(session.ID(), "lock", `{"reason":""}`)
	if status := session.Status(); status.LockReason != LockManual {
		t.Fatalf("manual lock = %+v", status)
	}
	if got := manifest(t, session).Segments; !got[len(got)-1].Locked() {
		t.Fatalf("manual lock must lock the previous segment: %+v", got)
	}
	recordings, err := Recordings()
	if err != nil || len(recordings) != 1 {
		t.Fatal(recordings, err)
	}
	mustErr(t, recordings[0].Lock(3, ""))
	if err := recordings[0].Lock(99, LockManual); err == nil {
		t.Fatal("locked a segment that does not exist")
	}
	if got := segmentsOf(session)[0]; got.Index != 3 || got.Locked() {
		t.Fatalf("unlock while running = %+v", got)
	}
	session.Stop()
	Event(session.ID(), "stopped", `{"reason":"requested"}`)
	recordings, err = Recordings()
	if err != nil || len(recordings) != 1 || !recordings[0].Complete() {
		t.Fatal(recordings, err)
	}
	mustErr(t, recordings[0].RemoveSegment(4))
	if got := indexes(manifest(t, session).Segments); slices.Contains(got, 4) {
		t.Fatalf("RemoveSegment kept 4: %v", got)
	}
}

func oldRecording(t *testing.T, root, id string, started time.Time, locks ...string) {
	t.Helper()
	dir := filepath.Join(root, id)
	mustErr(t, os.MkdirAll(dir, 0o700))
	recording := Recording{ID: id, Config: Config{Record: true}, Started: started, Ended: started.Add(time.Minute), State: Stopped}
	for i, lock := range locks {
		recording.Segments = append(recording.Segments, Segment{Index: i + 1, Bytes: 100, Lock: lock})
		mustErr(t, os.WriteFile(filepath.Join(dir, segmentFile(i+1, ".mp4")), make([]byte, 100), 0o600))
	}
	mustErr(t, saveManifest(dir, recording, nil))
}

func TestBudgetDeletesTheOldestRecordingsFirst(t *testing.T) {
	root := reset(t)
	week := time.Now().Add(-7 * 24 * time.Hour)
	const unlockedOnly, mixed = "0123456789abcdef0123456789abcd01", "0123456789abcdef0123456789abcd02"
	oldRecording(t, root, unlockedOnly, week, "", "")
	oldRecording(t, root, mixed, week.Add(time.Hour), "", LockImpact, "")
	session, err := Start(Config{Record: true, Segment: time.Minute, Budget: 250})
	mustErr(t, err)
	started(t, session)
	if _, err := os.Stat(filepath.Join(root, unlockedOnly)); !os.IsNotExist(err) {
		t.Fatal("an emptied recording must be removed")
	}
	recordings, err := Recordings()
	if err != nil || len(recordings) != 2 {
		t.Fatal(recordings, err)
	}
	if got := indexes(recordings[1].Segments); recordings[1].ID != mixed || !slices.Equal(got, []int{1, 2, 3}) {
		t.Fatalf("mixed recording = %s %v", recordings[1].ID, got)
	}
	writeSegment(t, session, 1, 100)
	writeSegment(t, session, 2, 100)
	recordings, _ = Recordings()
	if got := indexes(recordings[1].Segments); !slices.Equal(got, []int{2}) {
		t.Fatalf("mixed recording = %v", got)
	}
	if got := indexes(recordings[0].Segments); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("session = %v", got)
	}
}

func TestAttachSettlesInterruptedRecordings(t *testing.T) {
	root := reset(t)
	const killed, empty = "0123456789abcdef0123456789abcd03", "0123456789abcdef0123456789abcd04"
	oldRecording(t, root, killed, time.Now().Add(-time.Hour), "", LockImpact)
	oldRecording(t, root, empty, time.Now().Add(-2*time.Hour))
	for _, id := range []string{killed, empty} {
		dir := filepath.Join(root, id)
		recording, err := readRecording(dir)
		mustErr(t, err)
		recording.State, recording.Ended = Running, time.Time{}
		mustErr(t, saveManifest(dir, recording, nil))
		next := len(recording.Segments) + 1
		for _, extension := range []string{".mp4", ".jsonl"} {
			mustErr(t, os.WriteFile(filepath.Join(dir, segmentFile(next, extension)), []byte("partial"), 0o600))
		}
	}
	mustErr(t, Attach(root))
	if _, err := os.Stat(filepath.Join(root, empty)); !os.IsNotExist(err) {
		t.Fatal("an interrupted recording with no finished segment must go")
	}
	dir := filepath.Join(root, killed)
	for _, extension := range []string{".mp4", ".jsonl"} {
		if _, err := os.Stat(filepath.Join(dir, segmentFile(3, extension))); !os.IsNotExist(err) {
			t.Fatalf("the unfinished %s stayed", extension)
		}
	}
	recording, err := readRecording(dir)
	mustErr(t, err)
	mustErrIf(t, recording.State != Stopped || recording.Reason != "interrupted" || recording.Ended.IsZero() || !slices.Equal(indexes(recording.Segments), []int{1, 2}),
		"settled recording = %+v", recording)
	if !recording.Complete() || recording.Segments[1].Lock != LockImpact {
		t.Fatalf("finished segments and locks must survive: %+v", recording.Segments)
	}
}

func TestGoRecorderCutsAtKeyframes(t *testing.T) {
	reset(t)
	session, err := Start(Config{Record: true, Segment: 5 * time.Second})
	mustErr(t, err)
	const second = int64(1e9)
	code, _ := post(t, report(t, session.ID(), event("started", map[string]any{"width": 64, "height": 48, "clock": 0, "wall": "2026-01-02T03:04:05Z", "recorder": "go"})))
	if code != 200 {
		t.Fatal(code)
	}
	frames := tinyH264(t)
	for _, step := range []struct {
		frame      int
		key        bool
		clock      int64
		directives string
	}{
		{0, true, 0, ""},
		{1, false, 1 * second, ""},
		{1, false, 5*second + second/2, "keyframe"},
		{2, true, 6 * second, ""},
		{3, false, 7 * second, ""},
	} {
		if got := Sample(session.ID(), int(Video), map[bool]int{true: 1}[step.key], step.clock, frames[step.frame]); got != step.directives {
			t.Fatalf("frame at %v: directives %q, want %q", time.Duration(step.clock), got, step.directives)
		}
	}
	Event(session.ID(), "location", `{"clock":7000000000,"latitude":1,"longitude":2,"accuracy":3}`)
	session.Stop()
	Event(session.ID(), "stopped", `{"reason":"requested"}`)
	recordings, err := Recordings()
	mustErrIf(t, err != nil || len(recordings) != 1 || len(recordings[0].Segments) != 2, "recordings = %+v, %v", recordings, err)
	first, second2 := recordings[0].Segments[0], recordings[0].Segments[1]
	if first.Start != 0 || first.End != 5*second+second/2 || second2.Start != 6*second || second2.End != 7*second {
		t.Fatalf("segments = %+v", recordings[0].Segments)
	}
	for _, segment := range recordings[0].Segments {
		file, err := segment.OpenVideo()
		mustErr(t, err)
		info, _ := file.Stat()
		content := make([]byte, info.Size())
		file.Read(content)
		file.Close()
		if boxes := mp4Boxes(t, content); len(boxes["moov/trak"]) != 1 {
			t.Fatalf("segment %d boxes %v", segment.Index, keys(boxes))
		}
	}
	telemetry, err := second2.OpenTelemetry()
	mustErr(t, err)
	defer telemetry.Close()
	if info, _ := telemetry.Stat(); info.Size() == 0 {
		t.Fatal("telemetry after the cut must go to the second segment")
	}
}

func finishedFile() []byte {
	mvhd := fullBox("mvhd", 0, 0, u32(0), u32(0), u32(1000), u32(9000))
	return append(box("ftyp", []byte("isom")), box("moov", mvhd)...)
}

func TestRecoveryKeepsFinishedUnlistedSegments(t *testing.T) {
	root := reset(t)
	const killed = "0123456789abcdef0123456789abcd05"
	oldRecording(t, root, killed, time.Now().Add(-time.Hour), "", "")
	dir := filepath.Join(root, killed)
	recording, err := readRecording(dir)
	mustErr(t, err)
	recording.State, recording.Ended = Running, time.Time{}
	mustErr(t, saveManifest(dir, recording, map[int]string{3: LockImpact, 4: LockImpact}))
	for name, content := range map[string][]byte{
		segmentFile(3, ".mp4"): finishedFile(), segmentFile(3, ".jsonl"): []byte("{}\n"),
		segmentFile(4, ".mp4"): append(box("ftyp", []byte("isom")), u32(1)...), segmentFile(4, ".jsonl"): []byte("{}\n"),
	} {
		mustErr(t, os.WriteFile(filepath.Join(dir, name), content, 0o600))
	}
	mustErr(t, Attach(root))
	recording, err = readRecording(dir)
	mustErr(t, err)
	if got := indexes(recording.Segments); !slices.Equal(got, []int{1, 2, 3}) {
		t.Fatalf("segments = %v", got)
	}
	adopted := recording.Segments[2]
	mustErrIf(t, adopted.Lock != LockImpact || adopted.Duration() != 9*time.Second || adopted.Start != recording.Segments[1].End, "adopted segment = %+v", adopted)
	for _, name := range []string{segmentFile(4, ".mp4"), segmentFile(4, ".jsonl")} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("the unfinished %s stayed", name)
		}
	}
}

func TestFailedDeviceSegmentKeepsCutting(t *testing.T) {
	reset(t)
	session, err := Start(Config{Record: true, Segment: 5 * time.Second})
	mustErr(t, err)
	started(t, session)
	due := func() string {
		session.mu.Lock()
		session.segmentStarted = time.Now().Add(-6 * time.Second)
		session.mu.Unlock()
		return Event(session.ID(), "heartbeat", `{}`)
	}
	if got := due(); got != "segment" {
		t.Fatalf("due heartbeat = %q", got)
	}
	path := filepath.Join(session.directory(), segmentFile(1, ".mp4"))
	os.WriteFile(path, []byte("broken"), 0o600)
	Event(session.ID(), "segment", `{"index":1,"failed":true}`)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("the failed segment's file stayed")
	}
	if status := session.Status(); status.Segment != 2 || len(segmentsOf(session)) != 0 {
		t.Fatalf("after a failed segment: %+v %v", status, segmentsOf(session))
	}
	if got := due(); got != "segment" {
		t.Fatalf("the next cut = %q", got)
	}
}

func TestStaleManifestKeepsSegments(t *testing.T) {
	reset(t)
	session, err := Start(Config{Record: true, Segment: 5 * time.Second, Budget: 2500})
	mustErr(t, err)
	started(t, session)
	writeSegment(t, session, 1, 1000)
	mustErr(t, os.Mkdir(filepath.Join(session.directory(), manifestFile+".tmp"), 0o700))
	writeSegment(t, session, 2, 1000)
	writeSegment(t, session, 3, 1000)
	if got := indexes(segmentsOf(session)); !slices.Equal(got, []int{2, 3}) {
		t.Fatalf("segments with a stale manifest = %v", got)
	}
}

func TestGoRecorderDropsAnUnfinishedSegment(t *testing.T) {
	reset(t)
	session, err := Start(Config{Record: true})
	mustErr(t, err)
	code, _ := post(t, report(t, session.ID(), event("started", map[string]any{"width": 64, "height": 48, "clock": 0, "wall": "2026-01-02T03:04:05Z", "recorder": "go"})))
	if code != 200 {
		t.Fatal(code)
	}
	Sample(session.ID(), int(Video), 1, 0, tinyH264(t)[0])
	session.mu.Lock()
	path := session.recorder.file.Name()
	session.recorder.file.Close()
	session.mu.Unlock()
	session.Stop()
	Event(session.ID(), "stopped", `{"reason":"requested"}`)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("the segment without an index stayed")
	}
	if recordings, _ := Recordings(); len(recordings) == 1 && len(recordings[0].Segments) != 0 {
		t.Fatalf("listed %+v", recordings[0].Segments)
	}
}

func TestGoRecorderFailsWhenTheNextFileCannotBeCreated(t *testing.T) {
	reset(t)
	session, err := Start(Config{Record: true, Segment: 5 * time.Second})
	mustErr(t, err)
	code, _ := post(t, report(t, session.ID(), event("started", map[string]any{"width": 64, "height": 48, "clock": 0, "wall": "2026-01-02T03:04:05Z", "recorder": "go"})))
	if code != 200 {
		t.Fatal(code)
	}
	const second = int64(1e9)
	frames := tinyH264(t)
	Sample(session.ID(), int(Video), 1, 0, frames[0])
	mustErr(t, os.Mkdir(filepath.Join(session.directory(), segmentFile(2, ".mp4")), 0o700))
	if got := Sample(session.ID(), int(Video), 1, 6*second, frames[2]); got != "stop" {
		t.Fatalf("directives %q, want stop", got)
	}
	if status := session.Status(); status.State != Failed || status.Reason != "storage" {
		t.Fatalf("status = %s %q", status.State, status.Reason)
	}
	recordings, err := Recordings()
	mustErrIf(t, err != nil || len(recordings) != 1 || len(recordings[0].Segments) != 1 || recordings[0].Segments[0].Index != 1, "recordings = %+v, %v", recordings, err)
}

func TestGoRecorderWriteErrorKeepsEarlierSamples(t *testing.T) {
	reset(t)
	session, err := Start(Config{Record: true})
	mustErr(t, err)
	code, _ := post(t, report(t, session.ID(), event("started", map[string]any{"width": 64, "height": 48, "clock": 0, "wall": "2026-01-02T03:04:05Z", "recorder": "go"})))
	if code != 200 {
		t.Fatal(code)
	}
	frames := tinyH264(t)
	Sample(session.ID(), int(Video), 1, 0, frames[0])
	Sample(session.ID(), int(Video), 0, 1e9, frames[1])
	session.mu.Lock()
	recorder := session.recorder
	session.mu.Unlock()
	recorder.mu.Lock()
	recorder.err = errors.New("no space left on device")
	recorder.mu.Unlock()
	if got := Sample(session.ID(), int(Video), 0, 2e9, frames[1]); got != "stop" {
		t.Fatalf("directives %q, want stop", got)
	}
	if status := session.Status(); status.State != Failed || status.Reason != "storage" {
		t.Fatalf("status = %s %q", status.State, status.Reason)
	}
	recordings, err := Recordings()
	mustErrIf(t, err != nil || len(recordings) != 1 || len(recordings[0].Segments) != 1, "recordings = %+v, %v", recordings, err)
	segment := recordings[0].Segments[0]
	mustErrIf(t, segment.Start != 0 || segment.End != 1e9, "segment = %+v", segment)
	content, err := os.ReadFile(filepath.Join(session.directory(), segmentFile(1, ".mp4")))
	mustErr(t, err)
	if boxes := mp4Boxes(t, content); len(boxes["moov/trak"]) != 1 {
		t.Fatalf("boxes %v", keys(boxes))
	}
}

func tinyH264(t *testing.T) [][]byte {
	t.Helper()
	unit := func(text string) []byte {
		data, err := hex.DecodeString(text)
		mustErr(t, err)
		return append([]byte{0, 0, 0, 1}, data...)
	}
	sps, pps := unit("6742c01fd9047b011000000300100000030140f1832480"), unit("68cb83cb20")
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	return [][]byte{
		join(sps, pps, unit("6588840ff2628000803c9c9c9d75d75d75d75e")),
		unit("419a381de360"),
		join(sps, pps, unit("658882010f2628000806c9c9c9d75d75d75d75e0")),
		unit("419a381be360"),
	}
}

type reportItem struct {
	Event   string `json:"event,omitempty"`
	Payload string `json:"payload,omitempty"`
	Track   int    `json:"track"`
	Flags   int    `json:"flags"`
	Clock   int64  `json:"clock"`
	Size    int    `json:"size"`
	data    []byte
}

func report(t *testing.T, session string, items ...reportItem) []byte {
	t.Helper()
	header, err := json.Marshal(map[string]any{"session": session, "items": items})
	mustErr(t, err)
	body := binary.BigEndian.AppendUint32(nil, uint32(len(header)))
	body = append(body, header...)
	for _, item := range items {
		body = append(body, item.data...)
	}
	return body
}

func event(kind string, payload any) reportItem {
	content, _ := json.Marshal(payload)
	return reportItem{Event: kind, Payload: string(content)}
}

func sample(track Track, key bool, clock int64, data []byte) reportItem {
	flags := 0
	if key {
		flags = 1
	}
	return reportItem{Track: int(track), Flags: flags, Clock: clock, Size: len(data), data: data}
}

func post(t *testing.T, body []byte) (int, string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	WebViewHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, WebViewPath, bytes.NewReader(body)))
	return recorder.Code, recorder.Body.String()
}

func TestWebViewReportsRecordAnMP4(t *testing.T) {
	reset(t)
	session, err := Start(Config{Record: true, Audio: true, Location: true})
	mustErr(t, err)
	const second = int64(1e9)
	start := 10 * second
	started := map[string]any{"width": 64, "height": 48, "rotation": 0, "audio": true, "location": true, "motion": false,
		"clock": start, "wall": "2026-01-02T03:04:05Z", "recorder": "go"}
	items := []reportItem{event("started", started)}
	items = append(items, sample(Video, false, start-second/10, tinyH264(t)[1]))
	for i, frame := range tinyH264(t) {
		items = append(items, sample(Video, i%2 == 0, start+int64(i)*second/10, frame))
	}
	opus := []byte{0xfc, 0xff, 0xfe}
	for i := range 10 {
		items = append(items, sample(Audio, true, start+second/10+int64(i)*second/50, opus))
	}
	items = append(items, event("location", map[string]any{"clock": start, "latitude": 1.5, "longitude": 2.5, "accuracy": 3}))
	code, directives := post(t, report(t, session.ID(), items...))
	mustErrIf(t, code != http.StatusOK || directives != "", "report = %d %q", code, directives)
	status := session.Status()
	mustErrIf(t, status.State != Running || status.Frames != 5 || status.Location == nil || status.Location.Latitude != 1.5, "status = %+v", status)
	session.RequestKeyframe()
	if code, directives := post(t, report(t, session.ID())); code != http.StatusOK || directives != "keyframe" {
		t.Fatalf("heartbeat = %d %q", code, directives)
	}
	session.Stop()
	if code, directives := post(t, report(t, session.ID(), event("stopped", map[string]string{"reason": "requested"}))); code != http.StatusOK || directives != "stop" {
		t.Fatalf("stop report = %d %q", code, directives)
	}
	recordings, err := Recordings()
	mustErrIf(t, err != nil || len(recordings) != 1 || !recordings[0].Complete() || recordings[0].Info.Width != 64, "recordings = %+v, %v", recordings, err)
	file, err := recordings[0].Segments[0].OpenVideo()
	mustErr(t, err)
	content, err := io.ReadAll(file)
	file.Close()
	mustErr(t, err)
	boxes := mp4Boxes(t, content)
	for _, want := range []string{"ftyp", "mdat", "moov", "moov/mvhd", "moov/trak/tkhd", "moov/trak/mdia/minf/stbl/stsd/avc1/avcC", "moov/trak/mdia/minf/stbl/stsd/Opus/dOps", "moov/trak/edts/elst"} {
		if _, ok := boxes[want]; !ok {
			t.Errorf("no %s box; have %v", want, keys(boxes))
		}
	}
	if count := len(boxes["moov/trak"]); count != 2 {
		t.Fatalf("%d tracks", count)
	}
	stsz := boxes["moov/trak/mdia/minf/stbl/stsz"]
	if binary.BigEndian.Uint32(stsz[0][8:]) != 4 || binary.BigEndian.Uint32(stsz[1][8:]) != 10 {
		t.Fatalf("sample counts: video %d audio %d", binary.BigEndian.Uint32(stsz[0][8:]), binary.BigEndian.Uint32(stsz[1][8:]))
	}
	stss := boxes["moov/trak/mdia/minf/stbl/stss"][0]
	mustErrIf(t, binary.BigEndian.Uint32(stss[4:]) != 2 || binary.BigEndian.Uint32(stss[8:]) != 1 || binary.BigEndian.Uint32(stss[12:]) != 3, "sync samples = %x", stss)
	mdat := boxes["mdat"][0]
	mustErrIf(t, bytes.Contains(mdat, []byte{0, 0, 0, 1, 0x67}) || !bytes.Contains(mdat, []byte{0, 0, 0, 19, 0x65}), "mdat must hold length-prefixed slices without parameter sets")
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Log("ffprobe not on PATH; container check only")
		return
	}
	path := filepath.Join(t.TempDir(), "video.mp4")
	mustErr(t, os.WriteFile(path, content, 0o600))
	out, err := exec.Command(ffprobe, "-v", "error", "-count_frames", "-show_entries", "stream=codec_name,width,height,nb_read_frames,nb_frames", "-of", "json", path).CombinedOutput()
	mustErrIf(t, err != nil, "ffprobe: %v\n%s", err, out)
	var probe struct {
		Streams []struct {
			Codec  string `json:"codec_name"`
			Width  int    `json:"width"`
			Frames string `json:"nb_frames"`
			Read   string `json:"nb_read_frames"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &probe); err != nil || len(probe.Streams) != 2 || probe.Streams[0].Codec != "h264" || probe.Streams[0].Width != 64 || probe.Streams[0].Read != "4" ||
		probe.Streams[1].Codec != "opus" || probe.Streams[1].Frames != "10" {
		t.Fatalf("ffprobe = %s", out)
	}
}

func TestWebViewHandlerRejectsBadReports(t *testing.T) {
	reset(t)
	session, err := Start(Config{Stream: true})
	mustErr(t, err)
	defer session.Stop()
	recorder := httptest.NewRecorder()
	WebViewHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, WebViewPath, nil))
	mustErrIf(t, recorder.Code != http.StatusMethodNotAllowed, "GET = %d", recorder.Code)
	good := report(t, session.ID(), sample(Video, true, 1, []byte{0, 0, 0, 1, 0x65}))
	for name, body := range map[string][]byte{
		"empty":             nil,
		"header too long":   binary.BigEndian.AppendUint32(nil, 100),
		"not json":          append(binary.BigEndian.AppendUint32(nil, 3), "abc"...),
		"missing bytes":     good[:len(good)-1],
		"extra bytes":       append(append([]byte(nil), good...), 0),
		"bad session":       report(t, "not-a-session"),
		"sized event":       report(t, session.ID(), reportItem{Event: "heartbeat", Size: 1, data: []byte{0}}),
		"negative size":     report(t, session.ID(), reportItem{Size: -1}),
		"overflowing sizes": report(t, session.ID(), reportItem{Size: math.MaxInt, data: []byte{0, 0, 0, 1, 0x65}}, reportItem{Size: math.MaxInt}, reportItem{Size: 3}),
		"oversized report":  append(binary.BigEndian.AppendUint32(nil, 2), make([]byte, maxWebViewBatch)...),
	} {
		if code, _ := post(t, body); code != http.StatusBadRequest {
			t.Errorf("%s: status %d", name, code)
		}
	}
	if code, _ := post(t, good); code != http.StatusOK {
		t.Fatalf("good report = %d", code)
	}
	other := strings.Repeat("ab", 16)
	if code, directives := post(t, report(t, other)); code != http.StatusOK || directives != "stop" {
		t.Fatalf("unknown session = %d %q", code, directives)
	}
}

func TestSecondStartReportInterruptsTheSession(t *testing.T) {
	reset(t)
	session, err := Start(Config{Record: true})
	mustErr(t, err)
	started(t, session)
	if directives := Event(session.ID(), "started", `{"width":64,"height":48,"recorder":"go"}`); directives != "stop" {
		t.Fatalf("directives = %q", directives)
	}
	if status := session.Status(); status.State != Stopped || status.Reason != "interrupted" {
		t.Fatalf("status = %+v", status)
	}
}

func mp4Boxes(t *testing.T, content []byte) map[string][][]byte {
	t.Helper()
	boxes := map[string][][]byte{}
	containers := map[string]int{"moov": 0, "trak": 0, "mdia": 0, "minf": 0, "stbl": 0, "edts": 0, "dinf": 0, "stsd": 8, "avc1": 78, "Opus": 28}
	var walk func(prefix string, data []byte)
	walk = func(prefix string, data []byte) {
		for len(data) >= 8 {
			size := int(binary.BigEndian.Uint32(data))
			kind := string(data[4:8])
			header := 8
			if size == 1 {
				size, header = int(binary.BigEndian.Uint64(data[8:])), 16
			}
			mustErrIf(t, size < header || size > len(data), "box %s%s has size %d of %d", prefix, kind, size, len(data))
			path := prefix + kind
			body := data[header:size]
			boxes[path] = append(boxes[path], body)
			if skip, ok := containers[kind]; ok {
				walk(path+"/", body[skip:])
			}
			data = data[size:]
		}
		mustErrIf(t, len(data) != 0, "%d trailing bytes under %s", len(data), prefix)
	}
	walk("", content)
	return boxes
}

func keys(boxes map[string][][]byte) []string {
	var out []string
	for key := range boxes {
		out = append(out, key)
	}
	return out
}

func BenchmarkMP4WriterVideoFrames(b *testing.B) {
	sps := []byte{0x00, 0x00, 0x00, 0x01, 0x67, 0x42, 0xc0, 0x1e, 0xd9}
	pps := []byte{0x00, 0x00, 0x00, 0x01, 0x68, 0xce, 0x38, 0x80}
	idr := append([]byte{0x00, 0x00, 0x00, 0x01, 0x65}, make([]byte, 4096)...)
	keyFrame := append(append(slices.Clone(sps), pps...), idr...)
	pFrame := append([]byte{0x00, 0x00, 0x01, 0x41}, make([]byte, 4096)...)
	dir := b.TempDir()
	path := filepath.Join(dir, "bench.mp4")
	b.ReportAllocs()
	for b.Loop() {
		w, err := newMP4Writer(path, Info{Width: 1280, Height: 720})
		if err != nil {
			b.Fatal(err)
		}
		w.write(Media{Track: Video, Clock: 0, Key: true, Data: keyFrame})
		for i := 1; i < 300; i++ {
			w.write(Media{Track: Video, Clock: int64(i) * 33_333_333, Data: pFrame})
		}
		if err := w.finish(); err != nil {
			b.Fatal(err)
		}
	}
}
