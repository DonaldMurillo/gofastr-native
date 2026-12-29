//gofastr:test-reads render/android/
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

func TestAndroidAdapterCompilesAgainstSDK(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	jar := androidJar()
	if jar == "" {
		t.Skip("Android SDK platform android.jar unavailable")
	}
	tmp := t.TempDir()
	bindDir := filepath.Join(tmp, "rtcbind")
	mustErr(t, os.MkdirAll(bindDir, 0o755))
	bindStub := filepath.Join(bindDir, "Rtcbind.java")
	stubSrc := `package rtcbind;

public abstract class Rtcbind {
    public static native String connect(String session);
    public static native String send(String session, String msg);
    public static native String poll(String session);
    public static native void close(String session);
}
`
	mustErr(t, os.WriteFile(bindStub, []byte(stubSrc), 0o600))
	renderer := filepath.Join("..", "..", "render", "android")
	classes := filepath.Join(tmp, "classes")
	mustErr(t, os.MkdirAll(classes, 0o755))
	args := []string{"--release", "11", "-encoding", "UTF-8", "-Xlint:all", "-Xlint:-options", "-Werror",
		"-classpath", jar, "-d", classes,
		bindStub,
		filepath.Join(renderer, "ExtensionHost.java"),
		filepath.Join(renderer, "Extensions.java"),
		"RTCCore.java",
		"GofastrRTCScreen.java",
		"GofastrRTC.java"}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("javac against %s: %v\n%s", filepath.Base(filepath.Dir(jar)), err, output)
	}
}

func TestAndroidCoreOnJVM(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	tmp := t.TempDir()
	testFile := filepath.Join(tmp, "RTCCoreTest.java")
	source := `package dev.gofastr.rtc;

import java.util.ArrayList;
import java.util.Collections;
import java.util.List;

public final class RTCCoreTest {
    static void check(boolean ok, String msg) {
        if (!ok) throw new AssertionError(msg);
    }

    public static void main(String[] args) {
        testValidationAndHelpers();
        testOpaqueOriginAndPermissions();
        testExplicitJoinSuspendAndBridge();
        testShareAndMicrophone();
        System.out.println("RTCCoreTest OK");
    }

    static void testValidationAndHelpers() {
        check(RTCCore.isSafeToken("call-1"), "valid id");
        check(!RTCCore.isSafeToken("../bad"), "reject traversal");
        check(!RTCCore.isSafeToken(""), "reject empty");
        check(!RTCCore.isSafeToken("."), "reject dot");
        check(!RTCCore.isSafeToken(".."), "reject dotdot");

        check(RTCCore.isValidSignalingSession("rtc-0123456789abcdef"), "valid signalingSession");
        check(!RTCCore.isValidSignalingSession("rtc-"), "reject bare rtc-");
        check(!RTCCore.isValidSignalingSession("other-123"), "reject wrong prefix");
        check(!RTCCore.isValidSignalingSession("rtc-../bad"), "reject unsafe session");

        check(RTCCore.isValidServerURL("https://rtc.example.com"), "https serverUrl");
        check(RTCCore.isValidServerURL("http://127.0.0.1:8080"), "loopback http");
        check(RTCCore.isValidServerURL("http://localhost:3000"), "localhost http");
        check(RTCCore.isValidServerURL("http://[::1]:8080"), "ipv6 loopback http");
        check(!RTCCore.isValidServerURL("http://rtc.example.com"), "reject remote http");
        check(!RTCCore.isValidServerURL("https://user:pass@rtc.example.com"), "reject userinfo");
        check(!RTCCore.isValidServerURL("http://localhost.evil.com"), "reject spoofed localhost");
        check(!RTCCore.isValidServerURL("https://rtc.example.com?token=secret"), "reject token query");

        check(RTCCore.isValidWSURL("wss://rtc.example.com/rtc/signal?room=r1"), "wss wsUrl");
        check(RTCCore.isValidWSURL("ws://127.0.0.1:8080/rtc/signal"), "loopback ws");
        check(RTCCore.isValidWSURL("ws://[::1]:8080/rtc/signal"), "ipv6 loopback ws");
        check(!RTCCore.isValidWSURL("ws://rtc.example.com/rtc/signal"), "reject remote ws");
        check(!RTCCore.isValidWSURL("wss://user:pass@rtc.example.com/rtc/signal"), "reject ws userinfo");
        check(!RTCCore.isValidWSURL("wss://rtc.example.com/rtc/signal?token=secret"), "reject wss token");
        check(!RTCCore.isValidWSURL("ws://localhost:8080/rtc/signal?token=secret"), "reject ws token");
        check(!RTCCore.isValidWSURL("wss://rtc.example.com/rtc/signal?access_token=x"), "reject access_token");
        check(!RTCCore.isValidWSURL("wss://rtc.example.com/rtc/signal#frag"), "reject fragment");
        check(!RTCCore.isValidWSURL("https://rtc.example.com/rtc/signal"), "reject https as wsUrl");
        check(!RTCCore.isValidWSURL("ws://localhost.evil.com/rtc/signal"), "reject spoofed ws localhost");

        check("AR".equals(RTCCore.initials("Alex Rivera")), "two-word initials");
        check("SA".equals(RTCCore.initials("Sam")), "one-word initials");
        check("?".equals(RTCCore.initials("   ")), "blank initials");
        check("01:05".equals(RTCCore.formatDuration(65)), "mm:ss");
        check("1:01:01".equals(RTCCore.formatDuration(3661)), "h:mm:ss");
        check(!RTCCore.escapeJSONForScript("</script>").contains("</script>"), "escape script");
        check(RTCCore.isPlainLine("Team Huddle", 128), "valid plain line");
        check(!RTCCore.isPlainLine("Bad\nLine", 128), "reject control char");
        check(!RTCCore.isPlainLine("abcdef", 5), "reject byte limit");

        // Invalid SessionData throws IllegalArgumentException.
        boolean threw = false;
        try {
            new RTCCore.SessionData("call-1", "", "", "direct", "audio", "active", 0, 0, "", "",
                    false, false, "", "", "wss://rtc.example.com/rtc/signal?token=secret", "", false, false, "", "", "", null);
        } catch (IllegalArgumentException expected) {
            threw = true;
        }
        check(threw, "SessionData must reject credential query param in wsUrl");
    }

    static void testOpaqueOriginAndPermissions() {
        check(RTCCore.isOpaqueEngineOrigin("https", "rtc.gofastr.local", -1, null), "default 443 opaque origin");
        check(RTCCore.isOpaqueEngineOrigin("https", "rtc.gofastr.local", 443, null), "explicit 443 opaque origin");
        check(RTCCore.isOpaqueEngineOrigin("HTTPS", "RTC.GOFASTR.LOCAL", 0, null), "case-insensitive opaque origin");
        check(!RTCCore.isOpaqueEngineOrigin("http", "rtc.gofastr.local", 80, null), "reject http downgrade");
        check(!RTCCore.isOpaqueEngineOrigin("https", "rtc.gofastr.local", 8443, null), "reject wrong port");
        check(!RTCCore.isOpaqueEngineOrigin("https", "rtc.example.com", 443, null), "reject serverUrl/foreign origin");
        check(!RTCCore.isOpaqueEngineOrigin("https", "rtc.gofastr.local", 443, "u:p"), "reject userinfo");

        List<String> audioOnly = RTCCore.requiredAndroidPermissions(true, false);
        check(audioOnly.size() == 1 && RTCCore.RECORD_AUDIO_PERMISSION.equals(audioOnly.get(0)), "RECORD_AUDIO required");
        List<String> audioVideo = RTCCore.requiredAndroidPermissions(true, true);
        check(audioVideo.contains(RTCCore.RECORD_AUDIO_PERMISSION) && audioVideo.contains(RTCCore.CAMERA_PERMISSION), "RECORD_AUDIO + CAMERA required");
    }

    static void testExplicitJoinSuspendAndBridge() {
        List<String> connects = new ArrayList<>();
        List<String> sends = new ArrayList<>();
        List<String> polls = new ArrayList<>();
        List<String> closes = new ArrayList<>();

        RTCCore.Bridge mockBridge = new RTCCore.Bridge() {
            @Override public String connect(String s) { connects.add(s); return "{\"ok\":true}"; }
            @Override public String send(String s, String m) { sends.add(s + "|" + m); return "{\"ok\":true}"; }
            @Override public String poll(String s) { polls.add(s); return "{\"ok\":true,\"state\":\"open\"}"; }
            @Override public void close(String s) { closes.add(s); }
        };

        RTCCore.StageState core = new RTCCore.StageState();
        RTCCore.SessionData ringing = new RTCCore.SessionData(
                "call-1", "room-1", "Incoming Call", "direct", "video", "ringing",
                1730000000L, 0L, "u1", "Alex", false, false, "Live",
                "https://rtc.example.com", "", "rtc-0123456789abcdef", true, false, "",
                "leave", "", Collections.emptyList());

        // 1. Mount / applySession MUST NOT auto-join or connect signaling!
        check(core.applySession(ringing, mockBridge), "initial session applied");
        check(!core.isJoined(), "must not auto-join on mount");
        check("ringing".equals(core.phase()), "ringing gate phase");
        check(connects.isEmpty(), "zero signaling connects before user action");
        check(!core.canGrantWebPermission("https", "rtc.gofastr.local", 443, null, true, false, true, true),
                "web permission must be denied before explicit join");

        // 2. Pre-load mute tap preserved before join!
        core.setMuted(true);
        check(core.isMuted(), "pre-join mute preserved");

        // 3. Explicit user Answer/Join connects Go signaling and unlocks permission ONLY for opaque origin!
        check(!core.takeJoinToken(true, "tap"), "a session without a join token waits for the person");
        check(!core.engineReady(mockBridge), "nothing connects before join");
        check(core.requestJoin(true), "explicit join succeeds");
        check(core.isJoined(), "joined true");
        check(core.isMuted(), "pre-load mute stays true after join");
        check(core.isCameraOn(), "video enabled");
        check(connects.isEmpty(), "signaling waits for the engine page and its microphone");
        check(core.engineReady(mockBridge), "ready engine connects");
        check(!core.engineReady(mockBridge), "a repeated ready message changes nothing");
        check(connects.size() == 1 && "rtc-0123456789abcdef".equals(connects.get(0)), "bridge.connect invoked");
        check(core.canGrantWebPermission("https", "rtc.gofastr.local", 443, null, true, true, true, true),
                "opaque origin granted after join + OS perms");
        check(!core.canGrantWebPermission("https", "rtc.example.com", 443, null, true, true, true, true),
                "foreign origin denied even after join");
        check(!core.canGrantWebPermission("https", "rtc.gofastr.local", 443, null, true, false, false, true),
                "missing RECORD_AUDIO denies grant");

        // Send and poll work while joined; oversized send rejected.
        check(core.sendSignaling("{\"kind\":\"status\"}", mockBridge), "valid send succeeds");
        check(sends.size() == 1, "bridge.send called");
        StringBuilder huge = new StringBuilder();
        for (int i = 0; i < RTCCore.MAX_SIGNAL_MSG_BYTES + 10; i++) huge.append('a');
        check(!core.sendSignaling(huge.toString(), mockBridge), "oversized send rejected");
        check(!core.pollSignaling(mockBridge).isEmpty() && polls.size() == 1, "bridge.poll called");

        // 4. suspend() releases media, closes Go signaling via bridge.close(session), and blocks permissions!
        int genBeforeSuspend = core.generation();
        core.suspend(mockBridge);
        check(core.isSuspended(), "suspended true");
        check(!core.isJoined(), "suspend releases joined state");
        check(core.generation() > genBeforeSuspend, "suspend advances generation");
        check(closes.size() == 1 && "rtc-0123456789abcdef".equals(closes.get(0)), "suspend calls bridge.close");
        check(!core.canGrantWebPermission("https", "rtc.gofastr.local", 443, null, true, false, true, true),
                "permission denied while suspended");
        check(!core.requestJoin(false), "cannot join while suspended");
        check(!core.engineReady(mockBridge), "a late ready message after suspend is ignored");

        // 5. resume() clears suspended and allows explicit rejoin, then dispose() closes cleanly.
        core.resume();
        check(!core.isSuspended(), "suspended false after resume");
        check(core.requestJoin(false), "explicit rejoin after resume succeeds");
        check(core.engineReady(mockBridge), "rejoined engine connects");
        check(connects.size() == 2, "rejoin reconnects");
        core.dispose(mockBridge);
        check(closes.size() == 2, "dispose calls bridge.close");
        check(!core.requestJoin(false), "disposed blocks join");

        // 6. A join token works once in this app, whichever stage sees it first.
        RTCCore.StageState stage = new RTCCore.StageState();
        stage.applySession(call("old", "active", "tap.delayed"), mockBridge);
        check(!stage.takeJoinToken(true, "other") && !stage.takeJoinToken(true, "tap"), "an unrelated action uses up a delayed token without joining");
        RTCCore.SessionData chosen = call("call-2", "active", "tap.token-1");
        check(stage.applySession(chosen, mockBridge) && !stage.isJoined(), "applying a session never joins by itself");
        check(stage.takeJoinToken(true, "tap") && stage.requestJoin(false), "a new token joins");
        check(!stage.applySession(chosen, mockBridge) && stage.isJoined() && !stage.takeJoinToken(true, "tap"), "an update keeps the call");
        stage.suspend(mockBridge);
        stage.resume();
        stage.applySession(chosen, mockBridge);
        check(!stage.takeJoinToken(true, "tap"), "a paused call waits for a tap");
        stage.markEnded(mockBridge);
        stage.applySession(chosen, mockBridge);
        check(!stage.takeJoinToken(true, "tap"), "an update after Leave never joins");
        stage.dispose(mockBridge);

        stage = new RTCCore.StageState();
        stage.applySession(chosen, mockBridge);
        check(!stage.takeJoinToken(true, "tap"), "going back to a call the person left waits for a tap");
        stage.applySession(call("call-2", "active", "tap.token-2"), mockBridge);
        check(stage.takeJoinToken(true, "tap") && stage.requestJoin(false), "tapping the app's button again joins again");
        stage.applySession(call("call-3", "active", "tap.token-3"), mockBridge);
        check(stage.takeJoinToken(true, "tap") && stage.requestJoin(false), "another call joins");
        stage.applySession(chosen, mockBridge);
        check(!stage.takeJoinToken(true, "tap"), "going back to an earlier call waits for a tap");

        stage.applySession(call("call-4", "ringing", ""), mockBridge);
        check(!stage.takeJoinToken(true, "tap"), "an incoming call waits for an answer");
        check(!stage.applySession(call("call-4", "active", "tap.token-4"), mockBridge) && stage.takeJoinToken(true, "tap"),
                "answering in the app joins the shown call");

        stage.applySession(call("call-5", "active", "tap.token-5"), mockBridge);
        check(!stage.takeJoinToken(false, "tap"), "a stage that opens while the app is paused does not join");
        check(!stage.takeJoinToken(true, "tap"), "nor when the app is back");
        stage.applySession(call("call-5", "active", "tap.token-6"), mockBridge);
        check(stage.requestJoin(false) && !stage.takeJoinToken(true, "tap"), "a token for a joined call changes nothing");
        stage.suspend(mockBridge);
        stage.resume();
        check(!stage.takeJoinToken(true, "tap"), "and does not join after a pause");
        stage.applySession(call("call-6", "ringing", ""), mockBridge);
        check("ringing".equals(stage.phase()), "someone is calling");
        stage.applySession(call("call-7", "outgoing", ""), mockBridge);
        check("ready".equals(stage.phase()) && stage.requestJoin(false), "a call the person started is not incoming");
        stage.suspend(mockBridge);
        check("ready".equals(stage.phase()), "nor after a pause while it rings");
    }

    private static RTCCore.SessionData sharing(String id, boolean screenShare) {
        return new RTCCore.SessionData(
                id, "room-2", "Call", "direct", "audio", "active", 1730000000L, 0L, "u1", "Alex", false, false, "Live",
                "https://rtc.example.com", "", "rtc-0123456789abcdef", false, false, "", "leave", "", Collections.emptyList(), screenShare, false);
    }

    static void testShareAndMicrophone() {
        final List<String> closed = new ArrayList<>();
        RTCCore.Bridge bridge = new RTCCore.Bridge() {
            public String connect(String s) { return ""; }
            public String send(String s, String m) { return ""; }
            public String poll(String s) { return ""; }
            public void close(String s) { closed.add(s); }
        };
        RTCCore.StageState stage = new RTCCore.StageState();
        stage.applySession(call("share-0", "active", ""), bridge);
        check(stage.requestJoin(false) && !stage.canShare(true) && !stage.beginShare(true), "sharing is off unless the app turns it on");
        stage.applySession(sharing("share-1", true), bridge);
        check(!stage.canShare(true) && !stage.beginShare(true), "no share before joining");
        check(stage.requestJoin(false) && !stage.canShare(false) && !stage.beginShare(false), "no share in a build without the capture service");
        check(stage.canShare(true) && !stage.deferSuspend(), "a call without a share is paused as before");
        closed.clear();
        check(stage.beginShare(true) && !stage.beginShare(true) && stage.isSharePending(), "one consent question at a time");
        check(stage.deferSuspend() && stage.isJoined() && closed.isEmpty(), "the consent dialog pauses the app but keeps the call");
        stage.resume();
        check(stage.shareStarted() && stage.isSharing() && !stage.isSuspendOwed(), "consent starts the share");
        check(stage.deferSuspend() && stage.isJoined() && !stage.isSuspended() && closed.isEmpty(), "a running share keeps the call in the background");
        check(stage.shareEnded() && stage.isSuspendOwed() && !stage.isSharing(), "when the share ends there, the pause is owed");
        check(!stage.deferSuspend(), "and nothing holds it back any more");
        stage.suspend(bridge);
        check(!stage.isJoined() && closed.size() == 1 && !stage.isSuspendOwed(), "the owed pause ends the call like any other");
        stage.resume();
        check(stage.requestJoin(false) && stage.beginShare(true) && stage.deferSuspend(), "asked again in the next call");
        stage.resume();
        check(!stage.shareEnded() && !stage.isSharePending(), "a refused share owes nothing once the person is back");
        check(stage.beginShare(true) && stage.shareStarted(), "sharing again");
        stage.markEnded(bridge);
        check(!stage.isSharing() && !stage.shareEnded() && !stage.canShare(true), "the share ends with the call");
        stage.applySession(sharing("share-2", true), bridge);
        check(stage.requestJoin(false) && stage.beginShare(true) && stage.shareStarted(), "sharing in a second call");
        stage.dispose(bridge);
        check(!stage.isSharing() && !stage.deferSuspend() && !stage.shareStarted(), "and with the component");

        // Consent that comes after the room closed the call starts nothing.
        RTCCore.StageState late = new RTCCore.StageState();
        late.applySession(sharing("share-3", true), bridge);
        check(late.requestJoin(false) && late.beginShare(true), "asking while the call is up");
        late.setPhase("disconnected");
        check(!late.shareStarted() && !late.isSharing() && !late.canShare(true), "consent after the call closed is refused");
        late.shareEnded();
        late.setPhase("connected");
        check(late.beginShare(true) && late.shareStarted(), "a call that is up can share");
        // The engine reports an empty notice with every state. It must not
        // erase what the stage itself said.
        late.setStageNotice("Screen sharing stopped");
        late.setEngineNotice("");
        check("Screen sharing stopped".equals(late.noticeText()), "the stage's notice stays through engine states");
        late.setEngineNotice("Camera unavailable");
        check("Camera unavailable".equals(late.noticeText()), "the engine's own notice is shown");
        late.setEngineNotice("");
        check("Screen sharing stopped".equals(late.noticeText()), "and the stage's notice returns after it");
        late.clearStageNotice();
        late.setEngineNotice("");
        check(late.noticeText().isEmpty(), "until the person uses a control");
        // A share that stops behind another app owes the camera until the person is back.
        late.setCameraOwed(true);
        check(late.takeCameraOwed() && !late.takeCameraOwed(), "the camera comes back once");
        late.setCameraOwed(true);
        late.markEnded(bridge);
        check(!late.takeCameraOwed() && late.stageNotice().isEmpty(), "not after the call");
        check(!sharing("share-4", true).microphoneChoice, "the microphone choice is off unless the app turns it on");

        // The newest refused frame waits and goes out when the gate opens.
        final List<String> released = new ArrayList<>();
        RTCCore.FrameGate slow = new RTCCore.FrameGate();
        RTCCore.LatestFrame<String> frames = new RTCCore.LatestFrame<>(slow, released::add);
        check("f1".equals(frames.offer("f1", 1000)) && frames.offer("f2", 1010) == null && frames.offer("f3", 1020) == null, "one frame goes, the next two wait in turn");
        check(released.size() == 1 && "f2".equals(released.get(0)) && frames.hasWaiting(), "the older waiting frame is let go");
        check(frames.retry(1050) == null && frames.hasWaiting(), "the engine still has the first frame");
        slow.done();
        check(frames.retry(1100) == null, "not before the frame interval");
        check("f3".equals(frames.retry(1125)) && !frames.hasWaiting() && frames.retry(1300) == null, "the last frame of a screen that stopped changing arrives");
        slow.done();
        check("f4".equals(frames.offer("f4", 2000)) && frames.offer("f5", 2001) == null, "more frames");
        frames.clear();
        check(released.size() == 2 && "f5".equals(released.get(1)) && !frames.hasWaiting(), "a stop lets go of the waiting frame");

        int[] big = RTCCore.screenFrameSize(1440, 3120);
        check(big[0] == 590 && big[1] == 1280, "a tall screen is scaled to the limit: " + big[0] + "x" + big[1]);
        int[] wide = RTCCore.screenFrameSize(2560, 1600);
        check(wide[0] == 1280 && wide[1] == 800, "a wide screen too");
        int[] small = RTCCore.screenFrameSize(721, 1281);
        check(small[0] == 720 && small[1] == 1280, "sides are even: " + small[0] + "x" + small[1]);
        check(RTCCore.screenFrameSize(480, 800)[1] == 800 && RTCCore.screenFrameSize(0, -5)[0] == 2, "never scaled up, never empty");

        RTCCore.FrameGate gate = new RTCCore.FrameGate();
        check(gate.offer(1000) && !gate.offer(1300), "a frame waits for the engine, the next is dropped");
        gate.done();
        check(!gate.offer(1100), "at most eight frames a second");
        check(gate.offer(1125) && !gate.offer(3124) && gate.offer(3125), "a frame the engine never took is given up after two seconds");
        check(gate.dropped() == 3, "dropped, not queued: " + gate.dropped());

        RTCCore.Mic phone = new RTCCore.Mic(RTCCore.Mic.PHONE, "");
        RTCCore.Mic wired = new RTCCore.Mic(RTCCore.Mic.WIRED, "");
        RTCCore.Mic buds = new RTCCore.Mic(RTCCore.Mic.BLUETOOTH, "Buds");
        check("Phone".equals(phone.label) && "Wired headset".equals(wired.label) && "Buds".equals(buds.label)
                && "Bluetooth headset".equals(new RTCCore.Mic(RTCCore.Mic.BLUETOOTH, "bad\nname").label), "plain names");
        RTCCore.MicChoice mics = new RTCCore.MicChoice("", false);
        check(!mics.visible() && mics.active() == null, "nothing to choose before the phone reports");
        check(!mics.setMics(Collections.singletonList(phone)) && !mics.visible() && mics.active() == phone, "one microphone is not offered");
        List<RTCCore.Mic> both = new ArrayList<>();
        both.add(phone);
        both.add(buds);
        both.add(buds);
        check(!mics.setMics(both) && mics.visible() && mics.mics().size() == 2 && mics.active() == phone, "Bluetooth is used only when chosen");
        check(!mics.choose("usb:none") && mics.choose(buds.key) && mics.active() == buds && "bluetooth:Buds".equals(mics.chosenKey()), "the person picks the headset");
        mics.setSpeakerOn(true);
        check(mics.active() == phone && mics.chosenKey().equals(buds.key), "the speaker uses the phone's microphone");
        mics.setSpeakerOn(false);
        check(mics.active() == buds, "and the headset is back with the earpiece");
        check(mics.setMics(Collections.singletonList(phone)) && mics.active() == phone && mics.chosenMissing(), "a chosen microphone that disappears falls back and says so");
        check(!mics.setMics(Collections.singletonList(phone)), "said once");
        check(!mics.setMics(both) && mics.active() == buds, "it is used again when it returns");
        mics.setSpeakerOn(true);
        check(mics.choose(buds.key) && !mics.speakerOn() && mics.active() == buds, "choosing a headset turns the speaker off");
        RTCCore.MicChoice remembered = new RTCCore.MicChoice(buds.key, true);
        remembered.setMics(both);
        check(remembered.active() == phone, "a video call starts on the speaker");
        remembered.callStarts();
        check(remembered.active() == buds && !remembered.speakerOn(), "unless a remembered headset is connected");
        List<RTCCore.Mic> plugged = new ArrayList<>();
        plugged.add(phone);
        plugged.add(wired);
        RTCCore.MicChoice fresh = new RTCCore.MicChoice("bad\nkey", false);
        fresh.setMics(plugged);
        check(fresh.chosenKey().isEmpty() && fresh.active() == wired && fresh.hasHeadset(), "a plugged headset is the default");
        check(fresh.choose("phone") && fresh.active() == phone, "and the phone can be chosen instead");
    }

    private static RTCCore.SessionData call(String id, String state, String joinToken) {
        return new RTCCore.SessionData(
                id, "room-2", "Call", "direct", "audio", state.equals("outgoing") ? "ringing" : state,
                1730000000L, 0L, "u1", "Alex", false, false, "Live",
                "https://rtc.example.com", "", "rtc-0123456789abcdef", false, state.equals("outgoing"), joinToken,
                "leave", "", Collections.emptyList());
    }
}
`
	mustErr(t, os.WriteFile(testFile, []byte(source), 0o600))
	classes := filepath.Join(tmp, "classes")
	mustErr(t, os.MkdirAll(classes, 0o755))
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-Xlint:all", "-Xlint:-options", "-Werror",
		"-d", classes, "RTCCore.java", testFile).CombinedOutput(); err != nil {
		t.Fatalf("compile RTCCore JVM tests: %v\n%s", err, output)
	}
	if output, err := exec.Command(java, "-cp", classes, "dev.gofastr.rtc.RTCCoreTest").CombinedOutput(); err != nil {
		t.Fatalf("run RTCCoreTest: %v\n%s", err, output)
	}
}

func androidJar() string {
	var roots []string
	for _, name := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if value := os.Getenv(name); value != "" {
			roots = append(roots, value)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, "Library", "Android", "sdk"), filepath.Join(home, "Android", "Sdk"))
	}
	for _, root := range roots {
		jars, _ := filepath.Glob(filepath.Join(root, "platforms", "android-*", "android.jar"))
		if len(jars) > 0 {
			return jars[len(jars)-1]
		}
	}
	return ""
}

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
