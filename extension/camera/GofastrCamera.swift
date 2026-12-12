import AVFoundation
import UIKit

enum GofastrCamera: MobileComponentExtensionFactory {
    static let name = "gofastr.camera/v1"

    static func operations() -> [String] { ["zoom", "torch", "focus", "exposure"] }

    static func capabilities() -> [String: String] {
        [name: device(.back) != nil || device(.front) != nil ? "available" : "unavailable"]
    }

    fileprivate static func device(_ lens: IOSCameraConfig.Lens) -> AVCaptureDevice? {
        #if targetEnvironment(simulator)
        return nil
        #else
        guard let purpose = Bundle.main.object(forInfoDictionaryKey: "NSCameraUsageDescription") as? String,
              !purpose.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return nil }
        return AVCaptureDevice.default(.builtInWideAngleCamera, for: .video, position: lens == .back ? .back : .front)
        #endif
    }

    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView {
        let view = IOSCameraView()
        try view.update(payload: payload, emit: emit)
        return view
    }
}

private final class IOSCameraSurface: UIView {
    var visibilityChanged: (() -> Void)?
    var geometryChanged: (() -> Void)?
    var centerFocus: (() -> Void)?
    var preview: AVCaptureVideoPreviewLayer? {
        didSet {
            oldValue?.removeFromSuperlayer()
            guard let preview else { return }
            preview.videoGravity = .resizeAspectFill
            layer.addSublayer(preview)
            orient()
        }
    }

    var orientation: AVCaptureVideoOrientation {
        switch window?.windowScene?.interfaceOrientation {
        case .landscapeLeft: return .landscapeLeft
        case .landscapeRight: return .landscapeRight
        case .portraitUpsideDown: return .portraitUpsideDown
        default: return .portrait
        }
    }

    private func orient() {
        preview?.frame = bounds
        if let connection = preview?.connection, connection.isVideoOrientationSupported {
            connection.videoOrientation = orientation
        }
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        guard let preview, preview.frame != bounds || preview.connection?.videoOrientation != orientation else { return }
        orient()
        geometryChanged?()
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        // Reconciliation can detach and reattach a retained stack in one turn.
        DispatchQueue.main.async { [weak self] in self?.visibilityChanged?() }
    }

    override func accessibilityActivate() -> Bool {
        guard let centerFocus else { return false }
        centerFocus()
        return true
    }
}

private final class IOSCameraView: NSObject, MobileComponentExtensionView {
    private let root = UIStackView()
    private let surface = IOSCameraSurface()
    private lazy var height = surface.heightAnchor.constraint(equalToConstant: 320)
    private let status = UILabel()
    private let controls = UIStackView()
    private let actions = UIStackView()
    private let review = UIImageView()
    private lazy var enable = button("Enable camera", "permission") { $0.enableCamera() }
    private lazy var shutter = button("Take temporary photo", "capture") { $0.capture() }
    private lazy var discard = button("Discard photo", "discard") { $0.clearStill() }
    private lazy var zoomOut = control("Zoom −", "Zoom out", "zoom.out", .zoomOut)
    private lazy var zoomIn = control("Zoom +", "Zoom in", "zoom.in", .zoomIn)
    private lazy var torch = control("Torch", "Toggle torch", "torch", .torch)
    private lazy var darker = control("EV −", "Decrease exposure", "exposure.down", .darker)
    private lazy var brighter = control("EV +", "Increase exposure", "exposure.up", .brighter)
    private var config: IOSCameraConfig?
    private var run: IOSCameraSession?
    private var reading: IOSCameraReading?
    private var canCapture = false
    private var capturing = false
    private var disposed = false
    private var observers: [NSObjectProtocol] = []
    private var revision = 0
    private var actionGeneration = 0
    private(set) var awaitingSystemPermission = false
    var view: UIView { root }

    override init() {
        super.init()
        root.axis = .vertical
        root.spacing = 8
        root.accessibilityIdentifier = "native.camera"
        surface.backgroundColor = .black
        surface.isAccessibilityElement = true
        surface.accessibilityIdentifier = "native.camera.preview"
        height.priority = .defaultHigh
        height.isActive = true
        surface.addGestureRecognizer(UITapGestureRecognizer(target: self, action: #selector(tap(_:))))
        surface.visibilityChanged = { [weak self] in self?.reconcile() }
        surface.geometryChanged = { [weak self] in
            guard let self, self.config?.focus.mode == .point else { return }
            self.apply(refocus: true)
        }
        status.numberOfLines = 0
        status.font = .preferredFont(forTextStyle: .footnote)
        status.adjustsFontForContentSizeCategory = true
        status.accessibilityIdentifier = "native.camera.status"
        controls.distribution = .fillEqually
        controls.spacing = 4
        [zoomOut, zoomIn, torch, darker, brighter].forEach { controls.addArrangedSubview($0) }
        actions.axis = .vertical
        review.contentMode = .scaleAspectFit
        review.isAccessibilityElement = true
        review.accessibilityLabel = "Temporary photo"
        let reviewHeight = review.heightAnchor.constraint(equalToConstant: 160)
        reviewHeight.priority = .defaultHigh
        reviewHeight.isActive = true
        [surface, status, enable, controls, shutter, review, discard, actions].forEach { root.addArrangedSubview($0) }
        review.isHidden = true
        discard.isHidden = true
        let center = NotificationCenter.default
        center.addObserver(self, selector: #selector(activated(_:)), name: UIScene.didActivateNotification, object: nil)
        for name in [UIScene.willDeactivateNotification, UIScene.didEnterBackgroundNotification] {
            center.addObserver(self, selector: #selector(inactive(_:)), name: name, object: nil)
        }
        center.addObserver(self, selector: #selector(inactive(_:)),
                           name: UIApplication.protectedDataWillBecomeUnavailableNotification, object: nil)
    }

    private var visible: Bool {
        !disposed && surface.window?.windowScene?.activationState == .foregroundActive &&
            UIApplication.shared.isProtectedDataAvailable
    }

    private func button(_ title: String, _ id: String, perform: @escaping (IOSCameraView) -> Void) -> UIButton {
        let button = UIButton(type: .system)
        button.setTitle(title, for: .normal)
        button.accessibilityIdentifier = "native.camera." + id
        button.titleLabel?.numberOfLines = 0
        button.titleLabel?.font = .preferredFont(forTextStyle: .body)
        button.titleLabel?.adjustsFontForContentSizeCategory = true
        let touchHeight = button.heightAnchor.constraint(greaterThanOrEqualToConstant: 44)
        touchHeight.priority = .defaultHigh
        touchHeight.isActive = true
        button.addAction(UIAction { [weak self] _ in
            guard let self, self.visible else { return }
            perform(self)
        }, for: .touchUpInside)
        return button
    }

    private func control(_ title: String, _ label: String, _ id: String, _ kind: IOSCameraControl) -> UIButton {
        let item = button(title, id) { view in
            guard let limits = view.reading?.limits else { return }
            view.config?.adjust(kind, limits: limits)
            view.apply(refocus: view.config?.focus.mode == .point && (kind == .zoomIn || kind == .zoomOut))
        }
        item.accessibilityLabel = label
        return item
    }

    func update(payload: String, emit: @escaping (String) -> Void) throws {
        guard !disposed else { return }
        let next = try IOSCameraConfig.decode(payload)
        if config?.lens != next.lens { stop() }
        config = next
        height.constant = CGFloat(next.heightDp)
        surface.accessibilityLabel = (next.label ?? "").isEmpty ? "Camera preview" : next.label
        actionGeneration += 1
        let generation = actionGeneration
        actions.arrangedSubviews.forEach { $0.removeFromSuperview() }
        for action in next.actions ?? [] {
            actions.addArrangedSubview(button(action.label, action.key) { view in
                if generation == view.actionGeneration { emit(action.key) }
            })
        }
        actions.isHidden = actions.arrangedSubviews.isEmpty
        reconcile()
    }

    @objc private func activated(_ note: Notification) {
        if note.object as? UIWindowScene === surface.window?.windowScene { reconcile() }
    }

    @objc private func inactive(_ note: Notification) {
        if let scene = note.object as? UIWindowScene, scene !== surface.window?.windowScene { return }
        stop()
    }

    private func reconcile() {
        guard visible, let config else { stop(); return }
        guard let device = GofastrCamera.device(config.lens) else {
            stop("The selected camera is unavailable.")
            return
        }
        switch AVCaptureDevice.authorizationStatus(for: .video) {
        case .notDetermined:
            stop("Camera access is required to preview and adjust controls.")
            enable.isHidden = awaitingSystemPermission
        case .restricted: stop("Camera access is restricted.")
        case .denied: stop("Camera access was denied. Allow access in Settings.")
        case .authorized:
            if run != nil { apply(refocus: true); return }
            stop("Starting camera…")
            let current = IOSCameraSession()
            run = current
            current.prepare(device) { [weak self, weak current] session in
                guard let self, let current, self.run === current, self.visible else { return }
                guard let session else { self.stop("Camera is unavailable."); return }
                self.observe(session, run: current)
                self.surface.preview = AVCaptureVideoPreviewLayer(session: session)
                self.apply(start: true, refocus: true)
            }
        @unknown default: stop("Camera access is unavailable.")
        }
    }

    private func observe(_ session: AVCaptureSession, run current: IOSCameraSession) {
        for name in [AVCaptureSession.wasInterruptedNotification, AVCaptureSession.runtimeErrorNotification] {
            let token = NotificationCenter.default.addObserver(forName: name, object: session, queue: .main) {
                [weak self, weak current] _ in
                guard let self, let current, self.run === current else { return }
                self.stop("Camera is unavailable.")
            }
            observers.append(token)
        }
    }

    private func enableCamera() {
        guard !awaitingSystemPermission, let config, GofastrCamera.device(config.lens) != nil,
              AVCaptureDevice.authorizationStatus(for: .video) == .notDetermined else { reconcile(); return }
        awaitingSystemPermission = true
        enable.isHidden = true
        AVCaptureDevice.requestAccess(for: .video) { [weak self] _ in
            DispatchQueue.main.async {
                guard let self, !self.disposed else { return }
                self.awaitingSystemPermission = false
                self.reconcile()
            }
        }
    }

    private func apply(start: Bool = false, refocus: Bool) {
        guard visible, let config, let run, let preview = surface.preview else { return }
        var point: CGPoint?
        if let x = config.focus.pointX, let y = config.focus.pointY, !surface.bounds.isEmpty {
            let location = CGPoint(x: x * surface.bounds.width, y: y * surface.bounds.height)
            let converted = preview.captureDevicePointConverted(fromLayerPoint: location)
            if converted.x.isFinite && converted.y.isFinite {
                point = CGPoint(x: min(1, max(0, converted.x)), y: min(1, max(0, converted.y)))
            }
        }
        revision += 1
        let expected = revision
        run.apply(config, point: point, start: start, refocus: refocus) { [weak self, weak run] result, photos in
            guard let self, let run, self.run === run, self.visible, self.revision == expected else { return }
            guard let result else { self.stop("Camera is unavailable."); return }
            self.reading = result
            self.canCapture = photos
            self.render(result.summary)
        }
    }

    @objc private func tap(_ gesture: UITapGestureRecognizer) {
        guard !surface.bounds.isEmpty else { return }
        let p = gesture.location(in: surface)
        focus(x: p.x / surface.bounds.width, y: p.y / surface.bounds.height)
    }

    private func focus(x: Double, y: Double) {
        guard visible, config?.allowFocus == true, reading?.limits.point == true else { return }
        config?.tap(x: x, y: y)
        apply(refocus: true)
    }

    private func render(_ message: String) {
        status.text = message
        enable.isHidden = true
        controls.isHidden = reading == nil
        shutter.isHidden = !canCapture || review.image != nil
        shutter.isEnabled = !capturing
        surface.centerFocus = nil
        surface.accessibilityTraits = .image
        surface.accessibilityHint = nil
        guard let config, let reading else { return }
        controls.isHidden = !config.allowZoom && !config.allowTorch && !config.allowExposure
        if config.allowFocus && reading.limits.point {
            surface.centerFocus = { [weak self] in self?.focus(x: 0.5, y: 0.5) }
            surface.accessibilityTraits = [.image, .button]
            surface.accessibilityHint = "Focuses on the center of the preview."
        }
        zoomIn.isHidden = !config.allowZoom
        zoomOut.isHidden = !config.allowZoom
        torch.isHidden = !config.allowTorch
        darker.isHidden = !config.allowExposure
        brighter.isHidden = !config.allowExposure
        zoomOut.isEnabled = reading.zoom > (reading.limits.zoom?.lowerBound ?? reading.zoom)
        zoomIn.isEnabled = reading.zoom < (reading.limits.zoom?.upperBound ?? reading.zoom)
        torch.isEnabled = reading.limits.torch
        darker.isEnabled = reading.bias > (reading.limits.exposure?.lowerBound ?? reading.bias)
        brighter.isEnabled = reading.bias < (reading.limits.exposure?.upperBound ?? reading.bias)
        for button in [zoomIn, zoomOut] { button.accessibilityValue = String(format: "%.1f×", reading.zoom) }
        torch.accessibilityValue = reading.torch
        for button in [darker, brighter] { button.accessibilityValue = reading.exposure }
    }

    private func capture() {
        guard let run, canCapture, !capturing, review.image == nil else { return }
        capturing = true
        render("Taking photo…")
        run.capture(orientation: surface.orientation) { [weak self, weak run] still in
            guard let self, let run, self.run === run, self.visible else { return }
            self.capturing = false
            let image = still.flatMap { UIImage(data: $0.jpeg) }
            self.review.image = image
            self.review.isHidden = image == nil
            self.discard.isHidden = image == nil
            let message = image == nil ? "Could not take photo." : "Temporary photo taken. Leaving the preview discards it."
            self.render(message)
            UIAccessibility.post(notification: .announcement, argument: message)
        }
    }

    private func clearStill() {
        review.image = nil
        review.isHidden = true
        discard.isHidden = true
        render(reading?.summary ?? "")
    }

    private func stop(_ message: String = "") {
        observers.forEach { NotificationCenter.default.removeObserver($0) }
        observers.removeAll()
        surface.preview = nil
        run?.stop()
        run = nil
        reading = nil
        capturing = false
        canCapture = false
        review.image = nil
        review.isHidden = true
        discard.isHidden = true
        render(message)
    }

    func dispose() {
        guard !disposed else { return }
        disposed = true
        NotificationCenter.default.removeObserver(self)
        surface.visibilityChanged = nil
        surface.geometryChanged = nil
        actions.arrangedSubviews.forEach { $0.removeFromSuperview() }
        stop()
    }

    deinit { dispose() }
}
