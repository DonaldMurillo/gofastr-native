package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/video"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidVideoPictureInPictureBuildGatingAndManifest(t *testing.T) {
	t.Parallel()
	const (
		pipAttr = `android:supportsPictureInPicture="true"`
		pipHook = `protected boolean pictureInPictureEnabled() { return true; }`
	)
	for _, enabled := range []bool{false, true} {
		a := nativeApp(t).forAndroid(34)
		a.PictureInPicture = enabled
		if err := validateDeviceFeatures(a, "android-emu"); err != nil {
			t.Fatalf("enabled=%t android-emu: %v", enabled, err)
		}
		if err := validateDeviceFeatures(a, "android-device"); err != nil {
			t.Fatalf("enabled=%t android-device: %v", enabled, err)
		}
		host, err := render("templates/android/NativeActivity.java.tmpl", a)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(host, []byte(pipHook)) != enabled {
			t.Errorf("enabled=%t: unexpected pictureInPictureEnabled override in NativeActivity", enabled)
		}
		manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
		if err != nil {
			t.Fatal(err)
		}
		wellFormed(t, "Android PiP manifest", manifest)
		if bytes.Contains(manifest, []byte(pipAttr)) != enabled {
			t.Errorf("enabled=%t: unexpected supportsPictureInPicture attribute in manifest", enabled)
		}
		if enabled {
			for _, cfg := range []string{"orientation", "screenSize", "smallestScreenSize", "screenLayout"} {
				if !bytes.Contains(manifest, []byte(cfg)) {
					t.Errorf("PiP manifest missing required configChanges entry %q", cfg)
				}
			}
			if validateDeviceFeatures(a, "ios-sim") == nil || validateDeviceFeatures(a, "ios-device") == nil {
				t.Fatal("iOS accepted --picture-in-picture")
			}
			webview := a
			webview.Renderer = "webview"
			if validateDeviceFeatures(webview, "android-emu") == nil {
				t.Fatal("WebView accepted --picture-in-picture")
			}
		}
	}

	// Verify baseline android inspect profile excludes opt-in picture-in-picture while keeping baseline video ops.
	profiles := inspectProfiles()
	idx := slices.IndexFunc(profiles, func(p inspectProfile) bool { return p.Name == "android" })
	if idx < 0 {
		t.Fatal("missing android inspect profile")
	}
	ops := profiles[idx].Operations[string(nativeui.CapabilityVideo)]
	if !slices.Equal(ops, []string{video.PlayLocal, video.PlayStream, video.Seek}) {
		t.Fatalf("baseline android video ops = %v, want [play-local play-stream seek]", ops)
	}

	// CLI flag gating: doctor and desktop reject --picture-in-picture; native Android dry-run accepts it.
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"doctor", "--platform", "android-emu", "--picture-in-picture"}, &stdout, &stderr); code != 2 {
		t.Fatalf("doctor accepted --picture-in-picture: code=%d stderr=%s", code, &stderr)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"build", "--platform", "windows", "--renderer", "native", "--pkg", "../../examples/gallery/gallerynative", "--picture-in-picture", "--dry-run"}, &stdout, &stderr); code != 2 {
		t.Fatalf("desktop accepted --picture-in-picture: code=%d stderr=%s", code, &stderr)
	}
	stdout.Reset()
	stderr.Reset()
	outDir := filepath.Join(t.TempDir(), "unwritten")
	if code := run(context.Background(), []string{"build", "--platform", "android-emu", "--renderer", "native", "--pkg", "../../examples/gallery/gallerynative", "--picture-in-picture", "--out", outDir, "--dry-run"}, &stdout, &stderr); code != 0 {
		t.Fatalf("native Android dry-run with --picture-in-picture failed: code=%d stderr=%s", code, &stderr)
	}
	if _, err := os.Stat(outDir); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote output directory")
	}
}

func TestAndroidVideoLifecycleWiring(t *testing.T) {
	t.Parallel()
	raw, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(raw)
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	if !strings.Contains(hello, `caps.put(VideoPlayer.CAPABILITY, "available");`) ||
		!strings.Contains(hello, `operations.put(VideoPlayer.CAPABILITY, VideoPlayer.operations(this, pictureInPictureEnabled()));`) {
		t.Fatal("hello must advertise video/v1 and VideoPlayer.operations(this, pictureInPictureEnabled())")
	}
	for _, check := range []struct{ start, end, want string }{
		{"protected void onStop()", "protected void onResume()", "if (inPictureInPictureMode || pipOwner != null)"},
		{"protected void onStop()", "protected void onResume()", "if (current != null) current.suspend(false);"},
		{"public void onPictureInPictureModeChanged(", "private void lockProtectedFrames()", "handlePictureInPictureModeChanged(isInPictureInPictureMode);"},
		{"boolean shouldPreserveVideoForPictureInPicture(", "boolean enterVideoPictureInPicture(", "isActivityInPictureInPictureMode()"},
		{"protected void onPause()", "protected void onSaveInstanceState(", "if(current!=null)current.suspend();"},
		{"private JSONObject connect(", "private JSONObject request(", "omitVideoOperation(hello, videoOps, VideoPlayer.PICTURE_IN_PICTURE)"},
		{"private JSONObject connect(", "private JSONObject request(", "omitUnknownCapability(hello, VideoPlayer.CAPABILITY, message)"},
		{"private JSONObject connect(", "private JSONObject request(", "advertised.remove(VideoPlayer.CAPABILITY);"},
		{"void reconcileComponents()", "void resumeComponents()", `JSONObject videoModel=screen.optJSONObject("video");`},
		{"void reconcileComponents()", "void resumeComponents()", "video.release();"},
		{"void resumeComponents()", "void suspend()", "if(video!=null)video.resume();"},
		{"void suspend()", "void dispose()", "suspend(shouldPreserveVideoForPictureInPicture(this));"},
		{"void suspend()", "void dispose()", "if(video!=null && !keepVideoForPip)video.suspend();"},
		{"void dispose()", "private static class ComponentSlot", "if(video!=null){video.release();video=null;}"},
	} {
		if !strings.Contains(androidJavaSection(t, activity, check.start, check.end), check.want) {
			t.Errorf("%s missing %q", check.start, check.want)
		}
	}
}

func TestAndroidVideoHelloLegacyDowngrade(t *testing.T) {
	t.Parallel()
	raw, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(raw), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "AndroidVideoHelloChecks", `
import java.util.*;

class AndroidVideoHelloChecks {
`+androidHelloCapabilities+`
    static class JSONObject extends LinkedHashMap<String,Object> {
        JSONObject() {}
        JSONObject(Map<String,?> values) { super(values); }
        boolean has(String key) { return containsKey(key); }
        JSONObject getJSONObject(String key) { return (JSONObject) get(key); }
        JSONObject optJSONObject(String key) { return getJSONObject(key); }
        String optString(String key) { return (String) get(key); }
    }
    static class JSONArray extends ArrayList<String> {
        JSONArray(List<String> values) { super(values); }
    }
    static class JSON {
        static JSONObject object(Object... fields) {
            JSONObject result = new JSONObject();
            for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
            return result;
        }
    }

    final int mode; // 0 = reject video/v1, 1 = reject operations field, 2 = reject picture-in-picture op (named), 3 = reject picture-in-picture op (generic)
    int calls;
    AndroidVideoHelloChecks(int mode) { this.mode = mode; }

    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        if (mode == 1 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        JSONObject ops = hello.optJSONObject("operations");
        if (mode == 0 && caps.has(VideoPlayer.CAPABILITY)) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"video/v1\""));
        }
        if ((mode == 2 || mode == 3) && ops != null && ops.has(VideoPlayer.CAPABILITY)) {
            Object raw = ops.get(VideoPlayer.CAPABILITY);
            if (raw instanceof Collection && ((Collection<?>) raw).contains(VideoPlayer.PICTURE_IN_PICTURE)) {
                String msg = mode == 2
                        ? "nativeui: invalid operation \"picture-in-picture\" for capability \"video/v1\""
                        : "nativeui: invalid operation for capability \"video/v1\"";
                return JSON.object("error", JSON.object("message", msg));
            }
        }
        return hello;
    }

    public static void main(String[] args) throws Exception {
        Map<String,String> caps = Map.of("navigation/v1", "available", "editor/v1", "available", VideoPlayer.CAPABILITY, "available");
        Map<String,List<String>> ops = Map.of(VideoPlayer.CAPABILITY, List.of("play-local", "play-stream", "seek", VideoPlayer.PICTURE_IN_PICTURE));

        AndroidVideoHelloChecks rejectVideo = new AndroidVideoHelloChecks(0);
        JSONObject accepted = rejectVideo.connect(caps, ops);
        if (rejectVideo.calls != 2 || accepted.getJSONObject("capabilities").has(VideoPlayer.CAPABILITY)
                || accepted.getJSONObject("operations").has(VideoPlayer.CAPABILITY)) {
            throw new AssertionError("legacy Go runtime video/v1 downgrade failed: " + accepted);
        }

        AndroidVideoHelloChecks legacyCommand = new AndroidVideoHelloChecks(1);
        JSONObject fallback = legacyCommand.connect(caps, ops);
        if (legacyCommand.calls != 2 || fallback.getJSONObject("capabilities").has(VideoPlayer.CAPABILITY)
                || fallback.has("operations")) {
            throw new AssertionError("legacy Go runtime invalid-command downgrade failed: " + fallback);
        }

        for (int m : new int[]{2, 3}) {
            AndroidVideoHelloChecks rejectPip = new AndroidVideoHelloChecks(m);
            JSONObject downgraded = rejectPip.connect(caps, ops);
            List<String> kept = (List<String>) downgraded.getJSONObject("operations").get(VideoPlayer.CAPABILITY);
            if (rejectPip.calls != 2
                    || !"available".equals(downgraded.getJSONObject("capabilities").optString(VideoPlayer.CAPABILITY))
                    || !List.of("play-local", "play-stream", "seek").equals(kept)) {
                throw new AssertionError("selective picture-in-picture downgrade mode=" + m + " failed: " + downgraded);
            }
        }
    }
    `+connect+"\n}")
}

func TestAndroidVideoPlayerFixture(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}

	dir := t.TempDir()
	appDir := filepath.Join(dir, "app")
	outsideDir := filepath.Join(dir, "outside")
	if err := os.MkdirAll(filepath.Join(appDir, "clips"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"clips/intro.mp4", "clips/second.webm", "clips/clip.m4v", "clips/bad.mkv"} {
		if err := os.WriteFile(filepath.Join(appDir, filepath.FromSlash(rel)), []byte("fixture-video"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outsideFile := filepath.Join(outsideDir, "secret.mp4")
	if err := os.WriteFile(outsideFile, []byte("secret-outside-video"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkMode := "no-symlink"
	if err := os.Symlink(outsideFile, filepath.Join(appDir, "clips", "escape.mp4")); err == nil {
		symlinkMode = "symlink"
	} else {
		t.Logf("skipping OS symlink creation check on this host: %v", err)
	}

	// Copy unmodified render/android/VideoPlayer.java and the fixture harness.
	videoPlayerSrc, err := renderandroid.Sources.ReadFile("VideoPlayer.java")
	if err != nil {
		t.Fatal(err)
	}
	fixtureSrc, err := os.ReadFile(filepath.Join("testdata", "AndroidVideoFixture.java"))
	if err != nil {
		t.Fatal(err)
	}

	sources := map[string]string{
		"dev/gofastr/nativeui/VideoPlayer.java":         string(videoPlayerSrc),
		"dev/gofastr/nativeui/AndroidVideoFixture.java": string(fixtureSrc),
	}
	for path, content := range androidVideoStubs {
		sources[path] = content
	}

	srcDir := filepath.Join(dir, "src")
	classesDir := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var files []string
	for rel, content := range sources {
		full := filepath.Join(srcDir, filepath.FromSlash(rel))
		if err := writeSource(full, []byte(content)); err != nil {
			t.Fatal(err)
		}
		files = append(files, full)
	}
	compileArgs := append([]string{"-encoding", "UTF-8", "-d", classesDir}, files...)
	if output, err := exec.Command(javac, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile unmodified VideoPlayer.java fixture: %v\n%s", err, output)
	}

	// Marshal real Go device/video.Player specs and round-trip them into Java.
	mustJSON := func(player video.Player) string {
		t.Helper()
		if err := player.Validate(); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(player)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	localJSON := mustJSON(video.Player{
		LocalPath:             "clips/intro.mp4",
		Title:                 "Intro Clip",
		InitialPositionMillis: 2500,
		Muted:                 true,
		PosterLabel:           "Opening frame",
	})
	streamJSON, refreshedStreamJSON, mutedStreamJSON := androidVideoRefreshConfigs(t)
	autoPlayJSON := mustJSON(video.Player{
		LocalPath: "clips/second.webm",
		Title:     "Looping Clip",
		Loop:      true,
		AutoPlay:  true,
	})

	eventsOut := filepath.Join(dir, "events.jsonl")
	cmd := exec.Command(java, "-cp", classesDir, "dev.gofastr.nativeui.AndroidVideoFixture",
		appDir, eventsOut, symlinkMode, localJSON, streamJSON, autoPlayJSON, refreshedStreamJSON, mutedStreamJSON)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("AndroidVideoFixture failed: %v\n%s", err, output)
	}

	// Validate every playback event emitted by VideoPlayer.java against Go's device/video.PlaybackEvent contract!
	rawEvents, err := os.ReadFile(eventsOut)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawEvents)), "\n")
	if len(lines) < 10 {
		t.Fatalf("expected >= 10 emitted playback events, got %d", len(lines))
	}
	sawPipTrue, sawPipFalse := false, false
	for i, line := range lines {
		var event video.PlaybackEvent
		dec := json.NewDecoder(strings.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&event); err != nil {
			t.Fatalf("event %d (%s): decode failed: %v", i, line, err)
		}
		if err := event.Validate(); err != nil {
			t.Fatalf("event %d (%s): Go contract rejected event: %v", i, line, err)
		}
		if event.PictureInPicture {
			sawPipTrue = true
		} else {
			sawPipFalse = true
		}
	}
	if !sawPipTrue || !sawPipFalse {
		t.Fatalf("expected both pictureInPicture=true and pictureInPicture=false events in wire output, got true=%t false=%t", sawPipTrue, sawPipFalse)
	}
}

func androidVideoRefreshConfigs(t *testing.T) (opened, refreshed, muted string) {
	t.Helper()
	ctx := context.Background()
	player := video.Player{StreamURL: "https://media.example.com/live/demo.mp4", Title: "Live Stream"}
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Video", Video: &player}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := rt.Handle(ctx, nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "hello",
		Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "android",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable,
				nativeui.CapabilityEditor:     nativeui.SupportAvailable,
				nativeui.CapabilityVideo:      nativeui.SupportAvailable,
			},
			Operations: map[nativeui.Capability][]string{nativeui.CapabilityVideo: {video.PlayStream}},
		},
	})
	if hello.Error != nil {
		t.Fatal(hello.Error)
	}
	initial := rt.Handle(ctx, nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: "/",
	})
	refresh := nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "render-media", Connection: hello.Connection, Instance: initial.Instance,
	}
	encode := func(reply nativeui.Reply) string {
		t.Helper()
		if reply.Error != nil || reply.Screen == nil || reply.Screen.Video == nil || *reply.Screen.Video != player {
			t.Fatalf("video reply = %+v, want player %+v", reply, player)
		}
		raw, err := json.Marshal(reply.Screen.Video)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	opened = encode(initial)
	refreshed = encode(rt.Handle(ctx, refresh))
	player.Muted = true
	muted = encode(rt.Handle(ctx, refresh))
	return opened, refreshed, muted
}

func TestAndroidVideoActivityMountVisibility(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}

	activityRaw, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	videoPlayerSrc, err := renderandroid.Sources.ReadFile("VideoPlayer.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(activityRaw)
	videoReconcile := androidJavaSection(t, activity, `            JSONObject videoModel=screen.optJSONObject("video");`, `            Set<String> retained=new HashSet<>();`)
	resumeComponents := androidJavaSection(t, activity, "        void resumeComponents() {", "        void suspend() {")
	suspendMethod := androidJavaSection(t, activity, "        void suspend() {", "        void dispose() {")

	dir := t.TempDir()
	filesDir := filepath.Join(dir, "files")
	appDir := filepath.Join(filesDir, "app")
	if err := os.MkdirAll(filepath.Join(appDir, "clips"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "clips", "intro.mp4"), []byte("fixture-video"), 0o600); err != nil {
		t.Fatal(err)
	}

	harness := `package dev.gofastr.nativeui;

import android.content.Context;
import android.media.AudioManager;
import android.media.MediaPlayer;
import android.os.Handler;
import android.widget.LinearLayout;
import java.io.File;
import java.util.LinkedHashMap;
import java.util.Map;
import org.json.JSONObject;

public class GofastrActivity extends android.app.Activity {
    private final File filesDir;
    final Handler main = new Handler();
    final VideoPlayer.PictureInPictureHost videoPipHost = new VideoPlayer.PictureInPictureHost() {
        @Override public boolean isPictureInPictureSupported() { return false; }
        @Override public boolean enterPictureInPicture(VideoPlayer player, int w, int h) { return false; }
        @Override public void clearPictureInPictureOwner(VideoPlayer player) {}
    };

    GofastrActivity(AudioManager audio, File filesDir) {
        super(audio);
        this.filesDir = filesDir;
    }

    File getFilesDir() { return filesDir; }
    void failure(String msg, Exception e) { throw new RuntimeException(msg, e); }
    boolean shouldPreserveVideoForPictureInPicture(Frame frame) { return false; }

    static class Component { void resume() {} void suspend() {} }
    static class ComponentSlot { final Component component = new Component(); }
    static class Legacy { void suspend() {} }
    static class RevealedRow { void close() {} }
    static class FormControls {
        static class SecureTextControl {
            boolean masked;
            void remask() { masked = true; }
        }
    }

    class Frame {
        JSONObject screen = new JSONObject();
        LinearLayout media = new LinearLayout(GofastrActivity.this);
        Legacy legacy;
        RevealedRow revealedRow;
        VideoPlayer video;
        boolean componentsVisible;
        final Map<String, ComponentSlot> components = new LinkedHashMap<>();
        final Map<String, FormControls.SecureTextControl> secureControls = new LinkedHashMap<>();

        void reconcileVideo() {
` + videoReconcile + `
        }
` + resumeComponents + `
` + suspendMethod + `
    }

    private static void check(boolean cond, String message) {
        if (!cond) throw new AssertionError(message);
    }

    public static void main(String[] args) {
        File filesDir = new File(args[0]);
        JSONObject autoPlayConfig = new JSONObject(args[1]);
        AudioManager audio = new AudioManager();
        GofastrActivity activity = new GofastrActivity(audio, filesDir);

        // Case 1: Frame mounts VideoPlayer while componentsVisible == false.
        // Must NOT call video.resume() until resumeComponents() runs.
        Frame hiddenFrame = activity.new Frame();
        hiddenFrame.screen.put("video", autoPlayConfig);
        hiddenFrame.reconcileVideo();
        check(hiddenFrame.video != null && hiddenFrame.media.children.size() == 1,
                "video player was not mounted into media container");
        hiddenFrame.video.videoSurface().dispatchSurfaceCreated();
        MediaPlayer hiddenMedia = MediaPlayer.latest;
        hiddenMedia.dispatchPrepared(5000);
        check(VideoPlayer.STATE_READY.equals(hiddenFrame.video.state())
                && !hiddenMedia.playing && hiddenMedia.startCount == 0
                && !hiddenFrame.video.hasAudioFocus() && audio.focusRequests == 0,
                "mounting VideoPlayer while componentsVisible==false started playback prematurely");

        // Once the frame becomes visible, resumeComponents() resumes VideoPlayer and starts autoPlay.
        hiddenFrame.resumeComponents();
        check(VideoPlayer.STATE_PLAYING.equals(hiddenFrame.video.state())
                && hiddenMedia.playing && hiddenMedia.startCount == 1
                && hiddenFrame.video.hasAudioFocus() && audio.activeFocusCount == 1,
                "resumeComponents() did not start prepared autoPlay video");

        // Suspending the frame pauses and releases audio focus.
        FormControls.SecureTextControl secret = new FormControls.SecureTextControl();
        hiddenFrame.secureControls.put("password", secret);
        hiddenFrame.suspend();
        check(secret.masked, "suspending a video frame left a secure field visible");
        check(!hiddenFrame.componentsVisible && VideoPlayer.STATE_PAUSED.equals(hiddenFrame.video.state())
                && !hiddenMedia.playing && !hiddenFrame.video.hasAudioFocus() && audio.activeFocusCount == 0,
                "suspend() did not pause active video");

        // Removing video from the screen releases and unmounts it.
        hiddenFrame.screen = new JSONObject();
        hiddenFrame.reconcileVideo();
        check(hiddenFrame.video == null && hiddenFrame.media.children.isEmpty() && hiddenMedia.releaseCount == 1,
                "removing video from screen did not release and detach VideoPlayer");

        // Case 2: Frame is ALREADY visible (componentsVisible == true) when video is first mounted.
        Frame visibleFrame = activity.new Frame();
        visibleFrame.resumeComponents();
        visibleFrame.screen.put("video", autoPlayConfig);
        visibleFrame.reconcileVideo();
        check(visibleFrame.video != null && visibleFrame.media.children.size() == 1,
                "visible frame did not mount video player");
        visibleFrame.video.videoSurface().dispatchSurfaceCreated();
        MediaPlayer visibleMedia = MediaPlayer.latest;
        visibleMedia.dispatchPrepared(5000);
        check(VideoPlayer.STATE_PLAYING.equals(visibleFrame.video.state())
                && visibleMedia.playing && visibleFrame.video.hasAudioFocus(),
                "mounting VideoPlayer while componentsVisible==true did not auto-play on prepare");

        // Reconciling the same video config again updates in place without reloading or resetting position.
        VideoPlayer originalPlayer = visibleFrame.video;
        visibleMedia.position = 1800;
        visibleFrame.reconcileVideo();
        check(visibleFrame.video == originalPlayer && MediaPlayer.latest == visibleMedia && visibleMedia.releaseCount == 0
                && VideoPlayer.STATE_PLAYING.equals(visibleFrame.video.state()) && visibleMedia.position == 1800,
                "reconciling unchanged video config reloaded or reset live playback");

        visibleFrame.suspend();
    }
}
`

	sources := map[string]string{
		"dev/gofastr/nativeui/VideoPlayer.java":     string(videoPlayerSrc),
		"dev/gofastr/nativeui/GofastrActivity.java": harness,
	}
	for path, content := range androidVideoStubs {
		sources[path] = content
	}

	srcDir := filepath.Join(dir, "src")
	classesDir := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var files []string
	for rel, content := range sources {
		full := filepath.Join(srcDir, filepath.FromSlash(rel))
		if err := writeSource(full, []byte(content)); err != nil {
			t.Fatal(err)
		}
		files = append(files, full)
	}
	compileArgs := append([]string{"-encoding", "UTF-8", "-d", classesDir}, files...)
	if output, err := exec.Command(javac, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile GofastrActivity video mount visibility harness: %v\n%s", err, output)
	}

	autoPlayJSON, err := json.Marshal(video.Player{
		LocalPath: "clips/intro.mp4",
		Title:     "Autoplay Clip",
		AutoPlay:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(java, "-cp", classesDir, "dev.gofastr.nativeui.GofastrActivity",
		filesDir, string(autoPlayJSON)).CombinedOutput(); err != nil {
		t.Fatalf("GofastrActivity video mount visibility harness failed: %v\n%s", err, output)
	}
}

var androidVideoStubs = map[string]string{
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
    public void runPending() {
        int count = queue.size();
        for (int i = 0; i < count && !queue.isEmpty(); i++) queue.remove().run();
    }
}`,
	"android/util/DisplayMetrics.java": `package android.util;
public class DisplayMetrics { public float density = 2.0f; }`,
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
	"android/util/Rational.java": `package android.util;
public final class Rational {
    private final int numerator;
    private final int denominator;
    public Rational(int numerator, int denominator) {
        this.numerator = numerator;
        this.denominator = denominator;
    }
    public int getNumerator() { return numerator; }
    public int getDenominator() { return denominator; }
    @Override public String toString() { return numerator + "/" + denominator; }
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
                    throw new IllegalArgumentException("aspectRatio out of Android PiP bounds: " + ratio);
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
    public boolean isInPictureInPictureMode() { return pipMode; }
    public boolean enterPictureInPictureMode(PictureInPictureParams params) {
        enterPipCalls++;
        lastPipParams = params;
        if (enterPipException != null) throw enterPipException;
        if (enterPipResult) pipMode = true;
        return enterPipResult;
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

    public interface OnAudioFocusChangeListener {
        void onAudioFocusChange(int focusChange);
    }

    public boolean grantFocus = true;
    public int focusRequests, api26Requests, api26Abandons, legacyRequests, legacyAbandons, activeFocusCount;
    private final Set<Object> focusOwners = new HashSet<>();
    private OnAudioFocusChangeListener currentListener;

    public int requestAudioFocus(AudioFocusRequest request) {
        focusRequests++;
        if (!grantFocus) return AUDIOFOCUS_REQUEST_FAILED;
        api26Requests++;
        focusOwners.add(request);
        activeFocusCount = focusOwners.size();
        currentListener = request.listener;
        return AUDIOFOCUS_REQUEST_GRANTED;
    }

    public int abandonAudioFocusRequest(AudioFocusRequest request) {
        api26Abandons++;
        focusOwners.remove(request);
        activeFocusCount = focusOwners.size();
        if (currentListener == request.listener) currentListener = null;
        return AUDIOFOCUS_REQUEST_GRANTED;
    }

    public int requestAudioFocus(OnAudioFocusChangeListener listener, int streamType, int durationHint) {
        focusRequests++;
        if (!grantFocus) return AUDIOFOCUS_REQUEST_FAILED;
        legacyRequests++;
        focusOwners.add(listener);
        activeFocusCount = focusOwners.size();
        currentListener = listener;
        return AUDIOFOCUS_REQUEST_GRANTED;
    }

    public int abandonAudioFocus(OnAudioFocusChangeListener listener) {
        legacyAbandons++;
        focusOwners.remove(listener);
        activeFocusCount = focusOwners.size();
        if (currentListener == listener) currentListener = null;
        return AUDIOFOCUS_REQUEST_GRANTED;
    }

    public void dispatchFocusChange(int change) {
        if (currentListener != null) currentListener.onAudioFocusChange(change);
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
    public Uri source;
    public SurfaceHolder display;
    public int duration, position, startCount, releaseCount;
    public float leftVolume = 1f, rightVolume = 1f;
    public boolean looping, preparing, playing, failStart;
    public OnPreparedListener preparedListener;
    public OnCompletionListener completionListener;
    public OnErrorListener errorListener;
    private boolean prepared;

    public MediaPlayer() { latest = this; }
    public void setAudioAttributes(AudioAttributes attributes) {}
    public void setDataSource(Context context, Uri uri) throws IOException { source = uri; }
    public void setDisplay(SurfaceHolder holder) { display = holder; }
    public void setScreenOnWhilePlaying(boolean on) {}
    public void setOnPreparedListener(OnPreparedListener listener) { preparedListener = listener; }
    public void setOnCompletionListener(OnCompletionListener listener) { completionListener = listener; }
    public void setOnErrorListener(OnErrorListener listener) { errorListener = listener; }
    public void setOnVideoSizeChangedListener(OnVideoSizeChangedListener listener) {}
    public void prepareAsync() { preparing = true; }
    public void start() {
        requirePrepared();
        if (failStart) throw new IllegalStateException("cannot start media");
        playing = true;
        startCount++;
    }
    public void pause() { requirePrepared(); playing = false; }
    public void release() { playing = false; releaseCount++; }
    public boolean isPlaying() { requirePrepared(); return playing; }
    public int getCurrentPosition() { requirePrepared(); return position; }
    public int getVideoWidth() { return 640; }
    public int getVideoHeight() { return 360; }
    public int getDuration() { return duration; }
    public void seekTo(int msec) { requirePrepared(); position = msec; }
    public void setVolume(float left, float right) { requirePrepared(); leftVolume = left; rightVolume = right; }
    public void setLooping(boolean looping) { requirePrepared(); this.looping = looping; }

    private void requirePrepared() {
        if (!prepared || releaseCount != 0) throw new IllegalStateException("media player is not prepared");
    }
    public void dispatchPrepared(int duration) {
        if (!preparing) throw new IllegalStateException("media player is not preparing");
        this.duration = duration;
        preparing = false;
        prepared = true;
        if (preparedListener != null) preparedListener.onPrepared(this);
    }
    public void dispatchCompletion() {
        playing = false;
        if (completionListener != null) completionListener.onCompletion(this);
    }
    public void dispatchError(int what, int extra) {
        playing = false;
        if (errorListener != null) errorListener.onError(this, what, extra);
    }
}`,
	"android/view/Gravity.java": `package android.view;
public final class Gravity {
    public static final int NO_GRAVITY = 0, CENTER_VERTICAL = 16, CENTER_HORIZONTAL = 1, CENTER = 17;
}`,
	"android/view/ViewGroup.java": `package android.view;
import android.content.Context;
import java.util.ArrayList;
import java.util.List;
public class ViewGroup extends View {
    public static class LayoutParams {
        public static final int MATCH_PARENT = -1, WRAP_CONTENT = -2;
        public int width, height;
        public LayoutParams(int w, int h) { this.width = w; this.height = h; }
    }
    public final List<View> children = new ArrayList<>();
    public ViewGroup(Context context) { super(context); }
    public int getChildCount() { return children.size(); }
    public View getChildAt(int index) { return children.get(index); }
    public void addView(View child) { children.add(child); }
    public void addView(View child, int index) { children.add(index, child); }
    public void addView(View child, LayoutParams params) { child.setLayoutParams(params); children.add(child); }
    public void removeView(View child) { children.remove(child); }
}`,
	"android/view/View.java": `package android.view;
import android.content.Context;
public class View {
    public static final int VISIBLE = 0, GONE = 8;
    public static final int ACCESSIBILITY_LIVE_REGION_POLITE = 1;
    public interface OnClickListener { void onClick(View v); }
    public Object tag;
    public int visibility = VISIBLE;
    public boolean enabled = true;
    public CharSequence contentDescription;
    public OnClickListener clickListener;
    public ViewGroup.LayoutParams layoutParams;
    public View(Context context) {}
    public void setTag(Object tag) { this.tag = tag; }
    public int getVisibility() { return visibility; }
    public void setVisibility(int visibility) { this.visibility = visibility; }
    public void setEnabled(boolean enabled) { this.enabled = enabled; }
    public void setContentDescription(CharSequence desc) { this.contentDescription = desc; }
    public CharSequence getContentDescription() { return contentDescription; }
    public void setAccessibilityLiveRegion(int mode) {}
    public void setOnClickListener(OnClickListener listener) { this.clickListener = listener; }
    public void performClick() { if (enabled && clickListener != null) clickListener.onClick(this); }
    public ViewGroup.LayoutParams getLayoutParams() { return layoutParams; }
    public void setLayoutParams(ViewGroup.LayoutParams params) { this.layoutParams = params; }
    public void requestLayout() {}
    protected void onMeasure(int widthMeasureSpec, int heightMeasureSpec) {}
    public int getMeasuredWidth() { return 0; }
    public int getMeasuredHeight() { return 0; }
    protected void setMeasuredDimension(int width, int height) {}
}`,
	"android/widget/LinearLayout.java": `package android.widget;
import android.content.Context;
import android.view.View;
import android.view.ViewGroup;
public class LinearLayout extends ViewGroup {
    public static final int HORIZONTAL = 0, VERTICAL = 1;
    public static class LayoutParams extends ViewGroup.LayoutParams {
        public int gravity;
        public LayoutParams(int w, int h) { super(w, h); }
    }
    public int gravity;
    public LinearLayout(Context context) { super(context); }
    public void setOrientation(int orientation) {}
    public void setGravity(int gravity) { this.gravity = gravity; }
}`,
	"android/widget/TextView.java": `package android.widget;
import android.content.Context;
import android.view.View;
public class TextView extends View {
    public CharSequence text = "";
    public int maxLines = Integer.MAX_VALUE;
    public TextView(Context context) { super(context); }
    public void setText(CharSequence text) { this.text = text; }
    public void setTextSize(float size) {}
    public void setMaxLines(int maxLines) { this.maxLines = maxLines; }
}`,
	"android/widget/Button.java": `package android.widget;
import android.content.Context;
public class Button extends TextView {
    public Button(Context context) { super(context); }
}`,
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
    public OnSeekBarChangeListener listener;
    public SeekBar(Context context) { super(context); }
    public void setMax(int max) { this.max = max; }
    public void setProgress(int progress) { this.progress = progress; }
    public void setOnSeekBarChangeListener(OnSeekBarChangeListener listener) { this.listener = listener; }
    public void simulateUserSeek(int target) {
        progress = target;
        if (listener != null) listener.onProgressChanged(this, target, true);
    }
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
    public void dispatchSurfaceCreated() {
        if (callback != null) callback.surfaceCreated(holder);
    }
    public void dispatchSurfaceDestroyed() {
        if (callback != null) callback.surfaceDestroyed(holder);
    }
}`,
	"org/json/JSONObject.java": `package org.json;
import java.util.LinkedHashMap;
import java.util.Map;

public class JSONObject {
    private final Map<String, Object> fields = new LinkedHashMap<>();

    public JSONObject() {}

    public JSONObject(String source) {
        parse(source);
    }

    public void put(String key, Object value) { fields.put(key, value); }

    public String optString(String key, String fallback) {
        Object value = fields.get(key);
        return value instanceof String ? (String) value : fallback;
    }

    public long optLong(String key, long fallback) {
        Object value = fields.get(key);
        return value instanceof Number ? ((Number) value).longValue() : fallback;
    }

    public boolean optBoolean(String key, boolean fallback) {
        Object value = fields.get(key);
        return value instanceof Boolean ? (Boolean) value : fallback;
    }

    public JSONObject optJSONObject(String key) {
        Object value = fields.get(key);
        return value instanceof JSONObject ? (JSONObject) value : null;
    }

    @Override public String toString() {
        StringBuilder out = new StringBuilder("{");
        boolean first = true;
        for (Map.Entry<String, Object> entry : fields.entrySet()) {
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
            fields.put(key, val);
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
                    case 'u':
                        sb.append((char) Integer.parseInt(s.substring(idx[0], idx[0] + 4), 16));
                        idx[0] += 4;
                        break;
                    default: throw new IllegalArgumentException("Bad escape: " + esc);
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
