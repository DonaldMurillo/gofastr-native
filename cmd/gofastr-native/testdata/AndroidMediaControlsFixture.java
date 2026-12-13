package dev.gofastr.nativeui;

import android.app.Notification;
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
import java.util.Set;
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

    private static JSONObject perform(MediaControls controls, JSONObject request, boolean admitted) {
        List<JSONObject> results = new ArrayList<>();
        controls.perform(request, admitted, results::add);
        check(results.size() == 1, "expected one synchronous outcome: " + results);
        return results.get(0);
    }

    private static MediaPlaybackService start(Context ctx, MediaControls controls, JSONObject request) {
        List<JSONObject> results = new ArrayList<>();
        controls.perform(request, true, results::add);
        check(results.isEmpty(), "publish settled before service promotion: " + results);
        MediaPlaybackService service = new MediaPlaybackService();
        service.attachContext(ctx);
        Intent intent = ctx.startedForegroundServices.remove(0);
        check(service.onStartCommand(intent, 0, 1) == Service.START_NOT_STICKY, "service should be START_NOT_STICKY");
        check(results.size() == 1 && "completed".equals(results.get(0).optString("status")), "publish failed: " + results);
        return service;
    }

    private static Intent button(Notification notification, String label) {
        return notification.actions.stream().filter(action -> label.contentEquals(action.title))
                .findFirst().orElseThrow().intent.intent;
    }

    public static void main(String[] args) throws Exception {
        testDiscoveryAndDisabledAndValidation();
        testPublishUpdateCallbacksAndService();
        testBackgroundSurvivalClearAndDispose();
        testOwnerAndSessionReplacement();
        testLateStartCannotPromoteReplacement();
        testLaunchAndPromotionRefusal();
        testEventRelayDemandAndBackgroundDelivery();
        testBackgroundLocationMutualExclusion();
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
        check("unsupported".equals(perform(disabled, req, true).optString("status")),
                "disabled adapter accepted publish");
        check(disabled.observe((session, event) -> {}) == null, "disabled adapter accepted observer");
        check(MediaSession.created.isEmpty(), "disabled adapter created MediaSession");

        MediaControls controls = new MediaControls(ctx, () -> true);
        check("cancelled".equals(perform(controls, req, false).optString("status")),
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
            check("failed".equals(perform(controls, bad, true).optString("status")),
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
        MediaPlaybackService service = start(ctx, controls, publish);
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
        Runnable cancel = controls.observe((generation, event) -> observed.add(event));
        session.callback.onPlay(); // disallowed
        session.callback.onPause();
        session.callback.onStop();
        session.callback.onSkipToNext();
        session.callback.onSkipToPrevious();
        session.callback.onSeekTo(-10L); // negative seek rejected
        session.callback.onSeekTo(30000L);
        session.callback.onSeekTo(999999L); // clamped to 120000

        // Notification button PendingIntent command dispatch.
        Intent notifNext = button(service.foregroundNotification, "Next");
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
        check("completed".equals(perform(controls, update, true).optString("status")), "update failed");
        Notification paused = ctx.notificationManager.notifications.get(service.foregroundId);
        check(service.foregroundNotification == null && paused != null && !paused.ongoing
                && "Track 2".equals(paused.title), "pause did not detach and replace the notification");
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
        check("completed".equals(perform(controls, stopped, true).optString("status")), "stopped failed");
        check(session.released && !session.active && service.stoppedSelf, "stopped must release session and stop service");
        check(ctx.notificationManager.notifications.isEmpty(), "stopped left the paused notification posted");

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
        MediaPlaybackService service = start(ctx, controls, bgPlay);
        MediaSession session1 = MediaSession.created.get(0);
        controls.pause();
        controls.stopped();
        check(session1.active && !session1.released && !service.stoppedSelf,
                "background playing session must survive pause and stop");

        // 2. Clear tears down session and stops service cleanly.
        JSONObject paused = publishRequest("Ambient", "", "", "paused", 0, 0, 0,
                Arrays.asList("play", "stop"), true);
        perform(controls, paused, true);
        check(ctx.notificationManager.notifications.get(service.foregroundId) != null, "paused notification missing");
        check("completed".equals(perform(controls, JSON.object("operation", "clear"), true).optString("status")),
                "clear failed");
        check(!session1.active && session1.released && service.stoppedSelf && ctx.notificationManager.notifications.isEmpty(),
                "clear must deactivate, release MediaSession, and stop service");
        service.onDestroy();

        // 3. Foreground-only playing (backgroundAudio=false) does NOT survive pause().
        JSONObject fgPlay = publishRequest("Foreground Clip", "", "", "playing", 0, 0, 1.0,
                Arrays.asList("pause"), false);
        check("completed".equals(perform(controls, fgPlay, true).optString("status")), "fgPlay failed");
        MediaSession session2 = MediaSession.created.get(1);
        check(session2.active && ctx.startedForegroundServices.isEmpty() && ctx.startedServices.isEmpty(),
                "foreground-only session should not start foreground service");
        controls.pause();
        check(!session2.active && session2.released, "foreground-only session must release on pause");

        // 4. dispose() releases even an active background playing session immediately.
        service = start(ctx, controls, bgPlay);
        MediaSession session3 = MediaSession.created.get(2);
        check(session3.active && !service.stoppedSelf, "session3 active");
        perform(controls, paused, true);
        controls.dispose();
        check(!session3.active && session3.released && service.stoppedSelf && ctx.notificationManager.notifications.isEmpty(),
                "dispose must deactivate, release MediaSession, and stop service");
        check("unsupported".equals(perform(controls, bgPlay, true).optString("status")),
                "disposed adapter must reject further operations");
        service.onDestroy();
    }

    private static void testOwnerAndSessionReplacement() {
        MediaSession.resetTracking();
        Context contextA = new Context();
        Context contextB = new Context();
        contextB.notificationManager = contextA.notificationManager;
        MediaControls ownerA = new MediaControls(contextA, () -> true);
        MediaControls ownerB = new MediaControls(contextB, () -> true);
        JSONObject playing = publishRequest("Track", "", "", "playing", 0, 0, 1, List.of("pause"), true);
        List<JSONObject> a = new ArrayList<>(), b = new ArrayList<>();
        ownerA.observe((generation, event) -> a.add(event));
        ownerB.observe((generation, event) -> b.add(event));

        MediaPlaybackService oldService = start(contextA, ownerA, playing);
        MediaSession.Callback callbackA = MediaSession.created.get(0).callback;
        Intent buttonA = button(oldService.foregroundNotification, "Pause");
        check("completed".equals(perform(ownerB, playing, true).optString("status")), "second owner did not publish");
        MediaSession sessionB = MediaSession.created.get(1);
        Intent buttonB = button(oldService.foregroundNotification, "Pause");
        check(!buttonA.getAction().equals(buttonB.getAction()), "notification buttons share a PendingIntent identity");
        ownerA.dispose();
        check(sessionB.active && !oldService.stoppedSelf, "disposing the previous owner stopped the current publication");
        callbackA.onPause();
        oldService.onStartCommand(buttonA, 0, 2);
        check(a.isEmpty() && b.isEmpty(), "previous owner callback or notification reached a subscriber");
        oldService.onStartCommand(buttonB, 0, 3);
        check(b.size() == 1, "current notification did not reach its owner");

        perform(ownerB, JSON.object("operation", "clear"), true);
        MediaPlaybackService replacement = start(contextB, ownerB, playing);
        oldService.onDestroy();
        sessionB.callback.onPause();
        replacement.onStartCommand(buttonB, 0, 2);
        check(b.size() == 1, "old callback or notification crossed into a replacement session on the same activity");
        check(contextA.notificationManager.notifications.containsKey(replacement.foregroundId),
                "destroying the old service removed the new owner's notification");
        MediaSession.created.get(2).callback.onPause();
        check(b.size() == 2, "replacement callback did not reach its owner");
        ownerB.dispose();
        replacement.onDestroy();
    }

    private static void testLaunchAndPromotionRefusal() {
        MediaSession.resetTracking();
        Context ctx = new Context();
        MediaControls controls = new MediaControls(ctx, () -> true);
        JSONObject playing = publishRequest("Track", "", "", "playing", 0, 0, 1, List.of("pause"), true);
        List<JSONObject> observed = new ArrayList<>();
        controls.observe((generation, event) -> observed.add(event));
        ctx.refuseLaunch = true;
        checkRefused(perform(controls, playing, true));
        MediaSession first = MediaSession.created.get(0);
        check(first.released && !first.active && ctx.startedForegroundServices.isEmpty(), "launch failure retained state");
        first.callback.onPause();
        check(observed.isEmpty(), "failed publication forwarded callbacks");
        ctx.refuseLaunch = false;

        ctx.missingService = true;
        checkRefused(perform(controls, playing, true));
        check(MediaSession.created.get(1).released, "missing service retained its session");
        ctx.startedForegroundServices.clear();
        ctx.missingService = false;

        List<JSONObject> results = new ArrayList<>();
        controls.perform(playing, true, results::add);
        check(results.isEmpty(), "publish settled before Android attempted promotion");
        MediaPlaybackService denied = new MediaPlaybackService();
        denied.attachContext(ctx);
        denied.refusePromotion = true;
        denied.onStartCommand(ctx.startedForegroundServices.remove(0), 0, 1);
        check(results.size() == 1, "promotion refusal must settle once");
        checkRefused(results.get(0));
        check(MediaSession.created.get(2).released && denied.stoppedSelf && ctx.notificationManager.notifications.isEmpty(),
                "promotion refusal retained the session, notification, or service");

        MediaPlaybackService retry = start(ctx, controls, playing);
        denied.onDestroy();
        check(MediaSession.created.get(3).active && ctx.notificationManager.notifications.containsKey(retry.foregroundId),
                "late failure teardown removed the successful retry");
        controls.dispose();
        retry.onDestroy();
    }

    private static void testLateStartCannotPromoteReplacement() {
        MediaSession.resetTracking();
        Context ctx = new Context();
        MediaControls first = new MediaControls(ctx, () -> true);
        MediaControls second = new MediaControls(ctx, () -> true);
        List<JSONObject> a = new ArrayList<>(), b = new ArrayList<>();
        JSONObject playing = publishRequest("Track", "", "", "playing", 0, 0, 1, List.of("pause"), true);
        first.perform(playing, true, a::add);
        JSONObject foreground = publishRequest("Clip", "", "", "playing", 0, 0, 1, List.of("pause"), false);
        perform(second, foreground, true);
        check(a.size() == 1 && "cancelled".equals(a.get(0).optString("status"))
                && MediaSession.created.get(0).released, "replacement did not cancel the pending first owner");

        second.perform(playing, true, b::add);
        MediaPlaybackService service = new MediaPlaybackService();
        service.attachContext(ctx);
        service.onStartCommand(ctx.startedForegroundServices.remove(0), 0, 1);
        check(b.isEmpty(), "the old start promoted the current owner's pending publication");
        service.onStartCommand(ctx.startedForegroundServices.remove(0), 0, 2);
        check(b.size() == 1 && "completed".equals(b.get(0).optString("status"))
                && "Track".equals(service.foregroundNotification.title), "the new start did not settle its owner");
        first.dispose();
        second.dispose();
        service.onDestroy();
    }

    private static void checkRefused(JSONObject outcome) {
        check("failed".equals(outcome.optString("status"))
                && "Android could not run the media playback service.".equals(outcome.optString("message")),
                "expected a sanitized failure, got " + outcome);
    }

    private static void testEventRelayDemandAndBackgroundDelivery() {
        MediaSession.resetTracking();
        Context ctx = new Context();
        MediaControls controls = new MediaControls(ctx, () -> true);

        ArrayDeque<Runnable> mainQueue = new ArrayDeque<>();
        ArrayDeque<Runnable> controlQueue = new ArrayDeque<>();
        ArrayDeque<Runnable> waitQueue = new ArrayDeque<>();
        List<JSONObject> delivered = new ArrayList<>();
        List<JSONObject> settled = new ArrayList<>();
        ArrayDeque<JSONObject> updates = new ArrayDeque<>();
        boolean[] wanted = {false};
        long[] generation = {1L};

        MediaControls.EventRelay relay = new MediaControls.EventRelay(
                "conn-1",
                request -> {
                    String kind = request.optString("kind");
                    if ("media-controls-interest".equals(kind)) {
                        JSONObject reply = JSON.object("mediaControlsWatch",
                                JSON.object("generation", generation[0], "active", wanted[0]));
                        if (!updates.isEmpty()) reply.put("mediaControlsUpdate", updates.remove());
                        return reply;
                    }
                    if ("media-controls-event".equals(kind)) {
                        check(request.optLong("eventGeneration") == generation[0],
                                "stale generation delivered: " + request);
                        delivered.add(request.optJSONObject("mediaControl"));
                        return JSON.object();
                    }
                    if ("media-controls-result".equals(kind)) {
                        settled.add(request);
                        return JSON.object();
                    }
                    throw new AssertionError("unexpected command: " + request);
                },
                mainQueue::add, controlQueue::add, waitQueue::add,
                controls, true);

        relay.start();
        // First interest poll returns inactive -> no observer registered.
        waitQueue.remove().run();
        while (!mainQueue.isEmpty()) mainQueue.remove().run();

        JSONObject bgPlay = publishRequest("Podcast", "", "", "playing", 0, 60000, 1.0,
                Arrays.asList("pause", "stop"), true);
        List<JSONObject> initial = new ArrayList<>();
        controls.perform(bgPlay, true, initial::add);
        MediaPlaybackService service = new MediaPlaybackService();
        service.attachContext(ctx);
        service.onStartCommand(ctx.startedForegroundServices.remove(0), 0, 1);
        String publication = initial.get(0).optString("mediaControlsId");
        check(!publication.isEmpty(), "successful publish did not return a publication ID");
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
        JSONObject paused = publishRequest("Podcast", "", "", "paused", 5000, 60000, 0,
                Arrays.asList("play", "stop"), true);
        session.callback.onPause();
        controlQueue.remove().run();
        check(delivered.size() == 1 && "pause".equals(delivered.get(0).optString("command")),
                "background Pause did not reach Go: " + delivered);
        updates.add(JSON.object("id", "pause", "publication", publication, "request", paused));
        waitQueue.remove().run();
        mainQueue.remove().run();
        controlQueue.remove().run();
        check(session.playbackState.state == PlaybackState.STATE_PAUSED && service.foregroundNotification == null
                && ctx.notificationManager.notifications.containsKey(service.foregroundId),
                "background Pause did not update the session and detach foreground");
        checkResult(settled, 0, "pause", "completed");

        controls.stopped();
        Intent stop = button(ctx.notificationManager.notifications.get(service.foregroundId), "Stop");
        service.onStartCommand(stop, 0, 2);
        controlQueue.remove().run();
        check(delivered.size() == 2 && "stop".equals(delivered.get(1).optString("command")),
                "background Stop did not reach Go: " + delivered);
        updates.add(JSON.object("id", "stop", "publication", publication, "request", JSON.object("operation", "clear")));
        waitQueue.remove().run();
        mainQueue.remove().run();
        controlQueue.remove().run();
        check(session.released && service.stoppedSelf && ctx.notificationManager.notifications.isEmpty(),
                "background Stop did not remove session, service, and notification");
        checkResult(settled, 1, "stop", "completed");

        updates.add(JSON.object("id", "stale", "publication", publication, "request", bgPlay));
        waitQueue.remove().run();
        mainQueue.remove().run();
        controlQueue.remove().run();
        checkResult(settled, 2, "stale", "cancelled");
        check(ctx.startedForegroundServices.isEmpty(), "stale background update started a service");

        // Go cancels -> watch deactivates and fences late callbacks.
        wanted[0] = false;
        generation[0] = 3L;
        waitQueue.remove().run();
        while (!mainQueue.isEmpty()) mainQueue.remove().run();

        session.callback.onPause();
        while (!controlQueue.isEmpty()) controlQueue.remove().run();
        check(delivered.size() == 2, "event delivered after unsubscribe");

        relay.close();
        controls.dispose();
        service.onDestroy();
    }

    private static void testBackgroundLocationMutualExclusion() {
        MediaSession.resetTracking();
        BackgroundLocationService.stop();
        Build.VERSION.SDK_INT = 34;
        Context ctx = new Context();
        MediaControls controls = new MediaControls(ctx, () -> true);
        JSONObject playing = publishRequest("Ambient", "Artist", "", "playing", 0, 60000, 1.0,
                Arrays.asList("pause", "stop"), true);

        // 1. BackgroundLocationService PENDING -> MediaControls background publish is rejected cleanly
        // without creating a MediaSession or launching MediaPlaybackService.
        List<Boolean> locPromoted = new ArrayList<>();
        BackgroundLocationService.startOrUpdate(ctx, "Recording route", locPromoted::add);
        check(BackgroundLocationService.isActiveOrPending(), "pending location service must report activeOrPending");
        check(ctx.startedForegroundServices.size() == 1, "expected 1 location service intent");

        JSONObject mediaBlockedPending = perform(controls, playing, true);
        check("failed".equals(mediaBlockedPending.optString("status"))
                        && mediaBlockedPending.optString("message").contains("background location"),
                "media publish must fail cleanly while background location start is pending: " + mediaBlockedPending);
        check(MediaSession.created.isEmpty() && ctx.startedForegroundServices.size() == 1,
                "blocked media publish must not create MediaSession or start MediaPlaybackService");

        // 2. BackgroundLocationService ACTIVE -> MediaControls background publish and direct
        // MediaPlaybackService.startOrUpdate are both rejected cleanly.
        BackgroundLocationService locService = new BackgroundLocationService();
        locService.attachContext(ctx);
        locService.onStartCommand(ctx.startedForegroundServices.remove(0), 0, 1);
        check(locPromoted.equals(List.of(true)) && BackgroundLocationService.isRunning(),
                "location service did not promote");

        JSONObject mediaBlockedActive = perform(controls, playing, true);
        check("failed".equals(mediaBlockedActive.optString("status"))
                        && mediaBlockedActive.optString("message").contains("background location"),
                "media publish must fail cleanly while background location is active: " + mediaBlockedActive);
        check(ctx.startedForegroundServices.isEmpty() && ctx.startedServices.isEmpty(),
                "blocked media publish must not launch MediaPlaybackService");

        List<Boolean> directMedia = new ArrayList<>();
        MediaPlaybackService.Snapshot dummySnap = new MediaPlaybackService.Snapshot(
                "T", "", "", Set.of("pause"), null, "s1", cmd -> {}, () -> {});
        MediaPlaybackService.startOrUpdate(ctx, dummySnap, directMedia::add);
        check(directMedia.equals(List.of(false)) && ctx.startedForegroundServices.isEmpty(),
                "direct MediaPlaybackService.startOrUpdate must reject while BackgroundLocationService is active");

        // 3. Stop BackgroundLocationService -> starting MediaPlaybackService succeeds!
        BackgroundLocationService.stop();
        locService.onDestroy();
        check(!BackgroundLocationService.isActiveOrPending(), "stopped location service must clear activeOrPending");

        // 4. MediaPlaybackService PENDING -> BackgroundLocationService.startOrUpdate is rejected cleanly.
        List<JSONObject> mediaStartResults = new ArrayList<>();
        controls.perform(playing, true, mediaStartResults::add);
        check(mediaStartResults.isEmpty() && MediaPlaybackService.isActiveOrPending(),
                "pending media playback service must report activeOrPending");
        check(ctx.startedForegroundServices.size() == 1, "expected 1 media service intent");

        List<Boolean> locBlockedPending = new ArrayList<>();
        BackgroundLocationService.startOrUpdate(ctx, "Blocked", locBlockedPending::add);
        check(locBlockedPending.equals(List.of(false)) && ctx.startedForegroundServices.size() == 1,
                "BackgroundLocationService must reject while MediaPlaybackService start is pending");

        // 5. MediaPlaybackService ACTIVE -> BackgroundLocationService.startOrUpdate is rejected cleanly.
        MediaPlaybackService mediaService = new MediaPlaybackService();
        mediaService.attachContext(ctx);
        mediaService.onStartCommand(ctx.startedForegroundServices.remove(0), 0, 1);
        check(mediaStartResults.size() == 1 && "completed".equals(mediaStartResults.get(0).optString("status")),
                "media playback service did not promote: " + mediaStartResults);
        check(MediaPlaybackService.isActiveOrPending(), "active media service must report activeOrPending");

        List<Boolean> locBlockedActive = new ArrayList<>();
        BackgroundLocationService.startOrUpdate(ctx, "Blocked", locBlockedActive::add);
        check(locBlockedActive.equals(List.of(false)) && ctx.startedForegroundServices.isEmpty(),
                "BackgroundLocationService must reject while MediaPlaybackService is active");

        // 6. Stop MediaPlaybackService -> BackgroundLocationService starts and promotes cleanly!
        check("completed".equals(perform(controls, JSON.object("operation", "clear"), true).optString("status")),
                "clear media controls failed");
        mediaService.onDestroy();
        check(!MediaPlaybackService.isActiveOrPending(), "stopped media service must clear activeOrPending");

        List<Boolean> locAfterClear = new ArrayList<>();
        BackgroundLocationService.startOrUpdate(ctx, "Resumed route", locAfterClear::add);
        check(ctx.startedForegroundServices.size() == 1, "location service must start after media stops");
        BackgroundLocationService locService2 = new BackgroundLocationService();
        locService2.attachContext(ctx);
        locService2.onStartCommand(ctx.startedForegroundServices.remove(0), 0, 2);
        check(locAfterClear.equals(List.of(true)) && BackgroundLocationService.isRunning(),
                "location service must promote after media stops");

        BackgroundLocationService.stop();
        locService2.onDestroy();
        controls.dispose();
    }

    private static void checkResult(List<JSONObject> settled, int index, String id, String status) {
        check(settled.size() == index + 1
                && id.equals(settled.get(index).optString("mediaUpdateId"))
                && status.equals(settled.get(index).optJSONObject("serviceResult").optString("status")),
                "unexpected settlement: " + settled);
    }
}
