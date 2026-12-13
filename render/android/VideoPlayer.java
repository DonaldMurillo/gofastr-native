package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.PictureInPictureParams;
import android.content.Context;
import android.content.pm.PackageManager;
import android.media.AudioAttributes;
import android.media.AudioFocusRequest;
import android.media.AudioManager;
import android.media.MediaPlayer;
import android.net.Uri;
import android.os.Build;
import android.os.Handler;
import android.util.Rational;
import android.view.Gravity;
import android.view.SurfaceHolder;
import android.view.SurfaceView;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.SeekBar;
import android.widget.TextView;
import java.io.File;
import java.io.IOException;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;
import java.util.List;
import java.util.Locale;
import java.util.function.Consumer;
import org.json.JSONObject;

/**
 * Bounded foreground video player backed by standard Android SDK views and
 * MediaPlayer and SurfaceView, with strict source validation, transient
 * audio focus, TalkBack descriptions, and deterministic fenced release.
 */
final class VideoPlayer implements SurfaceHolder.Callback {
    static final String CAPABILITY = "video/v1";
    static final String PLAY_LOCAL = "play-local", PLAY_STREAM = "play-stream", SEEK = "seek";
    static final String PICTURE_IN_PICTURE = "picture-in-picture";

    static final int PIP_MIN_ASPECT_NUM = 100;
    static final int PIP_MIN_ASPECT_DEN = 239;
    static final int PIP_MAX_ASPECT_NUM = 239;
    static final int PIP_MAX_ASPECT_DEN = 100;
    static final int PIP_DEFAULT_ASPECT_NUM = 16;
    static final int PIP_DEFAULT_ASPECT_DEN = 9;

    interface PictureInPictureHost {
        boolean isPictureInPictureSupported();
        boolean enterPictureInPicture(VideoPlayer player, int videoWidth, int videoHeight);
        void clearPictureInPictureOwner(VideoPlayer player);
    }

    static final String STATE_IDLE = "idle", STATE_LOADING = "loading", STATE_READY = "ready",
            STATE_PLAYING = "playing", STATE_PAUSED = "paused", STATE_ENDED = "ended", STATE_ERROR = "error";
    static final String ERROR_UNSUPPORTED = "unsupported", ERROR_NETWORK = "network",
            ERROR_DECODE = "decode", ERROR_UNAVAILABLE = "unavailable", ERROR_FAILED = "failed";

    private static final int MAX_LOCAL_PATH_BYTES = 512;
    private static final int MAX_STREAM_URL_BYTES = 2048;
    private static final int MAX_TITLE_BYTES = 256;
    private static final int MAX_POSTER_LABEL_BYTES = 512;
    private static final long TICK_INTERVAL_MILLIS = 250L;

    private final Context context;
    private final File appDataDir;
    private final Handler mainHandler;
    private final AudioManager audioManager;

    private final LinearLayout root;
    private final TextView titleView;
    private final VideoSurface videoSurface;
    private final LinearLayout controlsBar;
    private final Button playPauseButton;
    private final Button muteButton;
    private final Button pipButton;
    private final SeekBar seekBar;
    private final TextView timeView;
    private final TextView statusView;
    private final PictureInPictureHost pipHost;

    private Consumer<JSONObject> eventListener;
    private SurfaceHolder surface;
    private MediaPlayer mediaPlayer;
    private Uri sourceUri;
    private Object focusRequest;
    private boolean hasAudioFocus;
    private boolean released;
    private boolean visible;
    private boolean prepared;
    private boolean playRequested;
    private boolean autoPlay;
    private boolean autoPlayStarted;
    private boolean allowPictureInPicture;
    private boolean inPictureInPicture;
    private boolean modelMuted;
    private boolean muted;
    private boolean loop;
    private boolean streamSource;
    private String sourceKey = "";
    private String title = "";
    private String posterLabel = "";
    private String statusMessage = "";
    private String state = STATE_IDLE;
    private String errorCode = "";
    private int videoWidth;
    private int videoHeight;
    private int positionMillis;
    private int durationMillis;
    private int pendingPositionMillis;
    private int generation;
    private Runnable tickTask;

    private final AudioManager.OnAudioFocusChangeListener focusListener = focusChange -> {
        if (released) return;
        if (focusChange == AudioManager.AUDIOFOCUS_LOSS
                || focusChange == AudioManager.AUDIOFOCUS_LOSS_TRANSIENT
                || focusChange == AudioManager.AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK) {
            pause();
        }
    };

    VideoPlayer(Context context, File appDataDir, Handler mainHandler, JSONObject config) {
        this(context, appDataDir, mainHandler, config, null, null);
    }

    VideoPlayer(Context context, File appDataDir, Handler mainHandler, JSONObject config, Consumer<JSONObject> eventListener) {
        this(context, appDataDir, mainHandler, config, eventListener, null);
    }

    VideoPlayer(Context context, File appDataDir, Handler mainHandler, JSONObject config,
                Consumer<JSONObject> eventListener, PictureInPictureHost pipHost) {
        this.context = context;
        this.appDataDir = appDataDir;
        this.mainHandler = mainHandler;
        this.eventListener = eventListener;
        this.pipHost = pipHost;
        this.audioManager = (AudioManager) context.getSystemService(Context.AUDIO_SERVICE);

        this.root = new LinearLayout(context);
        this.root.setOrientation(LinearLayout.VERTICAL);
        this.root.setTag("native.video.root");

        this.titleView = new TextView(context);
        this.titleView.setTextSize(17);
        this.titleView.setTag("native.video.title");
        this.titleView.setVisibility(View.GONE);
        this.root.addView(this.titleView, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT));

        this.videoSurface = new VideoSurface(context);
        this.videoSurface.setTag("native.video.surface");
        this.videoSurface.setContentDescription("Video player");
        LinearLayout.LayoutParams videoLayout = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, dp(220));
        videoLayout.gravity = Gravity.CENTER_HORIZONTAL;
        this.root.addView(this.videoSurface, videoLayout);
        this.videoSurface.getHolder().addCallback(this);

        this.controlsBar = new LinearLayout(context);
        this.controlsBar.setOrientation(LinearLayout.VERTICAL);
        this.controlsBar.setTag("native.video.controls");

        LinearLayout buttonsRow = new LinearLayout(context);
        buttonsRow.setOrientation(LinearLayout.HORIZONTAL);
        buttonsRow.setGravity(Gravity.CENTER_VERTICAL);
        buttonsRow.setTag("native.video.buttons");

        this.playPauseButton = new Button(context);
        this.playPauseButton.setText("Play");
        this.playPauseButton.setContentDescription("Play video");
        this.playPauseButton.setTag("native.video.play");
        this.playPauseButton.setOnClickListener(v -> togglePlay());
        buttonsRow.addView(this.playPauseButton);

        this.muteButton = new Button(context);
        this.muteButton.setText("Mute");
        this.muteButton.setContentDescription("Mute video");
        this.muteButton.setTag("native.video.mute");
        this.muteButton.setOnClickListener(v -> setMuted(!this.muted));
        buttonsRow.addView(this.muteButton);

        this.pipButton = new Button(context);
        this.pipButton.setText("Picture-in-picture");
        this.pipButton.setContentDescription("Enter picture-in-picture");
        this.pipButton.setTag("native.video.pip");
        this.pipButton.setVisibility(View.GONE);
        this.pipButton.setEnabled(false);
        this.pipButton.setOnClickListener(v -> enterPictureInPicture());
        buttonsRow.addView(this.pipButton);

        this.controlsBar.addView(buttonsRow, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT));

        this.timeView = new TextView(context);
        this.timeView.setTextSize(13);
        this.timeView.setMaxLines(1);
        this.timeView.setTag("native.video.time");
        this.timeView.setText("0:00 / 0:00");
        this.controlsBar.addView(this.timeView, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT));

        this.root.addView(this.controlsBar, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT));

        this.seekBar = new SeekBar(context);
        this.seekBar.setTag("native.video.seek");
        this.seekBar.setContentDescription("Seek video");
        this.seekBar.setMax(0);
        this.seekBar.setEnabled(false);
        this.seekBar.setOnSeekBarChangeListener(new SeekBar.OnSeekBarChangeListener() {
            @Override public void onProgressChanged(SeekBar bar, int progress, boolean fromUser) {
                if (fromUser) seekTo(progress);
            }
            @Override public void onStartTrackingTouch(SeekBar bar) {}
            @Override public void onStopTrackingTouch(SeekBar bar) {}
        });
        this.root.addView(this.seekBar, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT));

        this.statusView = new TextView(context);
        this.statusView.setTextSize(13);
        this.statusView.setTag("native.video.status");
        this.statusView.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        this.statusView.setVisibility(View.GONE);
        this.root.addView(this.statusView, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT));

        update(config);
    }

    static List<String> operations() {
        return Arrays.asList(PLAY_LOCAL, PLAY_STREAM, SEEK);
    }

    static List<String> operations(Context context, boolean pictureInPictureOptIn) {
        if (supportsPictureInPicture(context, pictureInPictureOptIn)) {
            return Arrays.asList(PLAY_LOCAL, PLAY_STREAM, SEEK, PICTURE_IN_PICTURE);
        }
        return operations();
    }

    static boolean supportsPictureInPicture(Context context, boolean optedIn) {
        if (!optedIn || context == null || Build.VERSION.SDK_INT < 26) {
            return false;
        }
        PackageManager pm = context.getPackageManager();
        return pm != null && pm.hasSystemFeature(PackageManager.FEATURE_PICTURE_IN_PICTURE);
    }

    View view() {
        return root;
    }

    TextView titleView() {
        return titleView;
    }

    LinearLayout controlsBar() {
        return controlsBar;
    }

    TextView timeView() {
        return timeView;
    }

    SurfaceView videoSurface() {
        return videoSurface;
    }

    Button playPauseButton() {
        return playPauseButton;
    }

    Button muteButton() {
        return muteButton;
    }

    Button pictureInPictureButton() {
        return pipButton;
    }

    SeekBar seekBar() {
        return seekBar;
    }

    TextView statusView() {
        return statusView;
    }

    void setEventListener(Consumer<JSONObject> listener) {
        this.eventListener = listener;
    }

    String state() {
        return state;
    }

    int positionMillis() {
        return positionMillis;
    }

    int durationMillis() {
        return durationMillis;
    }

    String errorCode() {
        return errorCode;
    }

    boolean isMuted() {
        return muted;
    }

    boolean isLooping() {
        return loop;
    }

    boolean hasAudioFocus() {
        return hasAudioFocus;
    }

    boolean isReleased() {
        return released;
    }

    boolean isPictureInPictureAllowed() {
        return allowPictureInPicture;
    }

    boolean isInPictureInPictureMode() {
        return inPictureInPicture;
    }

    boolean isPictureInPictureEligible() {
        if (released || !prepared || !allowPictureInPicture) return false;
        return STATE_READY.equals(state) || STATE_PLAYING.equals(state) || STATE_PAUSED.equals(state);
    }

    boolean canEnterPictureInPicture() {
        if (!visible || inPictureInPicture || !isPictureInPictureEligible()) return false;
        return pipHost != null && pipHost.isPictureInPictureSupported();
    }

    boolean enterPictureInPicture() {
        if (!canEnterPictureInPicture()) {
            return false;
        }
        try {
            return pipHost.enterPictureInPicture(this, videoWidth, videoHeight);
        } catch (IllegalStateException | SecurityException | UnsupportedOperationException | IllegalArgumentException ignored) {
            return false;
        }
    }

    void setPictureInPictureMode(boolean active) {
        if (released || this.inPictureInPicture == active) return;
        this.inPictureInPicture = active;
        updateChromeVisibility();
        emitEvent();
    }

    JSONObject playbackEvent() {
        JSONObject event = new JSONObject();
        put(event, "state", state);
        put(event, "positionMillis", positionMillis);
        put(event, "durationMillis", durationMillis);
        if (STATE_ERROR.equals(state) && !errorCode.isEmpty()) {
            put(event, "errorCode", errorCode);
        }
        put(event, "pictureInPicture", inPictureInPicture);
        return event;
    }

    void update(JSONObject config) {
        if (released) return;
        if (config == null) {
            failConfig(ERROR_UNSUPPORTED, "Video configuration is invalid.");
            return;
        }
        String localPath = config.optString("localPath", "");
        String streamUrl = config.optString("streamUrl", "");
        boolean hasLocal = !localPath.isEmpty();
        boolean hasStream = !streamUrl.isEmpty();
        if (hasLocal == hasStream) {
            failConfig(ERROR_UNSUPPORTED, "Video requires exactly one valid source.");
            return;
        }

        String nextTitle = config.optString("title", "");
        if (!nextTitle.isEmpty() && (!validPlainText(nextTitle, MAX_TITLE_BYTES) || nextTitle.trim().isEmpty())) {
            failConfig(ERROR_UNSUPPORTED, "Video title is invalid.");
            return;
        }
        String nextPoster = config.optString("posterLabel", "");
        if (!nextPoster.isEmpty() && (!validPlainText(nextPoster, MAX_POSTER_LABEL_BYTES) || nextPoster.trim().isEmpty())) {
            failConfig(ERROR_UNSUPPORTED, "Video poster label is invalid.");
            return;
        }
        long rawInitial = config.optLong("initialPositionMillis", 0L);
        if (rawInitial < 0 || rawInitial > Integer.MAX_VALUE) {
            failConfig(ERROR_UNSUPPORTED, "Initial video position is out of bounds.");
            return;
        }

        boolean nextMuted = config.optBoolean("muted", false);
        boolean nextLoop = config.optBoolean("loop", false);
        boolean nextAutoPlay = config.optBoolean("autoPlay", false);
        boolean nextAllowPip = config.optBoolean("allowPictureInPicture", false);

        String nextKey;
        File resolvedLocal = null;
        String validatedStream = null;
        if (hasLocal) {
            if (!validLocalPathSyntax(localPath)) {
                failConfig(ERROR_UNSUPPORTED, "Local video path is invalid.");
                return;
            }
            try {
                resolvedLocal = resolveLocalFile(appDataDir, localPath);
            } catch (IOException ignored) {
                failConfig(ERROR_UNAVAILABLE, "Local video is unavailable.");
                return;
            }
            if (resolvedLocal == null) {
                failConfig(ERROR_UNSUPPORTED, "Local video path is outside the app directory.");
                return;
            }
            if (!resolvedLocal.isFile() || !resolvedLocal.canRead()) {
                failConfig(ERROR_UNAVAILABLE, "Local video is unavailable.");
                return;
            }
            nextKey = "local:" + resolvedLocal.getPath();
        } else {
            validatedStream = validateStreamURL(streamUrl);
            if (validatedStream == null) {
                failConfig(ERROR_UNSUPPORTED, "Video stream URL must use HTTPS without credentials.");
                return;
            }
            nextKey = "stream:" + validatedStream;
        }

        this.title = nextTitle;
        this.posterLabel = nextPoster;
        this.autoPlay = nextAutoPlay;
        this.allowPictureInPicture = nextAllowPip;
        if (!nextAllowPip) {
            if (pipHost != null) {
                pipHost.clearPictureInPictureOwner(this);
            }
            setPictureInPictureMode(false);
        }
        applyMetadataViews();

        if (nextKey.equals(this.sourceKey) && !STATE_ERROR.equals(this.state) && !STATE_IDLE.equals(this.state)) {
            if (nextMuted != modelMuted) {
                modelMuted = nextMuted;
                setMuted(nextMuted);
            }
            this.loop = nextLoop;
            if (prepared) {
                mediaPlayer.setLooping(nextLoop);
            }
            updateChromeVisibility();
            return;
        }

        // Source swap: fence all in-flight callbacks and release previous playback resources.
        resetPlayback();
        this.sourceKey = nextKey;
        this.sourceUri = resolvedLocal != null ? Uri.fromFile(resolvedLocal) : Uri.parse(validatedStream);
        this.streamSource = hasStream;
        this.modelMuted = nextMuted;
        this.muted = nextMuted;
        this.loop = nextLoop;
        this.pendingPositionMillis = (int) rawInitial;
        this.positionMillis = 0;
        this.durationMillis = 0;
        this.videoWidth = 0;
        this.videoHeight = 0;
        this.errorCode = "";
        this.statusMessage = "";
        this.state = STATE_LOADING;
        this.autoPlayStarted = false;
        this.playRequested = false;

        updateMuteButton();
        updatePlayPauseButton();
        this.seekBar.setMax(0);
        this.seekBar.setProgress(0);
        this.seekBar.setEnabled(false);
        this.statusView.setText("");
        updateChromeVisibility();
        updateTimeView();
        videoSurface.setVideoSize(0, 0);
        emitEvent();
        prepareSource();
    }

    @Override public void surfaceCreated(SurfaceHolder holder) {
        if (released) return;
        surface = holder;
        prepareSource();
    }

    @Override public void surfaceChanged(SurfaceHolder holder, int format, int width, int height) {}

    @Override public void surfaceDestroyed(SurfaceHolder holder) {
        if (released) return;
        surface = null;
        pause();
        if (prepared) {
            pendingPositionMillis = positionMillis;
        }
        clearMediaPlayer();
    }

    private void prepareSource() {
        if (surface == null || sourceUri == null || mediaPlayer != null || STATE_ERROR.equals(state)) return;

        final int token = ++generation;
        // VideoView takes its own audio focus when opening a source on API 24–25.
        // MediaPlayer lets play() be the sole focus owner on every API level.
        try {
            MediaPlayer player = new MediaPlayer();
            mediaPlayer = player;
            player.setOnPreparedListener(mp -> onPrepared(token, mp));
            player.setOnCompletionListener(mp -> onCompleted(token));
            player.setOnErrorListener((mp, what, extra) -> onError(token, what, extra));
            player.setOnVideoSizeChangedListener((mp, width, height) -> {
                if (token == generation) {
                    videoWidth = width;
                    videoHeight = height;
                    videoSurface.setVideoSize(width, height);
                }
            });
            player.setAudioAttributes(new AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .setContentType(AudioAttributes.CONTENT_TYPE_MOVIE)
                    .build());
            player.setDataSource(context, sourceUri);
            player.setDisplay(surface);
            player.setScreenOnWhilePlaying(true);
            player.prepareAsync();
        } catch (IOException | RuntimeException ignored) {
            failRuntime(token, ERROR_FAILED, "Video playback failed.");
        }
    }

    void resume() {
        if (released) return;
        visible = true;
        updatePictureInPictureButton();
        if (prepared && autoPlay && !autoPlayStarted && STATE_READY.equals(state)) {
            autoPlayStarted = true;
            play();
        }
    }

    void suspend() {
        if (released) return;
        visible = false;
        pause();
        if (pipHost != null) {
            pipHost.clearPictureInPictureOwner(this);
        }
        if (inPictureInPicture) {
            setPictureInPictureMode(false);
        }
        updatePictureInPictureButton();
    }

    void release() {
        if (released) return;
        if (pipHost != null) {
            pipHost.clearPictureInPictureOwner(this);
        }
        if (inPictureInPicture) {
            inPictureInPicture = false;
            updateChromeVisibility();
            emitEvent();
        }
        released = true;
        visible = false;
        playRequested = false;
        autoPlayStarted = false;
        cancelTick();
        abandonAudioFocus();
        videoSurface.getHolder().removeCallback(this);
        surface = null;
        clearMediaPlayer();
        state = STATE_IDLE;
        errorCode = "";
        updatePictureInPictureButton();
    }

    void togglePlay() {
        if (STATE_PLAYING.equals(state)) {
            pause();
        } else {
            play();
        }
    }

    void play() {
        if (released || !visible || STATE_ERROR.equals(state) || STATE_IDLE.equals(state)) return;
        if (STATE_PLAYING.equals(state)) return;
        if (!prepared) {
            playRequested = true;
            return;
        }
        if (!requestAudioFocus()) {
            playRequested = false;
            updatePlayPauseButton();
            return;
        }
        playRequested = false;
        try {
            if (STATE_ENDED.equals(state)) {
                mediaPlayer.seekTo(0);
                positionMillis = 0;
                seekBar.setProgress(0);
            }
            mediaPlayer.start();
        } catch (IllegalStateException ignored) {
            failRuntime(generation, ERROR_FAILED, "Video playback failed.");
            return;
        }
        state = STATE_PLAYING;
        errorCode = "";
        updatePlayPauseButton();
        updatePictureInPictureButton();
        updateTimeView();
        scheduleTick(generation);
        emitEvent();
    }

    void pause() {
        playRequested = false;
        cancelTick();
        abandonAudioFocus();
        if (released) return;
        if (prepared) {
            if (STATE_PLAYING.equals(state)) {
                mediaPlayer.pause();
            }
            positionMillis = clampPosition(mediaPlayer.getCurrentPosition(), durationMillis);
            seekBar.setProgress(positionMillis);
        }
        if (STATE_PLAYING.equals(state)) {
            state = STATE_PAUSED;
            updatePlayPauseButton();
            updatePictureInPictureButton();
            updateTimeView();
            emitEvent();
        } else {
            updatePlayPauseButton();
            updatePictureInPictureButton();
        }
    }

    void setMuted(boolean nextMuted) {
        if (released) return;
        this.muted = nextMuted;
        if (prepared) {
            float volume = muted ? 0f : 1f;
            mediaPlayer.setVolume(volume, volume);
        }
        updateMuteButton();
    }

    int seekTo(long targetMillis) {
        if (released || STATE_ERROR.equals(state) || STATE_IDLE.equals(state)) {
            return positionMillis;
        }
        int clamped = clampPosition(targetMillis, durationMillis);
        positionMillis = clamped;
        seekBar.setProgress(clamped);
        updateTimeView();
        if (!prepared) {
            pendingPositionMillis = clamped;
            return clamped;
        }
        mediaPlayer.seekTo(clamped);
        if (STATE_ENDED.equals(state) && (durationMillis == 0 || clamped < durationMillis)) {
            state = STATE_PAUSED;
            updatePlayPauseButton();
            updatePictureInPictureButton();
        }
        emitEvent();
        return clamped;
    }

    private void onPrepared(int token, MediaPlayer mp) {
        if (released || token != generation) return;
        this.prepared = true;
        int rawDuration = mp.getDuration();
        this.durationMillis = rawDuration > 0 ? rawDuration : 0;
        this.seekBar.setMax(this.durationMillis);
        this.seekBar.setEnabled(this.durationMillis > 0);
        float volume = muted ? 0f : 1f;
        mp.setVolume(volume, volume);
        mp.setLooping(loop);
        this.videoWidth = mp.getVideoWidth();
        this.videoHeight = mp.getVideoHeight();
        videoSurface.setVideoSize(this.videoWidth, this.videoHeight);
        int initial = clampPosition(pendingPositionMillis, durationMillis);
        pendingPositionMillis = 0;
        positionMillis = initial;
        seekBar.setProgress(initial);
        if (initial > 0) {
            mp.seekTo(initial);
        }
        if (!STATE_PAUSED.equals(state) && !STATE_ENDED.equals(state)) {
            state = STATE_READY;
        }
        errorCode = "";
        updatePlayPauseButton();
        updatePictureInPictureButton();
        updateTimeView();
        emitEvent();

        if ((playRequested || (autoPlay && visible && !autoPlayStarted))) {
            autoPlayStarted = autoPlayStarted || autoPlay;
            play();
        }
    }

    private void onCompleted(int token) {
        if (released || token != generation || !visible || !STATE_PLAYING.equals(state)) return;
        cancelTick();
        state = STATE_ENDED;
        if (loop) {
            play();
            return;
        }
        abandonAudioFocus();
        if (durationMillis > 0) {
            positionMillis = durationMillis;
            seekBar.setProgress(durationMillis);
        }
        updatePlayPauseButton();
        updatePictureInPictureButton();
        updateTimeView();
        emitEvent();
    }

    private boolean onError(int token, int what, int extra) {
        if (released || token != generation) return true;
        String mapped = mapErrorCode(what, extra, streamSource);
        failRuntime(token, mapped, statusMessageForError(mapped));
        return true;
    }

    private void failConfig(String code, String message) {
        resetPlayback();
        inPictureInPicture = false;
        if (pipHost != null) {
            pipHost.clearPictureInPictureOwner(this);
        }
        sourceKey = "";
        sourceUri = null;
        durationMillis = 0;
        positionMillis = 0;
        videoWidth = 0;
        videoHeight = 0;
        state = STATE_ERROR;
        errorCode = code;
        statusMessage = message;
        seekBar.setMax(0);
        seekBar.setProgress(0);
        seekBar.setEnabled(false);
        playPauseButton.setEnabled(false);
        statusView.setText(message);
        updateChromeVisibility();
        updatePlayPauseButton();
        updateTimeView();
        emitEvent();
    }

    private void failRuntime(int token, String code, String message) {
        if (released || token != generation) return;
        cancelTick();
        abandonAudioFocus();
        clearMediaPlayer();
        inPictureInPicture = false;
        if (pipHost != null) {
            pipHost.clearPictureInPictureOwner(this);
        }
        playRequested = false;
        state = STATE_ERROR;
        errorCode = code;
        statusMessage = message;
        seekBar.setEnabled(false);
        playPauseButton.setEnabled(false);
        statusView.setText(message);
        updateChromeVisibility();
        updatePlayPauseButton();
        updateTimeView();
        emitEvent();
    }

    private void resetPlayback() {
        cancelTick();
        abandonAudioFocus();
        clearMediaPlayer();
        playRequested = false;
        playPauseButton.setEnabled(true);
    }

    private void clearMediaPlayer() {
        generation++;
        prepared = false;
        if (mediaPlayer == null) return;
        mediaPlayer.setOnPreparedListener(null);
        mediaPlayer.setOnCompletionListener(null);
        mediaPlayer.setOnErrorListener(null);
        mediaPlayer.setOnVideoSizeChangedListener(null);
        mediaPlayer.release();
        mediaPlayer = null;
    }

    private void scheduleTick(int token) {
        cancelTick();
        if (mainHandler == null) return;
        tickTask = () -> {
            if (released || token != generation || !prepared || !STATE_PLAYING.equals(state)) return;
            positionMillis = clampPosition(mediaPlayer.getCurrentPosition(), durationMillis);
            seekBar.setProgress(positionMillis);
            updateTimeView();
            if (mediaPlayer.isPlaying()) {
                mainHandler.postDelayed(tickTask, TICK_INTERVAL_MILLIS);
            }
        };
        mainHandler.postDelayed(tickTask, TICK_INTERVAL_MILLIS);
    }

    private void cancelTick() {
        if (mainHandler != null && tickTask != null) {
            mainHandler.removeCallbacks(tickTask);
        }
        tickTask = null;
    }

    private boolean requestAudioFocus() {
        if (hasAudioFocus) return true;
        if (audioManager == null) return false;
        if (Build.VERSION.SDK_INT >= 26) {
            Object request = Api26.request(audioManager, focusListener);
            if (request == null) return false;
            focusRequest = request;
            hasAudioFocus = true;
            return true;
        }
        @SuppressWarnings("deprecation")
        int result = audioManager.requestAudioFocus(
                focusListener, AudioManager.STREAM_MUSIC, AudioManager.AUDIOFOCUS_GAIN_TRANSIENT);
        if (result == AudioManager.AUDIOFOCUS_REQUEST_GRANTED) {
            hasAudioFocus = true;
            return true;
        }
        return false;
    }

    private void abandonAudioFocus() {
        if (!hasAudioFocus) return;
        hasAudioFocus = false;
        if (audioManager == null) return;
        if (Build.VERSION.SDK_INT >= 26) {
            if (focusRequest != null) {
                Api26.abandon(audioManager, focusRequest);
                focusRequest = null;
            }
            return;
        }
        @SuppressWarnings("deprecation")
        int ignored = audioManager.abandonAudioFocus(focusListener);
    }

    private void applyMetadataViews() {
        if (title.isEmpty()) {
            titleView.setText("");
            titleView.setVisibility(View.GONE);
        } else {
            titleView.setText(title);
            titleView.setContentDescription(title);
            titleView.setVisibility(inPictureInPicture ? View.GONE : View.VISIBLE);
        }
        String description = !posterLabel.isEmpty() ? posterLabel : (!title.isEmpty() ? title : "Video player");
        videoSurface.setContentDescription(description);
    }

    private void updateChromeVisibility() {
        if (inPictureInPicture) {
            titleView.setVisibility(View.GONE);
            controlsBar.setVisibility(View.GONE);
            seekBar.setVisibility(View.GONE);
            statusView.setVisibility(View.GONE);
        } else {
            titleView.setVisibility(title.isEmpty() ? View.GONE : View.VISIBLE);
            controlsBar.setVisibility(View.VISIBLE);
            seekBar.setVisibility(View.VISIBLE);
            statusView.setVisibility(statusMessage.isEmpty() ? View.GONE : View.VISIBLE);
        }
        updateSurfaceLayoutForPictureInPicture();
        updatePictureInPictureButton();
    }

    private void updateSurfaceLayoutForPictureInPicture() {
        int targetHeight = inPictureInPicture ? LinearLayout.LayoutParams.MATCH_PARENT : dp(220);
        int targetGravity = inPictureInPicture ? Gravity.CENTER : Gravity.CENTER_HORIZONTAL;
        root.setGravity(inPictureInPicture ? Gravity.CENTER : Gravity.NO_GRAVITY);
        ViewGroup.LayoutParams current = videoSurface.getLayoutParams();
        if (current instanceof LinearLayout.LayoutParams) {
            LinearLayout.LayoutParams lp = (LinearLayout.LayoutParams) current;
            if (lp.width == LinearLayout.LayoutParams.MATCH_PARENT
                    && lp.height == targetHeight
                    && lp.gravity == targetGravity) {
                return;
            }
        }
        LinearLayout.LayoutParams next = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, targetHeight);
        next.gravity = targetGravity;
        videoSurface.setLayoutParams(next);
    }

    private void updatePictureInPictureButton() {
        boolean playable = !released && prepared
                && (STATE_READY.equals(state) || STATE_PLAYING.equals(state) || STATE_PAUSED.equals(state));
        boolean supported = allowPictureInPicture && pipHost != null && pipHost.isPictureInPictureSupported();
        boolean show = !inPictureInPicture && playable && supported;
        pipButton.setVisibility(show ? View.VISIBLE : View.GONE);
        pipButton.setEnabled(show && visible);
    }

    private void updatePlayPauseButton() {
        boolean playing = STATE_PLAYING.equals(state);
        playPauseButton.setText(playing ? "Pause" : "Play");
        playPauseButton.setContentDescription(playing ? "Pause video" : "Play video");
    }

    private void updateMuteButton() {
        muteButton.setText(muted ? "Unmute" : "Mute");
        muteButton.setContentDescription(muted ? "Unmute video" : "Mute video");
    }

    private void updateTimeView() {
        String label = formatMillis(positionMillis) + " / " + formatMillis(durationMillis);
        timeView.setText(label);
        timeView.setContentDescription("Playback position " + label);
    }

    private void emitEvent() {
        if (eventListener != null && !released) {
            eventListener.accept(playbackEvent());
        }
    }

    private int dp(int value) {
        if (context.getResources() == null || context.getResources().getDisplayMetrics() == null) {
            return value;
        }
        return Math.round(value * context.getResources().getDisplayMetrics().density);
    }

    static int clampPosition(long targetMillis, int durationMillis) {
        if (targetMillis < 0) return 0;
        long limit = Integer.MAX_VALUE;
        if (durationMillis > 0 && durationMillis < limit) {
            limit = durationMillis;
        }
        if (targetMillis > limit) return (int) limit;
        return (int) targetMillis;
    }

    static int[] clampAspectRatio(int width, int height) {
        if (width <= 0 || height <= 0) {
            return new int[]{PIP_DEFAULT_ASPECT_NUM, PIP_DEFAULT_ASPECT_DEN};
        }
        if ((long) width * PIP_MIN_ASPECT_DEN < (long) height * PIP_MIN_ASPECT_NUM) {
            return new int[]{PIP_MIN_ASPECT_NUM, PIP_MIN_ASPECT_DEN};
        }
        if ((long) width * PIP_MAX_ASPECT_DEN > (long) height * PIP_MAX_ASPECT_NUM) {
            return new int[]{PIP_MAX_ASPECT_NUM, PIP_MAX_ASPECT_DEN};
        }
        int divisor = gcd(width, height);
        return new int[]{width / divisor, height / divisor};
    }

    private static int gcd(int a, int b) {
        int x = Math.abs(a);
        int y = Math.abs(b);
        while (y != 0) {
            int t = x % y;
            x = y;
            y = t;
        }
        return x == 0 ? 1 : x;
    }

    static String mapErrorCode(int what, int extra, boolean isStream) {
        if (extra == MediaPlayer.MEDIA_ERROR_UNSUPPORTED) return ERROR_UNSUPPORTED;
        if (extra == MediaPlayer.MEDIA_ERROR_MALFORMED) return ERROR_DECODE;
        if (extra == MediaPlayer.MEDIA_ERROR_IO || extra == MediaPlayer.MEDIA_ERROR_TIMED_OUT) {
            return isStream ? ERROR_NETWORK : ERROR_UNAVAILABLE;
        }
        if (what == MediaPlayer.MEDIA_ERROR_SERVER_DIED) return ERROR_UNAVAILABLE;
        return ERROR_FAILED;
    }

    private static String statusMessageForError(String code) {
        switch (code) {
            case ERROR_UNSUPPORTED: return "This video format or source is unsupported.";
            case ERROR_NETWORK: return "The video stream could not be reached.";
            case ERROR_DECODE: return "This video could not be decoded.";
            case ERROR_UNAVAILABLE: return "This video is currently unavailable.";
            default: return "Video playback failed.";
        }
    }

    static boolean validLocalPathSyntax(String value) {
        if (value == null || value.isEmpty() || !validPlainText(value, MAX_LOCAL_PATH_BYTES)) return false;
        if (!value.equals(value.trim())) return false;
        if (value.startsWith("/") || value.endsWith("/") || value.contains("//")
                || value.contains("..") || value.contains("\\") || value.contains(":")
                || value.contains("?") || value.contains("#")) {
            return false;
        }
        String[] segments = value.split("/", -1);
        for (String segment : segments) {
            if (segment.isEmpty() || ".".equals(segment) || "..".equals(segment) || !segment.equals(segment.trim())) {
                return false;
            }
        }
        String base = segments[segments.length - 1];
        int dot = base.lastIndexOf('.');
        if (dot <= 0) return false;
        String ext = base.substring(dot).toLowerCase(Locale.ROOT);
        return ".mp4".equals(ext) || ".webm".equals(ext) || ".m4v".equals(ext);
    }

    static File resolveLocalFile(File appDataDir, String localPath) throws IOException {
        if (appDataDir == null || !validLocalPathSyntax(localPath)) return null;
        File base = realOrCanonical(appDataDir);
        if (base == null) return null;
        File canonical = realOrCanonical(new File(base, localPath));
        if (canonical == null) return null;
        String basePath = base.getPath();
        String prefix = basePath.endsWith(File.separator) ? basePath : basePath + File.separator;
        String targetPath = canonical.getPath();
        if (!targetPath.startsWith(prefix)) {
            return null;
        }
        return canonical;
    }

    private static File realOrCanonical(File file) throws IOException {
        if (Build.VERSION.SDK_INT >= 26) {
            return Api26.realOrCanonical(file);
        }
        return file.getCanonicalFile();
    }

    static String validateStreamURL(String value) {
        if (value == null || value.isEmpty() || !validPlainText(value, MAX_STREAM_URL_BYTES)) return null;
        if (!value.startsWith("https://") || value.contains("\\")) return null;
        for (int i = 0; i < value.length(); ) {
            int cp = value.codePointAt(i);
            if (Character.isWhitespace(cp)) return null;
            i += Character.charCount(cp);
        }
        String authority = value.substring("https://".length());
        int cut = -1;
        for (int i = 0; i < authority.length(); i++) {
            char c = authority.charAt(i);
            if (c == '/' || c == '?' || c == '#') {
                cut = i;
                break;
            }
        }
        if (cut >= 0) authority = authority.substring(0, cut);
        if (authority.isEmpty() || authority.contains("@") || authority.endsWith(":")) return null;
        try {
            URI uri = new URI(value);
            if (!"https".equals(uri.getScheme())) return null;
            if (uri.getRawUserInfo() != null || uri.getUserInfo() != null) return null;
            String rawAuthority = uri.getRawAuthority();
            if (rawAuthority == null || rawAuthority.isEmpty() || rawAuthority.contains("@") || rawAuthority.endsWith(":")) {
                return null;
            }
            String host = uri.getHost();
            if (host == null || host.isEmpty()) return null;
            int port = uri.getPort();
            if (port != -1 && (port < 1 || port > 65535)) return null;
            return value;
        } catch (Exception ignored) {
            return null;
        }
    }

    private static boolean validPlainText(String value, int maxBytes) {
        if (value == null) return false;
        if (value.getBytes(StandardCharsets.UTF_8).length > maxBytes) return false;
        for (int i = 0; i < value.length(); ) {
            char c = value.charAt(i);
            if (Character.isHighSurrogate(c)) {
                if (i + 1 >= value.length() || !Character.isLowSurrogate(value.charAt(i + 1))) return false;
                int cp = Character.toCodePoint(c, value.charAt(i + 1));
                if (Character.isISOControl(cp)) return false;
                i += 2;
                continue;
            }
            if (Character.isLowSurrogate(c) || Character.isISOControl(c)) return false;
            i++;
        }
        return true;
    }

    private static String formatMillis(int millis) {
        int totalSeconds = Math.max(0, millis / 1000);
        int minutes = totalSeconds / 60;
        int seconds = totalSeconds % 60;
        return String.format(Locale.ROOT, "%d:%02d", minutes, seconds);
    }

    private static void put(JSONObject target, String key, Object value) {
        try {
            target.put(key, value);
        } catch (Exception e) {
            throw new IllegalStateException(e);
        }
    }

    private static final class VideoSurface extends SurfaceView {
        private int videoWidth;
        private int videoHeight;

        VideoSurface(Context context) {
            super(context);
        }

        void setVideoSize(int width, int height) {
            if (videoWidth == width && videoHeight == height) return;
            videoWidth = width;
            videoHeight = height;
            requestLayout();
        }

        @Override protected void onMeasure(int widthMeasureSpec, int heightMeasureSpec) {
            super.onMeasure(widthMeasureSpec, heightMeasureSpec);
            int width = getMeasuredWidth();
            int height = getMeasuredHeight();
            if (videoWidth <= 0 || videoHeight <= 0 || width == 0 || height == 0) return;
            if ((long) width * videoHeight > (long) height * videoWidth) {
                width = Math.max(1, (int) ((long) height * videoWidth / videoHeight));
            } else {
                height = Math.max(1, (int) ((long) width * videoHeight / videoWidth));
            }
            setMeasuredDimension(width, height);
        }
    }

    static final class Api26 {
        static Object request(AudioManager manager, AudioManager.OnAudioFocusChangeListener listener) {
            AudioAttributes attributes = new AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .setContentType(AudioAttributes.CONTENT_TYPE_MOVIE)
                    .build();
            AudioFocusRequest request = new AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN_TRANSIENT)
                    .setAudioAttributes(attributes)
                    .setOnAudioFocusChangeListener(listener)
                    .build();
            return manager.requestAudioFocus(request) == AudioManager.AUDIOFOCUS_REQUEST_GRANTED ? request : null;
        }

        static void abandon(AudioManager manager, Object request) {
            manager.abandonAudioFocusRequest((AudioFocusRequest) request);
        }

        static PictureInPictureParams buildPictureInPictureParams(int width, int height) {
            int[] ratio = clampAspectRatio(width, height);
            return new PictureInPictureParams.Builder()
                    .setAspectRatio(new Rational(ratio[0], ratio[1]))
                    .build();
        }

        static boolean enterPictureInPicture(Activity activity, int width, int height) {
            if (activity == null) return false;
            return activity.enterPictureInPictureMode(buildPictureInPictureParams(width, height));
        }

        static File realOrCanonical(File file) throws IOException {
            java.nio.file.Path path = file.toPath();
            if (java.nio.file.Files.exists(path)) {
                return path.toRealPath().toFile();
            }
            if (java.nio.file.Files.isSymbolicLink(path)) {
                return null;
            }
            return file.getCanonicalFile();
        }
    }
}
