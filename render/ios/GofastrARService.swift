import UIKit
import ARKit
import AVFoundation

enum MobileARWorld {
    static var supported: Bool {
        #if targetEnvironment(simulator)
        false
        #else
        ARWorldTrackingConfiguration.isSupported
        #endif
    }

    static var capabilities: MobileARCapabilities {
        MobileARCapabilities(worldTracking: supported,
                             cameraPurpose: Bundle.main.object(forInfoDictionaryKey: "NSCameraUsageDescription") as? String)
    }

    static func surface(in view: ARSCNView, at point: CGPoint, alignment: ARRaycastQuery.TargetAlignment) -> ARRaycastResult? {
        guard let query = view.raycastQuery(from: point, allowing: .existingPlaneGeometry, alignment: alignment) else { return nil }
        return view.session.raycast(query).first
    }
}

final class MobileARPlacementController: UIViewController, ARSCNViewDelegate {
    private static let anchorName = "gofastr.ar.placement"
    private weak var sourceWindow: UIWindow?
    private var sceneView: ARSCNView?
    private var observers: [NSObjectProtocol] = []
    private let status = UILabel()
    private let placeButton = UIButton(type: .system)
    private let doneButton = UIButton(type: .system)
    private let reticle = UIImageView(image: UIImage(systemName: "plus"))
    private let report: (MobileServiceResult) -> Void
    private lazy var placement = MobileARPlacement(
        isActive: { [weak self] in self?.active == true },
        start: { [weak self] in self?.startTracking() },
        stop: { [weak self] in self?.stopTracking() },
        report: report
    )

    init(window: UIWindow, report: @escaping (MobileServiceResult) -> Void) {
        sourceWindow = window
        self.report = report
        super.init(nibName: nil, bundle: nil)
        modalPresentationStyle = .fullScreen
    }

    required init?(coder: NSCoder) { nil }

    private var active: Bool {
        guard let window = sourceWindow, viewIfLoaded?.window === window else { return false }
        return window.windowScene?.activationState == .foregroundActive ||
            (window.windowScene == nil && UIApplication.shared.applicationState == .active)
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black
        view.accessibilityIdentifier = "native.ar.placement"
        status.text = "Waiting for camera access…"
        status.font = .preferredFont(forTextStyle: .body)
        status.numberOfLines = 0
        status.adjustsFontForContentSizeCategory = true
        status.accessibilityIdentifier = "native.ar.placement.status"
        configure(placeButton, title: "Place at center", action: #selector(placeAtCenter))
        configure(doneButton, title: "Done", action: #selector(done))
        placeButton.isEnabled = false
        doneButton.isEnabled = false
        let cancelButton = UIButton(type: .system)
        configure(cancelButton, title: "Cancel", action: #selector(cancelTapped))
        let buttons = UIStackView(arrangedSubviews: [cancelButton, doneButton])
        buttons.distribution = .fillEqually
        let controls = UIStackView(arrangedSubviews: [status, placeButton, buttons])
        controls.axis = .vertical
        controls.spacing = 8
        controls.isLayoutMarginsRelativeArrangement = true
        controls.layoutMargins = UIEdgeInsets(top: 12, left: 16, bottom: 12, right: 16)
        controls.backgroundColor = .systemBackground
        controls.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(controls)

        reticle.tintColor = .white
        reticle.isAccessibilityElement = false
        reticle.isHidden = true
        reticle.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(reticle)
        NSLayoutConstraint.activate([
            controls.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            controls.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            controls.bottomAnchor.constraint(equalTo: view.safeAreaLayoutGuide.bottomAnchor),
            reticle.centerXAnchor.constraint(equalTo: view.centerXAnchor),
            reticle.centerYAnchor.constraint(equalTo: view.centerYAnchor),
            reticle.widthAnchor.constraint(equalToConstant: 24),
            reticle.heightAnchor.constraint(equalToConstant: 24)
        ])
        observeLifecycle()
    }

    private func configure(_ button: UIButton, title: String, action: Selector) {
        button.setTitle(title, for: .normal)
        button.titleLabel?.font = .preferredFont(forTextStyle: .body)
        button.titleLabel?.adjustsFontForContentSizeCategory = true
        button.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
        button.addTarget(self, action: action, for: .touchUpInside)
    }

    private func observeLifecycle() {
        let scene = sourceWindow?.windowScene
        let resume = scene == nil ? UIApplication.didBecomeActiveNotification : UIScene.didActivateNotification
        let inactive = scene == nil ? UIApplication.willResignActiveNotification : UIScene.willDeactivateNotification
        let background = scene == nil ? UIApplication.didEnterBackgroundNotification : UIScene.didEnterBackgroundNotification
        let center = NotificationCenter.default
        observers.append(center.addObserver(forName: resume, object: scene, queue: .main) { [weak self] _ in
            self?.placement.resume()
        })
        observers.append(center.addObserver(forName: inactive, object: scene, queue: .main) { [weak self] _ in
            self?.suspend(preservePermissionPrompt: true)
        })
        observers.append(center.addObserver(forName: background, object: scene, queue: .main) { [weak self] _ in
            self?.cancel()
        })
        if let scene {
            observers.append(center.addObserver(forName: UIScene.didDisconnectNotification, object: scene, queue: .main) { [weak self] _ in
                self?.cancel()
            })
        }
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        let authorization: MobileARPlacement.Authorization
        switch AVCaptureDevice.authorizationStatus(for: .video) {
        case .authorized: authorization = .granted
        case .notDetermined: authorization = .prompt
        default: authorization = .denied
        }
        placement.begin(authorization) { granted in
            AVCaptureDevice.requestAccess(for: .video) { allowed in
                DispatchQueue.main.async { granted(allowed) }
            }
        }
    }

    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        cancel()
    }

    func suspend(preservePermissionPrompt: Bool) {
        placement.suspend(preservePermissionPrompt: preservePermissionPrompt)
    }

    func cancel() { placement.cancel() }
    @objc private func cancelTapped() { cancel() }
    @objc private func done() {
        guard active else { cancel(); return }
        placement.complete()
    }

    private func startTracking() {
        let sceneView = ARSCNView(frame: view.bounds)
        sceneView.scene = SCNScene()
        sceneView.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        sceneView.accessibilityElementsHidden = true
        sceneView.addGestureRecognizer(UITapGestureRecognizer(target: self, action: #selector(tapped(_:))))
        sceneView.delegate = self
        self.sceneView = sceneView
        view.insertSubview(sceneView, at: 0)
        reticle.isHidden = false
        status.text = "Move your device slowly to find a surface."
        placeButton.isEnabled = true
        let configuration = ARWorldTrackingConfiguration()
        configuration.planeDetection = [.horizontal, .vertical]
        sceneView.session.run(configuration)
    }

    private func stopTracking() {
        observers.forEach(NotificationCenter.default.removeObserver)
        observers.removeAll()
        guard let sceneView else { return }
        self.sceneView = nil
        sceneView.delegate = nil
        sceneView.session.pause()
        sceneView.scene = SCNScene()
        sceneView.removeFromSuperview()
    }

    @objc private func tapped(_ gesture: UITapGestureRecognizer) {
        guard let sceneView else { return }
        place(at: gesture.location(in: sceneView), in: sceneView)
    }

    @objc private func placeAtCenter() {
        guard let sceneView else { return }
        place(at: CGPoint(x: sceneView.bounds.midX, y: sceneView.bounds.midY), in: sceneView)
    }

    private func place(at point: CGPoint, in sceneView: ARSCNView) {
        guard placement.canPlace, active else { return }
        guard case .normal? = sceneView.session.currentFrame?.camera.trackingState,
              let hit = MobileARWorld.surface(in: sceneView, at: point, alignment: .any) else {
            status.text = "No tracked surface here. Move your device and try again."
            UIAccessibility.post(notification: .announcement, argument: status.text)
            return
        }
        let anchor = ARAnchor(name: Self.anchorName, transform: hit.worldTransform)
        guard placement.expectAnchor(anchor.identifier) else { return }
        placeButton.isEnabled = false
        status.text = "Adding anchor…"
        sceneView.session.add(anchor: anchor)
    }

    func renderer(_ renderer: SCNSceneRenderer, nodeFor anchor: ARAnchor) -> SCNNode? {
        guard anchor.name == Self.anchorName else { return nil }
        let marker = SCNSphere(radius: 0.035)
        marker.firstMaterial?.lightingModel = .constant
        marker.firstMaterial?.diffuse.contents = UIColor.systemYellow
        return SCNNode(geometry: marker)
    }

    func renderer(_ renderer: SCNSceneRenderer, didAdd node: SCNNode, for anchor: ARAnchor) {
        guard anchor.name == Self.anchorName, let view = renderer as? ARSCNView else { return }
        let id = anchor.identifier
        let translation = anchor.transform.columns.3
        fromSession(view.session) { controller in
            guard controller.placement.observedAnchor(id, position: [Double(translation.x), Double(translation.y), Double(translation.z)]) else { return }
            controller.doneButton.isEnabled = true
            controller.reticle.isHidden = true
            controller.status.text = "Anchor placed. Choose Done to return its position."
            UIAccessibility.post(notification: .announcement, argument: controller.status.text)
        }
    }

    func renderer(_ renderer: SCNSceneRenderer, didRemove node: SCNNode, for anchor: ARAnchor) {
        guard anchor.name == Self.anchorName, let view = renderer as? ARSCNView else { return }
        let id = anchor.identifier
        fromSession(view.session) { $0.placement.removedAnchor(id) }
    }

    func sessionWasInterrupted(_ session: ARSession) {
        fromSession(session) { $0.placement.cancel("AR was interrupted. Choose Place an anchor to try again.") }
    }

    func session(_ session: ARSession, didFailWithError error: Error) {
        let denied = (error as? ARError)?.code == .cameraUnauthorized
        let message = denied ? "Camera access is required to place an AR anchor." : "AR stopped: \(error.localizedDescription)"
        fromSession(session) { $0.placement.fail(message, cameraDenied: denied) }
    }

    private func fromSession(_ session: ARSession, handle: @escaping (MobileARPlacementController) -> Void) {
        let work = { [weak self, weak session] in
            guard let self, let session, self.sceneView?.session === session else { return }
            handle(self)
        }
        if Thread.isMainThread { work() }
        else { DispatchQueue.main.async(execute: work) }
    }
}
