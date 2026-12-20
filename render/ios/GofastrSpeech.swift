import UIKit
import AVFoundation
import Speech

final class GofastrSpeechProvider: NSObject, MobileSpeechProviding, AVSpeechSynthesizerDelegate {
    private var synthesizer: AVSpeechSynthesizer?
    private var event: ((MobileSpeechEvent) -> Void)?
    private var recognizer: SFSpeechRecognizer?
    private var recognitionTask: SFSpeechRecognitionTask?
    private var audioInput: SpeechAudioInput?
    private var engine: AVAudioEngine?
    private var previousSession: (AVAudioSession.Category, AVAudioSession.Mode, AVAudioSession.CategoryOptions)?
    private var sessionActive = false

    func authorization(for permission: MobileSpeechPermission) -> MobileSpeechAuthorization {
        switch permission {
        case .microphone:
            if #available(iOS 17, *) {
                switch AVAudioApplication.shared.recordPermission {
                case .undetermined: return .undetermined
                case .granted: return .granted
                default: return .denied
                }
            }
            switch AVAudioSession.sharedInstance().recordPermission {
            case .undetermined: return .undetermined
            case .granted: return .granted
            default: return .denied
            }
        case .speech: return Self.authorization(SFSpeechRecognizer.authorizationStatus())
        }
    }

    func requestAuthorization(for permission: MobileSpeechPermission, completion: @escaping (MobileSpeechAuthorization) -> Void) {
        switch permission {
        case .microphone:
            let reply: (Bool) -> Void = { granted in DispatchQueue.main.async { completion(granted ? .granted : .denied) } }
            if #available(iOS 17, *) { AVAudioApplication.requestRecordPermission(completionHandler: reply) }
            else { AVAudioSession.sharedInstance().requestRecordPermission(reply) }
        case .speech:
            SFSpeechRecognizer.requestAuthorization { status in
                DispatchQueue.main.async { completion(Self.authorization(status)) }
            }
        }
    }

    private func recognizer(for language: String?, strict: Bool) -> SFSpeechRecognizer? {
        guard let language, !language.isEmpty else { return SFSpeechRecognizer() }
        let requested = Locale(identifier: language)
        guard let candidate = SFSpeechRecognizer(locale: requested),
              candidate.locale.language.isEquivalent(to: requested.language) else { return nil }
        if strict, let region = requested.region, candidate.locale.region != region { return nil }
        return candidate
    }

    private func localVoice(for language: String?) -> AVSpeechSynthesisVoice? {
        let tag = language.flatMap { $0.isEmpty ? nil : $0 } ?? AVSpeechSynthesisVoice.currentLanguageCode()
        guard let voice = AVSpeechSynthesisVoice(identifier: AVSpeechSynthesisVoiceIdentifierAlex),
              voice.language.caseInsensitiveCompare(tag) == .orderedSame else { return nil }
        return voice
    }

    func supportsOnDevice(_ request: MobileSpeechRequest) -> Bool {
        if request.operation == .speak { return localVoice(for: request.language) != nil }
        guard let candidate = recognizer(for: request.language, strict: true) else { return false }
        return candidate.isAvailable && candidate.supportsOnDeviceRecognition
    }

    func status(_ request: MobileSpeechRequest, configuration: MobileSpeechCapabilities) -> MobileSpeechStatus {
        let language = request.language.flatMap { $0.isEmpty ? nil : $0 }
        if request.operation == .synthesisStatus {
            let voices = AVSpeechSynthesisVoice.speechVoices()
            let voice = AVSpeechSynthesisVoice(language: language)
            let local = localVoice(for: language)
            let languages = Set(voices.map(\.language))
            return MobileSpeechStatus(provider: "AVSpeechSynthesizer", configured: true,
                providerAvailable: !voices.isEmpty, language: voice == nil ? .unavailable : .available,
                onDevice: local != nil ? .available : (voice == nil ? .unavailable : .unknown),
                supportedLanguages: Array(languages.sorted().prefix(512)),
                installedOnDeviceLanguages: local.map { [$0.language] } ?? [])
        }
        let candidate = recognizer(for: language, strict: true)
        let languages = Set(SFSpeechRecognizer.supportedLocales().map { $0.identifier(.bcp47) })
        return MobileSpeechStatus(provider: "SFSpeechRecognizer", configured: configuration.recognitionConfigured,
            microphone: authorization(for: .microphone), recognition: authorization(for: .speech),
            providerAvailable: candidate?.isAvailable == true, language: candidate == nil ? .unavailable : .available,
            onDevice: candidate?.isAvailable == true && candidate?.supportsOnDeviceRecognition == true ? .available : .unavailable,
            supportedLanguages: Array(languages.sorted().prefix(512)))
    }

    func start(_ request: MobileSpeechRequest, onDevice: Bool, event: @escaping (MobileSpeechEvent) -> Void) throws {
        guard request.policy != .requireOnDevice || onDevice else { throw MobileServiceFailure.unsupported }
        let language = request.language.flatMap { $0.isEmpty ? nil : $0 }
        switch request.operation {
        case .speak:
            let utterance = AVSpeechUtterance(string: request.text ?? "")
            if onDevice {
                guard let voice = localVoice(for: language) else { throw MobileServiceFailure.unsupported }
                utterance.voice = voice
            } else if let language {
                guard let voice = AVSpeechSynthesisVoice(language: language) else { throw MobileServiceFailure.unsupported }
                utterance.voice = voice
            }
            let synthesizer = AVSpeechSynthesizer()
            synthesizer.usesApplicationAudioSession = false
            synthesizer.delegate = self
            self.event = event
            self.synthesizer = synthesizer
            synthesizer.speak(utterance)
        case .recognize:
            guard let recognizer = recognizer(for: language, strict: onDevice), recognizer.isAvailable,
                  !onDevice || recognizer.supportsOnDeviceRecognition else { throw MobileServiceFailure.unsupported }
            self.recognizer = recognizer
            try startRecognition(recognizer, onDevice: onDevice, event: event)
        case .recognitionStatus, .synthesisStatus: throw MobileServiceFailure.invalid
        }
    }

    func endInput() {
        if let engine {
            engine.stop()
            engine.inputNode.removeTap(onBus: 0)
            self.engine = nil
        }
        audioInput?.end()
        audioInput = nil
        if let previousSession {
            let session = AVAudioSession.sharedInstance()
            if sessionActive { try? session.setActive(false, options: .notifyOthersOnDeactivation) }
            try? session.setCategory(previousSession.0, mode: previousSession.1, options: previousSession.2)
            self.previousSession = nil
        }
        sessionActive = false
    }

    func stop() {
        event = nil
        synthesizer?.delegate = nil
        synthesizer?.stopSpeaking(at: .immediate)
        synthesizer = nil
        endInput()
        recognitionTask?.cancel()
        recognitionTask = nil
        recognizer = nil
    }

    func speechSynthesizer(_ synthesizer: AVSpeechSynthesizer, didFinish utterance: AVSpeechUtterance) {
        deliver(.spoke, from: synthesizer)
    }

    func speechSynthesizer(_ synthesizer: AVSpeechSynthesizer, didCancel utterance: AVSpeechUtterance) {
        deliver(.cancelled, from: synthesizer)
    }

    private func deliver(_ value: MobileSpeechEvent, from synthesizer: AVSpeechSynthesizer) {
        DispatchQueue.main.async { [weak self] in
            guard let self, self.synthesizer === synthesizer else { return }
            self.event?(value)
        }
    }

    private static func authorization(_ status: SFSpeechRecognizerAuthorizationStatus) -> MobileSpeechAuthorization {
        switch status {
        case .notDetermined: return .undetermined
        case .authorized: return .granted
        default: return .denied
        }
    }

    static func recognitionRequest(onDevice: Bool) -> SFSpeechAudioBufferRecognitionRequest {
        let request = SFSpeechAudioBufferRecognitionRequest()
        request.requiresOnDeviceRecognition = onDevice
        request.taskHint = .dictation
        request.shouldReportPartialResults = true
        return request
    }

    private func startRecognition(_ recognizer: SFSpeechRecognizer, onDevice: Bool, event: @escaping (MobileSpeechEvent) -> Void) throws {
        let session = AVAudioSession.sharedInstance()
        previousSession = (session.category, session.mode, session.categoryOptions)
        try session.setCategory(.record, mode: .measurement)
        try session.setActive(true)
        sessionActive = true
        let engine = AVAudioEngine()
        let node = engine.inputNode
        let format = node.outputFormat(forBus: 0)
        guard format.sampleRate > 0, format.channelCount > 0 else { throw MobileServiceFailure.unsupported }

        let request = Self.recognitionRequest(onDevice: onDevice)
        let input = SpeechAudioInput(request)
        audioInput = input
        recognitionTask = recognizer.recognitionTask(with: request) { result, error in
            let value: MobileSpeechEvent
            if let result, result.isFinal { value = .recognized(result.bestTranscription.formattedString) }
            else if let error = error as NSError? {
                value = onDevice && error.domain == "kLSRErrorDomain" && error.code == 102 ? .unsupported : .failed
            }
            else if let result { value = .partial(result.bestTranscription.formattedString) }
            else { return }
            DispatchQueue.main.async { event(value) }
        }
        node.installTap(onBus: 0, bufferSize: 1024, format: format) { buffer, _ in input.append(buffer) }
        self.engine = engine
        engine.prepare()
        try engine.start()
    }
}

// The audio callback can be in flight as the main thread stops capture.
// End the request once and reject subsequent buffers.
private final class SpeechAudioInput {
    private let lock = NSLock()
    private var request: SFSpeechAudioBufferRecognitionRequest?

    init(_ request: SFSpeechAudioBufferRecognitionRequest) { self.request = request }

    func append(_ buffer: AVAudioPCMBuffer) {
        lock.withLock { request?.append(buffer) }
    }

    func end() {
        lock.withLock {
            request?.endAudio()
            request = nil
        }
    }
}

final class MobileSpeechController: UIViewController {
    private let request: MobileSpeechRequest
    private let respond: (MobileServiceResult) -> Void
    private weak var scene: UIWindowScene?
    private let status = UILabel()
    private var doneButton: UIBarButtonItem?
    private var observers: [NSObjectProtocol] = []
    private lazy var session = MobileSpeechSession(request, provider: GofastrSpeechProvider(), isActive: { [weak self] in
        guard let self, self.viewIfLoaded?.window != nil else { return false }
        return Self.isActive(self.scene)
    }, update: { [weak self] phase in self?.update(phase) }, completion: { [weak self] result in
        guard let self else { return }
        self.stopObserving()
        self.respond(result)
    })

    init(_ request: MobileSpeechRequest, scene: UIWindowScene?, respond: @escaping (MobileServiceResult) -> Void) {
        self.request = request
        self.scene = scene
        self.respond = respond
        super.init(nibName: nil, bundle: nil)
        observeLifecycle()
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }
    deinit { observers.forEach(NotificationCenter.default.removeObserver) }

    static func isActive(_ scene: UIWindowScene?) -> Bool {
        scene.map { $0.activationState == .foregroundActive } ?? (UIApplication.shared.applicationState == .active)
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = request.operation == .speak ? "Text to speech" : "Dictation"
        view.backgroundColor = .systemBackground
        navigationItem.leftBarButtonItem = UIBarButtonItem(title: "Cancel", primaryAction: UIAction { [weak self] _ in self?.cancel() })
        navigationItem.leftBarButtonItem?.accessibilityIdentifier = "native.speech.cancel"
        if request.operation == .recognize {
            let done = UIBarButtonItem(title: "Done", primaryAction: UIAction { [weak self] _ in self?.session.endInput() })
            done.accessibilityIdentifier = "native.speech.done"
            navigationItem.rightBarButtonItem = done
            doneButton = done
        }
        status.font = .preferredFont(forTextStyle: .body)
        status.adjustsFontForContentSizeCategory = true
        status.numberOfLines = 0
        status.accessibilityIdentifier = "native.speech.status"
        let scroll = UIScrollView()
        scroll.translatesAutoresizingMaskIntoConstraints = false
        status.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(scroll)
        scroll.addSubview(status)
        NSLayoutConstraint.activate([
            scroll.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor),
            scroll.bottomAnchor.constraint(equalTo: view.safeAreaLayoutGuide.bottomAnchor),
            scroll.leadingAnchor.constraint(equalTo: view.layoutMarginsGuide.leadingAnchor),
            scroll.trailingAnchor.constraint(equalTo: view.layoutMarginsGuide.trailingAnchor),
            status.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor, constant: 16),
            status.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor, constant: -16),
            status.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor),
            status.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor),
            status.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor)
        ])
        update(.idle)
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        session.begin()
    }

    func cancel() { session.cancel() }

    private func update(_ phase: MobileSpeechSession.Phase) {
        doneButton?.isEnabled = phase == .listening
        switch phase {
        case .idle: status.text = "Preparing speech…"
        case .authorizing: status.text = "Checking microphone and speech recognition access…"
        case .speaking: status.text = "Speaking…"
        case .listening: status.text = session.onDevice ? "Listening on device for one utterance." : "Listening for one utterance. Apple’s speech service may process audio online."
        case .processing: status.text = "Transcribing…"
        case .finished:
            status.text = nil
            navigationItem.leftBarButtonItem?.isEnabled = false
        }
    }

    private func observeLifecycle() {
        let center = NotificationCenter.default
        let foreground = scene == nil ? UIApplication.didBecomeActiveNotification : UIScene.didActivateNotification
        let deactivate = scene == nil ? UIApplication.willResignActiveNotification : UIScene.willDeactivateNotification
        let background = scene == nil ? UIApplication.didEnterBackgroundNotification : UIScene.didEnterBackgroundNotification
        observers.append(center.addObserver(forName: foreground, object: scene, queue: .main) { [weak self] _ in
            self?.session.resumeAuthorization()
        })
        observers.append(center.addObserver(forName: deactivate, object: scene, queue: .main) { [weak self] _ in
            self?.session.deactivate()
        })
        observers.append(center.addObserver(forName: background, object: scene, queue: .main) { [weak self] _ in
            self?.session.background()
        })
        if let scene {
            observers.append(center.addObserver(forName: UIScene.didDisconnectNotification, object: scene, queue: .main) { [weak self] _ in
                self?.session.background()
            })
        }
        observers.append(center.addObserver(forName: AVAudioSession.interruptionNotification, object: nil, queue: .main) { [weak self] notification in
            guard let raw = notification.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt,
                  AVAudioSession.InterruptionType(rawValue: raw) == .began else { return }
            self?.session.deactivate()
        })
    }

    private func stopObserving() {
        observers.forEach(NotificationCenter.default.removeObserver)
        observers.removeAll()
    }
}

/// Runs speech-to-text recognition inline without presenting a modal screen,
/// forwarding live partial updates and the final transcript directly to the
/// active composer bar.
final class MobileInlineDictation {
    static var isRecognitionConfigured: Bool {
        MobileSpeechCapabilities(
            microphonePurpose: Bundle.main.object(forInfoDictionaryKey: "NSMicrophoneUsageDescription") as? String,
            recognitionPurpose: Bundle.main.object(forInfoDictionaryKey: "NSSpeechRecognitionUsageDescription") as? String
        ).recognitionConfigured
    }

    private weak var scene: UIWindowScene?
    private weak var anchorView: UIView?
    private var observers: [NSObjectProtocol] = []
    private let session: MobileSpeechSession

    var phase: MobileSpeechSession.Phase { session.phase }

    init(
        _ request: MobileSpeechRequest,
        anchorView: UIView,
        provider: MobileSpeechProviding = GofastrSpeechProvider(),
        isActive: (() -> Bool)? = nil,
        onPhase: @escaping (MobileSpeechSession.Phase) -> Void,
        onPartial: @escaping (String) -> Void,
        onComplete: @escaping (MobileServiceResult) -> Void
    ) {
        self.anchorView = anchorView
        self.scene = anchorView.window?.windowScene
        var completeRef: ((MobileServiceResult) -> Void)?
        let activeCheck: () -> Bool = isActive ?? { [weak anchorView] in
            guard let view = anchorView, view.window != nil else { return false }
            return MobileSpeechController.isActive(view.window?.windowScene)
        }
        self.session = MobileSpeechSession(
            request,
            provider: provider,
            isActive: activeCheck,
            silenceSeconds: 3,
            onPartial: onPartial,
            update: onPhase,
            completion: { result in
                completeRef?(result)
            }
        )
        completeRef = { [weak self] result in
            self?.stopObserving()
            onComplete(result)
        }
        observeLifecycle()
    }

    deinit { stopObserving() }

    func begin() { session.begin() }
    func endInput() { session.endInput() }
    func cancel() { session.cancel() }

    private func observeLifecycle() {
        let center = NotificationCenter.default
        let foreground = scene == nil ? UIApplication.didBecomeActiveNotification : UIScene.didActivateNotification
        let deactivate = scene == nil ? UIApplication.willResignActiveNotification : UIScene.willDeactivateNotification
        let background = scene == nil ? UIApplication.didEnterBackgroundNotification : UIScene.didEnterBackgroundNotification
        observers.append(center.addObserver(forName: foreground, object: scene, queue: .main) { [weak self] _ in
            self?.session.resumeAuthorization()
        })
        observers.append(center.addObserver(forName: deactivate, object: scene, queue: .main) { [weak self] _ in
            self?.session.deactivate()
        })
        observers.append(center.addObserver(forName: background, object: scene, queue: .main) { [weak self] _ in
            self?.session.background()
        })
        if let scene {
            observers.append(center.addObserver(forName: UIScene.didDisconnectNotification, object: scene, queue: .main) { [weak self] _ in
                self?.session.background()
            })
        }
        observers.append(center.addObserver(forName: AVAudioSession.interruptionNotification, object: nil, queue: .main) { [weak self] notification in
            guard let raw = notification.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt,
                  AVAudioSession.InterruptionType(rawValue: raw) == .began else { return }
            self?.session.deactivate()
        })
    }

    private func stopObserving() {
        observers.forEach(NotificationCenter.default.removeObserver)
        observers.removeAll()
    }
}
