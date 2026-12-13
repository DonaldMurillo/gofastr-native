import Foundation

enum MobileAudioRouteOutputKind: String, Codable, CaseIterable, Equatable, Hashable {
    case speaker = "speaker"
    case earpiece = "earpiece"
    case wiredHeadset = "wired-headset"
    case wiredHeadphones = "wired-headphones"
    case bluetoothA2DP = "bluetooth-a2dp"
    case bluetoothSCO = "bluetooth-sco"
    case bluetoothLE = "bluetooth-le"
    case usb = "usb"
    case hdmi = "hdmi"
    case other = "other"

    var isBluetooth: Bool {
        switch self {
        case .bluetoothA2DP, .bluetoothSCO, .bluetoothLE:
            return true
        case .speaker, .earpiece, .wiredHeadset, .wiredHeadphones, .usb, .hdmi, .other:
            return false
        }
    }

    var isExternal: Bool {
        switch self {
        case .wiredHeadset, .wiredHeadphones, .bluetoothA2DP, .bluetoothSCO, .bluetoothLE, .usb, .hdmi:
            return true
        case .speaker, .earpiece, .other:
            return false
        }
    }
}

struct MobileAudioRoute: Codable, Equatable {
    static let maxOutputs = 10

    let outputs: [MobileAudioRouteOutputKind]
    let bluetoothActive: Bool
    let hasExternalOutput: Bool

    static func snapshot(outputs rawOutputs: [MobileAudioRouteOutputKind]) -> MobileAudioRoute? {
        guard !rawOutputs.isEmpty else { return nil }
        let present = Set(rawOutputs)
        let ordered = Array(MobileAudioRouteOutputKind.allCases.filter { present.contains($0) }.prefix(maxOutputs))
        guard !ordered.isEmpty else { return nil }
        let bluetoothActive = ordered.contains(where: \.isBluetooth)
        let hasExternalOutput = ordered.contains(where: \.isExternal)
        return MobileAudioRoute(
            outputs: ordered,
            bluetoothActive: bluetoothActive,
            hasExternalOutput: hasExternalOutput
        )
    }

    var wire: [String: Any] {
        [
            "outputs": outputs.map(\.rawValue),
            "bluetoothActive": bluetoothActive,
            "hasExternalOutput": hasExternalOutput
        ]
    }
}

struct MobileAudioRouteSelectionRequest: Codable, Equatable {
    static let capability = "audio/v1"
    static let selectRouteOperation = "select-route"
    static let systemPickerMode = "system-picker"

    let mode: String?

    private struct AnyCodingKey: CodingKey {
        let stringValue: String
        let intValue: Int?

        init?(stringValue: String) {
            self.stringValue = stringValue
            self.intValue = nil
        }

        init?(intValue: Int) {
            self.stringValue = String(intValue)
            self.intValue = intValue
        }
    }

    init(mode: String? = nil) {
        self.mode = mode
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: AnyCodingKey.self)
        for key in container.allKeys where key.stringValue != "mode" {
            throw MobileServiceFailure.invalid
        }
        if let modeKey = AnyCodingKey(stringValue: "mode"), container.contains(modeKey) {
            if try container.decodeNil(forKey: modeKey) {
                mode = nil
            } else {
                mode = try container.decode(String.self, forKey: modeKey)
            }
        } else {
            mode = nil
        }
    }

    func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: AnyCodingKey.self)
        if let mode, let modeKey = AnyCodingKey(stringValue: "mode") {
            try container.encode(mode, forKey: modeKey)
        }
    }

    var effectiveMode: String {
        guard let mode, !mode.isEmpty else { return Self.systemPickerMode }
        return mode
    }

    func validate() throws {
        guard effectiveMode == Self.systemPickerMode else {
            throw MobileServiceFailure.unsupported
        }
    }
}

struct MobileAudioRouteSelectionResult: Codable, Equatable {
    /// Confirms only that iOS accepted the handoff to open its system output
    /// picker. It never proves that the user changed the active output route.
    let handedOff: Bool
    let route: MobileAudioRoute?

    init(handedOff: Bool, route: MobileAudioRoute? = nil) {
        self.handedOff = handedOff
        self.route = route
    }

    var wire: [String: Any] {
        var value: [String: Any] = ["handedOff": handedOff]
        if let route { value["route"] = route.wire }
        return value
    }
}

enum MobileAudioRoutePickerOutcome: Equatable {
    case handedOff(MobileAudioRoute?)
    case cancelled(String?)
    case unsupported(String?)
    case failed(String?)
}

protocol MobileAudioRoutePickerPresenter: AnyObject {
    func presentRoutePicker(completion: @escaping (MobileAudioRoutePickerOutcome) -> Void)
    func cancel()
}

final class MobileAudioRouteCoordinator {
    private var settled = false
    private var activePresenter: MobileAudioRoutePickerPresenter?
    private var completion: ((MobileServiceResult) -> Void)?

    func perform(
        _ request: MobileAudioRouteSelectionRequest,
        nativeServices: Bool,
        allowRouteSelection: Bool,
        admittedAction: Bool,
        isForegroundActive: Bool,
        presenter: MobileAudioRoutePickerPresenter,
        completion: @escaping (MobileServiceResult) -> Void
    ) {
        guard !settled, self.completion == nil else {
            completion(MobileServiceResult(status: "failed", message: "Another audio route selection is already active."))
            return
        }
        self.completion = completion
        guard nativeServices else {
            settle(MobileServiceResult(status: "unsupported", message: "This device service requires the native iOS renderer."))
            return
        }
        guard allowRouteSelection else {
            settle(MobileServiceResult(status: "unsupported", message: "Audio route selection is unavailable in this session."))
            return
        }
        guard request.effectiveMode == MobileAudioRouteSelectionRequest.systemPickerMode else {
            settle(MobileServiceResult(status: "unsupported", message: "This audio route selection mode is unavailable."))
            return
        }
        guard admittedAction, isForegroundActive else {
            settle(MobileServiceResult(status: "cancelled", message: "Audio route selection cancelled."))
            return
        }
        activePresenter = presenter
        presenter.presentRoutePicker { [weak self] outcome in
            guard let self else { return }
            switch outcome {
            case .handedOff(let route):
                self.settle(MobileServiceResult(
                    status: "completed",
                    message: "System audio output picker handed off to iOS.",
                    audioRoute: MobileAudioRouteSelectionResult(handedOff: true, route: route)
                ))
            case .cancelled(let message):
                self.settle(MobileServiceResult(
                    status: "cancelled",
                    message: message ?? "Audio route selection cancelled."
                ))
            case .unsupported(let message):
                self.settle(MobileServiceResult(
                    status: "unsupported",
                    message: message ?? "System audio output picker is unavailable."
                ))
            case .failed(let message):
                self.settle(MobileServiceResult(
                    status: "failed",
                    message: message ?? "The system audio output picker could not be opened."
                ))
            }
        }
    }

    func cancel() {
        guard !settled else { return }
        let presenter = activePresenter
        activePresenter = nil
        presenter?.cancel()
        settle(MobileServiceResult(status: "cancelled", message: "Audio route selection cancelled."))
    }

    private func settle(_ result: MobileServiceResult) {
        guard !settled else { return }
        settled = true
        activePresenter = nil
        let finish = completion
        completion = nil
        finish?(result)
    }
}

#if canImport(UIKit)
import UIKit
import AVFoundation
import AVKit

enum GofastrAudioRouteSnapshot {
    static func outputKind(for portType: AVAudioSession.Port, hasWiredHeadsetMic: Bool = false) -> MobileAudioRouteOutputKind {
        switch portType {
        case .builtInSpeaker:
            return .speaker
        case .builtInReceiver:
            return .earpiece
        case .headphones:
            return hasWiredHeadsetMic ? .wiredHeadset : .wiredHeadphones
        case .bluetoothA2DP:
            return .bluetoothA2DP
        case .bluetoothHFP:
            return .bluetoothSCO
        case .bluetoothLE:
            return .bluetoothLE
        case .usbAudio:
            return .usb
        case .HDMI:
            return .hdmi
        default:
            return .other
        }
    }

    static func snapshot(outputPorts: [AVAudioSession.Port], inputPorts: [AVAudioSession.Port] = []) -> MobileAudioRoute? {
        guard !outputPorts.isEmpty else { return nil }
        let hasWiredHeadsetMic = inputPorts.contains(.headsetMic)
        let kinds = outputPorts.map { outputKind(for: $0, hasWiredHeadsetMic: hasWiredHeadsetMic) }
        return MobileAudioRoute.snapshot(outputs: kinds)
    }

    /// Reads the current AVAudioSession route without activating or changing
    /// session category/mode and without reading portName or hardware UIDs.
    static func currentRoute(session: AVAudioSession = .sharedInstance()) -> MobileAudioRoute? {
        let route = session.currentRoute
        return snapshot(
            outputPorts: route.outputs.map(\.portType),
            inputPorts: route.inputs.map(\.portType)
        )
    }
}

final class MobileAudioRoutePickerController: UIViewController, AVRoutePickerViewDelegate, UIAdaptivePresentationControllerDelegate {
    let statusLabel = UILabel()
    let instructionLabel = UILabel()
    let routePickerView: UIView

    private let readCurrentRoute: () -> MobileAudioRoute?
    private var onFinish: ((MobileAudioRoutePickerOutcome, Bool) -> Void)?
    private var observers: [NSObjectProtocol] = []
    private var settled = false

    init(
        makeRoutePickerView: () -> UIView = { AVRoutePickerView(frame: .zero) },
        readCurrentRoute: @escaping () -> MobileAudioRoute? = { GofastrAudioRouteSnapshot.currentRoute() },
        onFinish: @escaping (MobileAudioRoutePickerOutcome, Bool) -> Void
    ) {
        self.routePickerView = makeRoutePickerView()
        self.readCurrentRoute = readCurrentRoute
        self.onFinish = onFinish
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    static func statusSummary(for route: MobileAudioRoute?) -> String {
        guard let route, !route.outputs.isEmpty else {
            return "Current output: unavailable"
        }
        return "Current output: \(route.outputs.map(\.rawValue).joined(separator: ", "))"
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = "Audio output"
        view.backgroundColor = .systemBackground

        let cancelItem = UIBarButtonItem(title: "Cancel", primaryAction: UIAction { [weak self] _ in
            self?.cancelSelection()
        })
        cancelItem.accessibilityIdentifier = "native.audio.route.cancel"
        navigationItem.leftBarButtonItem = cancelItem

        let doneItem = UIBarButtonItem(title: "Done", primaryAction: UIAction { [weak self] _ in
            self?.completeSelection()
        })
        doneItem.style = .done
        doneItem.accessibilityIdentifier = "native.audio.route.done"
        navigationItem.rightBarButtonItem = doneItem

        statusLabel.font = .preferredFont(forTextStyle: .headline)
        statusLabel.adjustsFontForContentSizeCategory = true
        statusLabel.numberOfLines = 0
        statusLabel.accessibilityIdentifier = "native.audio.route.status"

        instructionLabel.font = .preferredFont(forTextStyle: .body)
        instructionLabel.adjustsFontForContentSizeCategory = true
        instructionLabel.numberOfLines = 0
        instructionLabel.textColor = .secondaryLabel
        instructionLabel.text = "Tap the route button to choose an audio output device, then tap Done."
        instructionLabel.accessibilityIdentifier = "native.audio.route.instructions"

        routePickerView.alpha = 1.0
        routePickerView.isHidden = false
        routePickerView.isUserInteractionEnabled = true
        routePickerView.accessibilityIdentifier = "native.audio.route.picker"
        routePickerView.accessibilityLabel = "Choose audio output"
        routePickerView.translatesAutoresizingMaskIntoConstraints = false
        if let picker = routePickerView as? AVRoutePickerView {
            picker.prioritizesVideoDevices = false
            picker.delegate = self
        }

        let pickerContainer = UIView()
        pickerContainer.translatesAutoresizingMaskIntoConstraints = false
        pickerContainer.addSubview(routePickerView)
        NSLayoutConstraint.activate([
            routePickerView.topAnchor.constraint(equalTo: pickerContainer.topAnchor, constant: 8),
            routePickerView.bottomAnchor.constraint(equalTo: pickerContainer.bottomAnchor, constant: -8),
            routePickerView.centerXAnchor.constraint(equalTo: pickerContainer.centerXAnchor),
            routePickerView.widthAnchor.constraint(greaterThanOrEqualToConstant: 44),
            routePickerView.heightAnchor.constraint(greaterThanOrEqualToConstant: 44)
        ])

        let stack = UIStackView(arrangedSubviews: [statusLabel, instructionLabel, pickerContainer])
        stack.axis = .vertical
        stack.spacing = 16
        stack.translatesAutoresizingMaskIntoConstraints = false

        let scrollView = UIScrollView()
        scrollView.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(scrollView)
        scrollView.addSubview(stack)
        NSLayoutConstraint.activate([
            scrollView.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor),
            scrollView.leadingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.leadingAnchor),
            scrollView.trailingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.trailingAnchor),
            scrollView.bottomAnchor.constraint(equalTo: view.safeAreaLayoutGuide.bottomAnchor),
            stack.topAnchor.constraint(equalTo: scrollView.contentLayoutGuide.topAnchor, constant: 24),
            stack.leadingAnchor.constraint(equalTo: scrollView.contentLayoutGuide.leadingAnchor, constant: 20),
            stack.trailingAnchor.constraint(equalTo: scrollView.contentLayoutGuide.trailingAnchor, constant: -20),
            stack.bottomAnchor.constraint(equalTo: scrollView.contentLayoutGuide.bottomAnchor, constant: -24),
            stack.widthAnchor.constraint(equalTo: scrollView.frameLayoutGuide.widthAnchor, constant: -40)
        ])

        refreshCurrentRouteStatus()

        if !settled {
            observers.append(NotificationCenter.default.addObserver(
                forName: AVAudioSession.routeChangeNotification,
                object: nil,
                queue: .main
            ) { [weak self] _ in
                self?.refreshCurrentRouteStatus()
            })
            observers.append(NotificationCenter.default.addObserver(
                forName: UIApplication.didEnterBackgroundNotification,
                object: nil,
                queue: .main
            ) { [weak self] _ in
                self?.cancelSelection()
            })
        }
    }

    func refreshCurrentRouteStatus() {
        guard Thread.isMainThread else {
            DispatchQueue.main.async { self.refreshCurrentRouteStatus() }
            return
        }
        guard !settled else { return }
        statusLabel.text = Self.statusSummary(for: readCurrentRoute())
    }

    func completeSelection() {
        guard Thread.isMainThread else {
            DispatchQueue.main.async { self.completeSelection() }
            return
        }
        guard !settled else { return }
        let route = readCurrentRoute()
        settle(.handedOff(route), alreadyDismissed: false)
    }

    func cancelSelection(message: String = "Audio route selection was cancelled.") {
        guard Thread.isMainThread else {
            DispatchQueue.main.async { self.cancelSelection(message: message) }
            return
        }
        settle(.cancelled(message), alreadyDismissed: false)
    }

    func shutdown() {
        settled = true
        observers.forEach(NotificationCenter.default.removeObserver)
        observers.removeAll()
        if let picker = routePickerView as? AVRoutePickerView {
            picker.delegate = nil
        }
        navigationController?.presentationController?.delegate = nil
        onFinish = nil
    }

    func routePickerViewWillBeginPresentingRoutes(_ routePickerView: AVRoutePickerView) {
        // Keep the route-picker sheet active while iOS presents the system route popover.
    }

    func routePickerViewDidEndPresentingRoutes(_ routePickerView: AVRoutePickerView) {
        guard Thread.isMainThread else {
            DispatchQueue.main.async { self.routePickerViewDidEndPresentingRoutes(routePickerView) }
            return
        }
        refreshCurrentRouteStatus()
    }

    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        guard Thread.isMainThread else {
            DispatchQueue.main.async { self.presentationControllerDidDismiss(presentationController) }
            return
        }
        settle(.cancelled("Audio route selection was cancelled."), alreadyDismissed: true)
    }

    private func settle(_ outcome: MobileAudioRoutePickerOutcome, alreadyDismissed: Bool) {
        guard !settled else { return }
        let finish = onFinish
        shutdown()
        finish?(outcome, alreadyDismissed)
    }

    deinit {
        observers.forEach(NotificationCenter.default.removeObserver)
    }
}

final class GofastrAudioRoutePickerPresenter: MobileAudioRoutePickerPresenter {
    private weak var presenter: UIViewController?
    private let isForegroundActive: () -> Bool
    private let requireForegroundActiveScene: Bool
    private let makeRoutePickerView: () -> UIView
    private let readCurrentRoute: () -> MobileAudioRoute?
    private let animated: Bool
    private var cancelled = false
    private var settled = false
    private var activeCompletion: ((MobileAudioRoutePickerOutcome) -> Void)?
    private weak var presentedNavigation: UINavigationController?
    private weak var sheetController: MobileAudioRoutePickerController?

    init(
        presenter: UIViewController?,
        isForegroundActive: @escaping () -> Bool = { UIApplication.shared.applicationState == .active },
        requireForegroundActiveScene: Bool = true,
        makeRoutePickerView: @escaping () -> UIView = { AVRoutePickerView(frame: .zero) },
        readCurrentRoute: @escaping () -> MobileAudioRoute? = { GofastrAudioRouteSnapshot.currentRoute() },
        animated: Bool = true
    ) {
        self.presenter = presenter
        self.isForegroundActive = isForegroundActive
        self.requireForegroundActiveScene = requireForegroundActiveScene
        self.makeRoutePickerView = makeRoutePickerView
        self.readCurrentRoute = readCurrentRoute
        self.animated = animated
    }

    func presentRoutePicker(completion: @escaping (MobileAudioRoutePickerOutcome) -> Void) {
        precondition(Thread.isMainThread)
        guard !settled else {
            completion(.cancelled("Audio route selection was cancelled."))
            return
        }
        guard !cancelled else {
            settled = true
            completion(.cancelled("Audio route selection was cancelled."))
            return
        }
        guard isForegroundActive(),
              let presenter,
              presenter.presentedViewController == nil,
              let hostView = presenter.viewIfLoaded,
              !hostView.isHidden,
              let window = hostView.window,
              !window.isHidden,
              !requireForegroundActiveScene || window.windowScene == nil || window.windowScene?.activationState == .foregroundActive else {
            settled = true
            completion(.cancelled("Audio route selection requires an active foreground window."))
            return
        }

        activeCompletion = completion
        let sheet = MobileAudioRoutePickerController(
            makeRoutePickerView: makeRoutePickerView,
            readCurrentRoute: readCurrentRoute
        ) { [self] outcome, alreadyDismissed in
            self.finishFromSheet(outcome, alreadyDismissed: alreadyDismissed)
        }
        let navigation = UINavigationController(rootViewController: sheet)
        navigation.modalPresentationStyle = .pageSheet
        if #available(iOS 15.0, *) {
            navigation.sheetPresentationController?.detents = [.medium()]
            navigation.sheetPresentationController?.prefersGrabberVisible = true
        }
        sheet.loadViewIfNeeded()
        presentedNavigation = navigation
        sheetController = sheet
        presenter.present(navigation, animated: animated)
        navigation.presentationController?.delegate = sheet
    }

    func cancel() {
        guard Thread.isMainThread else {
            DispatchQueue.main.async { self.cancel() }
            return
        }
        cancelled = true
        guard !settled else { return }
        let navigation = presentedNavigation
        let sheet = sheetController
        let finish = activeCompletion
        settled = true
        activeCompletion = nil
        presentedNavigation = nil
        sheetController = nil
        sheet?.shutdown()
        navigation?.presentationController?.delegate = nil
        guard let navigation else {
            finish?(.cancelled("Audio route selection was cancelled."))
            return
        }
        MobileForegroundDismissal.dismiss(navigation) {
            finish?(.cancelled("Audio route selection was cancelled."))
        }
    }

    private func finishFromSheet(_ outcome: MobileAudioRoutePickerOutcome, alreadyDismissed: Bool) {
        guard !settled else { return }
        let navigation = presentedNavigation
        let finish = activeCompletion
        settled = true
        activeCompletion = nil
        presentedNavigation = nil
        sheetController = nil
        navigation?.presentationController?.delegate = nil
        if alreadyDismissed || navigation == nil {
            finish?(outcome)
            return
        }
        MobileForegroundDismissal.dismiss(navigation) {
            finish?(outcome)
        }
    }

    deinit {
        let navigation = presentedNavigation
        let sheet = sheetController
        if let navigation {
            if Thread.isMainThread {
                sheet?.shutdown()
                navigation.presentationController?.delegate = nil
                MobileForegroundDismissal.dismiss(navigation) {}
            } else {
                DispatchQueue.main.async {
                    sheet?.shutdown()
                    navigation.presentationController?.delegate = nil
                    MobileForegroundDismissal.dismiss(navigation) {}
                }
            }
        } else if let sheet {
            if Thread.isMainThread {
                sheet.shutdown()
            } else {
                DispatchQueue.main.async { sheet.shutdown() }
            }
        }
    }
}

final class MobileAudioRecorderController: UIViewController, AVAudioRecorderDelegate, AVAudioPlayerDelegate {
    private let request: MobileAudioRequest
    private let queue: DispatchQueue
    private let respond: (MobileServiceResult) -> Void
    private let status = UILabel()
    private let recordButton = UIButton(type: .system)
    private let pauseButton = UIButton(type: .system)
    private let stopButton = UIButton(type: .system)
    private let previewButton = UIButton(type: .system)
    private let useButton = UIButton(type: .system)
    private var recorder: AVAudioRecorder?
    private var player: AVAudioPlayer?
    private var directory: URL?
    private var payload: MobileFileExport?
    private var durationMillis = 0
    private var timer: Timer?
    private var observers: [NSObjectProtocol] = []
    private var phase = "idle"
    private var generation = 0
    private var measuring = false
    private var ownsSession = false

    init(request: MobileAudioRequest, queue: DispatchQueue, respond: @escaping (MobileServiceResult) -> Void) {
        self.request = request
        self.queue = queue
        self.respond = respond
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = request.title?.isEmpty == false ? request.title : "Voice recording"
        view.backgroundColor = .systemBackground
        navigationItem.leftBarButtonItem = UIBarButtonItem(title: "Cancel", primaryAction: UIAction { [weak self] _ in self?.cancelRecording() })
        navigationItem.leftBarButtonItem?.accessibilityIdentifier = "native.audio.cancel"
        status.font = .preferredFont(forTextStyle: .body)
        status.adjustsFontForContentSizeCategory = true
        status.numberOfLines = 0
        status.accessibilityIdentifier = "native.audio.status"
        let stack = UIStackView(arrangedSubviews: [status, recordButton, pauseButton, stopButton, previewButton, useButton])
        stack.axis = .vertical
        stack.spacing = 16
        stack.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor, constant: 24),
            stack.leadingAnchor.constraint(equalTo: view.layoutMarginsGuide.leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: view.layoutMarginsGuide.trailingAnchor)
        ])
        configure(recordButton, "Record", identifier: "record") { [weak self] in self?.beginRecording() }
        configure(pauseButton, "Pause", identifier: "pause") { [weak self] in self?.pauseRecording() }
        configure(stopButton, "Stop", identifier: "stop") { [weak self] in self?.stopRecording() }
        configure(previewButton, "Play preview", identifier: "preview") { [weak self] in self?.preview() }
        configure(useButton, "Use recording", identifier: "use") { [weak self] in self?.accept() }
        observers.append(NotificationCenter.default.addObserver(forName: AVAudioSession.interruptionNotification, object: nil, queue: .main) { [weak self] notification in
            guard let raw = notification.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt,
                  AVAudioSession.InterruptionType(rawValue: raw) == .began else { return }
            self?.cancelRecording(message: "Recording was interrupted. No audio was saved.")
        })
        observers.append(NotificationCenter.default.addObserver(forName: UIApplication.didEnterBackgroundNotification, object: nil, queue: .main) { [weak self] _ in
            self?.cancelRecording(message: "Recording stopped when the app left the foreground. No audio was saved.")
        })
        update("Record up to \(request.seconds) seconds. Audio is saved only after Use recording.")
    }

    private func configure(_ button: UIButton, _ title: String, identifier: String, action: @escaping () -> Void) {
        button.setTitle(title, for: .normal)
        button.titleLabel?.font = .preferredFont(forTextStyle: .body)
        button.titleLabel?.adjustsFontForContentSizeCategory = true
        button.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
        button.accessibilityIdentifier = "native.audio.\(identifier)"
        button.addAction(UIAction { _ in action() }, for: .touchUpInside)
    }

    private func update(_ message: String) {
        status.text = message
        recordButton.isEnabled = phase == "idle"
        pauseButton.isEnabled = phase == "recording" || phase == "paused"
        pauseButton.setTitle(phase == "paused" ? "Resume" : "Pause", for: .normal)
        stopButton.isEnabled = phase == "recording" || phase == "paused"
        previewButton.isEnabled = phase == "ready"
        useButton.isEnabled = phase == "ready" && payload != nil
    }

    private func beginRecording() {
        guard phase == "idle" else { return }
        phase = "permission"
        let current = generation
        update("Requesting microphone permission…")
        AVAudioSession.sharedInstance().requestRecordPermission { granted in
            DispatchQueue.main.async {
                guard current == self.generation, self.phase == "permission" else { return }
                guard granted else {
                    self.respond(MobileServiceResult(status: "denied", message: "Microphone permission was denied.", permission: "denied"))
                    return
                }
                self.prepareRecorder(current)
            }
        }
    }

    private func prepareRecorder(_ current: Int) {
        do {
            let session = AVAudioSession.sharedInstance()
            try session.setCategory(.playAndRecord, mode: .default, options: [.defaultToSpeaker])
            try session.setActive(true)
            ownsSession = true
        } catch { fail(error); return }
        phase = "preparing"
        update("Preparing recording…")
        queue.async {
            let directory = FileManager.default.temporaryDirectory.appendingPathComponent("gofastr-audio-\(UUID().uuidString)", isDirectory: true)
            let prepared = Result { () throws -> AVAudioRecorder in
                try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
                let recorder = try AVAudioRecorder(url: directory.appendingPathComponent("recording.m4a"), settings: [
                    AVFormatIDKey: kAudioFormatMPEG4AAC, AVSampleRateKey: 16_000,
                    AVNumberOfChannelsKey: 1, AVEncoderBitRateKey: 32_000
                ])
                guard recorder.prepareToRecord() else { throw MobileServiceFailure.unsupported }
                return recorder
            }
            DispatchQueue.main.async {
                guard current == self.generation, self.phase == "preparing" else {
                    if case .success(let recorder) = prepared { recorder.stop() }
                    self.queue.async { try? FileManager.default.removeItem(at: directory) }
                    return
                }
                self.directory = directory
                switch prepared {
                case .failure(let error): self.fail(error)
                case .success(let recorder):
                    self.recorder = recorder
                    recorder.delegate = self
                    guard recorder.record(forDuration: Double(self.request.seconds)) else { self.fail(MobileServiceFailure.unsupported); return }
                    self.phase = "recording"
                    self.update("Recording…")
                    self.timer = Timer.scheduledTimer(withTimeInterval: 0.1, repeats: true) { [weak self = self] _ in self?.tick() }
                }
            }
        }
    }

    private func tick() {
        guard phase == "recording" || phase == "paused", let recorder else { return }
        durationMillis = min(request.seconds * 1_000, max(durationMillis, Int(recorder.currentTime * 1_000)))
        status.text = "\(phase == "paused" ? "Paused" : "Recording") · \(durationMillis / 1_000) / \(request.seconds) seconds"
        if durationMillis >= request.seconds * 1_000 { stopRecording(); return }
        guard !measuring else { return }
        measuring = true
        let current = generation
        let url = recorder.url
        queue.async {
            let size = (try? url.resourceValues(forKeys: [.fileSizeKey]))?.fileSize ?? 0
            DispatchQueue.main.async {
                self.measuring = false
                guard current == self.generation, self.phase == "recording" || self.phase == "paused" else { return }
                if size >= self.request.bytes { self.fail(MobileServiceFailure.tooLarge) }
            }
        }
    }

    private func pauseRecording() {
        if phase == "recording" {
            recorder?.pause()
            phase = "paused"
            update("Recording paused.")
        } else if phase == "paused" {
            let remaining = Double(request.seconds) - Double(durationMillis) / 1_000
            guard remaining > 0, recorder?.record(forDuration: remaining) == true else { stopRecording(); return }
            phase = "recording"
            update("Recording…")
        }
    }

    private func stopRecording() {
        guard phase == "recording" || phase == "paused", let recorder else { return }
        durationMillis = min(request.seconds * 1_000, max(durationMillis, Int(recorder.currentTime * 1_000)))
        phase = "reading"
        timer?.invalidate()
        timer = nil
        recorder.stop()
        recorder.delegate = nil
        self.recorder = nil
        let url = recorder.url
        let current = generation
        let duration = durationMillis
        update("Preparing bounded audio preview…")
        queue.async {
            let result = Result { () throws -> (MobileFileExport, AVAudioPlayer) in
                let bytes = try MobileServiceBounds.read(url, maximum: self.request.bytes)
                let file = MobileFileExport(name: "recording.m4a", mediaType: "audio/mp4", data: bytes.base64EncodedString())
                try self.request.accept(file, durationMillis: duration)
                let player = try AVAudioPlayer(data: bytes)
                guard player.prepareToPlay(), player.duration.isFinite, player.duration > 0,
                      player.duration <= Double(self.request.seconds) + 0.5 else { throw MobileServiceFailure.invalid }
                return (file, player)
            }
            DispatchQueue.main.async {
                guard current == self.generation, self.phase == "reading" else { return }
                switch result {
                case .failure(let error): self.fail(error)
                case .success(let audio):
                    self.payload = audio.0
                    self.player = audio.1
                    self.player?.delegate = self
                    self.phase = "ready"
                    self.update("Ready · \(duration) ms. Preview or use this recording.")
                }
            }
        }
    }

    private func preview() {
        guard phase == "ready", let player else { return }
        if player.isPlaying { player.pause(); previewButton.setTitle("Play preview", for: .normal) }
        else if player.play() { previewButton.setTitle("Pause preview", for: .normal) }
        else { fail(MobileServiceFailure.unsupported) }
    }

    private func accept() {
        guard phase == "ready", let payload else { return }
        phase = "finished"
        respond(MobileServiceResult(status: "completed", permission: "granted", file: payload, durationMillis: durationMillis))
    }

    private func fail(_ error: Error) {
        guard phase != "finished" else { return }
        phase = "finished"
        respond(MobileServiceResult(status: error as? MobileServiceFailure == .unsupported ? "unsupported" : "failed", message: error.localizedDescription))
    }

    private func cancelRecording(message: String = "Recording cancelled. No audio was saved.") {
        guard phase != "finished" else { return }
        phase = "finished"
        respond(MobileServiceResult(status: "cancelled", message: message))
    }

    func shutdown() {
        generation += 1
        phase = "finished"
        timer?.invalidate()
        timer = nil
        recorder?.delegate = nil
        recorder?.stop()
        recorder = nil
        player?.stop()
        player = nil
        payload = nil
        observers.forEach(NotificationCenter.default.removeObserver)
        observers.removeAll()
        if ownsSession {
            try? AVAudioSession.sharedInstance().setActive(false, options: [.notifyOthersOnDeactivation])
            ownsSession = false
        }
        if let directory {
            self.directory = nil
            queue.async { try? FileManager.default.removeItem(at: directory) }
        }
    }

    func audioRecorderDidFinishRecording(_ recorder: AVAudioRecorder, successfully flag: Bool) {
        guard phase == "recording" || phase == "paused" else { return }
        if flag { stopRecording() } else { fail(MobileServiceFailure.invalid) }
    }

    func audioRecorderEncodeErrorDidOccur(_ recorder: AVAudioRecorder, error: Error?) { fail(error ?? MobileServiceFailure.invalid) }
    func audioPlayerDidFinishPlaying(_ player: AVAudioPlayer, successfully flag: Bool) { previewButton.setTitle("Play preview", for: .normal) }

    deinit {
        timer?.invalidate()
        observers.forEach(NotificationCenter.default.removeObserver)
        recorder?.stop()
        player?.stop()
        if ownsSession { try? AVAudioSession.sharedInstance().setActive(false, options: [.notifyOthersOnDeactivation]) }
        if let directory { queue.async { try? FileManager.default.removeItem(at: directory) } }
    }
}

final class MobileAudioPreview: UIStackView {
    private static let queue = DispatchQueue(label: "gofastr.native.audio-playback", qos: .userInitiated)
    private let document: MobileAudioDocument
    private let button = UIButton(type: .system)
    private let seek = UISlider()
    private let status = UILabel()
    private var player: AVAudioPlayer?
    private var timer: Timer?
    private var observers: [NSObjectProtocol] = []
    private var generation = 0
    private var loading = false
    private var ownsSession = false

    init(_ document: MobileAudioDocument, identifier: String) {
        self.document = document
        super.init(frame: .zero)
        axis = .vertical
        spacing = 8
        button.setTitle("Play audio", for: .normal)
        button.accessibilityIdentifier = "native.audio.play.\(identifier)"
        button.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
        button.addAction(UIAction { [weak self] _ in self?.toggle() }, for: .touchUpInside)
        seek.accessibilityLabel = "Audio position"
        seek.accessibilityIdentifier = "native.audio.seek.\(identifier)"
        seek.maximumValue = Float(document.durationMillis) / 1_000
        seek.isEnabled = false
        seek.addTarget(self, action: #selector(seekChanged), for: .valueChanged)
        status.font = .preferredFont(forTextStyle: .caption1)
        status.adjustsFontForContentSizeCategory = true
        status.numberOfLines = 0
        status.text = "\(document.durationMillis) ms"
        addArrangedSubview(button)
        addArrangedSubview(seek)
        addArrangedSubview(status)
        for name in [AVAudioSession.interruptionNotification, UIApplication.didEnterBackgroundNotification] {
            observers.append(NotificationCenter.default.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in self?.stop() })
        }
    }

    required init(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    private func toggle() {
        guard !loading else { return }
        if let player {
            if player.isPlaying {
                player.pause()
                timer?.invalidate()
                timer = nil
                button.setTitle("Play audio", for: .normal)
                releaseSession()
            } else { play(player) }
            return
        }
        loading = true
        button.isEnabled = false
        status.text = "Loading audio…"
        let current = generation
        Self.queue.async {
            let result = Result { () throws -> AVAudioPlayer in
                let player = try AVAudioPlayer(data: self.document.validatedBytes())
                guard player.prepareToPlay(), player.duration.isFinite, player.duration > 0, player.duration <= 60.5 else { throw MobileServiceFailure.unsupported }
                return player
            }
            DispatchQueue.main.async {
                guard current == self.generation else { return }
                self.loading = false
                self.button.isEnabled = true
                switch result {
                case .failure: self.status.text = "This audio cannot be played on this device."
                case .success(let player):
                    self.player = player
                    self.seek.maximumValue = Float(player.duration)
                    self.seek.isEnabled = true
                    self.play(player)
                }
            }
        }
    }

    private func play(_ player: AVAudioPlayer) {
        do {
            let session = AVAudioSession.sharedInstance()
            try session.setCategory(.playback, mode: .default)
            try session.setActive(true)
            ownsSession = true
            if player.currentTime >= player.duration { player.currentTime = 0 }
            guard player.play() else { throw MobileServiceFailure.unsupported }
            button.setTitle("Pause audio", for: .normal)
            timer?.invalidate()
            timer = Timer.scheduledTimer(withTimeInterval: 0.2, repeats: true) { [weak self] _ in
                guard let self, let player = self.player else { return }
                if !self.seek.isTracking { self.seek.value = Float(player.currentTime) }
                self.status.text = "\(Int(player.currentTime)) / \(Int(player.duration)) seconds"
                if !player.isPlaying {
                    self.button.setTitle("Play audio", for: .normal)
                    self.timer?.invalidate()
                    self.timer = nil
                    self.releaseSession()
                }
            }
        } catch { status.text = "Audio playback is unavailable."; stop() }
    }

    @objc private func seekChanged() { player?.currentTime = Double(seek.value) }

    func stop() {
        generation += 1
        loading = false
        timer?.invalidate()
        timer = nil
        player?.stop()
        player = nil
        button.isEnabled = true
        button.setTitle("Play audio", for: .normal)
        seek.value = 0
        seek.isEnabled = false
        releaseSession()
    }

    private func releaseSession() {
        guard ownsSession else { return }
        try? AVAudioSession.sharedInstance().setActive(false, options: [.notifyOthersOnDeactivation])
        ownsSession = false
    }

    deinit {
        timer?.invalidate()
        player?.stop()
        observers.forEach(NotificationCenter.default.removeObserver)
        if ownsSession { try? AVAudioSession.sharedInstance().setActive(false, options: [.notifyOthersOnDeactivation]) }
    }
}
#endif
