package dev.gofastr.rtc;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.graphics.Typeface;
import android.media.AudioDeviceCallback;
import android.media.AudioDeviceInfo;
import android.media.AudioManager;
import android.os.Build;
import android.graphics.drawable.GradientDrawable;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.webkit.CookieManager;
import android.webkit.JavascriptInterface;
import android.webkit.PermissionRequest;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.TextView;
import dev.gofastr.nativeui.ExtensionHost;
import dev.gofastr.nativeui.Extensions;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;
import rtcbind.Rtcbind;

/** Compiled rtc/v1 adapter: native Android WebRTC voice/video call and huddle stage. */
public final class GofastrRTC implements Extensions.ComponentFactory {
    private static final RTCCore.Bridge GO_BRIDGE = new RTCCore.Bridge() {
        @Override
        public String connect(String session) {
            return Rtcbind.connect(session);
        }

        @Override
        public String send(String session, String message) {
            return Rtcbind.send(session, message);
        }

        @Override
        public String poll(String session) {
            return Rtcbind.poll(session);
        }

        @Override
        public void close(String session) {
            Rtcbind.close(session);
        }
    };

    @Override
    public Map<String, String> capabilities(ExtensionHost host) {
        return Collections.singletonMap(RTCCore.CAPABILITY, "available");
    }

    @Override
    public Extensions.Component mount(ExtensionHost host, JSONObject payload, Consumer<String> emit) throws Exception {
        StageView stage = new StageView(host, GO_BRIDGE);
        try {
            stage.update(payload, emit);
            return stage;
        } catch (Exception error) {
            stage.dispose();
            throw error;
        }
    }

    static String optStr(JSONObject obj, String key) {
        if (obj == null || obj.isNull(key)) {
            return "";
        }
        Object value = obj.opt(key);
        return value instanceof String ? (String) value : "";
    }

    static RTCCore.SessionData parseSession(JSONObject payload) throws JSONException {
        if (payload == null) {
            throw new IllegalArgumentException("rtc: missing payload");
        }
        List<RTCCore.ParticipantData> participants = new ArrayList<>();
        JSONArray rawList = payload.optJSONArray("participants");
        if (rawList != null) {
            if (rawList.length() > RTCCore.MAX_PARTICIPANTS) {
                throw new IllegalArgumentException("rtc: too many participants");
            }
            for (int i = 0; i < rawList.length(); i++) {
                JSONObject item = rawList.optJSONObject(i);
                if (item == null) {
                    throw new IllegalArgumentException("rtc: invalid participant");
                }
                participants.add(new RTCCore.ParticipantData(
                        optStr(item, "id"),
                        optStr(item, "name"),
                        item.optLong("joinedAt", 0L)));
            }
        }
        return new RTCCore.SessionData(
                optStr(payload, "id"),
                optStr(payload, "room"),
                optStr(payload, "title"),
                optStr(payload, "mode"),
                optStr(payload, "kind"),
                optStr(payload, "state"),
                payload.optLong("startedAt", 0L),
                payload.optLong("answeredAt", 0L),
                optStr(payload, "viewerId"),
                optStr(payload, "viewerName"),
                payload.optBoolean("canEndAll", false),
                payload.optBoolean("offlineMode", false),
                optStr(payload, "connectionLabel"),
                optStr(payload, "serverUrl"),
                optStr(payload, "wsUrl"),
                optStr(payload, "signalingSession"),
                payload.optBoolean("startVideo", false),
                payload.optBoolean("outgoing", false),
                optStr(payload, "joinToken"),
                optStr(payload, "leaveEvent"),
                optStr(payload, "endAllEvent"),
                participants,
                payload.optBoolean("screenShare", false),
                payload.optBoolean("microphoneChoice", false));
    }

    private static final class PeerVisual {
        final String id;
        final String name;
        final boolean isSelf;
        boolean muted;
        boolean video;
        boolean speaking;
        String state;

        PeerVisual(String id, String name, boolean isSelf, boolean muted, boolean video, boolean speaking, String state) {
            this.id = id;
            this.name = name;
            this.isSelf = isSelf;
            this.muted = muted;
            this.video = video;
            this.speaking = speaking;
            this.state = state;
        }
    }

    private static final class StageView implements Extensions.Component {
        private static final int COLOR_BG = 0xFF0C0D13;
        private static final int COLOR_TILE = 0xFF181924;
        private static final int COLOR_TILE_SOFT = 0xFF222432;
        private static final int COLOR_BORDER = 0x1AFFFFFF;
        private static final int COLOR_INK = 0xFFF5F5FA;
        private static final int COLOR_MUTED = 0xFFA8ADC2;
        private static final int COLOR_INDIGO = 0xFF7F88F8;
        private static final int COLOR_INDIGO_SOFT = 0x2E7F88F8;
        private static final int COLOR_EMERALD = 0xFF51C39D;
        private static final int COLOR_EMERALD_SOFT = 0x2E51C39D;
        private static final int COLOR_AMBER = 0xFFEDC15C;
        private static final int COLOR_AMBER_SOFT = 0x2EEDC15C;
        private static final int COLOR_CRIMSON = 0xFFE0404B;
        private static final int COLOR_CRIMSON_SOFT = 0x3DE0404B;
        private static final int COLOR_BTN_OFF = 0x21FFFFFF;
        private static final int COLOR_BTN_ON = 0xF0FFFFFF;
        private static final String MIC_PREFS = "gofastr.rtc";
        private static final String MIC_PREF_KEY = "microphone";
        /** How long a pause waits for the person to come back after a share ended. */
        private static final long OWED_SUSPEND_DELAY_MS = 1500L;
        /** How long the system's consent question may keep a paused call. */
        private static final long CONSENT_WAIT_MS = 60000L;

        private final ExtensionHost host;
        private final RTCCore.Bridge bridge;
        private final RTCCore.StageState core = new RTCCore.StageState();
        private final ExecutorService signalExecutor = Executors.newSingleThreadExecutor();

        private final LinearLayout root;
        private final TextView titleView;
        private final TextView modeBadge;
        private final Button endAllButton;
        private final LinearLayout statusPill;
        private final View statusDot;
        private final TextView statusLabel;
        private final TextView timerView;
        private final TextView noticeView;
        private final FrameLayout stageFrame;
        private final LinearLayout gridContainer;
        private final FrameLayout webVideoHost;
        private final Button joinButton;
        private final Button joinVideoButton;
        private final Button muteButton;
        private final Button speakerButton;
        private final Button cameraButton;
        private final Button flipButton;
        private final Button hangupButton;
        private final LinearLayout extrasRow;
        private final Button shareButton;
        private final Button micButton;
        private final TextView sharingBanner;

        private RTCCore.MicChoice micChoice;
        private AudioDeviceCallback deviceCallback;
        private AlertDialog micDialog;
        private boolean scoStarted;
        private boolean communicationDeviceSet;
        private final boolean screenDeclared;
        // The engine has confirmed that it sends the screen.
        private boolean engineSharing;
        private boolean cameraBeforeShare;

        private final GofastrRTCScreen.Sink screenSink = new GofastrRTCScreen.Sink() {
            @Override
            public void onStarted() {
                if (!core.shareStarted()) {
                    GofastrRTCScreen.stop(this, "ended");
                    return;
                }
                int seq = ++controlSeq;
                pendingControlSeq = seq;
                sendEngineControl(seq, "startScreen(" + seq + ")");
                core.setStageNotice("");
                updateChrome();
            }

            @Override
            public void onFrame() {
                if (webView == null || core.isDisposed() || !core.isSharing()) {
                    GofastrRTCScreen.takeFrame();
                    GofastrRTCScreen.frameDone();
                    return;
                }
                evalEngine("window.__gofastrRTC && window.__gofastrRTC.screenFrame();");
            }

            @Override
            public void onStopped(String reason) {
                boolean owed = core.shareEnded();
                engineSharing = false;
                if (core.isDisposed()) {
                    return;
                }
                if (webView != null && core.isJoined()) {
                    int seq = ++controlSeq;
                    pendingControlSeq = seq;
                    // The camera is not opened behind another app. It comes
                    // back when the person does.
                    core.setCameraOwed(!resumed && cameraBeforeShare);
                    sendEngineControl(seq, "stopScreen(" + seq + "," + (resumed ? "true" : "false") + ")");
                }
                cameraBeforeShare = false;
                if ("system".equals(reason)) {
                    core.setStageNotice("Screen sharing stopped");
                } else if ("denied".equals(reason)) {
                    core.setStageNotice("Screen sharing was not allowed");
                } else if ("failed".equals(reason)) {
                    core.setStageNotice("Screen sharing is not available");
                }
                if (owed) {
                    host.postDelayed(owedSuspend, OWED_SUSPEND_DELAY_MS);
                }
                updateChrome();
            }
        };

        // The share that kept a paused call is over. Unless the person came
        // back, the call is now paused as it would have been without it.
        private final Runnable owedSuspend = new Runnable() {
            @Override
            public void run() {
                if (!core.isDisposed() && !resumed && core.isSuspendOwed()
                        && !core.isSharing() && !core.isSharePending()) {
                    pauseCall();
                }
            }
        };

        private final Runnable consentTimeout = new Runnable() {
            @Override
            public void run() {
                if (!core.isDisposed() && !resumed && core.isSharePending()) {
                    GofastrRTCScreen.stop(screenSink, "denied");
                }
            }
        };

        private Consumer<String> emit;
        private WebView webView;
        private boolean isFlippingCamera;
        private boolean isTogglingCamera;
        private int controlSeq;
        private int pendingControlSeq;
        private int cameraControlSeq;
        private int flipControlSeq;
        private boolean hasAnyLiveWebVideo;
        private boolean hasReceivedLiveRoster;
        private long startedEpochSeconds;
        private final List<PeerVisual> peers = new ArrayList<>();
        private final Map<String, ParticipantTileHolder> tileViewsById = new HashMap<>();
        private final List<String> renderedPeerIds = new ArrayList<>();
        private boolean clockRunning;
        private boolean resumed;
        private boolean pollScheduled;
        private boolean audioConfigured;

        private static final class ParticipantTileHolder {
            final LinearLayout tile;
            final TextView avatar;
            final TextView caption;
            boolean compact;

            ParticipantTileHolder(LinearLayout tile, TextView avatar, TextView caption, boolean compact) {
                this.tile = tile;
                this.avatar = avatar;
                this.caption = caption;
                this.compact = compact;
            }
        }

        private final Runnable clockTick = new Runnable() {
            @Override
            public void run() {
                if (core.isDisposed() || !clockRunning) {
                    return;
                }
                updateTimerLabel();
                host.postDelayed(this, 1000L);
            }
        };

        private final Runnable pollTick = new Runnable() {
            @Override
            public void run() {
                pollScheduled = false;
                if (core.isDisposed() || !core.isJoined() || core.isSuspended()) {
                    return;
                }
                final String relaySession = core.activeRelaySession();
                if (relaySession.isEmpty()) {
                    return;
                }
                final int gen = core.generation();
                final WebView owner = webView;
                signalExecutor.execute(() -> {
                    String raw = bridge.poll(relaySession);
                    host.post(() -> {
                        if (core.isDisposed() || gen != core.generation() || owner != webView || !core.isJoined()) {
                            return;
                        }
                        deliverPolledSignaling(raw);
                        if (!core.isDisposed() && gen == core.generation() && core.isJoined() && !core.activeRelaySession().isEmpty()) {
                            schedulePoll();
                        }
                    });
                });
            }
        };

        StageView(ExtensionHost host, RTCCore.Bridge bridge) {
            this.host = host;
            this.bridge = bridge;
            Activity activity = host.activity();
            this.screenDeclared = GofastrRTCScreen.declared(activity);

            root = new LinearLayout(activity);
            root.setOrientation(LinearLayout.VERTICAL);
            root.setBackground(roundedBox(COLOR_BG, host.dp(18), host.dp(1), COLOR_BORDER));
            int pad = host.dp(16);
            root.setPadding(pad, pad, pad, pad);
            root.setMinimumHeight(host.dp(420));
            host.identifyView(root, "gofastr.rtc.stage");

            // Row 1: Title + Mode Badge + End All
            LinearLayout headerRow = new LinearLayout(activity);
            headerRow.setOrientation(LinearLayout.HORIZONTAL);
            headerRow.setGravity(Gravity.CENTER_VERTICAL);

            titleView = new TextView(activity);
            titleView.setTextColor(COLOR_INK);
            titleView.setTextSize(TypedValue.COMPLEX_UNIT_SP, 19);
            titleView.setTypeface(Typeface.DEFAULT_BOLD);
            titleView.setSingleLine(true);
            host.identifyView(titleView, "gofastr.rtc.title");
            headerRow.addView(titleView, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));

            modeBadge = new TextView(activity);
            modeBadge.setTextColor(COLOR_INDIGO);
            modeBadge.setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f);
            modeBadge.setTypeface(Typeface.DEFAULT_BOLD);
            modeBadge.setBackground(roundedBox(COLOR_INDIGO_SOFT, host.dp(10), 0, 0));
            modeBadge.setPadding(host.dp(9), host.dp(4), host.dp(9), host.dp(4));
            host.identifyView(modeBadge, "gofastr.rtc.mode");
            LinearLayout.LayoutParams badgeLp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            badgeLp.leftMargin = host.dp(8);
            headerRow.addView(modeBadge, badgeLp);

            endAllButton = makePillButton(activity, "End All", COLOR_CRIMSON_SOFT, 0xFFFF8F94);
            endAllButton.setContentDescription("End call for everyone");
            endAllButton.setVisibility(View.GONE);
            host.identifyView(endAllButton, "gofastr.rtc.end_all");
            endAllButton.setOnClickListener(v -> handleHangup(true));
            LinearLayout.LayoutParams endAllLp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            endAllLp.leftMargin = host.dp(8);
            headerRow.addView(endAllButton, endAllLp);

            root.addView(headerRow, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

            // Row 2: Honest Status Pill + Timer
            LinearLayout subRow = new LinearLayout(activity);
            subRow.setOrientation(LinearLayout.HORIZONTAL);
            subRow.setGravity(Gravity.CENTER_VERTICAL);
            LinearLayout.LayoutParams subRowLp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            subRowLp.topMargin = host.dp(8);

            statusPill = new LinearLayout(activity);
            statusPill.setOrientation(LinearLayout.HORIZONTAL);
            statusPill.setGravity(Gravity.CENTER_VERTICAL);
            statusPill.setBackground(roundedBox(COLOR_EMERALD_SOFT, host.dp(10), 0, 0));
            statusPill.setPadding(host.dp(9), host.dp(4), host.dp(9), host.dp(4));

            statusDot = new View(activity);
            statusDot.setBackground(roundedBox(COLOR_EMERALD, host.dp(3), 0, 0));
            LinearLayout.LayoutParams dotLp = new LinearLayout.LayoutParams(host.dp(6), host.dp(6));
            dotLp.rightMargin = host.dp(6);
            statusPill.addView(statusDot, dotLp);

            statusLabel = new TextView(activity);
            statusLabel.setTextColor(COLOR_EMERALD);
            statusLabel.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
            statusLabel.setTypeface(Typeface.DEFAULT_BOLD);
            statusLabel.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
            host.identifyView(statusLabel, "gofastr.rtc.status");
            statusPill.addView(statusLabel);

            subRow.addView(statusPill);

            timerView = new TextView(activity);
            timerView.setText("Not joined");
            timerView.setTextColor(COLOR_MUTED);
            timerView.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f);
            timerView.setTypeface(Typeface.MONOSPACE);
            host.identifyView(timerView, "gofastr.rtc.timer");
            LinearLayout.LayoutParams timerLp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            timerLp.leftMargin = host.dp(10);
            subRow.addView(timerView, timerLp);

            root.addView(subRow, subRowLp);

            // Notice Banner
            noticeView = new TextView(activity);
            noticeView.setTextColor(COLOR_MUTED);
            noticeView.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f);
            noticeView.setGravity(Gravity.CENTER);
            noticeView.setBackground(roundedBox(COLOR_TILE_SOFT, host.dp(12), host.dp(1), COLOR_BORDER));
            noticeView.setPadding(host.dp(12), host.dp(7), host.dp(12), host.dp(7));
            noticeView.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
            noticeView.setVisibility(View.GONE);
            LinearLayout.LayoutParams noticeLp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            noticeLp.topMargin = host.dp(10);
            root.addView(noticeView, noticeLp);

            // Shown for as long as the others see this person's screen.
            sharingBanner = new TextView(activity);
            sharingBanner.setText("You are sharing your screen. Others can see it.");
            sharingBanner.setTextColor(COLOR_BG);
            sharingBanner.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f);
            sharingBanner.setTypeface(Typeface.DEFAULT_BOLD);
            sharingBanner.setGravity(Gravity.CENTER);
            sharingBanner.setBackground(roundedBox(COLOR_AMBER, host.dp(12), 0, 0));
            sharingBanner.setPadding(host.dp(12), host.dp(7), host.dp(12), host.dp(7));
            sharingBanner.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
            sharingBanner.setVisibility(View.GONE);
            host.identifyView(sharingBanner, "gofastr.rtc.sharing");
            LinearLayout.LayoutParams sharingLp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            sharingLp.topMargin = host.dp(10);
            root.addView(sharingBanner, sharingLp);

            // Stage Frame
            stageFrame = new FrameLayout(activity);
            LinearLayout.LayoutParams stageLp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f);
            stageLp.topMargin = host.dp(14);
            stageLp.bottomMargin = host.dp(14);
            stageFrame.setMinimumHeight(host.dp(240));

            webVideoHost = new FrameLayout(activity);
            webVideoHost.setVisibility(View.VISIBLE);
            webVideoHost.setAlpha(0f);
            webVideoHost.setClickable(false);
            webVideoHost.setFocusable(false);
            stageFrame.addView(webVideoHost, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));

            gridContainer = new LinearLayout(activity);
            gridContainer.setOrientation(LinearLayout.VERTICAL);
            stageFrame.addView(gridContainer, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));

            root.addView(stageFrame, stageLp);

            // Bottom Control Dock
            LinearLayout dock = new LinearLayout(activity);
            dock.setOrientation(LinearLayout.HORIZONTAL);
            dock.setGravity(Gravity.CENTER);
            dock.setBackground(roundedBox(COLOR_TILE_SOFT, host.dp(28), host.dp(1), COLOR_BORDER));
            dock.setPadding(host.dp(10), host.dp(10), host.dp(10), host.dp(10));

            joinButton = makeDockButton(activity, "Join Call");
            joinButton.setBackground(roundedBox(COLOR_EMERALD, host.dp(22), 0, 0));
            joinButton.setTextColor(COLOR_BG);
            joinButton.setContentDescription("Join call");
            host.identifyView(joinButton, "gofastr.rtc.join");
            joinButton.setOnClickListener(v -> {
                RTCCore.SessionData s = core.session();
                boolean wantVideo = s != null && !s.incoming && s.isVideo();
                joinCall(wantVideo);
            });

            joinVideoButton = makeDockButton(activity, "Answer Video");
            joinVideoButton.setBackground(roundedBox(COLOR_EMERALD, host.dp(22), 0, 0));
            joinVideoButton.setTextColor(COLOR_BG);
            joinVideoButton.setContentDescription("Answer call with video");
            joinVideoButton.setVisibility(View.GONE);
            host.identifyView(joinVideoButton, "gofastr.rtc.join_video");
            joinVideoButton.setOnClickListener(v -> joinCall(true));

            muteButton = makeDockButton(activity, "Mute");
            muteButton.setContentDescription("Mute microphone");
            host.identifyView(muteButton, "gofastr.rtc.mute");
            muteButton.setOnClickListener(v -> toggleMute());

            speakerButton = makeDockButton(activity, "Speaker");
            speakerButton.setContentDescription("Switch to speaker");
            host.identifyView(speakerButton, "gofastr.rtc.speaker");
            speakerButton.setOnClickListener(v -> toggleSpeaker());

            cameraButton = makeDockButton(activity, "Video");
            cameraButton.setContentDescription("Turn camera on");
            host.identifyView(cameraButton, "gofastr.rtc.camera");
            cameraButton.setOnClickListener(v -> toggleCamera());

            flipButton = makeDockButton(activity, "Flip");
            flipButton.setContentDescription("Flip camera");
            flipButton.setVisibility(View.GONE);
            host.identifyView(flipButton, "gofastr.rtc.flip");
            flipButton.setOnClickListener(v -> flipCamera());

            hangupButton = makeDockButton(activity, "Leave");
            hangupButton.setBackground(roundedBox(COLOR_CRIMSON, host.dp(22), 0, 0));
            hangupButton.setTextColor(0xFFFFFFFF);
            hangupButton.setContentDescription("Leave call");
            host.identifyView(hangupButton, "gofastr.rtc.hangup");
            hangupButton.setOnClickListener(v -> handleHangup(false));

            // Share screen and Microphone sit in a row of their own, so the
            // dock keeps its size with a large font.
            extrasRow = new LinearLayout(activity);
            extrasRow.setOrientation(LinearLayout.HORIZONTAL);
            extrasRow.setGravity(Gravity.CENTER);
            extrasRow.setVisibility(View.GONE);

            shareButton = makeDockButton(activity, "Share screen");
            shareButton.setContentDescription("Share your whole screen");
            shareButton.setVisibility(View.GONE);
            host.identifyView(shareButton, "gofastr.rtc.share");
            shareButton.setOnClickListener(v -> toggleShare());

            micButton = makeDockButton(activity, "Microphone");
            micButton.setContentDescription("Choose microphone");
            // Its description names the microphone in use, so a change is read out.
            micButton.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
            micButton.setVisibility(View.GONE);
            host.identifyView(micButton, "gofastr.rtc.microphone");
            micButton.setOnClickListener(v -> showMicPicker());

            addDockButton(extrasRow, micButton);
            addDockButton(extrasRow, shareButton);
            LinearLayout.LayoutParams extrasLp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            extrasLp.bottomMargin = host.dp(8);
            root.addView(extrasRow, extrasLp);

            addDockButton(dock, joinButton);
            addDockButton(dock, joinVideoButton);
            addDockButton(dock, muteButton);
            addDockButton(dock, speakerButton);
            addDockButton(dock, cameraButton);
            addDockButton(dock, flipButton);
            addDockButton(dock, hangupButton);

            root.addView(dock, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        }

        @Override
        public View view() {
            return root;
        }

        @Override
        public void update(JSONObject payload, Consumer<String> nextEmit) throws Exception {
            if (core.isDisposed()) {
                return;
            }
            RTCCore.SessionData next = parseSession(payload);
            this.emit = nextEmit;
            // Choosing the microphone is the app's decision. Without it the
            // stage has no control and routes sound as it always did.
            if (next.microphoneChoice && micChoice == null) {
                startMicChoice();
            } else if (!next.microphoneChoice && micChoice != null) {
                stopMicChoice();
                micChoice = null;
            }

            boolean wasJoined = core.isJoined();
            boolean restarted = core.applySession(next, bridge);
            if (!restarted) {
                if (next.answeredAt > 0L) {
                    startedEpochSeconds = next.answeredAt;
                }
                if ("ended".equals(next.state)) {
                    teardownWebViewOnly();
                    updateTimerLabel();
                }
                if (!hasReceivedLiveRoster) {
                    seedInitialPeers();
                }
                if (!next.screenShare && (core.isSharing() || core.isSharePending())) {
                    GofastrRTCScreen.stop(screenSink, "user");
                }
                updateChrome();
                syncGrid();
                joinWithToken();
                return;
            }

            if (wasJoined || webView != null) {
                teardownWebViewOnly();
            }
            isFlippingCamera = false;
            isTogglingCamera = false;
            controlSeq = 0;
            pendingControlSeq = 0;
            cameraControlSeq = 0;
            flipControlSeq = 0;
            hasAnyLiveWebVideo = false;
            hasReceivedLiveRoster = false;
            tileViewsById.clear();
            renderedPeerIds.clear();
            startedEpochSeconds = resolveStartEpoch(next);

            seedInitialPeers();
            updateChrome();
            updateTimerLabel();
            syncGrid();
            joinWithToken();
        }

        // A new stage is resumed right after it is mounted, unless the app is
        // paused. Then the token is used up, and the person has to tap.
        private void joinWithToken() {
            if (resumed) {
                takeJoinToken();
            } else {
                host.post(this::takeJoinToken);
            }
        }

        private void takeJoinToken() {
            if (core.takeJoinToken(resumed && !host.leftSinceAction(), host.lastActionID())) {
                joinCall(core.session().startVideo);
            }
        }

        @Override
        public void resume() {
            if (core.isDisposed() || core.session() == null) {
                return;
            }
            resumed = true;
            host.removeCallbacks(owedSuspend);
            host.removeCallbacks(consentTimeout);
            core.resume();
            if (core.takeCameraOwed() && !core.isCameraOn() && !core.isSharing() && !core.isSharePending()) {
                toggleCamera();
            }
            updateChrome();
            updateTimerLabel();
            takeJoinToken();
        }

        @Override
        public void suspend() {
            resumed = false;
            // Sharing is for showing another app, so a share keeps the call.
            // So does the system's question about one, which also pauses the app.
            if (core.deferSuspend()) {
                if (core.isSharePending()) {
                    host.postDelayed(consentTimeout, CONSENT_WAIT_MS);
                }
                return;
            }
            pauseCall();
        }

        private void pauseCall() {
            stopClock();
            cancelPoll();
            // Fully release all media tracks, peer connections, Go signaling, and audio routing.
            core.suspend(bridge);
            teardownWebViewOnly();
            updateChrome();
            updateTimerLabel();
            syncGrid();
        }

        @Override
        public void dispose() {
            if (core.isDisposed()) {
                return;
            }
            stopClock();
            cancelPoll();
            host.removeCallbacks(owedSuspend);
            host.removeCallbacks(consentTimeout);
            core.dispose(bridge);
            teardownWebViewOnly();
            stopMicChoice();
            signalExecutor.shutdownNow();
        }

        private long resolveStartEpoch(RTCCore.SessionData s) {
            if (s.answeredAt > 0L) {
                return s.answeredAt;
            }
            if (s.startedAt > 0L) {
                return s.startedAt;
            }
            return System.currentTimeMillis() / 1000L;
        }

        private void startClock() {
            if (clockRunning || core.isDisposed()) {
                return;
            }
            clockRunning = true;
            updateTimerLabel();
            host.postDelayed(clockTick, 1000L);
        }

        private void stopClock() {
            clockRunning = false;
            host.removeCallbacks(clockTick);
        }

        // Connects off the UI thread. The executor runs one task at a time, so the
        // first poll follows the connect.
        private void startSignaling() {
            RTCCore.Bridge background = new RTCCore.Bridge() {
                @Override
                public String connect(String sigSession) {
                    signalExecutor.execute(() -> bridge.connect(sigSession));
                    return "";
                }

                @Override
                public String send(String sigSession, String message) {
                    return bridge.send(sigSession, message);
                }

                @Override
                public String poll(String sigSession) {
                    return bridge.poll(sigSession);
                }

                @Override
                public void close(String sigSession) {
                    bridge.close(sigSession);
                }
            };
            if (core.engineReady(background)) {
                schedulePoll();
            }
        }

        private void schedulePoll() {
            if (pollScheduled || core.isDisposed() || !core.isJoined() || core.activeRelaySession().isEmpty()) {
                return;
            }
            pollScheduled = true;
            host.postDelayed(pollTick, 60L);
        }

        private void cancelPoll() {
            pollScheduled = false;
            host.removeCallbacks(pollTick);
        }

        private void joinCall(boolean wantVideo) {
            RTCCore.SessionData session = core.session();
            if (core.isDisposed() || session == null) {
                return;
            }
            if (!core.requestJoin(wantVideo)) {
                updateChrome();
                return;
            }
            startedEpochSeconds = resolveStartEpoch(session);
            startClock();
            if (micChoice != null) {
                // A remembered headset that is connected beats the speaker.
                micChoice.setMics(listMics());
                micChoice.setSpeakerOn(core.isSpeakerOn());
                micChoice.callStarts();
                core.setSpeakerOn(micChoice.speakerOn());
                if (micChoice.chosenMissing()) {
                    core.setStageNotice(RTCCore.MIC_GONE_NOTICE);
                }
            }
            configureAudioRouting(core.isSpeakerOn());
            startWebRTCEngine();
            seedInitialPeers();
            updateChrome();
            updateTimerLabel();
            syncGrid();
        }

        private void teardownWebViewOnly() {
            stopClock();
            cancelPoll();
            // The share ends with the call.
            GofastrRTCScreen.stop(screenSink, "ended");
            engineSharing = false;
            isFlippingCamera = false;
            isTogglingCamera = false;
            pendingControlSeq = 0;
            cameraControlSeq = 0;
            flipControlSeq = 0;
            hasAnyLiveWebVideo = false;
            if (webView != null) {
                final WebView wv = webView;
                webView = null;
                wv.removeJavascriptInterface("GofastrRTCBridge");
                wv.setWebChromeClient(null);
                wv.setWebViewClient(new WebViewClient());
                wv.setAlpha(0f);
                final boolean[] finished = {false};
                final Runnable finalize = () -> {
                    if (finished[0]) {
                        return;
                    }
                    finished[0] = true;
                    try {
                        wv.stopLoading();
                        wv.loadUrl("about:blank");
                        ViewGroup parent = (ViewGroup) wv.getParent();
                        if (parent != null) {
                            parent.removeView(wv);
                        }
                        wv.destroy();
                    } catch (RuntimeException ignored) {
                    }
                };
                try {
                    wv.evaluateJavascript("window.__gofastrRTC && window.__gofastrRTC.hangup();", value -> finalize.run());
                    host.postDelayed(finalize, 150L);
                } catch (RuntimeException ignored) {
                    finalize.run();
                }
            }
            webVideoHost.setAlpha(0f);
            gridContainer.bringToFront();
            restoreAudioRouting();
        }

        @SuppressWarnings("deprecation")
        private void configureAudioRouting(boolean speakerOn) {
            try {
                AudioManager audio = (AudioManager) host.activity().getSystemService(Context.AUDIO_SERVICE);
                if (audio == null) {
                    return;
                }
                audio.setMode(AudioManager.MODE_IN_COMMUNICATION);
                audioConfigured = true;
                RTCCore.Mic mic = micChoice == null ? null : micChoice.active();
                boolean headset = mic != null && mic.kind != RTCCore.Mic.PHONE;
                if (Build.VERSION.SDK_INT >= 31) {
                    // Android 12 names the device of a call. A headset is named,
                    // and so is the phone while a headset is connected.
                    AudioDeviceInfo target = null;
                    if (headset || (mic != null && micChoice.hasHeadset())) {
                        target = communicationDevice(audio, mic, speakerOn);
                    }
                    if (target != null) {
                        communicationDeviceSet = audio.setCommunicationDevice(target);
                        return;
                    }
                    if (communicationDeviceSet) {
                        communicationDeviceSet = false;
                        audio.clearCommunicationDevice();
                    }
                    audio.setSpeakerphoneOn(speakerOn);
                    return;
                }
                if (headset && mic.kind == RTCCore.Mic.BLUETOOTH) {
                    audio.setSpeakerphoneOn(false);
                    // Each start needs its own stop, so it is started once.
                    if (!scoStarted) {
                        scoStarted = true;
                        audio.startBluetoothSco();
                    }
                    audio.setBluetoothScoOn(true);
                    return;
                }
                stopSco(audio);
                audio.setSpeakerphoneOn(speakerOn);
            } catch (RuntimeException ignored) {
            }
        }

        @SuppressWarnings("deprecation")
        private void stopSco(AudioManager audio) {
            if (scoStarted) {
                scoStarted = false;
                audio.setBluetoothScoOn(false);
                audio.stopBluetoothSco();
            }
        }

        /** The Android 12 device for a microphone, or null to leave routing to the system. */
        private static AudioDeviceInfo communicationDevice(AudioManager audio, RTCCore.Mic mic, boolean speakerOn) {
            if (Build.VERSION.SDK_INT < 31) {
                return null;
            }
            AudioDeviceInfo earpiece = null;
            AudioDeviceInfo speaker = null;
            for (AudioDeviceInfo device : audio.getAvailableCommunicationDevices()) {
                RTCCore.Mic candidate = micOf(device);
                if (candidate == null) {
                    continue;
                }
                if (candidate.kind != RTCCore.Mic.PHONE) {
                    if (candidate.key.equals(mic.key)) {
                        return device;
                    }
                } else if (device.getType() == AudioDeviceInfo.TYPE_BUILTIN_SPEAKER) {
                    speaker = device;
                } else {
                    earpiece = device;
                }
            }
            if (mic.kind != RTCCore.Mic.PHONE) {
                return null;
            }
            return speakerOn || earpiece == null ? speaker : earpiece;
        }

        /** The microphone a device stands for, or null if a call cannot use it. */
        private static RTCCore.Mic micOf(AudioDeviceInfo device) {
            String name = device.getProductName() == null ? "" : device.getProductName().toString();
            switch (device.getType()) {
                case AudioDeviceInfo.TYPE_BUILTIN_EARPIECE:
                case AudioDeviceInfo.TYPE_BUILTIN_SPEAKER:
                case AudioDeviceInfo.TYPE_BUILTIN_MIC:
                    return new RTCCore.Mic(RTCCore.Mic.PHONE, "");
                case AudioDeviceInfo.TYPE_WIRED_HEADSET:
                    return new RTCCore.Mic(RTCCore.Mic.WIRED, "");
                case AudioDeviceInfo.TYPE_USB_HEADSET:
                    return new RTCCore.Mic(RTCCore.Mic.USB, name);
                case AudioDeviceInfo.TYPE_BLUETOOTH_SCO:
                case AudioDeviceInfo.TYPE_BLE_HEADSET:
                    return new RTCCore.Mic(RTCCore.Mic.BLUETOOTH, name);
                default:
                    return null;
            }
        }

        /** Lists microphones by name. It opens none of them. */
        private List<RTCCore.Mic> listMics() {
            List<RTCCore.Mic> mics = new ArrayList<>();
            try {
                AudioManager audio = (AudioManager) host.activity().getSystemService(Context.AUDIO_SERVICE);
                if (audio == null) {
                    return mics;
                }
                if (Build.VERSION.SDK_INT >= 31) {
                    for (AudioDeviceInfo device : audio.getAvailableCommunicationDevices()) {
                        RTCCore.Mic mic = micOf(device);
                        if (mic != null) {
                            mics.add(mic);
                        }
                    }
                    return mics;
                }
                boolean wired = false;
                for (AudioDeviceInfo device : audio.getDevices(AudioManager.GET_DEVICES_INPUTS)) {
                    RTCCore.Mic mic = micOf(device);
                    if (mic != null) {
                        wired = wired || mic.kind == RTCCore.Mic.WIRED || mic.kind == RTCCore.Mic.USB;
                        mics.add(mic);
                    }
                }
                if (wired) {
                    // Before Android 12 a plugged headset always takes the call
                    // from the phone, so the phone is not a choice.
                    mics.removeIf(mic -> mic.kind == RTCCore.Mic.PHONE);
                }
            } catch (RuntimeException ignored) {
            }
            return mics;
        }

        private void startMicChoice() {
            Activity activity = host.activity();
            String remembered = "";
            try {
                remembered = activity.getSharedPreferences(MIC_PREFS, Context.MODE_PRIVATE).getString(MIC_PREF_KEY, "");
            } catch (RuntimeException ignored) {
            }
            micChoice = new RTCCore.MicChoice(remembered, false);
            micChoice.setMics(listMics());
            deviceCallback = new AudioDeviceCallback() {
                @Override
                public void onAudioDevicesAdded(AudioDeviceInfo[] added) {
                    host.post(StageView.this::refreshMics);
                }

                @Override
                public void onAudioDevicesRemoved(AudioDeviceInfo[] removed) {
                    host.post(StageView.this::refreshMics);
                }
            };
            try {
                AudioManager audio = (AudioManager) activity.getSystemService(Context.AUDIO_SERVICE);
                if (audio != null) {
                    audio.registerAudioDeviceCallback(deviceCallback, null);
                }
            } catch (RuntimeException ignored) {
            }
        }

        private void stopMicChoice() {
            if (micDialog != null) {
                micDialog.dismiss();
                micDialog = null;
            }
            if (deviceCallback == null) {
                return;
            }
            try {
                AudioManager audio = (AudioManager) host.activity().getSystemService(Context.AUDIO_SERVICE);
                if (audio != null) {
                    audio.unregisterAudioDeviceCallback(deviceCallback);
                }
            } catch (RuntimeException ignored) {
            }
            deviceCallback = null;
        }

        // A headset was connected or taken away.
        private void refreshMics() {
            if (core.isDisposed() || micChoice == null) {
                return;
            }
            boolean gone = micChoice.setMics(listMics());
            if (core.isJoined()) {
                if (gone) {
                    core.setStageNotice(RTCCore.MIC_GONE_NOTICE);
                }
                configureAudioRouting(core.isSpeakerOn());
            }
            if (micDialog != null && !micChoice.visible()) {
                micDialog.dismiss();
                micDialog = null;
            }
            updateChrome();
        }

        private void showMicPicker() {
            if (core.isDisposed() || micChoice == null || !micChoice.visible() || micDialog != null) {
                return;
            }
            final List<RTCCore.Mic> mics = micChoice.mics();
            String[] labels = new String[mics.size()];
            int current = -1;
            RTCCore.Mic active = micChoice.active();
            for (int i = 0; i < labels.length; i++) {
                labels[i] = mics.get(i).label;
                if (active != null && active.key.equals(mics.get(i).key)) {
                    current = i;
                }
            }
            micDialog = new AlertDialog.Builder(host.activity())
                    .setTitle("Microphone")
                    .setSingleChoiceItems(labels, current, (dialog, which) -> {
                        dialog.dismiss();
                        if (which >= 0 && which < mics.size()) {
                            chooseMic(mics.get(which));
                        }
                    })
                    .setNegativeButton("Cancel", null)
                    .setOnDismissListener(dialog -> micDialog = null)
                    .show();
        }

        // Changes the route only. The call and its mute stay as they are.
        private void chooseMic(RTCCore.Mic mic) {
            if (core.isDisposed() || micChoice == null || !micChoice.choose(mic.key)) {
                return;
            }
            try {
                host.activity().getSharedPreferences(MIC_PREFS, Context.MODE_PRIVATE)
                        .edit().putString(MIC_PREF_KEY, mic.key).apply();
            } catch (RuntimeException ignored) {
            }
            core.setSpeakerOn(micChoice.speakerOn());
            core.clearStageNotice();
            if (core.isJoined()) {
                configureAudioRouting(core.isSpeakerOn());
            }
            updateChrome();
        }

        private void toggleShare() {
            if (core.isDisposed()) {
                return;
            }
            if (core.isSharing() || core.isSharePending()) {
                GofastrRTCScreen.stop(screenSink, "user");
                return;
            }
            if (!core.beginShare(screenDeclared)) {
                return;
            }
            cameraBeforeShare = core.isCameraOn();
            core.clearStageNotice();
            if (!GofastrRTCScreen.request(host.activity(), screenSink)) {
                core.shareEnded();
                core.setStageNotice("Screen sharing is not available");
            }
            updateChrome();
        }

        @SuppressWarnings("deprecation")
        private void restoreAudioRouting() {
            if (!audioConfigured) {
                return;
            }
            audioConfigured = false;
            try {
                AudioManager audio = (AudioManager) host.activity().getSystemService(Context.AUDIO_SERVICE);
                if (audio != null) {
                    stopSco(audio);
                    if (Build.VERSION.SDK_INT >= 31 && communicationDeviceSet) {
                        communicationDeviceSet = false;
                        audio.clearCommunicationDevice();
                    }
                    audio.setSpeakerphoneOn(false);
                    audio.setMode(AudioManager.MODE_NORMAL);
                }
            } catch (RuntimeException ignored) {
            }
        }

        private void seedInitialPeers() {
            peers.clear();
            RTCCore.SessionData session = core.session();
            if (session == null) {
                return;
            }
            String viewerName = session.viewerName.isEmpty() ? "You" : session.viewerName;
            if (!session.participants.isEmpty()) {
                for (RTCCore.ParticipantData p : session.participants) {
                    if (!session.viewerId.isEmpty() && session.viewerId.equals(p.id)) {
                        continue;
                    }
                    peers.add(new PeerVisual(
                            p.id,
                            p.name.isEmpty() ? "Participant" : p.name,
                            false, false, false, false,
                            session.offlineMode ? "offline" : (core.isJoined() ? "connecting" : core.phase())));
                }
            } else if (!session.isHuddle()) {
                String remoteName = session.title.isEmpty() ? "Participant" : session.title;
                String remoteState = session.offlineMode
                        ? "offline"
                        : ("ringing".equals(session.state) ? "ringing" : (core.isJoined() ? "connecting" : "ready"));
                peers.add(new PeerVisual("remote", remoteName, false, false, false, false, remoteState));
            }
            if (session.isHuddle() || peers.isEmpty()) {
                peers.add(new PeerVisual(
                        "self", viewerName, true, core.isMuted(), core.isCameraOn(), false,
                        session.offlineMode ? "offline" : (core.isJoined() ? "connected" : "ready")));
            }
        }

        private void sendEngineControl(final int seq, final String call) {
            if (webView == null || core.isDisposed()) {
                if (flipControlSeq == seq) isFlippingCamera = false;
                if (cameraControlSeq == seq) isTogglingCamera = false;
                if (pendingControlSeq == seq) pendingControlSeq = 0;
                return;
            }
            String js = "(function(){if(!window.__gofastrRTC)return false;window.__gofastrRTC." + call + ";return true;})()";
            try {
                webView.evaluateJavascript(js, value -> {
                    if (core.isDisposed()) return;
                    if (!"true".equals(value)) {
                        if (flipControlSeq == seq) isFlippingCamera = false;
                        if (cameraControlSeq == seq) isTogglingCamera = false;
                        if (pendingControlSeq == seq) pendingControlSeq = 0;
                        updateChrome();
                    }
                });
            } catch (RuntimeException ignored) {
                if (flipControlSeq == seq) isFlippingCamera = false;
                if (cameraControlSeq == seq) isTogglingCamera = false;
                if (pendingControlSeq == seq) pendingControlSeq = 0;
            }
        }

        private void deliverPolledSignaling(String rawJson) {
            if (rawJson == null || rawJson.isEmpty() || webView == null || core.isDisposed()) {
                return;
            }
            try {
                JSONObject res = new JSONObject(rawJson);
                if (!res.optBoolean("ok", false)) {
                    core.setPhase("disconnected");
                    String err = optStr(res, "error");
                    core.setNoticeText(err.isEmpty() ? "Signaling disconnected" : err);
                    updateChrome();
                    JSONObject closed = new JSONObject();
                    closed.put("state", "closed");
                    closed.put("error", err);
                    evalEngine("window.__gofastrRTC && window.__gofastrRTC.onGoSignalState("
                            + RTCCore.escapeJSONForScript(closed.toString()) + ");");
                    return;
                }
                String st = optStr(res, "state");
                int code = res.optInt("closeCode", 0);
                String err = optStr(res, "error");
                JSONArray messages = res.optJSONArray("messages");
                if (messages != null) {
                    for (int i = 0; i < messages.length(); i++) {
                        String msg = messages.optString(i, "");
                        if (!msg.isEmpty() && msg.getBytes(StandardCharsets.UTF_8).length <= RTCCore.MAX_SIGNAL_MSG_BYTES) {
                            String arg = RTCCore.escapeJSONForScript(JSONObject.quote(msg));
                            evalEngine("window.__gofastrRTC && window.__gofastrRTC.onGoSignal(" + arg + ");");
                        }
                    }
                }
                if (!st.isEmpty()) {
                    JSONObject statePayload = new JSONObject();
                    statePayload.put("state", st);
                    statePayload.put("closeCode", code);
                    statePayload.put("error", err);
                    String arg = RTCCore.escapeJSONForScript(statePayload.toString());
                    evalEngine("window.__gofastrRTC && window.__gofastrRTC.onGoSignalState(" + arg + ");");
                }
            } catch (JSONException ignored) {
            }
        }

        private void toggleMute() {
            if (core.isDisposed()) {
                return;
            }
            boolean nextMuted = !core.isMuted();
            core.clearStageNotice();
            core.setMuted(nextMuted);
            for (PeerVisual peer : peers) {
                if (peer.isSelf) {
                    peer.muted = nextMuted;
                    if (nextMuted) {
                        peer.speaking = false;
                    }
                }
            }
            RTCCore.SessionData session = core.session();
            if (session != null && !session.offlineMode && webView != null && core.isJoined()) {
                int seq = ++controlSeq;
                pendingControlSeq = seq;
                sendEngineControl(seq, "setMuted(" + (nextMuted ? "true" : "false") + "," + seq + ")");
            }
            updateChrome();
            syncGrid();
        }

        private void toggleSpeaker() {
            if (core.isDisposed()) {
                return;
            }
            boolean nextSpeaker = !core.isSpeakerOn();
            core.clearStageNotice();
            core.setSpeakerOn(nextSpeaker);
            if (micChoice != null) {
                // The speaker belongs to the phone, and so does its microphone.
                micChoice.setSpeakerOn(nextSpeaker);
            }
            if (core.isJoined()) {
                configureAudioRouting(nextSpeaker);
            }
            updateChrome();
        }

        private void toggleCamera() {
            if (core.isDisposed() || isFlippingCamera || core.isSharing() || core.isSharePending()) {
                return;
            }
            RTCCore.SessionData session = core.session();
            if (session == null || (!core.isJoined() && !session.offlineMode)) {
                return;
            }
            boolean nextCam = !core.isCameraOn();
            core.clearStageNotice();
            core.setCameraOn(nextCam);
            for (PeerVisual peer : peers) {
                if (peer.isSelf) {
                    peer.video = nextCam;
                }
            }
            if (!session.offlineMode && webView != null) {
                int seq = ++controlSeq;
                pendingControlSeq = seq;
                cameraControlSeq = seq;
                isTogglingCamera = nextCam;
                sendEngineControl(seq, "setCamera(" + (nextCam ? "true" : "false") + "," + seq + ")");
            }
            updateChrome();
            syncGrid();
        }

        private void flipCamera() {
            if (core.isDisposed() || !core.isJoined() || !core.isCameraOn() || isFlippingCamera || isTogglingCamera) {
                return;
            }
            RTCCore.SessionData session = core.session();
            if (session != null && !session.offlineMode && webView != null) {
                int seq = ++controlSeq;
                pendingControlSeq = seq;
                flipControlSeq = seq;
                isFlippingCamera = true;
                sendEngineControl(seq, "flipCamera(" + seq + ")");
                updateChrome();
            }
        }

        private void handleHangup(boolean endForAll) {
            RTCCore.SessionData session = core.session();
            if (core.isDisposed() || session == null) {
                return;
            }
            String eventKey = endForAll ? session.endAllEvent : session.leaveEvent;
            Consumer<String> emitter = this.emit;
            core.markEnded(bridge);
            teardownWebViewOnly();
            updateChrome();
            updateTimerLabel();
            syncGrid();
            if (!eventKey.isEmpty() && emitter != null) {
                emitter.accept(eventKey);
            }
        }

        private void evalEngine(String script) {
            if (webView != null && !core.isDisposed()) {
                try {
                    webView.evaluateJavascript(script, null);
                } catch (RuntimeException ignored) {
                }
            }
        }

        private void updateTimerLabel() {
            RTCCore.SessionData session = core.session();
            if (session == null) {
                return;
            }
            String phase = core.phase();
            if ("ended".equals(phase)) {
                timerView.setText("Ended");
                return;
            }
            if (!core.isJoined()) {
                if (session.offlineMode) {
                    timerView.setText("Offline");
                } else if (session.incoming) {
                    timerView.setText("Incoming");
                } else {
                    timerView.setText("Not joined");
                }
                return;
            }
            if (!session.offlineMode && "ringing".equals(session.state) && !"connected".equals(phase)
                    && !"disconnected".equals(phase)) {
                timerView.setText("Ringing\u2026");
                return;
            }
            long now = System.currentTimeMillis() / 1000L;
            timerView.setText(RTCCore.formatDuration(now - startedEpochSeconds));
        }

        private void updateChrome() {
            RTCCore.SessionData session = core.session();
            if (session == null) {
                return;
            }
            String phase = core.phase();
            boolean joined = core.isJoined();
            boolean isRinging = session.incoming;
            boolean canJoin = !joined && !"ended".equals(phase) && !session.offlineMode && session.hasSignalingTarget();

            String fallbackTitle = session.isHuddle() ? "Huddle" : "Voice Call";
            titleView.setText(session.title.isEmpty() ? fallbackTitle : session.title);
            endAllButton.setVisibility(session.canEndAll ? View.VISIBLE : View.GONE);

            String leaveLabel = (!joined && isRinging) ? "Decline" : (session.isHuddle() ? "Leave" : "End");
            hangupButton.setText(leaveLabel);
            hangupButton.setContentDescription((!joined && isRinging)
                    ? "Decline incoming call"
                    : (session.isHuddle() ? "Leave huddle" : "End call"));

            joinButton.setVisibility(canJoin ? View.VISIBLE : View.GONE);
            String joinText = isRinging ? "Answer" : (session.isHuddle() ? "Join Huddle" : "Join Call");
            joinButton.setText(joinText);
            joinButton.setContentDescription(isRinging
                    ? "Answer call"
                    : (session.isHuddle() ? "Join huddle" : "Join call"));
            joinVideoButton.setVisibility((canJoin && isRinging && session.isVideo()) ? View.VISIBLE : View.GONE);

            if (core.isCameraOn() || hasAnyLiveWebVideo) {
                modeBadge.setText(session.isHuddle() ? "Huddle \u00b7 Video" : "Video");
            } else {
                modeBadge.setText(session.isHuddle() ? "Huddle" : "Voice");
            }

            String conn = session.connectionLabel.isEmpty()
                    ? (session.offlineMode ? "Offline" : "Live")
                    : session.connectionLabel;
            int peopleCount = Math.max(peers.size(), Math.max(1, session.participants.size()));

            String statusText;
            int statusColor;
            int statusBg;
            switch (phase) {
                case "connected":
                    statusText = session.isHuddle()
                            ? "Huddle \u00b7 " + peopleCount + (peopleCount == 1 ? " person" : " people")
                            : "Connected \u00b7 " + conn;
                    statusColor = COLOR_EMERALD;
                    statusBg = COLOR_EMERALD_SOFT;
                    break;
                case "ready":
                    statusText = session.isHuddle() ? "Ready to Join Huddle" : "Ready to Join";
                    statusColor = COLOR_INDIGO;
                    statusBg = COLOR_INDIGO_SOFT;
                    break;
                case "offline":
                    statusText = "Offline Mode \u00b7 Not Connected";
                    statusColor = COLOR_AMBER;
                    statusBg = COLOR_AMBER_SOFT;
                    break;
                case "ended":
                    statusText = "Ended";
                    statusColor = COLOR_MUTED;
                    statusBg = COLOR_TILE_SOFT;
                    break;
                case "disconnected":
                    statusText = "Disconnected";
                    statusColor = COLOR_CRIMSON;
                    statusBg = COLOR_CRIMSON_SOFT;
                    break;
                case "ringing":
                    statusText = joined ? "Ringing\u2026" : "Incoming Call";
                    statusColor = COLOR_AMBER;
                    statusBg = COLOR_AMBER_SOFT;
                    break;
                case "reconnecting":
                    statusText = "Reconnecting\u2026";
                    statusColor = COLOR_AMBER;
                    statusBg = COLOR_AMBER_SOFT;
                    break;
                default:
                    statusText = session.isHuddle() ? "Joining Huddle\u2026"
                            : ("ringing".equals(session.state) ? "Ringing\u2026" : "Connecting\u2026");
                    statusColor = COLOR_INDIGO;
                    statusBg = COLOR_INDIGO_SOFT;
                    break;
            }
            statusLabel.setText(statusText);
            statusLabel.setTextColor(statusColor);
            statusDot.setBackground(roundedBox(statusColor, host.dp(3), 0, 0));
            statusPill.setBackground(roundedBox(statusBg, host.dp(10), 0, 0));

            String notice = core.noticeText();
            if (notice.isEmpty()) {
                noticeView.setVisibility(View.GONE);
            } else {
                noticeView.setText(notice);
                noticeView.setVisibility(View.VISIBLE);
            }

            boolean muted = core.isMuted();
            boolean speaker = core.isSpeakerOn();
            boolean cam = core.isCameraOn();

            muteButton.setVisibility("ended".equals(phase) ? View.GONE : View.VISIBLE);
            styleToggleButton(muteButton, muted ? "Unmute" : "Mute", muted);
            muteButton.setContentDescription(muted ? "Unmute microphone" : "Mute microphone");

            speakerButton.setVisibility((joined || session.offlineMode) ? View.VISIBLE : View.GONE);
            styleToggleButton(speakerButton, speaker ? "Speaker" : "Earpiece", speaker);
            speakerButton.setContentDescription(speaker ? "Switch to earpiece" : "Switch to speaker");

            cameraButton.setVisibility((joined || session.offlineMode) ? View.VISIBLE : View.GONE);
            styleToggleButton(cameraButton, cam ? "Cam On" : "Cam Off", cam);
            cameraButton.setContentDescription(cam ? "Turn camera off" : "Turn camera on");
            boolean sharing = core.isSharing();
            boolean sharePending = core.isSharePending();
            boolean cameraReady = !isFlippingCamera && !sharing && !sharePending;
            cameraButton.setEnabled(cameraReady);
            cameraButton.setAlpha(cameraReady ? 1f : 0.65f);
            if (sharing) {
                cameraButton.setContentDescription("Camera is off while you share your screen");
            }

            boolean showShare = sharing || sharePending || core.canShare(screenDeclared);
            shareButton.setVisibility(showShare ? View.VISIBLE : View.GONE);
            styleToggleButton(shareButton, sharing ? "Stop sharing" : "Share screen", sharing);
            shareButton.setContentDescription(sharing ? "Stop sharing your screen" : "Share your whole screen");
            shareButton.setEnabled(!sharePending);
            shareButton.setAlpha(sharePending ? 0.65f : 1f);
            sharingBanner.setVisibility(sharing ? View.VISIBLE : View.GONE);

            boolean showMic = micChoice != null && micChoice.visible() && !"ended".equals(phase) && !session.offlineMode;
            micButton.setVisibility(showMic ? View.VISIBLE : View.GONE);
            RTCCore.Mic activeMic = micChoice == null ? null : micChoice.active();
            micButton.setContentDescription(activeMic == null
                    ? "Choose microphone"
                    : "Choose microphone. Using " + activeMic.label);
            extrasRow.setVisibility(showShare || showMic ? View.VISIBLE : View.GONE);

            flipButton.setVisibility((cam && joined) ? View.VISIBLE : View.GONE);
            boolean flipReady = cam && joined && !isFlippingCamera && !isTogglingCamera;
            flipButton.setEnabled(flipReady);
            flipButton.setAlpha(flipReady ? 1f : 0.45f);

            webVideoHost.setVisibility(View.VISIBLE);
            webVideoHost.setAlpha(hasAnyLiveWebVideo ? 1f : 0f);
            if (hasAnyLiveWebVideo) {
                webVideoHost.bringToFront();
            } else {
                gridContainer.bringToFront();
            }
            if ("ended".equals(phase)) {
                timerView.setText("Ended");
            }
        }

        private void syncGrid() {
            Activity activity = host.activity();
            RTCCore.SessionData session = core.session();

            List<PeerVisual> display = new ArrayList<>(peers);
            if (display.isEmpty()) {
                String viewerName = (session != null && !session.viewerName.isEmpty()) ? session.viewerName : "You";
                display.add(new PeerVisual("self", viewerName, true, core.isMuted(), core.isCameraOn(), false, core.phase()));
            }

            boolean compact = display.size() > 2;
            List<String> nextIds = new ArrayList<>(display.size());
            for (PeerVisual peer : display) {
                nextIds.add(peer.id);
                ParticipantTileHolder holder = tileViewsById.get(peer.id);
                if (holder == null) {
                    holder = createParticipantTile(activity, peer, compact);
                    tileViewsById.put(peer.id, holder);
                } else {
                    patchParticipantTile(holder, peer, compact);
                }
            }

            if (nextIds.equals(renderedPeerIds)) {
                return;
            }

            Set<String> keep = new HashSet<>(nextIds);
            tileViewsById.entrySet().removeIf(entry -> !keep.contains(entry.getKey()));

            for (int i = 0; i < gridContainer.getChildCount(); i++) {
                View child = gridContainer.getChildAt(i);
                if (child instanceof ViewGroup) {
                    ((ViewGroup) child).removeAllViews();
                }
            }
            gridContainer.removeAllViews();

            int cols = display.size() <= 2 ? 1 : 2;
            int idx = 0;
            while (idx < display.size()) {
                LinearLayout row = new LinearLayout(activity);
                row.setOrientation(LinearLayout.HORIZONTAL);
                LinearLayout.LayoutParams rowLp = new LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f);
                if (idx > 0) {
                    rowLp.topMargin = host.dp(10);
                }
                for (int c = 0; c < cols && idx < display.size(); c++) {
                    ParticipantTileHolder holder = tileViewsById.get(display.get(idx).id);
                    if (holder != null) {
                        ViewGroup oldParent = (ViewGroup) holder.tile.getParent();
                        if (oldParent != null) {
                            oldParent.removeView(holder.tile);
                        }
                        LinearLayout.LayoutParams tileLp = new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.MATCH_PARENT, 1f);
                        if (c > 0) {
                            tileLp.leftMargin = host.dp(10);
                        }
                        row.addView(holder.tile, tileLp);
                    }
                    idx++;
                }
                gridContainer.addView(row, rowLp);
            }
            renderedPeerIds.clear();
            renderedPeerIds.addAll(nextIds);
        }

        private ParticipantTileHolder createParticipantTile(Activity activity, PeerVisual peer, boolean compact) {
            LinearLayout tile = new LinearLayout(activity);
            tile.setOrientation(LinearLayout.VERTICAL);
            tile.setGravity(Gravity.CENTER);
            tile.setPadding(host.dp(12), host.dp(16), host.dp(12), host.dp(12));

            int avatarPx = host.dp(compact ? 54 : 76);
            TextView avatar = new TextView(activity);
            avatar.setGravity(Gravity.CENTER);
            avatar.setTextColor(0xFFFFFFFF);
            avatar.setTypeface(Typeface.DEFAULT_BOLD);
            tile.addView(avatar, new LinearLayout.LayoutParams(avatarPx, avatarPx));

            TextView caption = new TextView(activity);
            caption.setTextColor(COLOR_INK);
            caption.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f);
            caption.setTypeface(Typeface.DEFAULT_BOLD);
            caption.setBackground(roundedBox(0x75000000, host.dp(10), 0, 0));
            caption.setPadding(host.dp(9), host.dp(4), host.dp(9), host.dp(4));
            LinearLayout.LayoutParams capLp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            capLp.topMargin = host.dp(10);
            tile.addView(caption, capLp);

            ParticipantTileHolder holder = new ParticipantTileHolder(tile, avatar, caption, compact);
            patchParticipantTile(holder, peer, compact);
            return holder;
        }

        private void patchParticipantTile(ParticipantTileHolder holder, PeerVisual peer, boolean compact) {
            boolean activeSpeaking = peer.speaking && !peer.muted;
            int avatarPx = host.dp(compact ? 54 : 76);
            if (holder.compact != compact) {
                holder.compact = compact;
                ViewGroup.LayoutParams lp = holder.avatar.getLayoutParams();
                if (lp != null) {
                    lp.width = avatarPx;
                    lp.height = avatarPx;
                    holder.avatar.setLayoutParams(lp);
                }
            }
            holder.tile.setBackground(roundedBox(
                    COLOR_TILE,
                    host.dp(18),
                    activeSpeaking ? host.dp(2) : host.dp(1),
                    activeSpeaking ? COLOR_EMERALD : COLOR_BORDER));

            holder.avatar.setText(RTCCore.initials(peer.name));
            holder.avatar.setTextSize(TypedValue.COMPLEX_UNIT_SP, compact ? 18 : 24);
            int avatarFill = peer.isSelf ? 0x527F88F8 : 0xFF404573;
            holder.avatar.setBackground(roundedBox(
                    avatarFill,
                    avatarPx / 2,
                    activeSpeaking ? host.dp(2) : 0,
                    COLOR_EMERALD));

            StringBuilder label = new StringBuilder();
            if (peer.muted) {
                label.append("[Muted] ");
            } else if (activeSpeaking) {
                label.append("[Speaking] ");
            }
            label.append(peer.isSelf ? peer.name + " (You)" : peer.name);
            holder.caption.setText(label.toString());
        }

        private void applyWebPermissionGrant(
                PermissionRequest request,
                WebView owner,
                int engineGen,
                android.net.Uri origin,
                boolean wantAudio,
                boolean wantVideo,
                boolean audioGranted,
                boolean videoGranted) {
            if (core.isDisposed() || owner != webView || engineGen != core.generation() || origin == null) {
                try {
                    request.deny();
                } catch (RuntimeException ignored) {
                }
                return;
            }
            boolean allowed = core.canGrantWebPermission(
                    origin.getScheme(), origin.getHost(), origin.getPort(), origin.getUserInfo(),
                    wantAudio, wantVideo, audioGranted, videoGranted);
            if (!allowed) {
                try {
                    request.deny();
                } catch (RuntimeException ignored) {
                }
                return;
            }
            List<String> granted = new ArrayList<>();
            if (wantAudio) {
                granted.add(PermissionRequest.RESOURCE_AUDIO_CAPTURE);
            }
            if (wantVideo) {
                granted.add(PermissionRequest.RESOURCE_VIDEO_CAPTURE);
            }
            try {
                request.grant(granted.toArray(new String[0]));
            } catch (RuntimeException ignored) {
            }
        }

        private void startWebRTCEngine() {
            RTCCore.SessionData session = core.session();
            if (session == null || core.isDisposed() || core.isSuspended() || !core.isJoined()) {
                return;
            }
            final int engineGen = core.generation();
            final WebView wv = new WebView(host.activity());
            wv.setBackgroundColor(0x00000000);
            WebSettings settings = wv.getSettings();
            settings.setJavaScriptEnabled(true);
            settings.setDomStorageEnabled(false);
            settings.setMediaPlaybackRequiresUserGesture(false);
            settings.setAllowFileAccess(false);
            settings.setAllowContentAccess(false);
            try {
                CookieManager.getInstance().setAcceptThirdPartyCookies(wv, false);
            } catch (RuntimeException ignored) {
            }

            wv.addJavascriptInterface(new EngineBridge(wv, engineGen), "GofastrRTCBridge");
            wv.setWebViewClient(new WebViewClient() {
                @Override
                public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
                    return true;
                }
            });
            wv.setWebChromeClient(new WebChromeClient() {
                @Override
                public void onPermissionRequest(PermissionRequest request) {
                    if (core.isDisposed() || request == null || wv != webView || engineGen != core.generation()
                            || !core.isJoined() || core.isSuspended()) {
                        if (request != null) {
                            try {
                                request.deny();
                            } catch (RuntimeException ignored) {
                            }
                        }
                        return;
                    }
                    final android.net.Uri origin = request.getOrigin();
                    if (origin == null || !RTCCore.isOpaqueEngineOrigin(
                            origin.getScheme(), origin.getHost(), origin.getPort(), origin.getUserInfo())) {
                        request.deny();
                        return;
                    }
                    String[] requested = request.getResources();
                    boolean wantAudio = false;
                    boolean wantVideo = false;
                    if (requested != null) {
                        for (String res : requested) {
                            if (PermissionRequest.RESOURCE_AUDIO_CAPTURE.equals(res)) {
                                wantAudio = true;
                            } else if (PermissionRequest.RESOURCE_VIDEO_CAPTURE.equals(res)) {
                                wantVideo = true;
                            }
                        }
                    }
                    if (!wantAudio && !wantVideo) {
                        request.deny();
                        return;
                    }
                    final boolean needAudio = wantAudio;
                    final boolean needVideo = wantVideo;
                    final boolean hasAudio = !needAudio || host.isPermissionGranted(Manifest.permission.RECORD_AUDIO);
                    final boolean hasVideo = !needVideo || host.isPermissionGranted(Manifest.permission.CAMERA);
                    if (hasAudio && hasVideo) {
                        applyWebPermissionGrant(request, wv, engineGen, origin, needAudio, needVideo, true, true);
                        return;
                    }
                    List<String> missing = new ArrayList<>();
                    for (String perm : RTCCore.requiredAndroidPermissions(needAudio, needVideo)) {
                        if (!host.isPermissionGranted(perm)) {
                            missing.add(perm);
                        }
                    }
                    host.requestExtensionPermissions(missing.toArray(new String[0]), grants -> {
                        boolean audioNow = hasAudio
                                || host.isPermissionGranted(Manifest.permission.RECORD_AUDIO)
                                || (grants != null && Boolean.TRUE.equals(grants.get(Manifest.permission.RECORD_AUDIO)));
                        boolean videoNow = hasVideo
                                || host.isPermissionGranted(Manifest.permission.CAMERA)
                                || (grants != null && Boolean.TRUE.equals(grants.get(Manifest.permission.CAMERA)));
                        applyWebPermissionGrant(request, wv, engineGen, origin, needAudio, needVideo, audioNow, videoNow);
                    });
                }
            });

            webVideoHost.addView(wv, new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
            webView = wv;

            // Always load under the opaque local engine origin (never session.serverUrl).
            wv.loadDataWithBaseURL(RTCCore.ENGINE_ORIGIN, buildEngineHTML(), "text/html", "UTF-8", null);
        }

        private final class EngineBridge {
            private final WebView owner;
            private final int generation;

            EngineBridge(WebView owner, int generation) {
                this.owner = owner;
                this.generation = generation;
            }

            @JavascriptInterface
            public void sendSignal(final String message) {
                if (message == null || message.isEmpty()
                        || message.getBytes(StandardCharsets.UTF_8).length > RTCCore.MAX_SIGNAL_MSG_BYTES) {
                    return;
                }
                final WebView bridgeOwner = this.owner;
                final int bridgeGen = this.generation;
                host.post(() -> {
                    if (core.isDisposed() || bridgeGen != core.generation() || bridgeOwner != webView
                            || !core.isJoined() || core.isSuspended()) {
                        return;
                    }
                    final String relaySession = core.activeRelaySession();
                    if (!relaySession.isEmpty()) {
                        signalExecutor.execute(() -> bridge.send(relaySession, message));
                    }
                });
            }

            /** The newest captured frame, once. Called by the engine page on its own thread. */
            @JavascriptInterface
            public String takeScreenFrame() {
                return GofastrRTCScreen.takeFrame();
            }

            @JavascriptInterface
            public void screenFrameDone() {
                GofastrRTCScreen.frameDone();
            }

            @JavascriptInterface
            public void postState(final String rawJson) {
                if (rawJson == null || rawJson.isEmpty()) {
                    return;
                }
                final WebView bridgeOwner = this.owner;
                final int bridgeGen = this.generation;
                host.post(() -> {
                    if (core.isDisposed() || bridgeGen != core.generation() || bridgeOwner != webView) {
                        return;
                    }
                    try {
                        JSONObject msg = new JSONObject(rawJson);
                        if (msg.optBoolean("engineReady", false)) {
                            startSignaling();
                            return;
                        }
                        if (msg.optBoolean("screenFailed", false)) {
                            GofastrRTCScreen.stop(screenSink, "failed");
                            return;
                        }
                        if (msg.has("sharing")) {
                            if (msg.optBoolean("sharing", false)) {
                                engineSharing = true;
                            } else if (engineSharing && core.isSharing()) {
                                // The engine let go of the screen, as when the room closed the call.
                                engineSharing = false;
                                GofastrRTCScreen.stop(screenSink, "ended");
                            }
                        }
                        int ackedSeq = msg.optInt("ackedControlSeq", 0);
                        boolean camBusy = msg.optBoolean("camBusy", false);
                        if (!camBusy && ackedSeq >= flipControlSeq) {
                            isFlippingCamera = false;
                        }
                        if (!camBusy && ackedSeq >= cameraControlSeq) {
                            isTogglingCamera = false;
                        }
                        boolean controlsSettled = ackedSeq >= pendingControlSeq;
                        boolean cameraSettled = !camBusy && ackedSeq >= cameraControlSeq && ackedSeq >= flipControlSeq;
                        if (controlsSettled && msg.has("localMuted") && !msg.isNull("localMuted")) {
                            core.setMuted(msg.optBoolean("localMuted", core.isMuted()));
                        }
                        if (controlsSettled && cameraSettled && msg.has("localCamera") && !msg.isNull("localCamera")) {
                            core.setCameraOn(msg.optBoolean("localCamera", core.isCameraOn()));
                        }
                        String nextPhase = optStr(msg, "phase");
                        if (!nextPhase.isEmpty()) {
                            core.setPhase(nextPhase);
                        }
                        if (msg.has("notice") && !msg.isNull("notice")) {
                            core.setEngineNotice(optStr(msg, "notice"));
                        }
                        // The room closed the call while the system was still asking.
                        if (("disconnected".equals(core.phase()) || "ended".equals(core.phase()))
                                && (core.isSharing() || core.isSharePending())) {
                            GofastrRTCScreen.stop(screenSink, "ended");
                        }
                        if (msg.has("hasVideo")) {
                            hasAnyLiveWebVideo = msg.optBoolean("hasVideo", false);
                        }
                        JSONArray rawPeers = msg.optJSONArray("peers");
                        if (rawPeers != null && rawPeers.length() > 0) {
                            List<PeerVisual> updated = new ArrayList<>();
                            int limit = Math.min(rawPeers.length(), RTCCore.MAX_PARTICIPANTS);
                            for (int i = 0; i < limit; i++) {
                                JSONObject p = rawPeers.optJSONObject(i);
                                if (p == null) {
                                    continue;
                                }
                                String pid = optStr(p, "id");
                                if (pid.isEmpty()) {
                                    pid = "peer-" + i;
                                }
                                String pname = optStr(p, "name");
                                if (pname.isEmpty()) {
                                    pname = "Participant";
                                }
                                boolean pSelf = p.optBoolean("isSelf", false);
                                boolean pMuted = (!controlsSettled && pSelf) ? core.isMuted() : p.optBoolean("muted", false);
                                boolean pVideo = (!(controlsSettled && cameraSettled) && pSelf) ? core.isCameraOn() : p.optBoolean("video", false);
                                boolean pSpeaking = (pSelf && pMuted) ? false : p.optBoolean("speaking", false);
                                updated.add(new PeerVisual(
                                        pid, pname, pSelf, pMuted, pVideo, pSpeaking, optStr(p, "state")));
                            }
                            if (!updated.isEmpty()) {
                                hasReceivedLiveRoster = true;
                                peers.clear();
                                peers.addAll(updated);
                            }
                        }
                        updateChrome();
                        syncGrid();
                    } catch (JSONException ignored) {
                    }
                });
            }
        }

        private String buildEngineHTML() {
            RTCCore.SessionData session = core.session();
            boolean useGoSignaling = session != null && !session.signalingSession.isEmpty();
            JSONObject cfg = new JSONObject();
            try {
                cfg.put("useGoSignaling", useGoSignaling);
                cfg.put("wsUrl", (!useGoSignaling && session != null) ? session.wsUrl : "");
                cfg.put("sessionId", session != null ? session.id : "");
                cfg.put("mode", (session != null && session.isHuddle()) ? "huddle" : "direct");
                cfg.put("startVideo", core.isCameraOn());
                cfg.put("muted", core.isMuted());
                cfg.put("suspended", core.isSuspended());
                cfg.put("viewerName", (session != null && !session.viewerName.isEmpty()) ? session.viewerName : "You");
                cfg.put("title", session != null ? session.title : "");
            } catch (JSONException ignored) {
            }
            String cfgJson = RTCCore.escapeJSONForScript(cfg.toString());

            return "<!doctype html><html><head>"
                    + "<meta name=\"viewport\" content=\"width=device-width,initial-scale=1,maximum-scale=1,user-scalable=no\">"
                    + "<style>"
                    + "*{box-sizing:border-box;margin:0;padding:0}"
                    + "html,body{width:100%;height:100%;background:transparent;overflow:hidden;font-family:sans-serif}"
                    + "#grid{width:100%;height:100%;display:grid;gap:10px;grid-template-columns:1fr}"
                    + "#grid.multi{grid-template-columns:1fr 1fr}"
                    + ".tile{position:relative;background:#181924;border-radius:18px;overflow:hidden}"
                    + ".tile video{width:100%;height:100%;object-fit:cover;display:block}"
                    + ".tile .cap{position:absolute;left:10px;bottom:10px;padding:4px 9px;border-radius:10px;background:rgba(0,0,0,.52);color:#F5F5FA;font-size:12px;font-weight:600}"
                    + "#pip{position:fixed;right:10px;bottom:10px;width:96px;height:132px;border-radius:14px;overflow:hidden;border:1.5px solid rgba(127,136,248,.65);background:#1E2030;display:none;z-index:20}"
                    + "#pip video{width:100%;height:100%;object-fit:cover;transform:scaleX(-1)}"
                    + "#pip.rear video{transform:none}"
                    + ".tile.share{background:#000;touch-action:none}"
                    + ".tile.share video{object-fit:contain;transform-origin:center}"
                    + "</style></head><body>"
                    + "<div id=\"grid\"></div>"
                    + "<div id=\"pip\"><video id=\"selfVideo\" autoplay playsinline muted></video></div>"
                    + "<div id=\"audioSink\" style=\"position:fixed;width:1px;height:1px;opacity:0;pointer-events:none;overflow:hidden;\"></div>"
                    + "<script>"
                    + "(()=>{'use strict';"
                    + "const CFG=" + cfgJson + ";"
                    + "const MAX_PEERS=16,MAX_MSG=65536,MAX_SDP=65536,MAX_ICE=4096,MAX_PENDING_ICE=64,MAX_SIG_Q=64,MAX_RETRIES=5,MAX_EDGE=1280,MAX_FRAME_CHARS=699060,MAX_ZOOM=4;"
                    + "const TERMINAL=new Set([1000,4003,4401,4403,4404,4409,4410]);"
                    + "const closedNotice=(c)=>({1000:'You are no longer in this call',4404:'This call has ended',4409:'This call is full',4410:'This call has ended',4401:'Sign in again to join this call',4003:'You cannot join this call',4403:'You cannot join this call'})[c]||'Signaling refused (code '+c+')';"
                    + "const postNative=(m)=>{try{window.GofastrRTCBridge&&window.GofastrRTCBridge.postState(JSON.stringify(m));}catch(_){}};"
                    + "const S={ws:null,goOpen:false,dead:false,suspended:!!CFG.suspended,camOpSeq:0,ackedControlSeq:0,camBusy:0,mediaInitialized:false,hasLiveRoster:false,reconnectAttempt:0,reconnectTimer:0,self:null,iceServers:[],peers:new Map(),localStream:new MediaStream(),micTrack:null,camTrack:null,muted:!!CFG.muted,video:!!CFG.startVideo,speaking:false,facingMode:'user',notice:'',audioCtx:null,localLevel:null,levelTimer:0,phase:'connecting',screen:null,camBeforeShare:false,sharingPeer:'',shareNotice:''};"
                    + "const gridEl=document.getElementById('grid'),pipEl=document.getElementById('pip'),selfVideoEl=document.getElementById('selfVideo'),audioSinkEl=document.getElementById('audioSink');"
                    + "function ackControl(q){if(typeof q==='number'&&q>S.ackedControlSeq)S.ackedControlSeq=q;}"
                    + "function waitMs(ms){return new Promise((r)=>setTimeout(r,ms));}"
                    + "async function openCam(f,exact){if(exact){try{return await navigator.mediaDevices.getUserMedia({video:{facingMode:{exact:f}},audio:false});}catch(_){}}return await navigator.mediaDevices.getUserMedia({video:{facingMode:f},audio:false});}"
                    + "function stopStream(st){if(!st||typeof st.getTracks!=='function')return;for(const t of st.getTracks()){try{t.stop();}catch(_){}}}"
                    + "function ensureAC(){try{const AC=window.AudioContext||window.webkitAudioContext;if(!AC)return;if(!S.audioCtx)S.audioCtx=new AC();if(S.audioCtx.state==='suspended')S.audioCtx.resume().catch(()=>{});}catch(_){}}"
                    + "function attachAnalyser(t){if(!S.audioCtx||!t)return null;try{const src=S.audioCtx.createMediaStreamSource(new MediaStream([t]));const an=S.audioCtx.createAnalyser();an.fftSize=256;src.connect(an);return{src,an,data:new Uint8Array(an.fftSize)};}catch(_){return null;}}"
                    + "function isLoud(lv){if(!lv)return false;lv.an.getByteTimeDomainData(lv.data);let sum=0;for(let i=0;i<lv.data.length;i++){const v=(lv.data[i]-128)/128;sum+=v*v;}return Math.sqrt(sum/lv.data.length)>0.04;}"
                    + "function sendWS(o){let raw;try{raw=JSON.stringify(o);}catch(_){return;}if(!raw||raw.length>MAX_MSG)return;if(CFG.useGoSignaling){try{window.GofastrRTCBridge&&window.GofastrRTCBridge.sendSignal(raw);}catch(_){}return;}if(S.ws&&S.ws.readyState===WebSocket.OPEN){try{S.ws.send(raw);}catch(_){}}}"
                    + "function broadcastStatus(){sendWS({kind:'status',data:{muted:S.suspended||S.muted||!S.micTrack,video:!S.suspended&&!!S.camTrack,sharing:!S.suspended&&!!S.screen}});}"
                    // One video sender, the sink that turns captured frames into a track,
                    // and zoom on a screen someone else shares.
                    + "function attachZoom(tile,target){const z={s:1,x:0,y:0,on:false},pts=new Map();let pinch=null,lastTap=0;const apply=()=>{const mx=(tile.clientWidth||0)*(z.s-1)/2,my=(tile.clientHeight||0)*(z.s-1)/2;z.x=Math.max(-mx,Math.min(mx,z.x));z.y=Math.max(-my,Math.min(my,z.y));target.style.transform=z.s===1?'':'translate('+z.x+'px,'+z.y+'px) scale('+z.s+')';};const set=(v)=>{z.s=Math.max(1,Math.min(MAX_ZOOM,v));if(z.s===1)z.x=z.y=0;apply();};const spread=()=>{const v=[...pts.values()];return Math.hypot(v[0].x-v[1].x,v[0].y-v[1].y)||1;};tile.addEventListener('pointerdown',(e)=>{if(!z.on||pts.size>=2)return;pts.set(e.pointerId,{x:e.clientX,y:e.clientY});if(pts.size===2){pinch={d:spread(),s:z.s};}else{const now=Date.now();if(now-lastTap<300)set(z.s>1?1:2);lastTap=now;}});tile.addEventListener('pointermove',(e)=>{const p=pts.get(e.pointerId);if(!z.on||!p)return;const dx=e.clientX-p.x,dy=e.clientY-p.y;p.x=e.clientX;p.y=e.clientY;if(pts.size===2&&pinch)set(pinch.s*spread()/pinch.d);else if(pts.size===1&&z.s>1){z.x+=dx;z.y+=dy;apply();}});for(const t of['pointerup','pointercancel','pointerleave'])tile.addEventListener(t,(e)=>{pts.delete(e.pointerId);if(pts.size<2)pinch=null;});return{enable(on){if(z.on===on)return;z.on=on;pts.clear();pinch=null;if(!on)set(1);}};}"
                    + "function swapVideo(from,to){if(from){try{S.localStream.removeTrack(from);}catch(_){}}if(to)S.localStream.addTrack(to);S.peers.forEach((p)=>{const pc=p.pc;if(!pc)return;const add=()=>{if(to){try{pc.addTrack(to,S.localStream);}catch(_){}}};const sd=from?pc.getSenders().find((x)=>x.track===from):null;if(sd&&to){Promise.resolve(sd.replaceTrack(to)).catch(()=>{if(S.dead||p.pc!==pc)return;try{pc.removeTrack(sd);}catch(_){}add();});}else{if(sd){try{pc.removeTrack(sd);}catch(_){}}add();}});}"
                    + "function makeSink(){const c=document.createElement('canvas');c.width=c.height=2;const g=c.getContext('2d');let w=null,track=null,req=null;if(typeof MediaStreamTrackGenerator==='function'&&typeof VideoFrame==='function'){try{const gen=new MediaStreamTrackGenerator({kind:'video'});w=gen.writable.getWriter();track=gen;}catch(_){w=null;track=null;}}if(!track){const st=c.captureStream(0);track=st.getVideoTracks()[0];req=()=>{if(typeof track.requestFrame==='function')track.requestFrame();else if(typeof st.requestFrame==='function')st.requestFrame();};}if(!track)throw new Error('no sink');return{c,g,track,busy:false,drawn:false,last:0,emit(){this.last=Date.now();try{if(w){const f=new VideoFrame(c,{timestamp:Math.round(performance.now()*1000)});const done=()=>{try{f.close();}catch(_){}};w.write(f).then(done,done);}else req();}catch(_){}},close(){try{track.stop();}catch(_){}try{if(w)w.close().catch(()=>{});}catch(_){}}};}"
                    + "async function drawFrame(b64){const k=S.screen;if(!k||S.dead||k.busy)return;if(typeof b64!=='string'||!b64||b64.length>MAX_FRAME_CHARS){frameDone();return;}k.busy=true;try{if(typeof Image==='function'){const img=new Image();img.src='data:image/jpeg;base64,'+b64;if(typeof img.decode==='function')await img.decode();else await new Promise((res,rej)=>{img.onload=res;img.onerror=rej;});if(S.screen===k&&img.naturalWidth>0&&img.naturalHeight>0&&img.naturalWidth<=MAX_EDGE&&img.naturalHeight<=MAX_EDGE){if(k.c.width!==img.naturalWidth||k.c.height!==img.naturalHeight){k.c.width=img.naturalWidth;k.c.height=img.naturalHeight;}k.g.drawImage(img,0,0);k.drawn=true;k.emit();}}else{const u=typeof Uint8Array.fromBase64==='function'?Uint8Array.fromBase64(b64):Uint8Array.from(atob(b64),c=>c.charCodeAt(0));const bmp=await createImageBitmap(new Blob([u],{type:'image/jpeg'}));try{if(S.screen===k&&bmp.width>0&&bmp.height>0&&bmp.width<=MAX_EDGE&&bmp.height<=MAX_EDGE){if(k.c.width!==bmp.width||k.c.height!==bmp.height){k.c.width=bmp.width;k.c.height=bmp.height;}k.g.drawImage(bmp,0,0);k.drawn=true;k.emit();}}finally{bmp.close();}}}catch(_){}finally{k.busy=false;frameDone();}}"
                    + "function frameDone(){try{window.GofastrRTCBridge&&window.GofastrRTCBridge.screenFrameDone();}catch(_){}}"
                    + "function sync(){if(S.dead)return;const vp=[],sum=[];let any=false;S.peers.forEach((p)=>{const rv=p.stream.getVideoTracks().some(t=>t.readyState==='live')&&(p.status?.video||p.status?.sharing||p.status?.screen||(typeof p.status?.video!=='boolean'&&p.videoEl.readyState>=2));if(p.state==='connected')any=true;if(rv)vp.push(p);sum.push({id:p.id,name:p.name||'Participant',isSelf:false,muted:!!p.status?.muted,video:!!rv,speaking:!!p.speaking&&!p.status?.muted,state:p.state||'connecting'});});if(CFG.mode==='huddle'||sum.length===0){sum.push({id:'self',name:CFG.viewerName||'You',isSelf:true,muted:S.mediaInitialized?(S.muted||!S.micTrack):S.muted,video:(S.camBusy>0||!S.mediaInitialized)?S.video:!!S.camTrack,speaking:!S.suspended&&!S.muted&&!!S.micTrack&&S.speaking,state:'connected'});}const sp=vp.find(p=>p.status?.sharing||p.status?.screen)||null;const show=sp?[sp]:vp;S.peers.forEach((p)=>{const on=p===sp;p.tileEl.className=on?'tile share':'tile';p.capEl.textContent=on?p.name+' is sharing their screen':p.name;if(!p.zoom)p.zoom=attachZoom(p.tileEl,p.videoEl);p.zoom.enable(on);});const spId=sp?sp.id:'';if(spId!==S.sharingPeer){if(S.shareNotice&&S.notice===S.shareNotice)S.notice='';S.sharingPeer=spId;S.shareNotice=sp?sp.name+' is sharing their screen. Pinch to zoom.':'';if(sp)S.notice=S.shareNotice;}gridEl.replaceChildren(...show.map(p=>p.tileEl));gridEl.className=show.length>1?'multi':'';const pip=!!S.camTrack;pipEl.style.display=pip?'block':'none';pipEl.className=S.facingMode==='environment'?'rear':'';let np=S.phase;const sigOpen=CFG.useGoSignaling?S.goOpen:!!(S.ws&&S.ws.readyState===WebSocket.OPEN);if(np!=='ended'&&np!=='offline'&&np!=='disconnected'&&np!=='reconnecting'){if(any||(CFG.mode==='huddle'&&sigOpen&&S.peers.size===0&&S.hasLiveRoster))np='connected';else np='connecting';}S.phase=np;const effCam=(S.camBusy>0||!S.mediaInitialized)?S.video:!!S.camTrack;postNative({phase:np,notice:S.notice,hasVideo:vp.length>0||pip,ackedControlSeq:S.ackedControlSeq,camBusy:S.camBusy>0,localMuted:S.mediaInitialized?(S.muted||!S.micTrack):S.muted,localCamera:effCam,facingMode:S.facingMode,sharing:!!S.screen,sharingPeer:sp?sp.name:'',peers:sum});}"
                    + "async function acquire(wantV){if(S.dead||S.suspended)return;if(!navigator.mediaDevices||!navigator.mediaDevices.getUserMedia){S.notice='Listen-only mode';S.muted=true;S.video=false;S.mediaInitialized=true;sync();return;}ensureAC();try{const st=await navigator.mediaDevices.getUserMedia({audio:true,video:wantV?{facingMode:S.facingMode}:false});if(S.dead||S.suspended){stopStream(st);return;}const a=st.getAudioTracks()[0];if(a){S.micTrack=a;S.micTrack.enabled=!S.muted;S.localStream.addTrack(a);S.localLevel=attachAnalyser(a);}const v=st.getVideoTracks()[0];if(v){S.camTrack=v;S.video=true;S.localStream.addTrack(v);selfVideoEl.srcObject=new MediaStream([v]);selfVideoEl.play().catch(()=>{});}else{S.video=false;}S.notice='';}catch(_){if(S.dead||S.suspended)return;if(wantV){try{const ao=await navigator.mediaDevices.getUserMedia({audio:true,video:false});if(S.dead||S.suspended){stopStream(ao);return;}const a=ao.getAudioTracks()[0];if(a){S.micTrack=a;S.micTrack.enabled=!S.muted;S.localStream.addTrack(a);S.localLevel=attachAnalyser(a);}S.video=false;S.notice='Camera unavailable · audio only';}catch(_){if(S.dead||S.suspended)return;S.muted=true;S.video=false;S.notice='Listen-only mode · microphone permission needed';}}else{S.muted=true;S.video=false;S.notice='Listen-only mode · microphone permission needed';}}finally{S.mediaInitialized=true;if(!S.dead)sync();}}"
                    + "function remotePolite(info){return !!S.self&&(info.order>S.self.order||(info.order===S.self.order&&info.id>S.self.id));}"
                    + "function closePC(p){if(p.fallbackTimer){clearTimeout(p.fallbackTimer);p.fallbackTimer=0;}if(p.pc){try{p.pc.close();}catch(_){}p.pc=null;}}"
                    + "function createPC(p){closePC(p);const pc=new RTCPeerConnection({iceServers:S.iceServers||[]});p.pc=pc;p.makingOffer=false;p.settingRemoteAnswer=false;p.sawRemote=false;p.restartedIce=false;p.pendingIce=[];p.state=pc.connectionState||'new';"
                    + "const offer=()=>{if(S.dead||p.pc!==pc)return;p.makingOffer=true;pc.setLocalDescription().then(()=>{if(!S.dead&&p.pc===pc)sendWS({kind:'signal',to:p.id,type:'offer',data:{sdp:pc.localDescription}});}).catch(()=>{}).finally(()=>{p.makingOffer=false;});};"
                    + "pc.onnegotiationneeded=()=>{if(S.dead||p.pc!==pc)return;if(!p.polite&&!pc.remoteDescription){if(!p.fallbackTimer){p.fallbackTimer=setTimeout(()=>{p.fallbackTimer=0;if(!S.dead&&p.pc===pc&&!p.sawRemote&&!pc.remoteDescription&&pc.signalingState==='stable')offer();},1500);}return;}offer();};"
                    + "pc.onicecandidate=(e)=>{if(S.dead||p.pc!==pc)return;if(e.candidate)sendWS({kind:'signal',to:p.id,type:'ice',data:{candidate:e.candidate.toJSON()}});};"
                    + "pc.ontrack=(e)=>{if(S.dead||p.pc!==pc)return;const t=e.track;for(const old of p.stream.getTracks()){if(old.kind===t.kind&&old!==t)p.stream.removeTrack(old);}if(!p.stream.getTracks().includes(t))p.stream.addTrack(t);p.videoEl.srcObject=p.stream;p.audioEl.srcObject=p.stream;p.audioEl.muted=S.suspended;p.videoEl.play().catch(()=>{});if(!S.suspended)p.audioEl.play().catch(()=>{});if(t.kind==='audio'){p.level?.src?.disconnect?.();p.level=attachAnalyser(t);}t.addEventListener('ended',()=>{p.stream.removeTrack(t);sync();});sync();};"
                    + "pc.onconnectionstatechange=()=>{if(S.dead||p.pc!==pc)return;p.state=pc.connectionState;if(pc.connectionState==='connected'){p.restartedIce=false;}else if(pc.connectionState==='failed'&&!p.restartedIce){p.restartedIce=true;try{pc.restartIce();}catch(_){}}sync();};"
                    + "for(const t of S.localStream.getTracks()){try{pc.addTrack(t,S.localStream);}catch(_){}}}"
                    + "function upsert(info){if(!info||!info.id||(S.self&&info.id===S.self.id))return;let p=S.peers.get(info.id);if(!p){if(S.peers.size>=MAX_PEERS)return;const tileEl=document.createElement('div');tileEl.className='tile';const videoEl=document.createElement('video');videoEl.autoplay=videoEl.playsInline=videoEl.muted=true;const capEl=document.createElement('div');capEl.className='cap';capEl.textContent=info.name||info.displayName||'Participant';tileEl.append(videoEl,capEl);const audioEl=document.createElement('audio');audioEl.autoplay=true;audioEl.muted=S.suspended;audioSinkEl.append(audioEl);p={id:info.id,name:info.name||info.displayName||'Participant',order:info.order||0,status:info.status||{},polite:remotePolite(info),stream:new MediaStream(),tileEl,videoEl,audioEl,capEl,pc:null,pendingIce:[],signalChain:Promise.resolve(),signalDepth:0,level:null,speaking:false,state:'connecting'};S.peers.set(info.id,p);createPC(p);}else{p.name=info.name||info.displayName||p.name;p.capEl.textContent=p.name;p.order=info.order||p.order;p.polite=remotePolite(info);if(info.status)p.status=info.status;if(!p.pc||p.pc.connectionState==='failed'||p.pc.connectionState==='closed')createPC(p);}}"
                    + "function removePeer(id){const p=S.peers.get(id);if(!p)return;closePC(p);p.level?.src?.disconnect?.();p.videoEl.srcObject=null;p.audioEl.srcObject=null;p.audioEl.remove();p.tileEl.remove();S.peers.delete(id);}"
                    + "function enqueueSig(d){const p=S.peers.get(d.from);if(!p||!d.data||p.signalDepth>=MAX_SIG_Q)return;p.signalDepth++;p.signalChain=(p.signalChain||Promise.resolve()).then(()=>onSig(d)).catch(()=>{}).finally(()=>{p.signalDepth=Math.max(0,p.signalDepth-1);});}"
                    + "async function onSig(d){if(S.dead)return;const p=S.peers.get(d.from);if(!p||!p.pc||!d.data)return;const pc=p.pc;const lp=!p.polite;if(d.type==='offer'||d.type==='answer'){const desc=d.data.sdp||d.data;if(!desc||!desc.type)return;if(typeof desc.sdp==='string'&&desc.sdp.length>MAX_SDP)return;p.sawRemote=true;const coll=(d.type==='offer')&&(p.makingOffer||pc.signalingState!=='stable');if(!lp&&coll)return;p.settingRemoteAnswer=(d.type==='answer');try{if(coll&&pc.signalingState!=='stable'){await pc.setLocalDescription({type:'rollback'});}if(S.dead||p.pc!==pc)return;await pc.setRemoteDescription(desc);if(p.fallbackTimer){clearTimeout(p.fallbackTimer);p.fallbackTimer=0;}while(p.pendingIce.length>0&&p.pc===pc){await pc.addIceCandidate(p.pendingIce.shift()).catch(()=>{});}if(d.type==='offer'&&!S.dead&&p.pc===pc){await pc.setLocalDescription();sendWS({kind:'signal',to:p.id,type:'answer',data:{sdp:pc.localDescription}});}}catch(_){}finally{p.settingRemoteAnswer=false;}return;}if(d.type==='ice'){const c=d.data.candidate||d.data;if(!c)return;let sz=0;try{sz=(typeof c==='string'?c:JSON.stringify(c)).length;}catch(_){return;}if(sz>MAX_ICE)return;if(!pc.remoteDescription){if(p.pendingIce.length<MAX_PENDING_ICE)p.pendingIce.push(c);}else await pc.addIceCandidate(c).catch(()=>{});}}"
                    + "function applyIce(sv){S.iceServers=sv||[];S.peers.forEach((p)=>{if(p.pc&&typeof p.pc.setConfiguration==='function'){try{p.pc.setConfiguration({iceServers:S.iceServers});}catch(_){}}});}"
                    + "function handleEnvelope(raw){if(S.dead||typeof raw!=='string'||raw.length>MAX_MSG)return;let env;try{env=JSON.parse(raw);}catch(_){return;}if(!env||typeof env!=='object')return;S.reconnectAttempt=0;const p=env.payload||{};if(env.type==='snapshot'){S.self=p.self||null;S.hasLiveRoster=true;if(S.notice&&S.notice.startsWith('Signaling'))S.notice='';applyIce(p.iceServers||[]);const keep=new Set();for(const info of(p.peers||[])){keep.add(info.id);upsert(info);}S.peers.forEach((_,id)=>{if(!keep.has(id))removePeer(id);});broadcastStatus();sync();}else if(env.type==='roster'){S.hasLiveRoster=true;const keep=new Set();for(const info of(p.peers||[])){if(S.self&&info.id===S.self.id)continue;keep.add(info.id);upsert(info);}S.peers.forEach((_,id)=>{if(!keep.has(id))removePeer(id);});sync();}else if(env.type==='join'){S.hasLiveRoster=true;upsert(p);sync();}else if(env.type==='leave'){removePeer(p.id);sync();}else if(env.type==='status'){const peer=S.peers.get(p.id);if(peer){peer.status=p.status||{};sync();}}else if(env.type==='iceServers'){applyIce(p.iceServers||[]);}else if(env.type==='signal'){enqueueSig(p);}}"
                    // The room closed the connection for good. The call is over, so nothing
                    // may keep the microphone or camera until the person leaves.
                    + "function releaseMedia(){S.suspended=true;S.camOpSeq++;for(const t of S.localStream.getTracks()){try{t.stop();}catch(_){}S.localStream.removeTrack(t);}S.micTrack=null;S.camTrack=null;S.localLevel=null;S.speaking=false;S.muted=true;S.video=false;if(S.screen){S.screen.close();S.screen=null;}S.camBeforeShare=false;selfVideoEl.srcObject=null;S.peers.forEach((_,id)=>removePeer(id));}"
                    + "function connect(){if(S.dead||S.suspended||CFG.useGoSignaling||!CFG.wsUrl)return;S.phase=S.reconnectAttempt>0?'reconnecting':'connecting';sync();const ws=new WebSocket(CFG.wsUrl);S.ws=ws;ws.onmessage=(ev)=>{if(S.dead||S.ws!==ws)return;handleEnvelope(ev.data);};ws.onclose=(ev)=>{if(S.dead||S.ws!==ws)return;if(TERMINAL.has(ev.code)){S.phase='disconnected';S.notice=closedNotice(ev.code);releaseMedia();sync();return;}if(S.reconnectAttempt>=MAX_RETRIES){S.phase='disconnected';S.notice='Signaling disconnected · reconnect limit reached';releaseMedia();sync();return;}S.phase='reconnecting';S.notice='Signaling disconnected · retrying…';sync();S.reconnectTimer=setTimeout(connect,Math.min(8000,600*Math.pow(2,S.reconnectAttempt++)));};}"
                    + "window.__gofastrRTC={onGoSignal(raw){handleEnvelope(raw);},onGoSignalState(st){if(S.dead||!st)return;S.goOpen=st.state==='open';if(st.state==='reconnecting'){S.phase='reconnecting';S.notice=st.error||'Signaling disconnected · retrying…';sync();}else if(st.state==='closed'){S.phase='disconnected';S.notice=st.error||(st.closeCode?closedNotice(st.closeCode):'Signaling disconnected');releaseMedia();sync();}else if(st.state==='open'){if(S.notice&&S.notice.startsWith('Signaling'))S.notice='';sync();}},setMuted(m,q){S.muted=!!m;if(S.micTrack)S.micTrack.enabled=!S.suspended&&!S.muted;if(S.muted)S.speaking=false;ackControl(q);broadcastStatus();sync();},startScreen(q){ackControl(q);if(S.dead||S.suspended){postNative({screenFailed:true});return;}if(S.screen){sync();return;}let k;try{k=makeSink();}catch(_){S.notice='Screen sharing is not available here';postNative({screenFailed:true});sync();return;}const cam=S.camTrack;S.camBeforeShare=!!cam||S.camBusy>0;S.camOpSeq++;S.camTrack=null;S.video=false;S.screen=k;swapVideo(cam,k.track);if(cam){try{cam.stop();}catch(_){}selfVideoEl.srcObject=null;}S.notice='';broadcastStatus();sync();},screenFrame(b64){if(b64===undefined){if(!S.screen||S.screen.busy)return;try{b64=window.GofastrRTCBridge.takeScreenFrame();}catch(_){b64='';}}return drawFrame(b64);},stopScreen(q,restore){ackControl(q);const k=S.screen;if(!k){sync();return;}S.screen=null;swapVideo(k.track,null);k.close();const back=restore!==false&&S.camBeforeShare&&!S.suspended&&!S.dead;S.camBeforeShare=false;broadcastStatus();sync();if(back)window.__gofastrRTC.setCamera(true,q);},async setCamera(on,q){if(on&&S.screen){ackControl(q);sync();return;}const seq=++S.camOpSeq;if(!on){S.video=false;if(S.camTrack){const old=S.camTrack;S.camTrack=null;S.localStream.removeTrack(old);S.peers.forEach((p)=>{if(!p.pc)return;for(const s of p.pc.getSenders()){if(s.track===old)p.pc.removeTrack(s);}});try{old.stop();}catch(_){}selfVideoEl.srcObject=null;}ackControl(q);broadcastStatus();sync();return;}if(S.suspended||!navigator.mediaDevices?.getUserMedia){S.video=false;S.notice='Camera unavailable';ackControl(q);broadcastStatus();sync();return;}S.video=true;S.camBusy++;sync();try{const st=await openCam(S.facingMode,S.facingMode==='environment');if(S.dead||S.suspended||seq!==S.camOpSeq){stopStream(st);return;}const tr=st.getVideoTracks()[0];if(!tr){stopStream(st);S.video=false;return;}if(S.camTrack&&S.camTrack!==tr){const prev=S.camTrack;S.localStream.removeTrack(prev);try{prev.stop();}catch(_){}}S.camTrack=tr;S.video=true;S.localStream.addTrack(tr);selfVideoEl.srcObject=new MediaStream([tr]);selfVideoEl.play().catch(()=>{});S.peers.forEach((p)=>{if(p.pc){try{p.pc.addTrack(tr,S.localStream);}catch(_){}}});S.notice='';}catch(_){if(S.dead||seq!==S.camOpSeq)return;S.video=false;S.notice='Camera permission denied or unavailable';}finally{S.camBusy=Math.max(0,S.camBusy-1);ackControl(q);if(!S.dead&&seq===S.camOpSeq){broadcastStatus();sync();}else if(!S.dead){sync();}}},async flipCamera(q){const seq=++S.camOpSeq;const pf=S.facingMode;const nf=pf==='user'?'environment':'user';if(!S.camTrack||!navigator.mediaDevices?.getUserMedia){S.facingMode=nf;ackControl(q);sync();return;}const old=S.camTrack;const senders=[];S.peers.forEach((p)=>{if(!p.pc)return;for(const s of p.pc.getSenders()){if(s.track===old)senders.push({pc:p.pc,sender:s});}});S.camTrack=null;S.localStream.removeTrack(old);selfVideoEl.srcObject=null;try{old.stop();}catch(_){}S.facingMode=nf;S.camBusy++;sync();const attach=(nt)=>{S.camTrack=nt;S.video=true;S.localStream.addTrack(nt);for(const e of senders){e.sender.replaceTrack(nt).catch(()=>{});}selfVideoEl.srcObject=new MediaStream([nt]);selfVideoEl.play().catch(()=>{});broadcastStatus();};try{await waitMs(120);if(S.dead||S.suspended||seq!==S.camOpSeq)return;const st=await openCam(nf,true);if(S.dead||S.suspended||seq!==S.camOpSeq){stopStream(st);return;}const nt=st.getVideoTracks()[0];if(!nt){stopStream(st);throw new Error('no video');}attach(nt);S.notice='';}catch(_){if(S.dead||seq!==S.camOpSeq)return;S.facingMode=pf;try{await waitMs(120);if(S.dead||S.suspended||seq!==S.camOpSeq)return;const fb=await openCam(pf,false);if(S.dead||S.suspended||seq!==S.camOpSeq){stopStream(fb);return;}const rt=fb.getVideoTracks()[0];if(rt){attach(rt);S.notice='Unable to switch camera';}else{stopStream(fb);S.video=false;for(const e of senders){try{e.pc.removeTrack(e.sender);}catch(_){}}S.notice='Camera unavailable';broadcastStatus();}}catch(_){if(S.dead||seq!==S.camOpSeq)return;S.video=false;for(const e of senders){try{e.pc.removeTrack(e.sender);}catch(_){}}S.notice='Camera unavailable';broadcastStatus();}}finally{S.camBusy=Math.max(0,S.camBusy-1);ackControl(q);if(!S.dead)sync();}},hangup(){if(S.dead)return;S.dead=true;S.camOpSeq++;clearTimeout(S.reconnectTimer);clearInterval(S.levelTimer);const ws=S.ws;S.ws=null;try{ws&&ws.close(1000,'hangup');}catch(_){}S.peers.forEach((_,id)=>removePeer(id));for(const t of S.localStream.getTracks()){try{t.stop();}catch(_){}}if(S.screen){S.screen.close();S.screen=null;}S.micTrack=null;S.camTrack=null;S.localLevel=null;selfVideoEl.srcObject=null;try{S.audioCtx&&S.audioCtx.close();}catch(_){}}};"
                    + "S.levelTimer=setInterval(()=>{if(S.dead||S.suspended)return;let ch=false;const ln=!S.muted&&!!S.micTrack&&isLoud(S.localLevel);if(ln!==S.speaking){S.speaking=ln;ch=true;}if(S.screen&&S.screen.drawn&&Date.now()-S.screen.last>900)S.screen.emit();S.peers.forEach((p)=>{const ld=!p.status?.muted&&isLoud(p.level);if(ld!==p.speaking){p.speaking=ld;ch=true;}});if(ch)sync();},220);"
                    + "acquire(!!CFG.startVideo).finally(()=>{if(S.dead||S.suspended)return;try{window.GofastrRTCBridge&&window.GofastrRTCBridge.postState('{\"engineReady\":true}');}catch(_){}connect();});"
                    + "})();"
                    + "</script></body></html>";
        }

        private Button makePillButton(Activity activity, String label, int bg, int fg) {
            Button btn = new Button(activity);
            btn.setText(label);
            btn.setAllCaps(false);
            btn.setTextColor(fg);
            btn.setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f);
            btn.setTypeface(Typeface.DEFAULT_BOLD);
            btn.setBackground(roundedBox(bg, host.dp(14), 0, 0));
            btn.setPadding(host.dp(10), host.dp(5), host.dp(10), host.dp(5));
            btn.setMinWidth(0);
            btn.setMinimumWidth(0);
            btn.setMinHeight(0);
            btn.setMinimumHeight(0);
            return btn;
        }

        private Button makeDockButton(Activity activity, String label) {
            Button btn = new Button(activity);
            btn.setText(label);
            btn.setAllCaps(false);
            btn.setTextColor(COLOR_INK);
            btn.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
            btn.setTypeface(Typeface.DEFAULT_BOLD);
            btn.setBackground(roundedBox(COLOR_BTN_OFF, host.dp(22), 0, 0));
            btn.setPadding(host.dp(10), host.dp(10), host.dp(10), host.dp(10));
            btn.setMinWidth(0);
            btn.setMinimumWidth(0);
            btn.setMinHeight(host.dp(44));
            btn.setMinimumHeight(host.dp(44));
            return btn;
        }

        private void addDockButton(LinearLayout dock, Button btn) {
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
            lp.leftMargin = host.dp(4);
            lp.rightMargin = host.dp(4);
            dock.addView(btn, lp);
        }

        private void styleToggleButton(Button btn, String label, boolean active) {
            btn.setText(label);
            btn.setBackground(roundedBox(active ? COLOR_BTN_ON : COLOR_BTN_OFF, host.dp(22), 0, 0));
            btn.setTextColor(active ? COLOR_BG : COLOR_INK);
        }

        private static GradientDrawable roundedBox(int fill, int radiusPx, int strokePx, int strokeColor) {
            GradientDrawable d = new GradientDrawable();
            d.setShape(GradientDrawable.RECTANGLE);
            d.setCornerRadius(radiusPx);
            d.setColor(fill);
            if (strokePx > 0) {
                d.setStroke(strokePx, strokeColor);
            }
            return d;
        }
    }
}
