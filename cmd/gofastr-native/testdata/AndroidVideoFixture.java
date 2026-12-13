package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.PictureInPictureParams;
import android.content.Context;
import android.media.AudioManager;
import android.media.MediaPlayer;
import android.os.Build;
import android.os.Handler;
import android.view.View;
import java.io.File;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Paths;
import java.util.ArrayList;
import java.util.List;
import org.json.JSONObject;

public final class AndroidVideoFixture {
    private static final List<String> emittedEvents = new ArrayList<>();

    public static void main(String[] args) throws Exception {
        File appDir = new File(args[0]).getCanonicalFile();
        File eventsOut = new File(args[1]);
        boolean symlinkTested = "symlink".equals(args[2]);
        JSONObject localConfig = new JSONObject(args[3]);
        JSONObject streamConfig = new JSONObject(args[4]);
        JSONObject autoPlayConfig = new JSONObject(args[5]);
        JSONObject refreshedStreamConfig = new JSONObject(args[6]);
        JSONObject mutedStreamConfig = new JSONObject(args[7]);

        testLocalSandbox(appDir, symlinkTested);
        testStreamURLEnforcement();
        testPrepareAndPauseFocus(appDir, localConfig);
        testForegroundOnlyAutoPlayAndFailConfigStop(appDir, localConfig, autoPlayConfig);
        testLateCompletionAndSurfaceRecreation(appDir, autoPlayConfig);
        testMuteAcrossRefresh(appDir, streamConfig, refreshedStreamConfig, mutedStreamConfig);
        testPlayPauseSeekFocusAndErrors(appDir, localConfig, streamConfig);
        testSourceSwapAndReleaseCallbackFencing(appDir, localConfig, streamConfig);
        testPictureInPictureBehavior(appDir);

        Files.write(eventsOut.toPath(), String.join("\n", emittedEvents).getBytes(StandardCharsets.UTF_8));
    }

    private static void testLocalSandbox(File appDir, boolean symlinkTested) throws Exception {
        // Valid files inside appDataDir resolve cleanly.
        for (String ok : new String[]{"clips/intro.mp4", "clips/second.webm", "clips/clip.m4v"}) {
            File resolved = VideoPlayer.resolveLocalFile(appDir, ok);
            check(resolved != null && resolved.isFile(), "valid local path failed to resolve: " + ok);
        }

        // Invalid syntax and traversal attempts are refused before or at canonicalization.
        for (String bad : new String[]{
                "", "../outside/secret.mp4", "clips/../../outside/secret.mp4", "clips/a..b.mp4",
                "/etc/passwd.mp4", "/clips/intro.mp4", "clips\\intro.mp4", "C:/intro.mp4",
                "clips/bad.mkv", "clips/.mp4", "clips/noext", "clips/intro.mp4?x=1",
                "clips/intro.mp4#t=1", "clips/a\u0000.mp4", "clips/a\n.mp4", " clips/intro.mp4"
        }) {
            check(VideoPlayer.resolveLocalFile(appDir, bad) == null, "accepted invalid local path: " + bad);
        }

        // Symlink inside appDataDir pointing outside appDataDir must be blocked by canonicalization.
        if (symlinkTested) {
            check(VideoPlayer.resolveLocalFile(appDir, "clips/escape.mp4") == null,
                    "symlink escaping appDataDir was accepted");
            MediaPlayer previous = MediaPlayer.latest;
            Context ctx = new Context(new AudioManager());
            VideoPlayer player = new VideoPlayer(ctx, appDir, new Handler(),
                    new JSONObject("{\"localPath\":\"clips/escape.mp4\"}"), AndroidVideoFixture::record);
            check(VideoPlayer.STATE_ERROR.equals(player.state())
                    && VideoPlayer.ERROR_UNSUPPORTED.equals(player.errorCode()),
                    "symlink escape did not fail with unsupported error: " + player.playbackEvent());
            player.videoSurface().dispatchSurfaceCreated();
            check(MediaPlayer.latest == previous, "symlink escape opened a media player");
            player.release();
        }

        // Missing file inside appDataDir reports bounded "unavailable" error.
        Context ctx = new Context(new AudioManager());
        VideoPlayer missing = new VideoPlayer(ctx, appDir, new Handler(),
                new JSONObject("{\"localPath\":\"clips/missing.mp4\"}"), AndroidVideoFixture::record);
        check(VideoPlayer.STATE_ERROR.equals(missing.state())
                && VideoPlayer.ERROR_UNAVAILABLE.equals(missing.errorCode()),
                "missing local file error: " + missing.playbackEvent());
        check(!missing.hasAudioFocus(), "missing file acquired audio focus");
        missing.release();

        // Ambiguous (both sources) and empty configs fail closed.
        VideoPlayer both = new VideoPlayer(ctx, appDir, new Handler(),
                new JSONObject("{\"localPath\":\"clips/intro.mp4\",\"streamUrl\":\"https://media.example.com/a.mp4\"}"),
                AndroidVideoFixture::record);
        check(VideoPlayer.STATE_ERROR.equals(both.state())
                && VideoPlayer.ERROR_UNSUPPORTED.equals(both.errorCode()),
                "both sources should fail unsupported");
        both.release();

        VideoPlayer empty = new VideoPlayer(ctx, appDir, new Handler(), new JSONObject("{}"), AndroidVideoFixture::record);
        check(VideoPlayer.STATE_ERROR.equals(empty.state())
                && VideoPlayer.ERROR_UNSUPPORTED.equals(empty.errorCode()),
                "empty source should fail unsupported");
        empty.release();
    }

    private static void testStreamURLEnforcement() {
        for (String ok : new String[]{
                "https://media.example.com/live/clip.mp4",
                "https://media.example.com:8443/v/clip.webm?quality=hd",
                "https://127.0.0.1/clip.mp4"
        }) {
            check(ok.equals(VideoPlayer.validateStreamURL(ok)), "valid stream URL rejected: " + ok);
        }

        for (String bad : new String[]{
                "", "http://media.example.com/clip.mp4", "file:///data/clip.mp4",
                "content://media/external/video/1", "javascript:alert(1)",
                "data:video/mp4;base64,AAAA", "rtsp://media.example.com/live",
                "HTTPS://media.example.com/clip.mp4",
                "https://user:secret@media.example.com/clip.mp4",
                "https://token@media.example.com/clip.mp4",
                "https://@media.example.com/clip.mp4",
                "https:///clip.mp4",
                "https://media.example.com:/clip.mp4",
                "https://media.example.com/clip 1.mp4",
                "https://media.example.com/clip\n.mp4",
                "https://media.example.com\\clip.mp4"
        }) {
            check(VideoPlayer.validateStreamURL(bad) == null, "invalid stream URL accepted: " + bad);
        }
    }

    private static void testForegroundOnlyAutoPlayAndFailConfigStop(
            File appDir, JSONObject localConfig, JSONObject autoPlayConfig) {
        Build.VERSION.SDK_INT = 34;

        // 1. autoPlay=true prepares while visible==false -> must NOT start until resume().
        AudioManager audio = new AudioManager();
        Context ctx = new Context(audio);
        Handler handler = new Handler();
        VideoPlayer autoPlayer = new VideoPlayer(ctx, appDir, handler, autoPlayConfig, AndroidVideoFixture::record);
        autoPlayer.videoSurface().dispatchSurfaceCreated();
        MediaPlayer mp = MediaPlayer.latest;
        mp.dispatchPrepared(6000);
        check(VideoPlayer.STATE_READY.equals(autoPlayer.state()) && !mp.playing && mp.startCount == 0
                && !autoPlayer.hasAudioFocus() && audio.focusRequests == 0,
                "autoPlay=true must not start playback while visible==false");

        // Becoming visible via resume() starts playback.
        autoPlayer.resume();
        check(VideoPlayer.STATE_PLAYING.equals(autoPlayer.state()) && mp.playing && mp.startCount == 1
                && autoPlayer.hasAudioFocus() && audio.activeFocusCount == 1,
                "resume() did not start prepared autoPlay=true video");

        // After suspend() (visible==false), a newly prepared autoPlay=true source must wait for resume().
        autoPlayer.suspend();
        check(VideoPlayer.STATE_PAUSED.equals(autoPlayer.state()) && !mp.playing && !autoPlayer.hasAudioFocus(),
                "suspend() did not pause active autoPlay video");
        autoPlayer.update(new JSONObject("{\"localPath\":\"clips/intro.mp4\",\"autoPlay\":true}"));
        MediaPlayer next = MediaPlayer.latest;
        check(mp.releaseCount == 1 && next != mp, "source swap did not release previous player");
        next.dispatchPrepared(7000);
        check(VideoPlayer.STATE_READY.equals(autoPlayer.state()) && !next.playing && next.startCount == 0
                && !autoPlayer.hasAudioFocus() && audio.activeFocusCount == 0,
                "autoPlay=true prepared while suspended must not start before resume()");
        autoPlayer.resume();
        check(VideoPlayer.STATE_PLAYING.equals(autoPlayer.state()) && next.playing && next.startCount == 1
                && autoPlayer.hasAudioFocus() && audio.activeFocusCount == 1,
                "resume() after suspended prepare did not start playback");

        // An unreadable update must stop playback and clear listeners.
        autoPlayer.update(new JSONObject("{\"localPath\":\"clips/missing-on-disk.mp4\"}"));
        check(VideoPlayer.STATE_ERROR.equals(autoPlayer.state())
                && VideoPlayer.ERROR_UNAVAILABLE.equals(autoPlayer.errorCode()),
                "missing local file update did not transition to unavailable error: " + autoPlayer.playbackEvent());
        check(next.releaseCount == 1 && !next.playing, "failed update did not release active playback");
        check(next.preparedListener == null && next.completionListener == null && next.errorListener == null,
                "failed update did not clear playback listeners");
        check(!autoPlayer.hasAudioFocus() && audio.activeFocusCount == 0,
                "failConfig did not abandon audio focus");
        autoPlayer.release();

        // 3. autoPlay=false prepares, then resume() is called -> must NOT start automatically.
        AudioManager manualAudio = new AudioManager();
        VideoPlayer manualPlayer = new VideoPlayer(
                new Context(manualAudio), appDir, new Handler(), localConfig, AndroidVideoFixture::record);
        manualPlayer.videoSurface().dispatchSurfaceCreated();
        MediaPlayer manualMedia = MediaPlayer.latest;
        manualMedia.dispatchPrepared(5000);
        check(VideoPlayer.STATE_READY.equals(manualPlayer.state()) && !manualMedia.playing && manualMedia.startCount == 0,
                "autoPlay=false started on prepare");
        manualPlayer.resume();
        check(VideoPlayer.STATE_READY.equals(manualPlayer.state()) && !manualMedia.playing && manualMedia.startCount == 0
                && !manualPlayer.hasAudioFocus() && manualAudio.focusRequests == 0,
                "resume() started a prepared autoPlay=false video");
        manualPlayer.suspend();
        manualPlayer.resume();
        check(VideoPlayer.STATE_READY.equals(manualPlayer.state()) && !manualMedia.playing && manualMedia.startCount == 0
                && !manualPlayer.hasAudioFocus() && manualAudio.focusRequests == 0,
                "second resume() started an autoPlay=false video");
        manualPlayer.release();
    }

    private static void testPlayPauseSeekFocusAndErrors(File appDir, JSONObject localConfig, JSONObject streamConfig) {
        Build.VERSION.SDK_INT = 34;
        AudioManager audio = new AudioManager();
        Context ctx = new Context(audio);
        Handler handler = new Handler();

        VideoPlayer player = new VideoPlayer(ctx, appDir, handler, localConfig, AndroidVideoFixture::record);
        player.resume();
        player.videoSurface().dispatchSurfaceCreated();
        MediaPlayer mp = MediaPlayer.latest;
        check(VideoPlayer.STATE_LOADING.equals(player.state()), "expected loading state, got " + player.state());
        check(new File(appDir, "clips/intro.mp4").toURI().toString().equals(mp.source.toString())
                && mp.display == player.videoSurface().getHolder(), "local file or playback surface was not set");
        check(!player.hasAudioFocus() && audio.focusRequests == 0, "loading should not request audio focus");

        // TalkBack descriptions come from posterLabel/title and toggle with control state.
        check("Opening frame".equals(player.videoSurface().getContentDescription()), "posterLabel description: " + player.videoSurface().getContentDescription());
        check("Play video".equals(player.playPauseButton().getContentDescription()), "play button description");
        check("Unmute video".equals(player.muteButton().getContentDescription()), "initial muted button description");
        check("Seek video".equals(player.seekBar().getContentDescription()), "seek bar description");

        // Prepare with duration 10_000 ms; initialPositionMillis (2500) is applied and clamped.
        mp.dispatchPrepared(10000);
        check(VideoPlayer.STATE_READY.equals(player.state()), "expected ready after prepare, got " + player.state());
        check(player.durationMillis() == 10000, "duration = " + player.durationMillis());
        check(player.positionMillis() == 2500 && mp.position == 2500, "initial seek = " + player.positionMillis());
        check(mp.leftVolume == 0f && mp.rightVolume == 0f, "muted config did not mute MediaPlayer");
        check(!mp.looping, "loop should default false");
        check(!player.hasAudioFocus() && audio.focusRequests == 0, "autoPlay=false must not acquire focus on prepare");

        // Denied audio focus prevents entering playing state.
        audio.grantFocus = false;
        player.playPauseButton().performClick();
        check(audio.focusRequests == 1 && !player.hasAudioFocus() && !mp.playing && VideoPlayer.STATE_READY.equals(player.state()),
                "denied audio focus must prevent playback");
        audio.grantFocus = true;

        // Play acquires transient audio focus (API 26+ AudioFocusRequest).
        player.playPauseButton().performClick();
        check(VideoPlayer.STATE_PLAYING.equals(player.state()) && mp.playing, "play failed");
        check(player.hasAudioFocus() && audio.api26Requests == 1 && audio.activeFocusCount == 1,
                "API 26+ transient audio focus not acquired");
        check("Pause video".equals(player.playPauseButton().getContentDescription()), "pause description after play");

        // Unmute updates volume and button TalkBack text.
        player.muteButton().performClick();
        check(!player.isMuted() && mp.leftVolume == 1f && mp.rightVolume == 1f
                && "Mute video".equals(player.muteButton().getContentDescription()), "unmute failed");

        // Bounded seek clamping via seekTo and SeekBar user drag.
        check(player.seekTo(-500) == 0 && mp.position == 0, "negative seek not clamped to 0");
        check(player.seekTo(25000) == 10000 && mp.position == 10000, "overflow seek not clamped to duration");
        player.seekBar().simulateUserSeek(4200);
        check(player.positionMillis() == 4200 && mp.position == 4200, "user SeekBar drag failed");

        // Same-source update during active playback must NOT reload, stop, or reset position.
        JSONObject sameSourceUpdated = new JSONObject(
                "{\"localPath\":\"clips/intro.mp4\",\"title\":\"Intro Clip Refreshed\",\"muted\":false,\"loop\":true,\"initialPositionMillis\":0}");
        player.update(sameSourceUpdated);
        check(VideoPlayer.STATE_PLAYING.equals(player.state()) && mp.playing,
                "same-source update disrupted active playback: " + player.state());
        check(MediaPlayer.latest == mp && mp.releaseCount == 0, "same-source update reloaded MediaPlayer");
        check(player.positionMillis() == 4200 && mp.position == 4200,
                "same-source update reset playback position: " + player.positionMillis());
        check(player.hasAudioFocus() && audio.activeFocusCount == 1,
                "same-source update dropped audio focus");
        check(!player.isMuted() && mp.leftVolume == 1f && mp.rightVolume == 1f && player.isLooping() && mp.looping,
                "same-source update did not apply live muted/loop changes");
        player.update(new JSONObject(
                "{\"localPath\":\"clips/intro.mp4\",\"title\":\"Intro Clip\",\"muted\":false,\"loop\":false,\"initialPositionMillis\":2500}"));
        check(MediaPlayer.latest == mp && mp.releaseCount == 0 && VideoPlayer.STATE_PLAYING.equals(player.state())
                && player.positionMillis() == 4200 && mp.position == 4200 && !player.isMuted() && !player.isLooping(),
                "second same-source update did not preserve live playback");

        // Progress tick runs while playing and advances seekBar.
        mp.position = 5000;
        handler.runPending();
        check(player.positionMillis() == 5000 && player.seekBar().progress == 5000, "progress tick did not advance");

        // Pause abandons audio focus immediately.
        player.playPauseButton().performClick();
        check(VideoPlayer.STATE_PAUSED.equals(player.state()) && !mp.playing, "pause failed");
        check(!player.hasAudioFocus() && audio.api26Abandons == 1 && audio.activeFocusCount == 0,
                "pause did not abandon audio focus");

        // External audio focus loss pauses and abandons focus for ALL three loss constants.
        for (int focusLoss : new int[]{
                AudioManager.AUDIOFOCUS_LOSS,
                AudioManager.AUDIOFOCUS_LOSS_TRANSIENT,
                AudioManager.AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK
        }) {
            player.play();
            check(VideoPlayer.STATE_PLAYING.equals(player.state()) && mp.playing
                    && player.hasAudioFocus() && audio.activeFocusCount == 1,
                    "re-play before audio focus loss " + focusLoss + " did not re-acquire focus");
            audio.dispatchFocusChange(focusLoss);
            check(VideoPlayer.STATE_PAUSED.equals(player.state()) && !mp.playing && !player.hasAudioFocus()
                    && audio.activeFocusCount == 0,
                    "audio focus loss " + focusLoss + " did not pause and abandon");
        }

        // Resume play, then Activity suspend (onPause / onStop / screen navigation) abandons focus.
        player.play();
        check(player.hasAudioFocus() && audio.activeFocusCount == 1, "play before suspend failed");
        player.suspend();
        check(VideoPlayer.STATE_PAUSED.equals(player.state()) && !mp.playing && !player.hasAudioFocus()
                && audio.activeFocusCount == 0, "suspend did not pause and abandon audio focus");

        // Completion transitions to ended and abandons focus immediately.
        player.resume();
        player.play();
        check(player.hasAudioFocus() && audio.activeFocusCount == 1, "play before completion failed");
        mp.dispatchCompletion();
        check(VideoPlayer.STATE_ENDED.equals(player.state()) && player.positionMillis() == 10000,
                "completion did not end playback");
        check(!player.hasAudioFocus() && audio.activeFocusCount == 0, "completion did not abandon audio focus");

        // Replay from ended seeks back to 0 and acquires focus.
        player.play();
        check(VideoPlayer.STATE_PLAYING.equals(player.state()) && mp.position == 0 && player.hasAudioFocus(),
                "replay from ended failed");

        // Stream swap + network error abandons focus and reports bounded errorCode without leaking URL.
        player.update(streamConfig);
        check(!player.hasAudioFocus() && audio.activeFocusCount == 0, "source swap did not abandon focus");
        MediaPlayer streamMp = MediaPlayer.latest;
        check(VideoPlayer.STATE_LOADING.equals(player.state()) && mp.releaseCount == 1 && streamMp != mp
                && "https://media.example.com/live/demo.mp4".equals(streamMp.source.toString()),
                "media player did not open stream URL");
        streamMp.dispatchPrepared(0);
        check(VideoPlayer.STATE_READY.equals(player.state()) && player.durationMillis() == 0,
                "unknown stream duration should be 0");
        player.play();
        check(player.hasAudioFocus() && audio.activeFocusCount == 1, "stream play focus failed");
        streamMp.dispatchError(1, MediaPlayer.MEDIA_ERROR_IO);
        check(VideoPlayer.STATE_ERROR.equals(player.state()) && VideoPlayer.ERROR_NETWORK.equals(player.errorCode()),
                "stream IO error did not map to network: " + player.playbackEvent());
        check(!player.hasAudioFocus() && audio.activeFocusCount == 0, "error did not abandon audio focus");

        // Error mapping matrix.
        check(VideoPlayer.ERROR_UNSUPPORTED.equals(VideoPlayer.mapErrorCode(1, MediaPlayer.MEDIA_ERROR_UNSUPPORTED, true)), "unsupported map");
        check(VideoPlayer.ERROR_DECODE.equals(VideoPlayer.mapErrorCode(1, MediaPlayer.MEDIA_ERROR_MALFORMED, false)), "decode map");
        check(VideoPlayer.ERROR_UNAVAILABLE.equals(VideoPlayer.mapErrorCode(1, MediaPlayer.MEDIA_ERROR_IO, false)), "local IO map");
        check(VideoPlayer.ERROR_NETWORK.equals(VideoPlayer.mapErrorCode(1, MediaPlayer.MEDIA_ERROR_TIMED_OUT, true)), "stream timeout map");
        check(VideoPlayer.ERROR_UNAVAILABLE.equals(VideoPlayer.mapErrorCode(MediaPlayer.MEDIA_ERROR_SERVER_DIED, 0, true)), "server died map");
        check(VideoPlayer.ERROR_FAILED.equals(VideoPlayer.mapErrorCode(1, -999, true)), "fallback failed map");

        player.release();
    }

    private static void testPrepareAndPauseFocus(File appDir, JSONObject localConfig) {
        for (int sdk : new int[]{24, 25, 26, 34}) {
            Build.VERSION.SDK_INT = sdk;
            AudioManager audio = new AudioManager();
            VideoPlayer player = new VideoPlayer(new Context(audio), appDir, new Handler(), localConfig);
            player.resume();
            player.videoSurface().dispatchSurfaceCreated();
            MediaPlayer mp = MediaPlayer.latest;
            check(mp.preparing && audio.focusRequests == 0 && audio.activeFocusCount == 0,
                    "opening a source requested audio focus on API " + sdk);
            mp.dispatchPrepared(5000);
            check(audio.focusRequests == 0 && audio.activeFocusCount == 0 && !mp.playing,
                    "preparing a manual video took focus on API " + sdk);
            player.play();
            check(mp.playing && audio.focusRequests == 1 && audio.activeFocusCount == 1
                    && audio.legacyRequests == (sdk < 26 ? 1 : 0) && audio.api26Requests == (sdk >= 26 ? 1 : 0),
                    "play did not acquire exactly one focus request on API " + sdk);
            player.pause();
            check(!mp.playing && !player.hasAudioFocus() && audio.activeFocusCount == 0,
                    "pause left audio focus held on API " + sdk);
            mp.failStart = true;
            player.play();
            check(VideoPlayer.STATE_ERROR.equals(player.state()) && mp.releaseCount == 1 && audio.activeFocusCount == 0,
                    "failed playback start left audio focus or media held on API " + sdk);
            player.release();
        }
        Build.VERSION.SDK_INT = 34;
    }

    private static void testLateCompletionAndSurfaceRecreation(File appDir, JSONObject autoPlayConfig) {
        AudioManager audio = new AudioManager();
        VideoPlayer player = new VideoPlayer(new Context(audio), appDir, new Handler(), autoPlayConfig);
        player.videoSurface().dispatchSurfaceCreated();
        MediaPlayer first = MediaPlayer.latest;
        first.dispatchPrepared(5000);
        player.playPauseButton().performClick();
        check(first.startCount == 0 && audio.focusRequests == 0, "hidden Play button started playback");

        // A completion handled in the foreground can restart a looping source.
        player.resume();
        first.dispatchCompletion();
        check(first.looping && first.playing && first.startCount == 2 && audio.focusRequests == 1,
                "visible loop completion did not restart playback with the existing focus");

        JSONObject nonLoopingConfig = new JSONObject(autoPlayConfig.toString());
        nonLoopingConfig.put("loop", false);
        player.update(nonLoopingConfig);
        first.position = 1900;
        MediaPlayer.OnCompletionListener pendingCompletion = first.completionListener;
        player.suspend();
        player.update(autoPlayConfig);
        pendingCompletion.onCompletion(first);
        check(first.looping && VideoPlayer.STATE_PAUSED.equals(player.state()) && player.positionMillis() == 1900
                && !first.playing && first.startCount == 2 && audio.focusRequests == 1 && audio.activeFocusCount == 0,
                "late loop completion changed paused playback or took audio focus");

        MediaPlayer.OnPreparedListener stalePrepared = first.preparedListener;
        player.videoSurface().dispatchSurfaceDestroyed();
        check(first.releaseCount == 1, "destroying the surface did not release its media player");
        player.muteButton().performClick();
        player.videoSurface().dispatchSurfaceCreated();
        MediaPlayer recreated = MediaPlayer.latest;
        stalePrepared.onPrepared(first);
        player.resume();
        recreated.dispatchPrepared(5000);
        check(recreated != first && recreated.position == 1900 && !recreated.playing
                && recreated.leftVolume == 0f && audio.activeFocusCount == 0,
                "surface recreation lost playback position or mute, or restarted playback");
        player.play();
        check(recreated.playing && audio.activeFocusCount == 1, "visible Play did not start recreated media");

        player.release();
    }

    private static void testMuteAcrossRefresh(
            File appDir, JSONObject initialConfig, JSONObject refreshedConfig, JSONObject mutedConfig) {
        VideoPlayer player = new VideoPlayer(new Context(new AudioManager()), appDir, new Handler(), initialConfig);
        player.resume();
        player.videoSurface().dispatchSurfaceCreated();
        MediaPlayer mp = MediaPlayer.latest;
        mp.dispatchPrepared(5000);
        player.play();
        check(!player.isMuted() && mp.leftVolume == 1f, "the initial model should start unmuted");

        player.muteButton().performClick();
        player.update(refreshedConfig);
        check(player.isMuted() && mp.leftVolume == 0f && mp.rightVolume == 0f && mp.playing
                && "Unmute video".equals(player.muteButton().getContentDescription()),
                "unchanged render-media reply undid the user's mute toggle");

        player.muteButton().performClick();
        player.update(mutedConfig);
        check(player.isMuted() && mp.leftVolume == 0f && mp.rightVolume == 0f && mp.playing,
                "explicit mute change in render-media reply did not apply");

        player.muteButton().performClick();
        player.update(mutedConfig);
        check(!player.isMuted() && mp.leftVolume == 1f && mp.rightVolume == 1f && MediaPlayer.latest == mp,
                "unchanged muted model undid the user's unmute toggle");
        player.release();
    }

    private static void testSourceSwapAndReleaseCallbackFencing(File appDir, JSONObject localConfig, JSONObject streamConfig) {
        Build.VERSION.SDK_INT = 34;
        AudioManager audio = new AudioManager();
        Context ctx = new Context(audio);
        Handler handler = new Handler();

        VideoPlayer player = new VideoPlayer(ctx, appDir, handler, localConfig, AndroidVideoFixture::record);
        player.resume();
        player.videoSurface().dispatchSurfaceCreated();
        MediaPlayer oldMedia = MediaPlayer.latest;
        MediaPlayer.OnPreparedListener oldPrepared = oldMedia.preparedListener;
        MediaPlayer.OnCompletionListener oldCompletion = oldMedia.completionListener;
        MediaPlayer.OnErrorListener oldError = oldMedia.errorListener;
        check(oldPrepared != null && oldCompletion != null && oldError != null, "listeners not installed");

        // Swap to stream source.
        player.update(streamConfig);
        int eventsBeforeLate = emittedEvents.size();

        // Fire ALL stale listeners from the swapped-out source -> must be completely ignored!
        oldPrepared.onPrepared(oldMedia);
        oldCompletion.onCompletion(oldMedia);
        oldError.onError(oldMedia, 1, MediaPlayer.MEDIA_ERROR_MALFORMED);
        check(VideoPlayer.STATE_LOADING.equals(player.state()) && player.durationMillis() == 0
                && emittedEvents.size() == eventsBeforeLate && !player.hasAudioFocus(),
                "stale listeners after source swap mutated player state");

        // Prepare and start the active stream source, capture its listeners, then release.
        MediaPlayer streamMp = MediaPlayer.latest;
        MediaPlayer.OnPreparedListener activePrepared = streamMp.preparedListener;
        MediaPlayer.OnCompletionListener activeCompletion = streamMp.completionListener;
        MediaPlayer.OnErrorListener activeError = streamMp.errorListener;
        streamMp.dispatchPrepared(8000);
        player.play();
        check(VideoPlayer.STATE_PLAYING.equals(player.state()) && player.hasAudioFocus(),
                "active stream did not start before release");

        player.release();
        player.release();
        check(player.isReleased() && VideoPlayer.STATE_IDLE.equals(player.state())
                && !player.hasAudioFocus() && audio.activeFocusCount == 0
                && streamMp.releaseCount == 1,
                "release was not deterministic or idempotent");

        // Fire ALL captured listeners AFTER release -> must be completely ignored!
        int eventsAfterRelease = emittedEvents.size();
        activePrepared.onPrepared(streamMp);
        activeCompletion.onCompletion(streamMp);
        activeError.onError(streamMp, 1, MediaPlayer.MEDIA_ERROR_IO);
        player.play();
        player.seekTo(1000);
        player.update(localConfig);
        check(VideoPlayer.STATE_IDLE.equals(player.state()) && !player.hasAudioFocus()
                && audio.activeFocusCount == 0 && emittedEvents.size() == eventsAfterRelease,
                "post-release callbacks or calls mutated released player");
    }

    private static void testPictureInPictureBehavior(File appDir) {
        // 1. Availability gating: requires opt-in + API 26+ + PackageManager.FEATURE_PICTURE_IN_PICTURE.
        Context ctx = new Context(new AudioManager());
        Build.VERSION.SDK_INT = 25;
        ctx.packageManager.pictureInPictureSupported = true;
        check(!VideoPlayer.supportsPictureInPicture(ctx, true), "API 25 must not support PiP");
        check(!VideoPlayer.operations(ctx, true).contains(VideoPlayer.PICTURE_IN_PICTURE), "API 25 must omit picture-in-picture op");

        Build.VERSION.SDK_INT = 26;
        check(!VideoPlayer.supportsPictureInPicture(ctx, false), "opt-in=false must not support PiP");
        check(!VideoPlayer.operations(ctx, false).contains(VideoPlayer.PICTURE_IN_PICTURE), "opt-in=false must omit picture-in-picture op");

        ctx.packageManager.pictureInPictureSupported = false;
        check(!VideoPlayer.supportsPictureInPicture(ctx, true), "missing system feature must not support PiP");
        check(!VideoPlayer.operations(ctx, true).contains(VideoPlayer.PICTURE_IN_PICTURE), "missing feature must omit picture-in-picture op");

        ctx.packageManager.pictureInPictureSupported = true;
        check(VideoPlayer.supportsPictureInPicture(ctx, true), "API 26 + opt-in + feature should support PiP");
        check(VideoPlayer.operations(ctx, true).equals(List.of("play-local", "play-stream", "seek", "picture-in-picture")),
                "unexpected PiP operations: " + VideoPlayer.operations(ctx, true));
        Build.VERSION.SDK_INT = 34;

        // 2. Aspect-ratio clamping stays strictly within Android's [100/239, 239/100] bounds.
        int[][] cases = new int[][]{
                {0, 0, 16, 9},
                {-640, 360, 16, 9},
                {1920, 0, 16, 9},
                {1920, 1080, 16, 9},
                {1080, 1920, 9, 16},
                {4000, 1000, 239, 100},
                {100, 500, 100, 239},
                {239, 100, 239, 100},
                {100, 239, 100, 239},
                {Integer.MAX_VALUE, 1, 239, 100},
                {1, Integer.MAX_VALUE, 100, 239},
        };
        for (int[] tc : cases) {
            int[] got = VideoPlayer.clampAspectRatio(tc[0], tc[1]);
            check(got[0] == tc[2] && got[1] == tc[3],
                    "clampAspectRatio(" + tc[0] + "," + tc[1] + ") = " + got[0] + "/" + got[1] + ", want " + tc[2] + "/" + tc[3]);
            PictureInPictureParams params = VideoPlayer.Api26.buildPictureInPictureParams(tc[0], tc[1]);
            check(params.aspectRatio.getNumerator() == tc[2] && params.aspectRatio.getDenominator() == tc[3],
                    "PictureInPictureParams aspect ratio mismatch for " + tc[0] + "x" + tc[1]);
        }

        // 3. PiP button gating, chrome hide/restore, PlaybackEvent wire emission, exception safety & owner cleanup.
        AudioManager audio = new AudioManager();
        Activity activity = new Activity(audio);
        final boolean[] hostSupported = new boolean[]{true};
        final VideoPlayer[] owner = new VideoPlayer[1];
        final int[] clearedCount = new int[1];
        VideoPlayer.PictureInPictureHost host = new VideoPlayer.PictureInPictureHost() {
            @Override public boolean isPictureInPictureSupported() { return hostSupported[0]; }
            @Override public boolean enterPictureInPicture(VideoPlayer p, int w, int h) {
                owner[0] = p;
                return VideoPlayer.Api26.enterPictureInPicture(activity, w, h);
            }
            @Override public void clearPictureInPictureOwner(VideoPlayer p) {
                if (owner[0] == p) {
                    owner[0] = null;
                    clearedCount[0]++;
                }
            }
        };

        JSONObject pipEnabledConfig = new JSONObject(
                "{\"localPath\":\"clips/intro.mp4\",\"title\":\"PiP Clip\",\"allowPictureInPicture\":true}");
        VideoPlayer player = new VideoPlayer(activity, appDir, new Handler(), pipEnabledConfig, AndroidVideoFixture::record, host);
        check("Picture-in-picture".equals(player.pictureInPictureButton().text)
                && "Enter picture-in-picture".equals(player.pictureInPictureButton().getContentDescription()),
                "PiP button accessible label mismatch");
        check(player.pictureInPictureButton().visibility == View.GONE && !player.pictureInPictureButton().enabled,
                "PiP button must be hidden while loading");

        player.resume();
        player.videoSurface().dispatchSurfaceCreated();
        MediaPlayer mp = MediaPlayer.latest;
        mp.dispatchPrepared(10000);
        check(player.pictureInPictureButton().visibility == View.VISIBLE && player.pictureInPictureButton().enabled,
                "PiP button must be visible and enabled in ready state");

        player.play();
        check(player.pictureInPictureButton().visibility == View.VISIBLE && player.pictureInPictureButton().enabled,
                "PiP button must be visible in playing state");

        // Exception safety: IllegalStateException from Activity.enterPictureInPictureMode must not crash.
        activity.enterPipException = new IllegalStateException("PiP rejected");
        check(!player.enterPictureInPicture(), "IllegalStateException must return false cleanly");
        activity.enterPipException = null;

        // Click enters PiP and hides player chrome cleanly.
        player.pictureInPictureButton().performClick();
        check(activity.enterPipCalls == 2 && activity.pipMode && owner[0] == player, "PiP click did not invoke enterPictureInPictureMode");
        player.setPictureInPictureMode(true);
        check(player.isInPictureInPictureMode()
                && player.titleView().visibility == View.GONE
                && player.controlsBar().visibility == View.GONE
                && player.seekBar().visibility == View.GONE
                && player.statusView().visibility == View.GONE,
                "entering PiP did not hide player chrome");
        check(player.playbackEvent().optBoolean("pictureInPicture", false),
                "playbackEvent missing pictureInPicture=true during PiP");

        // Same-source refresh during PiP keeps chrome hidden.
        player.update(new JSONObject(
                "{\"localPath\":\"clips/intro.mp4\",\"title\":\"PiP Clip Updated\",\"allowPictureInPicture\":true}"));
        check(player.titleView().visibility == View.GONE && player.controlsBar().visibility == View.GONE,
                "refresh during PiP re-showed chrome");

        // Exiting PiP restores chrome and emits pictureInPicture=false.
        player.setPictureInPictureMode(false);
        check(!player.isInPictureInPictureMode()
                && player.titleView().visibility == View.VISIBLE
                && player.controlsBar().visibility == View.VISIBLE
                && player.seekBar().visibility == View.VISIBLE
                && player.pictureInPictureButton().visibility == View.VISIBLE,
                "exiting PiP did not restore chrome");
        check(!player.playbackEvent().optBoolean("pictureInPicture", true),
                "playbackEvent did not reset pictureInPicture=false after exit");

        // Completion (ended state) hides PiP button; seeking back to paused restores it.
        mp.dispatchCompletion();
        check(VideoPlayer.STATE_ENDED.equals(player.state()) && player.pictureInPictureButton().visibility == View.GONE,
                "PiP button must hide in ended state");
        player.seekTo(2000);
        check(VideoPlayer.STATE_PAUSED.equals(player.state()) && player.pictureInPictureButton().visibility == View.VISIBLE,
                "PiP button must show in paused state");

        // Disabling allowPictureInPicture hides PiP button and clears owner.
        player.update(new JSONObject(
                "{\"localPath\":\"clips/intro.mp4\",\"title\":\"Inline Clip\",\"allowPictureInPicture\":false}"));
        check(player.pictureInPictureButton().visibility == View.GONE && owner[0] == null && clearedCount[0] == 1,
                "disabling allowPictureInPicture did not hide button and clear PiP owner");

        // Re-enable PiP, enter, then release -> emits pictureInPicture=false and clears owner.
        player.update(pipEnabledConfig);
        player.play();
        player.pictureInPictureButton().performClick();
        player.setPictureInPictureMode(true);
        player.release();
        check(owner[0] == null && clearedCount[0] == 2 && !player.canEnterPictureInPicture()
                && !player.enterPictureInPicture() && player.pictureInPictureButton().visibility == View.GONE,
                "release did not clear PiP owner or prevent PiP re-entry");
    }

    private static void record(JSONObject event) {
        emittedEvents.add(event.toString());
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}
