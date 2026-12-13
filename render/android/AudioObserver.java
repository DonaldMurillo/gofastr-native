package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.Context;
import android.media.AudioAttributes;
import android.media.AudioDeviceInfo;
import android.media.AudioFocusRequest;
import android.media.AudioManager;
import android.media.MediaRouter2;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import java.util.ArrayList;
import java.util.Iterator;
import java.util.List;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONObject;

/** Foreground audio output route observer, route switcher handoff, and focus observer. */
final class AudioObserver {
    static final String CAPABILITY = "audio/v1";
    static final String RECORD = "record";
    static final String OBSERVE_ROUTE = "observe-route";
    static final String OBSERVE_INTERRUPTIONS = "observe-interruptions";
    static final String SELECT_ROUTE = "select-route";
    static final String MODE_SYSTEM_PICKER = "system-picker";
    private static final long ROUTE_POLL_MILLIS = 1000;

    private static final String[] OUTPUT_ORDER = {
            "speaker", "earpiece", "wired-headset", "wired-headphones",
            "bluetooth-a2dp", "bluetooth-sco", "bluetooth-le",
            "usb", "hdmi", "other"
    };

    private static AudioManager audioManager(Context context) {
        if (context == null) return null;
        return (AudioManager) context.getSystemService(Context.AUDIO_SERVICE);
    }

    static List<String> operations(Context context, boolean microphoneEnabled) {
        List<String> ops = new ArrayList<>();
        if (microphoneEnabled) ops.add(RECORD);
        if (audioManager(context) != null) {
            if (Build.VERSION.SDK_INT >= 33) ops.add(OBSERVE_ROUTE);
            ops.add(OBSERVE_INTERRUPTIONS);
        }
        if (canSelectRoute(context)) {
            ops.add(SELECT_ROUTE);
        }
        return ops;
    }

    private static boolean canSelectRoute(Context context) {
        if (context == null || Build.VERSION.SDK_INT < 34) return false;
        try {
            return Api34.available(context);
        } catch (RuntimeException ignored) {
            return false;
        }
    }

    static JSONObject cancelled() {
        return Services.outcome("cancelled", "Audio route selection cancelled.");
    }

    /** Explicit foreground handoff to Android's system media output switcher (API 34+). */
    static JSONObject selectRoute(Activity host, JSONObject request, boolean admitted) {
        if (request == null) {
            return Services.outcome("failed", "The audio route selection request is invalid.");
        }
        String mode = "";
        for (Iterator<String> keys = request.keys(); keys.hasNext();) {
            String key = keys.next();
            if (!"mode".equals(key)) {
                return Services.outcome("failed", "The audio route selection request is invalid.");
            }
            Object value = request.opt(key);
            if (value == null || value == JSONObject.NULL) continue;
            if (!(value instanceof String)) {
                return Services.outcome("failed", "The audio route selection request is invalid.");
            }
            mode = (String) value;
        }
        if (!mode.isEmpty() && !MODE_SYSTEM_PICKER.equals(mode)) {
            return Services.outcome("unsupported", "This audio route selection mode is unavailable.");
        }
        if (!admitted || host == null || host.isFinishing() || host.isDestroyed()
                || Looper.myLooper() != Looper.getMainLooper()) {
            return cancelled();
        }
        if (Build.VERSION.SDK_INT < 34) {
            return Services.outcome("unsupported", "System audio output switcher requires Android 14 or later.");
        }
        boolean shown;
        try {
            shown = Api34.showSystemOutputSwitcher(host);
        } catch (SecurityException e) {
            return Services.outcome("failed", "Android blocked the system audio output switcher.");
        } catch (RuntimeException e) {
            return Services.outcome("failed", "The system audio output switcher could not be opened.");
        }
        if (!shown) {
            return Services.outcome("unsupported", "System audio output switcher is unavailable.");
        }
        JSONObject route = currentRouteSnapshot(host);
        JSONObject payload = route != null
                ? JSON.object("handedOff", true, "route", route)
                : JSON.object("handedOff", true);
        return JSON.object("status", "completed",
                "audioRoute", payload,
                "message", "System audio output switcher handed off to Android.");
    }

    private static JSONObject currentRouteSnapshot(Context context) {
        AudioManager manager = audioManager(context);
        if (manager == null || Build.VERSION.SDK_INT < 33) return null;
        try {
            List<AudioDeviceInfo> devices = Api33.outputs(manager, mediaAttributes());
            return devices == null ? null : routeSnapshot(devices);
        } catch (RuntimeException ignored) {
            return null;
        }
    }

    /** Samples the selected media outputs while resumed and subscribed. */
    static Runnable observeRoute(Context context, Handler main, Consumer<JSONObject> changed) {
        AudioManager manager = audioManager(context);
        if (manager == null || Build.VERSION.SDK_INT < 33) return null;
        // Android exposes the selected media route as a query. A device callback
        // can miss changes between outputs that remain connected.
        AudioAttributes attributes = mediaAttributes();
        class Observer implements Runnable {
            private String previous;

            @Override public void run() {
                JSONObject snapshot = routeSnapshot(Api33.outputs(manager, attributes));
                String encoded = snapshot.toString();
                if (!encoded.equals(previous)) {
                    previous = encoded;
                    changed.accept(snapshot);
                }
                main.postDelayed(this, ROUTE_POLL_MILLIS);
            }
        }
        Observer observer = new Observer();
        observer.run();
        return () -> main.removeCallbacks(observer);
    }

    /** Foreground-only audio focus observer; always invoke the returned Runnable on stop/pause/unsubscribe. */
    static Runnable observeInterruptions(Context context, Handler main, Consumer<JSONObject> changed) {
        AudioManager manager = audioManager(context);
        if (manager == null) return null;
        class Observer implements AudioManager.OnAudioFocusChangeListener {
            private boolean stopped;
            private boolean interrupted;
            private boolean transientLoss;
            private boolean ducked;
            private boolean granted;
            private Object focusRequest;

            @Override public void onAudioFocusChange(int focusChange) {
                if (Build.VERSION.SDK_INT >= 26) {
                    handleFocusChange(focusChange);
                } else {
                    main.post(() -> handleFocusChange(focusChange));
                }
            }

            void handleFocusChange(int focusChange) {
                if (stopped) return;
                switch (focusChange) {
                    case AudioManager.AUDIOFOCUS_LOSS:
                        interrupted = true;
                        transientLoss = false;
                        ducked = false;
                        changed.accept(interruption("began", "loss", false));
                        break;
                    case AudioManager.AUDIOFOCUS_LOSS_TRANSIENT:
                        interrupted = true;
                        transientLoss = true;
                        ducked = false;
                        changed.accept(interruption("began", "transient", false));
                        break;
                    case AudioManager.AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK:
                        ducked = true;
                        changed.accept(interruption("duck", "duck", false));
                        break;
                    case AudioManager.AUDIOFOCUS_GAIN:
                    case AudioManager.AUDIOFOCUS_GAIN_TRANSIENT:
                    case AudioManager.AUDIOFOCUS_GAIN_TRANSIENT_MAY_DUCK:
                    case AudioManager.AUDIOFOCUS_GAIN_TRANSIENT_EXCLUSIVE:
                        if (ducked && !interrupted) {
                            ducked = false;
                            changed.accept(interruption("unduck", "regained", false));
                        } else {
                            boolean shouldResume = interrupted && transientLoss;
                            interrupted = false;
                            transientLoss = false;
                            ducked = false;
                            changed.accept(interruption("ended", "regained", shouldResume));
                        }
                        break;
                    default:
                        break;
                }
            }

            void start() {
                int outcome;
                if (Build.VERSION.SDK_INT >= 26) {
                    AudioFocusRequest request = Api26.buildRequest(this, main);
                    focusRequest = request;
                    outcome = Api26.request(manager, request);
                } else {
                    outcome = requestLegacy(manager, this);
                }
                if (outcome == AudioManager.AUDIOFOCUS_REQUEST_GRANTED) {
                    granted = true;
                } else if (outcome == AudioManager.AUDIOFOCUS_REQUEST_FAILED) {
                    interrupted = true;
                    transientLoss = false;
                    changed.accept(interruption("began", "loss", false));
                }
            }

            void close() {
                if (stopped) return;
                stopped = true;
                if (!granted) return;
                granted = false;
                if (Build.VERSION.SDK_INT >= 26) {
                    Api26.abandon(manager, (AudioFocusRequest) focusRequest);
                } else {
                    abandonLegacy(manager, this);
                }
                focusRequest = null;
            }
        }
        Observer observer = new Observer();
        observer.start();
        return observer::close;
    }

    private static JSONObject routeSnapshot(List<AudioDeviceInfo> devices) {
        boolean[] present = new boolean[OUTPUT_ORDER.length];
        if (devices != null) {
            for (AudioDeviceInfo device : devices) {
                if (device == null || !device.isSink()) continue;
                present[outputIndex(device.getType())] = true;
            }
        }
        JSONArray outputs = new JSONArray();
        for (int i = 0; i < OUTPUT_ORDER.length; i++) {
            if (present[i]) outputs.put(OUTPUT_ORDER[i]);
        }
        boolean bluetoothActive = present[4] || present[5] || present[6];
        boolean hasExternalOutput = present[2] || present[3] || bluetoothActive || present[7] || present[8];
        return JSON.object("outputs", outputs, "bluetoothActive", bluetoothActive, "hasExternalOutput", hasExternalOutput);
    }

    private static int outputIndex(int type) {
        switch (type) {
            case AudioDeviceInfo.TYPE_BUILTIN_SPEAKER:
            case AudioDeviceInfo.TYPE_BUILTIN_SPEAKER_SAFE:
                return 0;
            case AudioDeviceInfo.TYPE_BUILTIN_EARPIECE:
                return 1;
            case AudioDeviceInfo.TYPE_WIRED_HEADSET:
                return 2;
            case AudioDeviceInfo.TYPE_WIRED_HEADPHONES:
                return 3;
            case AudioDeviceInfo.TYPE_BLUETOOTH_A2DP:
                return 4;
            case AudioDeviceInfo.TYPE_BLUETOOTH_SCO:
                return 5;
            case AudioDeviceInfo.TYPE_BLE_HEADSET:
            case AudioDeviceInfo.TYPE_BLE_SPEAKER:
            case AudioDeviceInfo.TYPE_BLE_BROADCAST:
            case AudioDeviceInfo.TYPE_HEARING_AID:
                return 6;
            case AudioDeviceInfo.TYPE_USB_DEVICE:
            case AudioDeviceInfo.TYPE_USB_ACCESSORY:
            case AudioDeviceInfo.TYPE_USB_HEADSET:
                return 7;
            case AudioDeviceInfo.TYPE_HDMI:
            case AudioDeviceInfo.TYPE_HDMI_ARC:
            case AudioDeviceInfo.TYPE_HDMI_EARC:
                return 8;
            default:
                return 9;
        }
    }

    private static JSONObject interruption(String kind, String reason, boolean shouldResume) {
        return JSON.object("kind", kind, "reason", reason, "shouldResume", shouldResume);
    }

    private static AudioAttributes mediaAttributes() {
        return new AudioAttributes.Builder()
                .setUsage(AudioAttributes.USAGE_MEDIA)
                .setContentType(AudioAttributes.CONTENT_TYPE_MUSIC)
                .build();
    }

    private static final class Api33 {
        static List<AudioDeviceInfo> outputs(AudioManager manager, AudioAttributes attributes) {
            return manager.getAudioDevicesForAttributes(attributes);
        }
    }

    // Keep references to API 34 MediaRouter2 behind the SDK check.
    private static final class Api34 {
        static boolean available(Context context) {
            return MediaRouter2.getInstance(context) != null;
        }

        static boolean showSystemOutputSwitcher(Context context) {
            MediaRouter2 router = MediaRouter2.getInstance(context);
            return router != null && router.showSystemOutputSwitcher();
        }
    }

    @SuppressWarnings("deprecation")
    private static int requestLegacy(AudioManager manager, AudioManager.OnAudioFocusChangeListener listener) {
        return manager.requestAudioFocus(listener, AudioManager.STREAM_MUSIC, AudioManager.AUDIOFOCUS_GAIN);
    }

    @SuppressWarnings("deprecation")
    private static void abandonLegacy(AudioManager manager, AudioManager.OnAudioFocusChangeListener listener) {
        manager.abandonAudioFocus(listener);
    }

    // Keep references to API 26 AudioFocusRequest behind the SDK check.
    private static final class Api26 {
        static AudioFocusRequest buildRequest(AudioManager.OnAudioFocusChangeListener listener, Handler main) {
            return new AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN)
                    .setAudioAttributes(mediaAttributes())
                    .setAcceptsDelayedFocusGain(false)
                    .setWillPauseWhenDucked(true)
                    .setOnAudioFocusChangeListener(listener, main)
                    .build();
        }

        static int request(AudioManager manager, AudioFocusRequest request) {
            return manager.requestAudioFocus(request);
        }

        static void abandon(AudioManager manager, AudioFocusRequest request) {
            manager.abandonAudioFocusRequest(request);
        }
    }
}
