package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/audio"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidAudioWiringAndManifest(t *testing.T) {
	t.Parallel()
	source, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(source)
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	for _, declaration := range []string{
		`List<String> audioOps = AudioObserver.operations(this, microphoneEnabled());`,
		`caps.put("audio/v1", audioOps.isEmpty() ? "unavailable" : "available");`,
		`if (!audioOps.isEmpty()) operations.put("audio/v1", audioOps);`,
	} {
		if !strings.Contains(hello, declaration) {
			t.Errorf("missing audio capability declaration %s", declaration)
		}
	}
	if strings.Count(hello, "AudioObserver.") != 1 {
		t.Fatal("audio capability discovery must only call AudioObserver.operations")
	}
	for _, wiring := range []string{
		`eventControl = Executors.newSingleThreadExecutor();`,
		`new AppEventRelay(connection, this::command, main::post, eventControl, eventWaits,`,
		`audioWaits = Executors.newFixedThreadPool(2);`,
		`canObserveAudioRoute = eventSource && reply.optBoolean("audioEvents") && hasOperation(audio, AudioObserver.OBSERVE_ROUTE);`,
		`canObserveAudioInterruptions = eventSource && reply.optBoolean("audioEvents") && hasOperation(audio, AudioObserver.OBSERVE_INTERRUPTIONS);`,
		`canObserveAudioRoute ? changed -> AudioObserver.observeRoute(this, main, changed) : null`,
		`canObserveAudioInterruptions ? changed -> AudioObserver.observeInterruptions(this, main, changed) : null`,
		`events.audioVisibility(foreground);`,
	} {
		if !strings.Contains(activity, wiring) {
			t.Errorf("missing audio wiring %s", wiring)
		}
	}
	pause := androidJavaSection(t, activity, "protected void onPause()", "protected void onSaveInstanceState")
	resume := androidJavaSection(t, activity, "protected void onResume()", "public void onConfigurationChanged")
	if !strings.Contains(pause, "events.audioVisibility(false);") || !strings.Contains(resume, "events.audioVisibility(true);") {
		t.Fatal("audio observation must pause in onPause and resume in onResume")
	}
	destroy := androidJavaSection(t, activity, "protected void onDestroy()", "JSONObject command(JSONObject request)")
	if !strings.Contains(destroy, "audioWaits.shutdown();") {
		t.Fatal("activity destroy must shut down audioWaits")
	}
	if !strings.Contains(destroy, "eventControl.shutdown();") {
		t.Fatal("activity destroy must shut down eventControl")
	}
	applyMutation := androidJavaSection(t, activity, "private void applyMutation(", "private void settleService(")
	for _, fence := range []string{
		`if (service != null && service.has("audioRoute")) {`,
		`id.equals(frame.lastAudioRoute)`,
		`actionGeneration != foregroundGeneration`,
		`!foreground || destroyed || isFinishing()`,
		`settleService(frame, id, AudioObserver.cancelled());`,
	} {
		if !strings.Contains(applyMutation, fence) {
			t.Errorf("missing audioRoute foreground fence in applyMutation: %s", fence)
		}
	}
	servicesSource, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	audioRouteDispatch := androidJavaSection(t, string(servicesSource), `else if(request.has("audioRoute")) {`, `else if(request.has("mediaControls"))`)
	if !strings.Contains(audioRouteDispatch, `AudioObserver.selectRoute(host, request.optJSONObject("audioRoute"),`) ||
		!strings.Contains(audioRouteDispatch, `admittedAction && foreground && !disposed && !host.isFinishing()`) {
		t.Fatalf("Services.java audioRoute dispatch missing foreground/admitted/teardown gate: %s", audioRouteDispatch)
	}

	// Default native manifest without microphone opt-in needs zero new permissions.
	a := nativeApp(t).forAndroid(34)
	a.MicrophoneUsage = ""
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "native Android manifest", manifest)
	for _, forbidden := range []string{"RECORD_AUDIO", "BLUETOOTH_CONNECT", "MODIFY_AUDIO_SETTINGS"} {
		if bytes.Contains(manifest, []byte(forbidden)) {
			t.Errorf("audio observation manifest must not declare %s", forbidden)
		}
	}
}

func TestAndroidAudioHelloDowngradeWithOlderBindings(t *testing.T) {
	t.Parallel()
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "AudioHelloDowngradeChecks", `
import java.util.*;

class AudioHelloDowngradeChecks {
`+androidConnectCapabilities+`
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

    final int level;
    AudioHelloDowngradeChecks(int level) { this.level = level; }

    JSONObject command(JSONObject request) throws Exception {
        JSONObject hello = request.getJSONObject("hello");
        if (level == 0 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        if (level < 2 && caps.has("lifecycle/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
        }
        JSONObject ops = hello.optJSONObject("operations");
        if (level == 2 && ops != null) {
            Object audioOps = ops.get("audio/v1");
            if (audioOps instanceof List && ((List<?>) audioOps).contains("select-route")) {
                return JSON.object("error", JSON.object("message", "nativeui: invalid operation \"select-route\" for capability \"audio/v1\""));
            }
        }
        return hello;
    }

    void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    void verify(List<String> inputOps, String wantAudioCap, List<String> wantAudioOps) throws Exception {
        JSONObject accepted = connect(
                Map.of("lifecycle/v1", "available", "audio/v1", "available"),
                Map.of("audio/v1", inputOps, "deviceinfo/v1", List.of("info", "battery", "observe-battery")));
        JSONObject caps = accepted.getJSONObject("capabilities");
        JSONObject ops = accepted.optJSONObject("operations");
        Object gotOps = ops == null ? null : ops.get("audio/v1");
        check(wantAudioCap.equals(caps.get("audio/v1")), "level " + level + " in=" + inputOps + " audio cap=" + caps.get("audio/v1"));
        check(Objects.equals(gotOps, wantAudioOps), "level " + level + " in=" + inputOps + " audio ops=" + gotOps);
    }

    public static void main(String[] args) throws Exception {
        List<String> withoutMic = List.of("observe-route", "observe-interruptions", "select-route");
        List<String> withMic = List.of("record", "observe-route", "observe-interruptions", "select-route");
        List<String> selectOnly = List.of("select-route");
        // Level 3: current runtime accepts select-route alongside observe and record.
        new AudioHelloDowngradeChecks(3).verify(withoutMic, "available", withoutMic);
        new AudioHelloDowngradeChecks(3).verify(withMic, "available", withMic);
        new AudioHelloDowngradeChecks(3).verify(selectOnly, "available", selectOnly);
        // Level 2: older runtime rejects only select-route; observe-route, observe-interruptions, and record survive.
        new AudioHelloDowngradeChecks(2).verify(withoutMic, "available", List.of("observe-route", "observe-interruptions"));
        new AudioHelloDowngradeChecks(2).verify(withMic, "available", List.of("record", "observe-route", "observe-interruptions"));
        new AudioHelloDowngradeChecks(2).verify(selectOnly, "unavailable", null);
        // Level 1: older runtime rejects lifecycle/v1 -> drops audio ops; keeps audio/v1=available iff record enabled.
        new AudioHelloDowngradeChecks(1).verify(withoutMic, "unavailable", null);
        new AudioHelloDowngradeChecks(1).verify(withMic, "available", null);
        // Level 0: legacy runtime rejects operations field -> keeps audio/v1=available iff record enabled.
        new AudioHelloDowngradeChecks(0).verify(withoutMic, "unavailable", null);
        new AudioHelloDowngradeChecks(0).verify(withMic, "available", null);
    }
    `+connect+"\n}")
}

func TestAndroidAudioObserverWithFakeAudioManager(t *testing.T) {
	t.Parallel()
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	const relayStart = "new AppEventRelay(connection, this::command, main::post, "
	control := strings.TrimPrefix(androidJavaSection(t, string(activity), relayStart, ", eventWaits,"), relayStart)
	runAndroidAppEventChecks(t, "AudioEventChecks", []string{"AudioObserver.java"}, map[string]string{
		"JSONArray.java": `package org.json;
import java.util.ArrayList;
import java.util.List;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public String optString(int index) { return (String) items.get(index); }
    public boolean equals(Object other) { return other instanceof JSONArray && items.equals(((JSONArray) other).items); }
    public String toString() { return items.toString(); }
}`,
		"Build.java": `package android.os;
public class Build {
    public static class VERSION { public static int SDK_INT = 34; }
}`,
		"Looper.java": `package android.os;
public class Looper {
    public static final Looper MAIN = new Looper();
    public static Looper current = MAIN;
    public static Looper getMainLooper() { return MAIN; }
    public static Looper myLooper() { return current; }
}`,
		"Context.java": `package android.content;
import android.media.AudioManager;
import android.media.MediaRouter2;
public class Context {
    public static final String AUDIO_SERVICE = "audio";
    public AudioManager audioManager;
    public MediaRouter2 mediaRouter;
    public RuntimeException mediaRouterError;
    public Context(AudioManager audioManager) {
        this(audioManager, audioManager != null ? new MediaRouter2() : null);
    }
    public Context(AudioManager audioManager, MediaRouter2 mediaRouter) {
        this.audioManager = audioManager;
        this.mediaRouter = mediaRouter;
    }
    public Object getSystemService(String name) { return AUDIO_SERVICE.equals(name) ? audioManager : null; }
}`,
		"Activity.java": `package android.app;
import android.content.Context;
import android.media.AudioManager;
import android.media.MediaRouter2;
public class Activity extends Context {
    public boolean finishing;
    public boolean destroyed;
    public Activity(AudioManager audioManager, MediaRouter2 mediaRouter) {
        super(audioManager, mediaRouter);
    }
    public boolean isFinishing() { return finishing; }
    public boolean isDestroyed() { return destroyed; }
}`,
		"MediaRouter2.java": `package android.media;
import android.content.Context;
import android.os.Build;
public class MediaRouter2 {
    public static int instanceCalls;
    public int showCalls;
    public boolean showResult = true;
    public RuntimeException showError;
    public static MediaRouter2 getInstance(Context context) {
        if (Build.VERSION.SDK_INT < 34) throw new AssertionError("MediaRouter2.getInstance called below API 34");
        instanceCalls++;
        if (context == null) return null;
        if (context.mediaRouterError != null) throw context.mediaRouterError;
        return context.mediaRouter;
    }
    public boolean showSystemOutputSwitcher() {
        if (Build.VERSION.SDK_INT < 34) throw new AssertionError("showSystemOutputSwitcher called below API 34");
        showCalls++;
        if (showError != null) throw showError;
        return showResult;
    }
}`,
		"Services.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
public final class Services {
    public static JSONObject outcome(String status, String message) {
        return JSON.object("status", status, "message", message);
    }
}`,
		"AudioAttributes.java": `package android.media;
public class AudioAttributes {
    public static final int USAGE_MEDIA = 1;
    public static final int CONTENT_TYPE_MUSIC = 2;
    public final int usage, contentType;
    private AudioAttributes(int usage, int contentType) { this.usage = usage; this.contentType = contentType; }
    public static class Builder {
        private int usage, contentType;
        public Builder setUsage(int value) { usage = value; return this; }
        public Builder setContentType(int value) { contentType = value; return this; }
        public AudioAttributes build() { return new AudioAttributes(usage, contentType); }
    }
}`,
		"AudioDeviceInfo.java": `package android.media;
public class AudioDeviceInfo {
    public static final int TYPE_BUILTIN_EARPIECE = 1;
    public static final int TYPE_BUILTIN_SPEAKER = 2;
    public static final int TYPE_WIRED_HEADSET = 3;
    public static final int TYPE_WIRED_HEADPHONES = 4;
    public static final int TYPE_BLUETOOTH_SCO = 7;
    public static final int TYPE_BLUETOOTH_A2DP = 8;
    public static final int TYPE_HDMI = 9;
    public static final int TYPE_HDMI_ARC = 10;
    public static final int TYPE_USB_DEVICE = 11;
    public static final int TYPE_USB_ACCESSORY = 12;
    public static final int TYPE_USB_HEADSET = 22;
    public static final int TYPE_HEARING_AID = 23;
    public static final int TYPE_BUILTIN_SPEAKER_SAFE = 24;
    public static final int TYPE_BLE_HEADSET = 26;
    public static final int TYPE_BLE_SPEAKER = 27;
    public static final int TYPE_HDMI_EARC = 29;
    public static final int TYPE_BLE_BROADCAST = 30;
    private final int type;
    private final boolean sink;
    public AudioDeviceInfo(int type, boolean sink) { this.type = type; this.sink = sink; }
    public int getType() { return type; }
    public boolean isSink() { return sink; }
}`,
		"AudioDeviceCallback.java": `package android.media;
public abstract class AudioDeviceCallback {
    public void onAudioDevicesAdded(AudioDeviceInfo[] addedDevices) {}
    public void onAudioDevicesRemoved(AudioDeviceInfo[] removedDevices) {}
}`,
		"AudioFocusRequest.java": `package android.media;
import android.os.Handler;
public class AudioFocusRequest {
    public final int focusGain;
    public final AudioAttributes attributes;
    public final boolean acceptsDelayed;
    public final boolean willPauseWhenDucked;
    public final AudioManager.OnAudioFocusChangeListener listener;
    public final Handler handler;
    private AudioFocusRequest(int focusGain, AudioAttributes attributes, boolean acceptsDelayed,
                              boolean willPauseWhenDucked, AudioManager.OnAudioFocusChangeListener listener, Handler handler) {
        this.focusGain = focusGain;
        this.attributes = attributes;
        this.acceptsDelayed = acceptsDelayed;
        this.willPauseWhenDucked = willPauseWhenDucked;
        this.listener = listener;
        this.handler = handler;
    }
    public static class Builder {
        private final int focusGain;
        private AudioAttributes attributes;
        private boolean acceptsDelayed, willPauseWhenDucked;
        private AudioManager.OnAudioFocusChangeListener listener;
        private Handler handler;
        public Builder(int focusGain) { this.focusGain = focusGain; }
        public Builder setAudioAttributes(AudioAttributes value) { attributes = value; return this; }
        public Builder setAcceptsDelayedFocusGain(boolean value) { acceptsDelayed = value; return this; }
        public Builder setWillPauseWhenDucked(boolean value) { willPauseWhenDucked = value; return this; }
        public Builder setOnAudioFocusChangeListener(AudioManager.OnAudioFocusChangeListener l, Handler h) {
            listener = l;
            handler = h;
            return this;
        }
        public AudioFocusRequest build() {
            return new AudioFocusRequest(focusGain, attributes, acceptsDelayed, willPauseWhenDucked, listener, handler);
        }
    }
}`,
		"AudioManager.java": `package android.media;
import android.os.Build;
import android.os.Handler;
import java.util.List;
public class AudioManager {
    public static final int GET_DEVICES_OUTPUTS = 2;
    public static final int STREAM_MUSIC = 3;
    public static final int AUDIOFOCUS_GAIN = 1;
    public static final int AUDIOFOCUS_GAIN_TRANSIENT = 2;
    public static final int AUDIOFOCUS_GAIN_TRANSIENT_MAY_DUCK = 3;
    public static final int AUDIOFOCUS_GAIN_TRANSIENT_EXCLUSIVE = 4;
    public static final int AUDIOFOCUS_LOSS = -1;
    public static final int AUDIOFOCUS_LOSS_TRANSIENT = -2;
    public static final int AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK = -3;
    public static final int AUDIOFOCUS_REQUEST_FAILED = 0;
    public static final int AUDIOFOCUS_REQUEST_GRANTED = 1;

    public interface OnAudioFocusChangeListener {
        void onAudioFocusChange(int focusChange);
    }

    public AudioDeviceInfo[] devices = new AudioDeviceInfo[]{
            new AudioDeviceInfo(AudioDeviceInfo.TYPE_BUILTIN_SPEAKER, true)
    };
    public List<AudioDeviceInfo> selected = List.of(devices[0]);
    public int routeQueries;

    public int focusOutcome = AUDIOFOCUS_REQUEST_GRANTED;
    public AudioFocusRequest activeFocusRequest;
    public OnAudioFocusChangeListener legacyFocusListener;
    public int focusRequests, focusAbandons, legacyFocusRequests, legacyFocusAbandons;

    public AudioDeviceInfo[] getDevices(int flags) {
        if (flags != GET_DEVICES_OUTPUTS) throw new AssertionError("expected GET_DEVICES_OUTPUTS");
        return devices;
    }

    public List<AudioDeviceInfo> getAudioDevicesForAttributes(AudioAttributes attributes) {
        if (Build.VERSION.SDK_INT < 33 || attributes.usage != AudioAttributes.USAGE_MEDIA ||
                attributes.contentType != AudioAttributes.CONTENT_TYPE_MUSIC) {
            throw new AssertionError("invalid media route query");
        }
        routeQueries++;
        return selected;
    }

    public void registerAudioDeviceCallback(AudioDeviceCallback callback, Handler handler) {
        throw new AssertionError("connected-device callbacks cannot observe selected media routes");
    }

    public void unregisterAudioDeviceCallback(AudioDeviceCallback callback) {
        throw new AssertionError("no connected-device callback to unregister");
    }

    public int requestAudioFocus(AudioFocusRequest request) {
        if (activeFocusRequest != null) throw new AssertionError("duplicate AudioFocusRequest");
        if (request == null || request.listener == null || request.handler == null || request.acceptsDelayed) {
            throw new AssertionError("invalid AudioFocusRequest");
        }
        if (!request.willPauseWhenDucked) throw new AssertionError("Android would duck without a callback");
        focusRequests++;
        if (focusOutcome == AUDIOFOCUS_REQUEST_GRANTED) activeFocusRequest = request;
        return focusOutcome;
    }

    public int abandonAudioFocusRequest(AudioFocusRequest request) {
        if (activeFocusRequest != request) throw new AssertionError("abandoned wrong AudioFocusRequest");
        activeFocusRequest = null;
        focusAbandons++;
        // Verify late focus change after abandon is ignored.
        request.listener.onAudioFocusChange(AUDIOFOCUS_LOSS);
        return AUDIOFOCUS_REQUEST_GRANTED;
    }

    public int requestAudioFocus(OnAudioFocusChangeListener listener, int streamType, int durationHint) {
        if (legacyFocusListener != null) throw new AssertionError("duplicate legacy audio focus");
        if (streamType != STREAM_MUSIC || durationHint != AUDIOFOCUS_GAIN) throw new AssertionError("invalid legacy focus args");
        legacyFocusRequests++;
        if (focusOutcome == AUDIOFOCUS_REQUEST_GRANTED) legacyFocusListener = listener;
        return focusOutcome;
    }

    public int abandonAudioFocus(OnAudioFocusChangeListener listener) {
        if (legacyFocusListener != listener) throw new AssertionError("abandoned wrong legacy audio focus");
        legacyFocusListener = null;
        legacyFocusAbandons++;
        return AUDIOFOCUS_REQUEST_GRANTED;
    }
}`,
		"AudioEventChecks.java": strings.Replace(androidAudioEventChecks, "CONTROL_EXECUTOR", control, 1),
	})
}

const androidAudioEventChecks = `
package dev.gofastr.nativeui;
import android.content.Context;
import android.media.AudioDeviceInfo;
import android.media.AudioFocusRequest;
import android.media.AudioManager;
import android.os.Build;
import android.os.Handler;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.List;
import org.json.JSONArray;
import org.json.JSONObject;

public class AudioEventChecks {
    final Handler main = new Handler();
    final ArrayDeque<Runnable> snapshots = new ArrayDeque<>(), eventControl = new ArrayDeque<>();
    final ArrayDeque<Runnable> control = CONTROL_EXECUTOR, waits = new ArrayDeque<>(), audioWaits = new ArrayDeque<>();
    final AudioManager audio = new AudioManager();
    final Context context = new Context(audio);
    final List<String> phases = new ArrayList<>();
    final List<String> audioPhases = new ArrayList<>();
    final List<JSONObject> routeChanges = new ArrayList<>();
    final List<JSONObject> interruptionChanges = new ArrayList<>();
    final AppEventRelay relay = new AppEventRelay("connection", this::call, main::post, control::add, waits::add,
            null, null, null, null, null, audioWaits::add,
            changed -> AudioObserver.observeRoute(context, main, changed),
            changed -> AudioObserver.observeInterruptions(context, main, changed), null);

    long routeGen = 1, interruptionGen = 1;
    boolean wantRoute, wantInterruptions, hostLost, audioResumed;

    JSONObject call(JSONObject request) {
        check("connection".equals(request.optString("connection")), "owner connection");
        switch (request.optString("kind")) {
            case "lifecycle":
                phases.add(request.optString("lifecycle"));
                if ("background".equals(request.optString("lifecycle"))) audioResumed = false;
                return JSON.object();
            case "audio-visibility":
                String phase = request.optString("lifecycle");
                audioPhases.add(phase);
                audioResumed = "foreground".equals(phase);
                routeGen++;
                interruptionGen++;
                return JSON.object();
            case "audio-route-interest":
                check(audioResumed, "route interest requires audio resume");
                return hostLost ? JSON.object("error", JSON.object("code", "expired"))
                        : JSON.object("audioRouteWatch", JSON.object("generation", routeGen, "active", wantRoute));
            case "audio-route-change":
                check(!hostLost && audioResumed && wantRoute && request.optLong("eventGeneration") == routeGen, "active route generation");
                routeChanges.add(request.optJSONObject("audioRouteChange"));
                return JSON.object();
            case "audio-interruption-interest":
                check(audioResumed, "interruption interest requires audio resume");
                return hostLost ? JSON.object("error", JSON.object("code", "expired"))
                        : JSON.object("audioInterruptionWatch", JSON.object("generation", interruptionGen, "active", wantInterruptions));
            case "audio-interruption-change":
                check(!hostLost && audioResumed && wantInterruptions && request.optLong("eventGeneration") == interruptionGen, "active interruption generation");
                interruptionChanges.add(request.optJSONObject("audioInterruptionChange"));
                return JSON.object();
            default:
                throw new AssertionError(request);
        }
    }

    static void check(boolean condition, String description) {
        if (!condition) throw new AssertionError(description);
    }

    static JSONObject route(boolean bt, boolean external, String... outputs) {
        JSONArray array = new JSONArray();
        for (String out : outputs) array.put(out);
        return JSON.object("outputs", array, "bluetoothActive", bt, "hasExternalOutput", external);
    }

    static JSONObject interruption(String kind, String reason, boolean shouldResume) {
        return JSON.object("kind", kind, "reason", reason, "shouldResume", shouldResume);
    }

    static AudioDeviceInfo sink(int type) { return new AudioDeviceInfo(type, true); }
    static AudioDeviceInfo source(int type) { return new AudioDeviceInfo(type, false); }

    void deliver() { while (!control.isEmpty()) control.remove().run(); }

    void pollAll() {
        main.drain();
        while (!control.isEmpty()) {
            deliver();
            main.drain();
        }
        int count = audioWaits.size();
        for (int i = 0; i < count; i++) audioWaits.remove().run();
        main.drain();
        deliver();
    }

    void demandRoute(boolean active) {
        wantRoute = active;
        routeGen++;
        pollAll();
    }

    void demandInterruptions(boolean active) {
        wantInterruptions = active;
        interruptionGen++;
        pollAll();
    }

    void checkDiscovery() {
        Context missing = new Context(null, null);
        check(AudioObserver.operations(missing, false).isEmpty(), "no ops when AudioManager, MediaRouter2, and mic absent");
        check(AudioObserver.operations(missing, true).equals(List.of("record")), "record only when AudioManager and MediaRouter2 absent");
        check(AudioObserver.operations(context, false).equals(List.of("observe-route", "observe-interruptions", "select-route")),
                "API 34 observe and select-route ops without microphone");
        check(AudioObserver.operations(context, true).equals(List.of("record", "observe-route", "observe-interruptions", "select-route")),
                "API 34 record, observe, and select-route ops with microphone");
        check(audio.routeQueries == 0 && audio.focusRequests == 0 && audio.legacyFocusRequests == 0
                        && context.mediaRouter.showCalls == 0,
                "discovery never queries routes, requests focus, or opens switcher");
        Context noRouter = new Context(audio, null);
        check(AudioObserver.operations(noRouter, false).equals(List.of("observe-route", "observe-interruptions")),
                "API 34 without MediaRouter2 omits select-route");
        Context throwingRouter = new Context(audio, null);
        throwingRouter.mediaRouterError = new IllegalStateException("unavailable");
        check(AudioObserver.operations(throwingRouter, true).equals(List.of("record", "observe-route", "observe-interruptions")),
                "API 34 MediaRouter2 exception degrades cleanly without select-route");
        int previousSdk = Build.VERSION.SDK_INT;
        try {
            Build.VERSION.SDK_INT = 32;
            check(AudioObserver.operations(context, true).equals(List.of("record", "observe-interruptions")),
                    "API 32 has recording and focus, but no selected route query or switcher");
            check(AudioObserver.observeRoute(context, main, routeChanges::add) == null,
                    "API 32 does not start a route observer");
            Build.VERSION.SDK_INT = 33;
            check(AudioObserver.operations(context, false).equals(List.of("observe-route", "observe-interruptions")),
                    "API 33 introduces selected route support without API 34 switcher");
            check(AudioObserver.operations(context, true).equals(List.of("record", "observe-route", "observe-interruptions")),
                    "API 33 with microphone omits select-route");
        } finally {
            Build.VERSION.SDK_INT = previousSdk;
        }
    }

    void sampleRoute() {
        check(main.delayed.size() == 1, "one scheduled route query");
        main.delayed.remove().run();
        deliver();
    }

    void checkRoutesAndInterruptions() {
        AudioDeviceInfo speaker = sink(AudioDeviceInfo.TYPE_BUILTIN_SPEAKER);
        AudioDeviceInfo bluetooth = sink(AudioDeviceInfo.TYPE_BLUETOOTH_A2DP);
        audio.devices = new AudioDeviceInfo[]{speaker, bluetooth};
        audio.selected = List.of(bluetooth);

        // onStart can make the activity visible while it is still paused.
        relay.visibility(true);
        demandRoute(true);
        demandInterruptions(true);
        check(audioWaits.isEmpty() && audio.routeQueries == 0 && audio.focusRequests == 0,
                "no observation before audio resume");

        relay.audioVisibility(true);
        check(audioWaits.isEmpty() && audio.focusRequests == 0, "resume waits for Go admission");
        pollAll();
        check(routeChanges.equals(List.of(route(true, true, "bluetooth-a2dp"))), "initial Bluetooth route");
        check(audio.routeQueries == 1 && main.delayed.size() == 1, "initial route and scheduled query");
        check(audio.focusRequests == 1 && audio.activeFocusRequest != null, "focus requested on resume");
        check(interruptionChanges.isEmpty(), "initial granted focus emits no interruption");

        // The selected output changes while both devices stay connected.
        audio.selected = List.of(speaker);
        sampleRoute();
        check(routeChanges.equals(List.of(route(true, true, "bluetooth-a2dp"), route(false, false, "speaker"))),
                "switch to speaker clears Bluetooth and external flags");

        AudioDeviceInfo usb = sink(AudioDeviceInfo.TYPE_USB_HEADSET);
        AudioDeviceInfo ble = sink(AudioDeviceInfo.TYPE_BLE_HEADSET);
        AudioDeviceInfo hdmi = sink(AudioDeviceInfo.TYPE_HDMI_EARC);
        audio.selected = List.of(hdmi, usb, ble, ble, source(AudioDeviceInfo.TYPE_WIRED_HEADSET));
        sampleRoute();
        audio.selected = List.of(ble, usb, hdmi);
        sampleRoute();
        check(routeChanges.size() == 3 && routeChanges.get(2).equals(route(true, true, "bluetooth-le", "usb", "hdmi")),
                "selected sinks use canonical order with duplicates suppressed");

        // Interruption focus transitions on API 34.
        AudioFocusRequest req = audio.activeFocusRequest;
        req.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_LOSS_TRANSIENT);
        req.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_GAIN);
        req.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK);
        req.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_GAIN);
        req.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_LOSS);
        req.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_GAIN);
        // Duck escalated to transient loss then regained.
        req.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK);
        req.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_LOSS_TRANSIENT);
        req.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_GAIN);
        deliver();
        check(interruptionChanges.equals(List.of(
                interruption("began", "transient", false),
                interruption("ended", "regained", true),
                interruption("duck", "duck", false),
                interruption("unduck", "regained", false),
                interruption("began", "loss", false),
                interruption("ended", "regained", false),
                interruption("duck", "duck", false),
                interruption("began", "transient", false),
                interruption("ended", "regained", true)
        )), "all focus transitions mapped cleanly: " + interruptionChanges);

        // Queue an interest reply and a focus change before onPause.
        audioWaits.remove().run();
        snapshots.add(() -> { throw new AssertionError("screen command should stay queued during pause"); });
        req.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_LOSS);
        relay.audioVisibility(false);
        check(main.delayed.isEmpty(), "onPause cancels the next route query");
        check(audio.activeFocusRequest == null && audio.focusAbandons == 1, "onPause abandons focus");
        while (!eventControl.isEmpty()) eventControl.remove().run();
        check(!audioResumed && snapshots.size() == 1, "audio pause reaches Go while the screen command is queued");
        snapshots.remove();
        pollAll();
        check(audioWaits.isEmpty() && !audioResumed, "onPause reports audio background and stops polling");
        check(phases.equals(List.of("foreground")), "onPause leaves app lifecycle foreground");
        check(routeChanges.size() == 3 && interruptionChanges.size() == 9, "onPause fences queued and late callbacks");

        // Resume without onStop and take a snapshot even when the route is unchanged.
        relay.audioVisibility(true);
        pollAll();
        check(main.delayed.size() == 1 && audio.focusRequests == 2, "onResume restarts observers");
        check(routeChanges.size() == 4 && routeChanges.get(3).equals(routeChanges.get(2)),
                "onResume delivers a fresh snapshot of the same route");

        AudioFocusRequest req2 = audio.activeFocusRequest;
        demandRoute(false);
        demandInterruptions(false);
        req2.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_LOSS);
        deliver();
        check(main.delayed.isEmpty(), "unsubscribe cancels the next route query");
        check(audio.activeFocusRequest == null && audio.focusAbandons == 2, "unsubscribe abandons focus");
        check(routeChanges.size() == 4 && interruptionChanges.size() == 9, "unsubscribe fences late callbacks");

        // onStop is also a cleanup path.
        demandRoute(true);
        demandInterruptions(true);
        check(main.delayed.size() == 1 && audio.focusRequests == 3, "resubscribe restarts observers");
        relay.visibility(false);
        check(main.delayed.isEmpty(), "onStop cancels the next route query");
        check(audio.activeFocusRequest == null && audio.focusAbandons == 3, "onStop abandons focus");
        pollAll();
        check(audioWaits.isEmpty(), "onStop stops pending polls");

        relay.visibility(true);
        pollAll();
        check(main.delayed.size() == 1 && audio.focusRequests == 4, "return to foreground restarts observers");
        hostLost = true;
        pollAll();
        check(main.delayed.isEmpty(), "host loss cancels the next route query");
        check(audio.activeFocusRequest == null && audio.focusAbandons == 4, "host loss abandons focus");
        check(audioWaits.isEmpty(), "host loss stops polling");

        hostLost = false;
        relay.visibility(false);
        relay.visibility(true);
        pollAll();
        check(main.delayed.size() == 1 && audio.focusRequests == 5, "reconnected foreground restarts observers");
        relay.close();
        main.drain();
        deliver();
        check(main.delayed.isEmpty(), "onDestroy cancels the next route query");
        check(audio.activeFocusRequest == null && audio.focusAbandons == 5, "onDestroy abandons focus");
        check(phases.equals(List.of("foreground", "background", "foreground", "background", "foreground")),
                "app lifecycle phases tracked");
        check(audioPhases.equals(List.of("foreground", "background", "foreground", "foreground", "foreground")),
                "audio visibility tracks pause and resume separately");
    }

    void checkFocusFailureAndLegacyApi24() {
        // Focus request denied reports immediate began/loss and does not hold/abandon focus.
        AudioManager deniedManager = new AudioManager();
        deniedManager.focusOutcome = AudioManager.AUDIOFOCUS_REQUEST_FAILED;
        List<JSONObject> deniedEvents = new ArrayList<>();
        Runnable cancelDenied = AudioObserver.observeInterruptions(new Context(deniedManager), main, deniedEvents::add);
        check(deniedManager.focusRequests == 1 && deniedManager.activeFocusRequest == null && deniedManager.focusAbandons == 0,
                "failed focus request holds no focus");
        check(deniedEvents.equals(List.of(interruption("began", "loss", false))), "failed focus emits began/loss");
        cancelDenied.run();
        check(deniedManager.focusAbandons == 0, "cancel after failed focus does not abandon");

        // API 24 legacy focus request/abandon path.
        int previousSdk = Build.VERSION.SDK_INT;
        try {
            Build.VERSION.SDK_INT = 24;
            AudioManager legacy = new AudioManager();
            List<JSONObject> legacyEvents = new ArrayList<>();
            Runnable cancelLegacy = AudioObserver.observeInterruptions(new Context(legacy), main, legacyEvents::add);
            check(legacy.legacyFocusRequests == 1 && legacy.legacyFocusListener != null && legacy.focusRequests == 0,
                    "API 24 uses legacy requestAudioFocus");
            legacy.legacyFocusListener.onAudioFocusChange(AudioManager.AUDIOFOCUS_LOSS_TRANSIENT);
            check(legacyEvents.isEmpty(), "API 24 posts focus callback onto main handler");
            main.drain();
            check(legacyEvents.equals(List.of(interruption("began", "transient", false))), "API 24 delivers focus change on main");
            AudioManager.OnAudioFocusChangeListener listener = legacy.legacyFocusListener;
            cancelLegacy.run();
            check(legacy.legacyFocusListener == null && legacy.legacyFocusAbandons == 1, "API 24 abandons legacy focus");
            listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_GAIN);
            main.drain();
            check(legacyEvents.size() == 1, "API 24 ignores late focus change after cancel");
        } finally {
            Build.VERSION.SDK_INT = previousSdk;
        }
    }

    public static void main(String[] args) {
        AudioEventChecks checks = new AudioEventChecks();
        checks.checkDiscovery();
        checks.checkRoutesAndInterruptions();
        checks.checkFocusFailureAndLegacyApi24();
    }
}
`

func TestAndroidAudioRouteSelectionWithFakeMediaRouter(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	servicesSource, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	dispatch := androidJavaSection(t, string(servicesSource), `            else if(request.has("audioRoute")) {`, `            else if(request.has("mediaControls"))`)
	audioObserverSource, err := renderandroid.Sources.ReadFile("AudioObserver.java")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := map[string]string{
		"AudioObserver.java": string(audioObserverSource),
		"JSONArray.java": `package org.json;
import java.util.ArrayList;
import java.util.List;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public String optString(int index) { return (String) items.get(index); }
    public String toString() {
        StringBuilder out = new StringBuilder("[");
        for (int i = 0; i < items.size(); i++) {
            if (i > 0) out.append(',');
            Object v = items.get(i);
            if (v instanceof String) out.append('"').append(v).append('"');
            else out.append(v);
        }
        return out.append(']').toString();
    }
}`,
		"JSONObject.java": `package org.json;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.Map;
public class JSONObject {
    public static final Object NULL = new Object();
    private final Map<String,Object> fields = new LinkedHashMap<>();
    public void put(String key, Object value) { fields.put(key, value); }
    public int length() { return fields.size(); }
    public boolean has(String key) { return fields.containsKey(key); }
    public Object opt(String key) { return fields.get(key); }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    public JSONObject optJSONObject(String key) { return (JSONObject) fields.get(key); }
    public JSONObject getJSONObject(String key) { return optJSONObject(key); }
    public String optString(String key) { return (String) fields.get(key); }
    public boolean optBoolean(String key) { return Boolean.TRUE.equals(fields.get(key)); }
    public String toString() {
        StringBuilder out = new StringBuilder("{");
        boolean first = true;
        for (Map.Entry<String,Object> entry : fields.entrySet()) {
            if (!first) out.append(',');
            first = false;
            out.append('"').append(entry.getKey()).append("\":");
            Object v = entry.getValue();
            if (v == null || v == NULL) out.append("null");
            else if (v instanceof String) out.append('"').append(v).append('"');
            else out.append(v);
        }
        return out.append('}').toString();
    }
}`,
		"JSON.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
public class JSON {
    public static JSONObject object(Object... fields) {
        JSONObject result = new JSONObject();
        for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
        return result;
    }
}`,
		"Services.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
public final class Services {
    public static JSONObject outcome(String status, String message) {
        return JSON.object("status", status, "message", message);
    }
}`,
		"Build.java": `package android.os;
public class Build {
    public static class VERSION { public static int SDK_INT = 34; }
}`,
		"Handler.java": `package android.os;
public class Handler {
    public boolean post(Runnable task) { task.run(); return true; }
    public boolean postDelayed(Runnable task, long millis) { return true; }
    public void removeCallbacks(Runnable task) {}
}`,
		"Looper.java": `package android.os;
public class Looper {
    public static final Looper MAIN = new Looper();
    public static final Looper WORKER = new Looper();
    public static Looper current = MAIN;
    public static Looper getMainLooper() { return MAIN; }
    public static Looper myLooper() { return current; }
}`,
		"Context.java": `package android.content;
import android.media.AudioManager;
import android.media.MediaRouter2;
public class Context {
    public static final String AUDIO_SERVICE = "audio";
    public AudioManager audioManager;
    public MediaRouter2 mediaRouter;
    public RuntimeException mediaRouterError;
    public Context(AudioManager audioManager, MediaRouter2 mediaRouter) {
        this.audioManager = audioManager;
        this.mediaRouter = mediaRouter;
    }
    public Object getSystemService(String name) { return AUDIO_SERVICE.equals(name) ? audioManager : null; }
}`,
		"Activity.java": `package android.app;
import android.content.Context;
import android.media.AudioManager;
import android.media.MediaRouter2;
public class Activity extends Context {
    public boolean finishing;
    public boolean destroyed;
    public Activity(AudioManager audioManager, MediaRouter2 mediaRouter) {
        super(audioManager, mediaRouter);
    }
    public boolean isFinishing() { return finishing; }
    public boolean isDestroyed() { return destroyed; }
}`,
		"AudioAttributes.java": `package android.media;
public class AudioAttributes {
    public static final int USAGE_MEDIA = 1;
    public static final int CONTENT_TYPE_MUSIC = 2;
    public static class Builder {
        public Builder setUsage(int value) { return this; }
        public Builder setContentType(int value) { return this; }
        public AudioAttributes build() { return new AudioAttributes(); }
    }
}`,
		"AudioDeviceInfo.java": `package android.media;
public class AudioDeviceInfo {
    public static final int TYPE_BUILTIN_EARPIECE = 1;
    public static final int TYPE_BUILTIN_SPEAKER = 2;
    public static final int TYPE_WIRED_HEADSET = 3;
    public static final int TYPE_WIRED_HEADPHONES = 4;
    public static final int TYPE_BLUETOOTH_SCO = 7;
    public static final int TYPE_BLUETOOTH_A2DP = 8;
    public static final int TYPE_HDMI = 9;
    public static final int TYPE_HDMI_ARC = 10;
    public static final int TYPE_USB_DEVICE = 11;
    public static final int TYPE_USB_ACCESSORY = 12;
    public static final int TYPE_USB_HEADSET = 22;
    public static final int TYPE_HEARING_AID = 23;
    public static final int TYPE_BUILTIN_SPEAKER_SAFE = 24;
    public static final int TYPE_BLE_HEADSET = 26;
    public static final int TYPE_BLE_SPEAKER = 27;
    public static final int TYPE_HDMI_EARC = 29;
    public static final int TYPE_BLE_BROADCAST = 30;
    private final int type;
    private final boolean sink;
    public AudioDeviceInfo(int type, boolean sink) { this.type = type; this.sink = sink; }
    public int getType() { return type; }
    public boolean isSink() { return sink; }
}`,
		"AudioFocusRequest.java": `package android.media;
import android.os.Handler;
public class AudioFocusRequest {
    public static class Builder {
        public Builder(int focusGain) {}
        public Builder setAudioAttributes(AudioAttributes value) { return this; }
        public Builder setAcceptsDelayedFocusGain(boolean value) { return this; }
        public Builder setWillPauseWhenDucked(boolean value) { return this; }
        public Builder setOnAudioFocusChangeListener(AudioManager.OnAudioFocusChangeListener l, Handler h) { return this; }
        public AudioFocusRequest build() { return new AudioFocusRequest(); }
    }
}`,
		"AudioManager.java": `package android.media;
import java.util.List;
public class AudioManager {
    public static final int STREAM_MUSIC = 3;
    public static final int AUDIOFOCUS_GAIN = 1;
    public static final int AUDIOFOCUS_GAIN_TRANSIENT = 2;
    public static final int AUDIOFOCUS_GAIN_TRANSIENT_MAY_DUCK = 3;
    public static final int AUDIOFOCUS_GAIN_TRANSIENT_EXCLUSIVE = 4;
    public static final int AUDIOFOCUS_LOSS = -1;
    public static final int AUDIOFOCUS_LOSS_TRANSIENT = -2;
    public static final int AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK = -3;
    public static final int AUDIOFOCUS_REQUEST_FAILED = 0;
    public static final int AUDIOFOCUS_REQUEST_GRANTED = 1;
    public interface OnAudioFocusChangeListener { void onAudioFocusChange(int focusChange); }
    public List<AudioDeviceInfo> selected = List.of();
    public int routeQueries;
    public int focusRequests;
    public List<AudioDeviceInfo> getAudioDevicesForAttributes(AudioAttributes attributes) {
        routeQueries++;
        return selected;
    }
    public int requestAudioFocus(AudioFocusRequest request) { focusRequests++; return AUDIOFOCUS_REQUEST_GRANTED; }
    public int abandonAudioFocusRequest(AudioFocusRequest request) { return AUDIOFOCUS_REQUEST_GRANTED; }
    public int requestAudioFocus(OnAudioFocusChangeListener l, int s, int d) { focusRequests++; return AUDIOFOCUS_REQUEST_GRANTED; }
    public int abandonAudioFocus(OnAudioFocusChangeListener l) { return AUDIOFOCUS_REQUEST_GRANTED; }
}`,
		"MediaRouter2.java": `package android.media;
import android.content.Context;
import android.os.Build;
public class MediaRouter2 {
    public static int instanceCalls;
    public int showCalls;
    public boolean showResult = true;
    public RuntimeException showError;
    public static MediaRouter2 getInstance(Context context) {
        if (Build.VERSION.SDK_INT < 34) throw new AssertionError("MediaRouter2.getInstance called below API 34");
        instanceCalls++;
        if (context == null) return null;
        if (context.mediaRouterError != null) throw context.mediaRouterError;
        return context.mediaRouter;
    }
    public boolean showSystemOutputSwitcher() {
        if (Build.VERSION.SDK_INT < 34) throw new AssertionError("showSystemOutputSwitcher called below API 34");
        showCalls++;
        if (showError != null) throw showError;
        return showResult;
    }
}`,
		"AudioRouteSelectChecks.java": strings.Replace(androidAudioRouteSelectChecks, "            // Production audioRoute dispatch\n", dispatch, 1),
	}
	args := []string{"--release", "11", "-d", dir}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if out, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("javac AudioRouteSelectChecks: %v\n%s", err, out)
	}
	out, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui.AudioRouteSelectChecks").CombinedOutput()
	if err != nil {
		t.Fatalf("java AudioRouteSelectChecks: %v\n%s", err, out)
	}

	// Verify emitted JSON payloads round-trip cleanly through Go's device/audio validator.
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSON outcome lines from JVM, got %d:\n%s", len(lines), out)
	}
	var withRoute audio.RouteSelectionResult
	if err := json.Unmarshal([]byte(lines[0]), &withRoute); err != nil {
		t.Fatalf("Go failed to decode JVM audioRoute payload with route %q: %v", lines[0], err)
	}
	if err := (audio.RouteSelectionRequest{}).Accept(withRoute); err != nil {
		t.Fatalf("Go rejected JVM audioRoute payload with route %+v: %v", withRoute, err)
	}
	wantRoute := audio.Route{
		Outputs:           []audio.OutputKind{audio.OutputSpeaker, audio.OutputBluetoothA2DP},
		BluetoothActive:   true,
		HasExternalOutput: true,
	}
	if withRoute.Route == nil || !withRoute.Route.Equal(wantRoute) {
		t.Fatalf("round-tripped route = %+v, want %+v", withRoute.Route, wantRoute)
	}

	var withoutRoute audio.RouteSelectionResult
	if err := json.Unmarshal([]byte(lines[1]), &withoutRoute); err != nil {
		t.Fatalf("Go failed to decode JVM audioRoute payload without route %q: %v", lines[1], err)
	}
	if err := (audio.RouteSelectionRequest{}).Accept(withoutRoute); err != nil {
		t.Fatalf("Go rejected JVM audioRoute payload without route %+v: %v", withoutRoute, err)
	}
	if withoutRoute.Route != nil || !withoutRoute.HandedOff {
		t.Fatalf("round-tripped route-less result = %+v, want HandedOff:true Route:nil", withoutRoute)
	}
}

const androidAudioRouteSelectChecks = `package dev.gofastr.nativeui;
import android.app.Activity;
import android.media.AudioDeviceInfo;
import android.media.AudioManager;
import android.media.MediaRouter2;
import android.os.Build;
import android.os.Looper;
import java.util.List;
import org.json.JSONObject;

public class AudioRouteSelectChecks {
    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    static final class ServicesHarness {
        final Activity host;
        boolean foreground;
        boolean disposed;
        JSONObject finished;

        ServicesHarness(Activity host) { this.host = host; }

        void finish(JSONObject outcome) { finished = outcome; }

        void run(JSONObject request, boolean admittedAction) {
            finished = null;
            if (false) {}
            // Production audioRoute dispatch
            else throw new AssertionError("audioRoute request was not dispatched");
        }
    }

    public static void main(String[] args) {
        AudioManager audio = new AudioManager();
        audio.selected = List.of(
                new AudioDeviceInfo(AudioDeviceInfo.TYPE_BLUETOOTH_A2DP, true),
                new AudioDeviceInfo(AudioDeviceInfo.TYPE_BUILTIN_SPEAKER, true),
                new AudioDeviceInfo(AudioDeviceInfo.TYPE_WIRED_HEADSET, false));
        MediaRouter2 router = new MediaRouter2();
        Activity host = new Activity(audio, router);
        ServicesHarness harness = new ServicesHarness(host);
        JSONObject pickerReq = JSON.object("audioRoute", JSON.object("mode", "system-picker"));
        JSONObject defaultReq = JSON.object("audioRoute", JSON.object());

        // 1. Background / unadmitted / disposed / finishing / destroyed / off-main -> cancelled with zero MediaRouter2 calls.
        int instancesBefore = MediaRouter2.instanceCalls;
        harness.foreground = false;
        harness.run(pickerReq, true);
        check("cancelled".equals(harness.finished.optString("status")) && !harness.finished.has("audioRoute"), "background must cancel");
        harness.foreground = true;
        harness.run(pickerReq, false);
        check("cancelled".equals(harness.finished.optString("status")) && !harness.finished.has("audioRoute"), "unadmitted must cancel");
        harness.disposed = true;
        harness.run(pickerReq, true);
        check("cancelled".equals(harness.finished.optString("status")) && !harness.finished.has("audioRoute"), "disposed must cancel");
        harness.disposed = false;
        host.finishing = true;
        harness.run(pickerReq, true);
        check("cancelled".equals(harness.finished.optString("status")) && !harness.finished.has("audioRoute"), "finishing must cancel");
        host.finishing = false;
        host.destroyed = true;
        harness.run(pickerReq, true);
        check("cancelled".equals(harness.finished.optString("status")) && !harness.finished.has("audioRoute"), "destroyed must cancel");
        host.destroyed = false;
        Looper.current = Looper.WORKER;
        harness.run(pickerReq, true);
        Looper.current = Looper.MAIN;
        check("cancelled".equals(harness.finished.optString("status")) && !harness.finished.has("audioRoute"), "off-main must cancel");
        check(MediaRouter2.instanceCalls == instancesBefore && router.showCalls == 0, "cancelled paths must never call MediaRouter2");

        // 2. Invalid / privacy-violating requests -> failed or unsupported with zero MediaRouter2 calls.
        JSONObject nullReq = AudioObserver.selectRoute(host, null, true);
        check("failed".equals(nullReq.optString("status")) && !nullReq.has("audioRoute"), "null request fails");
        JSONObject unknownField = AudioObserver.selectRoute(host, JSON.object("mode", "system-picker", "deviceName", "AirPods"), true);
        check("failed".equals(unknownField.optString("status")) && !unknownField.has("audioRoute"), "unknown deviceName field fails");
        JSONObject badType = AudioObserver.selectRoute(host, JSON.object("mode", 42), true);
        check("failed".equals(badType.optString("status")) && !badType.has("audioRoute"), "non-string mode fails");
        JSONObject badMode = AudioObserver.selectRoute(host, JSON.object("mode", "bluetooth"), true);
        check("unsupported".equals(badMode.optString("status")) && !badMode.has("audioRoute"), "unknown mode unsupported");
        check(MediaRouter2.instanceCalls == instancesBefore && router.showCalls == 0, "invalid requests must never call MediaRouter2");

        // 3. API < 34 -> unsupported with zero MediaRouter2 calls.
        int previousSdk = Build.VERSION.SDK_INT;
        try {
            Build.VERSION.SDK_INT = 33;
            harness.run(pickerReq, true);
            check("unsupported".equals(harness.finished.optString("status")) && !harness.finished.has("audioRoute"), "API 33 must be unsupported");
            Build.VERSION.SDK_INT = 24;
            harness.run(defaultReq, true);
            check("unsupported".equals(harness.finished.optString("status")) && !harness.finished.has("audioRoute"), "API 24 must be unsupported");
            check(MediaRouter2.instanceCalls == instancesBefore && router.showCalls == 0, "API < 34 must never call MediaRouter2");
        } finally {
            Build.VERSION.SDK_INT = previousSdk;
        }

        // 4. API 34+ showSystemOutputSwitcher() == false -> unsupported (never completed!).
        router.showResult = false;
        harness.run(pickerReq, true);
        check("unsupported".equals(harness.finished.optString("status")) && !harness.finished.has("audioRoute"),
                "showSystemOutputSwitcher()==false must settle unsupported without audioRoute payload: " + harness.finished);
        check(router.showCalls == 1, "expected 1 switcher call");

        // 5. SecurityException / RuntimeException -> failed without audioRoute payload.
        router.showResult = true;
        for (RuntimeException failure : new RuntimeException[]{new SecurityException("blocked"), new IllegalStateException("broken")}) {
            router.showError = failure;
            harness.run(pickerReq, true);
            check("failed".equals(harness.finished.optString("status")) && !harness.finished.has("audioRoute"),
                    "exception must fail cleanly: " + harness.finished);
        }
        router.showError = null;

        // 6. Foreground admitted API 34+ showSystemOutputSwitcher() == true -> completed with handedOff:true and coarse route, zero focus requests.
        harness.run(defaultReq, true);
        check("completed".equals(harness.finished.optString("status")), "admitted handoff must complete: " + harness.finished);
        JSONObject withRoutePayload = harness.finished.optJSONObject("audioRoute");
        check(withRoutePayload != null && withRoutePayload.optBoolean("handedOff") && withRoutePayload.optJSONObject("route") != null,
                "completed payload must include handedOff:true and coarse route: " + harness.finished);
        check(audio.focusRequests == 0, "select-route must never request audio focus");

        // 7. When AudioManager is absent, handoff still completes with handedOff:true and no route snapshot.
        Activity noAudioMgrHost = new Activity(null, router);
        JSONObject noRouteCompleted = AudioObserver.selectRoute(noAudioMgrHost, JSON.object("mode", "system-picker"), true);
        check("completed".equals(noRouteCompleted.optString("status")), "handoff without AudioManager must complete");
        JSONObject noRoutePayload = noRouteCompleted.optJSONObject("audioRoute");
        check(noRoutePayload != null && noRoutePayload.optBoolean("handedOff") && !noRoutePayload.has("route"),
                "payload without AudioManager must omit route: " + noRouteCompleted);

        System.out.println(withRoutePayload.toString());
        System.out.println(noRoutePayload.toString());
    }
}
`
