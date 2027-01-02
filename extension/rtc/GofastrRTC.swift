import Foundation

// MARK: - Foundation Wire DTOs, Bridge, Validation & Stage Coordinator

struct IOSRTCBridge {
    let connect: (String) -> String
    let send: (String, String) -> String
    let poll: (String) -> String
    let close: (String) -> Void
}

struct GofastrRTCPollResult: Decodable, Equatable {
    let ok: Bool
    let state: String?
    let messages: [String]?
    let closeCode: Int?
    let error: String?
}

struct GofastrRTCParticipant: Decodable, Equatable {
    let id: String
    let name: String
    let joinedAt: Int64?
}

/// Decides which captured screen frames go to the engine. Frames are never
/// queued: one that comes too early, or while the engine still has the one
/// before, is dropped.
struct GofastrRTCFrameGate {
    /// The longest side of a shared frame, frames a second, and bytes of one encoded frame.
    static let maximumEdge = 1280
    static let maximumFPS = 8
    static let maximumFrameBytes = 512 * 1024
    /// A frame the engine has not taken after this long counts as lost.
    static let lostAfterMilliseconds: Int64 = 2000

    private var any = false
    private var lastMilliseconds: Int64 = 0
    private var inFlight = false
    private(set) var dropped = 0

    /// True if the frame captured now should be encoded and sent.
    mutating func offer(nowMilliseconds now: Int64) -> Bool {
        if inFlight && now - lastMilliseconds < Self.lostAfterMilliseconds {
            dropped += 1
            return false
        }
        if any && now - lastMilliseconds < Int64(1000 / Self.maximumFPS) {
            dropped += 1
            return false
        }
        any = true
        inFlight = true
        lastMilliseconds = now
        return true
    }

    /// The engine has drawn the frame, or it could not be encoded within the limits.
    mutating func done() {
        inFlight = false
    }

    /// The screen scaled to fit `maximumEdge` with its shape kept. Never scaled up.
    static func frameSize(width: Int, height: Int) -> (width: Int, height: Int) {
        var w = max(2, width)
        var h = max(2, height)
        let longest = max(w, h)
        if longest > maximumEdge {
            w = max(2, w * maximumEdge / longest)
            h = max(2, h * maximumEdge / longest)
        }
        return (w & ~1, h & ~1)
    }
}

/// One microphone the person can choose.
struct GofastrRTCMicrophone: Equatable {
    let id: String
    let name: String
    /// The phone's own microphone, which the speaker uses.
    let isBuiltIn: Bool
}

/// The microphones of this phone and the one the person chose. The choice is
/// kept while that microphone is gone, so it is used again when it returns.
final class GofastrRTCMicrophoneChoice {
    static let maximumMicrophones = 16
    static let goneNotice = "The microphone you chose is not available. Using the default microphone."

    private(set) var microphones: [GofastrRTCMicrophone] = []
    private(set) var chosenID: String

    init(rememberedID: String) {
        chosenID = GofastrRTCSession.isPlainLine(rememberedID, maxBytes: 512) ? rememberedID : ""
    }

    /// One microphone leaves nothing to choose.
    var isVisible: Bool { microphones.count > 1 }
    var chosen: GofastrRTCMicrophone? { microphones.first { $0.id == chosenID } }
    /// The person chose a microphone that the phone does not have now.
    var chosenMissing: Bool { !chosenID.isEmpty && chosen == nil }

    /// Takes the microphones the phone has now. Returns true if the chosen one
    /// was there before and is gone.
    @discardableResult
    func setMicrophones(_ next: [GofastrRTCMicrophone]) -> Bool {
        let had = chosen != nil
        var seen: Set<String> = []
        microphones = next.filter { !$0.id.isEmpty && seen.insert($0.id).inserted }
            .prefix(Self.maximumMicrophones).map { $0 }
        return had && chosen == nil
    }

    /// Whether a call that would start on the speaker still does. A remembered
    /// headset that is connected beats the speaker, which uses the phone's own
    /// microphone.
    func speakerAtCallStart(_ speakerOn: Bool) -> Bool {
        if let microphone = chosen, !microphone.isBuiltIn { return false }
        return speakerOn
    }

    /// The person picks a microphone. False if it is not in the list.
    @discardableResult
    func choose(_ id: String) -> Bool {
        guard microphones.contains(where: { $0.id == id }) else { return false }
        chosenID = id
        return true
    }
}

struct GofastrRTCOrigin: Equatable {
    static let opaqueEngineURL = URL(string: "https://rtc.gofastr.local/")!
    static let opaqueEngine = GofastrRTCOrigin(url: opaqueEngineURL)!

    let scheme: String
    let host: String
    let port: Int

    static func normalizedPort(scheme: String, port: Int?) -> Int? {
        if let p = port, p != 0 {
            guard p >= 1 && p <= 65535 else { return nil }
            return p
        }
        switch scheme {
        case "https", "wss": return 443
        case "http", "ws": return 80
        default: return nil
        }
    }

    init?(url: URL) {
        guard let comps = URLComponents(url: url, resolvingAgainstBaseURL: true),
              comps.user == nil, comps.password == nil,
              comps.percentEncodedUser == nil, comps.percentEncodedPassword == nil,
              let rawScheme = comps.scheme, !rawScheme.isEmpty,
              let rawHost = comps.host, !rawHost.isEmpty,
              !rawHost.contains("@") else {
            return nil
        }
        let lowerScheme = rawScheme.lowercased()
        guard let normPort = Self.normalizedPort(scheme: lowerScheme, port: comps.port) else {
            return nil
        }
        self.scheme = lowerScheme
        self.host = rawHost.trimmingCharacters(in: CharacterSet(charactersIn: "[]")).lowercased()
        self.port = normPort
    }

    func matches(protocol proto: String, host rawHost: String, port rawPort: Int) -> Bool {
        let lowerScheme = proto.lowercased()
        guard lowerScheme == scheme else { return false }
        let lowerHost = rawHost.trimmingCharacters(in: CharacterSet(charactersIn: "[]")).lowercased()
        guard !lowerHost.isEmpty, lowerHost == host else { return false }
        guard let normPort = Self.normalizedPort(scheme: lowerScheme, port: rawPort == 0 ? nil : rawPort) else {
            return false
        }
        return normPort == port
    }
}

struct GofastrRTCSession: Decodable, Equatable {
    static let maximumParticipants = 32
    static let maximumPeers = 16
    static let maximumIDBytes = 128
    static let maximumRoomBytes = 256
    static let maximumTitleBytes = 256
    static let maximumNameBytes = 128
    static let maximumLabelBytes = 128
    static let maximumURLBytes = 4096
    static let maximumSignalMessageBytes = 65536

    private static let forbiddenCredentialKeys: Set<String> = [
        "token", "access_token", "auth_token", "auth", "key", "apikey", "api_key", "secret", "password", "jwt", "session", "bearer"
    ]

    let id: String
    let room: String?
    let title: String?
    let mode: String?
    let kind: String?
    let state: String?
    let startedAt: Int64?
    let answeredAt: Int64?
    let viewerId: String?
    let viewerName: String?
    let canEndAll: Bool?
    let offlineMode: Bool?
    let connectionLabel: String?
    let serverUrl: String?
    let wsUrl: String?
    let signalingSession: String?
    let startVideo: Bool?
    let outgoing: Bool?
    let joinToken: String?
    let leaveEvent: String?
    let endAllEvent: String?
    let participants: [GofastrRTCParticipant]?
    /// The app lets the person share their screen.
    let screenShare: Bool?
    /// The app lets the person choose the microphone.
    let microphoneChoice: Bool?

    var isHuddle: Bool { (mode ?? "direct").lowercased() == "huddle" }
    var isVideo: Bool { (startVideo == true) || (kind ?? "audio").lowercased() == "video" }
    var isOffline: Bool { offlineMode == true }
    /// Someone is calling the viewer, who has not answered yet.
    var isIncoming: Bool { state == "ringing" && outgoing != true }
    var hasSignalingTarget: Bool {
        if let sig = signalingSession, Self.isValidSignalingSession(sig) {
            return true
        }
        if let ws = wsUrl, Self.isValidWSURL(ws) {
            return true
        }
        return false
    }

    static func hasPurpose(_ key: String, _ bundle: Bundle = .main) -> Bool {
        guard let value = bundle.object(forInfoDictionaryKey: key) as? String else { return false }
        return !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    static func canGrantMediaCapture(
        originProtocol: String,
        originHost: String,
        originPort: Int,
        frameProtocol: String,
        frameHost: String,
        framePort: Int,
        isMainFrame: Bool,
        userJoined: Bool,
        wantAudio: Bool,
        wantVideo: Bool,
        hasMicPurpose: Bool,
        hasCameraPurpose: Bool
    ) -> Bool {
        guard isMainFrame, userJoined, (wantAudio || wantVideo) else {
            return false
        }
        guard GofastrRTCOrigin.opaqueEngine.matches(protocol: originProtocol, host: originHost, port: originPort),
              GofastrRTCOrigin.opaqueEngine.matches(protocol: frameProtocol, host: frameHost, port: framePort) else {
            return false
        }
        if wantAudio && !hasMicPurpose {
            return false
        }
        if wantVideo && !hasCameraPurpose {
            return false
        }
        return true
    }

    static func isLoopbackHost(_ host: String) -> Bool {
        let lower = host.trimmingCharacters(in: CharacterSet(charactersIn: "[]")).lowercased()
        return lower == "localhost" || lower == "127.0.0.1" || lower == "::1"
    }

    static func isSafeToken(_ token: String) -> Bool {
        let utf8 = token.utf8
        guard !utf8.isEmpty, utf8.count <= maximumIDBytes, token != ".", token != ".." else {
            return false
        }
        for b in utf8 {
            let ok = (b >= 0x61 && b <= 0x7A) || (b >= 0x41 && b <= 0x5A)
                || (b >= 0x30 && b <= 0x39) || b == 0x2D || b == 0x5F || b == 0x2E || b == 0x3A
            if !ok { return false }
        }
        return true
    }

    static func isValidSignalingSession(_ session: String) -> Bool {
        session.hasPrefix("rtc-") && session.count > 4 && isSafeToken(session)
    }

    static func isPlainLine(_ value: String, maxBytes: Int) -> Bool {
        guard value.utf8.count <= maxBytes else { return false }
        for scalar in value.unicodeScalars {
            if CharacterSet.controlCharacters.contains(scalar) {
                return false
            }
        }
        return true
    }

    static func hasForbiddenURLChars(_ raw: String) -> Bool {
        for scalar in raw.unicodeScalars {
            if scalar == "\\" || CharacterSet.whitespacesAndNewlines.contains(scalar) || CharacterSet.controlCharacters.contains(scalar) {
                return true
            }
        }
        return false
    }

    static func hasCredentialQueryParam(_ rawQuery: String?) -> Bool {
        guard let raw = rawQuery, !raw.isEmpty else { return false }
        if raw.contains(";") { return true }
        for part in raw.split(separator: "&", omittingEmptySubsequences: false) {
            let keySlice = part.split(separator: "=", maxSplits: 1, omittingEmptySubsequences: false).first ?? ""
            let rawKey = String(keySlice).replacingOccurrences(of: "+", with: " ")
            guard let decoded = rawKey.removingPercentEncoding else { return true }
            if forbiddenCredentialKeys.contains(decoded.trimmingCharacters(in: .whitespaces).lowercased()) {
                return true
            }
        }
        return false
    }

    static func isValidServerURL(_ raw: String) -> Bool {
        isValidAbsoluteURL(raw, secureScheme: "https", plainScheme: "http", forbidFragment: false)
    }

    static func isValidWSURL(_ raw: String) -> Bool {
        isValidAbsoluteURL(raw, secureScheme: "wss", plainScheme: "ws", forbidFragment: true)
    }

    private static func isValidAbsoluteURL(_ raw: String, secureScheme: String, plainScheme: String, forbidFragment: Bool) -> Bool {
        guard !raw.isEmpty, raw.utf8.count <= maximumURLBytes, !hasForbiddenURLChars(raw) else {
            return false
        }
        let lowerRaw = raw.lowercased()
        guard lowerRaw.hasPrefix(secureScheme + "://") || lowerRaw.hasPrefix(plainScheme + "://") else {
            return false
        }
        guard let comps = URLComponents(string: raw),
              comps.user == nil, comps.password == nil,
              comps.percentEncodedUser == nil, comps.percentEncodedPassword == nil,
              let scheme = comps.scheme?.lowercased(),
              let host = comps.host, !host.isEmpty,
              !host.contains("@"),
              let url = comps.url,
              url.user == nil, url.password == nil else {
            return false
        }
        if forbidFragment && comps.percentEncodedFragment != nil {
            return false
        }
        if hasCredentialQueryParam(comps.percentEncodedQuery) {
            return false
        }
        if let port = comps.port, (port < 1 || port > 65535) {
            return false
        }
        if scheme == secureScheme {
            return true
        }
        if scheme == plainScheme {
            return isLoopbackHost(host)
        }
        return false
    }

    static func initials(for name: String) -> String {
        let parts = name
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .split(whereSeparator: { $0.isWhitespace })
        guard let first = parts.first else { return "?" }
        if parts.count >= 2, let second = parts.last {
            return String(first.prefix(1)).uppercased() + String(second.prefix(1)).uppercased()
        }
        return String(first.prefix(2)).uppercased()
    }

    static func formatDuration(_ totalSeconds: Int) -> String {
        let clamped = max(0, totalSeconds)
        let h = clamped / 3600
        let m = (clamped % 3600) / 60
        let s = clamped % 60
        if h > 0 {
            return String(format: "%d:%02d:%02d", h, m, s)
        }
        return String(format: "%02d:%02d", m, s)
    }

    static func escapeJSONForScript(_ json: String) -> String {
        json
            .replacingOccurrences(of: "&", with: "\\u0026")
            .replacingOccurrences(of: "<", with: "\\u003c")
            .replacingOccurrences(of: ">", with: "\\u003e")
            .replacingOccurrences(of: "\u{2028}", with: "\\u2028")
            .replacingOccurrences(of: "\u{2029}", with: "\\u2029")
    }

    static func makeEngineConfigDict(
        session: GofastrRTCSession,
        muted: Bool,
        suspended: Bool,
        startVideo: Bool
    ) -> [String: Any] {
        let useGoSignaling = (session.signalingSession.map(Self.isValidSignalingSession) ?? false)
        return [
            "useGoSignaling": useGoSignaling,
            "wsUrl": useGoSignaling ? "" : (session.wsUrl ?? ""),
            "sessionId": session.id,
            "mode": session.isHuddle ? "huddle" : "direct",
            "startVideo": startVideo,
            "muted": muted,
            "suspended": suspended,
            "viewerName": session.viewerName ?? "You",
            "title": session.title ?? ""
        ]
    }

    static func decode(_ payload: String) throws -> Self {
        guard !payload.isEmpty, payload.utf8.count <= MobileComponent.maximumPayloadBytes else {
            throw MobileComponentFailure.invalidPayload
        }
        let session = try JSONDecoder().decode(Self.self, from: Data(payload.utf8))
        guard isSafeToken(session.id) else {
            throw MobileComponentFailure.invalidPayload
        }
        if let room = session.room, !isPlainLine(room, maxBytes: maximumRoomBytes) {
            throw MobileComponentFailure.invalidPayload
        }
        if let title = session.title, !isPlainLine(title, maxBytes: maximumTitleBytes) {
            throw MobileComponentFailure.invalidPayload
        }
        if let viewerId = session.viewerId, !isPlainLine(viewerId, maxBytes: maximumIDBytes) {
            throw MobileComponentFailure.invalidPayload
        }
        if let viewerName = session.viewerName, !isPlainLine(viewerName, maxBytes: maximumNameBytes) {
            throw MobileComponentFailure.invalidPayload
        }
        if let label = session.connectionLabel, !isPlainLine(label, maxBytes: maximumLabelBytes) {
            throw MobileComponentFailure.invalidPayload
        }
        if let mode = session.mode, !mode.isEmpty, mode != "direct", mode != "huddle" {
            throw MobileComponentFailure.invalidPayload
        }
        if let kind = session.kind, !kind.isEmpty, kind != "audio", kind != "video" {
            throw MobileComponentFailure.invalidPayload
        }
        if let state = session.state, !state.isEmpty,
           state != "ringing", state != "active", state != "connecting", state != "ended" {
            throw MobileComponentFailure.invalidPayload
        }
        if let started = session.startedAt, started < 0 {
            throw MobileComponentFailure.invalidPayload
        }
        if let answered = session.answeredAt, answered < 0 {
            throw MobileComponentFailure.invalidPayload
        }
        if let rawServer = session.serverUrl, !rawServer.isEmpty, !isValidServerURL(rawServer) {
            throw MobileComponentFailure.invalidPayload
        }
        if let rawWS = session.wsUrl, !rawWS.isEmpty, !isValidWSURL(rawWS) {
            throw MobileComponentFailure.invalidPayload
        }
        if let sig = session.signalingSession, !sig.isEmpty, !isValidSignalingSession(sig) {
            throw MobileComponentFailure.invalidPayload
        }
        if let token = session.joinToken, !token.isEmpty, !isSafeToken(token) {
            throw MobileComponentFailure.invalidPayload
        }
        if let ev = session.leaveEvent, !ev.isEmpty, !isSafeToken(ev) {
            throw MobileComponentFailure.invalidPayload
        }
        if let ev = session.endAllEvent, !ev.isEmpty, !isSafeToken(ev) {
            throw MobileComponentFailure.invalidPayload
        }
        if let participants = session.participants {
            guard participants.count <= maximumParticipants else {
                throw MobileComponentFailure.invalidPayload
            }
            var seen: Set<String> = []
            for p in participants {
                guard isSafeToken(p.id), seen.insert(p.id).inserted,
                      isPlainLine(p.name, maxBytes: maximumNameBytes) else {
                    throw MobileComponentFailure.invalidPayload
                }
                if let joined = p.joinedAt, joined < 0 {
                    throw MobileComponentFailure.invalidPayload
                }
            }
        }
        return session
    }
}

final class GofastrRTCStageCoordinator {
    private(set) var session: GofastrRTCSession
    private(set) var userJoined = false
    private(set) var isSuspended = false
    private(set) var isMuted = false
    private(set) var isCameraOn = false
    private(set) var isSpeakerOn: Bool
    private(set) var phase = "ready"
    private(set) var noticeText = ""
    private(set) var awaitingSystemPermission = false
    private(set) var generation: UInt64 = 0
    private(set) var activeRelaySession = ""
    private(set) var signalingStarted = false
    private(set) var disposed = false
    /// The person asked to share and the system is asking for consent.
    private(set) var sharePending = false
    private(set) var isSharing = false
    /// What the stage itself has to say. The engine page reports its own
    /// notice with every state, mostly an empty one, which must not erase it.
    private(set) var stageNotice = ""

    /// The system is asking the person something, which makes the app
    /// inactive for a moment. The stage must not be removed meanwhile.
    var waitsForSystemQuestion: Bool { awaitingSystemPermission || sharePending }

    /// A notice of the stage itself. It stays until the stage replaces it or the engine has one.
    func setStageNotice(_ value: String) {
        stageNotice = value
        noticeText = value
    }

    /// The notice of the engine page. An empty one leaves the stage's notice.
    func setEngineNotice(_ value: String) {
        noticeText = value.isEmpty ? stageNotice : value
    }

    /// The person used a control, so the stage's last notice has been read.
    func clearStageNotice() {
        if !stageNotice.isEmpty && noticeText == stageNotice { noticeText = "" }
        stageNotice = ""
    }
    /// Join tokens this app has seen, oldest first. It outlives the stage, so
    /// opening a call again never joins it again. Main thread only.
    private static var seenJoinTokens: [String] = []
    private static let maximumJoinTokens = 64

    private let dispatchWork: (@escaping () -> Void) -> Void
    private let dispatchMain: (@escaping () -> Void) -> Void

    init(
        session: GofastrRTCSession,
        dispatchWork: @escaping (@escaping () -> Void) -> Void = { DispatchQueue.global(qos: .userInitiated).async(execute: $0) },
        dispatchMain: @escaping (@escaping () -> Void) -> Void = { DispatchQueue.main.async(execute: $0) }
    ) {
        self.session = session
        self.isSpeakerOn = session.isVideo || session.isHuddle
        self.dispatchWork = dispatchWork
        self.dispatchMain = dispatchMain
        prepareGate(for: session)
    }

    func setMuted(_ value: Bool) { isMuted = value }
    func setCameraOn(_ value: Bool) { isCameraOn = value }
    func setSpeakerOn(_ value: Bool) { isSpeakerOn = value }
    func setPhase(_ value: String) { phase = value }
    func setNoticeText(_ value: String) { noticeText = value }
    func setAwaitingSystemPermission(_ value: Bool) { awaitingSystemPermission = value }

    /// Whether the stage offers its share control now.
    func canShare(deviceCanShare: Bool) -> Bool {
        deviceCanShare && !disposed && !isSuspended && userJoined && session.screenShare == true
            && phase != "ended" && phase != "disconnected"
    }

    /// The person tapped the share control. True if the system may now ask for consent.
    func beginShare(deviceCanShare: Bool) -> Bool {
        guard canShare(deviceCanShare: deviceCanShare), !sharePending, !isSharing else { return false }
        sharePending = true
        return true
    }

    /// The system gave consent and frames are coming.
    func shareStarted() -> Bool {
        // Consent may come after the room closed the call.
        guard sharePending, !disposed, userJoined, !isSuspended, phase != "ended", phase != "disconnected" else { return false }
        sharePending = false
        isSharing = true
        return true
    }

    /// The share ended, was refused or never started.
    func shareEnded() {
        sharePending = false
        isSharing = false
    }

    /// Applies an updated session snapshot. Returns true when a new session started.
    /// Never joins media or signaling automatically on mount or update.
    @discardableResult
    func applySession(_ next: GofastrRTCSession, bridge: IOSRTCBridge?) -> Bool {
        guard !disposed else { return false }
        let sameSession = (next.id == session.id)
            && ((next.wsUrl ?? "") == (session.wsUrl ?? ""))
            && ((next.signalingSession ?? "") == (session.signalingSession ?? ""))
            && (next.isOffline == session.isOffline)
            && !(phase == "ended" && next.state != "ended")
        session = next

        if sameSession {
            if next.state == "ended" {
                phase = "ended"
                noticeText = "Call ended"
                releaseMediaAndSignaling(bridge: bridge)
            } else if !userJoined && !next.isOffline && next.hasSignalingTarget {
                phase = next.isIncoming ? "ringing" : "ready"
            }
            return false
        }

        releaseMediaAndSignaling(bridge: bridge)
        isMuted = false
        isCameraOn = false
        isSpeakerOn = next.isVideo || next.isHuddle
        prepareGate(for: next)
        return true
    }

    private func prepareGate(for s: GofastrRTCSession) {
        userJoined = false
        awaitingSystemPermission = false
        if s.state == "ended" {
            phase = "ended"
            noticeText = "Call ended"
        } else if s.isOffline {
            phase = "offline"
            noticeText = "Offline mode — connect to a signaling server for live audio and video"
        } else if !s.hasSignalingTarget {
            phase = "disconnected"
            noticeText = "Signaling unavailable — reconnect to join this call"
        } else if s.isIncoming {
            phase = "ringing"
            noticeText = "Tap Answer to connect your microphone and join this call"
        } else {
            phase = "ready"
            noticeText = s.isHuddle
                ? "Tap Join Huddle to connect your microphone"
                : "Tap Join Call to connect your microphone"
        }
    }

    /// Uses up the session's join token. True if the stage may join with it now.
    func takeJoinToken(visible: Bool, actionID: String) -> Bool {
        guard let token = session.joinToken, !token.isEmpty, !Self.seenJoinTokens.contains(token) else { return false }
        Self.seenJoinTokens.append(token)
        if Self.seenJoinTokens.count > Self.maximumJoinTokens { Self.seenJoinTokens.removeFirst() }
        return visible && !actionID.isEmpty && token.hasPrefix(actionID + ".") && !disposed && !isSuspended && !userJoined && (phase == "ready" || phase == "ringing")
    }

    @discardableResult
    func requestJoin(
        wantVideo: Bool,
        bridge: IOSRTCBridge?,
        hasMicPurpose: Bool,
        hasCameraPurpose: Bool
    ) -> Bool {
        guard !disposed, !isSuspended, !userJoined,
              phase != "ended", !session.isOffline, session.hasSignalingTarget else {
            return false
        }
        guard hasMicPurpose else {
            noticeText = "Microphone permission requires NSMicrophoneUsageDescription in Info.plist"
            return false
        }
        var effectiveVideo = wantVideo
        var initialNotice = ""
        if wantVideo && !hasCameraPurpose {
            effectiveVideo = false
            initialNotice = "Camera unavailable — NSCameraUsageDescription missing in Info.plist"
        }

        if let sig = session.signalingSession, GofastrRTCSession.isValidSignalingSession(sig) {
            guard bridge != nil else {
                phase = "disconnected"
                noticeText = "Signaling bridge unavailable"
                return false
            }
            activeRelaySession = sig
        }

        userJoined = true
        isCameraOn = effectiveVideo
        if effectiveVideo || session.isHuddle {
            isSpeakerOn = true
        }
        phase = "connecting"
        noticeText = initialNotice
        awaitingSystemPermission = true
        return true
    }

    /// Connects signaling once the engine page has loaded and its microphone has
    /// settled. A room sends its people and their offers right away. Before the
    /// page is ready they would be lost, and before the microphone is ready they
    /// would be answered without sound.
    func engineReady(bridge: IOSRTCBridge?) -> Bool {
        guard !disposed, !isSuspended, userJoined, !signalingStarted,
              !activeRelaySession.isEmpty, let bridge else { return false }
        signalingStarted = true
        let target = activeRelaySession
        dispatchWork { _ = bridge.connect(target) }
        return true
    }

    func buildEngineConfig() -> [String: Any] {
        GofastrRTCSession.makeEngineConfigDict(
            session: session,
            muted: isMuted,
            suspended: isSuspended,
            startVideo: isCameraOn
        )
    }

    func suspend(bridge: IOSRTCBridge?) {
        let wasJoined = userJoined
        isSuspended = true
        releaseMediaAndSignaling(bridge: bridge)
        if wasJoined && phase != "ended" {
            phase = session.isIncoming ? "ringing" : "ready"
            noticeText = "Call paused in background — tap Join to reconnect"
        }
    }

    func resume() {
        guard !disposed else { return }
        isSuspended = false
    }

    func markEnded(bridge: IOSRTCBridge?) {
        phase = "ended"
        noticeText = "Call ended"
        releaseMediaAndSignaling(bridge: bridge)
    }

    func releaseMediaAndSignaling(bridge: IOSRTCBridge?) {
        generation &+= 1
        userJoined = false
        signalingStarted = false
        awaitingSystemPermission = false
        sharePending = false
        isSharing = false
        stageNotice = ""
        if !activeRelaySession.isEmpty {
            let closing = activeRelaySession
            activeRelaySession = ""
            if let bridge {
                dispatchWork { bridge.close(closing) }
            }
        }
    }

    @discardableResult
    func sendSignaling(_ message: String, bridge: IOSRTCBridge?) -> Bool {
        guard !disposed, !isSuspended, userJoined,
              !activeRelaySession.isEmpty, let bridge,
              !message.isEmpty, message.utf8.count <= GofastrRTCSession.maximumSignalMessageBytes else {
            return false
        }
        let target = activeRelaySession
        dispatchWork { _ = bridge.send(target, message) }
        return true
    }

    func pollSignaling(bridge: IOSRTCBridge?, onResult: @escaping (GofastrRTCPollResult) -> Void) {
        guard !disposed, !isSuspended, userJoined,
              !activeRelaySession.isEmpty, let bridge else {
            return
        }
        let target = activeRelaySession
        let expectedGen = generation
        dispatchWork { [weak self] in
            let raw = bridge.poll(target)
            guard let data = raw.data(using: .utf8),
                  let decoded = try? JSONDecoder().decode(GofastrRTCPollResult.self, from: data) else {
                return
            }
            self?.dispatchMain { [weak self] in
                guard let self, !self.disposed, self.generation == expectedGen, self.userJoined else { return }
                onResult(decoded)
            }
        }
    }

    func dispose(bridge: IOSRTCBridge?) {
        guard !disposed else { return }
        disposed = true
        releaseMediaAndSignaling(bridge: bridge)
    }
}

// MARK: - UIKit Component Extension Factory & Stage View

#if canImport(UIKit)
import UIKit
import WebKit
import AVFoundation
import CoreImage
import ImageIO
import ReplayKit

enum GofastrRTCComponent: MobileComponentExtensionFactory {
    static let name = "gofastr.rtc/v1"
    static var bridge: IOSRTCBridge?

    static func capabilities() -> [String: String] {
        [name: "available"]
    }

    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView {
        let session = try GofastrRTCSession.decode(payload)
        return GofastrRTCStageController(session: session, bridge: bridge, emit: emit)
    }
}

private enum GofastrRTCPalette {
    static let bg          = UIColor(red: 0.047, green: 0.051, blue: 0.075, alpha: 1.0)
    static let tileBg      = UIColor(red: 0.094, green: 0.098, blue: 0.141, alpha: 1.0)
    static let tileSoft    = UIColor(red: 0.133, green: 0.141, blue: 0.196, alpha: 1.0)
    static let border      = UIColor(white: 1.0, alpha: 0.10)
    static let ink         = UIColor(red: 0.96, green: 0.96, blue: 0.98, alpha: 1.0)
    static let inkMuted    = UIColor(red: 0.66, green: 0.68, blue: 0.76, alpha: 1.0)
    static let indigo      = UIColor(red: 0.498, green: 0.533, blue: 0.973, alpha: 1.0)
    static let indigoSoft  = UIColor(red: 0.498, green: 0.533, blue: 0.973, alpha: 0.18)
    static let emerald     = UIColor(red: 0.318, green: 0.765, blue: 0.616, alpha: 1.0)
    static let emeraldSoft = UIColor(red: 0.318, green: 0.765, blue: 0.616, alpha: 0.18)
    static let amber       = UIColor(red: 0.929, green: 0.757, blue: 0.361, alpha: 1.0)
    static let amberSoft   = UIColor(red: 0.929, green: 0.757, blue: 0.361, alpha: 0.18)
    static let crimson     = UIColor(red: 0.878, green: 0.251, blue: 0.294, alpha: 1.0)
    static let buttonOff   = UIColor(white: 1.0, alpha: 0.13)
    static let buttonOn    = UIColor(white: 1.0, alpha: 0.94)
}

/// Captures this app's own screen with ReplayKit while it is in front, and
/// hands bounded JPEG frames to the stage. It cannot see other apps.
private final class GofastrRTCScreenCapture {
    /// A new frame as base64 JPEG. Main thread.
    var onFrame: ((String) -> Void)?
    /// The system ended the capture. Main thread.
    var onStopped: (() -> Void)?

    private let recorder = RPScreenRecorder.shared()
    private let context = CIContext()
    private let colorSpace = CGColorSpace(name: CGColorSpace.sRGB) ?? CGColorSpaceCreateDeviceRGB()
    private static let highQualityOptions: [CIImageRepresentationOption: Any] = [
        CIImageRepresentationOption(rawValue: kCGImageDestinationLossyCompressionQuality as String): 0.6
    ]
    private static let lowQualityOptions: [CIImageRepresentationOption: Any] = [
        CIImageRepresentationOption(rawValue: kCGImageDestinationLossyCompressionQuality as String): 0.35
    ]
    private let lock = NSLock()
    private var gate = GofastrRTCFrameGate()
    private var running = false
    private var generation = 0
    private var waiting: CMSampleBuffer?
    private var retryScheduled = false
    private var preferLowQuality = false
    private var lowQualityFrames = 0
    private let retryQueue = DispatchQueue(label: "gofastr.rtc.screen")

    static var isAvailable: Bool { RPScreenRecorder.shared().isAvailable }

    /// Asks the system and starts. The answer arrives on the main thread.
    func start(completion: @escaping (Bool) -> Void) {
        lock.lock()
        gate = GofastrRTCFrameGate()
        generation += 1
        preferLowQuality = false
        lowQualityFrames = 0
        let mine = generation
        lock.unlock()
        recorder.isMicrophoneEnabled = false
        // Held strongly: an answer that comes after the stage is gone must
        // still stop the capture it started.
        let recorder = self.recorder
        recorder.startCapture(handler: { [weak self] sample, type, error in
            guard let self else { return }
            if error != nil {
                DispatchQueue.main.async { self.ended(mine) }
                return
            }
            if type == .video {
                self.handle(sample, generation: mine)
            }
        }, completionHandler: { [weak self] error in
            DispatchQueue.main.async {
                guard let self else {
                    if error == nil { recorder.stopCapture { _ in } }
                    return
                }
                self.lock.lock()
                let current = self.generation == mine
                if current { self.running = error == nil }
                self.lock.unlock()
                if current {
                    completion(error == nil)
                } else if error == nil {
                    // Stopped while the system was still asking.
                    self.recorder.stopCapture { _ in }
                }
            }
        })
    }

    func stop() {
        lock.lock()
        generation += 1
        let wasRunning = running
        running = false
        waiting = nil
        retryScheduled = false
        preferLowQuality = false
        lowQualityFrames = 0
        lock.unlock()
        // Only a capture this stage started. One that is still being asked
        // for is stopped when its answer arrives.
        if wasRunning {
            recorder.stopCapture { _ in }
        }
    }

    /// The engine has drawn the last frame.
    func frameDone() {
        lock.lock()
        gate.done()
        lock.unlock()
    }

    private func ended(_ mine: Int) {
        lock.lock()
        let current = generation == mine && running
        if current { running = false }
        lock.unlock()
        if current { onStopped?() }
    }

    // ReplayKit's own queue.
    private func handle(_ sample: CMSampleBuffer, generation mine: Int) {
        let now = Int64(ProcessInfo.processInfo.systemUptime * 1000)
        lock.lock()
        let live = generation == mine && running
        let take = live && gate.offer(nowMilliseconds: now)
        // A frame the gate refuses waits, so the last picture of a screen
        // that then stops changing still goes out.
        waiting = (live && !take) ? sample : nil
        let schedule = live && !take && !retryScheduled
        if schedule { retryScheduled = true }
        lock.unlock()
        if take {
            send(sample, generation: mine)
        } else if schedule {
            scheduleRetry(generation: mine)
        }
    }

    private func scheduleRetry(generation mine: Int) {
        retryQueue.asyncAfter(deadline: .now() + .milliseconds(1000 / GofastrRTCFrameGate.maximumFPS)) { [weak self] in
            guard let self else { return }
            let now = Int64(ProcessInfo.processInfo.systemUptime * 1000)
            self.lock.lock()
            let live = self.generation == mine && self.running
            var frame: CMSampleBuffer?
            if live, self.waiting != nil, self.gate.offer(nowMilliseconds: now) {
                frame = self.waiting
                self.waiting = nil
            }
            let again = live && self.waiting != nil
            self.retryScheduled = again
            if !live { self.waiting = nil }
            self.lock.unlock()
            if let frame {
                self.send(frame, generation: mine)
            } else if again {
                self.scheduleRetry(generation: mine)
            }
        }
    }

    // The gate has taken this frame.
    private func send(_ sample: CMSampleBuffer, generation mine: Int) {
        guard let jpeg = encode(sample) else {
            frameDone()
            return
        }
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.lock.lock()
            let current = self.generation == mine && self.running
            self.lock.unlock()
            if current {
                self.onFrame?(jpeg)
            }
        }
    }

    // Returns nil for a frame that does not fit the limits.
    private func encode(_ sample: CMSampleBuffer) -> String? {
        guard let pixels = CMSampleBufferGetImageBuffer(sample) else { return nil }
        var image = CIImage(cvPixelBuffer: pixels)
        let extent = image.extent
        guard extent.width >= 2, extent.height >= 2 else { return nil }
        let size = GofastrRTCFrameGate.frameSize(width: Int(extent.width), height: Int(extent.height))
        let scale = min(CGFloat(size.width) / extent.width, CGFloat(size.height) / extent.height)
        if scale < 1 {
            image = image.transformed(by: CGAffineTransform(scaleX: scale, y: scale))
        }
        lock.lock()
        let tryHighFirst = !preferLowQuality || lowQualityFrames >= 30
        lock.unlock()
        if tryHighFirst {
            if let data = context.jpegRepresentation(of: image, colorSpace: colorSpace, options: Self.highQualityOptions),
               data.count <= GofastrRTCFrameGate.maximumFrameBytes {
                lock.lock()
                preferLowQuality = false
                lowQualityFrames = 0
                lock.unlock()
                return data.base64EncodedString()
            }
        }
        if let data = context.jpegRepresentation(of: image, colorSpace: colorSpace, options: Self.lowQualityOptions),
           data.count <= GofastrRTCFrameGate.maximumFrameBytes {
            lock.lock()
            preferLowQuality = true
            lowQualityFrames = tryHighFirst ? 1 : (lowQualityFrames + 1)
            lock.unlock()
            return data.base64EncodedString()
        }
        return nil
    }
}

private final class GofastrRTCScriptProxy: NSObject, WKScriptMessageHandler {
    weak var delegate: WKScriptMessageHandler?

    init(_ delegate: WKScriptMessageHandler) {
        self.delegate = delegate
    }

    func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
        delegate?.userContentController(userContentController, didReceive: message)
    }
}

private struct GofastrRTCPeerVisual {
    let id: String
    let name: String
    let isSelf: Bool
    var muted: Bool
    var video: Bool
    var speaking: Bool
    var state: String
}

private final class GofastrRTCParticipantTileView: UIView {
    let peerID: String
    private var isCompact: Bool

    private let halo = UIView()
    private let avatar = UIView()
    private let initialsLabel = UILabel()
    private let captionPill = UIView()
    private let muteIcon: UIImageView
    private let waveIcon: UIImageView
    private let nameLabel = UILabel()
    private let stateLabel = UILabel()

    private let haloWidthConstraint: NSLayoutConstraint
    private let haloHeightConstraint: NSLayoutConstraint
    private let avatarWidthConstraint: NSLayoutConstraint
    private let avatarHeightConstraint: NSLayoutConstraint

    init(peer: GofastrRTCPeerVisual, compact: Bool) {
        self.peerID = peer.id
        self.isCompact = compact
        let iconCfg = UIImage.SymbolConfiguration(pointSize: 11, weight: .bold)
        self.muteIcon = UIImageView(image: UIImage(systemName: "mic.slash.fill", withConfiguration: iconCfg))
        self.waveIcon = UIImageView(image: UIImage(systemName: "waveform", withConfiguration: iconCfg))

        let avatarSize: CGFloat = compact ? 64 : 92
        let haloSize: CGFloat = avatarSize + 24
        self.haloWidthConstraint = halo.widthAnchor.constraint(equalToConstant: haloSize)
        self.haloHeightConstraint = halo.heightAnchor.constraint(equalToConstant: haloSize)
        self.avatarWidthConstraint = avatar.widthAnchor.constraint(equalToConstant: avatarSize)
        self.avatarHeightConstraint = avatar.heightAnchor.constraint(equalToConstant: avatarSize)

        super.init(frame: .zero)

        backgroundColor = GofastrRTCPalette.tileBg
        layer.cornerRadius = 22
        layer.cornerCurve = .continuous
        clipsToBounds = true

        halo.backgroundColor = GofastrRTCPalette.emerald.withAlphaComponent(0.18)
        halo.layer.cornerRadius = haloSize / 2
        halo.layer.borderWidth = 2.0
        halo.layer.borderColor = GofastrRTCPalette.emerald.withAlphaComponent(0.55).cgColor
        halo.translatesAutoresizingMaskIntoConstraints = false
        addSubview(halo)

        avatar.layer.cornerRadius = avatarSize / 2
        avatar.translatesAutoresizingMaskIntoConstraints = false
        addSubview(avatar)

        initialsLabel.font = UIFont.systemFont(ofSize: avatarSize * 0.36, weight: .bold)
        initialsLabel.textColor = .white
        initialsLabel.translatesAutoresizingMaskIntoConstraints = false
        avatar.addSubview(initialsLabel)

        captionPill.backgroundColor = UIColor(white: 0.0, alpha: 0.46)
        captionPill.layer.cornerRadius = 11
        captionPill.layer.cornerCurve = .continuous
        captionPill.translatesAutoresizingMaskIntoConstraints = false
        addSubview(captionPill)

        let capRow = UIStackView()
        capRow.axis = .horizontal
        capRow.alignment = .center
        capRow.spacing = 5
        capRow.translatesAutoresizingMaskIntoConstraints = false
        captionPill.addSubview(capRow)

        muteIcon.tintColor = GofastrRTCPalette.crimson
        waveIcon.tintColor = GofastrRTCPalette.emerald

        nameLabel.font = UIFont.systemFont(ofSize: 12.5, weight: .semibold)
        nameLabel.textColor = GofastrRTCPalette.ink

        stateLabel.font = UIFont.systemFont(ofSize: 11, weight: .medium)
        stateLabel.textColor = GofastrRTCPalette.inkMuted

        capRow.addArrangedSubview(muteIcon)
        capRow.addArrangedSubview(waveIcon)
        capRow.addArrangedSubview(nameLabel)
        capRow.addArrangedSubview(stateLabel)

        NSLayoutConstraint.activate([
            haloWidthConstraint,
            haloHeightConstraint,
            halo.centerXAnchor.constraint(equalTo: centerXAnchor),
            halo.centerYAnchor.constraint(equalTo: centerYAnchor, constant: -10),

            avatarWidthConstraint,
            avatarHeightConstraint,
            avatar.centerXAnchor.constraint(equalTo: halo.centerXAnchor),
            avatar.centerYAnchor.constraint(equalTo: halo.centerYAnchor),

            initialsLabel.centerXAnchor.constraint(equalTo: avatar.centerXAnchor),
            initialsLabel.centerYAnchor.constraint(equalTo: avatar.centerYAnchor),

            captionPill.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 12),
            captionPill.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -12),
            captionPill.trailingAnchor.constraint(lessThanOrEqualTo: trailingAnchor, constant: -12),

            capRow.topAnchor.constraint(equalTo: captionPill.topAnchor, constant: 5),
            capRow.bottomAnchor.constraint(equalTo: captionPill.bottomAnchor, constant: -5),
            capRow.leadingAnchor.constraint(equalTo: captionPill.leadingAnchor, constant: 9),
            capRow.trailingAnchor.constraint(equalTo: captionPill.trailingAnchor, constant: -9)
        ])

        apply(peer, compact: compact)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) not supported") }

    func apply(_ peer: GofastrRTCPeerVisual, compact: Bool) {
        if compact != isCompact {
            isCompact = compact
            let avatarSize: CGFloat = compact ? 64 : 92
            let haloSize: CGFloat = avatarSize + 24
            haloWidthConstraint.constant = haloSize
            haloHeightConstraint.constant = haloSize
            halo.layer.cornerRadius = haloSize / 2
            avatarWidthConstraint.constant = avatarSize
            avatarHeightConstraint.constant = avatarSize
            avatar.layer.cornerRadius = avatarSize / 2
            initialsLabel.font = UIFont.systemFont(ofSize: avatarSize * 0.36, weight: .bold)
        }

        let activeSpeaking = peer.speaking && !peer.muted
        layer.borderWidth = activeSpeaking ? 1.75 : 0.85
        layer.borderColor = activeSpeaking
            ? GofastrRTCPalette.emerald.cgColor
            : GofastrRTCPalette.border.cgColor

        halo.isHidden = !activeSpeaking
        halo.alpha = activeSpeaking ? 1.0 : 0.0

        avatar.backgroundColor = peer.isSelf
            ? GofastrRTCPalette.indigo.withAlphaComponent(0.32)
            : UIColor(red: 0.25, green: 0.27, blue: 0.45, alpha: 1.0)
        initialsLabel.text = GofastrRTCSession.initials(for: peer.name)

        muteIcon.isHidden = !peer.muted
        waveIcon.isHidden = !activeSpeaking
        nameLabel.text = peer.isSelf ? "\(peer.name) (You)" : peer.name

        if !peer.isSelf && !peer.state.isEmpty && peer.state != "connected" {
            let formatted: String
            switch peer.state {
            case "ringing": formatted = "· Ringing"
            case "ready": formatted = "· Ready"
            case "offline": formatted = "· Offline"
            case "failed", "disconnected": formatted = "· Reconnecting"
            default: formatted = "· Connecting"
            }
            stateLabel.text = formatted
            stateLabel.isHidden = false
        } else {
            stateLabel.text = nil
            stateLabel.isHidden = true
        }
    }
}

private final class GofastrRTCStageController: MobileComponentExtensionView {
    private let stageView: GofastrRTCStageView

    var view: UIView { stageView }
    var awaitingSystemPermission: Bool { stageView.awaitingSystemPermission }

    init(session: GofastrRTCSession, bridge: IOSRTCBridge?, emit: @escaping (String) -> Void) {
        self.stageView = GofastrRTCStageView(session: session, bridge: bridge, emit: emit)
    }

    func update(payload: String, emit: @escaping (String) -> Void) throws {
        let next = try GofastrRTCSession.decode(payload)
        stageView.applyUpdate(next, emit: emit)
    }

    func dispose() {
        stageView.teardown()
    }
}

private final class GofastrRTCStageView: UIView, WKUIDelegate, WKNavigationDelegate, WKScriptMessageHandler {
    private static let scriptHandlerName = "gofastrRTC"
    private static let signalHandlerName = "gofastrRTCSignal"

    private let core: GofastrRTCStageCoordinator
    private let bridge: IOSRTCBridge?
    private var emit: (String) -> Void
    private var isFrontCamera = true
    private var isFlippingCamera = false
    private var isTogglingCamera = false
    private var controlSeq: Int = 0
    private var pendingControlSeq: Int = 0
    private var cameraControlSeq: Int = 0
    private var flipControlSeq: Int = 0
    private var peers: [GofastrRTCPeerVisual] = []
    private var tileViewsByID: [String: GofastrRTCParticipantTileView] = [:]
    private var renderedPeerIDs: [String] = []
    private var hasReceivedLiveRoster = false
    private var hasAnyLiveWebVideo = false
    private var lastAnnouncedPhase = ""
    private var lastAnnouncedNotice = ""

    // The engine page clears the permission flag with its next state, so the
    // pending share is counted too while ReplayKit asks.
    var awaitingSystemPermission: Bool { core.waitsForSystemQuestion }

    private weak var hostViewController: UIViewController?
    private var previousNavBarHidden = false
    private var previousTabBarHidden = false
    private var previousBackgroundColor: UIColor?
    private var overlayMounted = false

    private let stageOverlay = UIView()
    private let ambientGradient = CAGradientLayer()
    private let webVideoHost = UIView()
    private var webView: WKWebView?

    private let titleLabel = UILabel()
    private let timerLabel = UILabel()
    private let statusPill = UIView()
    private let statusDot = UIView()
    private let statusLabel = UILabel()
    private let modeBadge = UILabel()
    private let endAllButton = UIButton(type: .system)
    private let noticeBanner = UIView()
    private let noticeLabel = UILabel()

    private let gridContainer = UIStackView()
    private let pipCard = UIView()
    private let pipTitleLabel = UILabel()
    private let pipSubLabel = UILabel()
    private let pipAvatar = UIView()
    private let pipInitials = UILabel()

    private let joinButton = UIButton(type: .system)
    private let joinVideoButton = UIButton(type: .system)
    private let muteButton = UIButton(type: .system)
    private let speakerButton = UIButton(type: .system)
    private let cameraButton = UIButton(type: .system)
    private let flipButton = UIButton(type: .system)
    private let hangupButton = UIButton(type: .system)
    private let extrasRow = UIStackView()
    private let shareButton = UIButton(type: .system)
    private let micButton = UIButton(type: .system)
    private let sharingBanner = UIView()

    private static let microphoneDefaultsKey = "gofastr.rtc.microphone"
    private let micChoice = GofastrRTCMicrophoneChoice(
        rememberedID: UserDefaults.standard.string(forKey: GofastrRTCStageView.microphoneDefaultsKey) ?? ""
    )
    private var micMenuKey = ""
    private let screenCapture = GofastrRTCScreenCapture()
    // The engine has confirmed that it sends the screen.
    private var engineSharing = false
    private var sharingPeerName = ""

    private var clockTimer: Timer?
    private var pollTimer: Timer?
    private var startedTimestamp: TimeInterval
    private var audioSessionActive = false

    init(session: GofastrRTCSession, bridge: IOSRTCBridge?, emit: @escaping (String) -> Void) {
        self.core = GofastrRTCStageCoordinator(session: session)
        self.bridge = bridge
        self.emit = emit
        self.startedTimestamp = Self.resolveStartTimestamp(session)
        super.init(frame: .zero)

        backgroundColor = GofastrRTCPalette.bg
        translatesAutoresizingMaskIntoConstraints = false
        heightAnchor.constraint(greaterThanOrEqualToConstant: 420).isActive = true

        NotificationCenter.default.addObserver(
            self,
            selector: #selector(handleDidEnterBackground(_:)),
            name: UIScene.didEnterBackgroundNotification,
            object: nil
        )
        NotificationCenter.default.addObserver(
            self,
            selector: #selector(handleDidActivate(_:)),
            name: UIScene.didActivateNotification,
            object: nil
        )
        NotificationCenter.default.addObserver(
            self,
            selector: #selector(handleAudioRouteChange(_:)),
            name: AVAudioSession.routeChangeNotification,
            object: nil
        )
        screenCapture.onFrame = { [weak self] jpeg in self?.deliverScreenFrame(jpeg) }
        screenCapture.onStopped = { [weak self] in self?.stopShare(notice: "Screen sharing stopped") }

        refreshMicrophones()
        seedInitialPeers()
        buildStageOverlay()
        updateChrome()
        updateTimerLabel()
        syncGrid()
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) not supported") }

    deinit {
        NotificationCenter.default.removeObserver(self)
        let timer = clockTimer
        let poll = pollTimer
        let wv = webView
        let overlay = stageOverlay
        let hostVC = hostViewController
        let prevNav = previousNavBarHidden
        let prevTab = previousTabBarHidden
        let prevBg = previousBackgroundColor
        let wasMounted = overlayMounted
        let wasAudioActive = audioSessionActive
        let capture = screenCapture
        let cleanup = {
            capture.stop()
            timer?.invalidate()
            poll?.invalidate()
            if let wv {
                wv.configuration.userContentController.removeScriptMessageHandler(forName: GofastrRTCStageView.scriptHandlerName)
                wv.configuration.userContentController.removeScriptMessageHandler(forName: GofastrRTCStageView.signalHandlerName)
                wv.uiDelegate = nil
                wv.navigationDelegate = nil
                wv.stopLoading()
                wv.removeFromSuperview()
            }
            if wasAudioActive {
                let av = AVAudioSession.sharedInstance()
                try? av.overrideOutputAudioPort(.none)
                try? av.setActive(false, options: [.notifyOthersOnDeactivation])
            }
            if wasMounted {
                overlay.removeFromSuperview()
                if let hostVC {
                    hostVC.navigationController?.setNavigationBarHidden(prevNav, animated: false)
                    hostVC.tabBarController?.tabBar.isHidden = prevTab
                    hostVC.view.backgroundColor = prevBg
                }
            }
        }
        if Thread.isMainThread {
            cleanup()
        } else {
            DispatchQueue.main.async(execute: cleanup)
        }
    }

    private static func resolveStartTimestamp(_ session: GofastrRTCSession) -> TimeInterval {
        if let ans = session.answeredAt, ans > 0 {
            return TimeInterval(ans)
        }
        if let started = session.startedAt, started > 0 {
            return TimeInterval(started)
        }
        return Date().timeIntervalSince1970
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window != nil && !core.disposed {
            // Media and signaling wait for Join or Answer, unless the session has a new joinToken.
            mountFullScreenOverlayIfNeeded()
            joinWithToken()
        }
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        ambientGradient.frame = stageOverlay.bounds
    }

    @objc private func handleDidEnterBackground(_ note: Notification) {
        guard !core.disposed else { return }
        if let scene = note.object as? UIScene, let myScene = window?.windowScene, scene !== myScene {
            return
        }
        // ReplayKit captures this app only while it is in front.
        stopShare(notice: "")
        core.suspend(bridge: bridge)
        resetWebViewOnly()
        updateChrome()
        updateTimerLabel()
        syncGrid()
    }

    @objc private func handleDidActivate(_ note: Notification) {
        guard !core.disposed else { return }
        if let scene = note.object as? UIScene, let myScene = window?.windowScene, scene !== myScene {
            return
        }
        core.resume()
        updateChrome()
        updateTimerLabel()
    }

    func applyUpdate(_ next: GofastrRTCSession, emit nextEmit: @escaping (String) -> Void) {
        guard !core.disposed else { return }
        self.emit = nextEmit
        let restarted = core.applySession(next, bridge: bridge)

        if !restarted {
            if let ans = next.answeredAt, ans > 0 {
                startedTimestamp = TimeInterval(ans)
            }
            if next.state == "ended" {
                resetWebViewOnly()
                updateTimerLabel()
            }
            if !hasReceivedLiveRoster {
                seedInitialPeers()
            }
            if next.screenShare != true {
                stopShare(notice: "")
            }
            refreshMicrophones()
            updateChrome()
            syncGrid()
            joinWithToken()
            return
        }

        resetWebViewOnly()
        isFrontCamera = true
        isFlippingCamera = false
        isTogglingCamera = false
        controlSeq = 0
        pendingControlSeq = 0
        cameraControlSeq = 0
        flipControlSeq = 0
        hasReceivedLiveRoster = false
        hasAnyLiveWebVideo = false
        tileViewsByID.removeAll()
        renderedPeerIDs.removeAll()
        startedTimestamp = Self.resolveStartTimestamp(next)
        seedInitialPeers()
        updateChrome()
        updateTimerLabel()
        syncGrid()
        joinWithToken()
    }

    private func resetWebViewOnly() {
        // The share ends with the call.
        screenCapture.stop()
        core.shareEnded()
        engineSharing = false
        sharingPeerName = ""
        webVideoHost.isUserInteractionEnabled = false
        clockTimer?.invalidate()
        clockTimer = nil
        pollTimer?.invalidate()
        pollTimer = nil
        isFlippingCamera = false
        isTogglingCamera = false
        pendingControlSeq = 0
        cameraControlSeq = 0
        flipControlSeq = 0
        hasAnyLiveWebVideo = false

        if let wv = webView {
            webView = nil
            wv.configuration.userContentController.removeScriptMessageHandler(forName: Self.scriptHandlerName)
            wv.configuration.userContentController.removeScriptMessageHandler(forName: Self.signalHandlerName)
            wv.uiDelegate = nil
            wv.navigationDelegate = nil
            wv.isHidden = true
            var finished = false
            let finalize: () -> Void = {
                guard !finished else { return }
                finished = true
                wv.stopLoading()
                wv.loadHTMLString("", baseURL: nil)
                wv.removeFromSuperview()
            }
            wv.evaluateJavaScript("window.__gofastrRTC && window.__gofastrRTC.hangup();") { _, _ in
                finalize()
            }
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.15, execute: finalize)
        }

        deactivateAudioSession()
    }

    func teardown() {
        guard !core.disposed else { return }
        NotificationCenter.default.removeObserver(self)
        core.dispose(bridge: bridge)
        resetWebViewOnly()
        stageOverlay.removeFromSuperview()
        if let vc = hostViewController {
            vc.navigationController?.setNavigationBarHidden(previousNavBarHidden, animated: false)
            vc.tabBarController?.tabBar.isHidden = previousTabBarHidden
            vc.view.backgroundColor = previousBackgroundColor
        }
        overlayMounted = false
    }

    // MARK: - Full-Screen Modal Overlay Hosting

    private func nearestViewController() -> UIViewController? {
        var r: UIResponder? = next
        while let current = r {
            if let vc = current as? UIViewController { return vc }
            r = current.next
        }
        return nil
    }

    private func mountFullScreenOverlayIfNeeded() {
        guard !overlayMounted, !core.disposed, let vc = nearestViewController() else { return }
        overlayMounted = true
        hostViewController = vc
        previousNavBarHidden = vc.navigationController?.isNavigationBarHidden ?? false
        previousTabBarHidden = vc.tabBarController?.tabBar.isHidden ?? false
        previousBackgroundColor = vc.view.backgroundColor

        vc.navigationController?.setNavigationBarHidden(true, animated: false)
        vc.tabBarController?.tabBar.isHidden = true
        vc.view.backgroundColor = GofastrRTCPalette.bg

        stageOverlay.translatesAutoresizingMaskIntoConstraints = false
        stageOverlay.accessibilityViewIsModal = true
        vc.view.addSubview(stageOverlay)
        NSLayoutConstraint.activate([
            stageOverlay.topAnchor.constraint(equalTo: vc.view.topAnchor),
            stageOverlay.bottomAnchor.constraint(equalTo: vc.view.bottomAnchor),
            stageOverlay.leadingAnchor.constraint(equalTo: vc.view.leadingAnchor),
            stageOverlay.trailingAnchor.constraint(equalTo: vc.view.trailingAnchor)
        ])
        vc.view.layoutIfNeeded()
        ambientGradient.frame = stageOverlay.bounds
    }

    // MARK: - Explicit Join & Audio Session

    private func joinWithToken() {
        guard window != nil, core.takeJoinToken(visible: UIApplication.shared.applicationState != .background && !MobileComponentExtensions.leftSinceAction, actionID: MobileComponentExtensions.lastActionID) else { return }
        joinCall(wantVideo: core.session.startVideo ?? false)
    }

    private func joinCall(wantVideo: Bool) {
        let hasMic = GofastrRTCSession.hasPurpose("NSMicrophoneUsageDescription")
        let hasCam = GofastrRTCSession.hasPurpose("NSCameraUsageDescription")
        guard core.requestJoin(wantVideo: wantVideo, bridge: bridge, hasMicPurpose: hasMic, hasCameraPurpose: hasCam) else {
            updateChrome()
            return
        }
        startedTimestamp = Self.resolveStartTimestamp(core.session)
        if clockTimer == nil {
            clockTimer = Timer.scheduledTimer(withTimeInterval: 1.0, repeats: true) { [weak self] _ in
                self?.updateTimerLabel()
            }
        }
        configureAudioSession(callStarts: true)
        startWebRTCEngine()
        seedInitialPeers()
        updateChrome()
        updateTimerLabel()
        syncGrid()
    }

    private func startSignalingPollTimer() {
        pollTimer?.invalidate()
        pollTimer = Timer.scheduledTimer(withTimeInterval: 0.06, repeats: true) { [weak self] _ in
            guard let self, !self.core.disposed, self.core.userJoined else { return }
            self.core.pollSignaling(bridge: self.bridge) { [weak self] res in
                self?.deliverPolledSignaling(res)
            }
        }
    }

    private func deliverPolledSignaling(_ res: GofastrRTCPollResult) {
        guard !core.disposed, let wv = webView else { return }
        if !res.ok {
            core.setPhase("disconnected")
            core.setNoticeText(res.error ?? "Signaling disconnected")
            pollTimer?.invalidate()
            pollTimer = nil
            updateChrome()
            postSignalState(["state": "closed", "error": res.error ?? ""], to: wv)
            return
        }
        if let messages = res.messages {
            for msg in messages where msg.utf8.count <= GofastrRTCSession.maximumSignalMessageBytes {
                if let data = try? JSONSerialization.data(withJSONObject: [msg]),
                   let arrStr = String(data: data, encoding: .utf8) {
                    let safe = GofastrRTCSession.escapeJSONForScript(arrStr)
                    wv.evaluateJavaScript("window.__gofastrRTC && window.__gofastrRTC.onGoSignal(\(safe)[0]);", completionHandler: nil)
                }
            }
        }
        if let st = res.state, !st.isEmpty {
            postSignalState(["state": st, "closeCode": res.closeCode ?? 0, "error": res.error ?? ""], to: wv)
            if st == "closed" {
                pollTimer?.invalidate()
                pollTimer = nil
            }
        }
    }

    private func postSignalState(_ state: [String: Any], to wv: WKWebView) {
        guard let data = try? JSONSerialization.data(withJSONObject: state),
              let json = String(data: data, encoding: .utf8) else { return }
        wv.evaluateJavaScript("window.__gofastrRTC && window.__gofastrRTC.onGoSignalState(\(GofastrRTCSession.escapeJSONForScript(json)));", completionHandler: nil)
    }

    private func seedInitialPeers() {
        let session = core.session
        let viewerID = session.viewerId ?? ""
        let viewerName = (session.viewerName?.isEmpty == false) ? session.viewerName! : "You"
        var list: [GofastrRTCPeerVisual] = []

        if let rawParticipants = session.participants, !rawParticipants.isEmpty {
            for p in rawParticipants {
                if !viewerID.isEmpty && p.id == viewerID { continue }
                list.append(GofastrRTCPeerVisual(
                    id: p.id,
                    name: p.name.isEmpty ? "Participant" : p.name,
                    isSelf: false,
                    muted: false,
                    video: false,
                    speaking: false,
                    state: session.isOffline ? "offline" : (core.userJoined ? "connecting" : core.phase)
                ))
            }
        } else if !session.isHuddle {
            let remoteName = (session.title?.isEmpty == false) ? session.title! : "Participant"
            list.append(GofastrRTCPeerVisual(
                id: "remote",
                name: remoteName,
                isSelf: false,
                muted: false,
                video: false,
                speaking: false,
                state: session.isOffline ? "offline" : ((session.state == "ringing") ? "ringing" : (core.userJoined ? "connecting" : "ready"))
            ))
        }

        if session.isHuddle || list.isEmpty {
            list.append(GofastrRTCPeerVisual(
                id: "self",
                name: viewerName,
                isSelf: true,
                muted: core.isMuted,
                video: core.isCameraOn,
                speaking: false,
                state: session.isOffline ? "offline" : (core.userJoined ? "connected" : "ready")
            ))
        }
        peers = list
    }

    private func configureAudioSession(callStarts: Bool = false) {
        let av = AVAudioSession.sharedInstance()
        do {
            try av.setCategory(
                .playAndRecord,
                mode: core.isCameraOn ? .videoChat : .voiceChat,
                options: [.allowBluetooth, .allowBluetoothA2DP]
            )
            try av.setActive(true)
            audioSessionActive = true
            refreshMicrophones()
            if callStarts && microphoneChoiceOn {
                // A remembered headset that is connected beats the speaker.
                core.setSpeakerOn(micChoice.speakerAtCallStart(core.isSpeakerOn))
            }
            try av.overrideOutputAudioPort(core.isSpeakerOn ? .speaker : .none)
        } catch {
            // Simulator or restricted audio route: proceed gracefully.
        }
        applyChosenMicrophone(callStarts: callStarts)
    }

    // MARK: - Microphone choice

    /// Choosing the microphone is the app's decision. Without it the stage
    /// has no control and leaves the input to iOS as it always did.
    private var microphoneChoiceOn: Bool { core.session.microphoneChoice == true }

    /// Lists the inputs iOS offers. It opens none of them. iOS lists inputs
    /// only while the audio session has a recording category, which the stage
    /// sets when the person joins.
    private func refreshMicrophones() {
        guard microphoneChoiceOn else {
            micChoice.setMicrophones([])
            return
        }
        let av = AVAudioSession.sharedInstance()
        let inputs = (av.availableInputs ?? []).map {
            GofastrRTCMicrophone(id: $0.uid, name: $0.portName, isBuiltIn: $0.portType == .builtInMic)
        }
        let gone = micChoice.setMicrophones(inputs)
        if gone && core.userJoined {
            try? av.setPreferredInput(nil)
            core.setStageNotice(GofastrRTCMicrophoneChoice.goneNotice)
        }
    }

    /// Uses the remembered microphone for this call, or says that it is gone.
    private func applyChosenMicrophone(callStarts: Bool) {
        guard microphoneChoiceOn, core.userJoined, !micChoice.chosenID.isEmpty else { return }
        let av = AVAudioSession.sharedInstance()
        guard let chosen = micChoice.chosen,
              let port = av.availableInputs?.first(where: { $0.uid == chosen.id }) else {
            if callStarts {
                core.setStageNotice(GofastrRTCMicrophoneChoice.goneNotice)
            }
            return
        }
        if av.preferredInput?.uid != port.uid {
            try? av.setPreferredInput(port)
        }
    }

    // Changes the route only. The call and its mute stay as they are.
    private func chooseMicrophone(_ microphone: GofastrRTCMicrophone) {
        guard !core.disposed, microphoneChoiceOn, micChoice.choose(microphone.id) else { return }
        UserDefaults.standard.set(microphone.id, forKey: Self.microphoneDefaultsKey)
        let av = AVAudioSession.sharedInstance()
        if let port = av.availableInputs?.first(where: { $0.uid == microphone.id }) {
            if !microphone.isBuiltIn && core.isSpeakerOn && core.userJoined {
                // The speaker uses the phone's own microphone.
                core.setSpeakerOn(false)
                try? av.overrideOutputAudioPort(.none)
            }
            try? av.setPreferredInput(port)
        }
        core.clearStageNotice()
        UIAccessibility.post(notification: .announcement, argument: "Microphone: \(microphone.name)")
        updateChrome()
    }

    @objc private func handleAudioRouteChange(_ note: Notification) {
        DispatchQueue.main.async { [weak self] in
            guard let self, !self.core.disposed else { return }
            self.refreshMicrophones()
            self.updateChrome()
        }
    }

    // MARK: - Screen sharing

    private func toggleShare() {
        guard !core.disposed else { return }
        if core.isSharing || core.sharePending {
            stopShare(notice: "")
            return
        }
        guard core.beginShare(deviceCanShare: GofastrRTCScreenCapture.isAvailable) else { return }
        core.clearStageNotice()
        // The system's question makes the app inactive for a moment.
        core.setAwaitingSystemPermission(true)
        updateChrome()
        screenCapture.start { [weak self] started in
            guard let self, !self.core.disposed else { return }
            self.core.setAwaitingSystemPermission(false)
            guard started, self.core.shareStarted() else {
                let refused = self.core.sharePending
                self.screenCapture.stop()
                self.core.shareEnded()
                if refused {
                    self.core.setStageNotice("Screen sharing was not allowed")
                }
                self.updateChrome()
                return
            }
            self.controlSeq += 1
            let seq = self.controlSeq
            self.pendingControlSeq = seq
            self.sendEngineControl(seq: seq, call: "startScreen(\(seq))")
            UIAccessibility.post(notification: .announcement, argument: "You are sharing this app")
            self.updateChrome()
        }
    }

    /// Ends a share or a pending one. The camera comes back if it was on.
    private func stopShare(notice: String) {
        guard core.isSharing || core.sharePending else { return }
        screenCapture.stop()
        core.shareEnded()
        engineSharing = false
        if webView != nil && core.userJoined {
            controlSeq += 1
            let seq = controlSeq
            pendingControlSeq = seq
            sendEngineControl(seq: seq, call: "stopScreen(\(seq))")
        }
        if !notice.isEmpty {
            core.setStageNotice(notice)
        }
        updateChrome()
    }

    private func deliverScreenFrame(_ jpeg: String) {
        guard !core.disposed, core.isSharing, let wv = webView else {
            screenCapture.frameDone()
            return
        }
        // Base64 has no character that could end the string.
        wv.evaluateJavaScript("window.__gofastrRTC && window.__gofastrRTC.screenFrame('\(jpeg)');") { [weak self] _, error in
            if error != nil { self?.screenCapture.frameDone() }
        }
    }

    private func deactivateAudioSession() {
        guard audioSessionActive else { return }
        audioSessionActive = false
        let av = AVAudioSession.sharedInstance()
        try? av.overrideOutputAudioPort(.none)
        try? av.setActive(false, options: [.notifyOthersOnDeactivation])
    }

    // MARK: - Native UIKit Stage Layout

    private func buildStageOverlay() {
        stageOverlay.backgroundColor = GofastrRTCPalette.bg
        stageOverlay.accessibilityIdentifier = "gofastr.rtc.stage"
        stageOverlay.accessibilityViewIsModal = true

        ambientGradient.colors = [
            UIColor(red: 0.11, green: 0.125, blue: 0.23, alpha: 1.0).cgColor,
            GofastrRTCPalette.bg.cgColor
        ]
        ambientGradient.locations = [0.0, 0.34]
        ambientGradient.startPoint = CGPoint(x: 0.5, y: 0.0)
        ambientGradient.endPoint = CGPoint(x: 0.5, y: 1.0)
        stageOverlay.layer.insertSublayer(ambientGradient, at: 0)

        let headerStack = UIStackView()
        headerStack.axis = .vertical
        headerStack.spacing = 8
        headerStack.translatesAutoresizingMaskIntoConstraints = false
        stageOverlay.addSubview(headerStack)

        let headerRow = UIStackView()
        headerRow.axis = .horizontal
        headerRow.alignment = .center
        headerRow.spacing = 10

        let backBtn = UIButton(type: .system)
        backBtn.setImage(UIImage(systemName: "chevron.down", withConfiguration: UIImage.SymbolConfiguration(pointSize: 15, weight: .bold)), for: .normal)
        backBtn.tintColor = GofastrRTCPalette.ink
        backBtn.backgroundColor = GofastrRTCPalette.buttonOff
        backBtn.layer.cornerRadius = 18
        backBtn.translatesAutoresizingMaskIntoConstraints = false
        backBtn.accessibilityIdentifier = "gofastr.rtc.back"
        backBtn.accessibilityLabel = "Leave call"
        NSLayoutConstraint.activate([
            backBtn.widthAnchor.constraint(equalToConstant: 36),
            backBtn.heightAnchor.constraint(equalToConstant: 36)
        ])
        backBtn.addAction(UIAction { [weak self] _ in self?.handleHangup(endForAll: false) }, for: .touchUpInside)

        titleLabel.font = UIFont.systemFont(ofSize: 19, weight: .bold)
        titleLabel.textColor = GofastrRTCPalette.ink
        titleLabel.numberOfLines = 1
        titleLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        titleLabel.accessibilityIdentifier = "gofastr.rtc.title"

        let modeBadgeWrap = UIView()
        modeBadgeWrap.backgroundColor = GofastrRTCPalette.indigoSoft
        modeBadgeWrap.layer.cornerRadius = 10
        modeBadgeWrap.layer.cornerCurve = .continuous
        modeBadgeWrap.setContentHuggingPriority(.required, for: .horizontal)
        modeBadgeWrap.setContentCompressionResistancePriority(.required, for: .horizontal)
        modeBadge.font = UIFont.systemFont(ofSize: 11.5, weight: .semibold)
        modeBadge.textColor = GofastrRTCPalette.indigo
        modeBadge.translatesAutoresizingMaskIntoConstraints = false
        modeBadge.accessibilityIdentifier = "gofastr.rtc.mode"
        modeBadgeWrap.addSubview(modeBadge)
        NSLayoutConstraint.activate([
            modeBadge.topAnchor.constraint(equalTo: modeBadgeWrap.topAnchor, constant: 5),
            modeBadge.bottomAnchor.constraint(equalTo: modeBadgeWrap.bottomAnchor, constant: -5),
            modeBadge.leadingAnchor.constraint(equalTo: modeBadgeWrap.leadingAnchor, constant: 9),
            modeBadge.trailingAnchor.constraint(equalTo: modeBadgeWrap.trailingAnchor, constant: -9)
        ])

        var endAllCfg = UIButton.Configuration.filled()
        endAllCfg.title = "End All"
        endAllCfg.baseBackgroundColor = GofastrRTCPalette.crimson.withAlphaComponent(0.24)
        endAllCfg.baseForegroundColor = UIColor(red: 1.0, green: 0.56, blue: 0.58, alpha: 1.0)
        endAllCfg.cornerStyle = .capsule
        endAllCfg.contentInsets = NSDirectionalEdgeInsets(top: 6, leading: 10, bottom: 6, trailing: 10)
        endAllCfg.titleTextAttributesTransformer = UIConfigurationTextAttributesTransformer { incoming in
            var out = incoming
            out.font = UIFont.systemFont(ofSize: 11.5, weight: .bold)
            return out
        }
        endAllButton.configuration = endAllCfg
        endAllButton.setContentHuggingPriority(.required, for: .horizontal)
        endAllButton.setContentCompressionResistancePriority(.required, for: .horizontal)
        endAllButton.accessibilityIdentifier = "gofastr.rtc.end_all"
        endAllButton.accessibilityLabel = "End call for everyone"
        endAllButton.addAction(UIAction { [weak self] _ in self?.handleHangup(endForAll: true) }, for: .touchUpInside)

        headerRow.addArrangedSubview(backBtn)
        headerRow.addArrangedSubview(titleLabel)
        headerRow.addArrangedSubview(modeBadgeWrap)
        headerRow.addArrangedSubview(endAllButton)

        let subRow = UIStackView()
        subRow.axis = .horizontal
        subRow.alignment = .center
        subRow.spacing = 8

        let leadingIndent = UIView()
        leadingIndent.translatesAutoresizingMaskIntoConstraints = false
        leadingIndent.widthAnchor.constraint(equalToConstant: 38).isActive = true

        statusPill.backgroundColor = GofastrRTCPalette.emeraldSoft
        statusPill.layer.cornerRadius = 10
        statusPill.layer.cornerCurve = .continuous
        statusPill.setContentHuggingPriority(.required, for: .horizontal)
        statusPill.setContentCompressionResistancePriority(.required, for: .horizontal)
        let pillInner = UIStackView()
        pillInner.axis = .horizontal
        pillInner.alignment = .center
        pillInner.spacing = 5
        pillInner.translatesAutoresizingMaskIntoConstraints = false
        statusPill.addSubview(pillInner)

        statusDot.backgroundColor = GofastrRTCPalette.emerald
        statusDot.layer.cornerRadius = 3
        statusDot.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            statusDot.widthAnchor.constraint(equalToConstant: 6),
            statusDot.heightAnchor.constraint(equalToConstant: 6)
        ])

        statusLabel.font = UIFont.systemFont(ofSize: 12, weight: .semibold)
        statusLabel.textColor = GofastrRTCPalette.emerald
        statusLabel.setContentCompressionResistancePriority(.required, for: .horizontal)
        statusLabel.accessibilityIdentifier = "gofastr.rtc.status"

        pillInner.addArrangedSubview(statusDot)
        pillInner.addArrangedSubview(statusLabel)
        NSLayoutConstraint.activate([
            pillInner.topAnchor.constraint(equalTo: statusPill.topAnchor, constant: 4),
            pillInner.bottomAnchor.constraint(equalTo: statusPill.bottomAnchor, constant: -4),
            pillInner.leadingAnchor.constraint(equalTo: statusPill.leadingAnchor, constant: 9),
            pillInner.trailingAnchor.constraint(equalTo: statusPill.trailingAnchor, constant: -9)
        ])

        timerLabel.text = "Not joined"
        timerLabel.font = UIFont.monospacedDigitSystemFont(ofSize: 12.5, weight: .semibold)
        timerLabel.textColor = GofastrRTCPalette.inkMuted
        timerLabel.setContentHuggingPriority(.required, for: .horizontal)
        timerLabel.accessibilityIdentifier = "gofastr.rtc.timer"

        subRow.addArrangedSubview(leadingIndent)
        subRow.addArrangedSubview(statusPill)
        subRow.addArrangedSubview(timerLabel)
        subRow.addArrangedSubview(UIView())

        headerStack.addArrangedSubview(headerRow)
        headerStack.addArrangedSubview(subRow)

        // Shown for as long as the others see this app.
        let sharingLabel = UILabel()
        sharingLabel.text = "You are sharing this app. Others can see it."
        sharingLabel.font = UIFontMetrics(forTextStyle: .footnote).scaledFont(for: UIFont.systemFont(ofSize: 12.5, weight: .bold))
        sharingLabel.adjustsFontForContentSizeCategory = true
        sharingLabel.textColor = GofastrRTCPalette.bg
        sharingLabel.textAlignment = .center
        sharingLabel.numberOfLines = 0
        sharingLabel.translatesAutoresizingMaskIntoConstraints = false
        sharingBanner.backgroundColor = GofastrRTCPalette.amber
        sharingBanner.layer.cornerRadius = 12
        sharingBanner.layer.cornerCurve = .continuous
        sharingBanner.isHidden = true
        sharingBanner.isAccessibilityElement = true
        sharingBanner.accessibilityLabel = sharingLabel.text
        sharingBanner.accessibilityIdentifier = "gofastr.rtc.sharing"
        sharingBanner.addSubview(sharingLabel)
        NSLayoutConstraint.activate([
            sharingLabel.topAnchor.constraint(equalTo: sharingBanner.topAnchor, constant: 7),
            sharingLabel.bottomAnchor.constraint(equalTo: sharingBanner.bottomAnchor, constant: -7),
            sharingLabel.leadingAnchor.constraint(equalTo: sharingBanner.leadingAnchor, constant: 12),
            sharingLabel.trailingAnchor.constraint(equalTo: sharingBanner.trailingAnchor, constant: -12)
        ])
        headerStack.addArrangedSubview(sharingBanner)

        noticeBanner.backgroundColor = GofastrRTCPalette.tileSoft.withAlphaComponent(0.92)
        noticeBanner.layer.cornerRadius = 12
        noticeBanner.layer.cornerCurve = .continuous
        noticeBanner.layer.borderWidth = 0.75
        noticeBanner.layer.borderColor = GofastrRTCPalette.border.cgColor
        noticeBanner.translatesAutoresizingMaskIntoConstraints = false
        noticeLabel.font = UIFont.systemFont(ofSize: 12.5, weight: .medium)
        noticeLabel.textColor = GofastrRTCPalette.inkMuted
        noticeLabel.textAlignment = .center
        noticeLabel.numberOfLines = 2
        noticeLabel.translatesAutoresizingMaskIntoConstraints = false
        noticeBanner.addSubview(noticeLabel)
        NSLayoutConstraint.activate([
            noticeLabel.topAnchor.constraint(equalTo: noticeBanner.topAnchor, constant: 7),
            noticeLabel.bottomAnchor.constraint(equalTo: noticeBanner.bottomAnchor, constant: -7),
            noticeLabel.leadingAnchor.constraint(equalTo: noticeBanner.leadingAnchor, constant: 12),
            noticeLabel.trailingAnchor.constraint(equalTo: noticeBanner.trailingAnchor, constant: -12)
        ])
        stageOverlay.addSubview(noticeBanner)

        let stageFrame = UIView()
        stageFrame.translatesAutoresizingMaskIntoConstraints = false
        stageOverlay.addSubview(stageFrame)

        gridContainer.axis = .vertical
        gridContainer.distribution = .fillEqually
        gridContainer.spacing = 12
        gridContainer.translatesAutoresizingMaskIntoConstraints = false
        stageFrame.addSubview(gridContainer)

        webVideoHost.backgroundColor = .clear
        webVideoHost.layer.cornerRadius = 20
        webVideoHost.layer.cornerCurve = .continuous
        webVideoHost.clipsToBounds = true
        webVideoHost.isUserInteractionEnabled = false
        webVideoHost.alpha = 0
        webVideoHost.translatesAutoresizingMaskIntoConstraints = false
        stageFrame.addSubview(webVideoHost)

        buildPiPCard()
        stageFrame.addSubview(pipCard)

        NSLayoutConstraint.activate([
            gridContainer.topAnchor.constraint(equalTo: stageFrame.topAnchor),
            gridContainer.bottomAnchor.constraint(equalTo: stageFrame.bottomAnchor),
            gridContainer.leadingAnchor.constraint(equalTo: stageFrame.leadingAnchor),
            gridContainer.trailingAnchor.constraint(equalTo: stageFrame.trailingAnchor),

            webVideoHost.topAnchor.constraint(equalTo: stageFrame.topAnchor),
            webVideoHost.bottomAnchor.constraint(equalTo: stageFrame.bottomAnchor),
            webVideoHost.leadingAnchor.constraint(equalTo: stageFrame.leadingAnchor),
            webVideoHost.trailingAnchor.constraint(equalTo: stageFrame.trailingAnchor),

            pipCard.widthAnchor.constraint(equalToConstant: 108),
            pipCard.heightAnchor.constraint(equalToConstant: 148),
            pipCard.trailingAnchor.constraint(equalTo: stageFrame.trailingAnchor, constant: -10),
            pipCard.bottomAnchor.constraint(equalTo: stageFrame.bottomAnchor, constant: -10)
        ])

        let dockBlur = UIVisualEffectView(effect: UIBlurEffect(style: .systemChromeMaterialDark))
        dockBlur.layer.cornerRadius = 38
        dockBlur.layer.cornerCurve = .continuous
        dockBlur.clipsToBounds = true
        dockBlur.layer.borderWidth = 0.85
        dockBlur.layer.borderColor = UIColor(white: 1.0, alpha: 0.14).cgColor
        dockBlur.translatesAutoresizingMaskIntoConstraints = false
        stageOverlay.addSubview(dockBlur)

        let dockRow = UIStackView()
        dockRow.axis = .horizontal
        dockRow.alignment = .center
        dockRow.distribution = .equalSpacing
        dockRow.spacing = 12
        dockRow.translatesAutoresizingMaskIntoConstraints = false
        dockBlur.contentView.addSubview(dockRow)

        configureDockButton(joinButton, identifier: "gofastr.rtc.join", label: "Join call") { [weak self] in
            guard let self else { return }
            let wantVideo = !self.core.session.isIncoming && self.core.session.isVideo
            self.joinCall(wantVideo: wantVideo)
        }
        joinButton.backgroundColor = GofastrRTCPalette.emerald
        joinButton.tintColor = GofastrRTCPalette.bg
        joinButton.setImage(
            UIImage(systemName: "phone.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 21, weight: .semibold)),
            for: .normal
        )

        configureDockButton(joinVideoButton, identifier: "gofastr.rtc.join_video", label: "Answer with video") { [weak self] in
            self?.joinCall(wantVideo: true)
        }
        joinVideoButton.backgroundColor = GofastrRTCPalette.emerald
        joinVideoButton.tintColor = GofastrRTCPalette.bg
        joinVideoButton.setImage(
            UIImage(systemName: "video.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 21, weight: .semibold)),
            for: .normal
        )

        configureDockButton(muteButton, identifier: "gofastr.rtc.mute", label: "Mute microphone") { [weak self] in
            self?.toggleMute()
        }
        configureDockButton(speakerButton, identifier: "gofastr.rtc.speaker", label: "Toggle speaker") { [weak self] in
            self?.toggleSpeaker()
        }
        configureDockButton(cameraButton, identifier: "gofastr.rtc.camera", label: "Toggle camera") { [weak self] in
            self?.toggleCamera()
        }
        configureDockButton(flipButton, identifier: "gofastr.rtc.flip", label: "Flip camera") { [weak self] in
            self?.flipCamera()
        }
        configureDockButton(hangupButton, identifier: "gofastr.rtc.hangup", label: core.session.isHuddle ? "Leave huddle" : "End call") { [weak self] in
            self?.handleHangup(endForAll: false)
        }
        hangupButton.backgroundColor = GofastrRTCPalette.crimson
        hangupButton.tintColor = .white
        hangupButton.setImage(
            UIImage(systemName: "phone.down.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 21, weight: .semibold)),
            for: .normal
        )

        // Share and Microphone sit in a row of their own above the dock.
        extrasRow.axis = .horizontal
        extrasRow.alignment = .center
        extrasRow.distribution = .equalSpacing
        extrasRow.spacing = 10
        extrasRow.translatesAutoresizingMaskIntoConstraints = false
        stageOverlay.addSubview(extrasRow)
        configureExtraButton(micButton, identifier: "gofastr.rtc.microphone", title: "Microphone", symbol: "mic.badge.plus")
        micButton.showsMenuAsPrimaryAction = true
        micButton.accessibilityLabel = "Microphone"
        configureExtraButton(shareButton, identifier: "gofastr.rtc.share", title: "Share this app", symbol: "rectangle.on.rectangle")
        shareButton.addAction(UIAction { [weak self] _ in self?.toggleShare() }, for: .touchUpInside)
        extrasRow.addArrangedSubview(micButton)
        extrasRow.addArrangedSubview(shareButton)
        // With both controls hidden the row takes no room.
        let emptyRow = extrasRow.heightAnchor.constraint(equalToConstant: 0)
        emptyRow.priority = .defaultLow
        emptyRow.isActive = true

        dockRow.addArrangedSubview(joinButton)
        dockRow.addArrangedSubview(joinVideoButton)
        dockRow.addArrangedSubview(muteButton)
        dockRow.addArrangedSubview(speakerButton)
        dockRow.addArrangedSubview(cameraButton)
        dockRow.addArrangedSubview(flipButton)
        dockRow.addArrangedSubview(hangupButton)

        NSLayoutConstraint.activate([
            headerStack.topAnchor.constraint(equalTo: stageOverlay.safeAreaLayoutGuide.topAnchor, constant: 10),
            headerStack.leadingAnchor.constraint(equalTo: stageOverlay.leadingAnchor, constant: 18),
            headerStack.trailingAnchor.constraint(equalTo: stageOverlay.trailingAnchor, constant: -18),

            noticeBanner.topAnchor.constraint(equalTo: headerStack.bottomAnchor, constant: 10),
            noticeBanner.leadingAnchor.constraint(greaterThanOrEqualTo: stageOverlay.leadingAnchor, constant: 24),
            noticeBanner.trailingAnchor.constraint(lessThanOrEqualTo: stageOverlay.trailingAnchor, constant: -24),
            noticeBanner.centerXAnchor.constraint(equalTo: stageOverlay.centerXAnchor),

            stageFrame.topAnchor.constraint(equalTo: noticeBanner.bottomAnchor, constant: 14),
            stageFrame.leadingAnchor.constraint(equalTo: stageOverlay.leadingAnchor, constant: 16),
            stageFrame.trailingAnchor.constraint(equalTo: stageOverlay.trailingAnchor, constant: -16),
            stageFrame.bottomAnchor.constraint(equalTo: extrasRow.topAnchor, constant: -12),

            extrasRow.centerXAnchor.constraint(equalTo: stageOverlay.centerXAnchor),
            extrasRow.leadingAnchor.constraint(greaterThanOrEqualTo: stageOverlay.leadingAnchor, constant: 16),
            extrasRow.trailingAnchor.constraint(lessThanOrEqualTo: stageOverlay.trailingAnchor, constant: -16),
            extrasRow.bottomAnchor.constraint(equalTo: dockBlur.topAnchor, constant: -10),

            dockBlur.centerXAnchor.constraint(equalTo: stageOverlay.centerXAnchor),
            dockBlur.bottomAnchor.constraint(equalTo: stageOverlay.safeAreaLayoutGuide.bottomAnchor, constant: -16),
            dockBlur.heightAnchor.constraint(equalToConstant: 76),

            dockRow.topAnchor.constraint(equalTo: dockBlur.contentView.topAnchor, constant: 10),
            dockRow.bottomAnchor.constraint(equalTo: dockBlur.contentView.bottomAnchor, constant: -10),
            dockRow.leadingAnchor.constraint(equalTo: dockBlur.contentView.leadingAnchor, constant: 14),
            dockRow.trailingAnchor.constraint(equalTo: dockBlur.contentView.trailingAnchor, constant: -14)
        ])
    }

    private func buildPiPCard() {
        pipCard.backgroundColor = UIColor(red: 0.145, green: 0.155, blue: 0.245, alpha: 0.96)
        pipCard.layer.cornerRadius = 16
        pipCard.layer.cornerCurve = .continuous
        pipCard.layer.borderWidth = 1.25
        pipCard.layer.borderColor = GofastrRTCPalette.indigo.withAlphaComponent(0.65).cgColor
        pipCard.layer.shadowColor = UIColor.black.cgColor
        pipCard.layer.shadowOpacity = 0.45
        pipCard.layer.shadowRadius = 14
        pipCard.layer.shadowOffset = CGSize(width: 0, height: 6)
        pipCard.translatesAutoresizingMaskIntoConstraints = false
        pipCard.accessibilityIdentifier = "gofastr.rtc.pip"

        pipAvatar.backgroundColor = GofastrRTCPalette.indigo.withAlphaComponent(0.28)
        pipAvatar.layer.cornerRadius = 22
        pipAvatar.translatesAutoresizingMaskIntoConstraints = false
        pipCard.addSubview(pipAvatar)

        pipInitials.text = GofastrRTCSession.initials(for: core.session.viewerName ?? "You")
        pipInitials.font = UIFont.systemFont(ofSize: 16, weight: .bold)
        pipInitials.textColor = .white
        pipInitials.translatesAutoresizingMaskIntoConstraints = false
        pipAvatar.addSubview(pipInitials)

        pipTitleLabel.text = "You"
        pipTitleLabel.font = UIFont.systemFont(ofSize: 12, weight: .bold)
        pipTitleLabel.textColor = .white
        pipTitleLabel.textAlignment = .center
        pipTitleLabel.translatesAutoresizingMaskIntoConstraints = false

        pipSubLabel.text = "Front camera"
        pipSubLabel.font = UIFont.systemFont(ofSize: 10.5, weight: .medium)
        pipSubLabel.textColor = GofastrRTCPalette.emerald
        pipSubLabel.textAlignment = .center
        pipSubLabel.translatesAutoresizingMaskIntoConstraints = false

        pipCard.addSubview(pipTitleLabel)
        pipCard.addSubview(pipSubLabel)

        NSLayoutConstraint.activate([
            pipAvatar.widthAnchor.constraint(equalToConstant: 44),
            pipAvatar.heightAnchor.constraint(equalToConstant: 44),
            pipAvatar.centerXAnchor.constraint(equalTo: pipCard.centerXAnchor),
            pipAvatar.topAnchor.constraint(equalTo: pipCard.topAnchor, constant: 26),

            pipInitials.centerXAnchor.constraint(equalTo: pipAvatar.centerXAnchor),
            pipInitials.centerYAnchor.constraint(equalTo: pipAvatar.centerYAnchor),

            pipTitleLabel.topAnchor.constraint(equalTo: pipAvatar.bottomAnchor, constant: 12),
            pipTitleLabel.leadingAnchor.constraint(equalTo: pipCard.leadingAnchor, constant: 6),
            pipTitleLabel.trailingAnchor.constraint(equalTo: pipCard.trailingAnchor, constant: -6),

            pipSubLabel.topAnchor.constraint(equalTo: pipTitleLabel.bottomAnchor, constant: 3),
            pipSubLabel.leadingAnchor.constraint(equalTo: pipCard.leadingAnchor, constant: 6),
            pipSubLabel.trailingAnchor.constraint(equalTo: pipCard.trailingAnchor, constant: -6)
        ])
    }

    private func configureDockButton(_ button: UIButton, identifier: String, label: String, action: @escaping () -> Void) {
        button.translatesAutoresizingMaskIntoConstraints = false
        button.layer.cornerRadius = 28
        button.layer.cornerCurve = .continuous
        button.accessibilityIdentifier = identifier
        button.accessibilityLabel = label
        NSLayoutConstraint.activate([
            button.widthAnchor.constraint(equalToConstant: 56),
            button.heightAnchor.constraint(equalToConstant: 56)
        ])
        button.addAction(UIAction { [weak button] _ in
            guard let button else { return }
            UIView.animate(withDuration: 0.09, delay: 0, options: [.allowUserInteraction, .beginFromCurrentState]) {
                button.transform = CGAffineTransform(scaleX: 0.90, y: 0.90)
            }
        }, for: [.touchDown, .touchDragEnter])
        button.addAction(UIAction { [weak button] _ in
            guard let button else { return }
            UIView.animate(
                withDuration: 0.16,
                delay: 0,
                usingSpringWithDamping: 0.65,
                initialSpringVelocity: 0.5,
                options: [.allowUserInteraction, .beginFromCurrentState]
            ) {
                button.transform = .identity
            }
        }, for: [.touchUpInside, .touchUpOutside, .touchCancel, .touchDragExit])
        button.addAction(UIAction { _ in
            UIImpactFeedbackGenerator(style: .medium).impactOccurred()
            action()
        }, for: .touchUpInside)
    }

    private func configureExtraButton(_ button: UIButton, identifier: String, title: String, symbol: String) {
        var cfg = UIButton.Configuration.filled()
        cfg.title = title
        cfg.image = UIImage(systemName: symbol, withConfiguration: UIImage.SymbolConfiguration(pointSize: 13, weight: .semibold))
        cfg.imagePadding = 6
        cfg.cornerStyle = .capsule
        cfg.baseBackgroundColor = GofastrRTCPalette.buttonOff
        cfg.baseForegroundColor = GofastrRTCPalette.ink
        cfg.contentInsets = NSDirectionalEdgeInsets(top: 10, leading: 14, bottom: 10, trailing: 14)
        cfg.titleLineBreakMode = .byTruncatingTail
        cfg.titleTextAttributesTransformer = UIConfigurationTextAttributesTransformer { incoming in
            var out = incoming
            out.font = UIFontMetrics(forTextStyle: .footnote).scaledFont(for: UIFont.systemFont(ofSize: 13, weight: .semibold))
            return out
        }
        button.configuration = cfg
        button.translatesAutoresizingMaskIntoConstraints = false
        button.isHidden = true
        button.accessibilityIdentifier = identifier
        button.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
    }

    // MARK: - Controls & UI State Updates

    private func sendEngineControl(seq: Int, call: String) {
        guard let wv = webView else {
            if flipControlSeq == seq { isFlippingCamera = false }
            if cameraControlSeq == seq { isTogglingCamera = false }
            if pendingControlSeq == seq { pendingControlSeq = 0 }
            return
        }
        let js = "(function(){ if (!window.__gofastrRTC) return false; window.__gofastrRTC.\(call); return true; })()"
        wv.evaluateJavaScript(js) { [weak self] result, error in
            guard let self, !self.core.disposed else { return }
            let invoked = (error == nil) && ((result as? Bool) == true)
            if !invoked {
                if self.flipControlSeq == seq { self.isFlippingCamera = false }
                if self.cameraControlSeq == seq { self.isTogglingCamera = false }
                if self.pendingControlSeq == seq { self.pendingControlSeq = 0 }
                self.updateChrome()
            }
        }
    }

    private func toggleMute() {
        core.clearStageNotice()
        let nextMuted = !core.isMuted
        core.setMuted(nextMuted)
        for i in peers.indices where peers[i].isSelf {
            peers[i].muted = nextMuted
            if nextMuted { peers[i].speaking = false }
        }
        if !core.session.isOffline && webView != nil && core.userJoined {
            controlSeq += 1
            let seq = controlSeq
            pendingControlSeq = seq
            sendEngineControl(seq: seq, call: "setMuted(\(nextMuted ? "true" : "false"), \(seq))")
        }
        UIAccessibility.post(notification: .announcement, argument: nextMuted ? "Microphone muted" : "Microphone unmuted")
        updateChrome()
        syncGrid()
    }

    private func toggleSpeaker() {
        core.clearStageNotice()
        let nextSpeaker = !core.isSpeakerOn
        core.setSpeakerOn(nextSpeaker)
        if core.userJoined {
            try? AVAudioSession.sharedInstance().overrideOutputAudioPort(nextSpeaker ? .speaker : .none)
        }
        UIAccessibility.post(notification: .announcement, argument: nextSpeaker ? "Speaker on" : "Earpiece on")
        updateChrome()
    }

    private func toggleCamera() {
        guard !isFlippingCamera, !core.isSharing, !core.sharePending, (core.userJoined || core.session.isOffline) else { return }
        core.clearStageNotice()
        let nextCam = !core.isCameraOn
        if nextCam && !core.session.isOffline && !GofastrRTCSession.hasPurpose("NSCameraUsageDescription") {
            core.setNoticeText("Camera permission requires NSCameraUsageDescription in Info.plist")
            updateChrome()
            return
        }
        core.setCameraOn(nextCam)
        for i in peers.indices where peers[i].isSelf {
            peers[i].video = nextCam
        }
        if !core.session.isOffline && webView != nil {
            controlSeq += 1
            let seq = controlSeq
            pendingControlSeq = seq
            cameraControlSeq = seq
            isTogglingCamera = nextCam
            if nextCam {
                core.setAwaitingSystemPermission(true)
            }
            configureAudioSession()
            sendEngineControl(seq: seq, call: "setCamera(\(nextCam ? "true" : "false"), \(seq))")
        }
        updateChrome()
        syncGrid()
    }

    private func flipCamera() {
        guard core.userJoined, core.isCameraOn, !isFlippingCamera, !isTogglingCamera else { return }
        isFrontCamera.toggle()
        pipSubLabel.text = isFrontCamera ? "Front camera" : "Back camera"
        if !core.session.isOffline && webView != nil {
            controlSeq += 1
            let seq = controlSeq
            pendingControlSeq = seq
            flipControlSeq = seq
            isFlippingCamera = true
            sendEngineControl(seq: seq, call: "flipCamera(\(seq))")
            updateChrome()
        } else {
            updateChrome()
            UIView.transition(with: pipCard, duration: 0.25, options: [.transitionFlipFromLeft, .allowUserInteraction], animations: nil)
        }
    }

    private func handleHangup(endForAll: Bool) {
        guard !core.disposed else { return }
        UINotificationFeedbackGenerator().notificationOccurred(.warning)
        let session = core.session
        let eventKey = endForAll ? (session.endAllEvent ?? "") : (session.leaveEvent ?? "")
        let emitter = emit

        core.markEnded(bridge: bridge)
        resetWebViewOnly()
        updateChrome()
        updateTimerLabel()
        syncGrid()

        if !eventKey.isEmpty {
            emitter(eventKey)
        }
    }

    private func updateTimerLabel() {
        let session = core.session
        let phase = core.phase
        if phase == "ended" {
            timerLabel.text = "Ended"
            return
        }
        if !core.userJoined {
            if session.isOffline {
                timerLabel.text = "Offline"
            } else if session.isIncoming {
                timerLabel.text = "Incoming"
            } else {
                timerLabel.text = "Not joined"
            }
            return
        }
        if !session.isOffline && session.state == "ringing" && phase != "connected" && phase != "disconnected" {
            timerLabel.text = "Ringing…"
            return
        }
        let elapsed = max(0, Int(Date().timeIntervalSince1970 - startedTimestamp))
        timerLabel.text = GofastrRTCSession.formatDuration(elapsed)
    }

    private func updateChrome() {
        let session = core.session
        let phase = core.phase
        let joined = core.userJoined
        let isRinging = session.isIncoming
        let canJoin = !joined && phase != "ended" && !session.isOffline && session.hasSignalingTarget

        let fallbackTitle = session.isHuddle ? "Huddle" : "Voice Call"
        titleLabel.text = (session.title?.isEmpty == false) ? session.title! : fallbackTitle
        endAllButton.isHidden = session.canEndAll != true
        hangupButton.accessibilityLabel = (!joined && isRinging) ? "Decline incoming call" : (session.isHuddle ? "Leave huddle" : "End call")
        pipInitials.text = GofastrRTCSession.initials(for: session.viewerName ?? "You")

        joinButton.isHidden = !canJoin
        joinButton.accessibilityLabel = isRinging ? "Answer call" : (session.isHuddle ? "Join huddle" : "Join call")
        joinVideoButton.isHidden = !(canJoin && isRinging && session.isVideo)

        let conn = (session.connectionLabel?.isEmpty == false) ? session.connectionLabel! : (session.isOffline ? "Offline" : "Live")
        let peopleCount = max(peers.count, session.participants?.count ?? 1)

        let statusText: String
        let statusColor: UIColor
        let statusBg: UIColor
        switch phase {
        case "connected":
            statusText = session.isHuddle
                ? "Huddle · \(peopleCount) \(peopleCount == 1 ? "person" : "people")"
                : "Connected · \(conn)"
            statusColor = GofastrRTCPalette.emerald
            statusBg = GofastrRTCPalette.emeraldSoft
        case "ready":
            statusText = session.isHuddle ? "Ready to Join Huddle" : "Ready to Join"
            statusColor = GofastrRTCPalette.indigo
            statusBg = GofastrRTCPalette.indigoSoft
        case "offline":
            statusText = "Offline Mode · Not Connected"
            statusColor = GofastrRTCPalette.amber
            statusBg = GofastrRTCPalette.amberSoft
        case "ended":
            statusText = "Ended"
            statusColor = GofastrRTCPalette.inkMuted
            statusBg = GofastrRTCPalette.tileSoft
        case "disconnected":
            statusText = "Disconnected"
            statusColor = GofastrRTCPalette.crimson
            statusBg = GofastrRTCPalette.crimson.withAlphaComponent(0.18)
        case "ringing":
            statusText = joined ? "Ringing…" : "Incoming Call"
            statusColor = GofastrRTCPalette.amber
            statusBg = GofastrRTCPalette.amberSoft
        case "reconnecting":
            statusText = "Reconnecting…"
            statusColor = GofastrRTCPalette.amber
            statusBg = GofastrRTCPalette.amberSoft
        default:
            statusText = session.isHuddle ? "Joining Huddle…" : (session.state == "ringing" ? "Ringing…" : "Connecting…")
            statusColor = GofastrRTCPalette.indigo
            statusBg = GofastrRTCPalette.indigoSoft
        }
        statusLabel.text = statusText
        statusLabel.textColor = statusColor
        statusDot.backgroundColor = statusColor
        statusPill.backgroundColor = statusBg

        if phase != lastAnnouncedPhase {
            lastAnnouncedPhase = phase
            UIAccessibility.post(notification: .announcement, argument: statusText)
        }

        if core.isCameraOn || hasAnyLiveWebVideo {
            modeBadge.text = session.isHuddle ? "Huddle · Video" : "Video"
        } else {
            modeBadge.text = session.isHuddle ? "Huddle" : "Voice"
        }

        let notice = core.noticeText
        noticeBanner.isHidden = notice.isEmpty
        noticeLabel.text = notice
        if !notice.isEmpty && notice != lastAnnouncedNotice {
            lastAnnouncedNotice = notice
            UIAccessibility.post(notification: .announcement, argument: notice)
        } else if notice.isEmpty {
            lastAnnouncedNotice = ""
        }

        let muted = core.isMuted
        let speaker = core.isSpeakerOn
        let cam = core.isCameraOn

        let symCfg = UIImage.SymbolConfiguration(pointSize: 20, weight: .semibold)
        muteButton.isHidden = (phase == "ended")
        muteButton.setImage(UIImage(systemName: muted ? "mic.slash.fill" : "mic.fill", withConfiguration: symCfg), for: .normal)
        muteButton.backgroundColor = muted ? GofastrRTCPalette.buttonOn : GofastrRTCPalette.buttonOff
        muteButton.tintColor = muted ? GofastrRTCPalette.bg : GofastrRTCPalette.ink
        muteButton.accessibilityValue = muted ? "Muted" : "Unmuted"

        speakerButton.isHidden = !(joined || session.isOffline)
        speakerButton.setImage(UIImage(systemName: speaker ? "speaker.wave.2.fill" : "speaker.fill", withConfiguration: symCfg), for: .normal)
        speakerButton.backgroundColor = speaker ? GofastrRTCPalette.buttonOn : GofastrRTCPalette.buttonOff
        speakerButton.tintColor = speaker ? GofastrRTCPalette.bg : GofastrRTCPalette.ink
        speakerButton.accessibilityValue = speaker ? "Speaker" : "Earpiece"

        cameraButton.isHidden = !(joined || session.isOffline)
        cameraButton.setImage(UIImage(systemName: cam ? "video.fill" : "video.slash.fill", withConfiguration: symCfg), for: .normal)
        cameraButton.backgroundColor = cam ? GofastrRTCPalette.buttonOn : GofastrRTCPalette.buttonOff
        cameraButton.tintColor = cam ? GofastrRTCPalette.bg : GofastrRTCPalette.ink
        cameraButton.accessibilityValue = cam ? "On" : "Off"
        let sharing = core.isSharing
        let sharePending = core.sharePending
        cameraButton.isEnabled = !isFlippingCamera && !sharing && !sharePending
        cameraButton.alpha = cameraButton.isEnabled ? 1.0 : 0.65
        if sharing {
            cameraButton.accessibilityValue = "Off while you share this app"
        }

        // ReplayKit shares this app and nothing else, and the control says so.
        let showShare = sharing || sharePending || core.canShare(deviceCanShare: GofastrRTCScreenCapture.isAvailable)
        shareButton.isHidden = !showShare
        shareButton.configuration?.title = sharing ? "Stop sharing" : "Share this app"
        shareButton.configuration?.baseBackgroundColor = sharing ? GofastrRTCPalette.buttonOn : GofastrRTCPalette.buttonOff
        shareButton.configuration?.baseForegroundColor = sharing ? GofastrRTCPalette.bg : GofastrRTCPalette.ink
        shareButton.accessibilityLabel = sharing ? "Stop sharing this app" : "Share this app with the call"
        shareButton.isEnabled = !sharePending
        sharingBanner.isHidden = !sharing

        let showMic = microphoneChoiceOn && micChoice.isVisible && phase != "ended" && !session.isOffline
        micButton.isHidden = !showMic
        let route = AVAudioSession.sharedInstance()
        let currentMic = route.currentRoute.inputs.first?.uid ?? route.preferredInput?.uid ?? ""
        let key = currentMic + "\n" + micChoice.microphones.map { $0.id + "\n" + $0.name }.joined(separator: "\n")
        if key != micMenuKey {
            micMenuKey = key
            micButton.menu = UIMenu(title: "Microphone", children: micChoice.microphones.map { microphone in
                UIAction(title: microphone.name, state: microphone.id == currentMic ? .on : .off) { [weak self] _ in
                    self?.chooseMicrophone(microphone)
                }
            })
            micButton.accessibilityValue = micChoice.microphones.first { $0.id == currentMic }?.name
        }
        extrasRow.isHidden = !(showShare || showMic)

        flipButton.setImage(UIImage(systemName: "camera.rotate.fill", withConfiguration: symCfg), for: .normal)
        flipButton.backgroundColor = GofastrRTCPalette.buttonOff
        flipButton.tintColor = GofastrRTCPalette.ink
        flipButton.isHidden = !(cam && joined)
        flipButton.isEnabled = cam && joined && !isFlippingCamera && !isTogglingCamera
        flipButton.alpha = flipButton.isEnabled ? 1.0 : 0.45

        webVideoHost.alpha = hasAnyLiveWebVideo ? 1.0 : 0.0
        pipCard.isHidden = !cam || !joined || hasAnyLiveWebVideo || isFlippingCamera
        pipSubLabel.text = isFrontCamera ? "Front camera" : "Back camera"
        if phase == "ended" {
            timerLabel.text = "Ended"
        }
    }

    private func syncGrid() {
        let session = core.session
        let displayPeers: [GofastrRTCPeerVisual]
        if peers.isEmpty {
            displayPeers = [
                GofastrRTCPeerVisual(
                    id: "self",
                    name: session.viewerName ?? "You",
                    isSelf: true,
                    muted: core.isMuted,
                    video: core.isCameraOn,
                    speaking: false,
                    state: session.isOffline ? "offline" : core.phase
                )
            ]
        } else {
            displayPeers = peers
        }

        let compact = displayPeers.count > 2
        let nextIDs = displayPeers.map(\.id)

        for peer in displayPeers {
            if let existing = tileViewsByID[peer.id] {
                existing.apply(peer, compact: compact)
            } else {
                tileViewsByID[peer.id] = GofastrRTCParticipantTileView(peer: peer, compact: compact)
            }
        }

        guard nextIDs != renderedPeerIDs else {
            return
        }

        let keep = Set(nextIDs)
        tileViewsByID = tileViewsByID.filter { keep.contains($0.key) }

        for rowView in gridContainer.arrangedSubviews {
            if let rowStack = rowView as? UIStackView {
                for tile in rowStack.arrangedSubviews {
                    rowStack.removeArrangedSubview(tile)
                    tile.removeFromSuperview()
                }
            }
            gridContainer.removeArrangedSubview(rowView)
            rowView.removeFromSuperview()
        }

        let cols = displayPeers.count <= 2 ? 1 : 2
        var idx = 0
        while idx < displayPeers.count {
            let row = UIStackView()
            row.axis = .horizontal
            row.distribution = .fillEqually
            row.spacing = 12
            for _ in 0..<cols where idx < displayPeers.count {
                if let tile = tileViewsByID[displayPeers[idx].id] {
                    row.addArrangedSubview(tile)
                }
                idx += 1
            }
            gridContainer.addArrangedSubview(row)
        }
        renderedPeerIDs = nextIDs
    }

    // MARK: - Self-Contained Opaque-Origin WebKit WebRTC Engine

    private func startWebRTCEngine() {
        guard !core.disposed, !core.isSuspended, core.userJoined else { return }

        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.allowsInlineMediaPlayback = true
        config.mediaTypesRequiringUserActionForPlayback = []
        config.allowsAirPlayForMediaPlayback = true

        let controller = WKUserContentController()
        let proxy = GofastrRTCScriptProxy(self)
        controller.add(proxy, name: Self.scriptHandlerName)
        controller.add(proxy, name: Self.signalHandlerName)
        config.userContentController = controller

        let wv = WKWebView(frame: .zero, configuration: config)
        wv.uiDelegate = self
        wv.navigationDelegate = self
        wv.isOpaque = false
        wv.backgroundColor = .clear
        wv.scrollView.isScrollEnabled = false
        wv.scrollView.backgroundColor = .clear
        wv.translatesAutoresizingMaskIntoConstraints = false
        webVideoHost.addSubview(wv)
        NSLayoutConstraint.activate([
            wv.topAnchor.constraint(equalTo: webVideoHost.topAnchor),
            wv.bottomAnchor.constraint(equalTo: webVideoHost.bottomAnchor),
            wv.leadingAnchor.constraint(equalTo: webVideoHost.leadingAnchor),
            wv.trailingAnchor.constraint(equalTo: webVideoHost.trailingAnchor)
        ])
        webView = wv

        // Always load under the opaque local engine origin (never session.serverUrl).
        wv.loadHTMLString(buildWebRTCEngineHTML(), baseURL: GofastrRTCOrigin.opaqueEngineURL)
    }

    @available(iOS 15.0, *)
    func webView(
        _ webView: WKWebView,
        requestMediaCapturePermissionFor origin: WKSecurityOrigin,
        initiatedByFrame frame: WKFrameInfo,
        type: WKMediaCaptureType,
        decisionHandler: @escaping (WKPermissionDecision) -> Void
    ) {
        let wantAudio = (type == .microphone || type == .cameraAndMicrophone)
        let wantVideo = (type == .camera || type == .cameraAndMicrophone)
        let allowed = !core.disposed
            && !core.isSuspended
            && webView === self.webView
            && GofastrRTCSession.canGrantMediaCapture(
                originProtocol: origin.protocol,
                originHost: origin.host,
                originPort: origin.port,
                frameProtocol: frame.securityOrigin.protocol,
                frameHost: frame.securityOrigin.host,
                framePort: frame.securityOrigin.port,
                isMainFrame: frame.isMainFrame,
                userJoined: core.userJoined,
                wantAudio: wantAudio,
                wantVideo: wantVideo,
                hasMicPurpose: GofastrRTCSession.hasPurpose("NSMicrophoneUsageDescription"),
                hasCameraPurpose: GofastrRTCSession.hasPurpose("NSCameraUsageDescription")
            )
        guard allowed else {
            decisionHandler(.deny)
            return
        }
        core.setAwaitingSystemPermission(true)
        decisionHandler(.grant)
    }

    func webView(
        _ webView: WKWebView,
        decidePolicyFor navigationAction: WKNavigationAction,
        decisionHandler: @escaping (WKNavigationActionPolicy) -> Void
    ) {
        guard !core.disposed,
              webView === self.webView,
              navigationAction.navigationType == .other,
              navigationAction.targetFrame?.isMainFrame == true,
              let url = navigationAction.request.url else {
            decisionHandler(.cancel)
            return
        }
        if url.absoluteString == "about:blank" {
            decisionHandler(.allow)
            return
        }
        if let navOrigin = GofastrRTCOrigin(url: url), navOrigin == GofastrRTCOrigin.opaqueEngine {
            decisionHandler(.allow)
            return
        }
        decisionHandler(.cancel)
    }

    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
        if webView === self.webView {
            core.setAwaitingSystemPermission(false)
        }
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        if webView === self.webView {
            core.setAwaitingSystemPermission(false)
        }
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        if webView === self.webView {
            core.setAwaitingSystemPermission(false)
        }
    }

    func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
        guard !core.disposed,
              message.webView === self.webView,
              message.frameInfo.isMainFrame,
              GofastrRTCOrigin.opaqueEngine.matches(
                protocol: message.frameInfo.securityOrigin.protocol,
                host: message.frameInfo.securityOrigin.host,
                port: message.frameInfo.securityOrigin.port
              ) else {
            return
        }

        if message.name == Self.signalHandlerName {
            if let rawMsg = message.body as? String {
                _ = core.sendSignaling(rawMsg, bridge: bridge)
            }
            return
        }

        guard message.name == Self.scriptHandlerName,
              let body = message.body as? [String: Any] else {
            return
        }

        if (body["engineReady"] as? Bool) == true {
            if core.engineReady(bridge: bridge) {
                startSignalingPollTimer()
            }
            return
        }

        if (body["screenFrameDone"] as? Bool) == true {
            screenCapture.frameDone()
            return
        }
        if (body["screenFailed"] as? Bool) == true {
            stopShare(notice: "Screen sharing is not available")
            return
        }
        if let nowSharing = body["sharing"] as? Bool {
            if nowSharing {
                engineSharing = true
            } else if engineSharing && core.isSharing {
                // The engine let go of the screen, as when the room closed the call.
                stopShare(notice: "")
            }
        }
        if let peer = body["sharingPeer"] as? String {
            sharingPeerName = peer
            // A shared screen can be zoomed and moved with the fingers.
            webVideoHost.isUserInteractionEnabled = !peer.isEmpty
        }
        if let pending = body["permissionPending"] as? Bool {
            core.setAwaitingSystemPermission(pending)
        }
        let ackedSeq = (body["ackedControlSeq"] as? NSNumber)?.intValue ?? 0
        let camBusy = (body["camBusy"] as? Bool) ?? false
        if !camBusy && ackedSeq >= flipControlSeq {
            isFlippingCamera = false
        }
        if !camBusy && ackedSeq >= cameraControlSeq {
            isTogglingCamera = false
        }
        let controlsSettled = ackedSeq >= pendingControlSeq
        let cameraSettled = !camBusy && ackedSeq >= cameraControlSeq && ackedSeq >= flipControlSeq
        if controlsSettled {
            if let localMuted = body["localMuted"] as? Bool {
                core.setMuted(localMuted)
            }
        }
        if controlsSettled && cameraSettled {
            if let localCamera = body["localCamera"] as? Bool {
                core.setCameraOn(localCamera)
            }
            if let facing = body["facingMode"] as? String, !facing.isEmpty {
                isFrontCamera = (facing != "environment")
            }
        }
        if let nextPhase = body["phase"] as? String, !nextPhase.isEmpty {
            core.setPhase(nextPhase)
        }
        if let notice = body["notice"] as? String {
            core.setEngineNotice(notice)
        }
        // The room closed the call while the system was still asking.
        if (core.phase == "disconnected" || core.phase == "ended") && (core.isSharing || core.sharePending) {
            stopShare(notice: "")
        }
        if let liveVideo = body["hasVideo"] as? Bool {
            hasAnyLiveWebVideo = liveVideo
        }
        if let rawPeers = body["peers"] as? [[String: Any]] {
            var updated: [GofastrRTCPeerVisual] = []
            for p in rawPeers.prefix(GofastrRTCSession.maximumParticipants) {
                let id = (p["id"] as? String) ?? UUID().uuidString
                let name = (p["name"] as? String) ?? "Participant"
                let isSelf = (p["isSelf"] as? Bool) ?? false
                let rawMuted = (p["muted"] as? Bool) ?? false
                let rawVideo = (p["video"] as? Bool) ?? false
                let rawSpeaking = (p["speaking"] as? Bool) ?? false
                let state = (p["state"] as? String) ?? "connecting"
                let effectiveMuted = (!controlsSettled && isSelf) ? core.isMuted : rawMuted
                let effectiveVideo = (!(controlsSettled && cameraSettled) && isSelf) ? core.isCameraOn : rawVideo
                let effectiveSpeaking = (isSelf && effectiveMuted) ? false : rawSpeaking
                updated.append(GofastrRTCPeerVisual(
                    id: id,
                    name: name,
                    isSelf: isSelf,
                    muted: effectiveMuted,
                    video: effectiveVideo,
                    speaking: effectiveSpeaking,
                    state: state
                ))
            }
            if !updated.isEmpty {
                hasReceivedLiveRoster = true
                peers = updated
            }
        }
        updateChrome()
        syncGrid()
    }

    private func buildWebRTCEngineHTML() -> String {
        let cfgDict = core.buildEngineConfig()
        let cfgJSON: String
        if let data = try? JSONSerialization.data(withJSONObject: cfgDict),
           let str = String(data: data, encoding: .utf8) {
            cfgJSON = GofastrRTCSession.escapeJSONForScript(str)
        } else {
            cfgJSON = "{}"
        }

        return """
        <!doctype html>
        <html>
        <head>
        <meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,user-scalable=no">
        <style>
          * { box-sizing: border-box; margin: 0; padding: 0; }
          html, body { width: 100%; height: 100%; background: transparent; overflow: hidden; font-family: -apple-system, sans-serif; }
          #grid { width: 100%; height: 100%; display: grid; gap: 10px; grid-template-columns: 1fr; background: transparent; }
          #grid.multi { grid-template-columns: 1fr 1fr; }
          .tile { position: relative; background: #181924; border-radius: 20px; overflow: hidden; display: flex; align-items: center; justify-content: center; }
          .tile video { width: 100%; height: 100%; object-fit: cover; display: block; }
          .tile .cap { position: absolute; left: 10px; bottom: 10px; padding: 4px 9px; border-radius: 10px; background: rgba(0,0,0,0.52); color: #F5F5FA; font-size: 12px; font-weight: 600; }
          #pip { position: fixed; right: 10px; bottom: 10px; width: 108px; height: 148px; border-radius: 16px; overflow: hidden; border: 1.5px solid rgba(127,136,248,0.65); background: #1E2030; display: none; box-shadow: 0 8px 20px rgba(0,0,0,0.45); z-index: 20; }
          #pip video { width: 100%; height: 100%; object-fit: cover; transform: scaleX(-1); }
          #pip.rear video { transform: none; }
          .tile.share { background: #000; touch-action: none; }
          .tile.share video { object-fit: contain; transform-origin: center; }
        </style>
        </head>
        <body>
        <div id="grid"></div>
        <div id="pip"><video id="selfVideo" autoplay playsinline muted></video></div>
        <div id="audioSink" style="position:fixed;width:1px;height:1px;opacity:0;pointer-events:none;overflow:hidden;"></div>
        <script>
        (() => {
          'use strict';
          const CFG = \(cfgJSON);
          const MAX_PEERS = 16;
          const MAX_MSG = 65536;
          const MAX_SDP = 65536;
          const MAX_ICE = 4096;
          const MAX_PENDING_ICE = 64;
          const MAX_SIG_Q = 64;
          const MAX_RETRIES = 5;
          const MAX_EDGE = 1280;
          const MAX_FRAME_CHARS = 699060;
          const MAX_ZOOM = 4;
          const TERMINAL = new Set([1000, 4003, 4401, 4403, 4404, 4409, 4410]);
          const closedNotice = (code) => ({
            1000: 'You are no longer in this call', 4404: 'This call has ended',
            4409: 'This call is full', 4410: 'This call has ended',
            4401: 'Sign in again to join this call',
            4003: "You cannot join this call", 4403: "You cannot join this call",
          })[code] || 'Signaling refused (code ' + code + ')';
          const postNative = (msg) => {
            try { window.webkit?.messageHandlers?.gofastrRTC?.postMessage(msg); } catch (_) {}
          };

          const S = {
            ws: null,
            goOpen: false,
            dead: false,
            suspended: !!CFG.suspended,
            camOpSeq: 0,
            ackedControlSeq: 0,
            camBusy: 0,
            mediaPromptCount: 0,
            mediaInitialized: false,
            hasLiveRoster: false,
            reconnectAttempt: 0,
            reconnectTimer: 0,
            self: null,
            iceServers: [],
            peers: new Map(),
            localStream: new MediaStream(),
            micTrack: null,
            camTrack: null,
            muted: !!CFG.muted,
            video: !!CFG.startVideo,
            speaking: false,
            facingMode: 'user',
            notice: '',
            audioCtx: null,
            localLevel: null,
            levelTimer: 0,
            phase: 'connecting',
            screen: null,
            camBeforeShare: false,
            sharingPeer: '',
            shareNotice: ''
          };

          const gridEl = document.getElementById('grid');
          const pipEl = document.getElementById('pip');
          const selfVideoEl = document.getElementById('selfVideo');
          const audioSinkEl = document.getElementById('audioSink');

          function ackControl(seq) {
            if (typeof seq === 'number' && seq > S.ackedControlSeq) {
              S.ackedControlSeq = seq;
            }
          }

          function waitMs(ms) {
            return new Promise((resolve) => setTimeout(resolve, ms));
          }

          async function openCameraStream(facing, preferExact) {
            if (preferExact) {
              try {
                return await navigator.mediaDevices.getUserMedia({
                  video: { facingMode: { exact: facing } },
                  audio: false
                });
              } catch (_) {}
            }
            return await navigator.mediaDevices.getUserMedia({
              video: { facingMode: facing },
              audio: false
            });
          }

          function stopStream(stream) {
            if (!stream || typeof stream.getTracks !== 'function') return;
            for (const t of stream.getTracks()) {
              try { t.stop(); } catch (_) {}
            }
          }

          function ensureAudioContext() {
            try {
              const AC = window.AudioContext || window.webkitAudioContext;
              if (!AC) return;
              if (!S.audioCtx) S.audioCtx = new AC();
              if (S.audioCtx.state === 'suspended') S.audioCtx.resume().catch(() => {});
            } catch (_) {}
          }

          function attachAnalyser(track) {
            if (!S.audioCtx || !track) return null;
            try {
              const src = S.audioCtx.createMediaStreamSource(new MediaStream([track]));
              const analyser = S.audioCtx.createAnalyser();
              analyser.fftSize = 256;
              src.connect(analyser);
              return { src, analyser, data: new Uint8Array(analyser.fftSize) };
            } catch (_) { return null; }
          }

          function isLoud(level) {
            if (!level) return false;
            level.analyser.getByteTimeDomainData(level.data);
            let sum = 0;
            for (let i = 0; i < level.data.length; i++) {
              const v = (level.data[i] - 128) / 128;
              sum += v * v;
            }
            return Math.sqrt(sum / level.data.length) > 0.04;
          }

          function sendWS(obj) {
            let raw;
            try { raw = JSON.stringify(obj); } catch (_) { return; }
            if (!raw || raw.length > MAX_MSG) return;
            if (CFG.useGoSignaling) {
              try { window.webkit?.messageHandlers?.gofastrRTCSignal?.postMessage(raw); } catch (_) {}
              return;
            }
            if (S.ws && S.ws.readyState === WebSocket.OPEN) {
              try { S.ws.send(raw); } catch (_) {}
            }
          }

          function broadcastStatus() {
            sendWS({
              kind: 'status',
              data: {
                muted: S.suspended || S.muted || !S.micTrack,
                video: !S.suspended && !!S.camTrack,
                sharing: !S.suspended && !!S.screen
              }
            });
          }

          // Pinch, drag and double tap on a screen someone else shares.
          function attachZoom(tile, target) {
            const z = { s: 1, x: 0, y: 0, on: false }, pts = new Map();
            let pinch = null, lastTap = 0;
            const apply = () => {
              const mx = (tile.clientWidth || 0) * (z.s - 1) / 2, my = (tile.clientHeight || 0) * (z.s - 1) / 2;
              z.x = Math.max(-mx, Math.min(mx, z.x));
              z.y = Math.max(-my, Math.min(my, z.y));
              target.style.transform = z.s === 1 ? '' : 'translate(' + z.x + 'px,' + z.y + 'px) scale(' + z.s + ')';
            };
            const set = (v) => { z.s = Math.max(1, Math.min(MAX_ZOOM, v)); if (z.s === 1) z.x = z.y = 0; apply(); };
            const spread = () => { const v = [...pts.values()]; return Math.hypot(v[0].x - v[1].x, v[0].y - v[1].y) || 1; };
            tile.addEventListener('pointerdown', (e) => {
              if (!z.on || pts.size >= 2) return;
              pts.set(e.pointerId, { x: e.clientX, y: e.clientY });
              if (pts.size === 2) {
                pinch = { d: spread(), s: z.s };
              } else {
                const now = Date.now();
                if (now - lastTap < 300) set(z.s > 1 ? 1 : 2);
                lastTap = now;
              }
            });
            tile.addEventListener('pointermove', (e) => {
              const p = pts.get(e.pointerId);
              if (!z.on || !p) return;
              const dx = e.clientX - p.x, dy = e.clientY - p.y;
              p.x = e.clientX;
              p.y = e.clientY;
              if (pts.size === 2 && pinch) set(pinch.s * spread() / pinch.d);
              else if (pts.size === 1 && z.s > 1) { z.x += dx; z.y += dy; apply(); }
            });
            for (const t of ['pointerup', 'pointercancel', 'pointerleave']) {
              tile.addEventListener(t, (e) => { pts.delete(e.pointerId); if (pts.size < 2) pinch = null; });
            }
            return { enable(on) { if (z.on === on) return; z.on = on; pts.clear(); pinch = null; if (!on) set(1); } };
          }

          // Puts one video track on the wire in place of another. A browser
          // peer sends the screen while sharing, else the camera, else nothing.
          function swapVideo(from, to) {
            if (from) { try { S.localStream.removeTrack(from); } catch (_) {} }
            if (to) S.localStream.addTrack(to);
            S.peers.forEach((p) => {
              const pc = p.pc;
              if (!pc) return;
              const add = () => { if (to) { try { pc.addTrack(to, S.localStream); } catch (_) {} } };
              const sd = from ? pc.getSenders().find((x) => x.track === from) : null;
              if (sd && to) {
                Promise.resolve(sd.replaceTrack(to)).catch(() => {
                  if (S.dead || p.pc !== pc) return;
                  try { pc.removeTrack(sd); } catch (_) {}
                  add();
                });
              } else {
                if (sd) { try { pc.removeTrack(sd); } catch (_) {} }
                add();
              }
            });
          }

          // Turns the frames the app captures into a video track.
          function makeSink() {
            const c = document.createElement('canvas');
            c.width = c.height = 2;
            const g = c.getContext('2d');
            let w = null, track = null, req = null;
            if (typeof MediaStreamTrackGenerator === 'function' && typeof VideoFrame === 'function') {
              try {
                const gen = new MediaStreamTrackGenerator({ kind: 'video' });
                w = gen.writable.getWriter();
                track = gen;
              } catch (_) { w = null; track = null; }
            }
            if (!track) {
              const st = c.captureStream(0);
              track = st.getVideoTracks()[0];
              req = () => {
                if (typeof track.requestFrame === 'function') track.requestFrame();
                else if (typeof st.requestFrame === 'function') st.requestFrame();
              };
            }
            if (!track) throw new Error('no sink');
            return {
              c, g, track, busy: false, drawn: false, last: 0,
              emit() {
                this.last = Date.now();
                try {
                  if (w) {
                    const f = new VideoFrame(c, { timestamp: Math.round(performance.now() * 1000) });
                    const done = () => { try { f.close(); } catch (_) {} };
                    w.write(f).then(done, done);
                  } else req();
                } catch (_) {}
              },
              close() {
                try { track.stop(); } catch (_) {}
                try { if (w) w.close().catch(() => {}); } catch (_) {}
              }
            };
          }

          function frameDone() { postNative({ screenFrameDone: true }); }

          // One frame at a time. A frame outside the limits is dropped.
          async function drawFrame(b64) {
            const k = S.screen;
            if (!k || S.dead || k.busy) return;
            if (typeof b64 !== 'string' || !b64 || b64.length > MAX_FRAME_CHARS) { frameDone(); return; }
            k.busy = true;
            try {
              if (typeof Image === 'function') {
                const img = new Image();
                img.src = 'data:image/jpeg;base64,' + b64;
                if (typeof img.decode === 'function') {
                  await img.decode();
                } else {
                  await new Promise((res, rej) => { img.onload = res; img.onerror = rej; });
                }
                if (S.screen === k && img.naturalWidth > 0 && img.naturalHeight > 0 && img.naturalWidth <= MAX_EDGE && img.naturalHeight <= MAX_EDGE) {
                  if (k.c.width !== img.naturalWidth || k.c.height !== img.naturalHeight) { k.c.width = img.naturalWidth; k.c.height = img.naturalHeight; }
                  k.g.drawImage(img, 0, 0);
                  k.drawn = true;
                  k.emit();
                }
              } else {
                const u = typeof Uint8Array.fromBase64 === 'function' ? Uint8Array.fromBase64(b64) : Uint8Array.from(atob(b64), c => c.charCodeAt(0));
                const bmp = await createImageBitmap(new Blob([u], { type: 'image/jpeg' }));
                try {
                  if (S.screen === k && bmp.width > 0 && bmp.height > 0 && bmp.width <= MAX_EDGE && bmp.height <= MAX_EDGE) {
                    if (k.c.width !== bmp.width || k.c.height !== bmp.height) { k.c.width = bmp.width; k.c.height = bmp.height; }
                    k.g.drawImage(bmp, 0, 0);
                    k.drawn = true;
                    k.emit();
                  }
                } finally { bmp.close(); }
              }
            } catch (_) {} finally {
              k.busy = false;
              frameDone();
            }
          }

          function syncLayoutAndNotify() {
            if (S.dead) return;
            const videoPeers = [];
            const summary = [];
            let anyConnected = false;

            S.peers.forEach((peer) => {
              // A stopped picture leaves its last frame behind, so the frame counts
              // only while the other side has not said whether it sends one.
              const hasRemoteVideo = peer.stream.getVideoTracks().some(t => t.readyState === 'live')
                && (peer.status?.video || peer.status?.sharing || peer.status?.screen || (typeof peer.status?.video !== 'boolean' && peer.videoEl.readyState >= 2));
              if (peer.state === 'connected') anyConnected = true;
              if (hasRemoteVideo) videoPeers.push(peer);
              summary.push({
                id: peer.id,
                name: peer.name || 'Participant',
                isSelf: false,
                muted: !!peer.status?.muted,
                video: !!hasRemoteVideo,
                speaking: !!peer.speaking && !peer.status?.muted,
                state: peer.state || 'connecting'
              });
            });

            if (CFG.mode === 'huddle' || summary.length === 0) {
              summary.push({
                id: 'self',
                name: CFG.viewerName || 'You',
                isSelf: true,
                muted: S.mediaInitialized ? (S.muted || !S.micTrack) : S.muted,
                video: (S.camBusy > 0 || !S.mediaInitialized) ? S.video : !!S.camTrack,
                speaking: !S.suspended && !S.muted && !!S.micTrack && S.speaking,
                state: 'connected'
              });
            }

            // A shared screen is shown alone: whole, large and never mirrored.
            const sharer = videoPeers.find(p => p.status?.sharing || p.status?.screen) || null;
            const shown = sharer ? [sharer] : videoPeers;
            S.peers.forEach((p) => {
              const on = p === sharer;
              p.tileEl.className = on ? 'tile share' : 'tile';
              p.capEl.textContent = on ? p.name + ' is sharing their screen' : p.name;
              if (!p.zoom) p.zoom = attachZoom(p.tileEl, p.videoEl);
              p.zoom.enable(on);
            });
            const sharerId = sharer ? sharer.id : '';
            if (sharerId !== S.sharingPeer) {
              if (S.shareNotice && S.notice === S.shareNotice) S.notice = '';
              S.sharingPeer = sharerId;
              S.shareNotice = sharer ? sharer.name + ' is sharing their screen. Pinch to zoom.' : '';
              if (sharer) S.notice = S.shareNotice;
            }
            gridEl.replaceChildren(...shown.map(p => p.tileEl));
            gridEl.className = shown.length > 1 ? 'multi' : '';

            const showLocalPip = !!S.camTrack;
            pipEl.style.display = showLocalPip ? 'block' : 'none';
            pipEl.className = S.facingMode === 'environment' ? 'rear' : '';

            let nextPhase = S.phase;
            const sigOpen = CFG.useGoSignaling ? S.goOpen : !!(S.ws && S.ws.readyState === WebSocket.OPEN);
            if (nextPhase !== 'ended' && nextPhase !== 'offline' && nextPhase !== 'disconnected' && nextPhase !== 'reconnecting') {
              if (anyConnected || (CFG.mode === 'huddle' && sigOpen && S.peers.size === 0 && S.hasLiveRoster)) {
                nextPhase = 'connected';
              } else {
                nextPhase = 'connecting';
              }
            }
            S.phase = nextPhase;

            const effectiveLocalCamera = (S.camBusy > 0 || !S.mediaInitialized) ? S.video : !!S.camTrack;
            postNative({
              phase: nextPhase,
              notice: S.notice,
              hasVideo: videoPeers.length > 0 || showLocalPip,
              permissionPending: S.mediaPromptCount > 0,
              ackedControlSeq: S.ackedControlSeq,
              camBusy: S.camBusy > 0,
              localMuted: S.mediaInitialized ? (S.muted || !S.micTrack) : S.muted,
              localCamera: effectiveLocalCamera,
              facingMode: S.facingMode,
              sharing: !!S.screen,
              sharingPeer: sharer ? sharer.name : '',
              peers: summary
            });
          }

          async function acquireMedia(wantVideo) {
            if (S.dead || S.suspended) return;
            if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
              S.notice = 'Listen-only mode · camera and microphone unavailable here';
              S.muted = true;
              S.video = false;
              S.mediaInitialized = true;
              syncLayoutAndNotify();
              return;
            }
            ensureAudioContext();
            S.mediaPromptCount++;
            syncLayoutAndNotify();
            try {
              const stream = await navigator.mediaDevices.getUserMedia({
                audio: true,
                video: wantVideo ? { facingMode: S.facingMode } : false
              });
              if (S.dead || S.suspended) {
                stopStream(stream);
                return;
              }
              const a = stream.getAudioTracks()[0];
              if (a) {
                S.micTrack = a;
                S.micTrack.enabled = !S.muted;
                S.localStream.addTrack(a);
                S.localLevel = attachAnalyser(a);
              }
              const v = stream.getVideoTracks()[0];
              if (v) {
                S.camTrack = v;
                S.video = true;
                S.localStream.addTrack(v);
                selfVideoEl.srcObject = new MediaStream([v]);
                selfVideoEl.play().catch(() => {});
              } else {
                S.video = false;
              }
              S.notice = '';
            } catch (_) {
              if (S.dead || S.suspended) return;
              if (wantVideo) {
                try {
                  const audioOnly = await navigator.mediaDevices.getUserMedia({ audio: true, video: false });
                  if (S.dead || S.suspended) {
                    stopStream(audioOnly);
                    return;
                  }
                  const a = audioOnly.getAudioTracks()[0];
                  if (a) {
                    S.micTrack = a;
                    S.micTrack.enabled = !S.muted;
                    S.localStream.addTrack(a);
                    S.localLevel = attachAnalyser(a);
                  }
                  S.video = false;
                  S.notice = 'Camera unavailable · audio only';
                } catch (_) {
                  if (S.dead || S.suspended) return;
                  S.muted = true;
                  S.video = false;
                  S.notice = 'Listen-only mode · microphone permission needed';
                }
              } else {
                S.muted = true;
                S.video = false;
                S.notice = 'Listen-only mode · microphone permission needed';
              }
            } finally {
              S.mediaPromptCount = Math.max(0, S.mediaPromptCount - 1);
              S.mediaInitialized = true;
              if (!S.dead) syncLayoutAndNotify();
            }
          }

          function remotePolite(info) {
            return !!S.self && (info.order > S.self.order || (info.order === S.self.order && info.id > S.self.id));
          }

          function closePeerPC(peer) {
            if (peer.fallbackTimer) { clearTimeout(peer.fallbackTimer); peer.fallbackTimer = 0; }
            if (peer.pc) {
              try { peer.pc.close(); } catch (_) {}
              peer.pc = null;
            }
          }

          function createPeerPC(peer) {
            closePeerPC(peer);
            const pc = new RTCPeerConnection({ iceServers: S.iceServers || [] });
            peer.pc = pc;
            peer.makingOffer = false;
            peer.settingRemoteAnswer = false;
            peer.sawRemote = false;
            peer.restartedIce = false;
            peer.pendingIce = [];
            peer.state = pc.connectionState || 'new';

            const makeOffer = () => {
              if (S.dead || peer.pc !== pc) return;
              peer.makingOffer = true;
              pc.setLocalDescription()
                .then(() => {
                  if (!S.dead && peer.pc === pc) {
                    sendWS({ kind: 'signal', to: peer.id, type: 'offer', data: { sdp: pc.localDescription } });
                  }
                })
                .catch(() => {})
                .finally(() => { peer.makingOffer = false; });
            };

            pc.onnegotiationneeded = () => {
              if (S.dead || peer.pc !== pc) return;
              if (!peer.polite && !pc.remoteDescription) {
                if (!peer.fallbackTimer) {
                  peer.fallbackTimer = setTimeout(() => {
                    peer.fallbackTimer = 0;
                    if (!S.dead && peer.pc === pc && !peer.sawRemote && !pc.remoteDescription && pc.signalingState === 'stable') makeOffer();
                  }, 1500);
                }
                return;
              }
              makeOffer();
            };

            pc.onicecandidate = (ev) => {
              if (S.dead || peer.pc !== pc) return;
              if (ev.candidate) {
                sendWS({ kind: 'signal', to: peer.id, type: 'ice', data: { candidate: ev.candidate.toJSON() } });
              }
            };

            pc.ontrack = (ev) => {
              if (S.dead || peer.pc !== pc) return;
              const track = ev.track;
              for (const old of peer.stream.getTracks()) {
                if (old.kind === track.kind && old !== track) peer.stream.removeTrack(old);
              }
              if (!peer.stream.getTracks().includes(track)) peer.stream.addTrack(track);
              peer.videoEl.srcObject = peer.stream;
              peer.audioEl.srcObject = peer.stream;
              peer.videoEl.play().catch(() => {});
              peer.audioEl.play().catch(() => {});
              if (track.kind === 'audio') {
                peer.level?.src?.disconnect?.();
                peer.level = attachAnalyser(track);
              }
              track.addEventListener('ended', () => { peer.stream.removeTrack(track); syncLayoutAndNotify(); });
              syncLayoutAndNotify();
            };

            pc.onconnectionstatechange = () => {
              if (S.dead || peer.pc !== pc) return;
              peer.state = pc.connectionState;
              if (pc.connectionState === 'connected') {
                peer.restartedIce = false;
              } else if (pc.connectionState === 'failed' && !peer.restartedIce) {
                peer.restartedIce = true;
                try { pc.restartIce(); } catch (_) {}
              }
              syncLayoutAndNotify();
            };

            for (const track of S.localStream.getTracks()) {
              try { pc.addTrack(track, S.localStream); } catch (_) {}
            }
          }

          function addOrUpdatePeer(info) {
            if (!info || !info.id || (S.self && info.id === S.self.id)) return;
            let peer = S.peers.get(info.id);
            if (!peer) {
              if (S.peers.size >= MAX_PEERS) return;
              const tileEl = document.createElement('div');
              tileEl.className = 'tile';
              const videoEl = document.createElement('video');
              videoEl.autoplay = videoEl.playsInline = videoEl.muted = true;
              const capEl = document.createElement('div');
              capEl.className = 'cap';
              capEl.textContent = info.name || info.displayName || 'Participant';
              tileEl.append(videoEl, capEl);
              const audioEl = document.createElement('audio');
              audioEl.autoplay = true;
              audioSinkEl.append(audioEl);
              peer = {
                id: info.id,
                name: info.name || info.displayName || 'Participant',
                order: info.order || 0,
                status: info.status || {},
                polite: remotePolite(info),
                stream: new MediaStream(),
                tileEl, videoEl, audioEl, capEl,
                pc: null,
                pendingIce: [],
                signalChain: Promise.resolve(),
                signalDepth: 0,
                level: null,
                speaking: false,
                state: 'connecting'
              };
              S.peers.set(info.id, peer);
              createPeerPC(peer);
            } else {
              peer.name = info.name || info.displayName || peer.name;
              peer.capEl.textContent = peer.name;
              peer.order = info.order || peer.order;
              peer.polite = remotePolite(info);
              if (info.status) peer.status = info.status;
              if (!peer.pc || peer.pc.connectionState === 'failed' || peer.pc.connectionState === 'closed') {
                createPeerPC(peer);
              }
            }
          }

          function removePeer(id) {
            const peer = S.peers.get(id);
            if (!peer) return;
            closePeerPC(peer);
            peer.level?.src?.disconnect?.();
            peer.videoEl.srcObject = null;
            peer.audioEl.srcObject = null;
            peer.audioEl.remove();
            peer.tileEl.remove();
            S.peers.delete(id);
          }

          function enqueueSignal(p) {
            const peer = S.peers.get(p.from);
            if (!peer || !p.data || peer.signalDepth >= MAX_SIG_Q) return;
            peer.signalDepth++;
            peer.signalChain = (peer.signalChain || Promise.resolve())
              .then(() => handleSignal(p))
              .catch(() => {})
              .finally(() => { peer.signalDepth = Math.max(0, peer.signalDepth - 1); });
          }

          async function handleSignal(p) {
            if (S.dead) return;
            const peer = S.peers.get(p.from);
            if (!peer || !peer.pc || !p.data) return;
            const pc = peer.pc;
            const localPolite = !peer.polite;

            if (p.type === 'offer' || p.type === 'answer') {
              const desc = p.data.sdp || p.data;
              if (!desc || !desc.type) return;
              if (typeof desc.sdp === 'string' && desc.sdp.length > MAX_SDP) return;
              peer.sawRemote = true;
              const offerCollision = (p.type === 'offer') && (peer.makingOffer || pc.signalingState !== 'stable');
              if (!localPolite && offerCollision) return;

              peer.settingRemoteAnswer = (p.type === 'answer');
              try {
                if (offerCollision && pc.signalingState !== 'stable') {
                  await pc.setLocalDescription({ type: 'rollback' });
                }
                if (S.dead || peer.pc !== pc) return;
                await pc.setRemoteDescription(desc);
                if (peer.fallbackTimer) { clearTimeout(peer.fallbackTimer); peer.fallbackTimer = 0; }
                while (peer.pendingIce.length > 0 && peer.pc === pc) {
                  const cand = peer.pendingIce.shift();
                  await pc.addIceCandidate(cand).catch(() => {});
                }
                if (p.type === 'offer' && !S.dead && peer.pc === pc) {
                  await pc.setLocalDescription();
                  sendWS({ kind: 'signal', to: peer.id, type: 'answer', data: { sdp: pc.localDescription } });
                }
              } catch (_) {} finally {
                peer.settingRemoteAnswer = false;
              }
              return;
            }

            if (p.type === 'ice') {
              const cand = p.data.candidate || p.data;
              if (!cand) return;
              let sz = 0;
              try { sz = (typeof cand === 'string' ? cand : JSON.stringify(cand)).length; } catch (_) { return; }
              if (sz > MAX_ICE) return;
              if (!pc.remoteDescription) {
                if (peer.pendingIce.length < MAX_PENDING_ICE) {
                  peer.pendingIce.push(cand);
                }
              } else {
                await pc.addIceCandidate(cand).catch(() => {});
              }
            }
          }

          function applyIceServers(servers) {
            S.iceServers = servers || [];
            S.peers.forEach((peer) => {
              if (peer.pc && typeof peer.pc.setConfiguration === 'function') {
                try { peer.pc.setConfiguration({ iceServers: S.iceServers }); } catch (_) {}
              }
            });
          }

          function handleEnvelope(raw) {
            if (S.dead || typeof raw !== 'string' || raw.length > MAX_MSG) return;
            let env;
            try { env = JSON.parse(raw); } catch (_) { return; }
            if (!env || typeof env !== 'object') return;
            S.reconnectAttempt = 0;
            const p = env.payload || {};
            switch (env.type) {
              case 'snapshot': {
                S.self = p.self || null;
                S.hasLiveRoster = true;
                if (S.notice && S.notice.startsWith('Signaling')) S.notice = '';
                applyIceServers(p.iceServers || []);
                const keep = new Set();
                for (const info of (p.peers || [])) {
                  keep.add(info.id);
                  addOrUpdatePeer(info);
                }
                S.peers.forEach((_, id) => { if (!keep.has(id)) removePeer(id); });
                broadcastStatus();
                syncLayoutAndNotify();
                break;
              }
              case 'roster': {
                S.hasLiveRoster = true;
                const keep = new Set();
                for (const info of (p.peers || [])) {
                  if (S.self && info.id === S.self.id) continue;
                  keep.add(info.id);
                  addOrUpdatePeer(info);
                }
                S.peers.forEach((_, id) => { if (!keep.has(id)) removePeer(id); });
                syncLayoutAndNotify();
                break;
              }
              case 'join':
                S.hasLiveRoster = true;
                addOrUpdatePeer(p);
                syncLayoutAndNotify();
                break;
              case 'leave':
                removePeer(p.id);
                syncLayoutAndNotify();
                break;
              case 'status': {
                const peer = S.peers.get(p.id);
                if (peer) {
                  peer.status = p.status || {};
                  syncLayoutAndNotify();
                }
                break;
              }
              case 'iceServers':
                applyIceServers(p.iceServers || []);
                break;
              case 'signal':
                enqueueSignal(p);
                break;
            }
          }

          // The connection closed for good. The call is over, so
          // nothing may keep the microphone or camera until the person leaves.
          function releaseMedia() {
            S.suspended = true;
            S.camOpSeq++;
            for (const t of S.localStream.getTracks()) { try { t.stop(); } catch (_) {} S.localStream.removeTrack(t); }
            S.micTrack = null;
            S.camTrack = null;
            S.localLevel = null;
            S.speaking = false;
            S.muted = true;
            S.video = false;
            if (S.screen) { S.screen.close(); S.screen = null; }
            S.camBeforeShare = false;
            selfVideoEl.srcObject = null;
            S.peers.forEach((_, id) => removePeer(id));
          }

          function connectWS() {
            if (S.dead || S.suspended || CFG.useGoSignaling || !CFG.wsUrl) return;
            S.phase = S.reconnectAttempt > 0 ? 'reconnecting' : 'connecting';
            syncLayoutAndNotify();
            const ws = new WebSocket(CFG.wsUrl);
            S.ws = ws;

            ws.onmessage = (ev) => {
              if (S.dead || S.ws !== ws) return;
              handleEnvelope(ev.data);
            };

            ws.onclose = (ev) => {
              if (S.dead || S.ws !== ws) return;
              if (TERMINAL.has(ev.code)) {
                S.phase = 'disconnected';
                S.notice = closedNotice(ev.code);
                releaseMedia();
                syncLayoutAndNotify();
                return;
              }
              if (S.reconnectAttempt >= MAX_RETRIES) {
                S.phase = 'disconnected';
                S.notice = 'Signaling disconnected · reconnect limit reached';
                releaseMedia();
                syncLayoutAndNotify();
                return;
              }
              S.phase = 'reconnecting';
              S.notice = 'Signaling disconnected (code ' + ev.code + ') · retrying…';
              syncLayoutAndNotify();
              const delay = Math.min(8000, 600 * Math.pow(2, S.reconnectAttempt++));
              S.reconnectTimer = setTimeout(connectWS, delay);
            };
          }

          window.__gofastrRTC = {
            onGoSignal(raw) {
              handleEnvelope(raw);
            },
            onGoSignalState(st) {
              if (S.dead || !st) return;
              S.goOpen = st.state === 'open';
              if (st.state === 'reconnecting') {
                S.phase = 'reconnecting';
                S.notice = st.error || 'Signaling disconnected · retrying…';
                syncLayoutAndNotify();
              } else if (st.state === 'closed') {
                S.phase = 'disconnected';
                S.notice = st.error || (st.closeCode ? closedNotice(st.closeCode) : 'Signaling disconnected');
                releaseMedia();
                syncLayoutAndNotify();
              } else if (st.state === 'open') {
                if (S.notice && S.notice.startsWith('Signaling')) S.notice = '';
                syncLayoutAndNotify();
              }
            },
            setMuted(muted, seq) {
              S.muted = !!muted;
              if (S.micTrack) S.micTrack.enabled = !S.suspended && !S.muted;
              if (S.muted) S.speaking = false;
              ackControl(seq);
              broadcastStatus();
              syncLayoutAndNotify();
            },
            startScreen(seq) {
              ackControl(seq);
              // A call that is over shares nothing, and says so.
              if (S.dead || S.suspended) { postNative({ screenFailed: true }); return; }
              if (S.screen) { syncLayoutAndNotify(); return; }
              let k;
              try { k = makeSink(); } catch (_) {
                S.notice = 'Screen sharing is not available here';
                postNative({ screenFailed: true });
                syncLayoutAndNotify();
                return;
              }
              // The camera rests while the screen is shared and comes back after.
              const cam = S.camTrack;
              S.camBeforeShare = !!cam || S.camBusy > 0;
              S.camOpSeq++;
              S.camTrack = null;
              S.video = false;
              S.screen = k;
              swapVideo(cam, k.track);
              if (cam) { try { cam.stop(); } catch (_) {} selfVideoEl.srcObject = null; }
              S.notice = '';
              broadcastStatus();
              syncLayoutAndNotify();
            },
            screenFrame(b64) {
              return drawFrame(b64);
            },
            stopScreen(seq, restore) {
              ackControl(seq);
              const k = S.screen;
              if (!k) { syncLayoutAndNotify(); return; }
              S.screen = null;
              swapVideo(k.track, null);
              k.close();
              const back = restore !== false && S.camBeforeShare && !S.suspended && !S.dead;
              S.camBeforeShare = false;
              broadcastStatus();
              syncLayoutAndNotify();
              if (back) window.__gofastrRTC.setCamera(true, seq);
            },
            async setCamera(on, seq) {
              if (on && S.screen) { ackControl(seq); syncLayoutAndNotify(); return; }
              const opSeq = ++S.camOpSeq;
              if (!on) {
                S.video = false;
                if (S.camTrack) {
                  const old = S.camTrack;
                  S.camTrack = null;
                  S.localStream.removeTrack(old);
                  S.peers.forEach((peer) => {
                    if (!peer.pc) return;
                    for (const sender of peer.pc.getSenders()) {
                      if (sender.track === old) peer.pc.removeTrack(sender);
                    }
                  });
                  try { old.stop(); } catch (_) {}
                  selfVideoEl.srcObject = null;
                }
                ackControl(seq);
                broadcastStatus();
                syncLayoutAndNotify();
                return;
              }
              if (S.suspended || !navigator.mediaDevices?.getUserMedia) {
                S.video = false;
                S.notice = 'Camera unavailable in this context';
                ackControl(seq);
                broadcastStatus();
                syncLayoutAndNotify();
                return;
              }
              S.video = true;
              S.camBusy++;
              S.mediaPromptCount++;
              syncLayoutAndNotify();
              try {
                const stream = await openCameraStream(S.facingMode, S.facingMode === 'environment');
                if (S.dead || S.suspended || opSeq !== S.camOpSeq) {
                  stopStream(stream);
                  return;
                }
                const track = stream.getVideoTracks()[0];
                if (!track) {
                  stopStream(stream);
                  S.video = false;
                  S.notice = 'Camera unavailable in this context';
                  return;
                }
                if (S.camTrack && S.camTrack !== track) {
                  const prev = S.camTrack;
                  S.localStream.removeTrack(prev);
                  try { prev.stop(); } catch (_) {}
                }
                S.camTrack = track;
                S.video = true;
                S.localStream.addTrack(track);
                selfVideoEl.srcObject = new MediaStream([track]);
                selfVideoEl.play().catch(() => {});
                S.peers.forEach((peer) => {
                  if (peer.pc) { try { peer.pc.addTrack(track, S.localStream); } catch (_) {} }
                });
                S.notice = '';
              } catch (_) {
                if (S.dead || opSeq !== S.camOpSeq) return;
                S.video = false;
                S.notice = 'Camera permission denied or unavailable';
              } finally {
                S.camBusy = Math.max(0, S.camBusy - 1);
                S.mediaPromptCount = Math.max(0, S.mediaPromptCount - 1);
                ackControl(seq);
                if (!S.dead && opSeq === S.camOpSeq) {
                  broadcastStatus();
                  syncLayoutAndNotify();
                } else if (!S.dead) {
                  syncLayoutAndNotify();
                }
              }
            },
            async flipCamera(seq) {
              const opSeq = ++S.camOpSeq;
              const prevFacing = S.facingMode;
              const nextFacing = prevFacing === 'user' ? 'environment' : 'user';
              if (!S.camTrack || !navigator.mediaDevices?.getUserMedia) {
                S.facingMode = nextFacing;
                ackControl(seq);
                syncLayoutAndNotify();
                return;
              }
              const old = S.camTrack;
              const senders = [];
              S.peers.forEach((peer) => {
                if (!peer.pc) return;
                for (const sender of peer.pc.getSenders()) {
                  if (sender.track === old) senders.push({ pc: peer.pc, sender });
                }
              });
              S.camTrack = null;
              S.localStream.removeTrack(old);
              selfVideoEl.srcObject = null;
              try { old.stop(); } catch (_) {}

              S.facingMode = nextFacing;
              S.camBusy++;
              S.mediaPromptCount++;
              syncLayoutAndNotify();

              const attachSwitched = (nextTrack) => {
                S.camTrack = nextTrack;
                S.video = true;
                S.localStream.addTrack(nextTrack);
                for (const entry of senders) {
                  entry.sender.replaceTrack(nextTrack).catch(() => {});
                }
                selfVideoEl.srcObject = new MediaStream([nextTrack]);
                selfVideoEl.play().catch(() => {});
                // A status sent during the flip said the camera was off.
                broadcastStatus();
              };

              try {
                await waitMs(120);
                if (S.dead || S.suspended || opSeq !== S.camOpSeq) {
                  return;
                }
                const stream = await openCameraStream(nextFacing, true);
                if (S.dead || S.suspended || opSeq !== S.camOpSeq) {
                  stopStream(stream);
                  return;
                }
                const next = stream.getVideoTracks()[0];
                if (!next) {
                  stopStream(stream);
                  throw new Error('no video track');
                }
                attachSwitched(next);
                S.notice = '';
              } catch (_) {
                if (S.dead || opSeq !== S.camOpSeq) return;
                S.facingMode = prevFacing;
                try {
                  await waitMs(120);
                  if (S.dead || S.suspended || opSeq !== S.camOpSeq) return;
                  const fallback = await openCameraStream(prevFacing, false);
                  if (S.dead || S.suspended || opSeq !== S.camOpSeq) {
                    stopStream(fallback);
                    return;
                  }
                  const restored = fallback.getVideoTracks()[0];
                  if (restored) {
                    attachSwitched(restored);
                    S.notice = 'Unable to switch camera';
                  } else {
                    stopStream(fallback);
                    S.video = false;
                    for (const entry of senders) { try { entry.pc.removeTrack(entry.sender); } catch (_) {} }
                    S.notice = 'Camera unavailable';
                    broadcastStatus();
                  }
                } catch (_) {
                  if (S.dead || opSeq !== S.camOpSeq) return;
                  S.video = false;
                  for (const entry of senders) { try { entry.pc.removeTrack(entry.sender); } catch (_) {} }
                  S.notice = 'Camera unavailable';
                  broadcastStatus();
                }
              } finally {
                S.camBusy = Math.max(0, S.camBusy - 1);
                S.mediaPromptCount = Math.max(0, S.mediaPromptCount - 1);
                ackControl(seq);
                if (!S.dead) syncLayoutAndNotify();
              }
            },
            hangup() {
              if (S.dead) return;
              S.dead = true;
              S.camOpSeq++;
              clearTimeout(S.reconnectTimer);
              clearInterval(S.levelTimer);
              const ws = S.ws;
              S.ws = null;
              try { ws && ws.close(1000, 'hangup'); } catch (_) {}
              S.peers.forEach((_, id) => removePeer(id));
              for (const t of S.localStream.getTracks()) { try { t.stop(); } catch (_) {} }
              if (S.screen) { S.screen.close(); S.screen = null; }
              S.micTrack = null;
              S.camTrack = null;
              S.localLevel = null;
              selfVideoEl.srcObject = null;
              try { S.audioCtx && S.audioCtx.close(); } catch (_) {}
            }
          };

          S.levelTimer = setInterval(() => {
            if (S.dead || S.suspended) return;
            let changed = false;
            const localNow = !S.muted && !!S.micTrack && isLoud(S.localLevel);
            if (localNow !== S.speaking) {
              S.speaking = localNow;
              changed = true;
            }
            // A screen that does not change still reaches people who join late.
            if (S.screen && S.screen.drawn && Date.now() - S.screen.last > 900) S.screen.emit();
            S.peers.forEach((peer) => {
              const loud = !peer.status?.muted && isLoud(peer.level);
              if (loud !== peer.speaking) {
                peer.speaking = loud;
                changed = true;
              }
            });
            if (changed) syncLayoutAndNotify();
          }, 220);

          acquireMedia(!!CFG.startVideo).finally(() => {
            if (S.dead || S.suspended) return;
            postNative({ engineReady: true });
            connectWS();
          });
        })();
        </script>
        </body>
        </html>
        """
    }
}
#endif
