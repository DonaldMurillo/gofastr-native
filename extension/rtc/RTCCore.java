package dev.gofastr.rtc;

import java.net.URI;
import java.net.URLDecoder;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;

/**
 * Pure-Java validation, opaque-origin enforcement, pre-join gate, suspend
 * release state machine, and Go signaling coordinator for {@code gofastr.rtc/v1}.
 *
 * <p>Contains zero Android framework dependencies so it compiles and executes
 * directly on the host JVM as well as against the Android SDK.
 */
final class RTCCore {
    static final String CAPABILITY = "gofastr.rtc/v1";
    static final String ENGINE_ORIGIN = "https://rtc.gofastr.local/";
    static final String ENGINE_HOST = "rtc.gofastr.local";
    static final String RECORD_AUDIO_PERMISSION = "android.permission.RECORD_AUDIO";
    static final String CAMERA_PERMISSION = "android.permission.CAMERA";

    static final int MAX_PARTICIPANTS = 32;
    static final int MAX_PEERS = 16;
    static final int MAX_ID_BYTES = 128;
    static final int MAX_ROOM_BYTES = 256;
    static final int MAX_TITLE_BYTES = 256;
    static final int MAX_NAME_BYTES = 128;
    static final int MAX_LABEL_BYTES = 128;
    static final int MAX_URL_BYTES = 4096;
    static final int MAX_SIGNAL_MSG_BYTES = 65536;
    /** Screen sharing: the longest side of a frame, frames a second and bytes of one encoded frame. */
    static final int MAX_SCREEN_EDGE = 1280;
    static final int MAX_SCREEN_FPS = 8;
    static final int MAX_SCREEN_FRAME_BYTES = 512 * 1024;
    /** A frame the engine has not taken after this long counts as lost. */
    static final long SCREEN_FRAME_LOST_MS = 2000L;
    static final int MAX_MICROPHONES = 16;
    static final String MIC_GONE_NOTICE = "The microphone you chose is not available. Using the default microphone.";

    private static final Set<String> FORBIDDEN_CRED_KEYS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
            "token", "access_token", "auth_token", "auth", "key", "apikey", "api_key", "secret", "password", "jwt", "session", "bearer")));

    private RTCCore() {}

    interface Bridge {
        String connect(String session);
        String send(String session, String message);
        String poll(String session);
        void close(String session);
    }

    static boolean isSafeToken(String token) {
        if (token == null || token.isEmpty()
                || token.getBytes(StandardCharsets.UTF_8).length > MAX_ID_BYTES
                || ".".equals(token) || "..".equals(token)) {
            return false;
        }
        for (int i = 0; i < token.length(); i++) {
            char c = token.charAt(i);
            boolean ok = (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
                    || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == ':';
            if (!ok) {
                return false;
            }
        }
        return true;
    }

    static boolean isValidSignalingSession(String session) {
        return session != null && session.startsWith("rtc-") && session.length() > 4 && isSafeToken(session);
    }

    static boolean isPlainLine(String value, int maxBytes) {
        if (value == null) {
            return false;
        }
        if (value.getBytes(StandardCharsets.UTF_8).length > maxBytes) {
            return false;
        }
        for (int i = 0; i < value.length(); ) {
            int cp = value.codePointAt(i);
            if (Character.isISOControl(cp)) {
                return false;
            }
            i += Character.charCount(cp);
        }
        return true;
    }

    static boolean hasForbiddenURLChars(String raw) {
        for (int i = 0; i < raw.length(); i++) {
            char c = raw.charAt(i);
            if (c == '\\' || Character.isWhitespace(c) || Character.isISOControl(c)) {
                return true;
            }
        }
        return false;
    }

    static boolean hasCredentialQueryParam(String rawQuery) {
        if (rawQuery == null || rawQuery.isEmpty()) {
            return false;
        }
        if (rawQuery.indexOf(';') >= 0) {
            return true;
        }
        String[] parts = rawQuery.split("&", -1);
        for (String part : parts) {
            int eq = part.indexOf('=');
            String key = eq >= 0 ? part.substring(0, eq) : part;
            try {
                key = URLDecoder.decode(key, StandardCharsets.UTF_8.name());
            } catch (Exception invalid) {
                return true;
            }
            if (FORBIDDEN_CRED_KEYS.contains(key.trim().toLowerCase(Locale.ROOT))) {
                return true;
            }
        }
        return false;
    }

    static boolean isLoopbackHost(String host) {
        if (host == null || host.isEmpty()) {
            return false;
        }
        String trimmed = host;
        if (trimmed.startsWith("[") && trimmed.endsWith("]")) {
            trimmed = trimmed.substring(1, trimmed.length() - 1);
        }
        String lower = trimmed.toLowerCase(Locale.ROOT);
        return "localhost".equals(lower) || "127.0.0.1".equals(lower) || "::1".equals(lower);
    }

    static int normalizedPort(String scheme, int port) {
        if (port >= 1 && port <= 65535) {
            return port;
        }
        if (port != -1 && port != 0) {
            return -1;
        }
        if (scheme == null) {
            return -1;
        }
        String lower = scheme.toLowerCase(Locale.ROOT);
        if ("https".equals(lower) || "wss".equals(lower)) {
            return 443;
        }
        if ("http".equals(lower) || "ws".equals(lower)) {
            return 80;
        }
        return -1;
    }

    static String normalizedHost(String host) {
        if (host == null) {
            return "";
        }
        String trimmed = host;
        if (trimmed.startsWith("[") && trimmed.endsWith("]")) {
            trimmed = trimmed.substring(1, trimmed.length() - 1);
        }
        return trimmed.toLowerCase(Locale.ROOT);
    }

    /**
     * Checks that an origin matches ONLY the opaque local WebRTC engine origin
     * {@code https://rtc.gofastr.local} (never an external serverUrl).
     */
    static boolean isOpaqueEngineOrigin(String scheme, String host, int port, String userInfo) {
        if (scheme == null || host == null || host.isEmpty() || userInfo != null) {
            return false;
        }
        if (!"https".equalsIgnoreCase(scheme)) {
            return false;
        }
        if (!ENGINE_HOST.equals(normalizedHost(host))) {
            return false;
        }
        return normalizedPort(scheme, port) == 443;
    }

    static List<String> requiredAndroidPermissions(boolean wantAudio, boolean wantVideo) {
        List<String> perms = new ArrayList<>(2);
        if (wantAudio) {
            perms.add(RECORD_AUDIO_PERMISSION);
        }
        if (wantVideo) {
            perms.add(CAMERA_PERMISSION);
        }
        return perms;
    }

    static boolean isValidServerURL(String raw) {
        return isValidAbsoluteURL(raw, "https", "http", false);
    }

    static boolean isValidWSURL(String raw) {
        return isValidAbsoluteURL(raw, "wss", "ws", true);
    }

    private static boolean isValidAbsoluteURL(String raw, String secureScheme, String plainScheme, boolean forbidFragment) {
        if (raw == null || raw.isEmpty()
                || raw.getBytes(StandardCharsets.UTF_8).length > MAX_URL_BYTES
                || hasForbiddenURLChars(raw)) {
            return false;
        }
        String lowerRaw = raw.toLowerCase(Locale.ROOT);
        if (!lowerRaw.startsWith(secureScheme + "://") && !lowerRaw.startsWith(plainScheme + "://")) {
            return false;
        }
        try {
            URI uri = new URI(raw);
            if (uri.isOpaque() || uri.getRawUserInfo() != null) {
                return false;
            }
            if (forbidFragment && uri.getRawFragment() != null) {
                return false;
            }
            if (hasCredentialQueryParam(uri.getRawQuery())) {
                return false;
            }
            String scheme = uri.getScheme();
            String host = uri.getHost();
            String authority = uri.getRawAuthority();
            if (scheme == null || host == null || host.isEmpty()
                    || (authority != null && authority.contains("@"))) {
                return false;
            }
            int port = uri.getPort();
            if (port != -1 && (port < 1 || port > 65535)) {
                return false;
            }
            String lowerScheme = scheme.toLowerCase(Locale.ROOT);
            if (secureScheme.equals(lowerScheme)) {
                return true;
            }
            return plainScheme.equals(lowerScheme) && isLoopbackHost(host);
        } catch (Exception ignored) {
            return false;
        }
    }

    static String initials(String name) {
        if (name == null) {
            return "?";
        }
        String trimmed = name.trim();
        if (trimmed.isEmpty()) {
            return "?";
        }
        String[] parts = trimmed.split("\\s+");
        if (parts.length >= 2) {
            return (parts[0].substring(0, 1) + parts[parts.length - 1].substring(0, 1)).toUpperCase(Locale.ROOT);
        }
        return trimmed.substring(0, Math.min(2, trimmed.length())).toUpperCase(Locale.ROOT);
    }

    static String formatDuration(long totalSeconds) {
        long clamped = Math.max(0L, totalSeconds);
        long h = clamped / 3600L;
        long m = (clamped % 3600L) / 60L;
        long s = clamped % 60L;
        if (h > 0) {
            return String.format(Locale.ROOT, "%d:%02d:%02d", h, m, s);
        }
        return String.format(Locale.ROOT, "%02d:%02d", m, s);
    }

    static String escapeJSONForScript(String json) {
        return json
                .replace("&", "\\u0026")
                .replace("<", "\\u003c")
                .replace(">", "\\u003e")
                .replace("\u2028", "\\u2028")
                .replace("\u2029", "\\u2029");
    }

    /**
     * The size of a shared frame: the screen scaled to fit {@link #MAX_SCREEN_EDGE}
     * with its shape kept and even sides. A screen is never scaled up.
     */
    static int[] screenFrameSize(int width, int height) {
        int w = Math.max(2, width);
        int h = Math.max(2, height);
        int longest = Math.max(w, h);
        if (longest > MAX_SCREEN_EDGE) {
            w = (int) Math.max(2L, (long) w * MAX_SCREEN_EDGE / longest);
            h = (int) Math.max(2L, (long) h * MAX_SCREEN_EDGE / longest);
        }
        return new int[] {w & ~1, h & ~1};
    }

    /**
     * Decides which captured frames go to the engine. Frames are never queued:
     * one that comes too early, or while the engine still has the one before, is
     * dropped. Safe to call from the capture thread and the engine's thread.
     */
    static final class FrameGate {
        private final long minIntervalMs = 1000L / MAX_SCREEN_FPS;
        private boolean any;
        private long lastMs;
        private boolean inFlight;
        private int dropped;

        /** True if the frame captured now should be encoded and sent. */
        synchronized boolean offer(long nowMs) {
            if (inFlight && nowMs - lastMs < SCREEN_FRAME_LOST_MS) {
                dropped++;
                return false;
            }
            if (any && nowMs - lastMs < minIntervalMs) {
                dropped++;
                return false;
            }
            any = true;
            inFlight = true;
            lastMs = nowMs;
            return true;
        }

        /** The engine has drawn the frame, or it could not be encoded within the limits. */
        synchronized void done() {
            inFlight = false;
        }

        synchronized int dropped() {
            return dropped;
        }
    }

    /**
     * Keeps the newest frame the gate refused, so the last picture of a screen
     * that then stops changing still goes out. Capture thread only.
     */
    static final class LatestFrame<T> {
        /** Lets go of a frame that will not be sent. */
        interface Release<T> {
            void release(T frame);
        }

        private final FrameGate gate;
        private final Release<T> release;
        private T waiting;

        LatestFrame(FrameGate gate, Release<T> release) {
            this.gate = gate;
            this.release = release;
        }

        /**
         * A new frame. Returns it if it should be sent now. Otherwise it waits
         * in place of an older waiting frame, and null is returned.
         */
        T offer(T frame, long nowMs) {
            T old = waiting;
            waiting = null;
            if (old != null) {
                release.release(old);
            }
            if (gate.offer(nowMs)) {
                return frame;
            }
            waiting = frame;
            return null;
        }

        /** The waiting frame if the gate takes it now, else null. */
        T retry(long nowMs) {
            if (waiting == null || !gate.offer(nowMs)) {
                return null;
            }
            T frame = waiting;
            waiting = null;
            return frame;
        }

        boolean hasWaiting() {
            return waiting != null;
        }

        void clear() {
            T old = waiting;
            waiting = null;
            if (old != null) {
                release.release(old);
            }
        }
    }

    /** One microphone the person can choose. */
    static final class Mic {
        static final int PHONE = 0;
        static final int WIRED = 1;
        static final int USB = 2;
        static final int BLUETOOTH = 3;

        final String key;
        final String label;
        final int kind;

        Mic(int kind, String name) {
            String n = name == null ? "" : name.trim();
            if (!isPlainLine(n, MAX_NAME_BYTES)) {
                n = "";
            }
            this.kind = kind;
            switch (kind) {
                case WIRED:
                    this.key = "wired";
                    this.label = "Wired headset";
                    break;
                case USB:
                    this.key = "usb:" + n;
                    this.label = n.isEmpty() ? "USB headset" : n;
                    break;
                case BLUETOOTH:
                    this.key = "bluetooth:" + n;
                    this.label = n.isEmpty() ? "Bluetooth headset" : n;
                    break;
                default:
                    this.key = "phone";
                    this.label = "Phone";
                    break;
            }
        }
    }

    /**
     * Which microphone a call uses. The person's choice wins while that
     * microphone is there. The speaker belongs to the phone, so turning it on
     * uses the phone's microphone, and choosing a headset turns it off.
     */
    static final class MicChoice {
        private List<Mic> mics = Collections.emptyList();
        private String chosenKey = "";
        private String activeKey = "";
        private boolean speakerOn;

        MicChoice(String rememberedKey, boolean speakerOn) {
            String key = rememberedKey == null ? "" : rememberedKey;
            this.chosenKey = isPlainLine(key, MAX_NAME_BYTES + 16) ? key : "";
            this.speakerOn = speakerOn;
        }

        List<Mic> mics() { return mics; }
        String chosenKey() { return chosenKey; }
        boolean speakerOn() { return speakerOn; }
        /** One microphone leaves nothing to choose. */
        boolean visible() { return mics.size() > 1; }

        /** The microphone in use, or null when the phone reports none. */
        Mic active() {
            return find(activeKey);
        }

        private Mic find(String key) {
            for (Mic mic : mics) {
                if (mic.key.equals(key)) {
                    return mic;
                }
            }
            return null;
        }

        private Mic fallback() {
            Mic phone = null;
            Mic best = null;
            for (Mic mic : mics) {
                if (mic.kind == Mic.PHONE) {
                    phone = mic;
                } else if (best == null || (mic.kind < best.kind)) {
                    best = mic;
                }
            }
            if (speakerOn && phone != null) {
                return phone;
            }
            // Android routes a call to a plugged headset by itself, and to
            // Bluetooth only when asked.
            if (best != null && best.kind != Mic.BLUETOOTH) {
                return best;
            }
            return phone != null ? phone : best;
        }

        private void resolve() {
            Mic chosen = find(chosenKey);
            Mic phone = find("phone");
            Mic next;
            if (speakerOn && phone != null) {
                next = phone;
            } else if (chosen != null) {
                next = chosen;
            } else {
                next = fallback();
            }
            activeKey = next == null ? "" : next.key;
        }

        /**
         * Takes the microphones the phone has now, at most {@link #MAX_MICROPHONES}.
         * Returns true if the one in use was the person's choice and is gone.
         */
        boolean setMics(List<Mic> next) {
            List<Mic> list = new ArrayList<>();
            Set<String> seen = new HashSet<>();
            if (next != null) {
                for (Mic mic : next) {
                    if (mic != null && list.size() < MAX_MICROPHONES && seen.add(mic.key)) {
                        list.add(mic);
                    }
                }
            }
            boolean hadChoice = !chosenKey.isEmpty() && chosenKey.equals(activeKey) && find(chosenKey) != null;
            mics = Collections.unmodifiableList(list);
            resolve();
            return hadChoice && find(chosenKey) == null;
        }

        /** The person picks a microphone. False if it is not in the list. */
        boolean choose(String key) {
            Mic mic = find(key);
            if (mic == null) {
                return false;
            }
            chosenKey = mic.key;
            if (mic.kind != Mic.PHONE) {
                speakerOn = false;
            }
            resolve();
            return true;
        }

        void setSpeakerOn(boolean on) {
            speakerOn = on;
            resolve();
        }

        /** A call starts: a remembered headset that is connected beats the speaker. */
        void callStarts() {
            Mic chosen = find(chosenKey);
            if (chosen != null && chosen.kind != Mic.PHONE) {
                speakerOn = false;
            }
            resolve();
        }

        /** The person chose a microphone that the phone does not have now. */
        boolean chosenMissing() {
            return !chosenKey.isEmpty() && find(chosenKey) == null;
        }

        /** Whether the phone has a headset the person could use instead. */
        boolean hasHeadset() {
            for (Mic mic : mics) {
                if (mic.kind != Mic.PHONE) {
                    return true;
                }
            }
            return false;
        }
    }

    static final class ParticipantData {
        final String id;
        final String name;
        final long joinedAt;

        ParticipantData(String id, String name, long joinedAt) {
            if (!isSafeToken(id)) {
                throw new IllegalArgumentException("rtc: invalid participant id");
            }
            String n = name == null ? "" : name;
            if (!isPlainLine(n, MAX_NAME_BYTES)) {
                throw new IllegalArgumentException("rtc: invalid participant name");
            }
            if (joinedAt < 0L) {
                throw new IllegalArgumentException("rtc: negative joinedAt");
            }
            this.id = id;
            this.name = n;
            this.joinedAt = joinedAt;
        }
    }

    static final class SessionData {
        final String id;
        final String room;
        final String title;
        final String mode;
        final String kind;
        final String state;
        final long startedAt;
        final long answeredAt;
        final String viewerId;
        final String viewerName;
        final boolean canEndAll;
        final boolean offlineMode;
        final String connectionLabel;
        final String serverUrl;
        final String wsUrl;
        final String signalingSession;
        final boolean startVideo;
        /** Someone is calling the viewer, who has not answered yet. */
        final boolean incoming;
        final String joinToken;
        final String leaveEvent;
        final String endAllEvent;
        final List<ParticipantData> participants;
        /** The app lets the person share their screen. */
        final boolean screenShare;
        /** The app lets the person choose the microphone. */
        final boolean microphoneChoice;

        SessionData(
                String id, String room, String title, String mode, String kind, String state,
                long startedAt, long answeredAt, String viewerId, String viewerName,
                boolean canEndAll, boolean offlineMode, String connectionLabel,
                String serverUrl, String wsUrl, String signalingSession, boolean startVideo, boolean outgoing, String joinToken,
                String leaveEvent, String endAllEvent,
                List<ParticipantData> participants) {
            this(id, room, title, mode, kind, state, startedAt, answeredAt, viewerId, viewerName, canEndAll, offlineMode,
                    connectionLabel, serverUrl, wsUrl, signalingSession, startVideo, outgoing, joinToken, leaveEvent, endAllEvent,
                    participants, false, false);
        }

        SessionData(
                String id, String room, String title, String mode, String kind, String state,
                long startedAt, long answeredAt, String viewerId, String viewerName,
                boolean canEndAll, boolean offlineMode, String connectionLabel,
                String serverUrl, String wsUrl, String signalingSession, boolean startVideo, boolean outgoing, String joinToken,
                String leaveEvent, String endAllEvent,
                List<ParticipantData> participants, boolean screenShare, boolean microphoneChoice) {
            if (!isSafeToken(id)) {
                throw new IllegalArgumentException("rtc: invalid session id");
            }
            String r = room == null ? "" : room;
            if (!isPlainLine(r, MAX_ROOM_BYTES)) {
                throw new IllegalArgumentException("rtc: invalid room");
            }
            String t = title == null ? "" : title;
            if (!isPlainLine(t, MAX_TITLE_BYTES)) {
                throw new IllegalArgumentException("rtc: invalid title");
            }
            String m = mode == null ? "" : mode;
            if (m.isEmpty()) {
                m = "direct";
            } else if (!"direct".equals(m) && !"huddle".equals(m)) {
                throw new IllegalArgumentException("rtc: unsupported mode");
            }
            String k = kind == null ? "" : kind;
            if (k.isEmpty()) {
                k = "audio";
            } else if (!"audio".equals(k) && !"video".equals(k)) {
                throw new IllegalArgumentException("rtc: unsupported kind");
            }
            String st = state == null ? "" : state;
            if (!st.isEmpty() && !"ringing".equals(st) && !"active".equals(st)
                    && !"connecting".equals(st) && !"ended".equals(st)) {
                throw new IllegalArgumentException("rtc: unsupported state");
            }
            if (startedAt < 0L || answeredAt < 0L) {
                throw new IllegalArgumentException("rtc: negative timestamp");
            }
            String vid = viewerId == null ? "" : viewerId;
            if (!isPlainLine(vid, MAX_ID_BYTES)) {
                throw new IllegalArgumentException("rtc: invalid viewerId");
            }
            String vname = viewerName == null ? "" : viewerName;
            if (!isPlainLine(vname, MAX_NAME_BYTES)) {
                throw new IllegalArgumentException("rtc: invalid viewerName");
            }
            String label = connectionLabel == null ? "" : connectionLabel;
            if (!isPlainLine(label, MAX_LABEL_BYTES)) {
                throw new IllegalArgumentException("rtc: invalid connectionLabel");
            }
            String srv = serverUrl == null ? "" : serverUrl;
            if (!srv.isEmpty() && !isValidServerURL(srv)) {
                throw new IllegalArgumentException("rtc: invalid serverUrl");
            }
            String ws = wsUrl == null ? "" : wsUrl;
            if (!ws.isEmpty() && !isValidWSURL(ws)) {
                throw new IllegalArgumentException("rtc: invalid wsUrl");
            }
            String sig = signalingSession == null ? "" : signalingSession;
            if (!sig.isEmpty() && !isValidSignalingSession(sig)) {
                throw new IllegalArgumentException("rtc: invalid signalingSession");
            }
            String token = joinToken == null ? "" : joinToken;
            if (!token.isEmpty() && !isSafeToken(token)) {
                throw new IllegalArgumentException("rtc: invalid joinToken");
            }
            String leave = leaveEvent == null ? "" : leaveEvent;
            if (!leave.isEmpty() && !isSafeToken(leave)) {
                throw new IllegalArgumentException("rtc: invalid leaveEvent");
            }
            String endAll = endAllEvent == null ? "" : endAllEvent;
            if (!endAll.isEmpty() && !isSafeToken(endAll)) {
                throw new IllegalArgumentException("rtc: invalid endAllEvent");
            }
            List<ParticipantData> list = new ArrayList<>();
            if (participants != null) {
                if (participants.size() > MAX_PARTICIPANTS) {
                    throw new IllegalArgumentException("rtc: too many participants");
                }
                Set<String> seen = new HashSet<>();
                for (ParticipantData p : participants) {
                    if (p == null || !seen.add(p.id)) {
                        throw new IllegalArgumentException("rtc: invalid or duplicate participant");
                    }
                    list.add(p);
                }
            }
            this.id = id;
            this.room = r;
            this.title = t;
            this.mode = m;
            this.kind = k;
            this.state = st;
            this.startedAt = startedAt;
            this.answeredAt = answeredAt;
            this.viewerId = vid;
            this.viewerName = vname;
            this.canEndAll = canEndAll;
            this.offlineMode = offlineMode;
            this.connectionLabel = label;
            this.serverUrl = srv;
            this.wsUrl = ws;
            this.signalingSession = sig;
            this.startVideo = startVideo;
            this.incoming = "ringing".equals(st) && !outgoing;
            this.joinToken = token;
            this.leaveEvent = leave;
            this.endAllEvent = endAll;
            this.participants = Collections.unmodifiableList(list);
            this.screenShare = screenShare;
            this.microphoneChoice = microphoneChoice;
        }

        boolean isHuddle() {
            return "huddle".equals(mode);
        }

        boolean isVideo() {
            return startVideo || "video".equals(kind);
        }

        boolean hasSignalingTarget() {
            return isValidSignalingSession(signalingSession) || isValidWSURL(wsUrl);
        }
    }

    /**
     * Pure-Java lifecycle, explicit-join gate, pre-load mute, suspend release,
     * and Go signaling bridge state machine shared by {@link GofastrRTC} and
     * JVM tests.
     */
    static final class StageState {
        private SessionData session;
        private boolean joined;
        private boolean suspended;
        private boolean muted;
        private boolean cameraOn;
        private boolean speakerOn;
        private String phase = "ready";
        private String noticeText = "";
        private int generation;
        private String activeRelaySession = "";
        private boolean signalingStarted;
        // The person asked to share and the system is asking for consent, or
        // the screen is being shared. Either keeps the call through a pause.
        private boolean sharePending;
        private boolean shareActive;
        private boolean suspendOwed;
        // The camera was on before a share that ended while the app was paused.
        private boolean cameraOwed;
        // What the stage itself has to say. The engine page reports its own
        // notice with every state, mostly an empty one, which must not erase it.
        private String stageNotice = "";
        // Calls the person joined, left or paused here. A later update must not
        // bring one back by itself, even after another call.
        private static final int MAX_JOIN_TOKENS = 64;
        /**
         * Join tokens this app has seen, oldest first. It outlives the stage, so
         * opening a call again never joins it again. Main thread only.
         */
        private static final java.util.LinkedHashSet<String> SEEN_JOIN_TOKENS = new java.util.LinkedHashSet<>();
        private boolean disposed;

        SessionData session() { return session; }
        boolean isJoined() { return joined; }
        boolean isSuspended() { return suspended; }
        boolean isMuted() { return muted; }
        boolean isCameraOn() { return cameraOn; }
        boolean isSpeakerOn() { return speakerOn; }
        String phase() { return phase; }
        String noticeText() { return noticeText; }
        int generation() { return generation; }
        String activeRelaySession() { return activeRelaySession; }
        boolean isDisposed() { return disposed; }
        boolean isSharePending() { return sharePending; }
        boolean isSharing() { return shareActive; }
        /** The app was paused during a share and has not come back. */
        boolean isSuspendOwed() { return suspendOwed; }

        /** Whether the dock offers Share screen now. */
        boolean canShare(boolean deviceCanShare) {
            return deviceCanShare && !disposed && !suspended && joined && session != null && session.screenShare
                    && !"ended".equals(phase) && !"disconnected".equals(phase);
        }

        /** The person tapped Share screen. True if the system may now ask for consent. */
        boolean beginShare(boolean deviceCanShare) {
            if (!canShare(deviceCanShare) || sharePending || shareActive) {
                return false;
            }
            sharePending = true;
            return true;
        }

        /** The system gave consent and frames are coming. */
        boolean shareStarted() {
            // Consent may come after the room closed the call.
            if (!sharePending || disposed || !joined || suspended
                    || "ended".equals(phase) || "disconnected".equals(phase)) {
                return false;
            }
            sharePending = false;
            shareActive = true;
            return true;
        }

        /**
         * The share ended, was refused or never started. True if the app was
         * paused meanwhile: unless it comes back, the call must then be paused
         * as it would have been without the share.
         */
        boolean shareEnded() {
            boolean was = sharePending || shareActive;
            sharePending = false;
            shareActive = false;
            return was && suspendOwed;
        }

        /**
         * The app is paused. True while a share, or the system's question
         * about one, keeps the call. Every other pause ends it.
         */
        boolean deferSuspend() {
            if (disposed || !joined || !(sharePending || shareActive)) {
                return false;
            }
            suspendOwed = true;
            return true;
        }

        void setMuted(boolean value) { this.muted = value; }
        void setCameraOn(boolean value) { this.cameraOn = value; }
        void setSpeakerOn(boolean value) { this.speakerOn = value; }
        void setPhase(String value) { this.phase = value; }
        void setNoticeText(String value) { this.noticeText = value; }

        /** A notice of the stage itself. It stays until the stage replaces it or the engine has one. */
        void setStageNotice(String value) {
            stageNotice = value == null ? "" : value;
            noticeText = stageNotice;
        }

        /** The notice of the engine page. An empty one leaves the stage's notice. */
        void setEngineNotice(String value) {
            noticeText = value == null || value.isEmpty() ? stageNotice : value;
        }

        String stageNotice() { return stageNotice; }

        /** The person used a control, so the stage's last notice has been read. */
        void clearStageNotice() {
            if (!stageNotice.isEmpty() && noticeText.equals(stageNotice)) {
                noticeText = "";
            }
            stageNotice = "";
        }

        /** The camera has to come back once the person returns to the app. */
        void setCameraOwed(boolean value) { cameraOwed = value && joined; }

        boolean takeCameraOwed() {
            boolean owed = cameraOwed && joined && !suspended && !disposed;
            cameraOwed = false;
            return owed;
        }

        /**
         * Applies a session snapshot. Returns {@code true} when a new session
         * was started (never auto-joining media or signaling).
         */
        boolean applySession(SessionData next, Bridge bridge) {
            if (disposed || next == null) {
                return false;
            }
            boolean sameSession = session != null
                    && session.id.equals(next.id)
                    && session.wsUrl.equals(next.wsUrl)
                    && session.signalingSession.equals(next.signalingSession)
                    && session.offlineMode == next.offlineMode
                    && !("ended".equals(phase) && !"ended".equals(next.state));
            session = next;

            if (sameSession) {
                if ("ended".equals(next.state)) {
                    phase = "ended";
                    noticeText = "Call ended";
                    releaseMediaAndSignaling(bridge);
                } else if (!joined && !next.offlineMode && next.hasSignalingTarget()) {
                    phase = next.incoming ? "ringing" : "ready";
                }
                return false;
            }

            releaseMediaAndSignaling(bridge);
            muted = false;
            cameraOn = false;
            speakerOn = next.isVideo() || next.isHuddle();
            prepareGateForSession(next);
            return true;
        }

        private void prepareGateForSession(SessionData s) {
            joined = false;
            if ("ended".equals(s.state)) {
                phase = "ended";
                noticeText = "Call ended";
            } else if (s.offlineMode) {
                phase = "offline";
                noticeText = "Offline mode — connect to a signaling server for live audio and video";
            } else if (!s.hasSignalingTarget()) {
                phase = "disconnected";
                noticeText = "Signaling unavailable — reconnect to join this call";
            } else if (s.incoming) {
                phase = "ringing";
                noticeText = "Tap Answer to connect your microphone and join this call";
            } else {
                phase = "ready";
                noticeText = s.isHuddle()
                        ? "Tap Join Huddle to connect your microphone"
                        : "Tap Join Call to connect your microphone";
            }
        }

        /** Uses up the session's join token. True if the stage may join with it now. */
        boolean takeJoinToken(boolean visible, String actionID) {
            if (session == null || session.joinToken.isEmpty() || !SEEN_JOIN_TOKENS.add(session.joinToken)) {
                return false;
            }
            if (SEEN_JOIN_TOKENS.size() > MAX_JOIN_TOKENS) {
                SEEN_JOIN_TOKENS.remove(SEEN_JOIN_TOKENS.iterator().next());
            }
            return visible && !actionID.isEmpty() && session.joinToken.startsWith(actionID + ".")
                    && !disposed && !suspended && !joined
                    && ("ready".equals(phase) || "ringing".equals(phase));
        }

        /** Join or Answer. Go signaling connects later, in {@link #engineReady}. */
        boolean requestJoin(boolean wantVideo) {
            if (disposed || suspended || joined || session == null
                    || "ended".equals(phase) || session.offlineMode || !session.hasSignalingTarget()) {
                return false;
            }
            joined = true;
            cameraOn = wantVideo;
            speakerOn = wantVideo || session.isHuddle() || speakerOn;
            phase = "connecting";
            noticeText = "";
            activeRelaySession = session.signalingSession;
            return true;
        }

        /**
         * Connects Go signaling once the engine page has loaded and its
         * microphone has settled. A room sends its people and their offers right
         * away. Before the page is ready they would be lost, and before the
         * microphone is ready they would be answered without sound.
         */
        boolean engineReady(Bridge bridge) {
            if (disposed || suspended || !joined || signalingStarted
                    || activeRelaySession.isEmpty() || bridge == null) {
                return false;
            }
            signalingStarted = true;
            bridge.connect(activeRelaySession);
            return true;
        }

        boolean canGrantWebPermission(
                String scheme,
                String host,
                int port,
                String userInfo,
                boolean wantAudio,
                boolean wantVideo,
                boolean audioGranted,
                boolean videoGranted) {
            if (disposed || suspended || !joined) {
                return false;
            }
            if (!isOpaqueEngineOrigin(scheme, host, port, userInfo)) {
                return false;
            }
            if (!wantAudio && !wantVideo) {
                return false;
            }
            if (wantAudio && !audioGranted) {
                return false;
            }
            if (wantVideo && !videoGranted) {
                return false;
            }
            return true;
        }

        /**
         * Releases media, closes signaling via Go bridge, and marks suspended so
         * even an in-flight engine load cannot capture media in the background.
         */
        void suspend(Bridge bridge) {
            boolean wasJoined = joined;
            suspended = true;
            suspendOwed = false;
            releaseMediaAndSignaling(bridge);
            if (wasJoined && !"ended".equals(phase)) {
                phase = (session != null && session.incoming) ? "ringing" : "ready";
                noticeText = "Call paused in background — tap Join to reconnect";
            }
        }

        void resume() {
            if (disposed) {
                return;
            }
            suspended = false;
            suspendOwed = false;
        }

        void markEnded(Bridge bridge) {
            phase = "ended";
            noticeText = "Call ended";
            releaseMediaAndSignaling(bridge);
        }

        void releaseMediaAndSignaling(Bridge bridge) {
            generation++;
            joined = false;
            signalingStarted = false;
            sharePending = false;
            shareActive = false;
            cameraOwed = false;
            stageNotice = "";
            if (!activeRelaySession.isEmpty()) {
                String toClose = activeRelaySession;
                activeRelaySession = "";
                if (bridge != null) {
                    bridge.close(toClose);
                }
            }
        }

        boolean sendSignaling(String message, Bridge bridge) {
            if (disposed || suspended || !joined || activeRelaySession.isEmpty() || bridge == null) {
                return false;
            }
            if (message == null || message.isEmpty()
                    || message.getBytes(StandardCharsets.UTF_8).length > MAX_SIGNAL_MSG_BYTES) {
                return false;
            }
            bridge.send(activeRelaySession, message);
            return true;
        }

        String pollSignaling(Bridge bridge) {
            if (disposed || suspended || !joined || activeRelaySession.isEmpty() || bridge == null) {
                return "";
            }
            return bridge.poll(activeRelaySession);
        }

        void dispose(Bridge bridge) {
            if (disposed) {
                return;
            }
            disposed = true;
            releaseMediaAndSignaling(bridge);
        }
    }
}
