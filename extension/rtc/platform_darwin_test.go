//gofastr:test-reads render/ios/

package rtc_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func TestIOSAdapterCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("slow: typechecks the UIKit renderer")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("UIKit compilation requires macOS and Xcode")
	}
	if _, err := swiftcheck.SDKPath("iphonesimulator"); err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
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
	mustErr(t, os.WriteFile(catalog, []byte(catalogSrc), 0o600))
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSSimulatorSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	mustErrf(t, err, "prepare UIKit simulator renderer")
	if _, err := pre.CompileExtras(t.Context(), dir, true, nil, catalog, "GofastrRTC.swift"); err != nil {
		t.Fatalf("compile UIKit adapter with renderer: %v", err)
	}
}

func TestIOSFoundationDecodeAndHelpers(t *testing.T) {
	t.Parallel()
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
expect(!coord.takeJoinToken(visible: true, actionID: "tap"), "a session without a join token waits for the person")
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
let delayed = newStage(try call("old", "tap.delayed"))
expect(!delayed.takeJoinToken(visible: true, actionID: "other") && !delayed.takeJoinToken(visible: true, actionID: "tap"), "an unrelated action cannot authorize a join")
let chosen = try call("call-2", "tap.token-1")
var stage = newStage(chosen)
expect(!stage.userJoined, "a session never joins by itself")
expect(stage.takeJoinToken(visible: true, actionID: "tap") && join(stage), "a new token joins")
expect(!stage.applySession(chosen, bridge: bridge) && stage.userJoined && !stage.takeJoinToken(visible: true, actionID: "tap"), "an update keeps the call")
stage.suspend(bridge: bridge)
stage.resume()
stage.applySession(chosen, bridge: bridge)
expect(!stage.takeJoinToken(visible: true, actionID: "tap"), "a paused call waits for a tap")
stage.markEnded(bridge: bridge)
stage.applySession(chosen, bridge: bridge)
expect(!stage.takeJoinToken(visible: true, actionID: "tap"), "an update after Leave never joins")
stage.dispose(bridge: bridge)

stage = newStage(chosen)
expect(!stage.takeJoinToken(visible: true, actionID: "tap"), "going back to a call the person left waits for a tap")
stage.applySession(try call("call-2", "tap.token-2"), bridge: bridge)
expect(stage.takeJoinToken(visible: true, actionID: "tap") && join(stage), "tapping the app's button again joins again")
stage.applySession(try call("call-3", "tap.token-3"), bridge: bridge)
expect(stage.takeJoinToken(visible: true, actionID: "tap") && join(stage), "another call joins")
stage.applySession(chosen, bridge: bridge)
expect(!stage.takeJoinToken(visible: true, actionID: "tap"), "going back to an earlier call waits for a tap")

stage.applySession(try call("call-4", "", state: "ringing"), bridge: bridge)
expect(!stage.takeJoinToken(visible: true, actionID: "tap"), "an incoming call waits for an answer")
expect(!stage.applySession(try call("call-4", "tap.token-4"), bridge: bridge) && stage.takeJoinToken(visible: true, actionID: "tap"), "answering in the app joins the shown call")

stage.applySession(try call("call-5", "tap.token-5"), bridge: bridge)
expect(!stage.takeJoinToken(visible: false, actionID: "tap"), "a stage that opens in the background does not join")
expect(!stage.takeJoinToken(visible: true, actionID: "tap"), "nor when the app is back")
stage.applySession(try call("call-5", "tap.token-6"), bridge: bridge)
expect(join(stage) && !stage.takeJoinToken(visible: true, actionID: "tap"), "a token for a joined call changes nothing")
stage.suspend(bridge: bridge)
stage.resume()
expect(!stage.takeJoinToken(visible: true, actionID: "tap"), "and does not join after a pause")
stage.applySession(try call("call-6", "", state: "ringing"), bridge: bridge)
expect(stage.phase == "ringing", "someone is calling")
stage.applySession(try call("call-7", "", state: "ringing\",\"outgoing\":true,\"title\":\"Call"), bridge: bridge)
expect(stage.phase == "ready" && join(stage), "a call the person started is not incoming")
stage.suspend(bridge: bridge)
expect(stage.phase == "ready", "nor after a pause while it rings")

// Screen sharing and the microphone choice.
func shared(_ id: String, _ extra: String = ",\"screenShare\":true") throws -> GofastrRTCSession {
    try GofastrRTCSession.decode("{\"id\":\"\(id)\",\"state\":\"active\",\"signalingSession\":\"rtc-0123456789abcdef\"\(extra)}")
}
stage = newStage(try shared("share-0", ""))
expect(join(stage) && !stage.canShare(deviceCanShare: true) && !stage.beginShare(deviceCanShare: true), "sharing is off unless the app turns it on")
expect(try shared("share-0", ",\"addedLater\":7").screenShare == nil, "a field from a newer Go side is ignored")
stage.applySession(try shared("share-1"), bridge: bridge)
expect(!stage.beginShare(deviceCanShare: true), "no share before joining")
expect(join(stage) && !stage.beginShare(deviceCanShare: false), "no share where the system cannot capture")
expect(stage.beginShare(deviceCanShare: true) && !stage.beginShare(deviceCanShare: true) && stage.sharePending, "one consent question at a time")
expect(stage.shareStarted() && stage.isSharing && !stage.sharePending, "consent starts the share")
stage.shareEnded()
expect(!stage.isSharing && stage.userJoined && stage.beginShare(deviceCanShare: true), "a stop keeps the call")
stage.shareEnded()
expect(!stage.shareStarted(), "a refused share never starts")
expect(stage.beginShare(deviceCanShare: true) && stage.shareStarted(), "sharing again")
stage.suspend(bridge: bridge)
expect(!stage.isSharing && !stage.userJoined, "the background ends the share with the call")
stage.resume()
expect(join(stage) && stage.beginShare(deviceCanShare: true) && stage.shareStarted(), "sharing in the next call")
stage.markEnded(bridge: bridge)
expect(!stage.isSharing && !stage.canShare(deviceCanShare: true), "the share ends with the call")
stage.dispose(bridge: bridge)

// Consent that comes after the room closed the call starts nothing.
stage = newStage(try shared("share-3"))
expect(join(stage) && stage.beginShare(deviceCanShare: true) && stage.waitsForSystemQuestion, "the stage stays while the system asks about the capture")
stage.setAwaitingSystemPermission(false)
expect(stage.waitsForSystemQuestion, "also after the engine page reports no prompt of its own")
stage.setPhase("disconnected")
expect(!stage.shareStarted() && !stage.isSharing, "consent after the call closed is refused")
stage.shareEnded()
expect(!stage.waitsForSystemQuestion, "an answered question holds nothing")
stage.setPhase("connected")
// The engine reports an empty notice with every state.
stage.setStageNotice("Screen sharing stopped")
stage.setEngineNotice("")
expect(stage.noticeText == "Screen sharing stopped", "the stage's notice stays through engine states")
stage.setEngineNotice("Camera unavailable")
stage.setEngineNotice("")
expect(stage.noticeText == "Screen sharing stopped", "and returns after an engine notice")
stage.clearStageNotice()
expect(stage.noticeText.isEmpty && stage.stageNotice.isEmpty, "until the person uses a control")
stage.setStageNotice("Screen sharing stopped")
stage.markEnded(bridge: bridge)
expect(stage.stageNotice.isEmpty, "not after the call")
stage.dispose(bridge: bridge)
expect(try shared("share-4").microphoneChoice == nil, "the microphone choice is off unless the app turns it on")

expect(GofastrRTCFrameGate.frameSize(width: 1170, height: 2532) == (590, 1280), "a tall screen is scaled to the limit")
expect(GofastrRTCFrameGate.frameSize(width: 721, height: 1281) == (720, 1280), "sides are even")
expect(GofastrRTCFrameGate.frameSize(width: 480, height: 800) == (480, 800), "never scaled up")
var gate = GofastrRTCFrameGate()
expect(gate.offer(nowMilliseconds: 1000) && !gate.offer(nowMilliseconds: 1300), "a frame waits for the engine, the next is dropped")
gate.done()
expect(!gate.offer(nowMilliseconds: 1100) && gate.offer(nowMilliseconds: 1125), "at most eight frames a second")
expect(!gate.offer(nowMilliseconds: 3124) && gate.offer(nowMilliseconds: 3125) && gate.dropped == 3, "a frame the engine never took is given up after two seconds")

let phoneMic = GofastrRTCMicrophone(id: "builtin", name: "iPhone Microphone", isBuiltIn: true)
let budsMic = GofastrRTCMicrophone(id: "bt-1", name: "Buds", isBuiltIn: false)
let mics = GofastrRTCMicrophoneChoice(rememberedID: "bt-1")
expect(!mics.isVisible && mics.chosenMissing, "the remembered microphone is not connected")
expect(!mics.setMicrophones([phoneMic]) && !mics.isVisible, "one microphone is not offered")
expect(!mics.setMicrophones([phoneMic, budsMic, budsMic]) && mics.isVisible && mics.microphones.count == 2 && mics.chosen == budsMic, "the remembered one is used when it is there")
expect(mics.setMicrophones([phoneMic]) && mics.chosen == nil && mics.chosenID == "bt-1", "a chosen microphone that disappears is reported and kept for later")
expect(!mics.setMicrophones([phoneMic]), "reported once")
expect(!mics.choose("nope") && mics.choose("builtin") && mics.chosen == phoneMic, "only a listed microphone can be chosen")
expect(GofastrRTCMicrophoneChoice(rememberedID: "bad\nid").chosenID.isEmpty, "a stored id is checked")
expect(mics.speakerAtCallStart(true) && !mics.speakerAtCallStart(false), "the phone's own microphone keeps the speaker as the call wants it")
mics.setMicrophones([phoneMic, budsMic])
expect(mics.choose("bt-1") && !mics.speakerAtCallStart(true), "a remembered headset that is connected beats the speaker")
mics.setMicrophones([phoneMic])
expect(mics.speakerAtCallStart(true), "not when it is gone")

// 4. Security & bounds rejections.
let invalidPayloads = [
    "{\"id\":\"c1\",\"screenShare\":\"yes\"}",
    "{\"id\":\"c1\",\"microphoneChoice\":1}",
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
	mustErr(t, os.WriteFile(mainFile, []byte(harness), 0o600))
	bin := filepath.Join(dir, "fixture")
	compExt := filepath.Join("..", "..", "render", "ios", "GofastrComponentExtensions.swift")
	if output, err := exec.Command(swiftc, "-o", bin, mainFile, compExt, "GofastrRTC.swift").CombinedOutput(); err != nil {
		t.Fatalf("compile Foundation fixture: %v\n%s", err, output)
	}
	if output, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("run Foundation fixture: %v\n%s", err, output)
	}
}
