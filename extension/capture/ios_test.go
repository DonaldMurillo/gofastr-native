package capture

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const iosStarted = `{"width":720,"height":1280,"audio":true,"location":true,"clock":5,"wall":"2026-01-02T00:00:00Z"}`

func TestIOSCaptureSettlesFinalSegmentAndReleasesSession(t *testing.T) {
	root := reset(t)
	session, err := Start(Config{Record: true, Audio: true, Location: true})
	if err != nil {
		t.Fatal(err)
	}
	id := session.ID()
	if !IOSPending(id) || IOSRecordingPath(id) != "" {
		t.Fatal("authorization must precede granting a recording path")
	}
	IOSEvent(id, "started", iosStarted)
	path := IOSRecordingPath(id)
	if path != filepath.Join(root, id, "segment-00001.mp4") || IOSPending(id) {
		t.Fatalf("running session output = %q", path)
	}
	if err := os.WriteFile(path, []byte("finished writer fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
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
	if err != nil || len(recordings) != 1 || !recordings[0].Complete() || len(recordings[0].Segments) != 1 {
		t.Fatalf("recordings = %+v, error = %v", recordings, err)
	}
	status := session.Status()
	if status.State != Stopped || !status.Info.Audio || !status.Info.Location || status.Info.Motion || status.Frames != 10 {
		t.Fatalf("status = %+v", status)
	}
	telemetry, err := os.ReadFile(filepath.Join(root, id, "segment-00001.jsonl"))
	if err != nil || !strings.Contains(string(telemetry), "corelocation") {
		t.Fatalf("telemetry = %s, error = %v", telemetry, err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.finish(Stopped, "test", "") })
	id := session.ID()
	IOSEvent(id, "started", iosStarted)
	if session.State() != Running {
		t.Fatalf("state = %s, want running", session.State())
	}
	if err := os.WriteFile(IOSRecordingPath(id), []byte("finished writer fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	IOSEvent(id, "segment", `{"index":1,"start":5,"end":9,"final":true}`)
	IOSEvent(id, "stopped", `{"reason":"limit"}`)
	if status := session.Status(); status.State != Stopped || status.Reason != "limit" {
		t.Fatalf("device stop did not settle: %+v", status)
	}
	if _, err := os.Stat(filepath.Join(root, id, "segment-00002.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("final segment opened another sidecar: %v", err)
	}
	recordings, err := Recordings()
	if err != nil || len(recordings) != 1 || !recordings[0].Complete() || len(recordings[0].Segments) != 1 || recordings[0].Segments[0].Index != 1 {
		t.Fatalf("recordings = %+v, error = %v", recordings, err)
	}
}

func TestIOSCaptureDiscardsPartialAndIgnoresCancelledStart(t *testing.T) {
	root := reset(t)
	cancelled, err := Start(Config{Record: true})
	if err != nil {
		t.Fatal(err)
	}
	cancelled.Stop()
	cancelled.Stop()
	if IOSPending(cancelled.ID()) || !strings.Contains(IOSEvent(cancelled.ID(), "started", iosStarted), "stop") {
		t.Fatal("late permission/start escaped cancellation")
	}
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
		if err != nil {
			t.Fatal(err)
		}
		id := session.ID()
		IOSEvent(id, "started", iosStarted)
		path := IOSRecordingPath(id)
		if config.Stream || config.Segment != 0 || config.Impact != 0 {
			if path != "" {
				t.Fatalf("unsupported mode acquired an output path: %+v", config)
			}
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
	if err := os.WriteFile(main, []byte(iosCaptureSwiftChecks), 0o600); err != nil {
		t.Fatal(err)
	}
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
