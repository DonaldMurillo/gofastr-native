package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/inspectcmd"
	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/video"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func androidAudioStubs() map[string]string {
	return androidFiles(
		androidStubs("json", "services", "os", "util"),
		map[string]string{
			"android/util/Log.java": `package android.util; public class Log { public static void w(String t, String m, Throwable e) { throw new AssertionError(m, e); } }`,
			"android/content/Context.java": `package android.content;
import android.media.*;
public class Context {
    public static final String AUDIO_SERVICE = "audio";
    public AudioManager audioManager; public MediaRouter2 mediaRouter; public RuntimeException mediaRouterError;
    public Context(AudioManager a) { this(a, a != null ? new MediaRouter2() : null); }
    public Context(AudioManager a, MediaRouter2 r) { audioManager = a; mediaRouter = r; }
    public Object getSystemService(String n) { return AUDIO_SERVICE.equals(n) ? audioManager : null; }
}`,
			"android/app/Activity.java": `package android.app;
import android.content.Context; import android.media.*;
public class Activity extends Context {
    public boolean finishing, destroyed;
    public Activity(AudioManager a, MediaRouter2 r) { super(a, r); }
    public boolean isFinishing() { return finishing; } public boolean isDestroyed() { return destroyed; }
}`,
			"android/media/MediaRouter2.java": `package android.media;
import android.content.Context; import android.os.Build;
public class MediaRouter2 {
    public static int instanceCalls; public int showCalls; public boolean showResult = true; public RuntimeException showError;
    public static MediaRouter2 getInstance(Context c) {
        if (Build.VERSION.SDK_INT < 34) throw new AssertionError("MediaRouter2.getInstance < 34");
        instanceCalls++; if (c == null) return null; if (c.mediaRouterError != null) throw c.mediaRouterError; return c.mediaRouter;
    }
    public boolean showSystemOutputSwitcher() {
        if (Build.VERSION.SDK_INT < 34) throw new AssertionError("showSystemOutputSwitcher < 34");
        showCalls++; if (showError != null) throw showError; return showResult;
    }
}`,
			"android/media/AudioAttributes.java": `package android.media;
public class AudioAttributes {
    public static final int USAGE_MEDIA = 1, CONTENT_TYPE_MUSIC = 2;
    public final int usage, contentType;
    private AudioAttributes(int u, int c) { usage = u; contentType = c; }
    public static class Builder {
        private int u, c;
        public Builder setUsage(int v) { u = v; return this; } public Builder setContentType(int v) { c = v; return this; }
        public AudioAttributes build() { return new AudioAttributes(u, c); }
    }
}`,
			"android/media/AudioDeviceInfo.java": `package android.media;
public class AudioDeviceInfo {
    public static final int TYPE_BUILTIN_EARPIECE=1, TYPE_BUILTIN_SPEAKER=2, TYPE_WIRED_HEADSET=3, TYPE_WIRED_HEADPHONES=4,
        TYPE_BLUETOOTH_SCO=7, TYPE_BLUETOOTH_A2DP=8, TYPE_HDMI=9, TYPE_HDMI_ARC=10, TYPE_USB_DEVICE=11, TYPE_USB_ACCESSORY=12,
        TYPE_USB_HEADSET=22, TYPE_HEARING_AID=23, TYPE_BUILTIN_SPEAKER_SAFE=24, TYPE_BLE_HEADSET=26, TYPE_BLE_SPEAKER=27,
        TYPE_HDMI_EARC=29, TYPE_BLE_BROADCAST=30;
    private final int type; private final boolean sink;
    public AudioDeviceInfo(int t, boolean s) { type = t; sink = s; }
    public int getType() { return type; } public boolean isSink() { return sink; }
}`,
			"android/media/AudioDeviceCallback.java": `package android.media; public abstract class AudioDeviceCallback { public void onAudioDevicesAdded(AudioDeviceInfo[] d) {} public void onAudioDevicesRemoved(AudioDeviceInfo[] d) {} }`,
			"android/media/AudioFocusRequest.java": `package android.media;
import android.os.Handler;
public class AudioFocusRequest {
    public final int focusGain; public final AudioAttributes attributes; public final boolean acceptsDelayed, willPauseWhenDucked;
    public final AudioManager.OnAudioFocusChangeListener listener; public final Handler handler;
    private AudioFocusRequest(int g, AudioAttributes a, boolean d, boolean p, AudioManager.OnAudioFocusChangeListener l, Handler h) {
        focusGain=g; attributes=a; acceptsDelayed=d; willPauseWhenDucked=p; listener=l; handler=h;
    }
    public static class Builder {
        private final int g; private AudioAttributes a; private boolean d, p; private AudioManager.OnAudioFocusChangeListener l; private Handler h;
        public Builder(int g) { this.g = g; }
        public Builder setAudioAttributes(AudioAttributes v) { a = v; return this; }
        public Builder setAcceptsDelayedFocusGain(boolean v) { d = v; return this; }
        public Builder setWillPauseWhenDucked(boolean v) { p = v; return this; }
        public Builder setOnAudioFocusChangeListener(AudioManager.OnAudioFocusChangeListener l, Handler h) { this.l = l; this.h = h; return this; }
        public AudioFocusRequest build() { return new AudioFocusRequest(g, a, d, p, l, h); }
    }
}`,
			"android/media/AudioManager.java": `package android.media;
import android.os.*; import java.util.List;
public class AudioManager {
    public static final int GET_DEVICES_OUTPUTS=2, STREAM_MUSIC=3, AUDIOFOCUS_GAIN=1, AUDIOFOCUS_GAIN_TRANSIENT=2,
        AUDIOFOCUS_GAIN_TRANSIENT_MAY_DUCK=3, AUDIOFOCUS_GAIN_TRANSIENT_EXCLUSIVE=4, AUDIOFOCUS_LOSS=-1,
        AUDIOFOCUS_LOSS_TRANSIENT=-2, AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK=-3, AUDIOFOCUS_REQUEST_FAILED=0, AUDIOFOCUS_REQUEST_GRANTED=1;
    public interface OnAudioFocusChangeListener { void onAudioFocusChange(int c); }
    public AudioDeviceInfo[] devices = new AudioDeviceInfo[]{new AudioDeviceInfo(AudioDeviceInfo.TYPE_BUILTIN_SPEAKER, true)};
    public List<AudioDeviceInfo> selected = List.of(devices[0]);
    public int routeQueries, focusOutcome = AUDIOFOCUS_REQUEST_GRANTED, focusRequests, focusAbandons, legacyFocusRequests, legacyFocusAbandons;
    public AudioFocusRequest activeFocusRequest; public OnAudioFocusChangeListener legacyFocusListener;
    public AudioDeviceInfo[] getDevices(int f) { if (f != GET_DEVICES_OUTPUTS) throw new AssertionError(); return devices; }
    public List<AudioDeviceInfo> getAudioDevicesForAttributes(AudioAttributes a) {
        if (Build.VERSION.SDK_INT < 33 || a.usage != AudioAttributes.USAGE_MEDIA || a.contentType != AudioAttributes.CONTENT_TYPE_MUSIC) throw new AssertionError("invalid route query");
        routeQueries++; return selected;
    }
    public void registerAudioDeviceCallback(AudioDeviceCallback cb, Handler h) { throw new AssertionError("unsupported"); }
    public void unregisterAudioDeviceCallback(AudioDeviceCallback cb) { throw new AssertionError("unsupported"); }
    public int requestAudioFocus(AudioFocusRequest r) {
        if (activeFocusRequest != null || r == null || r.listener == null || r.handler == null || r.acceptsDelayed || !r.willPauseWhenDucked) throw new AssertionError("bad focus req");
        focusRequests++; if (focusOutcome == AUDIOFOCUS_REQUEST_GRANTED) activeFocusRequest = r; return focusOutcome;
    }
    public int abandonAudioFocusRequest(AudioFocusRequest r) {
        if (activeFocusRequest != r) throw new AssertionError("wrong abandon");
        activeFocusRequest = null; focusAbandons++; r.listener.onAudioFocusChange(AUDIOFOCUS_LOSS); return AUDIOFOCUS_REQUEST_GRANTED;
    }
    public int requestAudioFocus(OnAudioFocusChangeListener l, int s, int d) {
        if (legacyFocusListener != null || s != STREAM_MUSIC || d != AUDIOFOCUS_GAIN) throw new AssertionError("bad legacy focus");
        legacyFocusRequests++; if (focusOutcome == AUDIOFOCUS_REQUEST_GRANTED) legacyFocusListener = l; return focusOutcome;
    }
    public int abandonAudioFocus(OnAudioFocusChangeListener l) {
        if (legacyFocusListener != l) throw new AssertionError("wrong legacy abandon");
        legacyFocusListener = null; legacyFocusAbandons++; return AUDIOFOCUS_REQUEST_GRANTED;
    }
}`,
		},
	)
}

func TestAndroidAudioWiringAndManifest(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	assertContainsAll(t, "hello", hello,
		`List<String> audioOps = AudioObserver.operations(this, microphoneEnabled());`,
		`caps.put("audio/v1", audioOps.isEmpty() ? "unavailable" : "available");`,
		`if (!audioOps.isEmpty()) operations.put("audio/v1", audioOps);`)
	if strings.Count(hello, "AudioObserver.") != 1 {
		t.Fatal("audio capability discovery must only call AudioObserver.operations")
	}
	assertContainsAll(t, "GofastrActivity.java", activity,
		`eventControl = Executors.newSingleThreadExecutor();`,
		`new AppEventRelay(connection, this::command, main::post, eventControl, eventWaits,`,
		`audioWaits = Executors.newFixedThreadPool(2);`,
		`canObserveAudioRoute = eventSource && reply.optBoolean("audioEvents") && hasOperation(audio, AudioObserver.OBSERVE_ROUTE);`,
		`canObserveAudioInterruptions = eventSource && reply.optBoolean("audioEvents") && hasOperation(audio, AudioObserver.OBSERVE_INTERRUPTIONS);`,
		`canObserveAudioRoute ? changed -> AudioObserver.observeRoute(this, main, changed) : null`,
		`canObserveAudioInterruptions ? changed -> AudioObserver.observeInterruptions(this, main, changed) : null`,
		`events.audioVisibility(foreground);`)
	assertContainsAll(t, "onPause", androidJavaSection(t, activity, "protected void onPause()", "protected void onSaveInstanceState"), "events.audioVisibility(false);")
	assertContainsAll(t, "onResume", androidJavaSection(t, activity, "protected void onResume()", "public void onConfigurationChanged"), "events.audioVisibility(true);")
	assertContainsAll(t, "onDestroy", androidJavaSection(t, activity, "protected void onDestroy()", "JSONObject command(JSONObject request)"), "audioWaits.shutdown();", "eventControl.shutdown();")
	assertContainsAll(t, "applyMutation", androidJavaSection(t, activity, "private void applyMutation(", "private void settleService("),
		`if (service != null && service.has("audioRoute")) {`, `id.equals(frame.lastAudioRoute)`, `actionGeneration != foregroundGeneration`,
		`!foreground || destroyed || isFinishing()`, `settleService(frame, id, AudioObserver.cancelled());`)
	assertContainsAll(t, "Services.java audioRoute",
		androidJavaSection(t, readAndroidSource(t, "Services.java"), `else if(request.has("audioRoute")) {`, `else if(request.has("mediaControls"))`),
		`AudioObserver.selectRoute(host, request.optJSONObject("audioRoute"),`, `admittedAction && foreground && !disposed && !host.isFinishing()`)

	a := nativeApp(t).forAndroid(34)
	a.MicrophoneUsage = ""
	manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
	wellFormed(t, "native Android manifest", manifest)
	assertNotContainsAny(t, "manifest", string(manifest), "RECORD_AUDIO", "BLUETOOTH_CONNECT", "MODIFY_AUDIO_SETTINGS")
}

func TestAndroidAudioHelloDowngradeWithOlderBindings(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "AudioHelloDowngradeChecks", "", `
    void verify(List<String> in, String wc, List<String> wo) throws Exception {
        JSONObject acc = connect(avail("lifecycle/v1", "audio/v1"), Map.of("audio/v1", in, "deviceinfo/v1", List.of("info", "battery", "observe-battery")));
        JSONObject ops = acc.optJSONObject("operations");
        check(wc.equals(acc.getJSONObject("capabilities").get("audio/v1")) && Objects.equals(ops == null ? null : ops.get("audio/v1"), wo), "in=" + in);
    }
    public static void main(String[] args) throws Exception {
        List<String> noMic = List.of("observe-route", "observe-interruptions", "select-route"),
            wMic = List.of("record", "observe-route", "observe-interruptions", "select-route"), sel = List.of("select-route");
        new AudioHelloDowngradeChecks().verify(noMic, "available", noMic);
        new AudioHelloDowngradeChecks().verify(wMic, "available", wMic);
        new AudioHelloDowngradeChecks().verify(sel, "available", sel);
        new AudioHelloDowngradeChecks().rop("audio/v1", "select-route").verify(noMic, "available", List.of("observe-route", "observe-interruptions"));
        new AudioHelloDowngradeChecks().rop("audio/v1", "select-route").verify(wMic, "available", List.of("record", "observe-route", "observe-interruptions"));
        new AudioHelloDowngradeChecks().rop("audio/v1", "select-route").verify(sel, "unavailable", null);
        for (var h : List.of(new AudioHelloDowngradeChecks().rc("lifecycle/v1"), new AudioHelloDowngradeChecks().ro().rc("lifecycle/v1"))) {
            h.verify(noMic, "unavailable", null);
            h.verify(wMic, "available", null);
        }
    }`)
}

func TestAndroidAudioObserverWithFakeAudioManager(t *testing.T) {
	t.Parallel()
	const relayStart = "new AppEventRelay(connection, this::command, main::post, "
	control := strings.TrimPrefix(androidJavaSection(t, readAndroidSource(t, "GofastrActivity.java"), relayStart, ", eventWaits,"), relayStart)
	runAndroidJavac(t, androidFiles(
		androidAudioStubs(),
		androidRenderSources(t, "AudioObserver.java", "AppEventRelay.java", "MotionEventRelay.java", "JSON.java"),
		map[string]string{"dev/gofastr/nativeui/AudioEventChecks.java": strings.Replace(androidAudioEventChecks, "CONTROL_EXECUTOR", control, 1)},
	), "dev.gofastr.nativeui.AudioEventChecks")
}

const androidAudioEventChecks = `package dev.gofastr.nativeui;
import android.content.Context; import android.media.*; import android.os.*; import java.util.*; import org.json.*;
public class AudioEventChecks {
    final Handler main = new Handler(); { main.immediate = false; }
    final ArrayDeque<Runnable> snapshots = new ArrayDeque<>(), eventControl = new ArrayDeque<>(), control = CONTROL_EXECUTOR, waits = new ArrayDeque<>(), audioWaits = new ArrayDeque<>();
    final AudioManager audio = new AudioManager(); final Context context = new Context(audio);
    final List<String> phases = new ArrayList<>(), audioPhases = new ArrayList<>();
    final List<JSONObject> routeChanges = new ArrayList<>(), interruptionChanges = new ArrayList<>();
    final AppEventRelay relay = new AppEventRelay("connection", this::call, main::post, control::add, waits::add,
        null, null, null, null, null, audioWaits::add, c -> AudioObserver.observeRoute(context, main, c), c -> AudioObserver.observeInterruptions(context, main, c), null);
    long routeGen = 1, interruptionGen = 1; boolean wantRoute, wantInterruptions, hostLost, audioResumed;
    JSONObject call(JSONObject req) {
        check("connection".equals(req.optString("connection")), "owner");
        switch (req.optString("kind")) {
            case "lifecycle": phases.add(req.optString("lifecycle")); if ("background".equals(req.optString("lifecycle"))) audioResumed = false; return JSON.object();
            case "audio-visibility": String p = req.optString("lifecycle"); audioPhases.add(p); audioResumed = "foreground".equals(p); routeGen++; interruptionGen++; return JSON.object();
            case "audio-route-interest": check(audioResumed, "route resume"); return hostLost ? JSON.object("error", JSON.object("code", "expired")) : JSON.object("audioRouteWatch", JSON.object("generation", routeGen, "active", wantRoute));
            case "audio-route-change": check(!hostLost && audioResumed && wantRoute && req.optLong("eventGeneration") == routeGen, "route gen"); routeChanges.add(req.optJSONObject("audioRouteChange")); return JSON.object();
            case "audio-interruption-interest": check(audioResumed, "int resume"); return hostLost ? JSON.object("error", JSON.object("code", "expired")) : JSON.object("audioInterruptionWatch", JSON.object("generation", interruptionGen, "active", wantInterruptions));
            case "audio-interruption-change": check(!hostLost && audioResumed && wantInterruptions && req.optLong("eventGeneration") == interruptionGen, "int gen"); interruptionChanges.add(req.optJSONObject("audioInterruptionChange")); return JSON.object();
            default: throw new AssertionError(req);
        }
    }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    static JSONObject route(boolean bt, boolean ext, String... o) { JSONArray a = new JSONArray(); for (String s : o) a.put(s); return JSON.object("outputs", a, "bluetoothActive", bt, "hasExternalOutput", ext); }
    static JSONObject interruption(String k, String r, boolean s) { return JSON.object("kind", k, "reason", r, "shouldResume", s); }
    static AudioDeviceInfo sink(int t) { return new AudioDeviceInfo(t, true); }
    void deliver() { while (!control.isEmpty()) control.remove().run(); }
    void pollAll() { main.drain(); while (!control.isEmpty()) { deliver(); main.drain(); } int n = audioWaits.size(); for (int i = 0; i < n; i++) audioWaits.remove().run(); main.drain(); deliver(); }
    void demandRoute(boolean a) { wantRoute = a; routeGen++; pollAll(); }
    void demandInterruptions(boolean a) { wantInterruptions = a; interruptionGen++; pollAll(); }
    void sampleRoute() { check(main.delayed.size() == 1, "1 delayed"); main.delayed.remove().run(); deliver(); }
    void checkDiscovery() {
        Context missing = new Context(null, null), noRouter = new Context(audio, null), throwing = new Context(audio, null);
        throwing.mediaRouterError = new IllegalStateException("unavailable");
        check(AudioObserver.operations(missing, false).isEmpty() && AudioObserver.operations(missing, true).equals(List.of("record"))
            && AudioObserver.operations(context, false).equals(List.of("observe-route", "observe-interruptions", "select-route"))
            && AudioObserver.operations(context, true).equals(List.of("record", "observe-route", "observe-interruptions", "select-route"))
            && audio.routeQueries == 0 && audio.focusRequests == 0 && audio.legacyFocusRequests == 0 && context.mediaRouter.showCalls == 0
            && AudioObserver.operations(noRouter, false).equals(List.of("observe-route", "observe-interruptions"))
            && AudioObserver.operations(throwing, true).equals(List.of("record", "observe-route", "observe-interruptions")), "discovery");
        int prev = Build.VERSION.SDK_INT;
        try {
            Build.VERSION.SDK_INT = 32; check(AudioObserver.operations(context, true).equals(List.of("record", "observe-interruptions")) && AudioObserver.observeRoute(context, main, routeChanges::add) == null, "API 32");
            Build.VERSION.SDK_INT = 33; check(AudioObserver.operations(context, false).equals(List.of("observe-route", "observe-interruptions")) && AudioObserver.operations(context, true).equals(List.of("record", "observe-route", "observe-interruptions")), "API 33");
        } finally { Build.VERSION.SDK_INT = prev; }
    }
    void checkRoutesAndInterruptions() {
        AudioDeviceInfo spk = sink(AudioDeviceInfo.TYPE_BUILTIN_SPEAKER), bt = sink(AudioDeviceInfo.TYPE_BLUETOOTH_A2DP);
        audio.devices = new AudioDeviceInfo[]{spk, bt}; audio.selected = List.of(bt);
        relay.visibility(true); demandRoute(true); demandInterruptions(true);
        check(audioWaits.isEmpty() && audio.routeQueries == 0 && audio.focusRequests == 0, "before resume");
        relay.audioVisibility(true); check(audioWaits.isEmpty() && audio.focusRequests == 0, "wait Go");
        pollAll();
        check(routeChanges.equals(List.of(route(true, true, "bluetooth-a2dp"))) && audio.routeQueries == 1 && main.delayed.size() == 1 && audio.focusRequests == 1 && audio.activeFocusRequest != null && interruptionChanges.isEmpty(), "init");
        audio.selected = List.of(spk); sampleRoute();
        check(routeChanges.equals(List.of(route(true, true, "bluetooth-a2dp"), route(false, false, "speaker"))), "speaker");
        AudioDeviceInfo usb = sink(AudioDeviceInfo.TYPE_USB_HEADSET), ble = sink(AudioDeviceInfo.TYPE_BLE_HEADSET), hdmi = sink(AudioDeviceInfo.TYPE_HDMI_EARC);
        audio.selected = List.of(hdmi, usb, ble, ble, new AudioDeviceInfo(AudioDeviceInfo.TYPE_WIRED_HEADSET, false)); sampleRoute();
        audio.selected = List.of(ble, usb, hdmi); sampleRoute();
        check(routeChanges.size() == 3 && routeChanges.get(2).equals(route(true, true, "bluetooth-le", "usb", "hdmi")), "canonical");
        AudioFocusRequest req = audio.activeFocusRequest;
        for (int ev : new int[]{AudioManager.AUDIOFOCUS_LOSS_TRANSIENT, AudioManager.AUDIOFOCUS_GAIN, AudioManager.AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK, AudioManager.AUDIOFOCUS_GAIN,
            AudioManager.AUDIOFOCUS_LOSS, AudioManager.AUDIOFOCUS_GAIN, AudioManager.AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK, AudioManager.AUDIOFOCUS_LOSS_TRANSIENT, AudioManager.AUDIOFOCUS_GAIN})
            req.listener.onAudioFocusChange(ev);
        deliver();
        check(interruptionChanges.equals(List.of(interruption("began", "transient", false), interruption("ended", "regained", true), interruption("duck", "duck", false), interruption("unduck", "regained", false),
            interruption("began", "loss", false), interruption("ended", "regained", false), interruption("duck", "duck", false), interruption("began", "transient", false), interruption("ended", "regained", true))), "focus: " + interruptionChanges);
        audioWaits.remove().run(); snapshots.add(() -> { throw new AssertionError("queued"); }); req.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_LOSS);
        relay.audioVisibility(false); check(main.delayed.isEmpty() && audio.activeFocusRequest == null && audio.focusAbandons == 1, "pause");
        while (!eventControl.isEmpty()) eventControl.remove().run();
        check(!audioResumed && snapshots.size() == 1, "pause priority"); snapshots.remove(); pollAll();
        check(audioWaits.isEmpty() && !audioResumed && phases.equals(List.of("foreground")) && routeChanges.size() == 3 && interruptionChanges.size() == 9, "pause fence");
        relay.audioVisibility(true); pollAll();
        check(main.delayed.size() == 1 && audio.focusRequests == 2 && routeChanges.size() == 4 && routeChanges.get(3).equals(routeChanges.get(2)), "resume");
        AudioFocusRequest req2 = audio.activeFocusRequest; demandRoute(false); demandInterruptions(false); req2.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_LOSS); deliver();
        check(main.delayed.isEmpty() && audio.activeFocusRequest == null && audio.focusAbandons == 2 && routeChanges.size() == 4 && interruptionChanges.size() == 9, "unsub");
        demandRoute(true); demandInterruptions(true); check(main.delayed.size() == 1 && audio.focusRequests == 3, "resub");
        relay.visibility(false); check(main.delayed.isEmpty() && audio.activeFocusRequest == null && audio.focusAbandons == 3, "stop"); pollAll(); check(audioWaits.isEmpty(), "stop poll");
        relay.visibility(true); pollAll(); check(main.delayed.size() == 1 && audio.focusRequests == 4, "fg");
        hostLost = true; pollAll(); check(main.delayed.isEmpty() && audio.activeFocusRequest == null && audio.focusAbandons == 4 && audioWaits.isEmpty(), "hostLost");
        hostLost = false; relay.visibility(false); relay.visibility(true); pollAll(); check(main.delayed.size() == 1 && audio.focusRequests == 5, "reconnected");
        relay.close(); main.drain(); deliver();
        check(main.delayed.isEmpty() && audio.activeFocusRequest == null && audio.focusAbandons == 5
            && phases.equals(List.of("foreground", "background", "foreground", "background", "foreground"))
            && audioPhases.equals(List.of("foreground", "background", "foreground", "foreground", "foreground")), "destroy");
    }
    void checkFocusFailureAndLegacyApi24() {
        AudioManager denied = new AudioManager(); denied.focusOutcome = AudioManager.AUDIOFOCUS_REQUEST_FAILED;
        List<JSONObject> de = new ArrayList<>(); Runnable cd = AudioObserver.observeInterruptions(new Context(denied), main, de::add);
        check(denied.focusRequests == 1 && denied.activeFocusRequest == null && denied.focusAbandons == 0 && de.equals(List.of(interruption("began", "loss", false))), "denied");
        cd.run(); check(denied.focusAbandons == 0, "denied cancel");
        int prev = Build.VERSION.SDK_INT;
        try {
            Build.VERSION.SDK_INT = 24; AudioManager leg = new AudioManager(); List<JSONObject> le = new ArrayList<>();
            Runnable cl = AudioObserver.observeInterruptions(new Context(leg), main, le::add);
            check(leg.legacyFocusRequests == 1 && leg.legacyFocusListener != null && leg.focusRequests == 0, "API 24");
            leg.legacyFocusListener.onAudioFocusChange(AudioManager.AUDIOFOCUS_LOSS_TRANSIENT); check(le.isEmpty(), "posted"); main.drain();
            check(le.equals(List.of(interruption("began", "transient", false))), "delivered");
            var l = leg.legacyFocusListener; cl.run(); check(leg.legacyFocusListener == null && leg.legacyFocusAbandons == 1, "abandon");
            l.onAudioFocusChange(AudioManager.AUDIOFOCUS_GAIN); main.drain(); check(le.size() == 1, "late ignored");
        } finally { Build.VERSION.SDK_INT = prev; }
    }
    public static void main(String[] args) { AudioEventChecks c = new AudioEventChecks(); c.checkDiscovery(); c.checkRoutesAndInterruptions(); c.checkFocusFailureAndLegacyApi24(); }
}`

func TestAndroidAudioRouteSelectionWithFakeMediaRouter(t *testing.T) {
	t.Parallel()
	dispatch := androidJavaSection(t, readAndroidSource(t, "Services.java"), `            else if(request.has("audioRoute")) {`, `            else if(request.has("mediaControls"))`)
	out := runAndroidJavac(t, androidFiles(
		androidAudioStubs(),
		androidRenderSources(t, "AudioObserver.java", "JSON.java"),
		map[string]string{"dev/gofastr/nativeui/AudioRouteSelectChecks.java": strings.Replace(androidAudioRouteSelectChecks, "// DISPATCH", dispatch, 1)},
	), "dev.gofastr.nativeui.AudioRouteSelectChecks")

	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSON lines, got %d:\n%s", len(lines), out)
	}
	var withRoute, withoutRoute audio.RouteSelectionResult
	for i, dst := range []*audio.RouteSelectionResult{&withRoute, &withoutRoute} {
		if err := json.Unmarshal([]byte(lines[i]), dst); err != nil {
			t.Fatalf("decode line %d %q: %v", i, lines[i], err)
		}
		if err := (audio.RouteSelectionRequest{}).Accept(*dst); err != nil {
			t.Fatalf("Go rejected payload %d %+v: %v", i, *dst, err)
		}
	}
	wantRoute := audio.Route{Outputs: []audio.OutputKind{audio.OutputSpeaker, audio.OutputBluetoothA2DP}, BluetoothActive: true, HasExternalOutput: true}
	if withRoute.Route == nil || !withRoute.Route.Equal(wantRoute) {
		t.Fatalf("route = %+v, want %+v", withRoute.Route, wantRoute)
	}
	if withoutRoute.Route != nil || !withoutRoute.HandedOff {
		t.Fatalf("route-less result = %+v, want HandedOff:true Route:nil", withoutRoute)
	}
}

const androidAudioRouteSelectChecks = `package dev.gofastr.nativeui;
import android.app.Activity; import android.media.*; import android.os.*; import java.util.List; import org.json.JSONObject;
public class AudioRouteSelectChecks {
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    static final class ServicesHarness {
        final Activity host; boolean foreground, disposed; JSONObject finished;
        ServicesHarness(Activity h) { host = h; }
        void finish(JSONObject o) { finished = o; }
        void run(JSONObject request, boolean admittedAction) {
            finished = null;
            if (false) {}
            // DISPATCH
            else throw new AssertionError("not dispatched");
        }
    }
    public static void main(String[] args) {
        AudioManager audio = new AudioManager();
        audio.selected = List.of(new AudioDeviceInfo(AudioDeviceInfo.TYPE_BLUETOOTH_A2DP, true), new AudioDeviceInfo(AudioDeviceInfo.TYPE_BUILTIN_SPEAKER, true), new AudioDeviceInfo(AudioDeviceInfo.TYPE_WIRED_HEADSET, false));
        MediaRouter2 router = new MediaRouter2(); Activity host = new Activity(audio, router); ServicesHarness h = new ServicesHarness(host);
        JSONObject pReq = JSON.object("audioRoute", JSON.object("mode", "system-picker")), dReq = JSON.object("audioRoute", JSON.object());
        int ib = MediaRouter2.instanceCalls;
        h.foreground = false; h.run(pReq, true); check("cancelled".equals(h.finished.optString("status")) && !h.finished.has("audioRoute"), "bg");
        h.foreground = true; h.run(pReq, false); check("cancelled".equals(h.finished.optString("status")) && !h.finished.has("audioRoute"), "unadmitted");
        h.disposed = true; h.run(pReq, true); check("cancelled".equals(h.finished.optString("status")) && !h.finished.has("audioRoute"), "disposed"); h.disposed = false;
        host.finishing = true; h.run(pReq, true); check("cancelled".equals(h.finished.optString("status")) && !h.finished.has("audioRoute"), "finishing"); host.finishing = false;
        host.destroyed = true; h.run(pReq, true); check("cancelled".equals(h.finished.optString("status")) && !h.finished.has("audioRoute"), "destroyed"); host.destroyed = false;
        Looper.current = Looper.WORKER; h.run(pReq, true); Looper.current = Looper.MAIN;
        check("cancelled".equals(h.finished.optString("status")) && !h.finished.has("audioRoute") && MediaRouter2.instanceCalls == ib && router.showCalls == 0, "off-main");
        JSONObject rNull = AudioObserver.selectRoute(host, null, true),
            rName = AudioObserver.selectRoute(host, JSON.object("mode", "system-picker", "deviceName", "AirPods"), true),
            rNum = AudioObserver.selectRoute(host, JSON.object("mode", 42), true),
            rBt = AudioObserver.selectRoute(host, JSON.object("mode", "bluetooth"), true);
        check("failed".equals(rNull.optString("status")) && !rNull.has("audioRoute")
            && "failed".equals(rName.optString("status")) && !rName.has("audioRoute")
            && "failed".equals(rNum.optString("status")) && !rNum.has("audioRoute")
            && "unsupported".equals(rBt.optString("status")) && !rBt.has("audioRoute")
            && MediaRouter2.instanceCalls == ib && router.showCalls == 0, "invalid");
        int prev = Build.VERSION.SDK_INT;
        try {
            Build.VERSION.SDK_INT = 33; h.run(pReq, true); check("unsupported".equals(h.finished.optString("status")) && !h.finished.has("audioRoute"), "API 33");
            Build.VERSION.SDK_INT = 24; h.run(dReq, true); check("unsupported".equals(h.finished.optString("status")) && !h.finished.has("audioRoute") && MediaRouter2.instanceCalls == ib && router.showCalls == 0, "API 24");
        } finally { Build.VERSION.SDK_INT = prev; }
        router.showResult = false; h.run(pReq, true); check("unsupported".equals(h.finished.optString("status")) && !h.finished.has("audioRoute") && router.showCalls == 1, "false");
        router.showResult = true;
        for (RuntimeException ex : new RuntimeException[]{new SecurityException("blocked"), new IllegalStateException("broken")}) {
            router.showError = ex; h.run(pReq, true); check("failed".equals(h.finished.optString("status")) && !h.finished.has("audioRoute"), "exc");
        }
        router.showError = null;
        h.run(dReq, true); JSONObject withRoute = h.finished.optJSONObject("audioRoute");
        check("completed".equals(h.finished.optString("status")) && withRoute != null && withRoute.optBoolean("handedOff") && withRoute.optJSONObject("route") != null && audio.focusRequests == 0, "ok: " + h.finished);
        JSONObject nr = AudioObserver.selectRoute(new Activity(null, router), JSON.object("mode", "system-picker"), true), noRoute = nr.optJSONObject("audioRoute");
        check("completed".equals(nr.optString("status")) && noRoute != null && noRoute.optBoolean("handedOff") && !noRoute.has("route"), "noAudio: " + nr);
        System.out.println(withRoute); System.out.println(noRoute);
    }
}`

func TestAndroidVideoPictureInPictureBuildGatingAndManifest(t *testing.T) {
	t.Parallel()
	const pipAttr, pipHook = `android:supportsPictureInPicture="true"`, `protected boolean pictureInPictureEnabled() { return true; }`
	for _, enabled := range []bool{false, true} {
		a := nativeApp(t).forAndroid(34)
		a.PictureInPicture = enabled
		for _, p := range []string{"android-emu", "android-device"} {
			if err := validateDeviceFeatures(a, p); err != nil {
				t.Fatalf("enabled=%t %s: %v", enabled, p, err)
			}
		}
		host := renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", a)
		if bytes.Contains(host, []byte(pipHook)) != enabled {
			t.Errorf("enabled=%t: unexpected pictureInPictureEnabled override", enabled)
		}
		manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
		wellFormed(t, "Android PiP manifest", manifest)
		if bytes.Contains(manifest, []byte(pipAttr)) != enabled {
			t.Errorf("enabled=%t: unexpected supportsPictureInPicture attribute", enabled)
		}
		if enabled {
			assertContainsAll(t, "PiP manifest", string(manifest), "orientation", "screenSize", "smallestScreenSize", "screenLayout")
			if validateDeviceFeatures(a, "ios-sim") == nil || validateDeviceFeatures(a, "ios-device") == nil {
				t.Fatal("iOS accepted --picture-in-picture")
			}
			wv := a
			wv.Renderer = "webview"
			if validateDeviceFeatures(wv, "android-emu") == nil {
				t.Fatal("WebView accepted --picture-in-picture")
			}
		}
	}
	profiles := inspectcmd.InspectProfiles()
	for _, name := range []string{"android", "uikit"} {
		idx := slices.IndexFunc(profiles, func(p inspectcmd.InspectProfile) bool { return p.Name == name })
		if idx < 0 || !slices.Equal(profiles[idx].Operations[string(nativeui.CapabilityVideo)], []string{video.PlayLocal, video.PlayStream, video.Seek}) {
			t.Fatalf("baseline %s video ops mismatch", name)
		}
	}
	assertAndroidFeatureCLIGating(t, "../../examples/gallery/gallerynative", "--picture-in-picture")
}

func TestAndroidVideoLifecycleWiring(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	assertContainsAll(t, "hello", androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);"),
		`caps.put(VideoPlayer.CAPABILITY, "available");`, `operations.put(VideoPlayer.CAPABILITY, VideoPlayer.operations(this, pictureInPictureEnabled()));`)
	assertAndroidJavaSections(t, []androidSectionCheck{
		{"onStop pip", activity, "protected void onStop()", "protected void onResume()", "if (inPictureInPictureMode || pipOwner != null)"},
		{"onStop suspend", activity, "protected void onStop()", "protected void onResume()", "if (current != null) current.suspend(false);"},
		{"onPipChanged", activity, "public void onPictureInPictureModeChanged(", "private void lockProtectedFrames()", "handlePictureInPictureModeChanged(isInPictureInPictureMode);"},
		{"preservePip", activity, "boolean shouldPreserveVideoForPictureInPicture(", "boolean enterVideoPictureInPicture(", "isActivityInPictureInPictureMode()"},
		{"onPause", activity, "protected void onPause()", "protected void onSaveInstanceState(", "if(current!=null)current.suspend();"},
		{"connect pip", activity, "private JSONObject connect(", "private JSONObject request(", "omitVideoOperation(hello, videoOps, VideoPlayer.PICTURE_IN_PICTURE)"},
		{"connect cap", activity, "private JSONObject connect(", "private JSONObject request(", "omitUnknownCapability(hello, VideoPlayer.CAPABILITY, message)"},
		{"connect remove", activity, "private JSONObject connect(", "private JSONObject request(", "advertised.remove(VideoPlayer.CAPABILITY);"},
		{"reconcile model", activity, "void reconcileComponents()", "void resumeComponents()", `JSONObject videoModel=screen.optJSONObject("video");`},
		{"reconcile release", activity, "void reconcileComponents()", "void resumeComponents()", "video.release();"},
		{"resume", activity, "void resumeComponents()", "void suspend()", "if(video!=null)video.resume();"},
		{"suspend pip", activity, "void suspend()", "void dispose()", "suspend(shouldPreserveVideoForPictureInPicture(this));"},
		{"suspend keep", activity, "void suspend()", "void dispose()", "if(video!=null && !keepVideoForPip)video.suspend();"},
		{"dispose", activity, "void dispose()", "private static class ComponentSlot", "if(video!=null){video.release();video=null;}"},
	})
}

func TestAndroidVideoHelloLegacyDowngrade(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "AndroidVideoHelloChecks", "", `
    public static void main(String[] args) throws Exception {
        Map<String, String> caps = avail("navigation/v1", "editor/v1", VideoPlayer.CAPABILITY);
        Map<String, List<String>> ops = Map.of(VideoPlayer.CAPABILITY, List.of("play-local", "play-stream", "seek", VideoPlayer.PICTURE_IN_PICTURE));
        var r0 = new AndroidVideoHelloChecks().rc(VideoPlayer.CAPABILITY); JSONObject a0 = r0.connect(caps, ops);
        check(r0.calls == 2 && !a0.getJSONObject("capabilities").has(VideoPlayer.CAPABILITY) && !a0.getJSONObject("operations").has(VideoPlayer.CAPABILITY), "mode0");
        var r1 = new AndroidVideoHelloChecks().ro(); JSONObject a1 = r1.connect(caps, ops);
        check(r1.calls == 2 && !a1.getJSONObject("capabilities").has(VideoPlayer.CAPABILITY) && !a1.has("operations"), "mode1");
        for (var rp : List.of(new AndroidVideoHelloChecks().rop(VideoPlayer.CAPABILITY, VideoPlayer.PICTURE_IN_PICTURE), new AndroidVideoHelloChecks().rgop(VideoPlayer.CAPABILITY, VideoPlayer.PICTURE_IN_PICTURE))) {
            JSONObject ap = rp.connect(caps, ops);
            check(rp.calls == 2 && "available".equals(ap.getJSONObject("capabilities").optString(VideoPlayer.CAPABILITY))
                && List.of("play-local", "play-stream", "seek").equals(ap.getJSONObject("operations").get(VideoPlayer.CAPABILITY)), "pip");
        }
    }`)
}

func androidVideoTestStubs() map[string]string {
	return androidFiles(
		androidStubs("json", "os", "util", "views"),
		map[string]string{
			"android/os/Handler.java": `package android.os;
import java.util.ArrayDeque;
public class Handler {
    public final ArrayDeque<Runnable> queue = new ArrayDeque<>();
    public boolean postDelayed(Runnable t, long ms) { return queue.add(t); }
    public void removeCallbacks(Runnable t) { queue.remove(t); }
    public void runPending() { int n = queue.size(); for (int i = 0; i < n && !queue.isEmpty(); i++) queue.remove().run(); }
}`,
			"android/content/res/Resources.java": `package android.content.res; import android.util.DisplayMetrics; public class Resources { private final DisplayMetrics m = new DisplayMetrics(); public DisplayMetrics getDisplayMetrics() { return m; } }`,
			"android/content/pm/PackageManager.java": `package android.content.pm;
public class PackageManager {
    public static final String FEATURE_PICTURE_IN_PICTURE = "android.software.picture_in_picture";
    public boolean pictureInPictureSupported = true;
    public boolean hasSystemFeature(String n) { return FEATURE_PICTURE_IN_PICTURE.equals(n) && pictureInPictureSupported; }
}`,
			"android/util/Rational.java": `package android.util;
public final class Rational {
    private final int n, d; public Rational(int n, int d) { this.n = n; this.d = d; }
    public int getNumerator() { return n; } public int getDenominator() { return d; }
    @Override public String toString() { return n + "/" + d; }
}`,
			"android/app/PictureInPictureParams.java": `package android.app;
import android.util.Rational;
public final class PictureInPictureParams {
    public final Rational aspectRatio; private PictureInPictureParams(Rational r) { aspectRatio = r; }
    public static final class Builder {
        private Rational r;
        public Builder setAspectRatio(Rational v) {
            if (v != null) { double q = (double) v.getNumerator() / v.getDenominator(); if (q < 100.0/239.0 - 1e-9 || q > 239.0/100.0 + 1e-9) throw new IllegalArgumentException("bounds: " + v); }
            r = v; return this;
        }
        public PictureInPictureParams build() { return new PictureInPictureParams(r); }
    }
}`,
			"android/content/Context.java": `package android.content;
import android.content.pm.PackageManager; import android.content.res.Resources; import android.media.AudioManager;
public class Context {
    public static final String AUDIO_SERVICE = "audio";
    private final AudioManager am; private final Resources res = new Resources(); public PackageManager packageManager = new PackageManager();
    public Context(AudioManager a) { am = a; }
    public Object getSystemService(String n) { return AUDIO_SERVICE.equals(n) ? am : null; }
    public Resources getResources() { return res; } public PackageManager getPackageManager() { return packageManager; }
}`,
			"android/app/Activity.java": `package android.app;
import android.content.Context; import android.media.AudioManager;
public class Activity extends Context {
    public boolean pipMode, enterPipResult = true; public RuntimeException enterPipException; public PictureInPictureParams lastPipParams; public int enterPipCalls;
    public Activity(AudioManager a) { super(a); }
    public boolean isInPictureInPictureMode() { return pipMode; }
    public boolean enterPictureInPictureMode(PictureInPictureParams p) {
        enterPipCalls++; lastPipParams = p; if (enterPipException != null) throw enterPipException; if (enterPipResult) pipMode = true; return enterPipResult;
    }
}`,
			"android/net/Uri.java":                 `package android.net; import java.io.File; public final class Uri { private final String v; private Uri(String v){this.v=v;} public static Uri parse(String v){return new Uri(v);} public static Uri fromFile(File f){return new Uri(f.toURI().toString());} @Override public String toString(){return v;} }`,
			"android/media/AudioAttributes.java":   `package android.media; public final class AudioAttributes { public static final int USAGE_MEDIA = 1, CONTENT_TYPE_MOVIE = 3; public static final class Builder { public Builder setUsage(int u){return this;} public Builder setContentType(int c){return this;} public AudioAttributes build(){return new AudioAttributes();} } }`,
			"android/media/AudioFocusRequest.java": `package android.media; public final class AudioFocusRequest { final AudioManager.OnAudioFocusChangeListener listener; private AudioFocusRequest(AudioManager.OnAudioFocusChangeListener l){listener=l;} public static final class Builder { private AudioManager.OnAudioFocusChangeListener l; public Builder(int g){} public Builder setAudioAttributes(AudioAttributes a){return this;} public Builder setOnAudioFocusChangeListener(AudioManager.OnAudioFocusChangeListener l){this.l=l;return this;} public AudioFocusRequest build(){return new AudioFocusRequest(l);} } }`,
			"android/media/AudioManager.java": `package android.media;
import java.util.*;
public class AudioManager {
    public static final int STREAM_MUSIC=3, AUDIOFOCUS_GAIN_TRANSIENT=2, AUDIOFOCUS_REQUEST_FAILED=0, AUDIOFOCUS_REQUEST_GRANTED=1,
        AUDIOFOCUS_LOSS=-1, AUDIOFOCUS_LOSS_TRANSIENT=-2, AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK=-3;
    public interface OnAudioFocusChangeListener { void onAudioFocusChange(int c); }
    public boolean grantFocus = true; public int focusRequests, api26Requests, api26Abandons, legacyRequests, legacyAbandons, activeFocusCount;
    private final Set<Object> owners = new HashSet<>(); private OnAudioFocusChangeListener current;
    public int requestAudioFocus(AudioFocusRequest r) { focusRequests++; if (!grantFocus) return AUDIOFOCUS_REQUEST_FAILED; api26Requests++; owners.add(r); activeFocusCount = owners.size(); current = r.listener; return AUDIOFOCUS_REQUEST_GRANTED; }
    public int abandonAudioFocusRequest(AudioFocusRequest r) { api26Abandons++; owners.remove(r); activeFocusCount = owners.size(); if (current == r.listener) current = null; return AUDIOFOCUS_REQUEST_GRANTED; }
    public int requestAudioFocus(OnAudioFocusChangeListener l, int s, int d) { focusRequests++; if (!grantFocus) return AUDIOFOCUS_REQUEST_FAILED; legacyRequests++; owners.add(l); activeFocusCount = owners.size(); current = l; return AUDIOFOCUS_REQUEST_GRANTED; }
    public int abandonAudioFocus(OnAudioFocusChangeListener l) { legacyAbandons++; owners.remove(l); activeFocusCount = owners.size(); if (current == l) current = null; return AUDIOFOCUS_REQUEST_GRANTED; }
    public void dispatchFocusChange(int c) { if (current != null) current.onAudioFocusChange(c); }
}`,
			"android/media/MediaPlayer.java": `package android.media;
import android.content.Context; import android.net.Uri; import android.view.SurfaceHolder; import java.io.IOException;
public class MediaPlayer {
    public static final int MEDIA_ERROR_SERVER_DIED=100, MEDIA_ERROR_IO=-1004, MEDIA_ERROR_MALFORMED=-1007, MEDIA_ERROR_UNSUPPORTED=-1010, MEDIA_ERROR_TIMED_OUT=-110;
    public interface OnPreparedListener { void onPrepared(MediaPlayer mp); }
    public interface OnCompletionListener { void onCompletion(MediaPlayer mp); }
    public interface OnErrorListener { boolean onError(MediaPlayer mp, int w, int e); }
    public interface OnVideoSizeChangedListener { void onVideoSizeChanged(MediaPlayer mp, int w, int h); }
    public static MediaPlayer latest; public Uri source; public SurfaceHolder display;
    public int duration, position, startCount, releaseCount; public float leftVolume = 1f, rightVolume = 1f;
    public boolean looping, preparing, playing, failStart; private boolean prepared;
    public OnPreparedListener preparedListener; public OnCompletionListener completionListener; public OnErrorListener errorListener;
    public MediaPlayer() { latest = this; }
    public void setAudioAttributes(AudioAttributes a) {} public void setDataSource(Context c, Uri u) throws IOException { source = u; }
    public void setDisplay(SurfaceHolder h) { display = h; } public void setScreenOnWhilePlaying(boolean o) {}
    public void setOnPreparedListener(OnPreparedListener l) { preparedListener = l; } public void setOnCompletionListener(OnCompletionListener l) { completionListener = l; }
    public void setOnErrorListener(OnErrorListener l) { errorListener = l; } public void setOnVideoSizeChangedListener(OnVideoSizeChangedListener l) {}
    public void prepareAsync() { preparing = true; }
    public void start() { req(); if (failStart) throw new IllegalStateException("fail"); playing = true; startCount++; }
    public void pause() { req(); playing = false; } public void release() { playing = false; releaseCount++; }
    public boolean isPlaying() { req(); return playing; } public int getCurrentPosition() { req(); return position; }
    public int getVideoWidth() { return 640; } public int getVideoHeight() { return 360; } public int getDuration() { return duration; }
    public void seekTo(int ms) { req(); position = ms; } public void setVolume(float l, float r) { req(); leftVolume = l; rightVolume = r; }
    public void setLooping(boolean l) { req(); looping = l; }
    private void req() { if (!prepared || releaseCount != 0) throw new IllegalStateException("not prepared"); }
    public void dispatchPrepared(int d) { if (!preparing) throw new IllegalStateException("not preparing"); duration = d; preparing = false; prepared = true; if (preparedListener != null) preparedListener.onPrepared(this); }
    public void dispatchCompletion() { playing = false; if (completionListener != null) completionListener.onCompletion(this); }
    public void dispatchError(int w, int e) { playing = false; if (errorListener != null) errorListener.onError(this, w, e); }
}`,
			"android/view/SurfaceHolder.java": `package android.view;
public interface SurfaceHolder {
    interface Callback { void surfaceCreated(SurfaceHolder h); void surfaceChanged(SurfaceHolder h, int f, int w, int he); void surfaceDestroyed(SurfaceHolder h); }
    void addCallback(Callback cb); void removeCallback(Callback cb);
}`,
			"android/view/SurfaceView.java": `package android.view;
import android.content.Context;
public class SurfaceView extends View {
    private SurfaceHolder.Callback cb;
    private final SurfaceHolder holder = new SurfaceHolder() {
        @Override public void addCallback(Callback c) { cb = c; }
        @Override public void removeCallback(Callback c) { if (cb == c) cb = null; }
    };
    public SurfaceView(Context c) { super(c); } public SurfaceHolder getHolder() { return holder; }
    public void dispatchSurfaceCreated() { if (cb != null) cb.surfaceCreated(holder); }
    public void dispatchSurfaceDestroyed() { if (cb != null) cb.surfaceDestroyed(holder); }
}`,
		},
	)
}

func TestAndroidVideoPlayerFixture(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	appDir, outsideDir := filepath.Join(dir, "app"), filepath.Join(dir, "outside")
	for _, d := range []string{filepath.Join(appDir, "clips"), outsideDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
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
	}

	mustPlayerJSON := func(p video.Player) string {
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
		return string(mustMarshalJSON(t, p))
	}
	localJSON := mustPlayerJSON(video.Player{LocalPath: "clips/intro.mp4", Title: "Intro Clip", InitialPositionMillis: 2500, Muted: true, PosterLabel: "Opening frame"})
	streamJSON, refreshedStreamJSON, mutedStreamJSON := androidVideoRefreshConfigs(t)
	autoPlayJSON := mustPlayerJSON(video.Player{LocalPath: "clips/second.webm", Title: "Looping Clip", Loop: true, AutoPlay: true})
	eventsOut := filepath.Join(dir, "events.jsonl")

	runAndroidJavac(t, androidFiles(
		androidVideoTestStubs(),
		androidRenderSources(t, "VideoPlayer.java"),
		map[string]string{"dev/gofastr/nativeui/AndroidVideoFixture.java": readTestdata(t, "AndroidVideoFixture.java")},
	), "dev.gofastr.nativeui.AndroidVideoFixture", appDir, eventsOut, symlinkMode, localJSON, streamJSON, autoPlayJSON, refreshedStreamJSON, mutedStreamJSON)

	rawEvents, err := os.ReadFile(eventsOut)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawEvents)), "\n")
	if len(lines) < 10 {
		t.Fatalf("expected >= 10 events, got %d", len(lines))
	}
	var sawTrue, sawFalse bool
	for i, line := range lines {
		var ev video.PlaybackEvent
		dec := json.NewDecoder(strings.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&ev); err != nil {
			t.Fatalf("event %d decode: %v", i, err)
		}
		if err := ev.Validate(); err != nil {
			t.Fatalf("event %d validate: %v", i, err)
		}
		if ev.PictureInPicture {
			sawTrue = true
		} else {
			sawFalse = true
		}
	}
	if !sawTrue || !sawFalse {
		t.Fatalf("expected both PiP true/false events: true=%t false=%t", sawTrue, sawFalse)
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
			Capabilities: map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityVideo: nativeui.SupportAvailable},
			Operations:   map[nativeui.Capability][]string{nativeui.CapabilityVideo: {video.PlayStream}},
		},
	})
	if hello.Error != nil {
		t.Fatal(hello.Error)
	}
	initial := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: "/"})
	refresh := nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "render-media", Connection: hello.Connection, Instance: initial.Instance}
	encode := func(r nativeui.Reply) string {
		if r.Error != nil || r.Screen == nil || r.Screen.Video == nil || *r.Screen.Video != player {
			t.Fatalf("video reply = %+v, want %+v", r, player)
		}
		return string(mustMarshalJSON(t, r.Screen.Video))
	}
	opened = encode(initial)
	refreshed = encode(rt.Handle(ctx, refresh))
	player.Muted = true
	return opened, refreshed, encode(rt.Handle(ctx, refresh))
}

func TestAndroidVideoActivityMountVisibility(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	videoReconcile := androidJavaSection(t, activity, `            JSONObject videoModel=screen.optJSONObject("video");`, `            Set<String> retained=new HashSet<>();`)
	resumeComponents := androidJavaSection(t, activity, "        void resumeComponents() {", "        void suspend() {")
	suspendMethod := androidJavaSection(t, activity, "        void suspend() {", "        void dispose() {")

	filesDir := filepath.Join(t.TempDir(), "files")
	if err := os.MkdirAll(filepath.Join(filesDir, "app", "clips"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filesDir, "app", "clips", "intro.mp4"), []byte("fixture-video"), 0o600); err != nil {
		t.Fatal(err)
	}
	harness := `package dev.gofastr.nativeui;
import android.media.*; import android.os.Handler; import android.widget.LinearLayout; import java.io.File; import java.util.*; import org.json.JSONObject;
public class GofastrActivity extends android.app.Activity {
    private final File filesDir; final Handler main = new Handler();
    final VideoPlayer.PictureInPictureHost videoPipHost = new VideoPlayer.PictureInPictureHost() {
        @Override public boolean isPictureInPictureSupported() { return false; }
        @Override public boolean enterPictureInPicture(VideoPlayer p, int w, int h) { return false; }
        @Override public void clearPictureInPictureOwner(VideoPlayer p) {}
    };
    GofastrActivity(AudioManager a, File f) { super(a); filesDir = f; }
    File getFilesDir() { return filesDir; } void failure(String m, Exception e) { throw new RuntimeException(m, e); }
    boolean shouldPreserveVideoForPictureInPicture(Frame f) { return false; }
    static class Component { void resume() {} void suspend() {} }
    static class ComponentSlot { final Component component = new Component(); }
    static class Legacy { void suspend() {} } static class RevealedRow { void close() {} }
    static class FormControls { static class SecureTextControl { boolean masked; void remask() { masked = true; } } }
    class Frame {
        JSONObject screen = new JSONObject(); LinearLayout media = new LinearLayout(GofastrActivity.this);
        Legacy legacy; RevealedRow revealedRow; VideoPlayer video; boolean componentsVisible;
        final Map<String, ComponentSlot> components = new LinkedHashMap<>(); final Map<String, FormControls.SecureTextControl> secureControls = new LinkedHashMap<>();
        void reconcileVideo() {` + videoReconcile + `}` + resumeComponents + suspendMethod + `
    }
    private static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    public static void main(String[] args) {
        AudioManager audio = new AudioManager(); GofastrActivity act = new GofastrActivity(audio, new File(args[0])); JSONObject cfg = new JSONObject(args[1]);
        Frame hf = act.new Frame(); hf.screen.put("video", cfg); hf.reconcileVideo();
        check(hf.video != null && hf.media.children.size() == 1, "mount");
        hf.video.videoSurface().dispatchSurfaceCreated(); MediaPlayer hm = MediaPlayer.latest; hm.dispatchPrepared(5000);
        check(VideoPlayer.STATE_READY.equals(hf.video.state()) && !hm.playing && hm.startCount == 0 && !hf.video.hasAudioFocus() && audio.focusRequests == 0, "hidden no autoplay");
        hf.resumeComponents();
        check(VideoPlayer.STATE_PLAYING.equals(hf.video.state()) && hm.playing && hm.startCount == 1 && hf.video.hasAudioFocus() && audio.activeFocusCount == 1, "resume autoplay");
        var sec = new FormControls.SecureTextControl(); hf.secureControls.put("password", sec); hf.suspend();
        check(sec.masked && !hf.componentsVisible && VideoPlayer.STATE_PAUSED.equals(hf.video.state()) && !hm.playing && !hf.video.hasAudioFocus() && audio.activeFocusCount == 0, "suspend");
        hf.screen = new JSONObject(); hf.reconcileVideo(); check(hf.video == null && hf.media.children.isEmpty() && hm.releaseCount == 1, "remove");
        Frame vf = act.new Frame(); vf.resumeComponents(); vf.screen.put("video", cfg); vf.reconcileVideo();
        vf.video.videoSurface().dispatchSurfaceCreated(); MediaPlayer vm = MediaPlayer.latest; vm.dispatchPrepared(5000);
        check(VideoPlayer.STATE_PLAYING.equals(vf.video.state()) && vm.playing && vf.video.hasAudioFocus(), "visible autoplay");
        VideoPlayer orig = vf.video; vm.position = 1800; vf.reconcileVideo();
        check(vf.video == orig && MediaPlayer.latest == vm && vm.releaseCount == 0 && VideoPlayer.STATE_PLAYING.equals(vf.video.state()) && vm.position == 1800, "reconcile in place");
        vf.suspend();
    }
}`
	runAndroidJavac(t, androidFiles(
		androidVideoTestStubs(),
		androidRenderSources(t, "VideoPlayer.java"),
		map[string]string{"dev/gofastr/nativeui/GofastrActivity.java": harness},
	), "dev.gofastr.nativeui.GofastrActivity", filesDir, string(mustMarshalJSON(t, video.Player{LocalPath: "clips/intro.mp4", Title: "Autoplay Clip", AutoPlay: true})))
}

func TestAndroidMediaControlsBuildGatingAndManifestDeduplication(t *testing.T) {
	t.Parallel()
	const (
		fgPerm      = `<uses-permission android:name="android.permission.FOREGROUND_SERVICE" />`
		mediaPerm   = `<uses-permission android:name="android.permission.FOREGROUND_SERVICE_MEDIA_PLAYBACK" />`
		serviceDecl = `<service android:name="dev.gofastr.nativeui.MediaPlaybackService" android:exported="false" android:foregroundServiceType="mediaPlayback" />`
		hook        = `protected boolean backgroundAudioEnabled() { return true; }`
	)
	for _, enabled := range []bool{false, true} {
		a := nativeApp(t).forAndroid(34)
		a.AndroidBackgroundAudio = enabled
		for _, p := range []string{"android-emu", "android-device"} {
			if err := validateDeviceFeatures(a, p); err != nil {
				t.Fatalf("enabled=%t %s: %v", enabled, p, err)
			}
		}
		if bytes.Contains(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", a), []byte(hook)) != enabled {
			t.Errorf("enabled=%t: unexpected backgroundAudioEnabled override", enabled)
		}
		manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
		wellFormed(t, "Android background audio manifest", manifest)
		for _, decl := range []string{fgPerm, mediaPerm, serviceDecl} {
			if bytes.Contains(manifest, []byte(decl)) != enabled {
				t.Errorf("enabled=%t: unexpected %s", enabled, decl)
			}
		}
		if enabled {
			withExt := a
			withExt.Extensions = []compiledExtension{{manifest: extension.Manifest{
				Name: "example.ext/v1", Android: &extension.Android{Permissions: []string{"android.permission.FOREGROUND_SERVICE", "android.permission.FOREGROUND_SERVICE_MEDIA_PLAYBACK", "android.permission.WAKE_LOCK"}},
			}}}
			dedup := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", withExt)
			wellFormed(t, "dedup manifest", dedup)
			for _, perm := range []string{`"android.permission.FOREGROUND_SERVICE"`, `"android.permission.FOREGROUND_SERVICE_MEDIA_PLAYBACK"`, `"android.permission.WAKE_LOCK"`} {
				if n := bytes.Count(dedup, []byte(perm)); n != 1 {
					t.Errorf("%s declared %d times, want 1", perm, n)
				}
			}
			if validateDeviceFeatures(a, "ios-sim") == nil || validateDeviceFeatures(a, "ios-device") == nil {
				t.Fatal("iOS accepted --android-background-audio")
			}
			wv := a
			wv.Renderer = "webview"
			if validateDeviceFeatures(wv, "android-emu") == nil {
				t.Fatal("WebView accepted --android-background-audio")
			}
		}
	}
	assertAndroidFeatureCLIGating(t, "../../examples/gallery/gallerynative", "--android-background-audio")
}

func TestAndroidMediaControlsHostWiringAndLegacyHello(t *testing.T) {
	t.Parallel()
	activity, services := readAndroidSource(t, "GofastrActivity.java"), readAndroidSource(t, "Services.java")
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	assertContainsAll(t, "hello", hello, `caps.put("media-controls/v1", backgroundAudioEnabled() ? "available" : "unavailable");`, `if (backgroundAudioEnabled()) operations.put("media-controls/v1", MediaControls.operations());`)
	assertNotContainsAny(t, "hello", hello, "MediaSession", "MediaPlaybackService")
	assertContainsAll(t, "onDestroy", androidJavaSection(t, activity, "protected void onDestroy()", "JSONObject command(JSONObject request)"),
		"if (mediaControlsEvents != null) mediaControlsEvents.close();", "mediaControlsWaits.shutdown();")
	assertAndroidJavaSections(t, []androidSectionCheck{
		{"Services run", services, "void run(", "private void openURL(", `else if(request.has("mediaControls")) mediaControls.perform(request.optJSONObject("mediaControls"), admittedAction && foreground, taskCallback(this::finish));`},
		{"Services pause", services, "void pause()", "void stopped()", "mediaControls.pause();"},
		{"Services stopped", services, "void stopped()", "void ownerLost(", "mediaControls.stopped();"},
		{"Services dispose", services, "void dispose()", "void activityResult(", "mediaControls.dispose();"},
	})
	runAndroidHelloFixture(t, "MediaControlsHelloChecks", "", `
    public static void main(String[] args) throws Exception {
        Map<String, String> c = avail("lifecycle/v1", "media-controls/v1");
        Map<String, List<String>> o = Map.of("media-controls/v1", List.of("publish", "clear", "observe-controls"), "deviceinfo/v1", List.of("info", "battery", "observe-battery"));
        var h0 = new MediaControlsHelloChecks(); JSONObject a0 = h0.connect(c, o);
        check(h0.calls == 1 && a0.getJSONObject("capabilities").has("media-controls/v1") && a0.getJSONObject("operations").has("media-controls/v1"), "modern");
        for (var h : List.of(new MediaControlsHelloChecks().rc("media-controls/v1"), new MediaControlsHelloChecks().rc("lifecycle/v1"), new MediaControlsHelloChecks().ro())) {
            JSONObject a = h.connect(c, o), ops = a.optJSONObject("operations");
            check(h.calls == 2 && !a.getJSONObject("capabilities").has("media-controls/v1") && (ops == null || !ops.has("media-controls/v1")), "downgrade=" + a);
        }
    }`)
}

func TestAndroidMediaControlsAdapterBehavior(t *testing.T) {
	t.Parallel()
	runAndroidJavac(t, androidFiles(
		androidStubs("json", "r", "os", "util"),
		androidRenderSources(t, "MediaControls.java", "MediaPlaybackService.java", "BackgroundLocationService.java", "AppEventRelay.java", "MotionEventRelay.java", "JSON.java"),
		map[string]string{
			"dev/gofastr/nativeui/AndroidMediaControlsFixture.java": readTestdata(t, "AndroidMediaControlsFixture.java"),
			"android/content/pm/ServiceInfo.java":                   androidSDKStubGroups["content-base"]["android/content/pm/ServiceInfo.java"],
			"android/content/ComponentName.java":                    `package android.content; public class ComponentName {}`,
			"android/content/pm/PackageManager.java":                `package android.content.pm; import android.content.Intent; public class PackageManager { public Intent getLaunchIntentForPackage(String p) { return new Intent().setAction("android.intent.action.MAIN"); } }`,
			"android/content/Intent.java": `package android.content;
import java.util.*;
public class Intent {
    public Class<?> target; public String action; public final Map<String, Object> extras = new LinkedHashMap<>();
    public Intent() {} public Intent(Context c, Class<?> cls) { target = cls; }
    public Intent setAction(String a) { action = a; return this; } public String getAction() { return action; }
    public Intent putExtra(String k, String v) { extras.put(k, v); return this; }
    public String getStringExtra(String k) { Object v = extras.get(k); return v instanceof String ? (String) v : null; }
}`,
			"android/content/Context.java": `package android.content;
import android.app.NotificationManager; import android.content.pm.PackageManager; import java.util.*;
public class Context {
    public static final String NOTIFICATION_SERVICE = "notification";
    public final List<Intent> startedServices = new ArrayList<>(), startedForegroundServices = new ArrayList<>();
    public boolean refuseLaunch, missingService; public NotificationManager notificationManager = new NotificationManager();
    public final PackageManager packageManager = new PackageManager();
    public ComponentName startService(Intent i) { if (refuseLaunch) throw new SecurityException("/private/service-launch"); startedServices.add(i); return missingService ? null : new ComponentName(); }
    public ComponentName startForegroundService(Intent i) { if (refuseLaunch) throw new SecurityException("/private/service-launch"); startedForegroundServices.add(i); return missingService ? null : new ComponentName(); }
    public Object getSystemService(String n) { return NOTIFICATION_SERVICE.equals(n) ? notificationManager : null; }
    public PackageManager getPackageManager() { return packageManager; } public String getPackageName() { return "dev.gofastr.test"; }
}`,
			"android/graphics/drawable/Icon.java":  `package android.graphics.drawable; import android.content.Context; public class Icon { public final int resId; private Icon(int id){resId=id;} public static Icon createWithResource(Context c, int id){return new Icon(id);} }`,
			"android/app/PendingIntent.java":       `package android.app; import android.content.*; public class PendingIntent { public static final int FLAG_IMMUTABLE=1<<26, FLAG_UPDATE_CURRENT=1<<27; public final Intent intent; private PendingIntent(Intent i){intent=i;} public static PendingIntent getActivity(Context c,int r,Intent i,int f){return new PendingIntent(i);} public static PendingIntent getService(Context c,int r,Intent i,int f){return new PendingIntent(i);} }`,
			"android/app/NotificationChannel.java": `package android.app; public class NotificationChannel { public final String id, name; public final int importance; public boolean showBadge = true; public NotificationChannel(String id, CharSequence n, int imp){this.id=id; name=n.toString(); importance=imp;} public int getImportance(){return importance;} public void setShowBadge(boolean s){showBadge=s;} }`,
			"android/app/NotificationManager.java": `package android.app;
import java.util.*;
public class NotificationManager {
    public static final int IMPORTANCE_NONE = 0, IMPORTANCE_LOW = 2;
    public boolean enabled = true; public NotificationChannel channel;
    public final List<NotificationChannel> channels = new ArrayList<>(); public final Map<Integer, Notification> notifications = new HashMap<>();
    public boolean areNotificationsEnabled() { return enabled; } public NotificationChannel getNotificationChannel(String id) { return channel; }
    public void createNotificationChannel(NotificationChannel ch) { channels.add(ch); }
    public void notify(int id, Notification n) { notifications.put(id, n); } public void cancel(int id) { notifications.remove(id); }
}`,
			"android/app/Notification.java": `package android.app;
import android.content.Context; import android.graphics.drawable.Icon; import android.media.session.MediaSession; import java.util.*;
public class Notification {
    public static final int VISIBILITY_PRIVATE = 0, VISIBILITY_PUBLIC = 1;
    public Style style; public String title, text; public boolean ongoing; public final List<Action> actions = new ArrayList<>();
    public static class Style {}
    public static class MediaStyle extends Style {
        public MediaSession.Token token; public int[] compactActions;
        public MediaStyle setMediaSession(MediaSession.Token t) { token = t; return this; }
        public MediaStyle setShowActionsInCompactView(int... a) { compactActions = a; return this; }
    }
    public static class Action {
        public final Icon icon; public final CharSequence title; public final PendingIntent intent;
        public Action(Icon i, CharSequence t, PendingIntent p) { icon=i; title=t; intent=p; }
        public static class Builder { private final Icon i; private final CharSequence t; private final PendingIntent p; public Builder(Icon i, CharSequence t, PendingIntent p){this.i=i;this.t=t;this.p=p;} public Action build(){return new Action(i,t,p);} }
    }
    public static class Builder {
        private final Notification n = new Notification();
        public Builder(Context c) {} public Builder(Context c, String id) {}
        public Builder setSmallIcon(int r) { return this; }
        public Builder setContentTitle(CharSequence t) { n.title = t == null ? "" : t.toString(); return this; }
        public Builder setContentText(CharSequence t) { n.text = t == null ? "" : t.toString(); return this; }
        public Builder setOngoing(boolean o) { n.ongoing = o; return this; } public Builder setVisibility(int v) { return this; }
        public Builder setContentIntent(PendingIntent p) { return this; } public Builder addAction(Action a) { n.actions.add(a); return this; }
        public Builder setStyle(Style s) { n.style = s; return this; } public Notification build() { return n; }
    }
}`,
			"android/app/Service.java": `package android.app;
import android.content.*; import android.os.IBinder;
public abstract class Service extends Context {
    public static final int START_NOT_STICKY = 2, STOP_FOREGROUND_REMOVE = 1, STOP_FOREGROUND_DETACH = 2;
    private Context delegate; public Notification foregroundNotification; public int foregroundType, foregroundId; public boolean stoppedSelf, refusePromotion;
    public void attachContext(Context c) { delegate = c; }
    @Override public Object getSystemService(String n) { return delegate != null ? delegate.getSystemService(n) : super.getSystemService(n); }
    @Override public android.content.pm.PackageManager getPackageManager() { return delegate != null ? delegate.getPackageManager() : super.getPackageManager(); }
    @Override public String getPackageName() { return delegate != null ? delegate.getPackageName() : super.getPackageName(); }
    public abstract IBinder onBind(Intent i);
    public int onStartCommand(Intent i, int f, int id) { return START_NOT_STICKY; } public void onTaskRemoved(Intent i) {} public void onDestroy() {}
    public void startForeground(int id, Notification n) { if (refusePromotion) throw new SecurityException("/private/service-promotion"); foregroundNotification = n; foregroundId = id; ((NotificationManager) getSystemService(NOTIFICATION_SERVICE)).notify(id, n); }
    public void startForeground(int id, Notification n, int t) { startForeground(id, n); foregroundType = t; }
    public void stopForeground(int f) { if (f == STOP_FOREGROUND_REMOVE) ((NotificationManager) getSystemService(NOTIFICATION_SERVICE)).cancel(foregroundId); foregroundNotification = null; }
    public void stopSelf() { stoppedSelf = true; } public void stopSelf(int id) { stopSelf(); }
}`,
			"android/media/MediaMetadata.java": `package android.media;
import java.util.*;
public class MediaMetadata {
    public static final String METADATA_KEY_TITLE="android.media.metadata.TITLE", METADATA_KEY_ARTIST="android.media.metadata.ARTIST",
        METADATA_KEY_ALBUM="android.media.metadata.ALBUM", METADATA_KEY_DURATION="android.media.metadata.DURATION";
    public final Map<String, String> strings = new LinkedHashMap<>(); public final Map<String, Long> longs = new LinkedHashMap<>();
    public static class Builder {
        private final MediaMetadata m = new MediaMetadata();
        public Builder putString(String k, String v) { m.strings.put(k, v); return this; }
        public Builder putLong(String k, long v) { m.longs.put(k, v); return this; }
        public MediaMetadata build() { return m; }
    }
}`,
			"android/media/session/PlaybackState.java": `package android.media.session;
public class PlaybackState {
    public static final int STATE_STOPPED=1, STATE_PAUSED=2, STATE_PLAYING=3, STATE_BUFFERING=6;
    public static final long ACTION_STOP=1L<<0, ACTION_PAUSE=1L<<1, ACTION_PLAY=1L<<2, ACTION_SKIP_TO_PREVIOUS=1L<<4, ACTION_SKIP_TO_NEXT=1L<<5, ACTION_SEEK_TO=1L<<8, ACTION_PLAY_PAUSE=1L<<9;
    public int state; public long position, actions; public float speed;
    public static class Builder {
        private final PlaybackState s = new PlaybackState();
        public Builder setActions(long a) { s.actions = a; return this; }
        public Builder setState(int st, long p, float sp) { s.state = st; s.position = p; s.speed = sp; return this; }
        public PlaybackState build() { return s; }
    }
}`,
			"android/media/session/MediaSession.java": `package android.media.session;
import android.content.Context; import android.media.MediaMetadata; import java.util.*;
public class MediaSession {
    public static final List<MediaSession> created = new ArrayList<>(); public static void resetTracking() { created.clear(); }
    public static class Token {}
    public static abstract class Callback { public void onPlay(){} public void onPause(){} public void onStop(){} public void onSkipToNext(){} public void onSkipToPrevious(){} public void onSeekTo(long p){} }
    public final String tag; public final Token token = new Token(); public Callback callback; public MediaMetadata metadata; public PlaybackState playbackState; public boolean active, released;
    public MediaSession(Context c, String t) { tag = t; created.add(this); }
    public void setCallback(Callback cb) { callback = cb; } public void setMetadata(MediaMetadata m) { metadata = m; }
    public void setPlaybackState(PlaybackState s) { playbackState = s; } public void setActive(boolean a) { active = a; }
    public Token getSessionToken() { return token; } public void release() { released = true; }
}`,
		},
	), "dev.gofastr.nativeui.AndroidMediaControlsFixture")
}

func TestAndroidScreenShareBuildGating(t *testing.T) {
	t.Parallel()
	decls := []string{
		`<uses-permission android:name="android.permission.FOREGROUND_SERVICE" />`,
		`<uses-permission android:name="android.permission.FOREGROUND_SERVICE_MEDIA_PROJECTION" />`,
		`<uses-permission android:name="android.permission.FOREGROUND_SERVICE_MICROPHONE" />`,
	}
	components := []string{
		`<service android:name="dev.gofastr.rtc.GofastrRTCScreen$CaptureService" android:exported="false" android:foregroundServiceType="mediaProjection|microphone" />`,
		`<activity android:name="dev.gofastr.rtc.GofastrRTCScreen$ConsentActivity" android:exported="false"`,
	}
	rtcExt := []compiledExtension{{manifest: extension.Manifest{Name: "gofastr.rtc/v1", Android: &extension.Android{
		Permissions: []string{"android.permission.RECORD_AUDIO"}}}}}
	for _, c := range []struct {
		flag, rtc bool
	}{{false, true}, {true, false}, {true, true}} {
		a := nativeApp(t).forAndroid(34)
		a.AndroidScreenShare = c.flag
		if c.rtc {
			a.Extensions = rtcExt
		}
		if err := validateDeviceFeatures(a, "android-emu"); err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
		wellFormed(t, "Android screen share manifest", manifest)
		for _, decl := range decls {
			if bytes.Contains(manifest, []byte(decl)) != c.flag {
				t.Errorf("%+v: unexpected %s", c, decl)
			}
		}
		for _, decl := range components {
			if bytes.Contains(manifest, []byte(decl)) != (c.flag && c.rtc) {
				t.Errorf("%+v: unexpected %s", c, decl)
			}
		}
		if bytes.Contains(manifest, []byte("mediaProjection")) != (c.flag && c.rtc) || bytes.Contains(manifest, []byte("MEDIA_PROJECTION")) != c.flag {
			t.Errorf("%+v: an app that does not share its screen must not declare media projection", c)
		}
	}
	on := nativeApp(t).forAndroid(34)
	on.AndroidScreenShare = true
	if validateDeviceFeatures(on, "ios-sim") == nil {
		t.Fatal("iOS accepted --android-screen-share")
	}
	on.Renderer = "webview"
	if validateDeviceFeatures(on, "android-emu") == nil {
		t.Fatal("WebView accepted --android-screen-share")
	}
	assertAndroidFeatureCLIGating(t, "../../examples/gallery/gallerynative", "--android-screen-share")
}
