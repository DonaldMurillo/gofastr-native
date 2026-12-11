package dev.gofastr.nativeui;

import android.app.Notification;
import android.app.NotificationManager;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.media.MediaMetadata;
import android.media.session.MediaSession;
import android.media.session.PlaybackState;
import android.os.Build;
import android.os.SystemClock;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import org.json.JSONArray;
import org.json.JSONObject;

public class AndroidMediaControlsFixture {
    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    private static JSONObject publishRequest(String title, String artist, String album, String state,
                                             long position, long duration, double rate,
                                             List<String> actions, boolean backgroundAudio) {
        JSONObject req = JSON.object(
                "operation", "publish",
                "title", title,
                "state", state,
                "positionMillis", position,
                "durationMillis", duration,
                "playbackRate", rate,
                "backgroundAudio", backgroundAudio);
        if (artist != null) req.put("artist", artist);
        if (album != null) req.put("album", album);
        if (actions != null) req.put("allowedActions", new JSONArray(actions));
        return req;
    }

    public static void main(String[] args) throws Exception {
        testDiscoveryAndDisabledAndValidation();
        testPublishUpdateCallbacksAndService();
        testBackgroundSurvivalClearAndDispose();
        testEventRelayDemandAndBackgroundDelivery();
    }

    private static void testDiscoveryAndDisabledAndValidation() {
        MediaSession.resetTracking();
        Context ctx = new Context();

        // Discovery must not instantiate MediaSession or start any service.
        check(MediaControls.operations().equals(Arrays.asList("publish", "clear", "observe-controls")),
                "unexpected operations list");
        MediaControls disabled = new MediaControls(ctx, () -> false);
        check(MediaSession.created.isEmpty() && ctx.startedServices.isEmpty(),
                "construction created session or started service");

        JSONObject req = publishRequest("Song", "Artist", "Album", "playing", 0, 60000, 1.0,
                Arrays.asList("pause", "stop"), true);
        check("unsupported".equals(disabled.perform(req, true).optString("status")),
                "disabled adapter accepted publish");
        check(disabled.observe(e -> {}) == null, "disabled adapter accepted observer");
        check(MediaSession.created.isEmpty(), "disabled adapter created MediaSession");

        MediaControls controls = new MediaControls(ctx, () -> true);
        check("cancelled".equals(controls.perform(req, false).optString("status")),
                "unadmitted action was accepted");

        // Invalid payloads must fail without creating a MediaSession.
        for (JSONObject bad : Arrays.asList(
                publishRequest("", null, null, "playing", 0, 60000, 1.0, Arrays.asList("pause"), false),
                publishRequest("   ", null, null, "playing", 0, 60000, 1.0, Arrays.asList("pause"), false),
                publishRequest("Bad\nTitle", null, null, "playing", 0, 60000, 1.0, Arrays.asList("pause"), false),
                publishRequest("x".repeat(129), null, null, "playing", 0, 60000, 1.0, Arrays.asList("pause"), false),
                publishRequest("Track", "Bad\u0000Artist", null, "playing", 0, 60000, 1.0, Arrays.asList("pause"), false),
                publishRequest("Track", null, null, "unknown", 0, 60000, 1.0, Arrays.asList("pause"), false),
                publishRequest("Track", null, null, "playing", -1, 60000, 1.0, Arrays.asList("pause"), false),
                publishRequest("Track", null, null, "playing", 60001, 60000, 1.0, Arrays.asList("pause"), false),
                publishRequest("Track", null, null, "playing", 0, 60000, 0.0, Arrays.asList("pause"), false),
                publishRequest("Track", null, null, "paused", 0, 60000, 1.0, Arrays.asList("play"), false),
                publishRequest("Track", null, null, "playing", 0, 60000, 1.0, Arrays.asList("pause", "pause"), false),
                publishRequest("Track", null, null, "playing", 0, 60000, 1.0, Arrays.asList("rewind"), false))) {
            check("failed".equals(controls.perform(bad, true).optString("status")),
                    "invalid payload was not rejected: " + bad);
        }
        check(MediaSession.created.isEmpty(), "invalid publish created a MediaSession");
        controls.dispose();
    }

    private static void testPublishUpdateCallbacksAndService() {
        MediaSession.resetTracking();
        Build.VERSION.SDK_INT = 34;
        SystemClock.nowNanos = 1000L;
        Context ctx = new Context();
        MediaControls controls = new MediaControls(ctx, () -> true);

        JSONObject publish = publishRequest("Track 1", "Artist A", "Album X", "playing",
                5000, 120000, 1.0, Arrays.asList("pause", "stop", "next", "previous", "seek"), true);
        check("completed".equals(controls.perform(publish, true).optString("status")), "publish failed");
        check(MediaSession.created.size() == 1, "expected exactly one MediaSession");
        MediaSession session = MediaSession.created.get(0);
        check(session.active && !session.released, "session should be active");
        check("Track 1".equals(session.metadata.strings.get(MediaMetadata.METADATA_KEY_TITLE)), "title mismatch");
        check("Artist A".equals(session.metadata.strings.get(MediaMetadata.METADATA_KEY_ARTIST)), "artist mismatch");
        check("Album X".equals(session.metadata.strings.get(MediaMetadata.METADATA_KEY_ALBUM)), "album mismatch");
        check(Long.valueOf(120000L).equals(session.metadata.longs.get(MediaMetadata.METADATA_KEY_DURATION)), "duration mismatch");
        check(session.playbackState.state == PlaybackState.STATE_PLAYING, "state mismatch");
        check(session.playbackState.position == 5000L, "position mismatch");
        check(session.playbackState.speed == 1.0f, "speed mismatch");
        long expectedMask = PlaybackState.ACTION_PAUSE | PlaybackState.ACTION_STOP
                | PlaybackState.ACTION_SKIP_TO_NEXT | PlaybackState.ACTION_SKIP_TO_PREVIOUS
                | PlaybackState.ACTION_SEEK_TO;
        check(session.playbackState.actions == expectedMask,
                "action mask mismatch: got " + session.playbackState.actions + " want " + expectedMask);
        check((session.playbackState.actions & PlaybackState.ACTION_PLAY) == 0,
                "disallowed PLAY action was exposed");
        check(ctx.startedForegroundServices.size() == 1, "backgroundAudio playing should start foreground service");

        // Exercise unmodified MediaPlaybackService.onStartCommand with MediaStyle notification.
        MediaPlaybackService service = new MediaPlaybackService();
        service.attachContext(ctx);
        int result = service.onStartCommand(ctx.startedForegroundServices.get(0), 0, 1);
        check(result == Service.START_NOT_STICKY, "service should be START_NOT_STICKY");
        check(service.foregroundNotification != null, "service did not enter foreground");
        check(service.foregroundType == ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK,
                "foreground service type must be MEDIA_PLAYBACK");
        check(service.foregroundNotification.style instanceof Notification.MediaStyle,
                "notification must use MediaStyle");
        Notification.MediaStyle style = (Notification.MediaStyle) service.foregroundNotification.style;
        check(style.token == session.getSessionToken(), "MediaStyle must bind session token");

        // Callbacks without an active observer must be suppressed.
        List<JSONObject> observed = new ArrayList<>();
        session.callback.onPause();
        session.callback.onSkipToNext();
        check(observed.isEmpty(), "callbacks fired without observer");

        // Register observer and exercise allowed, disallowed, seek, and notification callbacks.
        Runnable cancel = controls.observe(observed::add);
        session.callback.onPlay(); // disallowed
        session.callback.onPause();
        session.callback.onStop();
        session.callback.onSkipToNext();
        session.callback.onSkipToPrevious();
        session.callback.onSeekTo(-10L); // negative seek rejected
        session.callback.onSeekTo(30000L);
        session.callback.onSeekTo(999999L); // clamped to 120000

        // Notification button PendingIntent command dispatch.
        Intent notifNext = new Intent(ctx, MediaPlaybackService.class)
                .setAction(MediaPlaybackService.ACTION_CONTROL)
                .putExtra(MediaPlaybackService.EXTRA_COMMAND, "next");
        service.onStartCommand(notifNext, 0, 2);

        check(observed.size() == 7, "expected 7 valid control events, got " + observed.size() + ": " + observed);
        check("pause".equals(observed.get(0).optString("command")), "ev0 pause");
        check("stop".equals(observed.get(1).optString("command")), "ev1 stop");
        check("next".equals(observed.get(2).optString("command")), "ev2 next");
        check("previous".equals(observed.get(3).optString("command")), "ev3 previous");
        check("seek".equals(observed.get(4).optString("command")) && observed.get(4).optLong("seekPositionMillis") == 30000L, "ev4 seek 30000");
        check("seek".equals(observed.get(5).optString("command")) && observed.get(5).optLong("seekPositionMillis") == 120000L, "ev5 seek clamped");
        check("next".equals(observed.get(6).optString("command")), "ev6 notification next");

        // Verify strictly increasing positive timestamps.
        long prevTs = 0L;
        for (JSONObject ev : observed) {
            long ts = ev.optLong("timestampNanos");
            check(ts > prevTs, "timestamps must be strictly positive and monotonic");
            prevTs = ts;
        }

        // Update existing session: reuses MediaSession, updates allowed actions (enables play, removes seek).
        JSONObject update = publishRequest("Track 2", "Artist B", "", "paused",
                30000, 120000, 0.0, Arrays.asList("play", "stop"), true);
        check("completed".equals(controls.perform(update, true).optString("status")), "update failed");
        check(MediaSession.created.size() == 1, "update should reuse existing MediaSession");
        check("Track 2".equals(session.metadata.strings.get(MediaMetadata.METADATA_KEY_TITLE)), "updated title mismatch");

        observed.clear();
        session.callback.onSeekTo(1000L); // seek no longer allowed
        session.callback.onPlay(); // now allowed
        check(observed.size() == 1 && "play".equals(observed.get(0).optString("command")),
                "allowed actions did not update cleanly: " + observed);

        // Unsubscribing suppresses further callbacks.
        cancel.run();
        observed.clear();
        session.callback.onPlay();
        check(observed.isEmpty(), "cancelled observer still received callbacks");

        // Publishing stopped deactivates session and stops service.
        JSONObject stopped = publishRequest("Track 2", "", "", "stopped", 0, 0, 0.0, Arrays.asList("play"), true);
        check("completed".equals(controls.perform(stopped, true).optString("status")), "stopped failed");
        check(!session.active && !MediaPlaybackService.isStarted(), "stopped must deactivate session and stop service");

        service.onDestroy();
        controls.dispose();
    }

    private static void testBackgroundSurvivalClearAndDispose() {
        MediaSession.resetTracking();
        Build.VERSION.SDK_INT = 34;
        Context ctx = new Context();
        MediaControls controls = new MediaControls(ctx, () -> true);

        // 1. Background audio playing survives pause() and stopped().
        JSONObject bgPlay = publishRequest("Ambient", "", "", "playing", 0, 0, 1.0,
                Arrays.asList("pause", "stop"), true);
        check("completed".equals(controls.perform(bgPlay, true).optString("status")), "bgPlay failed");
        MediaSession session1 = MediaSession.created.get(0);
        controls.pause();
        controls.stopped();
        check(session1.active && !session1.released && MediaPlaybackService.isStarted(),
                "background playing session must survive pause and stop");

        // 2. Clear tears down session and stops service cleanly.
        check("completed".equals(controls.perform(JSON.object("operation", "clear"), true).optString("status")),
                "clear failed");
        check(!session1.active && session1.released && !MediaPlaybackService.isStarted(),
                "clear must deactivate, release MediaSession, and stop service");

        // 3. Foreground-only playing (backgroundAudio=false) does NOT survive pause().
        JSONObject fgPlay = publishRequest("Foreground Clip", "", "", "playing", 0, 0, 1.0,
                Arrays.asList("pause"), false);
        check("completed".equals(controls.perform(fgPlay, true).optString("status")), "fgPlay failed");
        MediaSession session2 = MediaSession.created.get(1);
        check(session2.active && !MediaPlaybackService.isStarted(),
                "foreground-only session should not start foreground service");
        controls.pause();
        check(!session2.active && session2.released, "foreground-only session must release on pause");

        // 4. dispose() releases even an active background playing session immediately.
        check("completed".equals(controls.perform(bgPlay, true).optString("status")), "bgPlay2 failed");
        MediaSession session3 = MediaSession.created.get(2);
        check(session3.active && MediaPlaybackService.isStarted(), "session3 active");
        controls.dispose();
        check(!session3.active && session3.released && !MediaPlaybackService.isStarted(),
                "dispose must deactivate, release MediaSession, and stop service");
        check("unsupported".equals(controls.perform(bgPlay, true).optString("status")),
                "disposed adapter must reject further operations");
    }

    private static void testEventRelayDemandAndBackgroundDelivery() {
        MediaSession.resetTracking();
        Context ctx = new Context();
        MediaControls controls = new MediaControls(ctx, () -> true);

        ArrayDeque<Runnable> mainQueue = new ArrayDeque<>();
        ArrayDeque<Runnable> controlQueue = new ArrayDeque<>();
        ArrayDeque<Runnable> waitQueue = new ArrayDeque<>();
        List<JSONObject> delivered = new ArrayList<>();
        boolean[] wanted = {false};
        long[] generation = {1L};

        MediaControls.EventRelay relay = new MediaControls.EventRelay(
                "conn-1",
                request -> {
                    String kind = request.optString("kind");
                    if ("media-controls-interest".equals(kind)) {
                        return JSON.object("mediaControlsWatch",
                                JSON.object("generation", generation[0], "active", wanted[0]));
                    }
                    if ("media-controls-event".equals(kind)) {
                        check(request.optLong("eventGeneration") == generation[0],
                                "stale generation delivered: " + request);
                        delivered.add(request.optJSONObject("mediaControl"));
                        return JSON.object();
                    }
                    throw new AssertionError("unexpected command: " + request);
                },
                mainQueue::add, controlQueue::add, waitQueue::add,
                controls::observe);

        relay.start();
        // First interest poll returns inactive -> no observer registered.
        waitQueue.remove().run();
        while (!mainQueue.isEmpty()) mainQueue.remove().run();

        JSONObject bgPlay = publishRequest("Podcast", "", "", "playing", 0, 60000, 1.0,
                Arrays.asList("pause", "next"), true);
        controls.perform(bgPlay, true);
        MediaSession session = MediaSession.created.get(0);

        session.callback.onPause();
        while (!controlQueue.isEmpty()) controlQueue.remove().run();
        check(delivered.isEmpty(), "event delivered while watch inactive");

        // Go subscribes -> demand activates!
        wanted[0] = true;
        generation[0] = 2L;
        waitQueue.remove().run();
        while (!mainQueue.isEmpty()) mainQueue.remove().run();

        // Simulate activity backgrounding: session and relay must both stay active!
        controls.pause();
        controls.stopped();
        session.callback.onSkipToNext();
        while (!controlQueue.isEmpty()) controlQueue.remove().run();
        check(delivered.size() == 1 && "next".equals(delivered.get(0).optString("command")),
                "background lock-screen command did not reach Go: " + delivered);

        // Go cancels -> watch deactivates and fences late callbacks.
        wanted[0] = false;
        generation[0] = 3L;
        waitQueue.remove().run();
        while (!mainQueue.isEmpty()) mainQueue.remove().run();

        session.callback.onPause();
        while (!controlQueue.isEmpty()) controlQueue.remove().run();
        check(delivered.size() == 1, "event delivered after unsubscribe");

        relay.close();
        controls.dispose();
    }
}
