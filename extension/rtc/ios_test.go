//gofastr:test-reads render/ios/

package rtc_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestIOSAdapterCompilesAgainstSDK(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: typechecks the UIKit renderer")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("Xcode unavailable")
	}
	sdk, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").Output()
	if err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
	}
	host, err := filepath.Glob(filepath.Join("..", "..", "render", "ios", "*.swift"))
	if err != nil || len(host) == 0 {
		t.Fatalf("locate UIKit sources: %v", err)
	}
	dir := t.TempDir()
	catalog := filepath.Join(dir, "RTCCatalog.swift")
	catalogSrc := `func installRTC() {
    GofastrRTCComponent.bridge = IOSRTCBridge(
        connect: { _ in "{\"ok\":true}" },
        send: { _, _ in "{\"ok\":true}" },
        poll: { _ in "{\"ok\":true,\"state\":\"open\"}" },
        close: { _ in }
    )
    MobileComponentExtensions.install([GofastrRTCComponent.self])
}
`
	if err := os.WriteFile(catalog, []byte(catalogSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--sdk", "iphonesimulator", "swiftc", "-parse-as-library", "-typecheck",
		"-target", "arm64-apple-ios16.0-simulator", "-sdk", strings.TrimSpace(string(sdk)),
		"-module-cache-path", filepath.Join(dir, "module-cache"), catalog, "GofastrRTC.swift"}, host...)
	if output, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("typecheck UIKit adapter with renderer: %v\n%s", err, output)
	}
}

func TestIOSFoundationDecodeAndHelpers(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: compiles Foundation Swift fixture")
	}
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("swiftc unavailable")
	}
	dir := t.TempDir()
	mainFile := filepath.Join(dir, "main.swift")
	harness := `import Foundation

func expect(_ cond: Bool, _ msg: String) {
    if !cond {
        fputs("FAIL: \(msg)\n", stderr)
        exit(1)
    }
}

// 1. Decode & helper checks.
let validPayload = """
{"id":"call-1","room":"room-1","title":"Weekly Sync","mode":"huddle","kind":"video","state":"active","startedAt":1730000000,"answeredAt":1730000004,"viewerId":"u-1","viewerName":"Alex Rivera","canEndAll":true,"connectionLabel":"Live","serverUrl":"https://rtc.example.com","wsUrl":"wss://rtc.example.com/rtc/signal?room=room-1","signalingSession":"rtc-0123456789abcdef","startVideo":true,"leaveEvent":"leave","endAllEvent":"end_all","participants":[{"id":"u-1","name":"Alex Rivera","joinedAt":1730000000},{"id":"u-2","name":"Sam Chen","joinedAt":1730000004}]}
"""
let session = try GofastrRTCSession.decode(validPayload)
expect(session.id == "call-1", "session id")
expect(session.isHuddle, "isHuddle")
expect(session.isVideo, "isVideo")
expect(session.signalingSession == "rtc-0123456789abcdef", "signalingSession")
expect(session.hasSignalingTarget, "hasSignalingTarget")
expect(session.participants?.count == 2, "participants count")

// Loopback URLs accepted when credential-free.
_ = try GofastrRTCSession.decode("{\"id\":\"local-1\",\"serverUrl\":\"http://127.0.0.1:8080\",\"wsUrl\":\"ws://127.0.0.1:8080/rtc/signal\"}")
_ = try GofastrRTCSession.decode("{\"id\":\"local-2\",\"serverUrl\":\"http://localhost:3000\",\"wsUrl\":\"ws://localhost:3000/rtc/signal\"}")
_ = try GofastrRTCSession.decode("{\"id\":\"local-3\",\"serverUrl\":\"http://[::1]:8080\",\"wsUrl\":\"ws://[::1]:8080/rtc/signal\"}")

// Formatting helpers.
expect(GofastrRTCSession.initials(for: "Alex Rivera") == "AR", "initials two words")
expect(GofastrRTCSession.initials(for: "Sam") == "SA", "initials one word")
expect(GofastrRTCSession.initials(for: "   ") == "?", "initials blank")
expect(GofastrRTCSession.formatDuration(65) == "01:05", "duration mm:ss")
expect(GofastrRTCSession.formatDuration(3661) == "1:01:01", "duration h:mm:ss")
expect(!GofastrRTCSession.escapeJSONForScript("</script>").contains("</script>"), "script escape")

// 2. Opaque origin & media capture permission gate (origin + userJoined + Info.plist hasPurpose).
let opaque = GofastrRTCOrigin.opaqueEngine
expect(opaque.matches(protocol: "https", host: "rtc.gofastr.local", port: 0), "opaque default 443")
expect(opaque.matches(protocol: "https", host: "rtc.gofastr.local", port: 443), "opaque explicit 443")
expect(!opaque.matches(protocol: "http", host: "rtc.gofastr.local", port: 80), "opaque reject http")
expect(!opaque.matches(protocol: "https", host: "rtc.gofastr.local", port: 8443), "opaque reject port")
expect(!opaque.matches(protocol: "https", host: "rtc.example.com", port: 443), "opaque reject foreign host")

expect(!GofastrRTCSession.hasPurpose("NSMicrophoneUsageDescription", Bundle.main), "CLI binary lacks mic purpose")
expect(GofastrRTCSession.canGrantMediaCapture(
    originProtocol: "https", originHost: "rtc.gofastr.local", originPort: 443,
    frameProtocol: "https", frameHost: "rtc.gofastr.local", framePort: 443,
    isMainFrame: true, userJoined: true, wantAudio: true, wantVideo: true,
    hasMicPurpose: true, hasCameraPurpose: true
), "grant allowed when all preconditions hold")
expect(!GofastrRTCSession.canGrantMediaCapture(
    originProtocol: "https", originHost: "rtc.gofastr.local", originPort: 443,
    frameProtocol: "https", frameHost: "rtc.gofastr.local", framePort: 443,
    isMainFrame: true, userJoined: false, wantAudio: true, wantVideo: false,
    hasMicPurpose: true, hasCameraPurpose: true
), "grant denied when userJoined == false")
expect(!GofastrRTCSession.canGrantMediaCapture(
    originProtocol: "https", originHost: "rtc.example.com", originPort: 443,
    frameProtocol: "https", frameHost: "rtc.gofastr.local", framePort: 443,
    isMainFrame: true, userJoined: true, wantAudio: true, wantVideo: false,
    hasMicPurpose: true, hasCameraPurpose: true
), "grant denied for foreign origin")
expect(!GofastrRTCSession.canGrantMediaCapture(
    originProtocol: "https", originHost: "rtc.gofastr.local", originPort: 443,
    frameProtocol: "https", frameHost: "rtc.example.com", framePort: 443,
    isMainFrame: true, userJoined: true, wantAudio: true, wantVideo: false,
    hasMicPurpose: true, hasCameraPurpose: true
), "grant denied for foreign frame origin")
expect(!GofastrRTCSession.canGrantMediaCapture(
    originProtocol: "https", originHost: "rtc.gofastr.local", originPort: 443,
    frameProtocol: "https", frameHost: "rtc.gofastr.local", framePort: 443,
    isMainFrame: false, userJoined: true, wantAudio: true, wantVideo: false,
    hasMicPurpose: true, hasCameraPurpose: true
), "grant denied for subframe")
expect(!GofastrRTCSession.canGrantMediaCapture(
    originProtocol: "https", originHost: "rtc.gofastr.local", originPort: 443,
    frameProtocol: "https", frameHost: "rtc.gofastr.local", framePort: 443,
    isMainFrame: true, userJoined: true, wantAudio: true, wantVideo: false,
    hasMicPurpose: false, hasCameraPurpose: true
), "grant denied when NSMicrophoneUsageDescription missing")
expect(!GofastrRTCSession.canGrantMediaCapture(
    originProtocol: "https", originHost: "rtc.gofastr.local", originPort: 443,
    frameProtocol: "https", frameHost: "rtc.gofastr.local", framePort: 443,
    isMainFrame: true, userJoined: true, wantAudio: true, wantVideo: true,
    hasMicPurpose: true, hasCameraPurpose: false
), "grant denied when NSCameraUsageDescription missing for video")

// 3. StageCoordinator: explicit join gate, hasPurpose notice, pre-load mute in CFG, awaitingSystemPermission, suspend & mock IOSRTCBridge!
var workQ: [() -> Void] = []
var mainQ: [() -> Void] = []
var connects: [String] = []
var sends: [(String, String)] = []
var polls: [String] = []
var closes: [String] = []
var nextPollJSON = "{\"ok\":true,\"state\":\"open\",\"messages\":[\"{\\\"type\\\":\\\"snapshot\\\"}\"]}"

let bridge = IOSRTCBridge(
    connect: { s in connects.append(s); return "{\"ok\":true}" },
    send: { s, m in sends.append((s, m)); return "{\"ok\":true}" },
    poll: { s in polls.append(s); return nextPollJSON },
    close: { s in closes.append(s) }
)

let coord = GofastrRTCStageCoordinator(
    session: session,
    dispatchWork: { workQ.append($0) },
    dispatchMain: { mainQ.append($0) }
)
expect(!coord.userJoined, "coordinator must not auto-join on init")
expect(!coord.awaitingSystemPermission, "not awaiting permission before join")
expect(coord.phase == "ready", "ready gate phase")
expect(!coord.takeJoinToken(visible: true), "a session without a join token waits for the person")
expect(workQ.isEmpty, "no bridge work before join")

// Pre-load mute preserved into CFG!
coord.setMuted(true)
let preCfg = coord.buildEngineConfig()
expect((preCfg["muted"] as? Bool) == true, "CFG carries pre-load muted=true")
expect((preCfg["useGoSignaling"] as? Bool) == true, "CFG uses Go signaling")
expect((preCfg["wsUrl"] as? String) == "", "CFG hides wsUrl when Go signaling active")

// Missing mic purpose blocks join with notice.
expect(!coord.requestJoin(wantVideo: true, bridge: bridge, hasMicPurpose: false, hasCameraPurpose: true), "missing mic purpose blocks join")
expect(!coord.noticeText.isEmpty && !coord.userJoined && !coord.awaitingSystemPermission, "missing mic purpose sets notice")

// Missing camera purpose falls back to audio-only with notice.
expect(coord.requestJoin(wantVideo: true, bridge: bridge, hasMicPurpose: true, hasCameraPurpose: false), "join with audio-only fallback succeeds")
expect(coord.userJoined && !coord.isCameraOn && coord.isMuted, "audio-only fallback keeps pre-load mute")
expect(coord.awaitingSystemPermission, "awaitingSystemPermission set on join")
expect(workQ.isEmpty, "signaling waits for the engine page and its microphone")
expect(coord.engineReady(bridge: bridge), "ready engine connects")
expect(!coord.engineReady(bridge: bridge), "a repeated ready message changes nothing")
expect(workQ.count == 1, "connect queued")
workQ.removeFirst()()
expect(connects == ["rtc-0123456789abcdef"], "bridge.connect invoked")

// Update awaitingSystemPermission false when engine settles.
coord.setAwaitingSystemPermission(false)
expect(!coord.awaitingSystemPermission, "awaitingSystemPermission cleared")

// Send & Poll via mock bridge.
expect(coord.sendSignaling("{\"kind\":\"status\"}", bridge: bridge), "sendSignaling succeeds")
workQ.removeFirst()()
expect(sends.count == 1 && sends[0].0 == "rtc-0123456789abcdef", "bridge.send called")

let hugeMsg = String(repeating: "a", count: GofastrRTCSession.maximumSignalMessageBytes + 1)
expect(!coord.sendSignaling(hugeMsg, bridge: bridge), "oversized send rejected")

var pollResults: [GofastrRTCPollResult] = []
coord.pollSignaling(bridge: bridge) { pollResults.append($0) }
workQ.removeFirst()()
mainQ.removeFirst()()
expect(polls.count == 1 && pollResults.count == 1 && pollResults[0].messages?.count == 1, "poll delivered snapshot")

// Queue another poll, then suspend before main queue delivers -> generation fence drops stale poll AND suspend calls bridge.close!
coord.pollSignaling(bridge: bridge) { pollResults.append($0) }
workQ.removeFirst()()
coord.suspend(bridge: bridge)
expect(coord.isSuspended && !coord.userJoined && !coord.awaitingSystemPermission, "suspend clears join & permission")
expect((coord.buildEngineConfig()["suspended"] as? Bool) == true, "CFG carries suspended=true")
workQ.removeFirst()() // bridge.close queued by suspend
expect(closes == ["rtc-0123456789abcdef"], "suspend calls bridge.close")
mainQ.removeFirst()()
expect(pollResults.count == 1, "stale poll after suspend dropped by generation fence")

// Resume and dispose.
coord.resume()
expect(!coord.isSuspended, "resume clears suspended")
expect(coord.requestJoin(wantVideo: true, bridge: bridge, hasMicPurpose: true, hasCameraPurpose: true), "rejoin succeeds")
expect(coord.engineReady(bridge: bridge), "rejoined engine connects")
workQ.removeFirst()()
coord.dispose(bridge: bridge)
workQ.removeFirst()()
expect(closes == ["rtc-0123456789abcdef", "rtc-0123456789abcdef"], "dispose calls bridge.close")

// A join token works once in this app, whichever stage sees it first.
func call(_ id: String, _ token: String, state: String = "active") throws -> GofastrRTCSession {
    try GofastrRTCSession.decode("{\"id\":\"\(id)\",\"state\":\"\(state)\",\"serverUrl\":\"https://rtc.example.com\",\"signalingSession\":\"rtc-0123456789abcdef\",\"joinToken\":\"\(token)\"}")
}
func join(_ stage: GofastrRTCStageCoordinator) -> Bool {
    stage.requestJoin(wantVideo: false, bridge: bridge, hasMicPurpose: true, hasCameraPurpose: true)
}
func newStage(_ session: GofastrRTCSession) -> GofastrRTCStageCoordinator {
    GofastrRTCStageCoordinator(session: session, dispatchWork: { workQ.append($0) }, dispatchMain: { mainQ.append($0) })
}
let chosen = try call("call-2", "token-1")
var stage = newStage(chosen)
expect(!stage.userJoined, "a session never joins by itself")
expect(stage.takeJoinToken(visible: true) && join(stage), "a new token joins")
expect(!stage.applySession(chosen, bridge: bridge) && stage.userJoined && !stage.takeJoinToken(visible: true), "an update keeps the call")
stage.suspend(bridge: bridge)
stage.resume()
stage.applySession(chosen, bridge: bridge)
expect(!stage.takeJoinToken(visible: true), "a paused call waits for a tap")
stage.markEnded(bridge: bridge)
stage.applySession(chosen, bridge: bridge)
expect(!stage.takeJoinToken(visible: true), "an update after Leave never joins")
stage.dispose(bridge: bridge)

stage = newStage(chosen)
expect(!stage.takeJoinToken(visible: true), "going back to a call the person left waits for a tap")
stage.applySession(try call("call-2", "token-2"), bridge: bridge)
expect(stage.takeJoinToken(visible: true) && join(stage), "tapping the app's button again joins again")
stage.applySession(try call("call-3", "token-3"), bridge: bridge)
expect(stage.takeJoinToken(visible: true) && join(stage), "another call joins")
stage.applySession(chosen, bridge: bridge)
expect(!stage.takeJoinToken(visible: true), "going back to an earlier call waits for a tap")

stage.applySession(try call("call-4", "", state: "ringing"), bridge: bridge)
expect(!stage.takeJoinToken(visible: true), "an incoming call waits for an answer")
expect(!stage.applySession(try call("call-4", "token-4"), bridge: bridge) && stage.takeJoinToken(visible: true), "answering in the app joins the shown call")

stage.applySession(try call("call-5", "token-5"), bridge: bridge)
expect(!stage.takeJoinToken(visible: false), "a stage that opens in the background does not join")
expect(!stage.takeJoinToken(visible: true), "nor when the app is back")
stage.applySession(try call("call-5", "token-6"), bridge: bridge)
expect(join(stage) && !stage.takeJoinToken(visible: true), "a token for a joined call changes nothing")
stage.suspend(bridge: bridge)
stage.resume()
expect(!stage.takeJoinToken(visible: true), "and does not join after a pause")
stage.applySession(try call("call-6", "", state: "ringing"), bridge: bridge)
expect(stage.phase == "ringing", "someone is calling")
stage.applySession(try call("call-7", "", state: "ringing\",\"outgoing\":true,\"title\":\"Call"), bridge: bridge)
expect(stage.phase == "ready" && join(stage), "a call the person started is not incoming")
stage.suspend(bridge: bridge)
expect(stage.phase == "ready", "nor after a pause while it rings")

// 4. Security & bounds rejections.
let invalidPayloads = [
    "{\"id\":\"\"}",
    "{\"id\":\"../bad\"}",
    "{\"id\":\"c1\",\"startedAt\":-1}",
    "{\"id\":\"c1\",\"title\":\"bad\\ntitle\"}",
    "{\"id\":\"c1\",\"room\":\"bad\\rroom\"}",
    "{\"id\":\"c1\",\"participants\":[{\"id\":\"u1\",\"name\":\"bad\\u0000name\"}]}",
    "{\"id\":\"c1\",\"mode\":\"invalid\"}",
    "{\"id\":\"c1\",\"joinToken\":\"a b\"}",
    "{\"id\":\"c1\",\"kind\":\"invalid\"}",
    "{\"id\":\"c1\",\"state\":\"invalid\"}",
    "{\"id\":\"c1\",\"serverUrl\":\"http://rtc.example.com\"}",
    "{\"id\":\"c1\",\"serverUrl\":\"https://user:pass@rtc.example.com\"}",
    "{\"id\":\"c1\",\"serverUrl\":\"file:///etc/passwd\"}",
    "{\"id\":\"c1\",\"wsUrl\":\"ws://rtc.example.com/rtc/signal\"}",
    "{\"id\":\"c1\",\"wsUrl\":\"wss://user:pass@rtc.example.com/rtc/signal\"}",
    "{\"id\":\"c1\",\"wsUrl\":\"wss://rtc.example.com/rtc/signal?token=secret\"}",
    "{\"id\":\"c1\",\"wsUrl\":\"ws://localhost:8080/rtc/signal?token=secret\"}",
    "{\"id\":\"c1\",\"wsUrl\":\"wss://rtc.example.com/rtc/signal#frag\"}",
    "{\"id\":\"c1\",\"wsUrl\":\"https://rtc.example.com/rtc/signal\"}",
    "{\"id\":\"c1\",\"wsUrl\":\"wss:///rtc/signal\"}",
    "{\"id\":\"c1\",\"wsUrl\":\"ws://localhost.evil.com/rtc/signal\"}",
    "{\"id\":\"c1\",\"signalingSession\":\"bad-123\"}",
    "{\"id\":\"c1\",\"signalingSession\":\"rtc-\"}",
    "{\"id\":\"c1\",\"participants\":[{\"id\":\"u1\",\"name\":\"A\"},{\"id\":\"u1\",\"name\":\"B\"}]}"
]
for bad in invalidPayloads {
    var threw = false
    do { _ = try GofastrRTCSession.decode(bad) } catch { threw = true }
    expect(threw, "expected decode failure for \(bad)")
}

// 33 participants must fail.
let many = (0..<33).map { "{\"id\":\"u-\($0)\",\"name\":\"P\($0)\"}" }.joined(separator: ",")
var threwCount = false
do { _ = try GofastrRTCSession.decode("{\"id\":\"c1\",\"participants\":[\(many)]}") } catch { threwCount = true }
expect(threwCount, "expected participant limit failure")
`
	if err := os.WriteFile(mainFile, []byte(harness), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "fixture")
	compExt := filepath.Join("..", "..", "render", "ios", "GofastrComponentExtensions.swift")
	if output, err := exec.Command(swiftc, "-o", bin, mainFile, compExt, "GofastrRTC.swift").CombinedOutput(); err != nil {
		t.Fatalf("compile Foundation fixture: %v\n%s", err, output)
	}
	if output, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("run Foundation fixture: %v\n%s", err, output)
	}
}
