import Foundation
#if canImport(Darwin)
import Darwin
#endif

struct MobileVideoPlayer: Decodable, Equatable {
    let localPath: String?
    let streamUrl: String?
    let title: String?
    let initialPositionMillis: Int64?
    let muted: Bool?
    let loop: Bool?
    let autoPlay: Bool?
    let allowPictureInPicture: Bool?
    let posterLabel: String?

    init(
        localPath: String? = nil,
        streamUrl: String? = nil,
        title: String? = nil,
        initialPositionMillis: Int64? = nil,
        muted: Bool? = nil,
        loop: Bool? = nil,
        autoPlay: Bool? = nil,
        allowPictureInPicture: Bool? = nil,
        posterLabel: String? = nil
    ) {
        self.localPath = localPath
        self.streamUrl = streamUrl
        self.title = title
        self.initialPositionMillis = initialPositionMillis
        self.muted = muted
        self.loop = loop
        self.autoPlay = autoPlay
        self.allowPictureInPicture = allowPictureInPicture
        self.posterLabel = posterLabel
    }
}

enum MobileVideoPlaybackState: String, Codable, Equatable {
    case idle
    case loading
    case ready
    case playing
    case paused
    case ended
    case error
}

enum MobileVideoErrorCode: String, Codable, Equatable, Error {
    case unsupported
    case network
    case decode
    case unavailable
    case failed

    var statusMessage: String {
        switch self {
        case .unsupported:
            return "This video format or source is unsupported."
        case .network:
            return "The video stream could not be reached."
        case .decode:
            return "This video could not be decoded."
        case .unavailable:
            return "This video is currently unavailable."
        case .failed:
            return "Video playback failed."
        }
    }
}

struct MobileVideoPlaybackEvent: Codable, Equatable {
    let state: MobileVideoPlaybackState
    let positionMillis: Int64
    let durationMillis: Int64
    let errorCode: MobileVideoErrorCode?
    let pictureInPicture: Bool
}

struct MobileValidatedVideoConfig: Equatable {
    let sourceKey: String
    let url: URL
    let isStream: Bool
    let title: String
    let posterLabel: String
    let initialPositionMillis: Int64
    let muted: Bool
    let loop: Bool
    let autoPlay: Bool
}

enum MobileVideoValidation {
    static let capability = "video/v1"
    static let playLocalOperation = "play-local"
    static let playStreamOperation = "play-stream"
    static let seekOperation = "seek"
    static let pictureInPictureOperation = "picture-in-picture"
    static let advertisedOperations = [playLocalOperation, playStreamOperation, seekOperation]

    static let maxLocalPathBytes = 512
    static let maxStreamURLBytes = 2048
    static let maxTitleBytes = 256
    static let maxPosterLabelBytes = 512
    static let maxPositionMillis = Int64(Int32.max)
    static let allowedLocalExtensions: Set<String> = [".mp4", ".webm", ".m4v"]

    static func validPlainText(_ value: String, maxBytes: Int) -> Bool {
        guard value.utf8.count <= maxBytes else { return false }
        return !value.unicodeScalars.contains { $0.properties.generalCategory == .control }
    }

    static func validLocalPathSyntax(_ value: String) -> Bool {
        guard !value.isEmpty, validPlainText(value, maxBytes: maxLocalPathBytes) else { return false }
        guard value.trimmingCharacters(in: .whitespacesAndNewlines) == value else { return false }
        guard !value.hasPrefix("/"), !value.hasSuffix("/"),
              !value.contains("//"), !value.contains(".."), !value.contains("\\"),
              !value.contains(":"), !value.contains("?"), !value.contains("#") else {
            return false
        }
        let segments = value.split(separator: "/", omittingEmptySubsequences: false)
        guard !segments.isEmpty else { return false }
        for segment in segments {
            let text = String(segment)
            guard !text.isEmpty, text != ".", text != "..",
                  text.trimmingCharacters(in: .whitespacesAndNewlines) == text else {
                return false
            }
        }
        let base = String(segments[segments.count - 1])
        guard let dot = base.lastIndex(of: "."), dot > base.startIndex else { return false }
        let ext = String(base[dot...]).lowercased()
        return allowedLocalExtensions.contains(ext)
    }

    static func resolveLocalFile(appDataDirectory: URL, localPath: String) -> Result<URL, MobileVideoErrorCode> {
        guard appDataDirectory.isFileURL, validLocalPathSyntax(localPath) else {
            return .failure(.unsupported)
        }
        guard let baseReal = realPath(of: appDataDirectory.path) else {
            return .failure(.unavailable)
        }
        var baseStat = stat()
        guard stat(baseReal, &baseStat) == 0, (baseStat.st_mode & S_IFMT) == S_IFDIR else {
            return .failure(.unavailable)
        }
        let basePrefix = baseReal.hasSuffix("/") ? baseReal : baseReal + "/"
        let segments = localPath.split(separator: "/", omittingEmptySubsequences: false)
        var current = baseReal
        for (index, segment) in segments.enumerated() {
            let candidate = (current as NSString).appendingPathComponent(String(segment))
            var linkStat = stat()
            if lstat(candidate, &linkStat) != 0 {
                return .failure(.unavailable)
            }
            let isSymlink = (linkStat.st_mode & S_IFMT) == S_IFLNK
            guard let resolved = realPath(of: candidate) else {
                return .failure(isSymlink ? .unsupported : .unavailable)
            }
            guard resolved.hasPrefix(basePrefix) else {
                return .failure(.unsupported)
            }
            var targetStat = stat()
            guard stat(resolved, &targetStat) == 0 else {
                return .failure(.unavailable)
            }
            if index < segments.count - 1 {
                guard (targetStat.st_mode & S_IFMT) == S_IFDIR else {
                    return .failure(.unavailable)
                }
            } else {
                guard (targetStat.st_mode & S_IFMT) == S_IFREG, access(resolved, R_OK) == 0 else {
                    return .failure(.unavailable)
                }
                return .success(URL(fileURLWithPath: resolved))
            }
            current = resolved
        }
        return .failure(.unavailable)
    }

    static func validateStreamURL(_ value: String) -> URL? {
        guard !value.isEmpty, validPlainText(value, maxBytes: maxStreamURLBytes) else { return nil }
        guard let schemeRange = value.range(of: "://"),
              value[..<schemeRange.lowerBound] == "https",
              !value.contains("\\") else { return nil }
        guard !value.unicodeScalars.contains(where: { $0.properties.isWhitespace }) else { return nil }

        let remainder = value[schemeRange.upperBound...]
        let authorityEnd = remainder.firstIndex { $0 == "/" || $0 == "?" || $0 == "#" } ?? remainder.endIndex
        let authority = String(remainder[..<authorityEnd])
        guard !authority.isEmpty, !authority.contains("@"), !authority.hasSuffix(":") else { return nil }
        guard validAuthorityPort(authority) else { return nil }

        guard let components = URLComponents(string: value),
              components.scheme == "https",
              components.user == nil,
              components.password == nil,
              components.percentEncodedUser == nil,
              components.percentEncodedPassword == nil,
              let host = components.host,
              !host.isEmpty,
              isValidHost(host) else {
            return nil
        }
        if let port = components.port, !(1...65535).contains(port) {
            return nil
        }
        guard let url = components.url, url.scheme == "https" else { return nil }
        return url
    }

    static func validatePlayer(_ player: MobileVideoPlayer, appDataDirectory: URL) -> Result<MobileValidatedVideoConfig, MobileVideoErrorCode> {
        let localPath = player.localPath ?? ""
        let streamUrl = player.streamUrl ?? ""
        let hasLocal = !localPath.isEmpty
        let hasStream = !streamUrl.isEmpty
        guard hasLocal != hasStream else {
            return .failure(.unsupported)
        }

        let title = player.title ?? ""
        if !title.isEmpty && (!validPlainText(title, maxBytes: maxTitleBytes) || title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) {
            return .failure(.unsupported)
        }
        let posterLabel = player.posterLabel ?? ""
        if !posterLabel.isEmpty && (!validPlainText(posterLabel, maxBytes: maxPosterLabelBytes) || posterLabel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) {
            return .failure(.unsupported)
        }
        let initial = player.initialPositionMillis ?? 0
        guard initial >= 0, initial <= maxPositionMillis else {
            return .failure(.unsupported)
        }

        let resolvedURL: URL
        let sourceKey: String
        if hasLocal {
            switch resolveLocalFile(appDataDirectory: appDataDirectory, localPath: localPath) {
            case .success(let fileURL):
                resolvedURL = fileURL
                sourceKey = "local:\(fileURL.path)"
            case .failure(let errorCode):
                return .failure(errorCode)
            }
        } else {
            guard let url = validateStreamURL(streamUrl) else {
                return .failure(.unsupported)
            }
            resolvedURL = url
            sourceKey = "stream:\(url.absoluteString)"
        }

        return .success(MobileValidatedVideoConfig(
            sourceKey: sourceKey,
            url: resolvedURL,
            isStream: hasStream,
            title: title,
            posterLabel: posterLabel,
            initialPositionMillis: initial,
            muted: player.muted ?? false,
            loop: player.loop ?? false,
            autoPlay: player.autoPlay ?? false
        ))
    }

    static func clampPosition(_ targetMillis: Int64, durationMillis: Int64) -> Int64 {
        if targetMillis < 0 { return 0 }
        var limit = maxPositionMillis
        if durationMillis > 0 && durationMillis < limit {
            limit = durationMillis
        }
        return min(targetMillis, limit)
    }

    static func mapErrorCode(domain: String, code: Int, isStream: Bool) -> MobileVideoErrorCode {
        if domain == NSURLErrorDomain {
            return isStream ? .network : .unavailable
        }
        if domain == NSCocoaErrorDomain {
            // NSFileReadNoSuchFileError (260), NSFileReadNoPermissionError (257), NSFileNoSuchFileError (4)
            if code == 260 || code == 257 || code == 4 {
                return .unavailable
            }
            return .failed
        }
        if domain == "AVFoundationErrorDomain" {
            switch code {
            case -11828, -11830, -11831, -11833, -11834, -11838, -11863:
                return .unsupported
            case -11821, -11829:
                return .decode
            case -11819, -11835:
                return .unavailable
            case -11850, -11852:
                return isStream ? .network : .unavailable
            default:
                return .failed
            }
        }
        return .failed
    }

    private static func validAuthorityPort(_ authority: String) -> Bool {
        if authority.hasPrefix("[") {
            guard let close = authority.firstIndex(of: "]") else { return false }
            let after = authority[authority.index(after: close)...]
            if after.isEmpty { return true }
            guard after.hasPrefix(":") else { return false }
            return validPortDigits(after.dropFirst())
        }
        guard let colon = authority.firstIndex(of: ":") else { return true }
        let portPart = authority[authority.index(after: colon)...]
        guard !portPart.contains(":") else { return false }
        return validPortDigits(portPart)
    }

    private static func validPortDigits(_ raw: Substring) -> Bool {
        guard !raw.isEmpty, raw.count <= 5, raw.allSatisfy({ $0 >= "0" && $0 <= "9" }) else { return false }
        guard let value = Int(raw) else { return false }
        return (1...65535).contains(value)
    }

    private static func isValidHost(_ host: String) -> Bool {
        guard !host.isEmpty else { return false }
        if host.hasPrefix("[") && host.hasSuffix("]") {
            let inner = String(host.dropFirst().dropLast())
            var v6 = in6_addr()
            return !inner.isEmpty && inner.withCString({ inet_pton(AF_INET6, $0, &v6) }) == 1
        }
        if isValidIPAddress(host) { return true }
        let trimmed = host.hasSuffix(".") ? String(host.dropLast()) : host
        guard !trimmed.isEmpty, trimmed.utf8.count <= 253 else { return false }
        let labels = trimmed.split(separator: ".", omittingEmptySubsequences: false)
        if labels.count > 1 {
            guard let last = labels.last, let first = last.unicodeScalars.first else { return false }
            if first.value >= 48 && first.value <= 57 { return false }
        }
        for label in labels {
            let scalars = Array(label.unicodeScalars)
            guard !scalars.isEmpty, scalars.count <= 63 else { return false }
            guard isASCIIAlphaNum(scalars[0]), isASCIIAlphaNum(scalars[scalars.count - 1]) else { return false }
            for scalar in scalars {
                guard isASCIIAlphaNum(scalar) || scalar == "-" else { return false }
            }
        }
        return true
    }

    private static func isASCIIAlphaNum(_ scalar: UnicodeScalar) -> Bool {
        let v = scalar.value
        return (v >= 48 && v <= 57) || (v >= 65 && v <= 90) || (v >= 97 && v <= 122)
    }

    private static func isValidIPAddress(_ host: String) -> Bool {
        var v4 = in_addr()
        if host.withCString({ inet_pton(AF_INET, $0, &v4) }) == 1 { return true }
        var v6 = in6_addr()
        return host.withCString({ inet_pton(AF_INET6, $0, &v6) }) == 1
    }

    private static func realPath(of path: String) -> String? {
        guard let resolved = path.withCString({ realpath($0, nil) }) else { return nil }
        defer { free(resolved) }
        return String(cString: resolved)
    }
}

protocol MobileVideoPlayerBackend: AnyObject {
    func load(url: URL, isStream: Bool, muted: Bool, token: Int)
    func play()
    func pause()
    func seek(toMillis millis: Int64)
    func setMuted(_ muted: Bool)
    func currentPositionMillis() -> Int64
    func teardown()
}

protocol MobileVideoAudioSessionControlling: AnyObject {
    func activatePlaybackSession() -> Bool
    func deactivatePlaybackSession()
}

final class MobileVideoPlaybackController {
    private let appDataDirectory: URL
    private let backend: MobileVideoPlayerBackend
    private let audioSession: MobileVideoAudioSessionControlling

    private(set) var state: MobileVideoPlaybackState = .idle
    private(set) var positionMillis: Int64 = 0
    private(set) var durationMillis: Int64 = 0
    private(set) var errorCode: MobileVideoErrorCode?
    private(set) var statusMessage = ""
    private(set) var title = ""
    private(set) var posterLabel = ""
    private(set) var muted = false
    private(set) var loop = false
    private(set) var visible = false
    private(set) var disposed = false
    private(set) var hasActiveAudioSession = false
    private(set) var generation = 0

    private var sourceKey = ""
    private var isStream = false
    private var modelMuted = false
    private var autoPlay = false
    private var autoPlayStarted = false
    private var prepared = false
    private var playRequested = false
    private var pausedExternallyFromPlaying = false
    private var pendingPositionMillis: Int64 = 0

    var onStateChange: ((MobileVideoPlaybackEvent, String) -> Void)?
    var onMetadataChange: ((String, String) -> Void)?
    var canPlayInForeground: (() -> Bool)?
    var shouldBeVisibleOnAttach: (() -> Bool)?

    private var isForegroundPlayable: Bool {
        visible && (canPlayInForeground?() ?? true)
    }

    init(
        appDataDirectory: URL,
        backend: MobileVideoPlayerBackend,
        audioSession: MobileVideoAudioSessionControlling
    ) {
        self.appDataDirectory = appDataDirectory
        self.backend = backend
        self.audioSession = audioSession
    }

    var accessibilityLabel: String {
        if !posterLabel.isEmpty { return posterLabel }
        if !title.isEmpty { return title }
        return "Video player"
    }

    func playbackEvent() -> MobileVideoPlaybackEvent {
        MobileVideoPlaybackEvent(
            state: state,
            positionMillis: positionMillis,
            durationMillis: durationMillis,
            errorCode: state == .error ? errorCode : nil,
            pictureInPicture: false
        )
    }

    func update(_ player: MobileVideoPlayer?) {
        guard !disposed else { return }
        guard let player else {
            resetPlayback()
            sourceKey = ""
            title = ""
            posterLabel = ""
            durationMillis = 0
            positionMillis = 0
            pendingPositionMillis = 0
            errorCode = nil
            statusMessage = ""
            state = .idle
            onMetadataChange?(title, accessibilityLabel)
            emitState()
            return
        }

        switch MobileVideoValidation.validatePlayer(player, appDataDirectory: appDataDirectory) {
        case .failure(let code):
            failConfig(code)
        case .success(let config):
            title = config.title
            posterLabel = config.posterLabel
            autoPlay = config.autoPlay
            onMetadataChange?(title, accessibilityLabel)

            if config.sourceKey == sourceKey && state != .error && state != .idle {
                if config.muted != modelMuted {
                    modelMuted = config.muted
                    setMuted(config.muted)
                }
                loop = config.loop
                return
            }

            resetPlayback()
            sourceKey = config.sourceKey
            isStream = config.isStream
            modelMuted = config.muted
            muted = config.muted
            loop = config.loop
            pendingPositionMillis = config.initialPositionMillis
            positionMillis = 0
            durationMillis = 0
            errorCode = nil
            statusMessage = ""
            state = .loading
            autoPlayStarted = false
            playRequested = false
            pausedExternallyFromPlaying = false
            let token = generation
            emitState()
            backend.load(url: config.url, isStream: config.isStream, muted: config.muted, token: token)
        }
    }

    func resume() {
        guard !disposed else { return }
        visible = true
        if prepared && autoPlay && !autoPlayStarted && isForegroundPlayable && state == .ready {
            autoPlayStarted = true
            play()
        }
    }

    func restoreVisibilityIfEligible() {
        guard !disposed, !visible else { return }
        guard shouldBeVisibleOnAttach?() == true else { return }
        visible = true
    }

    func suspend() {
        guard !disposed else { return }
        let wasVisible = visible
        visible = false
        pause(cancelAutoPlay: wasVisible)
    }

    func dispose() {
        guard !disposed else { return }
        disposed = true
        visible = false
        playRequested = false
        autoPlayStarted = false
        pausedExternallyFromPlaying = false
        generation += 1
        prepared = false
        backend.teardown()
        deactivateAudioSessionIfNeeded()
        sourceKey = ""
        errorCode = nil
        statusMessage = ""
        state = .idle
    }

    func play() {
        guard !disposed, isForegroundPlayable, state != .error, state != .idle, state != .playing else { return }
        guard prepared else {
            playRequested = true
            return
        }
        guard activateAudioSessionIfNeeded() else {
            playRequested = false
            return
        }
        playRequested = false
        pausedExternallyFromPlaying = false
        if state == .ended {
            backend.seek(toMillis: 0)
            positionMillis = 0
        }
        backend.play()
        state = .playing
        errorCode = nil
        emitState()
    }

    func pause(cancelAutoPlay: Bool = true) {
        playRequested = false
        if cancelAutoPlay && autoPlay {
            autoPlayStarted = true
        }
        pausedExternallyFromPlaying = false
        deactivateAudioSessionIfNeeded()
        guard !disposed else { return }
        let wasPlaying = state == .playing
        if wasPlaying {
            state = .paused
        }
        backend.pause()
        if prepared {
            positionMillis = MobileVideoValidation.clampPosition(
                backend.currentPositionMillis(),
                durationMillis: durationMillis
            )
        }
        pausedExternallyFromPlaying = false
        if wasPlaying {
            emitState()
        }
    }

    @discardableResult
    func seek(toMillis targetMillis: Int64) -> Int64 {
        guard !disposed, state != .error, state != .idle else {
            return positionMillis
        }
        pausedExternallyFromPlaying = false
        let clamped = MobileVideoValidation.clampPosition(targetMillis, durationMillis: durationMillis)
        positionMillis = clamped
        guard prepared else {
            pendingPositionMillis = clamped
            return clamped
        }
        backend.seek(toMillis: clamped)
        if state == .ended && (durationMillis == 0 || clamped < durationMillis) {
            state = .paused
        }
        emitState()
        return clamped
    }

    func setMuted(_ nextMuted: Bool) {
        guard !disposed else { return }
        muted = nextMuted
        if prepared {
            backend.setMuted(nextMuted)
        }
    }

    func handlePrepared(token: Int, durationMillis rawDuration: Int64) {
        guard !disposed, token == generation else { return }
        prepared = true
        durationMillis = rawDuration > 0 ? min(rawDuration, MobileVideoValidation.maxPositionMillis) : 0
        backend.setMuted(muted)
        let initial = MobileVideoValidation.clampPosition(pendingPositionMillis, durationMillis: durationMillis)
        pendingPositionMillis = 0
        positionMillis = initial
        if initial > 0 {
            backend.seek(toMillis: initial)
        }
        if state != .paused && state != .ended {
            state = .ready
        }
        errorCode = nil
        emitState()

        if playRequested || (autoPlay && isForegroundPlayable && !autoPlayStarted) {
            if autoPlay && isForegroundPlayable { autoPlayStarted = true }
            play()
        }
    }

    func handlePlaybackEnded(token: Int) {
        guard !disposed, token == generation, isForegroundPlayable else { return }
        guard state == .playing || (state == .paused && pausedExternallyFromPlaying) else { return }
        pausedExternallyFromPlaying = false
        state = .ended
        if loop {
            play()
            return
        }
        deactivateAudioSessionIfNeeded()
        if durationMillis > 0 {
            positionMillis = durationMillis
        }
        emitState()
    }

    func handlePlaybackError(token: Int, domain: String, code: Int) {
        guard !disposed, token == generation else { return }
        let mapped = MobileVideoValidation.mapErrorCode(domain: domain, code: code, isStream: isStream)
        failRuntime(token: token, code: mapped)
    }

    func handleExternalPlayStateChange(token: Int, playing: Bool, positionMillis rawPosition: Int64) {
        guard !disposed, token == generation, prepared, state != .error, state != .idle else { return }
        positionMillis = MobileVideoValidation.clampPosition(rawPosition, durationMillis: durationMillis)
        if playing {
            if !isForegroundPlayable {
                backend.pause()
                deactivateAudioSessionIfNeeded()
                return
            }
            pausedExternallyFromPlaying = false
            if state != .playing {
                guard activateAudioSessionIfNeeded() else {
                    backend.pause()
                    return
                }
                state = .playing
                errorCode = nil
                emitState()
            }
        } else if state == .playing {
            deactivateAudioSessionIfNeeded()
            state = .paused
            pausedExternallyFromPlaying = true
            emitState()
        }
    }

    func handleExternalMuteChange(token: Int, muted nextMuted: Bool) {
        guard !disposed, token == generation else { return }
        muted = nextMuted
    }

    func handleAudioInterruptionBegan() {
        guard !disposed else { return }
        pause()
    }

    func handleAudioRouteUnavailable() {
        guard !disposed else { return }
        pause()
    }

    func handleMediaServicesReset() {
        guard !disposed, !sourceKey.isEmpty, state != .idle, state != .error else { return }
        failRuntime(token: generation, code: .unavailable)
    }

    private func failConfig(_ code: MobileVideoErrorCode) {
        resetPlayback()
        sourceKey = ""
        title = ""
        posterLabel = ""
        durationMillis = 0
        positionMillis = 0
        pendingPositionMillis = 0
        state = .error
        errorCode = code
        statusMessage = code.statusMessage
        onMetadataChange?(title, accessibilityLabel)
        emitState()
    }

    private func failRuntime(token: Int, code: MobileVideoErrorCode) {
        guard !disposed, token == generation else { return }
        playRequested = false
        deactivateAudioSessionIfNeeded()
        generation += 1
        prepared = false
        backend.teardown()
        state = .error
        errorCode = code
        statusMessage = code.statusMessage
        emitState()
    }

    private func resetPlayback() {
        playRequested = false
        deactivateAudioSessionIfNeeded()
        generation += 1
        prepared = false
        backend.teardown()
    }

    private func activateAudioSessionIfNeeded() -> Bool {
        if hasActiveAudioSession { return true }
        guard audioSession.activatePlaybackSession() else { return false }
        hasActiveAudioSession = true
        return true
    }

    private func deactivateAudioSessionIfNeeded() {
        guard hasActiveAudioSession else { return }
        hasActiveAudioSession = false
        audioSession.deactivatePlaybackSession()
    }

    private func emitState() {
        guard !disposed else { return }
        onStateChange?(playbackEvent(), statusMessage)
    }
}

#if canImport(UIKit)
import UIKit
import AVFoundation
import AVKit

final class MobileAVAudioSessionController: MobileVideoAudioSessionControlling {
    func activatePlaybackSession() -> Bool {
        let session = AVAudioSession.sharedInstance()
        try? session.setCategory(.playback, mode: .moviePlayback, options: [])
        try? session.setActive(true, options: [])
        return true
    }

    func deactivatePlaybackSession() {
        let session = AVAudioSession.sharedInstance()
        try? session.setActive(false, options: .notifyOthersOnDeactivation)
    }
}

final class MobileAVPlayerBackend: NSObject, MobileVideoPlayerBackend {
    let playerViewController: AVPlayerViewController
    weak var controller: MobileVideoPlaybackController?

    private var player: AVPlayer?
    private var statusObservation: NSKeyValueObservation?
    private var timeControlObservation: NSKeyValueObservation?
    private var muteObservation: NSKeyValueObservation?
    private var notificationObservers: [NSObjectProtocol] = []

    override init() {
        let controller = AVPlayerViewController()
        controller.showsPlaybackControls = true
        controller.allowsPictureInPicturePlayback = false
        controller.updatesNowPlayingInfoCenter = false
        controller.videoGravity = .resizeAspect
        if #available(iOS 14.2, *) {
            controller.canStartPictureInPictureAutomaticallyFromInline = false
        }
        self.playerViewController = controller
        super.init()
    }

    deinit {
        clearObservers()
        let activePlayer = player
        let vc = playerViewController
        if Thread.isMainThread {
            activePlayer?.pause()
            activePlayer?.replaceCurrentItem(with: nil)
            vc.player = nil
        } else {
            DispatchQueue.main.async {
                activePlayer?.pause()
                activePlayer?.replaceCurrentItem(with: nil)
                vc.player = nil
            }
        }
    }

    func load(url: URL, isStream: Bool, muted: Bool, token: Int) {
        teardown()
        let item = AVPlayerItem(url: url)
        let avPlayer = AVPlayer(playerItem: item)
        avPlayer.isMuted = muted
        avPlayer.actionAtItemEnd = .pause
        avPlayer.preventsDisplaySleepDuringVideoPlayback = true
        player = avPlayer
        playerViewController.player = avPlayer

        statusObservation = item.observe(\.status, options: [.initial, .new]) { [weak self] observedItem, _ in
            Self.onMain {
                guard let self else { return }
                switch observedItem.status {
                case .readyToPlay:
                    self.controller?.handlePrepared(token: token, durationMillis: Self.millis(from: observedItem.duration))
                case .failed:
                    let nsError = observedItem.error as NSError?
                    self.controller?.handlePlaybackError(
                        token: token,
                        domain: nsError?.domain ?? "",
                        code: nsError?.code ?? -1
                    )
                case .unknown:
                    break
                @unknown default:
                    break
                }
            }
        }

        timeControlObservation = avPlayer.observe(\.timeControlStatus, options: [.new]) { [weak self] observedPlayer, _ in
            Self.onMain {
                guard let self else { return }
                let pos = Self.millis(from: observedPlayer.currentTime())
                switch observedPlayer.timeControlStatus {
                case .playing:
                    self.controller?.handleExternalPlayStateChange(token: token, playing: true, positionMillis: pos)
                case .paused:
                    self.controller?.handleExternalPlayStateChange(token: token, playing: false, positionMillis: pos)
                case .waitingToPlayAtSpecifiedRate:
                    break
                @unknown default:
                    break
                }
            }
        }

        muteObservation = avPlayer.observe(\.isMuted, options: [.new]) { [weak self] observedPlayer, _ in
            Self.onMain {
                self?.controller?.handleExternalMuteChange(token: token, muted: observedPlayer.isMuted)
            }
        }

        let center = NotificationCenter.default
        notificationObservers.append(
            center.addObserver(forName: .AVPlayerItemDidPlayToEndTime, object: item, queue: .main) { [weak self] _ in
                self?.controller?.handlePlaybackEnded(token: token)
            }
        )
        notificationObservers.append(
            center.addObserver(forName: .AVPlayerItemFailedToPlayToEndTime, object: item, queue: .main) { [weak self] note in
                let nsError = note.userInfo?[AVPlayerItemFailedToPlayToEndTimeErrorKey] as? NSError
                self?.controller?.handlePlaybackError(
                    token: token,
                    domain: nsError?.domain ?? "",
                    code: nsError?.code ?? -1
                )
            }
        )
        notificationObservers.append(
            center.addObserver(forName: AVAudioSession.interruptionNotification, object: nil, queue: .main) { [weak self] note in
                guard let raw = note.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt,
                      let type = AVAudioSession.InterruptionType(rawValue: raw),
                      type == .began else { return }
                self?.controller?.handleAudioInterruptionBegan()
            }
        )
        notificationObservers.append(
            center.addObserver(forName: AVAudioSession.routeChangeNotification, object: nil, queue: .main) { [weak self] note in
                guard let raw = note.userInfo?[AVAudioSessionRouteChangeReasonKey] as? UInt,
                      let reason = AVAudioSession.RouteChangeReason(rawValue: raw),
                      reason == .oldDeviceUnavailable else { return }
                self?.controller?.handleAudioRouteUnavailable()
            }
        )
        notificationObservers.append(
            center.addObserver(forName: AVAudioSession.mediaServicesWereResetNotification, object: nil, queue: .main) { [weak self] _ in
                self?.controller?.handleMediaServicesReset()
            }
        )
    }

    func play() {
        player?.play()
    }

    func pause() {
        player?.pause()
    }

    func seek(toMillis millis: Int64) {
        let clamped = MobileVideoValidation.clampPosition(millis, durationMillis: 0)
        let target = CMTime(value: clamped, timescale: 1000)
        player?.seek(to: target, toleranceBefore: .zero, toleranceAfter: .zero)
    }

    func setMuted(_ muted: Bool) {
        player?.isMuted = muted
    }

    func currentPositionMillis() -> Int64 {
        guard let player else { return 0 }
        return Self.millis(from: player.currentTime())
    }

    func teardown() {
        clearObservers()
        player?.pause()
        player?.replaceCurrentItem(with: nil)
        player = nil
        playerViewController.player = nil
    }

    private func clearObservers() {
        statusObservation?.invalidate()
        statusObservation = nil
        timeControlObservation?.invalidate()
        timeControlObservation = nil
        muteObservation?.invalidate()
        muteObservation = nil
        for observer in notificationObservers {
            NotificationCenter.default.removeObserver(observer)
        }
        notificationObservers.removeAll()
    }

    private static func millis(from time: CMTime) -> Int64 {
        guard time.isValid, !time.isIndefinite else { return 0 }
        let seconds = time.seconds
        guard seconds.isFinite, seconds > 0 else { return 0 }
        let maxSeconds = Double(MobileVideoValidation.maxPositionMillis) / 1000.0
        let bounded = min(seconds, maxSeconds)
        return MobileVideoValidation.clampPosition(Int64((bounded * 1000.0).rounded()), durationMillis: 0)
    }

    private static func onMain(_ work: @escaping () -> Void) {
        if Thread.isMainThread { work() }
        else { DispatchQueue.main.async(execute: work) }
    }
}

final class MobileVideoPlayerView: UIStackView, AVPlayerViewControllerDelegate {
    let titleLabel = UILabel()
    let playerContainer = UIView()
    let statusLabel = UILabel()
    let avBackend: MobileAVPlayerBackend
    let playbackController: MobileVideoPlaybackController
    private(set) var isPresentingFullScreen = false

    var playerViewController: AVPlayerViewController { avBackend.playerViewController }

    init(
        appDataDirectory: URL,
        audioSession: MobileVideoAudioSessionControlling = MobileAVAudioSessionController(),
        playbackBackend: MobileVideoPlayerBackend? = nil
    ) {
        let backend = MobileAVPlayerBackend()
        self.avBackend = backend
        self.playbackController = MobileVideoPlaybackController(
            appDataDirectory: appDataDirectory,
            backend: playbackBackend ?? backend,
            audioSession: audioSession
        )
        super.init(frame: .zero)
        backend.controller = playbackController
        backend.playerViewController.delegate = self

        axis = .vertical
        spacing = 8
        accessibilityIdentifier = "native.video.root"
        isHidden = true

        titleLabel.font = .preferredFont(forTextStyle: .headline)
        titleLabel.adjustsFontForContentSizeCategory = true
        titleLabel.numberOfLines = 0
        titleLabel.accessibilityIdentifier = "native.video.title"
        titleLabel.accessibilityTraits.insert(.header)
        titleLabel.isHidden = true
        addArrangedSubview(titleLabel)

        playerContainer.backgroundColor = .secondarySystemBackground
        playerContainer.layer.cornerRadius = 10
        playerContainer.clipsToBounds = true
        playerContainer.translatesAutoresizingMaskIntoConstraints = false
        playerContainer.accessibilityIdentifier = "native.video.surface"
        playerContainer.accessibilityLabel = "Video player"
        let aspect = playerContainer.heightAnchor.constraint(equalTo: playerContainer.widthAnchor, multiplier: 9.0 / 16.0)
        aspect.priority = UILayoutPriority(999)
        let minHeight = playerContainer.heightAnchor.constraint(greaterThanOrEqualToConstant: 220)
        minHeight.priority = UILayoutPriority(998)
        NSLayoutConstraint.activate([aspect, minHeight])
        addArrangedSubview(playerContainer)

        statusLabel.font = .preferredFont(forTextStyle: .footnote)
        statusLabel.adjustsFontForContentSizeCategory = true
        statusLabel.numberOfLines = 0
        statusLabel.textColor = .secondaryLabel
        statusLabel.accessibilityIdentifier = "native.video.status"
        statusLabel.isHidden = true
        addArrangedSubview(statusLabel)

        playbackController.onMetadataChange = { [weak self] title, label in
            self?.applyMetadata(title: title, accessibilityLabel: label)
        }
        playbackController.onStateChange = { [weak self] event, message in
            self?.applyState(event: event, message: message)
        }
    }

    required init(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    deinit {
        let controller = playbackController
        let vc = avBackend.playerViewController
        if Thread.isMainThread {
            vc.delegate = nil
            controller.dispose()
        } else {
            DispatchQueue.main.async {
                vc.delegate = nil
                controller.dispose()
            }
        }
    }

    func attach(to parent: UIViewController) {
        let vc = playerViewController
        if vc.parent === parent, vc.view.superview === playerContainer {
            return
        }
        detachFromParent()
        parent.addChild(vc)
        vc.view.translatesAutoresizingMaskIntoConstraints = false
        vc.view.accessibilityLabel = playbackController.accessibilityLabel
        playerContainer.addSubview(vc.view)
        NSLayoutConstraint.activate([
            vc.view.topAnchor.constraint(equalTo: playerContainer.topAnchor),
            vc.view.bottomAnchor.constraint(equalTo: playerContainer.bottomAnchor),
            vc.view.leadingAnchor.constraint(equalTo: playerContainer.leadingAnchor),
            vc.view.trailingAnchor.constraint(equalTo: playerContainer.trailingAnchor),
        ])
        vc.didMove(toParent: parent)
    }

    func detachFromParent() {
        let vc = playerViewController
        if vc.parent != nil {
            vc.willMove(toParent: nil)
            vc.view.removeFromSuperview()
            vc.removeFromParent()
        } else if vc.view.superview != nil {
            vc.view.removeFromSuperview()
        }
    }

    func shouldPreservePlayback(forPresenting viewController: UIViewController) -> Bool {
        isPresentingFullScreen || viewController === playerViewController || viewController is AVPlayerViewController
    }

    func setForegroundPlayCheck(_ check: @escaping () -> Bool) {
        playbackController.canPlayInForeground = check
    }

    func setVisibilityCheck(_ check: @escaping () -> Bool) {
        playbackController.shouldBeVisibleOnAttach = check
    }

    func update(_ model: MobileVideoPlayer?) {
        isHidden = model == nil
        playbackController.update(model)
    }

    func pause() {
        playbackController.pause()
    }

    func resume() {
        playbackController.resume()
    }

    func suspend() {
        playbackController.suspend()
    }

    func dispose() {
        isPresentingFullScreen = false
        playerViewController.delegate = nil
        playbackController.dispose()
        detachFromParent()
    }

    override func willMove(toWindow newWindow: UIWindow?) {
        super.willMove(toWindow: newWindow)
        if newWindow == nil && !isPresentingFullScreen {
            playbackController.suspend()
        }
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window != nil && !isPresentingFullScreen {
            playbackController.restoreVisibilityIfEligible()
        }
    }

    func setFullScreenPresentation(_ active: Bool) {
        isPresentingFullScreen = active
    }

    func playerViewController(
        _ playerViewController: AVPlayerViewController,
        willBeginFullScreenPresentationWithAnimationCoordinator coordinator: UIViewControllerTransitionCoordinator
    ) {
        setFullScreenPresentation(true)
    }

    func playerViewController(
        _ playerViewController: AVPlayerViewController,
        willEndFullScreenPresentationWithAnimationCoordinator coordinator: UIViewControllerTransitionCoordinator
    ) {
        coordinator.animate(alongsideTransition: nil) { [weak self] context in
            if !context.isCancelled {
                self?.setFullScreenPresentation(false)
            }
        }
    }

    private func applyMetadata(title: String, accessibilityLabel: String) {
        titleLabel.text = title
        titleLabel.isHidden = title.isEmpty
        playerContainer.accessibilityLabel = accessibilityLabel
        playerViewController.view.accessibilityLabel = accessibilityLabel
    }

    private func applyState(event: MobileVideoPlaybackEvent, message: String) {
        let isError = event.state == .error
        playerContainer.isHidden = isError || event.state == .idle
        statusLabel.text = message
        statusLabel.isHidden = message.isEmpty
        if isError && !message.isEmpty {
            UIAccessibility.post(notification: .announcement, argument: message)
        }
    }
}
#endif
