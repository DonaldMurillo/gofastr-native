import Foundation

struct MobileSpeechRequest: Codable {
    enum Operation: String, Codable {
        case speak, recognize
        case recognitionStatus = "recognition-status"
        case synthesisStatus = "synthesis-status"
    }
    enum Policy: String, Codable { case `default`, preferOnDevice, requireOnDevice }

    let operation: Operation
    var text: String?
    var language: String?
    var policy: Policy?
    var isStatus: Bool { operation == .recognitionStatus || operation == .synthesisStatus }

    func validate() throws {
        if let language, !language.isEmpty {
            guard language.utf8.count <= 64,
                  language.range(of: #"^[A-Za-z]{1,8}(?:-[A-Za-z0-9]{1,8})*\z"#, options: .regularExpression) != nil else {
                throw MobileServiceFailure.invalid
            }
        }
        switch operation {
        case .speak:
            guard let text, Self.validText(text) else { throw MobileServiceFailure.invalid }
        case .recognize:
            guard (text ?? "").isEmpty else { throw MobileServiceFailure.invalid }
        case .recognitionStatus, .synthesisStatus:
            guard (text ?? "").isEmpty, policy == nil else { throw MobileServiceFailure.invalid }
            return
        }
        guard policy != nil else { throw MobileServiceFailure.unsupported }
    }

    static func validText(_ text: String) -> Bool {
        guard text.utf8.count <= 4000, !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return false }
        return !text.unicodeScalars.contains { scalar in
            scalar != "\n" && scalar != "\t" && ((0...31).contains(scalar.value) || (127...159).contains(scalar.value))
        }
    }
}

struct MobileSpeechCapabilities {
    let recognitionConfigured: Bool

    init(microphonePurpose: String?, recognitionPurpose: String?) {
        recognitionConfigured = [microphonePurpose, recognitionPurpose].allSatisfy {
            $0?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false
        }
    }

    var facts: [String: String] {
        ["speech-policy/v1": "available", "text-to-speech/v1": "available",
         "speech-recognition/v1": recognitionConfigured ? "available" : "unavailable"]
    }
}

enum MobileSpeechPermission: CaseIterable {
    case microphone, speech

    var name: String {
        switch self {
        case .microphone: return "Microphone"
        case .speech: return "Speech recognition"
        }
    }
}

struct MobileSpeechStatus: Codable {
    enum Availability: String, Codable { case available, unavailable, unknown }
    let provider: String
    let configured: Bool
    var microphone = MobileSpeechAuthorization.notRequired
    var recognition = MobileSpeechAuthorization.notRequired
    let providerAvailable: Bool
    let language: Availability
    let onDevice: Availability
    let supportedLanguages: [String]
    var installedOnDeviceLanguages: [String] = []
}

enum MobileSpeechAuthorization: String, Codable { case undetermined, denied, granted, notRequired }
enum MobileSpeechEvent {
    case spoke, cancelled, failed, unsupported
    case partial(String)
    case recognized(String)
}

// Called on the main thread. Provider events and authorization callbacks return on it.
protocol MobileSpeechProviding: AnyObject {
    func authorization(for permission: MobileSpeechPermission) -> MobileSpeechAuthorization
    func requestAuthorization(for permission: MobileSpeechPermission, completion: @escaping (MobileSpeechAuthorization) -> Void)
    func supportsOnDevice(_ request: MobileSpeechRequest) -> Bool
    func start(_ request: MobileSpeechRequest, onDevice: Bool, event: @escaping (MobileSpeechEvent) -> Void) throws
    func endInput()
    func stop()
}

// One shot. A system permission prompt can temporarily deactivate the app.
// Authorization may continue when active again, but audio never resumes.
final class MobileSpeechSession {
    enum Phase { case idle, authorizing, speaking, listening, processing, finished }

    private let request: MobileSpeechRequest
    private let provider: MobileSpeechProviding
    private let isActive: () -> Bool
    private let update: (Phase) -> Void
    private let onPartial: ((String) -> Void)?
    private let silenceSeconds: TimeInterval
    private var completion: ((MobileServiceResult) -> Void)?
    private var pendingPermission: MobileSpeechPermission?
    private var deadline: DispatchWorkItem?
    private var silence: DispatchWorkItem?
    private var lastPartial: String?
    private(set) var phase = Phase.idle
    private(set) var onDevice = false

    init(_ request: MobileSpeechRequest, provider: MobileSpeechProviding, isActive: @escaping () -> Bool,
         silenceSeconds: TimeInterval = 2,
         onPartial: ((String) -> Void)? = nil,
         update: @escaping (Phase) -> Void, completion: @escaping (MobileServiceResult) -> Void) {
        self.request = request
        self.provider = provider
        self.isActive = isActive
        self.silenceSeconds = silenceSeconds
        self.onPartial = onPartial
        self.update = update
        self.completion = completion
    }

    func begin() {
        guard phase == .idle else { return }
        guard request.policy != nil else {
            finish(MobileServiceResult(status: "unsupported", message: "Choose a speech processing policy."))
            return
        }
        guard isActive() else { cancel(); return }
        if request.operation == .speak { start(); return }
        transition(.authorizing)
        resumeAuthorization()
    }

    func resumeAuthorization() {
        guard phase == .authorizing, pendingPermission == nil, isActive() else { return }
        let permissions = MobileSpeechPermission.allCases
        if let denied = permissions.first(where: { provider.authorization(for: $0) == .denied }) {
            deny(denied)
            return
        }
        guard let permission = permissions.first(where: { provider.authorization(for: $0) != .granted }) else {
            start()
            return
        }
        pendingPermission = permission
        provider.requestAuthorization(for: permission) { [weak self] authorization in
            guard let self, self.phase == .authorizing, self.pendingPermission == permission else { return }
            self.pendingPermission = nil
            if authorization == .granted { self.resumeAuthorization() }
            else { self.deny(permission) }
        }
    }

    func deactivate() {
        switch phase {
        case .speaking, .listening, .processing: cancel()
        default: break
        }
    }

    func background() {
        finish(MobileServiceResult(status: "cancelled", message: "Speech stopped when the app left the foreground."))
    }

    func cancel() {
        finish(MobileServiceResult(status: "cancelled", message: "Speech cancelled."))
    }

    func endInput() {
        guard phase == .listening else { return }
        transition(.processing)
        silence?.cancel()
        lastPartial = nil
        setDeadline(seconds: 5) { [weak self] in self?.timedOut() }
        provider.endInput()
    }

    private func start() {
        if request.policy == .preferOnDevice || request.policy == .requireOnDevice {
            onDevice = provider.supportsOnDevice(request)
            if !onDevice && request.policy == .requireOnDevice {
                unsupported()
                return
            }
        }
        let speaking = request.operation == .speak
        transition(speaking ? .speaking : .listening)
        do {
            try provider.start(request, onDevice: onDevice) { [weak self] value in self?.receive(value) }
        } catch MobileServiceFailure.unsupported {
            unsupported()
        } catch {
            finish(MobileServiceResult(status: "failed", message: "The speech provider could not start."))
        }
        switch phase {
        case .speaking: setDeadline(seconds: 300) { [weak self] in self?.timedOut() }
        case .listening: setDeadline(seconds: 30) { [weak self] in self?.endInput() }
        default: break
        }
    }

    private func receive(_ event: MobileSpeechEvent) {
        guard phase == .speaking || phase == .listening || phase == .processing else { return }
        guard isActive() else { cancel(); return }
        switch event {
        case .spoke:
            guard phase == .speaking else { return }
            finish(MobileServiceResult(status: "completed"))
        case .recognized(let text):
            guard phase != .speaking else { return }
            if MobileSpeechRequest.validText(text) { finish(MobileServiceResult(status: "completed", transcript: text)) }
            else { finish(MobileServiceResult(status: "failed", message: "No usable transcript was returned.")) }
        case .partial(let text):
            guard phase == .listening, MobileSpeechRequest.validText(text), text != lastPartial else { return }
            lastPartial = text
            onPartial?(text)
            silence?.cancel()
            let work = DispatchWorkItem { [weak self] in self?.endInput() }
            silence = work
            DispatchQueue.main.asyncAfter(deadline: .now() + silenceSeconds, execute: work)
        case .cancelled: cancel()
        case .unsupported: unsupported()
        case .failed: finish(MobileServiceResult(status: "failed", message: "The speech provider could not complete."))
        }
    }

    private func unsupported() {
        finish(MobileServiceResult(status: "unsupported", message: "No speech provider is available for this language."))
    }

    private func deny(_ permission: MobileSpeechPermission) {
        finish(MobileServiceResult(status: "denied", message: "\(permission.name) access was denied.", permission: "denied"))
    }

    private func timedOut() {
        finish(MobileServiceResult(status: "failed", message: "The speech operation timed out."))
    }

    private func setDeadline(seconds: Int, action: @escaping () -> Void) {
        deadline?.cancel()
        let work = DispatchWorkItem(block: action)
        deadline = work
        DispatchQueue.main.asyncAfter(deadline: .now() + .seconds(seconds), execute: work)
    }

    private func transition(_ next: Phase) {
        phase = next
        update(next)
    }

    private func finish(_ result: MobileServiceResult) {
        guard let completion else { return }
        self.completion = nil
        transition(.finished)
        pendingPermission = nil
        lastPartial = nil
        deadline?.cancel()
        deadline = nil
        silence?.cancel()
        silence = nil
        provider.stop()
        completion(result)
    }
}
