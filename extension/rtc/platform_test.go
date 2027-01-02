//gofastr:test-reads render/android/

package rtc_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
)

func TestAndroidAdapterCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	if output, err := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.rtc.RTCCoreTest")...).CombinedOutput(); err != nil {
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
