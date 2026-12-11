package dev.gofastr.nativeui;

import android.content.Context;
import android.media.AudioAttributes;
import android.media.AudioDeviceCallback;
import android.media.AudioDeviceInfo;
import android.media.AudioFocusRequest;
import android.media.AudioManager;
import android.os.Build;
import android.os.Handler;
import java.util.ArrayList;
import java.util.List;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONObject;

/** Foreground audio output route and audio focus interruption observer. */
final class AudioObserver {
    static final String CAPABILITY = "audio/v1";
    static final String RECORD = "record";
    static final String OBSERVE_ROUTE = "observe-route";
    static final String OBSERVE_INTERRUPTIONS = "observe-interruptions";

    private static final String[] OUTPUT_ORDER = {
            "speaker", "earpiece", "wired-headset", "wired-headphones",
            "bluetooth-a2dp", "bluetooth-sco", "bluetooth-le",
            "usb", "hdmi", "other"
    };

    private static AudioManager audioManager(Context context) {
        if (context == null) return null;
        return (AudioManager) context.getSystemService(Context.AUDIO_SERVICE);
    }

    /** Checks AudioManager availability without registering callbacks or requesting focus. */
    static boolean available(Context context) {
        return audioManager(context) != null;
    }

    static List<String> operations(Context context, boolean microphoneEnabled) {
        List<String> ops = new ArrayList<>();
        if (microphoneEnabled) ops.add(RECORD);
        if (available(context)) {
            ops.add(OBSERVE_ROUTE);
            ops.add(OBSERVE_INTERRUPTIONS);
        }
        return ops;
    }

    /** Registration, callbacks and cancellation run on main. */
    static Runnable observeRoute(Context context, Handler main, Consumer<JSONObject> changed) {
        AudioManager manager = audioManager(context);
        if (manager == null) {
            changed.accept(routeSnapshot(null));
            return null;
        }
        class Observer extends AudioDeviceCallback {
            private String previous;
            private boolean stopped;

            @Override public void onAudioDevicesAdded(AudioDeviceInfo[] addedDevices) {
                if (!stopped) publish();
            }

            @Override public void onAudioDevicesRemoved(AudioDeviceInfo[] removedDevices) {
                if (!stopped) publish();
            }

            void publish() {
                JSONObject snapshot = routeSnapshot(manager.getDevices(AudioManager.GET_DEVICES_OUTPUTS));
                String encoded = snapshot.toString();
                if (encoded.equals(previous)) return;
                previous = encoded;
                changed.accept(snapshot);
            }

            void close() {
                if (stopped) return;
                stopped = true;
                manager.unregisterAudioDeviceCallback(this);
            }
        }
        Observer observer = new Observer();
        manager.registerAudioDeviceCallback(observer, main);
        try {
            observer.publish();
        } catch (RuntimeException failure) {
            observer.close();
            throw failure;
        }
        return observer::close;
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

    private static JSONObject routeSnapshot(AudioDeviceInfo[] devices) {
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
            AudioAttributes attributes = new AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .setContentType(AudioAttributes.CONTENT_TYPE_MUSIC)
                    .build();
            return new AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN)
                    .setAudioAttributes(attributes)
                    .setAcceptsDelayedFocusGain(false)
                    .setWillPauseWhenDucked(false)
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
