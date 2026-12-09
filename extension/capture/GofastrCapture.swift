import AVFoundation
import CoreLocation
import UIKit

enum GofastrCaptureComponent: MobileComponentExtensionFactory {
    static let name = "gofastr.capture/v1"
    static var bridge: IOSCaptureBridge?

    static func capabilities() -> [String: String] {
        [name: operations().isEmpty ? "unavailable" : "available"]
    }

    static func operations() -> [String] { captureCapabilities().operations }

    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView {
        guard let bridge else { throw MobileComponentFailure.unavailable(name) }
        let component = IOSCaptureComponentView(bridge: bridge)
        try component.update(payload: payload, emit: emit)
        return component
    }

    fileprivate static func camera(_ facing: IOSCaptureRequest.Camera) -> AVCaptureDevice? {
        #if targetEnvironment(simulator)
        return nil
        #else
        return AVCaptureDevice.default(.builtInWideAngleCamera, for: .video, position: facing == .back ? .back : .front)
        #endif
    }

    fileprivate static func captureCapabilities(bundle: Bundle = .main) -> IOSCaptureCapabilities {
        let video = bridge != nil && hasPurpose("NSCameraUsageDescription", bundle)
        return IOSCaptureCapabilities(
            back: video && camera(.back) != nil, front: video && camera(.front) != nil,
            audio: hasPurpose("NSMicrophoneUsageDescription", bundle) && AVCaptureDevice.default(for: .audio) != nil,
            location: hasPurpose("NSLocationWhenInUseUsageDescription", bundle))
    }

    private static func hasPurpose(_ key: String, _ bundle: Bundle) -> Bool {
        guard let value = bundle.object(forInfoDictionaryKey: key) as? String else { return false }
        return !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
}

private final class IOSCaptureSurface: UIView {
    override class var layerClass: AnyClass { AVCaptureVideoPreviewLayer.self }
    var preview: AVCaptureVideoPreviewLayer { layer as! AVCaptureVideoPreviewLayer }
    var visibilityChanged: (() -> Void)?

    override func didMoveToWindow() {
        super.didMoveToWindow()
        // A stack can temporarily detach a retained view during one update.
        DispatchQueue.main.async { [weak self] in self?.visibilityChanged?() }
    }
}

private final class IOSCaptureComponentView: MobileComponentExtensionView {
    private static let released = Notification.Name("GofastrCaptureReleased")
    private static var active: IOSCaptureRun?
    private let bridge: IOSCaptureBridge
    private let surface = IOSCaptureSurface()
    private var request: IOSCaptureRequest?
    private var run: IOSCaptureRun?
    private var disposed = false

    var view: UIView { surface }
    var awaitingSystemPermission: Bool { run?.awaitingSystemPermission == true }

    init(bridge: IOSCaptureBridge) {
        self.bridge = bridge
        surface.backgroundColor = .black
        surface.isHidden = true
        surface.accessibilityIdentifier = "native.component.capture"
        surface.accessibilityLabel = "Camera preview"
        surface.isAccessibilityElement = true
        surface.preview.videoGravity = .resizeAspect
        let height = surface.heightAnchor.constraint(equalToConstant: 240)
        height.priority = .defaultHigh
        height.isActive = true
        surface.visibilityChanged = { [weak self] in self?.reconcile() }
        NotificationCenter.default.addObserver(self, selector: #selector(captureReleased(_:)), name: Self.released, object: nil)
        NotificationCenter.default.addObserver(self, selector: #selector(sceneActivated(_:)), name: UIScene.didActivateNotification, object: nil)
        NotificationCenter.default.addObserver(self, selector: #selector(background(_:)), name: UIScene.didEnterBackgroundNotification, object: nil)
    }

    func update(payload: String, emit: @escaping (String) -> Void) throws {
        let next = try JSONDecoder().decode(IOSCaptureRequest.self, from: Data(payload.utf8))
        if let session = next.session, !session.validID { throw MobileComponentFailure.invalidPayload }
        request = next
        updatePreview()
        reconcile()
    }

    @objc private func captureReleased(_ notice: Notification) { reconcile() }

    @objc private func sceneActivated(_ notice: Notification) {
        if notice.object as? UIWindowScene === surface.window?.windowScene { reconcile() }
    }

    private func reconcile() {
        guard !disposed else { return }
        if let run {
            if surface.window == nil { run.stop(.interrupted) }
            else if request?.session?.id != run.id { run.stop(.requested) }
            else { run.resumeWhenActive() }
            return
        }
        guard Self.active == nil, let session = request?.session,
              let scene = surface.window?.windowScene, scene.activationState == .foregroundActive,
              bridge.pending(session.id) else { return }
        let capabilities = GofastrCaptureComponent.captureCapabilities()
        guard session.config.canRecord else {
            fail(session.id, "UIKit capture supports one local recording per session.")
            return
        }
        guard capabilities.hasCamera(session.config.camera), let device = GofastrCaptureComponent.camera(session.config.camera) else {
            fail(session.id, "The selected camera is unavailable.")
            return
        }
        let interface: UIInterfaceOrientation
        if #available(iOS 26.0, *) { interface = scene.effectiveGeometry.interfaceOrientation }
        else { interface = scene.interfaceOrientation }
        let run = IOSCaptureRun(session: session, device: device, scene: scene, orientation: IOSCaptureOrientation(interface),
                                capabilities: capabilities, bridge: bridge)
        self.run = run
        Self.active = run
        run.showPreview = { [weak self] in self?.updatePreview() }
        run.finished = { [weak self, weak run] in
            if self?.run === run { self?.run = nil; self?.updatePreview() }
            if Self.active === run { Self.active = nil }
            NotificationCenter.default.post(name: Self.released, object: nil)
        }
        run.authorize()
    }

    private func fail(_ id: String, _ message: String) {
        let bridge = self.bridge
        IOSCaptureRecorder.queue.async { bridge.send(id, "failed", IOSCaptureEnd.failure("unsupported", message).fields) }
    }

    private func updatePreview() {
        let recorder = request?.preview == true ? run?.previewRecorder : nil
        if surface.preview.session !== recorder?.captureSession {
            surface.preview.session = recorder?.captureSession
            if let connection = surface.preview.connection {
                recorder?.orientation.apply(to: connection, mirrored: recorder?.front == true)
            }
        }
        surface.isHidden = recorder == nil
    }

    @objc private func background(_ note: Notification) {
        if note.object as? UIWindowScene === surface.window?.windowScene { run?.stop(.interrupted) }
    }

    func dispose() {
        guard !disposed else { return }
        disposed = true
        surface.visibilityChanged = nil
        NotificationCenter.default.removeObserver(self)
        run?.stop(.interrupted)
    }

    deinit { dispose() }
}

// UIKit and permission callbacks stay on the main thread. The recorder owns
// AVFoundation resources and all Go events on its worker queue.
private final class IOSCaptureRun: NSObject, CLLocationManagerDelegate {
    let id: String
    private let request: IOSCaptureRequest.Run
    private let device: AVCaptureDevice
    private let orientation: IOSCaptureOrientation
    private weak var scene: UIWindowScene?
    private let capabilities: IOSCaptureCapabilities
    private let bridge: IOSCaptureBridge
    private let locationSlot = IOSCaptureLocation()
    private var lifecycle = IOSCaptureLifetime()
    private var location: CLLocationManager?
    private var locationStarted = false
    private var timer: Timer?
    private var recorder: IOSCaptureRecorder?
    private var backgroundTask = UIBackgroundTaskIdentifier.invalid
    private var audio = false
    private var readyToRecord = false
    private var afterActivation: (() -> Void)?
    var awaitingSystemPermission: Bool { lifecycle.phase == .authorizing }
    var finished: (() -> Void)?
    var showPreview: (() -> Void)?
    private(set) var previewRecorder: IOSCaptureRecorder?

    init(session: IOSCaptureRequest.Run, device: AVCaptureDevice, scene: UIWindowScene, orientation: IOSCaptureOrientation,
         capabilities: IOSCaptureCapabilities, bridge: IOSCaptureBridge) {
        id = session.id
        request = session
        self.device = device
        self.scene = scene
        self.orientation = orientation
        self.capabilities = capabilities
        self.bridge = bridge
    }

    func authorize() {
        timer = Timer.scheduledTimer(withTimeInterval: 0.25, repeats: true) { [weak self] _ in
            guard let self, self.lifecycle.phase == .authorizing, !self.bridge.pending(self.id) else { return }
            self.stop(.requested)
        }
        permission(.video) { [weak self] allowed in
            guard let self else { return }
            guard allowed else {
                self.stop(.failure("permission", "Camera access is required to record video."))
                return
            }
            if self.request.config.audio == true && self.capabilities.audio {
                self.permission(.audio) { [weak self] allowed in
                    self?.audio = allowed
                    self?.authorizeLocation()
                }
            } else {
                self.authorizeLocation()
            }
        }
    }

    private var authorizing: Bool { lifecycle.phase == .authorizing && bridge.pending(id) }

    private func permission(_ media: AVMediaType, completion: @escaping (Bool) -> Void) {
        guard authorizing else { return }
        switch AVCaptureDevice.authorizationStatus(for: media) {
        case .authorized: completion(true)
        case .notDetermined:
            AVCaptureDevice.requestAccess(for: media) { [weak self] allowed in
                DispatchQueue.main.async {
                    guard let self, self.authorizing else { return }
                    // The previous alert can return its result just before
                    // the scene activates again. Wait before prompting again.
                    self.afterActivation = { completion(allowed) }
                    self.resumeWhenActive()
                }
            }
        default: completion(false)
        }
    }

    private func authorizeLocation() {
        guard authorizing else { return }
        guard request.config.location == true && capabilities.location else { start(); return }
        let manager = CLLocationManager()
        location = manager
        manager.delegate = self
        switch manager.authorizationStatus {
        case .notDetermined: manager.requestWhenInUseAuthorization()
        default: locationManagerDidChangeAuthorization(manager)
        }
    }

    func locationManagerDidChangeAuthorization(_ manager: CLLocationManager) {
        guard authorizing, location === manager else { return }
        switch manager.authorizationStatus {
        case .authorizedAlways, .authorizedWhenInUse:
            locationStarted = true
            manager.desiredAccuracy = kCLLocationAccuracyBest
            manager.startUpdatingLocation()
            start()
        case .notDetermined: break
        default: start()
        }
    }

    func locationManager(_ manager: CLLocationManager, didUpdateLocations locations: [CLLocation]) {
        if location === manager, lifecycle.phase == .recording, let latest = locations.last { locationSlot.offer(latest) }
    }

    private func start() {
        readyToRecord = true
        resumeWhenActive()
    }

    func resumeWhenActive() {
        guard scene?.activationState == .foregroundActive, authorizing else { return }
        if let next = afterActivation {
            afterActivation = nil
            next()
            return
        }
        guard readyToRecord, lifecycle.begin(sceneActive: true, pending: bridge.pending(id)) else { return }
        timer?.invalidate()
        timer = nil
        let recorder = IOSCaptureRecorder(request: request, device: device, orientation: orientation, audio: audio, location: locationStarted,
                                          locationSlot: locationSlot, bridge: bridge)
        self.recorder = recorder
        recorder.begin(ready: { [weak self, weak recorder] in
            guard let self, self.lifecycle.phase == .recording else { return }
            self.previewRecorder = recorder
            self.showPreview?()
        }, end: { [weak self] outcome in self?.stop(outcome) }, complete: { [weak self] in self?.settled() })
    }

    func stop(_ outcome: IOSCaptureEnd) {
        guard lifecycle.stop() else { return }
        afterActivation = nil
        timer?.invalidate()
        timer = nil
        location?.stopUpdatingLocation()
        location?.delegate = nil
        location = nil
        previewRecorder = nil
        showPreview?()
        if let recorder {
            backgroundTask = UIApplication.shared.beginBackgroundTask(withName: "Finish video recording") { [weak self] in
                self?.recorder?.expire()
                self?.endBackgroundTask()
            }
            recorder.stop(outcome)
        } else {
            let bridge = self.bridge, id = self.id
            IOSCaptureRecorder.queue.async { [weak self] in
                bridge.send(id, outcome.event, outcome.fields)
                DispatchQueue.main.async { self?.settled() }
            }
        }
    }

    private func settled() {
        guard lifecycle.settle() else { return }
        endBackgroundTask()
        recorder = nil
        finished?()
    }

    private func endBackgroundTask() {
        if backgroundTask != .invalid {
            UIApplication.shared.endBackgroundTask(backgroundTask)
            backgroundTask = .invalid
        }
    }
}
