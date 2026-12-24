//gofastr:test-reads render/android/

package rtc_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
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
	if err := os.MkdirAll(bindDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bindStub := filepath.Join(bindDir, "Rtcbind.java")
	stubSrc := `package rtcbind;

public abstract class Rtcbind {
    public static native String connect(String session);
    public static native String send(String session, String msg);
    public static native String poll(String session);
    public static native void close(String session);
}
`
	if err := os.WriteFile(bindStub, []byte(stubSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	renderer := filepath.Join("..", "..", "render", "android")
	classes := filepath.Join(tmp, "classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		t.Fatal(err)
	}
	args := []string{"--release", "11", "-encoding", "UTF-8", "-Xlint:all", "-Xlint:-options", "-Werror",
		"-classpath", jar, "-d", classes,
		bindStub,
		filepath.Join(renderer, "ExtensionHost.java"),
		filepath.Join(renderer, "Extensions.java"),
		"RTCCore.java",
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
        check(!core.takeJoinToken(true), "a session without a join token waits for the person");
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
        RTCCore.SessionData chosen = call("call-2", "active", "token-1");
        check(stage.applySession(chosen, mockBridge) && !stage.isJoined(), "applying a session never joins by itself");
        check(stage.takeJoinToken(true) && stage.requestJoin(false), "a new token joins");
        check(!stage.applySession(chosen, mockBridge) && stage.isJoined() && !stage.takeJoinToken(true), "an update keeps the call");
        stage.suspend(mockBridge);
        stage.resume();
        stage.applySession(chosen, mockBridge);
        check(!stage.takeJoinToken(true), "a paused call waits for a tap");
        stage.markEnded(mockBridge);
        stage.applySession(chosen, mockBridge);
        check(!stage.takeJoinToken(true), "an update after Leave never joins");
        stage.dispose(mockBridge);

        stage = new RTCCore.StageState();
        stage.applySession(chosen, mockBridge);
        check(!stage.takeJoinToken(true), "going back to a call the person left waits for a tap");
        stage.applySession(call("call-2", "active", "token-2"), mockBridge);
        check(stage.takeJoinToken(true) && stage.requestJoin(false), "tapping the app's button again joins again");
        stage.applySession(call("call-3", "active", "token-3"), mockBridge);
        check(stage.takeJoinToken(true) && stage.requestJoin(false), "another call joins");
        stage.applySession(chosen, mockBridge);
        check(!stage.takeJoinToken(true), "going back to an earlier call waits for a tap");

        stage.applySession(call("call-4", "ringing", ""), mockBridge);
        check(!stage.takeJoinToken(true), "an incoming call waits for an answer");
        check(!stage.applySession(call("call-4", "active", "token-4"), mockBridge) && stage.takeJoinToken(true),
                "answering in the app joins the shown call");

        stage.applySession(call("call-5", "active", "token-5"), mockBridge);
        check(!stage.takeJoinToken(false), "a stage that opens while the app is paused does not join");
        check(!stage.takeJoinToken(true), "nor when the app is back");
        stage.applySession(call("call-5", "active", "token-6"), mockBridge);
        check(stage.requestJoin(false) && !stage.takeJoinToken(true), "a token for a joined call changes nothing");
        stage.suspend(mockBridge);
        stage.resume();
        check(!stage.takeJoinToken(true), "and does not join after a pause");
        stage.applySession(call("call-6", "ringing", ""), mockBridge);
        check("ringing".equals(stage.phase()), "someone is calling");
        stage.applySession(call("call-7", "outgoing", ""), mockBridge);
        check("ready".equals(stage.phase()) && stage.requestJoin(false), "a call the person started is not incoming");
        stage.suspend(mockBridge);
        check("ready".equals(stage.phase()), "nor after a pause while it rings");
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
	if err := os.WriteFile(testFile, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	classes := filepath.Join(tmp, "classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		t.Fatal(err)
	}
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
