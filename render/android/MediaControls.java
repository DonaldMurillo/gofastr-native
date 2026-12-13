package dev.gofastr.nativeui;

import android.content.Context;
import android.media.MediaMetadata;
import android.media.session.MediaSession;
import android.media.session.PlaybackState;
import android.os.SystemClock;
import android.util.Log;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;
import java.util.UUID;
import java.util.concurrent.Executor;
import java.util.function.BiConsumer;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONObject;

/**
 * Bounded Android MediaSession and background mediaPlayback foreground-service
 * bridge for media-controls/v1. Lazily creates MediaSession only on publish,
 * never prompts for permissions during discovery, filters remote callbacks to
 * AllowedActions, and tears down cleanly on clear or dispose.
 */
final class MediaControls {
    static final String CAPABILITY = "media-controls/v1";
    static final String PUBLISH = "publish";
    static final String CLEAR = "clear";
    static final String OBSERVE_CONTROLS = "observe-controls";

    static final String STATE_PLAYING = "playing";
    static final String STATE_PAUSED = "paused";
    static final String STATE_BUFFERING = "buffering";
    static final String STATE_STOPPED = "stopped";

    static final String ACTION_PLAY = "play";
    static final String ACTION_PAUSE = "pause";
    static final String ACTION_STOP = "stop";
    static final String ACTION_NEXT = "next";
    static final String ACTION_PREVIOUS = "previous";
    static final String ACTION_SEEK = "seek";

    private static final int MAX_TEXT_BYTES = 128;
    private static final double MIN_RATE = 0.25;
    private static final double MAX_RATE = 4.0;

    private final Context context;
    private final BooleanSupplier enabled;

    // Android delivers lifecycle, service and MediaSession callbacks on main.
    private static MediaControls publisher;
    private MediaSession session;
    private volatile String sessionId;
    private Consumer<JSONObject> publishing;
    private boolean backgroundAudio;
    private boolean updatesEnabled;
    private long currentDurationMillis;
    private Set<String> allowedActions = Collections.emptySet();
    private BiConsumer<String, JSONObject> observer;
    private long lastTimestampNanos;
    private boolean disposed;

    MediaControls(Context context, BooleanSupplier enabled) {
        this.context = context;
        this.enabled = enabled;
    }

    static List<String> operations() {
        return Arrays.asList(PUBLISH, CLEAR, OBSERVE_CONTROLS);
    }

    void enableUpdates() {
        updatesEnabled = true;
    }

    void perform(JSONObject request, boolean admittedAction, Consumer<JSONObject> settled) {
        if (disposed || !enabled.getAsBoolean()) {
            settled.accept(outcome("unsupported", "Background audio and media controls are disabled for this build."));
        } else if (!admittedAction) {
            settled.accept(outcome("cancelled", "The media controls action is no longer active."));
        } else {
            apply(request, updatesEnabled, settled);
        }
    }

    void update(String publication, JSONObject request, Consumer<JSONObject> settled) {
        if (!updatesEnabled || publisher != this || !backgroundAudio || !publication.equals(sessionId)) {
            settled.accept(outcome("cancelled", "This media controls publication has ended."));
        } else if (request != null && PUBLISH.equals(request.optString("operation"))
                && !request.optBoolean("backgroundAudio")) {
            settled.accept(outcome("failed", "A background media update must retain background audio."));
        } else {
            apply(request, false, settled);
        }
    }

    private void apply(JSONObject request, boolean reportPublication, Consumer<JSONObject> settled) {
        if (request == null) {
            settled.accept(outcome("failed", "The media controls request is invalid."));
        } else if (CLEAR.equals(request.optString("operation"))) {
            clearInternal();
            settled.accept(JSON.object("status", "completed"));
        } else if (!PUBLISH.equals(request.optString("operation"))) {
            settled.accept(outcome("unsupported", "Unsupported media controls operation."));
        } else if (publishing != null) {
            settled.accept(outcome("cancelled", "Another media controls publication is already pending."));
        } else {
            JSONObject rejection = publishInternal(request, reportPublication, settled);
            if (rejection != null) settled.accept(rejection);
        }
    }

    private JSONObject publishInternal(JSONObject request, boolean reportPublication, Consumer<JSONObject> settled) {
        Object rawTitle = request.opt("title");
        if (!(rawTitle instanceof String)) {
            return outcome("failed", "Media controls publish requires a title.");
        }
        String title = (String) rawTitle;
        if (title.trim().isEmpty() || !validPlainText(title)) {
            return outcome("failed", "Media controls title is invalid.");
        }
        String artist = optionalPlainText(request, "artist");
        String album = optionalPlainText(request, "album");
        if (artist == null || album == null) {
            return outcome("failed", "Media controls artist or album is invalid.");
        }
        String state = request.optString("state", "");
        int androidState = toAndroidState(state);
        if (androidState < 0) {
            return outcome("failed", "Media controls playback state is invalid.");
        }
        long positionMillis = request.optLong("positionMillis", 0L);
        long durationMillis = request.optLong("durationMillis", 0L);
        if (positionMillis < 0 || durationMillis < 0 || (durationMillis > 0 && positionMillis > durationMillis)) {
            return outcome("failed", "Media controls position or duration is invalid.");
        }
        double playbackRate = request.optDouble("playbackRate", 0.0);
        if (!validPlaybackRate(state, playbackRate)) {
            return outcome("failed", "Media controls playback rate is invalid.");
        }
        Set<String> actions = parseAllowedActions(request.optJSONArray("allowedActions"));
        if (actions == null) {
            return outcome("failed", "Media controls allowed actions are invalid.");
        }
        boolean background = request.optBoolean("backgroundAudio", false);
        if (STATE_STOPPED.equals(state)) {
            clearInternal();
            return JSON.object("status", "completed");
        }
        boolean needsForegroundService = background && (STATE_PLAYING.equals(state) || STATE_BUFFERING.equals(state));
        if (needsForegroundService && BackgroundLocationService.isActiveOrPending()) {
            return outcome("failed", "Stop active background location updates before starting background audio playback.");
        }

        try {
            configureSession(title, artist, album, androidState, positionMillis, durationMillis, playbackRate, actions);
        } catch (RuntimeException failure) {
            Log.w("gofastr-native", "Could not configure media session", failure);
            clearInternal();
            return outcome("failed", "Android could not configure the media session.");
        }
        String generation = sessionId;
        MediaPlaybackService.Snapshot snapshot = new MediaPlaybackService.Snapshot(
                title, artist, album, actions, session.getSessionToken(), generation,
                command -> emitControl(generation, command, -1L),
                () -> { if (generation.equals(sessionId)) clearInternal(); });
        publishing = settled;
        Consumer<Boolean> onPublication = success -> {
            if (publishing != settled || !generation.equals(sessionId)) return;
            publishing = null;
            if (!success) {
                clearInternal();
                String message = BackgroundLocationService.isActiveOrPending()
                        ? "Stop active background location updates before starting background audio playback."
                        : "Android could not run the media playback service.";
                settled.accept(outcome("failed", message));
                return;
            }
            try {
                session.setActive(true);
            } catch (RuntimeException failure) {
                Log.w("gofastr-native", "Could not activate media session", failure);
                clearInternal();
                settled.accept(outcome("failed", "Android could not activate the media session."));
                return;
            }
            MediaPlaybackService.cancelOtherStart(generation);
            if (publisher != null && publisher != this) publisher.clearInternal();
            publisher = this;
            allowedActions = Collections.unmodifiableSet(actions);
            currentDurationMillis = durationMillis;
            backgroundAudio = background;
            settled.accept(background && reportPublication
                    ? JSON.object("status", "completed", "mediaControlsId", generation)
                    : JSON.object("status", "completed"));
        };
        if (needsForegroundService) {
            MediaPlaybackService.startOrUpdate(context, snapshot, onPublication);
        } else if (background) {
            onPublication.accept(MediaPlaybackService.pauseIfRunning(snapshot));
        } else {
            MediaPlaybackService.stop(generation);
            onPublication.accept(true);
        }
        return null;
    }

    private void configureSession(String title, String artist, String album, int androidState, long positionMillis,
                                  long durationMillis, double playbackRate, Set<String> actions) {
        if (session == null) {
            session = new MediaSession(context, "gofastr-media");
            sessionId = UUID.randomUUID().toString();
            session.setCallback(new SessionCallback(sessionId));
        }
        MediaMetadata.Builder metadata = new MediaMetadata.Builder()
                .putString(MediaMetadata.METADATA_KEY_TITLE, title);
        if (!artist.isEmpty()) metadata.putString(MediaMetadata.METADATA_KEY_ARTIST, artist);
        if (!album.isEmpty()) metadata.putString(MediaMetadata.METADATA_KEY_ALBUM, album);
        if (durationMillis > 0) metadata.putLong(MediaMetadata.METADATA_KEY_DURATION, durationMillis);
        session.setMetadata(metadata.build());
        session.setPlaybackState(new PlaybackState.Builder()
                .setActions(toActionMask(actions))
                .setState(androidState, positionMillis, (float) playbackRate)
                .build());
    }

    Runnable observe(BiConsumer<String, JSONObject> listener) {
        if (disposed || !enabled.getAsBoolean() || listener == null) {
            return null;
        }
        observer = listener;
        return () -> {
            if (observer == listener) {
                observer = null;
            }
        };
    }

    /**
     * Releases foreground-only sessions when the activity pauses or stops.
     * Background publications remain available for playback updates while hidden.
     */
    void pause() {
        if (!backgroundAudio && publishing == null) clearInternal();
    }

    void stopped() {
        pause();
    }

    void dispose() {
        disposed = true;
        observer = null;
        clearInternal();
    }

    private void clearInternal() {
        if (publisher == this) publisher = null;
        String generation = sessionId;
        sessionId = null;
        backgroundAudio = false;
        currentDurationMillis = 0L;
        allowedActions = Collections.emptySet();
        if (session != null) {
            try {
                session.setActive(false);
            } catch (RuntimeException ignored) {}
            try {
                session.release();
            } catch (RuntimeException ignored) {}
            session = null;
        }
        if (generation != null) MediaPlaybackService.stop(generation);
        Consumer<JSONObject> pending = publishing;
        publishing = null;
        if (pending != null) {
            pending.accept(outcome("cancelled", "This media controls publication has ended."));
        }
    }

    private void emitControl(String generation, String command, long seekPositionMillis) {
        if (publisher != this || !generation.equals(sessionId) || observer == null
                || !allowedActions.contains(command)) return;
        long clampedSeek = 0L;
        if (ACTION_SEEK.equals(command)) {
            if (seekPositionMillis < 0L) return;
            clampedSeek = currentDurationMillis > 0L
                    ? Math.min(seekPositionMillis, currentDurationMillis)
                    : seekPositionMillis;
        }
        long now = Math.max(SystemClock.elapsedRealtimeNanos(), lastTimestampNanos + 1L);
        lastTimestampNanos = now;
        observer.accept(generation, ACTION_SEEK.equals(command)
                ? JSON.object("command", command, "seekPositionMillis", clampedSeek, "timestampNanos", now)
                : JSON.object("command", command, "timestampNanos", now));
    }

    private final class SessionCallback extends MediaSession.Callback {
        private final String session;

        SessionCallback(String session) { this.session = session; }

        @Override public void onPlay() { emitControl(session, ACTION_PLAY, -1L); }
        @Override public void onPause() { emitControl(session, ACTION_PAUSE, -1L); }
        @Override public void onStop() { emitControl(session, ACTION_STOP, -1L); }
        @Override public void onSkipToNext() { emitControl(session, ACTION_NEXT, -1L); }
        @Override public void onSkipToPrevious() { emitControl(session, ACTION_PREVIOUS, -1L); }
        @Override public void onSeekTo(long pos) { emitControl(session, ACTION_SEEK, pos); }
    }

    private static JSONObject outcome(String status, String message) {
        return JSON.object("status", status, "message", message);
    }

    private static String optionalPlainText(JSONObject request, String key) {
        if (!request.has(key) || request.isNull(key)) return "";
        Object raw = request.opt(key);
        if (!(raw instanceof String)) return null;
        String value = (String) raw;
        return validPlainText(value) ? value : null;
    }

    private static boolean validPlainText(String value) {
        if (value == null) return false;
        if (value.getBytes(StandardCharsets.UTF_8).length > MAX_TEXT_BYTES) return false;
        for (int i = 0; i < value.length(); i++) {
            if (Character.isISOControl(value.charAt(i))) return false;
        }
        return true;
    }

    private static int toAndroidState(String state) {
        switch (state) {
            case STATE_PLAYING: return PlaybackState.STATE_PLAYING;
            case STATE_PAUSED: return PlaybackState.STATE_PAUSED;
            case STATE_BUFFERING: return PlaybackState.STATE_BUFFERING;
            case STATE_STOPPED: return PlaybackState.STATE_STOPPED;
            default: return -1;
        }
    }

    private static boolean validPlaybackRate(String state, double rate) {
        if (Double.isNaN(rate) || Double.isInfinite(rate)) return false;
        switch (state) {
            case STATE_PLAYING:
                return rate >= MIN_RATE && rate <= MAX_RATE;
            case STATE_PAUSED:
            case STATE_STOPPED:
                return rate == 0.0;
            case STATE_BUFFERING:
                return rate == 0.0 || (rate >= MIN_RATE && rate <= MAX_RATE);
            default:
                return false;
        }
    }

    private static Set<String> parseAllowedActions(JSONArray array) {
        Set<String> result = new LinkedHashSet<>();
        if (array == null) return result;
        if (array.length() > 6) return null;
        for (int i = 0; i < array.length(); i++) {
            Object raw = array.opt(i);
            if (!(raw instanceof String)) return null;
            String action = (String) raw;
            if (!validAction(action) || !result.add(action)) return null;
        }
        return result;
    }

    private static boolean validAction(String action) {
        switch (action) {
            case ACTION_PLAY:
            case ACTION_PAUSE:
            case ACTION_STOP:
            case ACTION_NEXT:
            case ACTION_PREVIOUS:
            case ACTION_SEEK:
                return true;
            default:
                return false;
        }
    }

    private static long toActionMask(Set<String> actions) {
        long mask = 0L;
        if (actions.contains(ACTION_PLAY)) mask |= PlaybackState.ACTION_PLAY;
        if (actions.contains(ACTION_PAUSE)) mask |= PlaybackState.ACTION_PAUSE;
        if (actions.contains(ACTION_PLAY) && actions.contains(ACTION_PAUSE)) mask |= PlaybackState.ACTION_PLAY_PAUSE;
        if (actions.contains(ACTION_STOP)) mask |= PlaybackState.ACTION_STOP;
        if (actions.contains(ACTION_NEXT)) mask |= PlaybackState.ACTION_SKIP_TO_NEXT;
        if (actions.contains(ACTION_PREVIOUS)) mask |= PlaybackState.ACTION_SKIP_TO_PREVIOUS;
        if (actions.contains(ACTION_SEEK)) mask |= PlaybackState.ACTION_SEEK_TO;
        return mask;
    }

    /**
     * Activity-owned remote media control relay. Unlike foreground-only
     * observers in AppEventRelay, media control observation stays active across
     * onPause/onStop so lock-screen and headset commands reach Go during
     * background playback, stopping when Go unsubscribes or the activity destroys.
     */
    static final class EventRelay {
        private final String connection;
        private final AppEventRelay.Call call;
        private final Executor main, control, waits;
        private final MediaControls controls;
        private volatile boolean closed;
        private boolean waiting;
        private long generation;
        private volatile Object lease;
        private Runnable cancel;

        EventRelay(String connection, AppEventRelay.Call call, Executor main, Executor control, Executor waits,
                   MediaControls controls, boolean allowUpdates) {
            this.connection = connection;
            this.call = call;
            this.main = main;
            this.control = control;
            this.waits = waits;
            this.controls = controls;
            if (allowUpdates) controls.enableUpdates();
        }

        void start() {
            poll();
        }

        private void poll() {
            if (closed || waiting) return;
            waiting = true;
            long cursor = generation;
            waits.execute(() -> {
                JSONObject reply = closed ? null : send(JSON.object(
                        "kind", "media-controls-interest",
                        "connection", connection,
                        "eventGeneration", cursor));
                main.execute(() -> interest(reply));
            });
        }

        private void interest(JSONObject reply) {
            waiting = false;
            if (closed) return;
            JSONObject demand = reply == null ? null : reply.optJSONObject("mediaControlsWatch");
            if (demand == null) {
                stopObserver();
                return;
            }
            long next = demand.optLong("generation");
            if (next != generation) {
                stopObserver();
                generation = next;
                if (demand.optBoolean("active")) {
                    startObserver(next);
                }
            }
            JSONObject update = reply.optJSONObject("mediaControlsUpdate");
            if (update != null) {
                controls.update(update.optString("publication"), update.optJSONObject("request"), result ->
                        control.execute(() -> {
                            if (!closed) send(JSON.object(
                                    "kind", "media-controls-result",
                                    "connection", connection,
                                    "mediaUpdateId", update.optString("id"),
                                    "serviceResult", result));
                        }));
            }
            poll();
        }

        private void startObserver(long next) {
            Object currentLease = new Object();
            lease = currentLease;
            try {
                cancel = controls.observe((session, event) -> {
                    if (lease != currentLease) return;
                    control.execute(() -> {
                        if (lease == currentLease && session.equals(controls.sessionId)) {
                            send(JSON.object(
                                    "kind", "media-controls-event",
                                    "connection", connection,
                                    "eventGeneration", next,
                                    "mediaControl", event));
                        }
                    });
                });
            } catch (RuntimeException failure) {
                lease = null;
                Log.w("gofastr-native", "Could not observe media controls", failure);
            }
        }

        private void stopObserver() {
            lease = null;
            Runnable previous = cancel;
            cancel = null;
            if (previous == null) return;
            try {
                previous.run();
            } catch (RuntimeException failure) {
                Log.w("gofastr-native", "Could not stop media controls observation", failure);
            }
        }

        private JSONObject send(JSONObject request) {
            try {
                return call.send(request);
            } catch (Exception failure) {
                Log.w("gofastr-native", "Could not deliver media control event", failure);
                return null;
            }
        }

        void close() {
            closed = true;
            stopObserver();
        }
    }
}
