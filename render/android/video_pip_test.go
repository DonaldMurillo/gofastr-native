package android_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/video"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func javaSectionBetween(t *testing.T, source, start, end string) string {
	t.Helper()
	i := strings.Index(source, start)
	if i < 0 {
		t.Fatalf("missing start marker %q", start)
	}
	j := strings.Index(source[i:], end)
	if j < 0 {
		t.Fatalf("missing end marker %q after %q", end, start)
	}
	return source[i : i+j]
}

func writeJavaFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return full
}

func TestAndroidVideoPictureInPictureJVM(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}

	videoPlayerSrc, err := renderandroid.Sources.ReadFile("VideoPlayer.java")
	if err != nil {
		t.Fatal(err)
	}
	activityRaw, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(activityRaw)

	pipMethods := javaSectionBetween(t, activity, "    boolean isActivityInPictureInPictureMode() {", "    @Override public void onPictureInPictureModeChanged(")
	pipChanged := javaSectionBetween(t, activity, "    void handlePictureInPictureModeChanged(boolean entering) {", "    private void lockProtectedFrames() {")
	frameSuspend := javaSectionBetween(t, activity, "        void suspend() {", "        void dispose() {")
	connectMethods := javaSectionBetween(t, activity, "    private JSONObject connect(", "    private JSONObject request(")

	dir := t.TempDir()
	appDir := filepath.Join(dir, "app")
	if err := os.MkdirAll(filepath.Join(appDir, "clips"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "clips", "intro.mp4"), []byte("pip-fixture-video"), 0o600); err != nil {
		t.Fatal(err)
	}

	harness := `package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.PictureInPictureParams;
import android.content.Context;
import android.media.AudioManager;
import android.media.MediaPlayer;
import android.os.Build;
import android.os.Handler;
import android.view.View;
import android.widget.LinearLayout;
import java.io.File;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.*;
import org.json.JSONArray;
import org.json.JSONObject;

public class VideoPipHarness extends Activity {
    static class MotionSensors { static final String CAPABILITY = "motion/v1"; }
    static class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static class Grids { static final String CAPABILITY = "grid/v1"; }
    static class RichText { static final String CAPABILITY = "rich-text/v1"; }
    static class PhotoLibrary { static final String CAPABILITY = "photos/v1"; static final String LIBRARY = "library"; }
    static class NfcReader { static final String CAPABILITY = "nfc/v1"; }
    static class Passkeys { static final String CAPABILITY = "passkeys/v1"; }
    static class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
    static class BluetoothLE {
        static final String CAPABILITY = "bluetooth-le/v1";
        static final String GATT_CAPABILITY = "bluetooth-le-gatt/v1";
        static final String SCAN = "scan";
        static final String CONNECT = "connect";
    }
    static class Legacy { void suspend() {} }
    static class RevealedRow { void close() {} }
    static class Component { void suspend() {} }
    static class ComponentSlot { final Component component = new Component(); }
    static class FormControls {
        static class SecureTextControl {
            boolean masked;
            void remask() { masked = true; }
        }
    }
    static class JSON {
        static JSONObject object(Object... fields) {
            JSONObject result = new JSONObject();
            for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
            return result;
        }
    }

    boolean destroyed;
    boolean finishing;
    boolean foreground = true;
    boolean videoPictureInPictureAllowed = true;
    boolean inPictureInPictureMode;
    VideoPlayer pipOwner;
    Frame current;
    final LinearLayout bar = new LinearLayout(this);
    final LinearLayout tabs = new LinearLayout(this);
    int toolbarCalls;
    final List<String> emittedEvents = new ArrayList<>();

    int helloMode; // 0 = accept, 1 = reject picture-in-picture named, 2 = reject video/v1 op generic, 3 = reject video/v1 capability
    int helloCalls;

    final VideoPlayer.PictureInPictureHost videoPipHost = new VideoPlayer.PictureInPictureHost() {
        @Override public boolean isPictureInPictureSupported() {
            return videoPictureInPictureAllowed && !destroyed && !isFinishing();
        }
        @Override public boolean enterPictureInPicture(VideoPlayer player, int videoWidth, int videoHeight) {
            return enterVideoPictureInPicture(player, videoWidth, videoHeight);
        }
        @Override public void clearPictureInPictureOwner(VideoPlayer player) {
            clearVideoPictureInPictureOwner(player);
        }
    };

    VideoPipHarness(AudioManager audio) { super(audio); }

    @Override public boolean isFinishing() { return finishing; }
    void toolbar() {
        toolbarCalls++;
        tabs.setVisibility(inPictureInPictureMode ? View.GONE : View.VISIBLE);
        if (inPictureInPictureMode) bar.setVisibility(View.GONE);
    }

    JSONObject command(JSONObject request) throws Exception {
        helloCalls++;
        JSONObject hello = request.getJSONObject("hello");
        JSONObject caps = hello.getJSONObject("capabilities");
        JSONObject ops = hello.optJSONObject("operations");
        if (helloMode == 3 && caps.has(VideoPlayer.CAPABILITY)) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"video/v1\""));
        }
        if ((helloMode == 1 || helloMode == 2) && ops != null && ops.has(VideoPlayer.CAPABILITY)) {
            Object raw = ops.get(VideoPlayer.CAPABILITY);
            if (raw instanceof Collection && ((Collection<?>) raw).contains(VideoPlayer.PICTURE_IN_PICTURE)) {
                String msg = helloMode == 1
                        ? "nativeui: invalid operation \"picture-in-picture\" for capability \"video/v1\""
                        : "nativeui: invalid operation for capability \"video/v1\"";
                return JSON.object("error", JSON.object("message", msg));
            }
        }
        return hello;
    }

    void simulateOnPause() {
        foreground = false;
        if (current != null) current.suspend();
    }

    void simulateOnStop() {
        if (inPictureInPictureMode || pipOwner != null) {
            handlePictureInPictureModeChanged(false);
        }
        if (current != null) current.suspend(false);
    }

    class Frame {
        JSONObject screen = new JSONObject();
        boolean retired;
        boolean modal;
        boolean componentsVisible = true;
        Legacy legacy;
        RevealedRow revealedRow;
        VideoPlayer video;
        final Map<String, ComponentSlot> components = new LinkedHashMap<>();
        final Map<String, FormControls.SecureTextControl> secureControls = new LinkedHashMap<>();

` + frameSuspend + `
    }

` + pipMethods + `
` + pipChanged + `
` + connectMethods + `

    private static void check(boolean cond, String message) {
        if (!cond) throw new AssertionError(message);
    }

    public static void main(String[] args) throws Exception {
        File appDir = new File(args[0]).getCanonicalFile();
        File eventsOut = new File(args[1]);
        JSONObject pipConfig = new JSONObject(args[2]);
        JSONObject inlineConfig = new JSONObject(args[3]);

        // 1. Availability gating: opt-in + FEATURE_PICTURE_IN_PICTURE + API 26+.
        AudioManager gateAudio = new AudioManager();
        VideoPipHarness gate = new VideoPipHarness(gateAudio);
        Build.VERSION.SDK_INT = 25;
        gate.packageManager.pictureInPictureSupported = true;
        check(!VideoPlayer.supportsPictureInPicture(gate, true), "API 25 must reject PiP");
        check(VideoPlayer.operations(gate, true).equals(List.of("play-local", "play-stream", "seek")), "API 25 ops");

        Build.VERSION.SDK_INT = 26;
        check(!VideoPlayer.supportsPictureInPicture(gate, false), "opt-in=false must reject PiP");
        gate.packageManager.pictureInPictureSupported = false;
        check(!VideoPlayer.supportsPictureInPicture(gate, true), "missing FEATURE_PICTURE_IN_PICTURE must reject PiP");
        gate.packageManager.pictureInPictureSupported = true;
        check(VideoPlayer.supportsPictureInPicture(gate, true), "API 26 + opt-in + feature must allow PiP");
        check(VideoPlayer.operations(gate, true).equals(List.of("play-local", "play-stream", "seek", "picture-in-picture")),
                "PiP ops missing picture-in-picture");
        Build.VERSION.SDK_INT = 34;

        // 2. Selective legacy hello downgrade strips only picture-in-picture while preserving play-local/play-stream/seek.
        Map<String,String> caps = Map.of("navigation/v1", "available", "editor/v1", "available", VideoPlayer.CAPABILITY, "available");
        Map<String,List<String>> ops = Map.of(VideoPlayer.CAPABILITY, List.of("play-local", "play-stream", "seek", VideoPlayer.PICTURE_IN_PICTURE));
        for (int m : new int[]{1, 2}) {
            VideoPipHarness h = new VideoPipHarness(new AudioManager());
            h.helloMode = m;
            JSONObject accepted = h.connect(caps, ops);
            List<String> kept = (List<String>) accepted.getJSONObject("operations").get(VideoPlayer.CAPABILITY);
            check(h.helloCalls == 2 && "available".equals(accepted.getJSONObject("capabilities").optString(VideoPlayer.CAPABILITY))
                    && List.of("play-local", "play-stream", "seek").equals(kept),
                    "selective PiP downgrade mode=" + m + " failed: " + accepted);
        }

        // 3. Aspect-ratio clamping across extreme and edge dimensions.
        int[][] aspectCases = new int[][]{
                {0, 0, 16, 9}, {-10, 50, 16, 9}, {1920, 0, 16, 9},
                {1920, 1080, 16, 9}, {1080, 1920, 9, 16},
                {5000, 1000, 239, 100}, {100, 900, 100, 239},
                {239, 100, 239, 100}, {100, 239, 100, 239},
                {Integer.MAX_VALUE, 1, 239, 100}, {1, Integer.MAX_VALUE, 100, 239},
        };
        for (int[] tc : aspectCases) {
            int[] got = VideoPlayer.clampAspectRatio(tc[0], tc[1]);
            check(got[0] == tc[2] && got[1] == tc[3], "clampAspectRatio mismatch for " + tc[0] + "x" + tc[1]);
            PictureInPictureParams params = VideoPlayer.Api26.buildPictureInPictureParams(tc[0], tc[1]);
            check(params.aspectRatio.getNumerator() == tc[2] && params.aspectRatio.getDenominator() == tc[3],
                    "PictureInPictureParams mismatch for " + tc[0] + "x" + tc[1]);
        }

        // 4. Full Activity + VideoPlayer PiP lifecycle: enter, onPause preservation, chrome hide/restore, onStop teardown.
        AudioManager audio = new AudioManager();
        VideoPipHarness host = new VideoPipHarness(audio);
        Frame frame = host.new Frame();
        host.current = frame;
        VideoPlayer player = new VideoPlayer(host, appDir, new Handler(), pipConfig,
                event -> host.emittedEvents.add(event.toString()), host.videoPipHost);
        frame.video = player;
        player.resume();
        player.videoSurface().dispatchSurfaceCreated();
        MediaPlayer mp = MediaPlayer.latest;
        mp.videoWidth = 5000;
        mp.videoHeight = 1000; // Ultra-wide -> must clamp cleanly to 239/100!
        mp.dispatchPrepared(12000);
        player.play();
        check(VideoPlayer.STATE_PLAYING.equals(player.state()) && mp.playing && player.hasAudioFocus(),
                "player did not enter playing state");
        check(player.pictureInPictureButton().visibility == View.VISIBLE && player.pictureInPictureButton().enabled,
                "PiP button should be visible for opted-in playing video");

        // Exception safety: IllegalStateException, SecurityException, UnsupportedOperationException do not crash or leak pipOwner.
        for (RuntimeException ex : new RuntimeException[]{
                new IllegalStateException("activity paused"),
                new SecurityException("pip denied"),
                new UnsupportedOperationException("pip unsupported")}) {
            host.enterPipException = ex;
            check(!player.enterPictureInPicture(), "exception " + ex.getClass().getSimpleName() + " must return false");
            check(host.pipOwner == null && !host.inPictureInPictureMode, "exception leaked pipOwner");
        }
        host.enterPipException = null;

        // Enter PiP: verify clamped Rational(239, 100), chrome hidden, PlaybackEvent emitted with pictureInPicture:true.
        check(player.enterPictureInPicture(), "enterPictureInPicture failed");
        check(host.lastPipParams != null
                && host.lastPipParams.aspectRatio.getNumerator() == 239
                && host.lastPipParams.aspectRatio.getDenominator() == 100,
                "ultra-wide video was not clamped to 239/100");
        host.handlePictureInPictureModeChanged(true);
        check(host.inPictureInPictureMode && host.pipOwner == player && player.isInPictureInPictureMode(),
                "PiP mode not active after onPictureInPictureModeChanged(true)");
        check(host.bar.visibility == View.GONE && host.tabs.visibility == View.GONE
                && player.titleView().visibility == View.GONE && player.controlsBar().visibility == View.GONE
                && player.seekBar().visibility == View.GONE,
                "activity/player chrome not hidden during PiP");

        // onPause during PiP MUST preserve video playback & audio focus while still remasking secure fields!
        FormControls.SecureTextControl secret = new FormControls.SecureTextControl();
        frame.secureControls.put("pin", secret);
        host.simulateOnPause();
        check(secret.masked, "onPause during PiP must still remask secure fields");
        check(VideoPlayer.STATE_PLAYING.equals(player.state()) && mp.playing && player.hasAudioFocus() && audio.activeFocusCount == 1,
                "onPause during PiP paused playback or dropped audio focus!");

        // Expanding back from PiP restores chrome, keeps playing, emits pictureInPicture:false.
        host.pipMode = false;
        host.handlePictureInPictureModeChanged(false);
        host.foreground = true;
        check(!host.inPictureInPictureMode && host.pipOwner == null && !player.isInPictureInPictureMode(),
                "PiP exit did not clear mode/owner");
        check(host.bar.visibility == View.VISIBLE && host.tabs.visibility == View.VISIBLE
                && player.titleView().visibility == View.VISIBLE && player.controlsBar().visibility == View.VISIBLE
                && player.seekBar().visibility == View.VISIBLE,
                "PiP exit did not restore chrome");
        check(VideoPlayer.STATE_PLAYING.equals(player.state()) && mp.playing && player.hasAudioFocus(),
                "expanding from PiP interrupted playback");

        // Re-enter PiP, then simulate PiP dismiss (onStop) -> pauses playback, releases focus, clears PiP owner!
        check(player.enterPictureInPicture(), "re-enter PiP failed");
        host.handlePictureInPictureModeChanged(true);
        host.simulateOnPause();
        check(mp.playing && player.hasAudioFocus(), "second PiP pause interrupted playback");
        host.pipMode = false;
        host.simulateOnStop();
        check(!host.inPictureInPictureMode && host.pipOwner == null && !player.isInPictureInPictureMode()
                && VideoPlayer.STATE_PAUSED.equals(player.state()) && !mp.playing && !player.hasAudioFocus()
                && audio.activeFocusCount == 0,
                "onStop / PiP dismiss did not pause playback and release focus");

        // 5. Detached, retired, modal, protected, non-owner, and disposed players CANNOT enter PiP!
        host.foreground = true;
        player.resume();
        player.play();

        // Single active PiP owner enforcement: another player cannot steal PiP while owner is set.
        VideoPlayer detached = new VideoPlayer(host, appDir, new Handler(), pipConfig, null, host.videoPipHost);
        detached.resume();
        detached.videoSurface().dispatchSurfaceCreated();
        MediaPlayer.latest.dispatchPrepared(5000);
        check(!detached.enterPictureInPicture(), "detached player entered PiP");

        // Modal frame cannot enter Activity PiP.
        frame.modal = true;
        check(!player.enterPictureInPicture(), "modal frame player entered PiP");
        frame.modal = false;

        // Protected frame cannot enter PiP.
        frame.screen.put("protection", new JSONObject("{\"lockRoute\":\"/lock\"}"));
        check(!player.enterPictureInPicture(), "protected frame player entered PiP");
        frame.screen = new JSONObject();

        // Retired frame cannot enter PiP.
        frame.retired = true;
        check(!player.enterPictureInPicture(), "retired frame player entered PiP");
        frame.retired = false;

        // Inline (allowPictureInPicture=false) player hides PiP button and cannot enter PiP.
        VideoPlayer inlinePlayer = new VideoPlayer(host, appDir, new Handler(), inlineConfig, null, host.videoPipHost);
        frame.video = inlinePlayer;
        inlinePlayer.resume();
        inlinePlayer.videoSurface().dispatchSurfaceCreated();
        MediaPlayer.latest.dispatchPrepared(5000);
        check(inlinePlayer.pictureInPictureButton().visibility == View.GONE && !inlinePlayer.enterPictureInPicture(),
                "inline player with allowPictureInPicture=false entered PiP");
        inlinePlayer.release();

        // Disposed player cannot enter PiP and clears ownership cleanly.
        frame.video = player;
        check(player.enterPictureInPicture(), "enter PiP before dispose failed");
        host.handlePictureInPictureModeChanged(true);
        player.release();
        check(host.pipOwner == null && !host.inPictureInPictureMode && !player.enterPictureInPicture(),
                "disposed player did not clear PiP owner or allowed re-entry");
        detached.release();

        Files.write(eventsOut.toPath(), String.join("\n", host.emittedEvents).getBytes(StandardCharsets.UTF_8));
    }
}
`

	srcDir := filepath.Join(dir, "src")
	classesDir := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := []string{
		writeJavaFile(t, srcDir, "dev/gofastr/nativeui/VideoPlayer.java", string(videoPlayerSrc)),
		writeJavaFile(t, srcDir, "dev/gofastr/nativeui/VideoPipHarness.java", harness),
	}
	for rel, content := range videoPipStubs {
		files = append(files, writeJavaFile(t, srcDir, rel, content))
	}

	compileArgs := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classesDir}, files...)
	if out, err := exec.Command(javac, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile VideoPipHarness failed: %v\n%s", err, out)
	}

	pipJSON, err := json.Marshal(video.Player{
		LocalPath:             "clips/intro.mp4",
		Title:                 "PiP Clip",
		AllowPictureInPicture: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	inlineJSON, err := json.Marshal(video.Player{
		LocalPath: "clips/intro.mp4",
		Title:     "Inline Clip",
	})
	if err != nil {
		t.Fatal(err)
	}

	eventsOut := filepath.Join(dir, "pip-events.jsonl")
	if out, err := exec.Command(java, "-cp", classesDir, "dev.gofastr.nativeui.VideoPipHarness",
		appDir, eventsOut, string(pipJSON), string(inlineJSON)).CombinedOutput(); err != nil {
		t.Fatalf("VideoPipHarness failed: %v\n%s", err, out)
	}

	// Verify wire JSON round-trip of all emitted PlaybackEvents (both pictureInPicture: true and false) with device/video.
	rawEvents, err := os.ReadFile(eventsOut)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawEvents)), "\n")
	if len(lines) < 6 {
		t.Fatalf("expected >= 6 playback events, got %d", len(lines))
	}
	sawTrue, sawFalse := false, false
	for i, line := range lines {
		var event video.PlaybackEvent
		dec := json.NewDecoder(strings.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&event); err != nil {
			t.Fatalf("event %d (%s): decode failed: %v", i, line, err)
		}
		if err := event.Validate(); err != nil {
			t.Fatalf("event %d (%s): invalid PlaybackEvent: %v", i, line, err)
		}
		if event.PictureInPicture {
			sawTrue = true
		} else {
			sawFalse = true
		}
	}
	if !sawTrue || !sawFalse {
		t.Fatalf("expected both pictureInPicture=true and pictureInPicture=false events, got true=%t false=%t", sawTrue, sawFalse)
	}
}

func TestAndroidVideoPictureInPictureCompilesAgainstSDK(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	androidJar, api := findLocalAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK android.jar unavailable")
	}

	videoPlayerSrc, err := renderandroid.Sources.ReadFile("VideoPlayer.java")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src")
	classesDir := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	videoFile := writeJavaFile(t, srcDir, "dev/gofastr/nativeui/VideoPlayer.java", string(videoPlayerSrc))
	args := []string{"--release", "11", "-encoding", "UTF-8", "-classpath", androidJar, "-d", classesDir, videoFile}
	if out, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("VideoPlayer.java failed to compile against android-%d SDK: %v\n%s", api, err, out)
	}
	for _, cls := range []string{"VideoPlayer", "VideoPlayer$Api26", "VideoPlayer$PictureInPictureHost", "VideoPlayer$VideoSurface"} {
		if _, err := os.Stat(filepath.Join(classesDir, "dev", "gofastr", "nativeui", cls+".class")); err != nil {
			t.Fatalf("expected compiled class %s.class: %v", cls, err)
		}
	}
	t.Logf("VideoPlayer.java compiled cleanly against Android SDK API %d", api)
}

func findLocalAndroidJar() (string, int) {
	var candidates []string
	for _, key := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if v := os.Getenv(key); v != "" {
			candidates = append(candidates, v)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
			candidates = append(candidates, filepath.Join(localAppData, "Android", "Sdk"))
		}
		candidates = append(candidates,
			filepath.Join(home, "Library", "Android", "sdk"),
			filepath.Join(home, "Android", "Sdk"),
		)
	}
	for _, root := range candidates {
		platformsDir := filepath.Join(root, "platforms")
		entries, err := os.ReadDir(platformsDir)
		if err != nil {
			continue
		}
		bestAPI := 0
		bestJar := ""
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "android-") {
				continue
			}
			n, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "android-"))
			if err != nil || n < 26 {
				continue
			}
			jar := filepath.Join(platformsDir, entry.Name(), "android.jar")
			if info, err := os.Stat(jar); err == nil && !info.IsDir() && n > bestAPI {
				bestAPI = n
				bestJar = jar
			}
		}
		if bestJar != "" {
			return bestJar, bestAPI
		}
	}
	return "", 0
}

var videoPipStubs = map[string]string{
	"android/os/Build.java": `package android.os;
public class Build {
    public static class VERSION { public static int SDK_INT = 34; }
}`,
	"android/os/Handler.java": `package android.os;
import java.util.ArrayDeque;
public class Handler {
    public final ArrayDeque<Runnable> queue = new ArrayDeque<>();
    public boolean postDelayed(Runnable task, long delayMillis) { return queue.add(task); }
    public void removeCallbacks(Runnable task) { queue.remove(task); }
}`,
	"android/util/DisplayMetrics.java": `package android.util;
public class DisplayMetrics { public float density = 2.0f; }`,
	"android/util/Rational.java": `package android.util;
public final class Rational {
    private final int numerator;
    private final int denominator;
    public Rational(int numerator, int denominator) { this.numerator = numerator; this.denominator = denominator; }
    public int getNumerator() { return numerator; }
    public int getDenominator() { return denominator; }
}`,
	"android/content/res/Resources.java": `package android.content.res;
import android.util.DisplayMetrics;
public class Resources {
    private final DisplayMetrics metrics = new DisplayMetrics();
    public DisplayMetrics getDisplayMetrics() { return metrics; }
}`,
	"android/content/pm/PackageManager.java": `package android.content.pm;
public class PackageManager {
    public static final String FEATURE_PICTURE_IN_PICTURE = "android.software.picture_in_picture";
    public boolean pictureInPictureSupported = true;
    public boolean hasSystemFeature(String name) {
        return FEATURE_PICTURE_IN_PICTURE.equals(name) && pictureInPictureSupported;
    }
}`,
	"android/content/Context.java": `package android.content;
import android.content.pm.PackageManager;
import android.content.res.Resources;
import android.media.AudioManager;
public class Context {
    public static final String AUDIO_SERVICE = "audio";
    private final AudioManager audioManager;
    private final Resources resources = new Resources();
    public PackageManager packageManager = new PackageManager();
    public Context(AudioManager audioManager) { this.audioManager = audioManager; }
    public Object getSystemService(String name) { return AUDIO_SERVICE.equals(name) ? audioManager : null; }
    public Resources getResources() { return resources; }
    public PackageManager getPackageManager() { return packageManager; }
}`,
	"android/app/PictureInPictureParams.java": `package android.app;
import android.util.Rational;
public final class PictureInPictureParams {
    public final Rational aspectRatio;
    private PictureInPictureParams(Rational aspectRatio) { this.aspectRatio = aspectRatio; }
    public static final class Builder {
        private Rational aspectRatio;
        public Builder setAspectRatio(Rational ratio) {
            if (ratio != null) {
                double value = (double) ratio.getNumerator() / (double) ratio.getDenominator();
                if (value < 100.0 / 239.0 - 1e-9 || value > 239.0 / 100.0 + 1e-9) {
                    throw new IllegalArgumentException("aspectRatio out of bounds");
                }
            }
            this.aspectRatio = ratio;
            return this;
        }
        public PictureInPictureParams build() { return new PictureInPictureParams(aspectRatio); }
    }
}`,
	"android/app/Activity.java": `package android.app;
import android.content.Context;
import android.media.AudioManager;
public class Activity extends Context {
    public boolean pipMode;
    public boolean enterPipResult = true;
    public RuntimeException enterPipException;
    public PictureInPictureParams lastPipParams;
    public int enterPipCalls;
    public Activity(AudioManager audioManager) { super(audioManager); }
    public boolean isFinishing() { return false; }
    public boolean isInPictureInPictureMode() { return pipMode; }
    public boolean enterPictureInPictureMode(PictureInPictureParams params) {
        enterPipCalls++;
        lastPipParams = params;
        if (enterPipException != null) throw enterPipException;
        if (enterPipResult) pipMode = true;
        return enterPipResult;
    }
}`,
	"android/net/Uri.java": `package android.net;
import java.io.File;
public final class Uri {
    private final String value;
    private Uri(String value) { this.value = value; }
    public static Uri parse(String value) { return new Uri(value); }
    public static Uri fromFile(File value) { return new Uri(value.toURI().toString()); }
    @Override public String toString() { return value; }
}`,
	"android/media/AudioAttributes.java": `package android.media;
public final class AudioAttributes {
    public static final int USAGE_MEDIA = 1;
    public static final int CONTENT_TYPE_MOVIE = 3;
    public static final class Builder {
        public Builder setUsage(int usage) { return this; }
        public Builder setContentType(int contentType) { return this; }
        public AudioAttributes build() { return new AudioAttributes(); }
    }
}`,
	"android/media/AudioFocusRequest.java": `package android.media;
public final class AudioFocusRequest {
    final AudioManager.OnAudioFocusChangeListener listener;
    private AudioFocusRequest(AudioManager.OnAudioFocusChangeListener listener) { this.listener = listener; }
    public static final class Builder {
        private AudioManager.OnAudioFocusChangeListener listener;
        public Builder(int focusGain) {}
        public Builder setAudioAttributes(AudioAttributes attributes) { return this; }
        public Builder setOnAudioFocusChangeListener(AudioManager.OnAudioFocusChangeListener listener) {
            this.listener = listener;
            return this;
        }
        public AudioFocusRequest build() { return new AudioFocusRequest(listener); }
    }
}`,
	"android/media/AudioManager.java": `package android.media;
import java.util.HashSet;
import java.util.Set;
public class AudioManager {
    public static final int STREAM_MUSIC = 3;
    public static final int AUDIOFOCUS_GAIN_TRANSIENT = 2;
    public static final int AUDIOFOCUS_REQUEST_FAILED = 0;
    public static final int AUDIOFOCUS_REQUEST_GRANTED = 1;
    public static final int AUDIOFOCUS_LOSS = -1;
    public static final int AUDIOFOCUS_LOSS_TRANSIENT = -2;
    public static final int AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK = -3;
    public interface OnAudioFocusChangeListener { void onAudioFocusChange(int focusChange); }
    public int activeFocusCount;
    private final Set<Object> focusOwners = new HashSet<>();
    public int requestAudioFocus(AudioFocusRequest request) {
        focusOwners.add(request);
        activeFocusCount = focusOwners.size();
        return AUDIOFOCUS_REQUEST_GRANTED;
    }
    public int abandonAudioFocusRequest(AudioFocusRequest request) {
        focusOwners.remove(request);
        activeFocusCount = focusOwners.size();
        return AUDIOFOCUS_REQUEST_GRANTED;
    }
    public int requestAudioFocus(OnAudioFocusChangeListener listener, int streamType, int durationHint) {
        focusOwners.add(listener);
        activeFocusCount = focusOwners.size();
        return AUDIOFOCUS_REQUEST_GRANTED;
    }
    public int abandonAudioFocus(OnAudioFocusChangeListener listener) {
        focusOwners.remove(listener);
        activeFocusCount = focusOwners.size();
        return AUDIOFOCUS_REQUEST_GRANTED;
    }
}`,
	"android/media/MediaPlayer.java": `package android.media;
import android.content.Context;
import android.net.Uri;
import android.view.SurfaceHolder;
import java.io.IOException;
public class MediaPlayer {
    public static final int MEDIA_ERROR_SERVER_DIED = 100;
    public static final int MEDIA_ERROR_IO = -1004;
    public static final int MEDIA_ERROR_MALFORMED = -1007;
    public static final int MEDIA_ERROR_UNSUPPORTED = -1010;
    public static final int MEDIA_ERROR_TIMED_OUT = -110;
    public interface OnPreparedListener { void onPrepared(MediaPlayer mp); }
    public interface OnCompletionListener { void onCompletion(MediaPlayer mp); }
    public interface OnErrorListener { boolean onError(MediaPlayer mp, int what, int extra); }
    public interface OnVideoSizeChangedListener { void onVideoSizeChanged(MediaPlayer mp, int width, int height); }
    public static MediaPlayer latest;
    public int duration, position, videoWidth = 640, videoHeight = 360, releaseCount;
    public boolean playing;
    public OnPreparedListener preparedListener;
    private boolean prepared;
    public MediaPlayer() { latest = this; }
    public void setAudioAttributes(AudioAttributes attributes) {}
    public void setDataSource(Context context, Uri uri) throws IOException {}
    public void setDisplay(SurfaceHolder holder) {}
    public void setScreenOnWhilePlaying(boolean on) {}
    public void setOnPreparedListener(OnPreparedListener listener) { preparedListener = listener; }
    public void setOnCompletionListener(OnCompletionListener listener) {}
    public void setOnErrorListener(OnErrorListener listener) {}
    public void setOnVideoSizeChangedListener(OnVideoSizeChangedListener listener) {}
    public void prepareAsync() {}
    public void start() { if (!prepared) throw new IllegalStateException(); playing = true; }
    public void pause() { if (!prepared) throw new IllegalStateException(); playing = false; }
    public void release() { playing = false; releaseCount++; }
    public boolean isPlaying() { return playing; }
    public int getCurrentPosition() { return position; }
    public int getVideoWidth() { return videoWidth; }
    public int getVideoHeight() { return videoHeight; }
    public int getDuration() { return duration; }
    public void seekTo(int msec) { position = msec; }
    public void setVolume(float left, float right) {}
    public void setLooping(boolean looping) {}
    public void dispatchPrepared(int duration) {
        this.duration = duration;
        this.prepared = true;
        if (preparedListener != null) preparedListener.onPrepared(this);
    }
}`,
	"android/view/Gravity.java": `package android.view;
public final class Gravity { public static final int CENTER_VERTICAL = 16, CENTER_HORIZONTAL = 1; }`,
	"android/view/View.java": `package android.view;
import android.content.Context;
public class View {
    public static final int VISIBLE = 0, GONE = 8;
    public static final int ACCESSIBILITY_LIVE_REGION_POLITE = 1;
    public interface OnClickListener { void onClick(View v); }
    public int visibility = VISIBLE;
    public boolean enabled = true;
    public CharSequence contentDescription;
    public OnClickListener clickListener;
    public View(Context context) {}
    public void setTag(Object tag) {}
    public void setVisibility(int visibility) { this.visibility = visibility; }
    public void setEnabled(boolean enabled) { this.enabled = enabled; }
    public void setContentDescription(CharSequence desc) { this.contentDescription = desc; }
    public CharSequence getContentDescription() { return contentDescription; }
    public void setAccessibilityLiveRegion(int mode) {}
    public void setOnClickListener(OnClickListener listener) { this.clickListener = listener; }
    public void performClick() { if (enabled && clickListener != null) clickListener.onClick(this); }
    public void requestLayout() {}
    protected void onMeasure(int widthMeasureSpec, int heightMeasureSpec) {}
    public int getMeasuredWidth() { return 0; }
    public int getMeasuredHeight() { return 0; }
    protected void setMeasuredDimension(int width, int height) {}
}`,
	"android/widget/LinearLayout.java": `package android.widget;
import android.content.Context;
import android.view.View;
import java.util.ArrayList;
import java.util.List;
public class LinearLayout extends View {
    public static final int HORIZONTAL = 0, VERTICAL = 1;
    public static class LayoutParams {
        public static final int MATCH_PARENT = -1, WRAP_CONTENT = -2;
        public int gravity;
        public LayoutParams(int w, int h) {}
    }
    public final List<View> children = new ArrayList<>();
    public LinearLayout(Context context) { super(context); }
    public void setOrientation(int orientation) {}
    public void setGravity(int gravity) {}
    public void addView(View child) { children.add(child); }
    public void addView(View child, LayoutParams params) { children.add(child); }
}`,
	"android/widget/TextView.java": `package android.widget;
import android.content.Context;
import android.view.View;
public class TextView extends View {
    public CharSequence text = "";
    public TextView(Context context) { super(context); }
    public void setText(CharSequence text) { this.text = text; }
    public void setTextSize(float size) {}
}`,
	"android/widget/Button.java": `package android.widget;
import android.content.Context;
public class Button extends TextView { public Button(Context context) { super(context); } }`,
	"android/widget/SeekBar.java": `package android.widget;
import android.content.Context;
import android.view.View;
public class SeekBar extends View {
    public interface OnSeekBarChangeListener {
        void onProgressChanged(SeekBar seekBar, int progress, boolean fromUser);
        void onStartTrackingTouch(SeekBar seekBar);
        void onStopTrackingTouch(SeekBar seekBar);
    }
    public int max, progress;
    public SeekBar(Context context) { super(context); }
    public void setMax(int max) { this.max = max; }
    public void setProgress(int progress) { this.progress = progress; }
    public void setOnSeekBarChangeListener(OnSeekBarChangeListener listener) {}
}`,
	"android/view/SurfaceHolder.java": `package android.view;
public interface SurfaceHolder {
    interface Callback {
        void surfaceCreated(SurfaceHolder holder);
        void surfaceChanged(SurfaceHolder holder, int format, int width, int height);
        void surfaceDestroyed(SurfaceHolder holder);
    }
    void addCallback(Callback cb);
    void removeCallback(Callback cb);
}`,
	"android/view/SurfaceView.java": `package android.view;
import android.content.Context;
public class SurfaceView extends View {
    private SurfaceHolder.Callback callback;
    private final SurfaceHolder holder = new SurfaceHolder() {
        @Override public void addCallback(Callback cb) { callback = cb; }
        @Override public void removeCallback(Callback cb) { if (callback == cb) callback = null; }
    };
    public SurfaceView(Context context) { super(context); }
    public SurfaceHolder getHolder() { return holder; }
    public void dispatchSurfaceCreated() { if (callback != null) callback.surfaceCreated(holder); }
    public void dispatchSurfaceDestroyed() { if (callback != null) callback.surfaceDestroyed(holder); }
}`,
	"org/json/JSONArray.java": `package org.json;
import java.util.ArrayList;
import java.util.Collection;
public class JSONArray extends ArrayList<String> {
    public JSONArray(Collection<String> values) { super(values); }
}`,
	"org/json/JSONObject.java": `package org.json;
import java.util.LinkedHashMap;
import java.util.Map;
public class JSONObject extends LinkedHashMap<String, Object> {
    public JSONObject() {}
    public JSONObject(Map<String, ?> values) { super(values); }
    public JSONObject(String source) { parse(source); }
    public boolean has(String key) { return containsKey(key); }
    public JSONObject getJSONObject(String key) { return (JSONObject) get(key); }
    public JSONObject optJSONObject(String key) {
        Object value = get(key);
        return value instanceof JSONObject ? (JSONObject) value : null;
    }
    public String optString(String key) { return optString(key, ""); }
    public String optString(String key, String fallback) {
        Object value = get(key);
        return value instanceof String ? (String) value : fallback;
    }
    public long optLong(String key, long fallback) {
        Object value = get(key);
        return value instanceof Number ? ((Number) value).longValue() : fallback;
    }
    public boolean optBoolean(String key, boolean fallback) {
        Object value = get(key);
        return value instanceof Boolean ? (Boolean) value : fallback;
    }
    @Override public String toString() {
        StringBuilder out = new StringBuilder("{");
        boolean first = true;
        for (Map.Entry<String, Object> entry : entrySet()) {
            if (!first) out.append(',');
            first = false;
            out.append('"').append(escape(entry.getKey())).append("\":");
            Object val = entry.getValue();
            if (val instanceof String) out.append('"').append(escape((String) val)).append('"');
            else out.append(val);
        }
        return out.append('}').toString();
    }
    private static String escape(String text) {
        return text.replace("\\", "\\\\").replace("\"", "\\\"").replace("\n", "\\n").replace("\r", "\\r");
    }
    private void parse(String source) {
        int[] idx = new int[]{0};
        skipWs(source, idx);
        if (idx[0] >= source.length() || source.charAt(idx[0]) != '{') throw new IllegalArgumentException("Expected {");
        idx[0]++;
        skipWs(source, idx);
        if (idx[0] < source.length() && source.charAt(idx[0]) == '}') return;
        while (idx[0] < source.length()) {
            skipWs(source, idx);
            String key = readString(source, idx);
            skipWs(source, idx);
            if (source.charAt(idx[0]++) != ':') throw new IllegalArgumentException("Expected :");
            skipWs(source, idx);
            Object val = readValue(source, idx);
            put(key, val);
            skipWs(source, idx);
            char next = source.charAt(idx[0]++);
            if (next == '}') return;
            if (next != ',') throw new IllegalArgumentException("Expected , or }");
        }
    }
    private static void skipWs(String s, int[] idx) {
        while (idx[0] < s.length() && Character.isWhitespace(s.charAt(idx[0]))) idx[0]++;
    }
    private static String readString(String s, int[] idx) {
        if (s.charAt(idx[0]++) != '"') throw new IllegalArgumentException("Expected string");
        StringBuilder sb = new StringBuilder();
        while (idx[0] < s.length()) {
            char c = s.charAt(idx[0]++);
            if (c == '"') return sb.toString();
            if (c == '\\') {
                char esc = s.charAt(idx[0]++);
                switch (esc) {
                    case '"': case '\\': case '/': sb.append(esc); break;
                    case 'n': sb.append('\n'); break;
                    case 'r': sb.append('\r'); break;
                    case 't': sb.append('\t'); break;
                    default: throw new IllegalArgumentException("Bad escape");
                }
            } else sb.append(c);
        }
        throw new IllegalArgumentException("Unterminated string");
    }
    private static Object readValue(String s, int[] idx) {
        char c = s.charAt(idx[0]);
        if (c == '"') return readString(s, idx);
        if (s.startsWith("true", idx[0])) { idx[0] += 4; return Boolean.TRUE; }
        if (s.startsWith("false", idx[0])) { idx[0] += 5; return Boolean.FALSE; }
        if (s.startsWith("null", idx[0])) { idx[0] += 4; return null; }
        int start = idx[0];
        if (c == '-') idx[0]++;
        while (idx[0] < s.length() && Character.isDigit(s.charAt(idx[0]))) idx[0]++;
        return Long.parseLong(s.substring(start, idx[0]));
    }
}`,
}
