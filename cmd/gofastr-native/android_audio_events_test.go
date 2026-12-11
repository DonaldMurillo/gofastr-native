package main

import (
	"bytes"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidAudioWiringAndManifest(t *testing.T) {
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
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "AudioHelloDowngradeChecks", `
import java.util.*;

class AudioHelloDowngradeChecks {
    static class MotionSensors { static final String CAPABILITY = "motion/v1"; }
    static class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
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
        return hello;
    }

    void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    void verify(boolean withMic, String wantAudioCap, List<String> wantAudioOps) throws Exception {
        List<String> inputOps = withMic
                ? List.of("record", "observe-route", "observe-interruptions")
                : List.of("observe-route", "observe-interruptions");
        JSONObject accepted = connect(
                Map.of("lifecycle/v1", "available", "audio/v1", "available"),
                Map.of("audio/v1", inputOps, "deviceinfo/v1", List.of("info", "battery", "observe-battery")));
        JSONObject caps = accepted.getJSONObject("capabilities");
        JSONObject ops = accepted.optJSONObject("operations");
        Object gotOps = ops == null ? null : ops.get("audio/v1");
        check(wantAudioCap.equals(caps.get("audio/v1")), "level " + level + " mic=" + withMic + " audio cap=" + caps.get("audio/v1"));
        check(Objects.equals(gotOps, wantAudioOps), "level " + level + " mic=" + withMic + " audio ops=" + gotOps);
    }

    public static void main(String[] args) throws Exception {
        // Without microphone: older runtimes receive audio/v1=unavailable and no audio operations.
        new AudioHelloDowngradeChecks(2).verify(false, "available", List.of("observe-route", "observe-interruptions"));
        new AudioHelloDowngradeChecks(1).verify(false, "unavailable", null);
        new AudioHelloDowngradeChecks(0).verify(false, "unavailable", null);
        // With microphone: older runtimes keep audio/v1=available for recording and drop audio operations.
        new AudioHelloDowngradeChecks(2).verify(true, "available", List.of("record", "observe-route", "observe-interruptions"));
        new AudioHelloDowngradeChecks(1).verify(true, "available", null);
        new AudioHelloDowngradeChecks(0).verify(true, "available", null);
    }
    `+connect+"\n}")
}

func TestAndroidAudioObserverWithFakeAudioManager(t *testing.T) {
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
		"Context.java": `package android.content;
import android.media.AudioManager;
public class Context {
    public static final String AUDIO_SERVICE = "audio";
    public AudioManager audioManager;
    public Context(AudioManager audioManager) { this.audioManager = audioManager; }
    public Object getSystemService(String name) { return AUDIO_SERVICE.equals(name) ? audioManager : null; }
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
import android.os.Handler;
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
    public AudioDeviceCallback deviceCallback;
    public Handler deviceHandler;
    public int deviceRegistrations, deviceRemovals;

    public int focusOutcome = AUDIOFOCUS_REQUEST_GRANTED;
    public AudioFocusRequest activeFocusRequest;
    public OnAudioFocusChangeListener legacyFocusListener;
    public int focusRequests, focusAbandons, legacyFocusRequests, legacyFocusAbandons;

    public AudioDeviceInfo[] getDevices(int flags) {
        if (flags != GET_DEVICES_OUTPUTS) throw new AssertionError("expected GET_DEVICES_OUTPUTS");
        return devices;
    }

    public void registerAudioDeviceCallback(AudioDeviceCallback callback, Handler handler) {
        if (deviceCallback != null) throw new AssertionError("duplicate AudioDeviceCallback registration");
        if (handler == null) throw new AssertionError("AudioDeviceCallback must specify main handler");
        deviceCallback = callback;
        deviceHandler = handler;
        deviceRegistrations++;
    }

    public void unregisterAudioDeviceCallback(AudioDeviceCallback callback) {
        if (deviceCallback != callback) throw new AssertionError("unregistered wrong AudioDeviceCallback");
        deviceCallback = null;
        deviceRemovals++;
        // Verify late callback during/after unregister is ignored.
        callback.onAudioDevicesAdded(new AudioDeviceInfo[0]);
    }

    public int requestAudioFocus(AudioFocusRequest request) {
        if (activeFocusRequest != null) throw new AssertionError("duplicate AudioFocusRequest");
        if (request == null || request.listener == null || request.handler == null || request.acceptsDelayed) {
            throw new AssertionError("invalid AudioFocusRequest");
        }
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
		"AudioEventChecks.java": androidAudioEventChecks,
	})
}

const androidAudioEventChecks = `
package dev.gofastr.nativeui;
import android.content.Context;
import android.media.AudioDeviceCallback;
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
    final ArrayDeque<Runnable> control = new ArrayDeque<>(), waits = new ArrayDeque<>(), audioWaits = new ArrayDeque<>();
    final AudioManager audio = new AudioManager();
    final Context context = new Context(audio);
    final List<String> phases = new ArrayList<>();
    final List<JSONObject> routeChanges = new ArrayList<>();
    final List<JSONObject> interruptionChanges = new ArrayList<>();
    final AppEventRelay relay = new AppEventRelay("connection", this::call, main::post, control::add, waits::add,
            null, null, null, null, null, audioWaits::add,
            changed -> AudioObserver.observeRoute(context, main, changed),
            changed -> AudioObserver.observeInterruptions(context, main, changed));

    long routeGen = 1, interruptionGen = 1;
    boolean wantRoute, wantInterruptions, hostLost;

    JSONObject call(JSONObject request) {
        check("connection".equals(request.optString("connection")), "owner connection");
        switch (request.optString("kind")) {
            case "lifecycle":
                phases.add(request.optString("lifecycle"));
                return JSON.object();
            case "audio-route-interest":
                return hostLost ? JSON.object("error", JSON.object("code", "expired"))
                        : JSON.object("audioRouteWatch", JSON.object("generation", routeGen, "active", wantRoute));
            case "audio-route-change":
                check(!hostLost && wantRoute && request.optLong("eventGeneration") == routeGen, "active route generation");
                routeChanges.add(request.optJSONObject("audioRouteChange"));
                return JSON.object();
            case "audio-interruption-interest":
                return hostLost ? JSON.object("error", JSON.object("code", "expired"))
                        : JSON.object("audioInterruptionWatch", JSON.object("generation", interruptionGen, "active", wantInterruptions));
            case "audio-interruption-change":
                check(!hostLost && wantInterruptions && request.optLong("eventGeneration") == interruptionGen, "active interruption generation");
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
        Context missing = new Context(null);
        check(!AudioObserver.available(missing), "null AudioManager unavailable");
        check(AudioObserver.operations(missing, false).isEmpty(), "no ops when AudioManager and mic absent");
        check(AudioObserver.operations(missing, true).equals(List.of("record")), "record only when AudioManager absent");
        check(AudioObserver.available(context), "AudioManager available");
        check(AudioObserver.operations(context, false).equals(List.of("observe-route", "observe-interruptions")),
                "observe ops without microphone");
        check(AudioObserver.operations(context, true).equals(List.of("record", "observe-route", "observe-interruptions")),
                "record plus observe ops with microphone");
        check(audio.deviceRegistrations == 0 && audio.focusRequests == 0 && audio.legacyFocusRequests == 0,
                "discovery never registers callbacks or requests audio focus");
    }

    void checkRoutesAndInterruptions() {
        // Visible without resumed (onStart before onResume) must not register callbacks or request focus.
        relay.visibility(true);
        check(audioWaits.isEmpty(), "no polls before foreground admission");
        deliver();
        main.drain();
        pollAll();
        check(audio.deviceRegistrations == 0 && audio.focusRequests == 0, "no registration before demand");

        // Demand active while paused/not-resumed stays idle until onResume.
        demandRoute(true);
        demandInterruptions(true);
        check(audio.deviceRegistrations == 0 && audio.focusRequests == 0 &&
                routeChanges.isEmpty() && interruptionChanges.isEmpty(),
                "demand without resumed foreground must not register or hold focus");

        // onResume activates both observers immediately without an extra poll round-trip.
        relay.audioVisibility(true);
        deliver();
        check(audio.deviceRegistrations == 1 && audio.deviceCallback != null, "route observer registered on resume");
        check(audio.focusRequests == 1 && audio.activeFocusRequest != null, "focus requested on resume");
        check(routeChanges.equals(List.of(route(false, false, "speaker"))), "initial speaker route snapshot");
        check(interruptionChanges.isEmpty(), "initial granted focus emits no interruption");

        // Route transitions: add wired headphones, then Bluetooth A2DP + duplicate + source device.
        AudioDeviceCallback cb = audio.deviceCallback;
        audio.devices = new AudioDeviceInfo[]{
                sink(AudioDeviceInfo.TYPE_BUILTIN_SPEAKER),
                sink(AudioDeviceInfo.TYPE_WIRED_HEADPHONES)
        };
        cb.onAudioDevicesAdded(new AudioDeviceInfo[]{sink(AudioDeviceInfo.TYPE_WIRED_HEADPHONES)});
        deliver();
        check(routeChanges.size() == 2 && routeChanges.get(1).equals(route(false, true, "speaker", "wired-headphones")),
                "wired headphones added");

        // Reversed order + duplicate A2DP + non-sink microphone: canonical ordering and deduplication.
        audio.devices = new AudioDeviceInfo[]{
                sink(AudioDeviceInfo.TYPE_BLUETOOTH_A2DP),
                sink(AudioDeviceInfo.TYPE_BLUETOOTH_A2DP),
                source(AudioDeviceInfo.TYPE_WIRED_HEADSET),
                sink(AudioDeviceInfo.TYPE_WIRED_HEADPHONES),
                sink(AudioDeviceInfo.TYPE_BUILTIN_SPEAKER)
        };
        cb.onAudioDevicesAdded(new AudioDeviceInfo[]{sink(AudioDeviceInfo.TYPE_BLUETOOTH_A2DP)});
        // Second identical callback with different array order must be deduplicated.
        audio.devices = new AudioDeviceInfo[]{
                sink(AudioDeviceInfo.TYPE_BUILTIN_SPEAKER),
                sink(AudioDeviceInfo.TYPE_WIRED_HEADPHONES),
                sink(AudioDeviceInfo.TYPE_BLUETOOTH_A2DP)
        };
        cb.onAudioDevicesAdded(new AudioDeviceInfo[]{});
        deliver();
        check(routeChanges.size() == 3 &&
                routeChanges.get(2).equals(route(true, true, "speaker", "wired-headphones", "bluetooth-a2dp")),
                "bluetooth A2DP canonicalized and duplicate suppressed");

        // Swap to USB + BLE + HDMI.
        audio.devices = new AudioDeviceInfo[]{
                sink(AudioDeviceInfo.TYPE_HDMI_EARC),
                sink(AudioDeviceInfo.TYPE_USB_HEADSET),
                sink(AudioDeviceInfo.TYPE_BLE_HEADSET),
                sink(AudioDeviceInfo.TYPE_BUILTIN_SPEAKER)
        };
        cb.onAudioDevicesRemoved(new AudioDeviceInfo[]{sink(AudioDeviceInfo.TYPE_BLUETOOTH_A2DP)});
        deliver();
        check(routeChanges.size() == 4 &&
                routeChanges.get(3).equals(route(true, true, "speaker", "bluetooth-le", "usb", "hdmi")),
                "USB, BLE, and HDMI outputs reported");

        // Remove all external outputs.
        audio.devices = new AudioDeviceInfo[]{sink(AudioDeviceInfo.TYPE_BUILTIN_SPEAKER)};
        cb.onAudioDevicesRemoved(new AudioDeviceInfo[]{});
        deliver();
        check(routeChanges.size() == 5 && routeChanges.get(4).equals(route(false, false, "speaker")),
                "external outputs removed back to speaker");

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

        // onPause immediately unregisters AudioDeviceCallback and abandons AudioFocusRequest.
        audio.devices = new AudioDeviceInfo[]{sink(AudioDeviceInfo.TYPE_WIRED_HEADSET)};
        cb.onAudioDevicesAdded(new AudioDeviceInfo[0]);
        req.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_LOSS);
        relay.audioVisibility(false);
        check(audio.deviceCallback == null && audio.deviceRemovals == 1, "onPause unregisters AudioDeviceCallback");
        check(audio.activeFocusRequest == null && audio.focusAbandons == 1, "onPause abandons AudioFocusRequest");
        deliver();
        check(routeChanges.size() == 5 && interruptionChanges.size() == 9, "onPause fences queued and late callbacks");

        // onResume re-registers and emits fresh route snapshot (wired headset plugged while paused).
        relay.audioVisibility(true);
        deliver();
        check(audio.deviceRegistrations == 2 && audio.focusRequests == 2, "onResume re-registers observers");
        check(routeChanges.size() == 6 && routeChanges.get(5).equals(route(false, true, "wired-headset")),
                "onResume delivers fresh route snapshot");

        // Unsubscribe releases callbacks and abandons focus immediately.
        AudioDeviceCallback cb2 = audio.deviceCallback;
        AudioFocusRequest req2 = audio.activeFocusRequest;
        demandRoute(false);
        demandInterruptions(false);
        cb2.onAudioDevicesRemoved(new AudioDeviceInfo[0]);
        req2.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_LOSS);
        deliver();
        check(audio.deviceCallback == null && audio.deviceRemovals == 2, "unsubscribe unregisters route callback");
        check(audio.activeFocusRequest == null && audio.focusAbandons == 2, "unsubscribe abandons focus");
        check(routeChanges.size() == 6 && interruptionChanges.size() == 9, "unsubscribe fences late callbacks");

        // Re-subscribe then onStop (visibility false) releases both immediately.
        demandRoute(true);
        demandInterruptions(true);
        check(audio.deviceRegistrations == 3 && audio.focusRequests == 3, "resubscribe re-registers");
        relay.visibility(false);
        check(audio.deviceCallback == null && audio.deviceRemovals == 3, "onStop unregisters route callback");
        check(audio.activeFocusRequest == null && audio.focusAbandons == 3, "onStop abandons focus");
        pollAll();
        check(audioWaits.isEmpty(), "onStop stops pending polls");

        // Return to foreground, then host loss (expired) releases both.
        relay.visibility(true);
        deliver();
        main.drain();
        pollAll();
        check(audio.deviceRegistrations == 4 && audio.focusRequests == 4, "return to foreground re-registers");
        hostLost = true;
        pollAll();
        check(audio.deviceCallback == null && audio.deviceRemovals == 4, "host loss unregisters route callback");
        check(audio.activeFocusRequest == null && audio.focusAbandons == 4, "host loss abandons focus");
        check(audioWaits.isEmpty(), "host loss stops polling");

        // Reconnect then onDestroy (relay.close) releases both immediately.
        hostLost = false;
        relay.visibility(false);
        relay.visibility(true);
        deliver();
        main.drain();
        pollAll();
        check(audio.deviceRegistrations == 5 && audio.focusRequests == 5, "reconnected foreground re-registers");
        relay.close();
        main.drain();
        deliver();
        check(audio.deviceCallback == null && audio.deviceRemovals == 5, "onDestroy unregisters route callback");
        check(audio.activeFocusRequest == null && audio.focusAbandons == 5, "onDestroy abandons focus");
        check(phases.equals(List.of("foreground", "background", "foreground", "background", "foreground")),
                "lifecycle phases tracked");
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
