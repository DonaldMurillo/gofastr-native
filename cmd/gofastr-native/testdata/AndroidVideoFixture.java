package dev.gofastr.nativeui;

import android.content.Context;
import android.media.AudioManager;
import android.media.MediaPlayer;
import android.os.Build;
import android.os.Handler;
import android.widget.SeekBar;
import android.widget.VideoView;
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
        File appDir = new File(args[0]);
        File eventsOut = new File(args[1]);
        boolean symlinkTested = "symlink".equals(args[2]);
        JSONObject localConfig = new JSONObject(args[3]);
        JSONObject streamConfig = new JSONObject(args[4]);
        JSONObject autoPlayConfig = new JSONObject(args[5]);

        testLocalSandbox(appDir, symlinkTested);
        testStreamURLEnforcement();
        testForegroundOnlyAutoPlayAndFailConfigStop(appDir, localConfig, autoPlayConfig);
        testPlayPauseSeekFocusAndErrors(appDir, localConfig, streamConfig);
        testLegacyApi24AudioFocus(appDir, autoPlayConfig);
        testSourceSwapAndReleaseCallbackFencing(appDir, localConfig, streamConfig);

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
            Context ctx = new Context(new AudioManager());
            VideoPlayer player = new VideoPlayer(ctx, appDir, new Handler(),
                    new JSONObject("{\"localPath\":\"clips/escape.mp4\"}"), AndroidVideoFixture::record);
            check(VideoPlayer.STATE_ERROR.equals(player.state())
                    && VideoPlayer.ERROR_UNSUPPORTED.equals(player.errorCode()),
                    "symlink escape did not fail with unsupported error: " + player.playbackEvent());
            check(player.videoView().lastPath == null && player.videoView().lastUri == null,
                    "symlink escape passed path to VideoView");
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
        VideoView vv = autoPlayer.videoView();
        vv.dispatchPrepared(new MediaPlayer(6000));
        check(VideoPlayer.STATE_READY.equals(autoPlayer.state()) && !vv.playing && vv.startCount == 0
                && !autoPlayer.hasAudioFocus() && audio.focusRequests == 0,
                "autoPlay=true must not start playback while visible==false");

        // Becoming visible via resume() starts playback.
        autoPlayer.resume();
        check(VideoPlayer.STATE_PLAYING.equals(autoPlayer.state()) && vv.playing && vv.startCount == 1
                && autoPlayer.hasAudioFocus() && audio.activeFocusCount == 1,
                "resume() did not start prepared autoPlay=true video");

        // After suspend() (visible==false), a newly prepared autoPlay=true source must wait for resume().
        autoPlayer.suspend();
        check(VideoPlayer.STATE_PAUSED.equals(autoPlayer.state()) && !vv.playing && !autoPlayer.hasAudioFocus(),
                "suspend() did not pause active autoPlay video");
        autoPlayer.update(new JSONObject("{\"localPath\":\"clips/intro.mp4\",\"autoPlay\":true}"));
        vv.dispatchPrepared(new MediaPlayer(7000));
        check(VideoPlayer.STATE_READY.equals(autoPlayer.state()) && !vv.playing && vv.startCount == 1
                && !autoPlayer.hasAudioFocus() && audio.activeFocusCount == 0,
                "autoPlay=true prepared while suspended must not start before resume()");
        autoPlayer.resume();
        check(VideoPlayer.STATE_PLAYING.equals(autoPlayer.state()) && vv.playing && vv.startCount == 2
                && autoPlayer.hasAudioFocus() && audio.activeFocusCount == 1,
                "resume() after suspended prepare did not start playback");

        // 2. Updating a playing video to a missing local file fails via failConfig -> must stopPlayback and clear listeners.
        int stopsBefore = vv.stopCount;
        autoPlayer.update(new JSONObject("{\"localPath\":\"clips/missing-on-disk.mp4\"}"));
        check(VideoPlayer.STATE_ERROR.equals(autoPlayer.state())
                && VideoPlayer.ERROR_UNAVAILABLE.equals(autoPlayer.errorCode()),
                "missing local file update did not transition to unavailable error: " + autoPlayer.playbackEvent());
        check(vv.stopCount == stopsBefore + 1 && !vv.playing,
                "failConfig did not stop the previous VideoView playback");
        check(vv.preparedListener == null && vv.completionListener == null && vv.errorListener == null,
                "failConfig did not clear VideoView listeners");
        check(!autoPlayer.hasAudioFocus() && audio.activeFocusCount == 0,
                "failConfig did not abandon audio focus");
        autoPlayer.release();

        // 3. autoPlay=false prepares, then resume() is called -> must NOT start automatically.
        AudioManager manualAudio = new AudioManager();
        VideoPlayer manualPlayer = new VideoPlayer(
                new Context(manualAudio), appDir, new Handler(), localConfig, AndroidVideoFixture::record);
        VideoView manualView = manualPlayer.videoView();
        manualView.dispatchPrepared(new MediaPlayer(5000));
        check(VideoPlayer.STATE_READY.equals(manualPlayer.state()) && !manualView.playing && manualView.startCount == 0,
                "autoPlay=false started on prepare");
        manualPlayer.resume();
        check(VideoPlayer.STATE_READY.equals(manualPlayer.state()) && !manualView.playing && manualView.startCount == 0
                && !manualPlayer.hasAudioFocus() && manualAudio.focusRequests == 0,
                "resume() started a prepared autoPlay=false video");
        manualPlayer.suspend();
        manualPlayer.resume();
        check(VideoPlayer.STATE_READY.equals(manualPlayer.state()) && !manualView.playing && manualView.startCount == 0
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
        VideoView vv = player.videoView();
        check(VideoPlayer.STATE_LOADING.equals(player.state()), "expected loading state, got " + player.state());
        check(vv.lastPath != null && vv.lastPath.endsWith("intro.mp4"), "expected canonical local path: " + vv.lastPath);
        check(!player.hasAudioFocus() && audio.focusRequests == 0, "loading should not request audio focus");

        // TalkBack descriptions come from posterLabel/title and toggle with control state.
        check("Opening frame".equals(vv.getContentDescription()), "posterLabel description: " + vv.getContentDescription());
        check("Play video".equals(player.playPauseButton().getContentDescription()), "play button description");
        check("Unmute video".equals(player.muteButton().getContentDescription()), "initial muted button description");
        check("Seek video".equals(player.seekBar().getContentDescription()), "seek bar description");

        // Prepare with duration 10_000 ms; initialPositionMillis (2500) is applied and clamped.
        MediaPlayer mp = new MediaPlayer(10000);
        vv.dispatchPrepared(mp);
        check(VideoPlayer.STATE_READY.equals(player.state()), "expected ready after prepare, got " + player.state());
        check(player.durationMillis() == 10000, "duration = " + player.durationMillis());
        check(player.positionMillis() == 2500 && vv.position == 2500, "initial seek = " + player.positionMillis());
        check(mp.leftVolume == 0f && mp.rightVolume == 0f, "muted config did not mute MediaPlayer");
        check(!mp.looping, "loop should default false");
        check(!player.hasAudioFocus() && audio.focusRequests == 0, "autoPlay=false must not acquire focus on prepare");

        // Denied audio focus prevents entering playing state.
        audio.grantFocus = false;
        player.playPauseButton().performClick();
        check(audio.focusRequests == 1 && !player.hasAudioFocus() && !vv.playing && VideoPlayer.STATE_READY.equals(player.state()),
                "denied audio focus must prevent playback");
        audio.grantFocus = true;

        // Play acquires transient audio focus (API 26+ AudioFocusRequest).
        player.playPauseButton().performClick();
        check(VideoPlayer.STATE_PLAYING.equals(player.state()) && vv.playing, "play failed");
        check(player.hasAudioFocus() && audio.api26Requests == 1 && audio.activeFocusCount == 1,
                "API 26+ transient audio focus not acquired");
        check("Pause video".equals(player.playPauseButton().getContentDescription()), "pause description after play");

        // Unmute updates volume and button TalkBack text.
        player.muteButton().performClick();
        check(!player.isMuted() && mp.leftVolume == 1f && mp.rightVolume == 1f
                && "Mute video".equals(player.muteButton().getContentDescription()), "unmute failed");

        // Bounded seek clamping via seekTo and SeekBar user drag.
        check(player.seekTo(-500) == 0 && vv.position == 0, "negative seek not clamped to 0");
        check(player.seekTo(25000) == 10000 && vv.position == 10000, "overflow seek not clamped to duration");
        player.seekBar().simulateUserSeek(4200);
        check(player.positionMillis() == 4200 && vv.position == 4200, "user SeekBar drag failed");

        // Same-source update during active playback must NOT reload, stop, or reset position.
        int pathCountBefore = vv.setPathCount;
        int stopCountBefore = vv.stopCount;
        MediaPlayer.OnPreparedListener preparedBefore = vv.preparedListener;
        JSONObject sameSourceUpdated = new JSONObject(
                "{\"localPath\":\"clips/intro.mp4\",\"title\":\"Intro Clip Refreshed\",\"muted\":true,\"loop\":true,\"initialPositionMillis\":0}");
        player.update(sameSourceUpdated);
        check(VideoPlayer.STATE_PLAYING.equals(player.state()) && vv.playing,
                "same-source update disrupted active playback: " + player.state());
        check(vv.setPathCount == pathCountBefore && vv.stopCount == stopCountBefore && vv.preparedListener == preparedBefore,
                "same-source update reloaded VideoView instead of taking the shortcut");
        check(player.positionMillis() == 4200 && vv.position == 4200,
                "same-source update reset playback position: " + player.positionMillis());
        check(player.hasAudioFocus() && audio.activeFocusCount == 1,
                "same-source update dropped audio focus");
        check(player.isMuted() && mp.leftVolume == 0f && mp.rightVolume == 0f && player.isLooping() && mp.looping,
                "same-source update did not apply live muted/loop changes");
        player.update(new JSONObject(
                "{\"localPath\":\"clips/intro.mp4\",\"title\":\"Intro Clip\",\"muted\":false,\"loop\":false,\"initialPositionMillis\":2500}"));
        check(vv.setPathCount == pathCountBefore && VideoPlayer.STATE_PLAYING.equals(player.state())
                && player.positionMillis() == 4200 && vv.position == 4200 && !player.isMuted() && !player.isLooping(),
                "second same-source update did not preserve live playback");

        // Progress tick runs while playing and advances seekBar.
        vv.position = 5000;
        handler.runPending();
        check(player.positionMillis() == 5000 && player.seekBar().progress == 5000, "progress tick did not advance");

        // Pause abandons audio focus immediately.
        player.playPauseButton().performClick();
        check(VideoPlayer.STATE_PAUSED.equals(player.state()) && !vv.playing, "pause failed");
        check(!player.hasAudioFocus() && audio.api26Abandons == 1 && audio.activeFocusCount == 0,
                "pause did not abandon audio focus");

        // External audio focus loss pauses and abandons focus for ALL three loss constants.
        for (int focusLoss : new int[]{
                AudioManager.AUDIOFOCUS_LOSS,
                AudioManager.AUDIOFOCUS_LOSS_TRANSIENT,
                AudioManager.AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK
        }) {
            player.play();
            check(VideoPlayer.STATE_PLAYING.equals(player.state()) && vv.playing
                    && player.hasAudioFocus() && audio.activeFocusCount == 1,
                    "re-play before audio focus loss " + focusLoss + " did not re-acquire focus");
            audio.dispatchFocusChange(focusLoss);
            check(VideoPlayer.STATE_PAUSED.equals(player.state()) && !vv.playing && !player.hasAudioFocus()
                    && audio.activeFocusCount == 0,
                    "audio focus loss " + focusLoss + " did not pause and abandon");
        }

        // Resume play, then Activity suspend (onPause / onStop / screen navigation) abandons focus.
        player.play();
        check(player.hasAudioFocus() && audio.activeFocusCount == 1, "play before suspend failed");
        player.suspend();
        check(VideoPlayer.STATE_PAUSED.equals(player.state()) && !vv.playing && !player.hasAudioFocus()
                && audio.activeFocusCount == 0, "suspend did not pause and abandon audio focus");

        // Resume play, then completion transitions to ended and abandons focus immediately.
        player.play();
        check(player.hasAudioFocus() && audio.activeFocusCount == 1, "play before completion failed");
        vv.dispatchCompletion(mp);
        check(VideoPlayer.STATE_ENDED.equals(player.state()) && player.positionMillis() == 10000,
                "completion did not end playback");
        check(!player.hasAudioFocus() && audio.activeFocusCount == 0, "completion did not abandon audio focus");

        // Replay from ended seeks back to 0 and acquires focus.
        player.play();
        check(VideoPlayer.STATE_PLAYING.equals(player.state()) && vv.position == 0 && player.hasAudioFocus(),
                "replay from ended failed");

        // Stream swap + network error abandons focus and reports bounded errorCode without leaking URL.
        player.update(streamConfig);
        check(!player.hasAudioFocus() && audio.activeFocusCount == 0, "source swap did not abandon focus");
        check(VideoPlayer.STATE_LOADING.equals(player.state()) && vv.lastUri != null
                && "https://media.example.com/live/demo.mp4".equals(vv.lastUri.toString()),
                "stream URL not passed to VideoView");
        MediaPlayer streamMp = new MediaPlayer(0); // unknown duration
        vv.dispatchPrepared(streamMp);
        check(VideoPlayer.STATE_READY.equals(player.state()) && player.durationMillis() == 0,
                "unknown stream duration should be 0");
        player.play();
        check(player.hasAudioFocus() && audio.activeFocusCount == 1, "stream play focus failed");
        vv.dispatchError(streamMp, 1, MediaPlayer.MEDIA_ERROR_IO);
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

    private static void testLegacyApi24AudioFocus(File appDir, JSONObject autoPlayConfig) {
        Build.VERSION.SDK_INT = 24;
        AudioManager audio = new AudioManager();
        Context ctx = new Context(audio);
        Handler handler = new Handler();

        VideoPlayer player = new VideoPlayer(ctx, appDir, handler, autoPlayConfig, AndroidVideoFixture::record);
        player.resume();
        MediaPlayer mp = new MediaPlayer(5000);
        player.videoView().dispatchPrepared(mp);
        check(VideoPlayer.STATE_PLAYING.equals(player.state()) && player.hasAudioFocus(),
                "autoPlay on visible player did not start playback");
        check(audio.legacyRequests == 1 && audio.api26Requests == 0 && audio.activeFocusCount == 1,
                "API 24 should use legacy AudioManager focus API");
        check(mp.looping, "loop=true should set MediaPlayer looping");

        player.release();
        check(!player.hasAudioFocus() && audio.legacyAbandons == 1 && audio.activeFocusCount == 0,
                "API 24 release did not abandon legacy audio focus");
        Build.VERSION.SDK_INT = 34;
    }

    private static void testSourceSwapAndReleaseCallbackFencing(File appDir, JSONObject localConfig, JSONObject streamConfig) {
        Build.VERSION.SDK_INT = 34;
        AudioManager audio = new AudioManager();
        Context ctx = new Context(audio);
        Handler handler = new Handler();

        VideoPlayer player = new VideoPlayer(ctx, appDir, handler, localConfig, AndroidVideoFixture::record);
        VideoView vv = player.videoView();
        // Capture old listeners BEFORE source swap.
        MediaPlayer.OnPreparedListener oldPrepared = vv.preparedListener;
        MediaPlayer.OnCompletionListener oldCompletion = vv.completionListener;
        MediaPlayer.OnErrorListener oldError = vv.errorListener;
        check(oldPrepared != null && oldCompletion != null && oldError != null, "listeners not installed");

        // Swap to stream source.
        player.update(streamConfig);
        int eventsBeforeLate = emittedEvents.size();

        // Fire ALL stale listeners from the swapped-out source -> must be completely ignored!
        oldPrepared.onPrepared(new MediaPlayer(99999));
        oldCompletion.onCompletion(new MediaPlayer(99999));
        oldError.onError(new MediaPlayer(99999), 1, MediaPlayer.MEDIA_ERROR_MALFORMED);
        check(VideoPlayer.STATE_LOADING.equals(player.state()) && player.durationMillis() == 0
                && emittedEvents.size() == eventsBeforeLate && !player.hasAudioFocus(),
                "stale listeners after source swap mutated player state");

        // Prepare and start the active stream source, capture its listeners, then release.
        MediaPlayer.OnPreparedListener activePrepared = vv.preparedListener;
        MediaPlayer.OnCompletionListener activeCompletion = vv.completionListener;
        MediaPlayer.OnErrorListener activeError = vv.errorListener;
        MediaPlayer streamMp = new MediaPlayer(8000);
        activePrepared.onPrepared(streamMp);
        player.play();
        check(VideoPlayer.STATE_PLAYING.equals(player.state()) && player.hasAudioFocus(),
                "active stream did not start before release");

        int stopCountBefore = vv.stopCount;
        player.release();
        player.release(); // Must be idempotent!
        check(player.isReleased() && VideoPlayer.STATE_IDLE.equals(player.state())
                && !player.hasAudioFocus() && audio.activeFocusCount == 0
                && vv.stopCount == stopCountBefore + 1,
                "release was not deterministic or idempotent");

        // Fire ALL captured listeners AFTER release -> must be completely ignored!
        int eventsAfterRelease = emittedEvents.size();
        activePrepared.onPrepared(new MediaPlayer(12345));
        activeCompletion.onCompletion(streamMp);
        activeError.onError(streamMp, 1, MediaPlayer.MEDIA_ERROR_IO);
        player.play();
        player.seekTo(1000);
        player.update(localConfig);
        check(VideoPlayer.STATE_IDLE.equals(player.state()) && !player.hasAudioFocus()
                && audio.activeFocusCount == 0 && emittedEvents.size() == eventsAfterRelease,
                "post-release callbacks or calls mutated released player");
    }

    private static void record(JSONObject event) {
        emittedEvents.add(event.toString());
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}
