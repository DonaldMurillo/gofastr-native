import Foundation

struct MobileMediaControlsRequest: Codable, Equatable {
    static let maxTextBytes = 128
    static let minPlaybackRate = 0.25
    static let maxPlaybackRate = 4.0
    static let validActions: Set<String> = ["play", "pause", "stop", "next", "previous", "seek"]

    let operation: String
    var title: String? = nil
    var artist: String? = nil
    var album: String? = nil
    var state: String? = nil
    var positionMillis: Int64? = nil
    var durationMillis: Int64? = nil
    var playbackRate: Double? = nil
    var allowedActions: [String]? = nil
    var backgroundAudio: Bool? = nil

    func validate() throws {
        switch operation {
        case "clear":
            guard (title ?? "").isEmpty,
                  (artist ?? "").isEmpty,
                  (album ?? "").isEmpty,
                  (state ?? "").isEmpty,
                  (positionMillis ?? 0) == 0,
                  (durationMillis ?? 0) == 0,
                  (playbackRate ?? 0) == 0,
                  (allowedActions ?? []).isEmpty,
                  backgroundAudio != true else {
                throw MobileServiceFailure.invalid
            }
        case "publish":
            guard let title,
                  !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                  Self.validPlainText(title),
                  Self.validPlainText(artist ?? ""),
                  Self.validPlainText(album ?? "") else {
                throw MobileServiceFailure.invalid
            }
            let pos = positionMillis ?? 0
            let dur = durationMillis ?? 0
            guard pos >= 0, dur >= 0, dur == 0 || pos <= dur else {
                throw MobileServiceFailure.invalid
            }
            let rate = playbackRate ?? 0.0
            guard rate.isFinite else {
                throw MobileServiceFailure.invalid
            }
            switch state ?? "" {
            case "playing":
                guard rate >= Self.minPlaybackRate, rate <= Self.maxPlaybackRate else {
                    throw MobileServiceFailure.invalid
                }
            case "paused", "stopped":
                guard rate == 0.0 else {
                    throw MobileServiceFailure.invalid
                }
            case "buffering":
                guard rate == 0.0 || (rate >= Self.minPlaybackRate && rate <= Self.maxPlaybackRate) else {
                    throw MobileServiceFailure.invalid
                }
            default:
                throw MobileServiceFailure.invalid
            }
            let actions = allowedActions ?? []
            guard actions.count <= 6,
                  Set(actions).count == actions.count,
                  actions.allSatisfy({ Self.validActions.contains($0) }) else {
                throw MobileServiceFailure.invalid
            }
        default:
            throw MobileServiceFailure.unsupported
        }
    }

    static func validPlainText(_ value: String) -> Bool {
        value.utf8.count <= maxTextBytes && !value.unicodeScalars.contains(where: CharacterSet.controlCharacters.contains)
    }
}

struct MobileMediaControlsSnapshot: Equatable {
    let title: String
    let artist: String
    let album: String
    let state: String
    let positionMillis: Int64
    let durationMillis: Int64
    let playbackRate: Double
    let allowedActions: Set<String>

    /// Maps a single-button headset toggle to an explicit allowed play/pause
    /// action so AirPods and Bluetooth headsets respect Go's AllowedActions.
    var togglePlayPauseAction: String? {
        switch state {
        case "playing":
            return allowedActions.contains("pause") ? "pause" : nil
        case "paused":
            return allowedActions.contains("play") ? "play" : nil
        case "buffering":
            if allowedActions.contains("pause") { return "pause" }
            if allowedActions.contains("play") { return "play" }
            return nil
        default:
            return nil
        }
    }
}

struct MobileMediaControlEvent: Codable, Equatable {
    let command: String
    var seekPositionMillis: Int64? = nil
    let timestampNanos: Int64

    var wire: [String: Any] {
        var value: [String: Any] = [
            "command": command,
            "timestampNanos": timestampNanos
        ]
        if command == "seek", let seekPositionMillis {
            value["seekPositionMillis"] = seekPositionMillis
        }
        return value
    }
}

struct MobileMediaControlsWatch: Codable, Equatable {
    let generation: UInt64
    let active: Bool
}

struct MobileMediaControlsUpdate: Codable, Equatable {
    let id: String
    let publication: String
    let request: MobileMediaControlsRequest
}

struct MobileMediaControlsReplyError: Decodable, Equatable {
    let code: String
    let message: String
}

struct MobileMediaControlsInterestReply: Decodable {
    let version: Int
    var error: MobileMediaControlsReplyError? = nil
    var mediaControlsWatch: MobileMediaControlsWatch? = nil
    var mediaControlsUpdate: MobileMediaControlsUpdate? = nil
}

protocol MobileMediaControlsBackend: AnyObject {
    func publish(_ snapshot: MobileMediaControlsSnapshot, onCommand: @escaping (String, Int64?) -> Void)
    func clear()
}

/// Manages process-wide Now Playing metadata, remote transport command
/// registration, and live publication updates on the main thread.
///
/// Foreground publications (`backgroundAudio == false`) work without Info.plist
/// background modes and clear when the app enters the background. Background
/// publications (`backgroundAudio == true`) require `UIBackgroundModes` to
/// include `audio`, stay alive across backgrounding, and clear on `clear`,
/// `stopped`, scene disconnect, termination, or renderer stop.
final class MobileMediaControlsController {
    static let advertisedOperations = ["publish", "clear", "observe-controls"]

    private let backend: MobileMediaControlsBackend
    private let clockNanos: () -> Int64
    private let sessionLock = NSLock()
    private var activeSessionId: String?
    private var publishGeneration: UInt64 = 0
    private var updatesEnabled = false
    private var backgroundAudio = false
    private var isBackgrounded = false
    private var currentDurationMillis: Int64 = 0
    private var allowedActions: Set<String> = []
    private var observer: ((String, MobileMediaControlEvent) -> Void)?
    private var lastTimestampNanos: Int64 = 0
    private var disposed = false

    init(backend: MobileMediaControlsBackend,
         clockNanos: @escaping () -> Int64 = MobileMediaControlsController.defaultClockNanos) {
        self.backend = backend
        self.clockNanos = clockNanos
    }

    static func defaultClockNanos() -> Int64 {
        let raw = Int64(bitPattern: DispatchTime.now().uptimeNanoseconds) & Int64.max
        return max(raw, 1)
    }

    static func supportsBackgroundAudio(infoDictionary: [String: Any]?) -> Bool {
        guard let modes = infoDictionary?["UIBackgroundModes"] as? [String] else { return false }
        return modes.contains("audio")
    }

    static func seekMillis(fromSeconds seconds: Double) -> Int64? {
        guard seconds.isFinite, seconds >= 0 else { return nil }
        let scaled = (seconds * 1000.0).rounded()
        guard scaled.isFinite, scaled >= 0, scaled <= Double(Int64.max / 2) else { return nil }
        return Int64(scaled)
    }

    var currentPublicationId: String? {
        sessionLock.withLock { activeSessionId }
    }

    var hasActiveSession: Bool {
        currentPublicationId != nil
    }

    var isBackgroundAudioSession: Bool {
        backgroundAudio && hasActiveSession
    }

    func isCurrentSession(_ sessionId: String) -> Bool {
        sessionLock.withLock { activeSessionId == sessionId }
    }

    func setUpdatesEnabled(_ enabled: Bool) {
        updatesEnabled = enabled
    }

    func observe(_ listener: ((String, MobileMediaControlEvent) -> Void)?) {
        if disposed {
            observer = nil
            return
        }
        observer = listener
    }

    func perform(_ request: MobileMediaControlsRequest,
                 canApply: Bool,
                 supportsBackgroundAudio: Bool) -> MobileServiceResult {
        guard !disposed else {
            return MobileServiceResult(status: "cancelled", message: "The media controls session has ended.")
        }
        guard canApply else {
            return MobileServiceResult(status: "cancelled", message: "The media controls action is no longer active.")
        }
        return apply(request, reportPublication: updatesEnabled, keepPublication: nil, supportsBackgroundAudio: supportsBackgroundAudio)
    }

    func update(publication: String,
                request: MobileMediaControlsRequest,
                supportsBackgroundAudio: Bool) -> MobileServiceResult {
        guard !disposed, updatesEnabled, !publication.isEmpty, isCurrentSession(publication) else {
            return MobileServiceResult(status: "cancelled", message: "This media controls publication has ended.")
        }
        return apply(request, reportPublication: false, keepPublication: publication, supportsBackgroundAudio: supportsBackgroundAudio)
    }

    func handleDidEnterBackground() {
        isBackgrounded = true
        if !backgroundAudio {
            clearInternal()
        }
    }

    func handleWillEnterForeground() {
        isBackgrounded = false
    }

    func handleSceneDidDisconnect() {
        isBackgrounded = false
        clearInternal()
    }

    func dispose() {
        disposed = true
        observer = nil
        clearInternal()
    }

    deinit {
        if sessionLock.withLock({ activeSessionId != nil }) {
            backend.clear()
        }
    }

    private func apply(_ request: MobileMediaControlsRequest,
                       reportPublication: Bool,
                       keepPublication: String?,
                       supportsBackgroundAudio: Bool) -> MobileServiceResult {
        do {
            try request.validate()
        } catch MobileServiceFailure.unsupported {
            return MobileServiceResult(status: "unsupported", message: "Unsupported media controls operation.")
        } catch {
            return MobileServiceResult(status: "failed", message: "The media controls request is invalid.")
        }
        if request.operation == "clear" {
            clearInternal()
            return MobileServiceResult(status: "completed")
        }
        guard request.operation == "publish" else {
            return MobileServiceResult(status: "unsupported", message: "Unsupported media controls operation.")
        }
        let state = request.state ?? ""
        if state == "stopped" {
            clearInternal()
            return MobileServiceResult(status: "completed")
        }
        let wantsBackground = request.backgroundAudio == true
        if wantsBackground && !supportsBackgroundAudio {
            return MobileServiceResult(status: "unsupported", message: "Background audio requires UIBackgroundModes to include audio.")
        }
        if isBackgrounded && !wantsBackground {
            clearInternal()
            return MobileServiceResult(status: "cancelled", message: "Foreground media controls ended in the background.")
        }

        let sessionId = keepPublication ?? UUID().uuidString
        publishGeneration &+= 1
        let generation = publishGeneration
        let actions = Set(request.allowedActions ?? [])
        let snapshot = MobileMediaControlsSnapshot(
            title: request.title ?? "",
            artist: request.artist ?? "",
            album: request.album ?? "",
            state: state,
            positionMillis: request.positionMillis ?? 0,
            durationMillis: request.durationMillis ?? 0,
            playbackRate: request.playbackRate ?? 0.0,
            allowedActions: actions
        )

        sessionLock.withLock { activeSessionId = sessionId }
        allowedActions = actions
        currentDurationMillis = snapshot.durationMillis
        backgroundAudio = wantsBackground

        backend.publish(snapshot) { [weak self] command, seekMillis in
            self?.emitControl(generation: generation, sessionId: sessionId, command: command, seekPositionMillis: seekMillis)
        }

        if reportPublication {
            return MobileServiceResult(status: "completed", mediaControlsId: sessionId)
        }
        return MobileServiceResult(status: "completed")
    }

    private func clearInternal() {
        let hadSession = sessionLock.withLock { () -> Bool in
            let active = activeSessionId != nil
            activeSessionId = nil
            return active
        }
        publishGeneration &+= 1
        backgroundAudio = false
        currentDurationMillis = 0
        allowedActions = []
        if hadSession {
            backend.clear()
        }
    }

    private func emitControl(generation: UInt64, sessionId: String, command: String, seekPositionMillis: Int64?) {
        guard !disposed,
              generation == publishGeneration,
              isCurrentSession(sessionId),
              let observer,
              allowedActions.contains(command) else {
            return
        }
        let clampedSeek: Int64?
        if command == "seek" {
            guard let raw = seekPositionMillis, raw >= 0 else { return }
            clampedSeek = currentDurationMillis > 0 ? min(raw, currentDurationMillis) : raw
        } else {
            clampedSeek = nil
        }
        let rawNow = max(clockNanos(), 1)
        let now = max(rawNow, lastTimestampNanos + 1)
        lastTimestampNanos = now
        let event = MobileMediaControlEvent(command: command, seekPositionMillis: clampedSeek, timestampNanos: now)
        observer(sessionId, event)
    }
}

/// Host-owned remote media control relay. Runs long-polling
/// `media-controls-interest` calls on a dedicated wait queue so screen watches
/// and lifecycle events are never blocked, and sends remote transport commands
/// and live update acknowledgements on a separate control queue.
final class MobileMediaControlsEventRelay {
    static let maxPendingEvents = 32

    private struct QueuedEvent {
        let lease: UUID
        let sessionId: String
        let payload: [String: Any]
    }

    private let connection: String
    private let controller: MobileMediaControlsController
    private let allowUpdates: Bool
    private let supportsBackgroundAudio: () -> Bool
    private let sendCommand: (String) throws -> String
    private let mainExecutor: (@escaping () -> Void) -> Void
    private let waitExecutor: (@escaping () -> Void) -> Void
    private let controlExecutor: (@escaping () -> Void) -> Void

    private let stateLock = NSLock()
    private var closed = false
    private var activeLease: UUID?
    private var pendingResults: [[String: Any]] = []
    private var pendingEvents: [QueuedEvent] = []
    private var drainingControl = false

    private var waiting = false
    private var generation: UInt64 = 0

    init(connection: String,
         controller: MobileMediaControlsController,
         allowUpdates: Bool,
         supportsBackgroundAudio: @escaping () -> Bool,
         sendCommand: @escaping (String) throws -> String,
         mainExecutor: ((@escaping () -> Void) -> Void)? = nil,
         waitExecutor: ((@escaping () -> Void) -> Void)? = nil,
         controlExecutor: ((@escaping () -> Void) -> Void)? = nil) {
        self.connection = connection
        self.controller = controller
        self.allowUpdates = allowUpdates
        self.supportsBackgroundAudio = supportsBackgroundAudio
        self.sendCommand = sendCommand
        let waitQueue = DispatchQueue(label: "gofastr.native.media-controls.wait", qos: .utility)
        let controlQueue = DispatchQueue(label: "gofastr.native.media-controls.control", qos: .userInitiated)
        self.mainExecutor = mainExecutor ?? { work in DispatchQueue.main.async(execute: work) }
        self.waitExecutor = waitExecutor ?? { work in waitQueue.async(execute: work) }
        self.controlExecutor = controlExecutor ?? { work in controlQueue.async(execute: work) }
        controller.setUpdatesEnabled(allowUpdates)
    }

    func start() {
        poll()
    }

    func close() {
        stateLock.withLock {
            closed = true
            activeLease = nil
            pendingEvents.removeAll()
        }
        controller.observe(nil)
    }

    deinit {
        close()
    }

    private func isClosed() -> Bool {
        stateLock.withLock { closed }
    }

    private func poll() {
        guard !isClosed(), !waiting else { return }
        waiting = true
        let cursor = generation
        let payload: [String: Any] = [
            "kind": "media-controls-interest",
            "eventGeneration": cursor
        ]
        waitExecutor { [weak self] in
            guard let self, !self.isClosed() else { return }
            let reply = self.send(payload)
            self.mainExecutor { [weak self] in
                self?.handleInterest(reply)
            }
        }
    }

    private func handleInterest(_ reply: MobileMediaControlsInterestReply?) {
        waiting = false
        guard !isClosed() else { return }
        guard let reply, reply.error == nil, let demand = reply.mediaControlsWatch else {
            stopObserver()
            return
        }
        if demand.generation != generation {
            stopObserver()
            generation = demand.generation
            if demand.active {
                startObserver(generation: demand.generation)
            }
        }
        if allowUpdates, let update = reply.mediaControlsUpdate {
            let outcome = controller.update(
                publication: update.publication,
                request: update.request,
                supportsBackgroundAudio: supportsBackgroundAudio()
            )
            enqueueResult([
                "kind": "media-controls-result",
                "mediaUpdateId": update.id,
                "serviceResult": outcome.wire
            ])
        }
        poll()
    }

    private func startObserver(generation: UInt64) {
        let lease = UUID()
        stateLock.withLock { activeLease = lease }
        controller.observe { [weak self] sessionId, event in
            guard let self else { return }
            self.enqueueEvent(
                lease: lease,
                sessionId: sessionId,
                payload: [
                    "kind": "media-controls-event",
                    "eventGeneration": generation,
                    "mediaControl": event.wire
                ]
            )
        }
    }

    private func stopObserver() {
        stateLock.withLock {
            activeLease = nil
            pendingEvents.removeAll()
        }
        controller.observe(nil)
    }

    private func enqueueEvent(lease: UUID, sessionId: String, payload: [String: Any]) {
        let shouldSchedule = stateLock.withLock { () -> Bool in
            guard !closed, activeLease == lease else { return false }
            if pendingEvents.count >= Self.maxPendingEvents {
                pendingEvents.removeFirst()
            }
            pendingEvents.append(QueuedEvent(lease: lease, sessionId: sessionId, payload: payload))
            if drainingControl { return false }
            drainingControl = true
            return true
        }
        if shouldSchedule {
            controlExecutor { [weak self] in
                self?.drainControl()
            }
        }
    }

    private func enqueueResult(_ payload: [String: Any]) {
        let shouldSchedule = stateLock.withLock { () -> Bool in
            guard !closed else { return false }
            pendingResults.append(payload)
            if drainingControl { return false }
            drainingControl = true
            return true
        }
        if shouldSchedule {
            controlExecutor { [weak self] in
                self?.drainControl()
            }
        }
    }

    private func drainControl() {
        while true {
            enum Next {
                case result([String: Any])
                case event(QueuedEvent)
                case done
            }
            let next: Next = stateLock.withLock {
                if !pendingResults.isEmpty {
                    return .result(pendingResults.removeFirst())
                }
                if closed {
                    pendingEvents.removeAll()
                    drainingControl = false
                    return .done
                }
                if !pendingEvents.isEmpty {
                    return .event(pendingEvents.removeFirst())
                }
                drainingControl = false
                return .done
            }
            switch next {
            case .result(let payload):
                _ = send(payload)
            case .event(let item):
                let valid = stateLock.withLock { !closed && activeLease == item.lease }
                if valid, controller.isCurrentSession(item.sessionId) {
                    _ = send(item.payload)
                }
            case .done:
                return
            }
        }
    }

    private func send(_ fields: [String: Any]) -> MobileMediaControlsInterestReply? {
        var outgoing = fields
        outgoing["version"] = 1
        outgoing["connection"] = connection
        guard let encoded = try? JSONSerialization.data(withJSONObject: outgoing),
              let raw = try? sendCommand(String(decoding: encoded, as: UTF8.self)),
              let reply = try? JSONDecoder().decode(MobileMediaControlsInterestReply.self, from: Data(raw.utf8)),
              reply.version == 1 else {
            return nil
        }
        return reply
    }
}

#if canImport(UIKit) && canImport(MediaPlayer)
import UIKit
import MediaPlayer

enum MobileMediaControlsEnvironment {
    static var supportsBackgroundAudio: Bool {
        MobileMediaControlsController.supportsBackgroundAudio(infoDictionary: Bundle.main.infoDictionary)
    }
}

final class MobileSystemMediaControlsBackend: MobileMediaControlsBackend {
    private var registeredTargets: [(MPRemoteCommand, Any)] = []
    private var hasPublished = false

    func publish(_ snapshot: MobileMediaControlsSnapshot, onCommand: @escaping (String, Int64?) -> Void) {
        let apply: () -> Void = { [weak self] in
            self?.publishOnMain(snapshot, onCommand: onCommand)
        }
        if Thread.isMainThread {
            apply()
        } else {
            DispatchQueue.main.async(execute: apply)
        }
    }

    func clear() {
        let apply: () -> Void = { [weak self] in
            self?.clearOnMain()
        }
        if Thread.isMainThread {
            apply()
        } else {
            DispatchQueue.main.async(execute: apply)
        }
    }

    private func publishOnMain(_ snapshot: MobileMediaControlsSnapshot, onCommand: @escaping (String, Int64?) -> Void) {
        removeAllTargetsOnMain()

        let infoCenter = MPNowPlayingInfoCenter.default()
        var info: [String: Any] = [
            MPMediaItemPropertyTitle: snapshot.title,
            MPNowPlayingInfoPropertyElapsedPlaybackTime: Double(snapshot.positionMillis) / 1000.0,
            MPNowPlayingInfoPropertyPlaybackRate: snapshot.playbackRate,
            MPNowPlayingInfoPropertyDefaultPlaybackRate: snapshot.playbackRate > 0 ? snapshot.playbackRate : 1.0
        ]
        if !snapshot.artist.isEmpty {
            info[MPMediaItemPropertyArtist] = snapshot.artist
        }
        if !snapshot.album.isEmpty {
            info[MPMediaItemPropertyAlbumTitle] = snapshot.album
        }
        if snapshot.durationMillis > 0 {
            info[MPMediaItemPropertyPlaybackDuration] = Double(snapshot.durationMillis) / 1000.0
        }
        infoCenter.nowPlayingInfo = info
        if #available(iOS 13.0, macCatalyst 13.1, *) {
            switch snapshot.state {
            case "playing":
                infoCenter.playbackState = .playing
            case "paused":
                infoCenter.playbackState = .paused
            case "buffering":
                infoCenter.playbackState = (!snapshot.allowedActions.contains("pause") && snapshot.allowedActions.contains("play")) ? .paused : .playing
            default:
                infoCenter.playbackState = .stopped
            }
        }

        let center = MPRemoteCommandCenter.shared()
        configureSimpleCommand(center.playCommand, enabled: snapshot.allowedActions.contains("play"), action: "play", onCommand: onCommand)
        configureSimpleCommand(center.pauseCommand, enabled: snapshot.allowedActions.contains("pause"), action: "pause", onCommand: onCommand)
        configureSimpleCommand(center.stopCommand, enabled: snapshot.allowedActions.contains("stop"), action: "stop", onCommand: onCommand)
        configureSimpleCommand(center.nextTrackCommand, enabled: snapshot.allowedActions.contains("next"), action: "next", onCommand: onCommand)
        configureSimpleCommand(center.previousTrackCommand, enabled: snapshot.allowedActions.contains("previous"), action: "previous", onCommand: onCommand)
        if let toggleAction = snapshot.togglePlayPauseAction {
            configureSimpleCommand(center.togglePlayPauseCommand, enabled: true, action: toggleAction, onCommand: onCommand)
        } else {
            center.togglePlayPauseCommand.isEnabled = false
        }

        if snapshot.allowedActions.contains("seek") {
            center.changePlaybackPositionCommand.isEnabled = true
            let token = center.changePlaybackPositionCommand.addTarget { [weak self] event in
                guard let self,
                      let positionEvent = event as? MPChangePlaybackPositionCommandEvent,
                      let millis = MobileMediaControlsController.seekMillis(fromSeconds: positionEvent.positionTime) else {
                    return .commandFailed
                }
                self.dispatch(onCommand, command: "seek", seekMillis: millis)
                return .success
            }
            registeredTargets.append((center.changePlaybackPositionCommand, token))
        } else {
            center.changePlaybackPositionCommand.isEnabled = false
        }
        hasPublished = true
    }

    private func configureSimpleCommand(_ command: MPRemoteCommand,
                                        enabled: Bool,
                                        action: String,
                                        onCommand: @escaping (String, Int64?) -> Void) {
        command.isEnabled = enabled
        guard enabled else { return }
        let token = command.addTarget { [weak self] _ in
            guard let self else { return .commandFailed }
            self.dispatch(onCommand, command: action, seekMillis: nil)
            return .success
        }
        registeredTargets.append((command, token))
    }

    private func dispatch(_ onCommand: @escaping (String, Int64?) -> Void, command: String, seekMillis: Int64?) {
        if Thread.isMainThread {
            onCommand(command, seekMillis)
        } else {
            DispatchQueue.main.async {
                onCommand(command, seekMillis)
            }
        }
    }

    private func clearOnMain() {
        guard hasPublished || !registeredTargets.isEmpty else { return }
        removeAllTargetsOnMain()
        let center = MPRemoteCommandCenter.shared()
        for command in [
            center.playCommand,
            center.pauseCommand,
            center.stopCommand,
            center.togglePlayPauseCommand,
            center.nextTrackCommand,
            center.previousTrackCommand,
            center.changePlaybackPositionCommand
        ] {
            command.isEnabled = false
        }
        let infoCenter = MPNowPlayingInfoCenter.default()
        infoCenter.nowPlayingInfo = nil
        if #available(iOS 13.0, macCatalyst 13.1, *) {
            infoCenter.playbackState = .stopped
        }
        hasPublished = false
    }

    private func removeAllTargetsOnMain() {
        for (command, token) in registeredTargets {
            command.removeTarget(token)
            command.isEnabled = false
        }
        registeredTargets.removeAll()
    }

    deinit {
        let targets = registeredTargets
        let published = hasPublished
        guard published || !targets.isEmpty else { return }
        let cleanup = {
            for (command, token) in targets {
                command.removeTarget(token)
                command.isEnabled = false
            }
            if published {
                let infoCenter = MPNowPlayingInfoCenter.default()
                infoCenter.nowPlayingInfo = nil
                if #available(iOS 13.0, macCatalyst 13.1, *) {
                    infoCenter.playbackState = .stopped
                }
            }
        }
        if Thread.isMainThread {
            cleanup()
        } else {
            DispatchQueue.main.async(execute: cleanup)
        }
    }
}
#endif
