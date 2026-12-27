package android_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/video"
)

func TestAndroidVideoPictureInPictureJVM(t *testing.T) {
	t.Parallel()
	requireJDK(t)
	activity := readAndroidSrc(t, "GofastrActivity.java")
	pipHostDecl := javaSectionBetween(t, activity, "    private final VideoPlayer.PictureInPictureHost videoPipHost =", "    private volatile long clipboardGeneration;")
	pipMethods := javaSectionBetween(t, activity, "    boolean isActivityInPictureInPictureMode() {", "    @Override public void onPictureInPictureModeChanged(")
	pipChanged := javaSectionBetween(t, activity, "    void handlePictureInPictureModeChanged(boolean entering) {", "    private void lockProtectedFrames() {")
	framePipLayout := javaSectionBetween(t, activity, "        void enterPictureInPictureLayout(VideoPlayer player) {", "        void build() {")
	frameSuspend := javaSectionBetween(t, activity, "        void suspend() {", "        void dispose() {")
	connectMethods := javaSectionBetween(t, activity, "    private JSONObject connect(", "    private JSONObject request(")

	dir := t.TempDir()
	appDir := filepath.Join(dir, "app")
	must(t, os.MkdirAll(filepath.Join(appDir, "clips"), 0o755))
	must(t, os.WriteFile(filepath.Join(appDir, "clips", "intro.mp4"), []byte("pip-fixture-video"), 0o600))

	harness := `package dev.gofastr.nativeui;
import android.app.*; import android.content.Context; import android.media.*; import android.os.*;
import android.view.*; import android.widget.*; import java.io.File; import java.nio.charset.StandardCharsets;
import java.nio.file.Files; import java.util.*; import org.json.*;

public class VideoPipHarness extends Activity {
` + androidConnectPeers + `
    static class Legacy { void suspend() {} }
    static class RevealedRow { void close() {} }
    static class Component { void suspend() {} }
    static class ComponentSlot { final Component component = new Component(); }
    static class FormControls { static class SecureTextControl { boolean masked; void remask() { masked = true; } } }
    static class JSON {
        static JSONObject object(Object... fields) {
            JSONObject r = new JSONObject();
            for (int i = 0; i < fields.length; i += 2) r.put((String) fields[i], fields[i + 1]);
            return r;
        }
    }
    boolean destroyed, finishing, foreground = true, videoPictureInPictureAllowed = true, inPictureInPictureMode;
    VideoPlayer pipOwner; Frame pipFrame, current;
    final LinearLayout bar = new LinearLayout(this), tabs = new LinearLayout(this);
    int toolbarCalls, helloMode, helloCalls;
    final List<String> emittedEvents = new ArrayList<>();
` + strings.Replace(pipHostDecl, "private final VideoPlayer.PictureInPictureHost videoPipHost =", "final VideoPlayer.PictureInPictureHost videoPipHost =", 1) + `
    VideoPipHarness(AudioManager audio) { super(audio); }
    @Override public boolean isFinishing() { return finishing; }
    void toolbar() { toolbarCalls++; tabs.setVisibility(inPictureInPictureMode ? View.GONE : View.VISIBLE); bar.setVisibility(inPictureInPictureMode ? View.GONE : View.VISIBLE); }
    JSONObject command(JSONObject request) throws Exception {
        helloCalls++;
        JSONObject hello = request.getJSONObject("hello"), caps = hello.getJSONObject("capabilities"), ops = hello.optJSONObject("operations");
        if (helloMode == 3 && caps.has(VideoPlayer.CAPABILITY)) return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"video/v1\""));
        if ((helloMode == 1 || helloMode == 2) && ops != null && ops.has(VideoPlayer.CAPABILITY)) {
            Object raw = ops.get(VideoPlayer.CAPABILITY);
            if (raw instanceof Collection && ((Collection<?>) raw).contains(VideoPlayer.PICTURE_IN_PICTURE)) {
                String msg = helloMode == 1 ? "nativeui: invalid operation \"picture-in-picture\" for capability \"video/v1\"" : "nativeui: invalid operation for capability \"video/v1\"";
                return JSON.object("error", JSON.object("message", msg));
            }
        }
        return hello;
    }
    void simulateOnPause() { foreground = false; if (current != null) current.suspend(); }
    void simulateOnStop() { if (inPictureInPictureMode || pipOwner != null) handlePictureInPictureModeChanged(false); if (current != null) current.suspend(false); }
    void simulateShow(Frame next) {
        if (current != null && current != next) {
            if (pipOwner != null && current.video == pipOwner) clearVideoPictureInPictureOwner(pipOwner);
            else if (current.pipIsolated) current.exitPictureInPictureLayout(current.video);
            if (current.scroll != null) current.scrollY = current.scroll.getScrollY();
            current.suspend(false);
        }
        current = next; toolbar();
    }
    void exitOsPip() { pipMode = false; handlePictureInPictureModeChanged(false); }
    boolean lastEventPip() { return new JSONObject(emittedEvents.get(emittedEvents.size() - 1)).optBoolean("pictureInPicture", true); }
    static final class Session {
        final AudioManager audio = new AudioManager();
        final VideoPipHarness h = new VideoPipHarness(audio);
        final Frame f = h.new Frame();
        final TextView intro = new TextView(h);
        final VideoPlayer p;
        final MediaPlayer mp;
        Session(File appDir, JSONObject cfg, int scrollY, int duration, boolean play) {
            f.content.addView(intro, 0); if (scrollY > 0) f.scroll.scrollTo(0, scrollY); h.current = f;
            p = new VideoPlayer(h, appDir, new Handler(), cfg, ev -> h.emittedEvents.add(ev.toString()), h.videoPipHost);
            f.mountVideo(p); p.resume(); p.videoSurface().dispatchSurfaceCreated();
            mp = MediaPlayer.latest;
            if (duration > 0) { mp.dispatchPrepared(duration); if (play) p.play(); }
        }
        void enterPip(String label) { check(p.enterPictureInPicture(), label + " enter PiP"); h.handlePictureInPictureModeChanged(true); }
    }
    class Frame {
        JSONObject screen = new JSONObject(); int scrollY, pipSavedScrollY, pipContentPadLeft, pipContentPadTop, pipContentPadRight, pipContentPadBottom;
        boolean retired, modal, componentsVisible = true, pipIsolated;
        ScrollView scroll = new ScrollView(VideoPipHarness.this);
        LinearLayout content = new LinearLayout(VideoPipHarness.this), composerBar, rows = new LinearLayout(VideoPipHarness.this), media = new LinearLayout(VideoPipHarness.this);
        Legacy legacy; RevealedRow revealedRow; VideoPlayer video;
        ViewGroup.LayoutParams pipContentLayoutParams, pipMediaLayoutParams, pipVideoLayoutParams;
        final IdentityHashMap<View, Integer> pipHiddenViews = new IdentityHashMap<>();
        final Map<String, ComponentSlot> components = new LinkedHashMap<>();
        final Map<String, FormControls.SecureTextControl> secureControls = new LinkedHashMap<>();
        Frame() {
            content.setPadding(40, 24, 40, 56);
            scroll.addView(content, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
            content.addView(rows, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
            content.addView(media, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        }
        void mountVideo(VideoPlayer player) { video = player; media.addView(player.view(), new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT)); }
` + framePipLayout + frameSuspend + `    }
` + pipMethods + pipChanged + connectMethods + `
    private static void check(boolean cond, String message) { if (!cond) throw new AssertionError(message); }
    public static void main(String[] args) throws Exception {
        File appDir = new File(args[0]).getCanonicalFile(), eventsOut = new File(args[1]);
        JSONObject pipConfig = new JSONObject(args[2]), inlineConfig = new JSONObject(args[3]);

        // 1. Availability gating: opt-in + FEATURE_PICTURE_IN_PICTURE + API 26+.
        VideoPipHarness gate = new VideoPipHarness(new AudioManager());
        Build.VERSION.SDK_INT = 25; gate.packageManager.pictureInPictureSupported = true;
        check(!VideoPlayer.supportsPictureInPicture(gate, true) && VideoPlayer.operations(gate, true).equals(List.of("play-local", "play-stream", "seek")), "API 25");
        Build.VERSION.SDK_INT = 26;
        check(!VideoPlayer.supportsPictureInPicture(gate, false), "opt-in=false");
        gate.packageManager.pictureInPictureSupported = false; check(!VideoPlayer.supportsPictureInPicture(gate, true), "no feature");
        gate.packageManager.pictureInPictureSupported = true;
        check(VideoPlayer.supportsPictureInPicture(gate, true) && VideoPlayer.operations(gate, true).equals(List.of("play-local", "play-stream", "seek", "picture-in-picture")), "API 26+");
        Build.VERSION.SDK_INT = 34;

        // 2. Selective legacy hello downgrade.
        Map<String, String> caps = Map.of("navigation/v1", "available", "editor/v1", "available", VideoPlayer.CAPABILITY, "available");
        Map<String, List<String>> ops = Map.of(VideoPlayer.CAPABILITY, List.of("play-local", "play-stream", "seek", VideoPlayer.PICTURE_IN_PICTURE));
        for (int m : new int[]{1, 2}) {
            VideoPipHarness h = new VideoPipHarness(new AudioManager()); h.helloMode = m;
            JSONObject accepted = h.connect(caps, ops);
            check(h.helloCalls == 2 && "available".equals(accepted.getJSONObject("capabilities").optString(VideoPlayer.CAPABILITY))
                && List.of("play-local", "play-stream", "seek").equals(accepted.getJSONObject("operations").get(VideoPlayer.CAPABILITY)), "downgrade " + m);
        }

        // 3. Aspect-ratio clamping.
        for (int[] tc : new int[][]{{0,0,16,9},{-10,50,16,9},{1920,0,16,9},{1920,1080,16,9},{1080,1920,9,16},{5000,1000,239,100},{100,900,100,239},{239,100,239,100},{100,239,100,239},{Integer.MAX_VALUE,1,239,100},{1,Integer.MAX_VALUE,100,239}}) {
            int[] got = VideoPlayer.clampAspectRatio(tc[0], tc[1]);
            PictureInPictureParams pr = VideoPlayer.Api26.buildPictureInPictureParams(tc[0], tc[1]);
            check(got[0] == tc[2] && got[1] == tc[3] && pr.aspectRatio.getNumerator() == tc[2] && pr.aspectRatio.getDenominator() == tc[3], tc[0] + "x" + tc[1]);
        }

        // 4. Full Activity + VideoPlayer PiP lifecycle.
        AudioManager audio = new AudioManager(); VideoPipHarness host = new VideoPipHarness(audio); Frame frame = host.new Frame(); host.current = frame;
        VideoPlayer player = new VideoPlayer(host, appDir, new Handler(), pipConfig, ev -> host.emittedEvents.add(ev.toString()), host.videoPipHost);
        frame.mountVideo(player); player.resume(); player.videoSurface().dispatchSurfaceCreated();
        MediaPlayer mp = MediaPlayer.latest; mp.videoWidth = 5000; mp.videoHeight = 1000; mp.dispatchPrepared(12000); player.play();
        check(VideoPlayer.STATE_PLAYING.equals(player.state()) && mp.playing && player.hasAudioFocus() && player.pictureInPictureButton().visibility == View.VISIBLE && player.pictureInPictureButton().enabled, "playing");

        for (RuntimeException ex : new RuntimeException[]{new IllegalStateException("paused"), new SecurityException("denied"), new UnsupportedOperationException("unsupported")}) {
            host.enterPipException = ex;
            check(!player.enterPictureInPicture() && host.pipOwner == null && !host.inPictureInPictureMode, ex.getClass().getSimpleName());
        }
        host.enterPipException = null;

        frame.composerBar = new LinearLayout(host);
        check(player.enterPictureInPicture() && host.lastPipParams != null && host.lastPipParams.aspectRatio.getNumerator() == 239 && host.lastPipParams.aspectRatio.getDenominator() == 100, "clamped enter");
        host.handlePictureInPictureModeChanged(true);
        check(host.inPictureInPictureMode && host.pipOwner == player && player.isInPictureInPictureMode()
            && host.bar.visibility == View.GONE && host.tabs.visibility == View.GONE && frame.composerBar.visibility == View.GONE
            && player.titleView().visibility == View.GONE && player.controlsBar().visibility == View.GONE && player.seekBar().visibility == View.GONE, "chrome hidden");

        FormControls.SecureTextControl secret = new FormControls.SecureTextControl(); frame.secureControls.put("pin", secret);
        host.simulateOnPause();
        check(secret.masked && VideoPlayer.STATE_PLAYING.equals(player.state()) && mp.playing && player.hasAudioFocus() && audio.activeFocusCount == 1, "onPause in PiP");

        host.exitOsPip(); host.foreground = true;
        check(!host.inPictureInPictureMode && host.pipOwner == null && !player.isInPictureInPictureMode()
            && host.bar.visibility == View.VISIBLE && host.tabs.visibility == View.VISIBLE && frame.composerBar.visibility == View.VISIBLE
            && player.titleView().visibility == View.VISIBLE && player.controlsBar().visibility == View.VISIBLE && player.seekBar().visibility == View.VISIBLE
            && VideoPlayer.STATE_PLAYING.equals(player.state()) && mp.playing && player.hasAudioFocus(), "expand PiP");

        check(player.enterPictureInPicture(), "re-enter"); host.handlePictureInPictureModeChanged(true); host.simulateOnPause();
        check(mp.playing && player.hasAudioFocus(), "second pause");
        host.pipMode = false; host.simulateOnStop();
        check(!host.inPictureInPictureMode && host.pipOwner == null && !player.isInPictureInPictureMode() && VideoPlayer.STATE_PAUSED.equals(player.state()) && !mp.playing && !player.hasAudioFocus() && audio.activeFocusCount == 0, "onStop");

        // 5. Ineligible players cannot enter PiP.
        host.foreground = true; player.resume(); player.play();
        VideoPlayer detached = new VideoPlayer(host, appDir, new Handler(), pipConfig, null, host.videoPipHost);
        detached.resume(); detached.videoSurface().dispatchSurfaceCreated(); MediaPlayer.latest.dispatchPrepared(5000);
        check(!detached.enterPictureInPicture(), "detached");
        frame.modal = true; check(!player.enterPictureInPicture(), "modal"); frame.modal = false;
        frame.screen.put("protection", new JSONObject("{\"lockRoute\":\"/lock\"}")); check(!player.enterPictureInPicture(), "protected"); frame.screen = new JSONObject();
        frame.retired = true; check(!player.enterPictureInPicture(), "retired"); frame.retired = false;

        VideoPlayer inlinePlayer = new VideoPlayer(host, appDir, new Handler(), inlineConfig, null, host.videoPipHost);
        frame.video = inlinePlayer; inlinePlayer.resume(); inlinePlayer.videoSurface().dispatchSurfaceCreated(); MediaPlayer.latest.dispatchPrepared(5000);
        check(inlinePlayer.pictureInPictureButton().visibility == View.GONE && !inlinePlayer.enterPictureInPicture(), "inline");
        inlinePlayer.release();

        frame.video = player; check(player.enterPictureInPicture(), "before dispose"); host.handlePictureInPictureModeChanged(true);
        int evBefore = host.emittedEvents.size(); player.release();
        check(host.pipOwner == null && host.pipFrame == null && !player.isInPictureInPictureMode() && !player.enterPictureInPicture()
            && host.inPictureInPictureMode && host.bar.visibility == View.GONE && host.tabs.visibility == View.GONE
            && host.emittedEvents.size() > evBefore && !host.lastEventPip(), "release during PiP");
        host.exitOsPip(); check(!host.inPictureInPictureMode && host.bar.visibility == View.VISIBLE && host.tabs.visibility == View.VISIBLE, "after release exit");
        detached.release();

        // 6a. allowPictureInPicture: false while in OS PiP.
        {
            Session s = new Session(appDir, pipConfig, 180, 15000, true); s.enterPip("6a");
            check(s.h.inPictureInPictureMode && s.h.pipOwner == s.p && s.p.isInPictureInPictureMode() && s.intro.visibility == View.GONE && s.h.bar.visibility == View.GONE && s.h.tabs.visibility == View.GONE, "6a active");
            int br = s.h.emittedEvents.size(); s.p.update(inlineConfig);
            check(!s.p.isInPictureInPictureMode() && s.h.pipOwner == null && s.h.pipFrame == null
                && s.p.titleView().visibility == View.VISIBLE && s.p.controlsBar().visibility == View.VISIBLE && s.p.seekBar().visibility == View.VISIBLE && s.p.pictureInPictureButton().visibility == View.GONE
                && s.p.videoSurface().getLayoutParams().height == 440 && s.intro.visibility == View.VISIBLE && s.f.scroll.getScrollY() == 180
                && s.h.emittedEvents.size() > br && !s.h.lastEventPip() && s.h.inPictureInPictureMode && s.h.bar.visibility == View.GONE && s.h.tabs.visibility == View.GONE, "6a revoked");
            s.h.toolbar(); check(s.h.bar.visibility == View.GONE && s.h.tabs.visibility == View.GONE, "6a toolbar");
            s.h.exitOsPip(); check(!s.h.inPictureInPictureMode && s.h.bar.visibility == View.VISIBLE && s.h.tabs.visibility == View.VISIBLE, "6a exit");
            s.p.release();
        }
        // 6b. Frame switch while in OS PiP.
        {
            Session s = new Session(appDir, pipConfig, 220, 10000, true); s.enterPip("6b");
            int bs = s.h.emittedEvents.size(); Frame f2 = s.h.new Frame(); s.h.simulateShow(f2);
            check(s.h.current == f2 && s.h.pipOwner == null && s.h.pipFrame == null && !s.p.isInPictureInPictureMode()
                && s.p.controlsBar().visibility == View.VISIBLE && s.p.videoSurface().getLayoutParams().height == 440
                && s.intro.visibility == View.VISIBLE && s.f.scrollY == 220 && s.f.scroll.getScrollY() == 220
                && s.h.emittedEvents.size() > bs && !s.h.lastEventPip() && s.h.inPictureInPictureMode && s.h.bar.visibility == View.GONE && s.h.tabs.visibility == View.GONE, "6b switch");
            s.h.exitOsPip(); check(!s.h.inPictureInPictureMode && s.h.bar.visibility == View.VISIBLE && s.h.tabs.visibility == View.VISIBLE, "6b exit");
            s.p.release();
        }
        // 6c. Runtime error & invalid config while in OS PiP.
        {
            Session s = new Session(appDir, pipConfig, 145, 10000, true); s.enterPip("6c");
            int be = s.h.emittedEvents.size(); s.mp.dispatchError(MediaPlayer.MEDIA_ERROR_SERVER_DIED, 0);
            JSONObject errEv = new JSONObject(s.h.emittedEvents.get(s.h.emittedEvents.size() - 1));
            check(VideoPlayer.STATE_ERROR.equals(s.p.state()) && !s.p.isInPictureInPictureMode() && s.h.pipOwner == null && s.h.pipFrame == null
                && s.p.controlsBar().visibility == View.VISIBLE && s.p.statusView().visibility == View.VISIBLE && s.p.videoSurface().getLayoutParams().height == 440
                && s.intro.visibility == View.VISIBLE && s.f.scroll.getScrollY() == 145
                && s.h.emittedEvents.size() > be && VideoPlayer.STATE_ERROR.equals(errEv.optString("state")) && !errEv.optBoolean("pictureInPicture", true)
                && s.h.inPictureInPictureMode && s.h.bar.visibility == View.GONE && s.h.tabs.visibility == View.GONE, "6c failRuntime");
            s.h.exitOsPip(); check(!s.h.inPictureInPictureMode && s.h.bar.visibility == View.VISIBLE && s.h.tabs.visibility == View.VISIBLE, "6c exit");

            s.p.update(pipConfig); MediaPlayer.latest.dispatchPrepared(10000); s.p.play(); s.f.scroll.scrollTo(0, 95); s.enterPip("6c cfg");
            s.p.update(new JSONObject("{\"streamUrl\":\"http://insecure.example.com/clip.mp4\"}"));
            check(VideoPlayer.STATE_ERROR.equals(s.p.state()) && !s.p.isInPictureInPictureMode() && s.h.pipOwner == null
                && s.p.controlsBar().visibility == View.VISIBLE && s.p.videoSurface().getLayoutParams().height == 440
                && s.intro.visibility == View.VISIBLE && s.f.scroll.getScrollY() == 95
                && s.h.inPictureInPictureMode && s.h.bar.visibility == View.GONE && s.h.tabs.visibility == View.GONE, "6c failConfig");
            s.h.exitOsPip(); s.p.release();
        }
        // 6d. Privacy protection added while in OS PiP.
        {
            Session s = new Session(appDir, pipConfig, 110, 10000, true); s.enterPip("6d");
            s.f.screen.put("protection", new JSONObject("{\"lockRoute\":\"/lock\"}"));
            s.f.restorePictureInPictureHiddenViews(); s.f.syncPictureInPictureLayout();
            check(s.h.pipOwner == null && !s.p.isInPictureInPictureMode() && !s.f.pipIsolated && s.intro.visibility == View.VISIBLE && s.f.scroll.getScrollY() == 110
                && s.h.inPictureInPictureMode && s.h.bar.visibility == View.GONE && s.h.tabs.visibility == View.GONE, "6d protection");
            s.h.exitOsPip(); s.p.release();
        }
        // 7a. Fallback adoption policy gates.
        for (String mode : new String[]{"disallowed", "modal", "protected", "activity-disallowed", "error", "ended", "loading", "released"}) {
            Session s = new Session(appDir, "disallowed".equals(mode) ? inlineConfig : pipConfig, 0, "loading".equals(mode) ? 0 : 10000, true);
            if ("modal".equals(mode)) s.f.modal = true;
            if ("protected".equals(mode)) s.f.screen.put("protection", new JSONObject("{\"lockRoute\":\"/lock\"}"));
            if ("activity-disallowed".equals(mode)) s.h.videoPictureInPictureAllowed = false;
            if ("error".equals(mode)) s.mp.dispatchError(MediaPlayer.MEDIA_ERROR_SERVER_DIED, 0);
            if ("ended".equals(mode)) s.mp.dispatchCompletion();
            if ("released".equals(mode)) s.p.release();
            s.h.pipOwner = null; int before = s.h.emittedEvents.size(); s.h.pipMode = true; s.h.handlePictureInPictureModeChanged(true);
            check(s.h.inPictureInPictureMode && s.h.bar.visibility == View.GONE && s.h.tabs.visibility == View.GONE
                && s.h.pipOwner == null && !s.p.isInPictureInPictureMode() && !s.f.pipIsolated && s.intro.visibility == View.VISIBLE, "7a " + mode);
            for (int i = before; i < s.h.emittedEvents.size(); i++) check(!new JSONObject(s.h.emittedEvents.get(i)).optBoolean("pictureInPicture", false), "7a event " + mode);
            s.h.exitOsPip(); s.p.release();
        }
        // 7b. shouldPreserveVideoForPictureInPicture gates.
        {
            Session s = new Session(appDir, pipConfig, 0, 10000, true);
            s.h.pipOwner = s.p; s.h.pipFrame = s.f; s.h.inPictureInPictureMode = true; s.h.pipMode = true;
            check(s.h.shouldPreserveVideoForPictureInPicture(s.f), "7b eligible");
            s.f.modal = true; check(!s.h.shouldPreserveVideoForPictureInPicture(s.f), "7b modal"); s.f.modal = false;
            s.h.videoPictureInPictureAllowed = false; check(!s.h.shouldPreserveVideoForPictureInPicture(s.f), "7b disallowed"); s.h.videoPictureInPictureAllowed = true;
            s.f.screen.put("protection", new JSONObject("{\"lockRoute\":\"/lock\"}")); check(!s.h.shouldPreserveVideoForPictureInPicture(s.f), "7b protected"); s.f.screen = new JSONObject();
            VideoPlayer ip = new VideoPlayer(s.h, appDir, new Handler(), inlineConfig, null, s.h.videoPipHost);
            s.f.video = ip; ip.resume(); ip.videoSurface().dispatchSurfaceCreated(); MediaPlayer.latest.dispatchPrepared(10000); ip.play(); s.h.pipOwner = ip;
            check(!s.h.shouldPreserveVideoForPictureInPicture(s.f), "7b inline");
            ip.release(); s.p.release();
        }
        // 8. Surface isolation, MATCH_PARENT sizing, scroll preservation, and in-PiP updates.
        {
            Session s = new Session(appDir, pipConfig, 340, 20000, true);
            TextView listRow = new TextView(s.h), hiddenDetails = new TextView(s.h), mediaSibling = new TextView(s.h);
            hiddenDetails.setVisibility(View.GONE); s.f.rows.addView(listRow); s.f.content.addView(hiddenDetails); s.f.media.addView(mediaSibling);
            s.mp.position = 7500;
            check(s.p.videoSurface().getLayoutParams().width == ViewGroup.LayoutParams.MATCH_PARENT && s.p.videoSurface().getLayoutParams().height == 440, "8 inline height");
            s.enterPip("8");
            check(s.mp.releaseCount == 0 && MediaPlayer.latest == s.mp && s.mp.playing && s.mp.position == 7500
                && s.intro.visibility == View.GONE && s.f.rows.visibility == View.GONE && hiddenDetails.visibility == View.GONE && mediaSibling.visibility == View.GONE
                && s.f.content.getPaddingLeft() == 0 && s.f.content.getPaddingTop() == 0 && s.f.content.getPaddingRight() == 0 && s.f.content.getPaddingBottom() == 0
                && s.f.content.getLayoutParams().width == ViewGroup.LayoutParams.MATCH_PARENT && s.f.content.getLayoutParams().height == ViewGroup.LayoutParams.MATCH_PARENT
                && s.f.media.getLayoutParams().width == ViewGroup.LayoutParams.MATCH_PARENT && s.f.media.getLayoutParams().height == ViewGroup.LayoutParams.MATCH_PARENT
                && s.p.view().getLayoutParams().width == ViewGroup.LayoutParams.MATCH_PARENT && s.p.view().getLayoutParams().height == ViewGroup.LayoutParams.MATCH_PARENT
                && s.p.videoSurface().getLayoutParams().width == ViewGroup.LayoutParams.MATCH_PARENT && s.p.videoSurface().getLayoutParams().height == ViewGroup.LayoutParams.MATCH_PARENT
                && s.f.scroll.getScrollY() == 0 && s.f.pipSavedScrollY == 340, "8 entered");
            s.f.restorePictureInPictureHiddenViews(); TextView lateRichText = new TextView(s.h); s.f.content.addView(lateRichText);
            s.p.update(new JSONObject("{\"localPath\":\"clips/intro.mp4\",\"title\":\"Updated In PiP\",\"allowPictureInPicture\":true}")); s.f.syncPictureInPictureLayout();
            check(lateRichText.visibility == View.GONE && s.intro.visibility == View.GONE && s.f.rows.visibility == View.GONE && s.p.videoSurface().getLayoutParams().height == ViewGroup.LayoutParams.MATCH_PARENT && s.mp.releaseCount == 0 && s.f.pipSavedScrollY == 340, "8 update");
            s.h.exitOsPip();
            check(s.mp.releaseCount == 0 && s.mp.playing && s.mp.position == 7500
                && s.intro.visibility == View.VISIBLE && s.f.rows.visibility == View.VISIBLE && lateRichText.visibility == View.VISIBLE && mediaSibling.visibility == View.VISIBLE && hiddenDetails.visibility == View.GONE
                && s.f.content.getPaddingLeft() == 40 && s.f.content.getPaddingTop() == 24 && s.f.content.getPaddingRight() == 40 && s.f.content.getPaddingBottom() == 56
                && s.f.content.getLayoutParams().height == ViewGroup.LayoutParams.WRAP_CONTENT && s.f.media.getLayoutParams().height == ViewGroup.LayoutParams.WRAP_CONTENT
                && s.p.view().getLayoutParams().height == ViewGroup.LayoutParams.WRAP_CONTENT && s.p.videoSurface().getLayoutParams().width == ViewGroup.LayoutParams.MATCH_PARENT
                && s.p.videoSurface().getLayoutParams().height == 440 && s.f.scroll.getScrollY() == 340, "8 exited");
            s.f.scroll.scrollTo(0, 260); s.enterPip("8 remove");
            s.f.restorePictureInPictureHiddenViews(); s.p.release(); s.f.media.removeView(s.p.view()); s.f.video = null; s.f.syncPictureInPictureLayout();
            check(!s.f.pipIsolated && s.h.pipOwner == null && s.intro.visibility == View.VISIBLE && s.f.rows.visibility == View.VISIBLE && mediaSibling.visibility == View.VISIBLE && hiddenDetails.visibility == View.GONE && s.f.scroll.getScrollY() == 260
                && s.h.inPictureInPictureMode && s.h.bar.visibility == View.GONE && s.h.tabs.visibility == View.GONE, "8 removed");
            s.h.exitOsPip(); check(s.h.bar.visibility == View.VISIBLE && s.h.tabs.visibility == View.VISIBLE, "8 final exit");
        }
        // 9. Portrait controls layout.
        {
            Session s = new Session(appDir, pipConfig, 0, 15000, false);
            LinearLayout buttonsRow = (LinearLayout) s.p.controlsBar().getChildAt(0);
            check(s.p.controlsBar().orientation == LinearLayout.VERTICAL && s.p.controlsBar().getChildCount() == 2
                && buttonsRow.orientation == LinearLayout.HORIZONTAL && buttonsRow.children.contains(s.p.pictureInPictureButton()) && !buttonsRow.children.contains(s.p.timeView())
                && s.p.controlsBar().getChildAt(1) == s.p.timeView() && s.p.timeView().maxLines == 1
                && s.p.timeView().getLayoutParams().width == ViewGroup.LayoutParams.MATCH_PARENT && s.p.pictureInPictureButton().visibility == View.VISIBLE, "9 layout");
            s.f.modal = true; s.p.update(pipConfig); check(s.p.pictureInPictureButton().visibility == View.GONE, "9 modal");
            s.f.modal = false; s.f.screen.put("protection", new JSONObject("{\"lockRoute\":\"/lock\"}")); s.p.update(pipConfig);
            check(s.p.pictureInPictureButton().visibility == View.GONE, "9 protected");
            s.p.release();
        }
        Files.write(eventsOut.toPath(), String.join("\n", host.emittedEvents).getBytes(StandardCharsets.UTF_8));
    }
}
`

	srcDir := filepath.Join(dir, "src")
	files := append(writeJavaFiles(t, srcDir, orgJSONStubs), writeJavaFiles(t, srcDir, videoPipStubs)...)
	files = append(files,
		writeJavaFile(t, srcDir, "dev/gofastr/nativeui/VideoPlayer.java", readAndroidSrc(t, "VideoPlayer.java")),
		writeJavaFile(t, srcDir, "dev/gofastr/nativeui/VideoPipHarness.java", harness),
	)
	classesDir := compileJava(t, dir, files)

	pipJSON := mustVal(json.Marshal(video.Player{LocalPath: "clips/intro.mp4", Title: "PiP Clip", AllowPictureInPicture: true}))(t)
	inlineJSON := mustVal(json.Marshal(video.Player{LocalPath: "clips/intro.mp4", Title: "Inline Clip"}))(t)
	eventsOut := filepath.Join(dir, "pip-events.jsonl")
	runJavaClass(t, classesDir, "dev.gofastr.nativeui.VideoPipHarness", nil, nil, appDir, eventsOut, string(pipJSON), string(inlineJSON))

	lines := strings.Split(strings.TrimSpace(string(mustVal(os.ReadFile(eventsOut))(t))), "\n")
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
		t.Fatalf("expected both pictureInPicture=true and false, got true=%t false=%t", sawTrue, sawFalse)
	}
}

func TestAndroidVideoPictureInPictureCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	requireJDK(t)
	androidJar, api := findLocalAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK android.jar unavailable")
	}
	dir := t.TempDir()
	videoFile := writeJavaFile(t, filepath.Join(dir, "src"), "dev/gofastr/nativeui/VideoPlayer.java", readAndroidSrc(t, "VideoPlayer.java"))
	classesDir := compileJava(t, dir, []string{videoFile}, "-classpath", androidJar)
	for _, cls := range []string{"VideoPlayer", "VideoPlayer$Api26", "VideoPlayer$PictureInPictureHost", "VideoPlayer$VideoSurface"} {
		must(t, func() error {
			_, err := os.Stat(filepath.Join(classesDir, "dev", "gofastr", "nativeui", cls+".class"))
			return err
		}())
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
		candidates = append(candidates, filepath.Join(home, "Library", "Android", "sdk"), filepath.Join(home, "Android", "Sdk"))
	}
	for _, root := range candidates {
		platformsDir := filepath.Join(root, "platforms")
		entries, err := os.ReadDir(platformsDir)
		if err != nil {
			continue
		}
		bestAPI, bestJar := 0, ""
		for _, e := range entries {
			if !e.IsDir() || !strings.HasPrefix(e.Name(), "android-") {
				continue
			}
			n, err := strconv.Atoi(strings.TrimPrefix(e.Name(), "android-"))
			if err != nil || n < 26 {
				continue
			}
			jar := filepath.Join(platformsDir, e.Name(), "android.jar")
			if info, err := os.Stat(jar); err == nil && !info.IsDir() && n > bestAPI {
				bestAPI, bestJar = n, jar
			}
		}
		if bestJar != "" {
			return bestJar, bestAPI
		}
	}
	return "", 0
}

var videoPipStubs = map[string]string{
	"android/os/Build.java":                   baseBuildStub,
	"android/os/Handler.java":                 "package android.os; import java.util.ArrayDeque; public class Handler { public final ArrayDeque<Runnable> queue = new ArrayDeque<>(); public boolean postDelayed(Runnable t, long d) { return queue.add(t); } public void removeCallbacks(Runnable t) { queue.remove(t); } }",
	"android/util/DisplayMetrics.java":        "package android.util; public class DisplayMetrics { public float density = 2.0f; }",
	"android/util/Rational.java":              "package android.util; public final class Rational { private final int n, d; public Rational(int n, int d) { this.n = n; this.d = d; } public int getNumerator() { return n; } public int getDenominator() { return d; } }",
	"android/content/res/Resources.java":      "package android.content.res; import android.util.DisplayMetrics; public class Resources { private final DisplayMetrics m = new DisplayMetrics(); public DisplayMetrics getDisplayMetrics() { return m; } }",
	"android/content/pm/PackageManager.java":  `package android.content.pm; public class PackageManager { public static final String FEATURE_PICTURE_IN_PICTURE = "android.software.picture_in_picture"; public boolean pictureInPictureSupported = true; public boolean hasSystemFeature(String n) { return FEATURE_PICTURE_IN_PICTURE.equals(n) && pictureInPictureSupported; } }`,
	"android/content/Context.java":            `package android.content; import android.content.pm.PackageManager; import android.content.res.Resources; import android.media.AudioManager; public class Context { public static final String AUDIO_SERVICE = "audio"; private final AudioManager am; private final Resources r = new Resources(); public PackageManager packageManager = new PackageManager(); public Context(AudioManager am) { this.am = am; } public Object getSystemService(String n) { return AUDIO_SERVICE.equals(n) ? am : null; } public Resources getResources() { return r; } public PackageManager getPackageManager() { return packageManager; } }`,
	"android/app/PictureInPictureParams.java": `package android.app; import android.util.Rational; public final class PictureInPictureParams { public final Rational aspectRatio; private PictureInPictureParams(Rational r) { aspectRatio = r; } public static final class Builder { private Rational r; public Builder setAspectRatio(Rational ratio) { if (ratio != null) { double v = (double) ratio.getNumerator() / ratio.getDenominator(); if (v < 100.0 / 239.0 - 1e-9 || v > 239.0 / 100.0 + 1e-9) throw new IllegalArgumentException("aspectRatio out of bounds"); } r = ratio; return this; } public PictureInPictureParams build() { return new PictureInPictureParams(r); } } }`,
	"android/app/Activity.java":               `package android.app; import android.content.Context; import android.media.AudioManager; public class Activity extends Context { public boolean pipMode, enterPipResult = true; public RuntimeException enterPipException; public PictureInPictureParams lastPipParams; public int enterPipCalls; public Activity(AudioManager am) { super(am); } public boolean isFinishing() { return false; } public boolean isInPictureInPictureMode() { return pipMode; } public boolean enterPictureInPictureMode(PictureInPictureParams p) { enterPipCalls++; lastPipParams = p; if (enterPipException != null) throw enterPipException; if (enterPipResult) pipMode = true; return enterPipResult; } }`,
	"android/net/Uri.java":                    "package android.net; import java.io.File; public final class Uri { private final String v; private Uri(String v) { this.v = v; } public static Uri parse(String v) { return new Uri(v); } public static Uri fromFile(File f) { return new Uri(f.toURI().toString()); } @Override public String toString() { return v; } }",
	"android/media/AudioAttributes.java":      "package android.media; public final class AudioAttributes { public static final int USAGE_MEDIA = 1, CONTENT_TYPE_MOVIE = 3; public static final class Builder { public Builder setUsage(int u) { return this; } public Builder setContentType(int c) { return this; } public AudioAttributes build() { return new AudioAttributes(); } } }",
	"android/media/AudioFocusRequest.java":    "package android.media; public final class AudioFocusRequest { final AudioManager.OnAudioFocusChangeListener listener; private AudioFocusRequest(AudioManager.OnAudioFocusChangeListener l) { listener = l; } public static final class Builder { private AudioManager.OnAudioFocusChangeListener l; public Builder(int fg) {} public Builder setAudioAttributes(AudioAttributes a) { return this; } public Builder setOnAudioFocusChangeListener(AudioManager.OnAudioFocusChangeListener l) { this.l = l; return this; } public AudioFocusRequest build() { return new AudioFocusRequest(l); } } }",
	"android/media/AudioManager.java":         `package android.media; import java.util.*; public class AudioManager { public static final int STREAM_MUSIC = 3, AUDIOFOCUS_GAIN_TRANSIENT = 2, AUDIOFOCUS_REQUEST_FAILED = 0, AUDIOFOCUS_REQUEST_GRANTED = 1, AUDIOFOCUS_LOSS = -1, AUDIOFOCUS_LOSS_TRANSIENT = -2, AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK = -3; public interface OnAudioFocusChangeListener { void onAudioFocusChange(int c); } public int activeFocusCount; private final Set<Object> owners = new HashSet<>(); public int requestAudioFocus(AudioFocusRequest r) { owners.add(r); activeFocusCount = owners.size(); return AUDIOFOCUS_REQUEST_GRANTED; } public int abandonAudioFocusRequest(AudioFocusRequest r) { owners.remove(r); activeFocusCount = owners.size(); return AUDIOFOCUS_REQUEST_GRANTED; } public int requestAudioFocus(OnAudioFocusChangeListener l, int s, int d) { owners.add(l); activeFocusCount = owners.size(); return AUDIOFOCUS_REQUEST_GRANTED; } public int abandonAudioFocus(OnAudioFocusChangeListener l) { owners.remove(l); activeFocusCount = owners.size(); return AUDIOFOCUS_REQUEST_GRANTED; } }`,
	"android/media/MediaPlayer.java": `package android.media; import android.content.Context; import android.net.Uri; import android.view.SurfaceHolder; import java.io.IOException;
public class MediaPlayer {
    public static final int MEDIA_ERROR_SERVER_DIED = 100, MEDIA_ERROR_IO = -1004, MEDIA_ERROR_MALFORMED = -1007, MEDIA_ERROR_UNSUPPORTED = -1010, MEDIA_ERROR_TIMED_OUT = -110;
    public interface OnPreparedListener { void onPrepared(MediaPlayer mp); }
    public interface OnCompletionListener { void onCompletion(MediaPlayer mp); }
    public interface OnErrorListener { boolean onError(MediaPlayer mp, int what, int extra); }
    public interface OnVideoSizeChangedListener { void onVideoSizeChanged(MediaPlayer mp, int w, int h); }
    public static MediaPlayer latest;
    public int duration, position, videoWidth = 640, videoHeight = 360, releaseCount;
    public boolean playing; private boolean prepared;
    public OnPreparedListener preparedListener; public OnCompletionListener completionListener; public OnErrorListener errorListener;
    public MediaPlayer() { latest = this; }
    public void setAudioAttributes(AudioAttributes a) {} public void setDataSource(Context c, Uri u) throws IOException {} public void setDisplay(SurfaceHolder h) {} public void setScreenOnWhilePlaying(boolean on) {}
    public void setOnPreparedListener(OnPreparedListener l) { preparedListener = l; } public void setOnCompletionListener(OnCompletionListener l) { completionListener = l; }
    public void setOnErrorListener(OnErrorListener l) { errorListener = l; } public void setOnVideoSizeChangedListener(OnVideoSizeChangedListener l) {}
    public void prepareAsync() {} public void start() { if (!prepared) throw new IllegalStateException(); playing = true; }
    public void pause() { if (!prepared) throw new IllegalStateException(); playing = false; } public void release() { playing = false; releaseCount++; }
    public boolean isPlaying() { return playing; } public int getCurrentPosition() { return position; } public int getVideoWidth() { return videoWidth; } public int getVideoHeight() { return videoHeight; }
    public int getDuration() { return duration; } public void seekTo(int ms) { position = ms; } public void setVolume(float l, float r) {} public void setLooping(boolean l) {}
    public void dispatchPrepared(int d) { duration = d; prepared = true; if (preparedListener != null) preparedListener.onPrepared(this); }
    public void dispatchCompletion() { playing = false; if (completionListener != null) completionListener.onCompletion(this); }
    public void dispatchError(int w, int e) { playing = false; if (errorListener != null) errorListener.onError(this, w, e); }
}`,
	"android/view/Gravity.java":        "package android.view; public final class Gravity { public static final int NO_GRAVITY = 0, CENTER_VERTICAL = 16, CENTER_HORIZONTAL = 1, CENTER = 17; }",
	"android/view/ViewGroup.java":      "package android.view; import android.content.Context; import java.util.*; public class ViewGroup extends View { public static class LayoutParams { public static final int MATCH_PARENT = -1, WRAP_CONTENT = -2; public int width, height; public LayoutParams(int w, int h) { width = w; height = h; } } public final List<View> children = new ArrayList<>(); public ViewGroup(Context c) { super(c); } public int getChildCount() { return children.size(); } public View getChildAt(int i) { return children.get(i); } public void addView(View c) { children.add(c); } public void addView(View c, int i) { children.add(i, c); } public void addView(View c, LayoutParams p) { c.setLayoutParams(p); children.add(c); } public void removeView(View c) { children.remove(c); } }",
	"android/view/View.java":           "package android.view; import android.content.Context; public class View { public static final int VISIBLE = 0, GONE = 8, ACCESSIBILITY_LIVE_REGION_POLITE = 1; public interface OnClickListener { void onClick(View v); } public int visibility = VISIBLE, paddingLeft, paddingTop, paddingRight, paddingBottom; public boolean enabled = true; public CharSequence contentDescription; public OnClickListener clickListener; public ViewGroup.LayoutParams layoutParams; public View(Context c) {} public void setTag(Object t) {} public int getVisibility() { return visibility; } public void setVisibility(int v) { visibility = v; } public void setEnabled(boolean e) { enabled = e; } public void setContentDescription(CharSequence d) { contentDescription = d; } public CharSequence getContentDescription() { return contentDescription; } public void setAccessibilityLiveRegion(int m) {} public void setOnClickListener(OnClickListener l) { clickListener = l; } public void performClick() { if (enabled && clickListener != null) clickListener.onClick(this); } public ViewGroup.LayoutParams getLayoutParams() { return layoutParams; } public void setLayoutParams(ViewGroup.LayoutParams p) { layoutParams = p; } public void setPadding(int l, int t, int r, int b) { paddingLeft = l; paddingTop = t; paddingRight = r; paddingBottom = b; } public int getPaddingLeft() { return paddingLeft; } public int getPaddingTop() { return paddingTop; } public int getPaddingRight() { return paddingRight; } public int getPaddingBottom() { return paddingBottom; } public boolean post(Runnable a) { if (a != null) a.run(); return true; } public void requestLayout() {} protected void onMeasure(int w, int h) {} public int getMeasuredWidth() { return 0; } public int getMeasuredHeight() { return 0; } protected void setMeasuredDimension(int w, int h) {} }",
	"android/widget/FrameLayout.java":  "package android.widget; import android.content.Context; import android.view.ViewGroup; public class FrameLayout extends ViewGroup { public static class LayoutParams extends ViewGroup.LayoutParams { public LayoutParams(int w, int h) { super(w, h); } } public FrameLayout(Context c) { super(c); } }",
	"android/widget/ScrollView.java":   "package android.widget; import android.content.Context; public class ScrollView extends FrameLayout { private int sx, sy; public ScrollView(Context c) { super(c); } public int getScrollX() { return sx; } public int getScrollY() { return sy; } public void scrollTo(int x, int y) { sx = x; sy = y; } }",
	"android/widget/LinearLayout.java": "package android.widget; import android.content.Context; import android.view.ViewGroup; public class LinearLayout extends ViewGroup { public static final int HORIZONTAL = 0, VERTICAL = 1; public static class LayoutParams extends ViewGroup.LayoutParams { public int gravity; public LayoutParams(int w, int h) { super(w, h); } } public int orientation = HORIZONTAL, gravity; public LinearLayout(Context c) { super(c); } public void setOrientation(int o) { orientation = o; } public void setGravity(int g) { gravity = g; } }",
	"android/widget/TextView.java":     "package android.widget; import android.content.Context; import android.view.View; public class TextView extends View { public CharSequence text = \"\"; public int maxLines = Integer.MAX_VALUE; public TextView(Context c) { super(c); } public void setText(CharSequence t) { text = t; } public void setTextSize(float s) {} public void setMaxLines(int m) { maxLines = m; } }",
	"android/widget/Button.java":       "package android.widget; import android.content.Context; public class Button extends TextView { public Button(Context c) { super(c); } }",
	"android/widget/SeekBar.java":      "package android.widget; import android.content.Context; import android.view.View; public class SeekBar extends View { public interface OnSeekBarChangeListener { void onProgressChanged(SeekBar s, int p, boolean u); void onStartTrackingTouch(SeekBar s); void onStopTrackingTouch(SeekBar s); } public int max, progress; public SeekBar(Context c) { super(c); } public void setMax(int m) { max = m; } public void setProgress(int p) { progress = p; } public void setOnSeekBarChangeListener(OnSeekBarChangeListener l) {} }",
	"android/view/SurfaceHolder.java":  "package android.view; public interface SurfaceHolder { interface Callback { void surfaceCreated(SurfaceHolder h); void surfaceChanged(SurfaceHolder h, int f, int w, int ht); void surfaceDestroyed(SurfaceHolder h); } void addCallback(Callback cb); void removeCallback(Callback cb); }",
	"android/view/SurfaceView.java":    "package android.view; import android.content.Context; public class SurfaceView extends View { private SurfaceHolder.Callback cb; private final SurfaceHolder holder = new SurfaceHolder() { @Override public void addCallback(Callback c) { cb = c; } @Override public void removeCallback(Callback c) { if (cb == c) cb = null; } }; public SurfaceView(Context c) { super(c); } public SurfaceHolder getHolder() { return holder; } public void dispatchSurfaceCreated() { if (cb != null) cb.surfaceCreated(holder); } public void dispatchSurfaceDestroyed() { if (cb != null) cb.surfaceDestroyed(holder); } }",
}
