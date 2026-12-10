package ios

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/ar"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestARServiceSwiftContract(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	requests := []nativeui.ServiceRequest{
		{ID: "check", AR: &ar.Request{Operation: ar.Check}},
		{ID: "place", AR: &ar.Request{Operation: ar.Place}},
	}
	data, err := json.Marshal(requests)
	if err != nil {
		t.Fatal(err)
	}
	wire := filepath.Join(directory, "ar-requests.json")
	if err := os.WriteFile(wire, data, 0o600); err != nil {
		t.Fatal(err)
	}
	sources := swiftSources(t, directory, Sources, rendererSourceFiles...)
	compileRunChecks(t, directory, "ar-service", "import Foundation\n"+draftDTOs(t)+arServiceChecks,
		"compile AR service", "run AR wire and lifecycle checks", sources, []string{wire})
}

func TestARServiceSourceWiring(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`operations["ar/v1"] = ["check"]`,
			`if MobileARWorld.capabilities.placementUnavailable == nil { operations["ar/v1"]?.append("place") }`,
			"host.foreground.suspendAR(preservePermissionPrompt: preservePermissionPrompts)",
		},
		"GofastrServiceRunner.swift": {
			`"ar/v1": "available"`,
			"if !nativeServices, request.network != nil || request.deviceInfo != nil || request.speech != nil || request.openURL != nil || request.ar != nil",
			"if let ar = request.ar { performAR(ar, token: token); return }",
			"let placement = MobileARPlacementController(window: window)",
			"if let ar = controller as? MobileARPlacementController { ar.cancel(); return }",
		},
		"GofastrForeground.swift": {"runner.cancel()"},
		"GofastrARService.swift": {
			"#if targetEnvironment(simulator)", "ARWorldTrackingConfiguration.isSupported",
			`"NSCameraUsageDescription"`,
			`placement.begin(authorization)`, "configuration.planeDetection = [.horizontal, .vertical]",
			"allowing: .existingPlaneGeometry", "placement.expectAnchor(anchor.identifier)",
			"sceneView.session.add(anchor: anchor)", "placement.observedAnchor(id, position:",
			"sessionWasInterrupted", "self.sceneView?.session === session else { return }",
		},
	}, "%s is missing AR wiring")
	service := readSource(t, Sources, "GofastrARService.swift")
	prompt := "AVCaptureDevice.requestAccess(for: .video)"
	if strings.Count(service, prompt) != 1 || strings.Index(service, prompt) < strings.Index(service, "override func viewDidAppear(") {
		t.Fatal("camera permission must originate in the visible placement controller")
	}
	extension := readSource(t, os.DirFS("../../extension/arkit"), "GofastrAR.swift")
	requireTokens(t, extension, "scene component lost its independent implementation",
		`static let name = "gofastr.arkit/v1"`, "MobileARWorld.surface(in: arView", "makeFixtureScene()")
}

// Exercise the privacy and settlement wiring on hosts without an iOS SDK.
func TestARServicePrivacyAndSettlement(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrServiceRunner.swift": {
			`if let ar = controller as? MobileARPlacementController {
            ar.suspend(preservePermissionPrompt: preservePermissionPrompt)
        } else {
            cancel()
        }`,
			`if request.operation == .check {
            finish(token, MobileServiceResult(status: "completed", ar: MobileARResult(availability: capabilities.availability)))
            return
        }`,
			`if let unavailable = capabilities.placementUnavailable {
            finish(token, MobileServiceResult(status: "unsupported", message: unavailable))
            return
        }`,
			`guard let presenter, let window = presenter.viewIfLoaded?.window,
              presenter.presentedViewController == nil else {
            finish(token, MobileServiceResult(status: "cancelled", message: "The AR screen is no longer visible."))
            return
        }`,
		},
		"GofastrARPlacement.swift": {
			`guard position.count == 3, position.allSatisfy(\.isFinite) else { return nil }`,
			`var placementUnavailable: String? {
        if !worldTracking { return "This device does not support ARKit world tracking." }
        if cameraPurpose?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty != false {
            return "This app has no camera purpose text for AR."
        }
        return nil
    }`,
			`guard phase == .idle else { return }
        guard isActive() else { cancel(); return }
        phase = .authorizing`,
			`private func authorized(_ granted: Bool) {
        guard phase == .authorizing else { return }`,
			`guard phase == .authorized, isActive() else { return }
        phase = .tracking
        start()`,
			`if preservePermissionPrompt, phase == .authorizing || phase == .authorized { return }
        cancel()`,
			`guard isTracking, anchorID == id, anchor == nil else { return false }`,
			`func removedAnchor(_ id: UUID) {
        guard isTracking, anchorID == id else { return }
        fail("ARKit lost the selected anchor.")`,
			`func fail(_ message: String, cameraDenied: Bool = false) {
        guard isTracking else { return }`,
			`guard phase != .ended else { return }
        phase = .ended`,
			`stop()
        report(result)`,
		},
		"GofastrARService.swift": {
			`private lazy var placement = MobileARPlacement(
        isActive: { [weak self] in self?.active == true },
        start: { [weak self] in self?.startTracking() },
        stop: { [weak self] in self?.stopTracking() },
        report: report
    )`,
			`private var active: Bool {
        guard let window = sourceWindow, viewIfLoaded?.window === window else { return false }
        return window.windowScene?.activationState == .foregroundActive ||
            (window.windowScene == nil && UIApplication.shared.applicationState == .active)
    }`,
			`let resume = scene == nil ? UIApplication.didBecomeActiveNotification : UIScene.didActivateNotification`,
			`let inactive = scene == nil ? UIApplication.willResignActiveNotification : UIScene.willDeactivateNotification`,
			`let background = scene == nil ? UIApplication.didEnterBackgroundNotification : UIScene.didEnterBackgroundNotification`,
			`observers.append(center.addObserver(forName: resume, object: scene, queue: .main) { [weak self] _ in
            self?.placement.resume()
        })`,
			`observers.append(center.addObserver(forName: inactive, object: scene, queue: .main) { [weak self] _ in
            self?.suspend(preservePermissionPrompt: true)
        })`,
			`observers.append(center.addObserver(forName: background, object: scene, queue: .main) { [weak self] _ in
            self?.cancel()
        })`,
			`observers.append(center.addObserver(forName: UIScene.didDisconnectNotification, object: scene, queue: .main) { [weak self] _ in
                self?.cancel()
            })`,
			`override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        cancel()
    }`,
			`@objc private func done() {
        guard active else { cancel(); return }
        placement.complete()`,
			`private func stopTracking() {
        observers.forEach(NotificationCenter.default.removeObserver)
        observers.removeAll()
        guard let sceneView else { return }
        self.sceneView = nil
        sceneView.delegate = nil
        sceneView.session.pause()
        sceneView.scene = SCNScene()
        sceneView.removeFromSuperview()`,
			`private func place(at point: CGPoint, in sceneView: ARSCNView) {
        guard placement.canPlace, active else { return }`,
		},
		"GofastrForeground.swift": {
			`guard model.ar?.operation == .place, !reported else { return }
        if started {
            runner.suspendAR(preservePermissionPrompt: preservePermissionPrompt)
        } else {
            reported = true
            respond(MobileServiceResult(status: "cancelled"))
        }`,
		},
	}, "%s lost an AR privacy or settlement guard")
}

const arServiceChecks = `
final class PlacementFixture {
    var active = true
    var permission: ((Bool) -> Void)?
    var events: [String] = []
    var results: [MobileServiceResult] = []
    lazy var placement: MobileARPlacement = MobileARPlacement(
        isActive: { [unowned self] in self.active },
        start: { [unowned self] in self.events.append("start") },
        stop: { [unowned self] in self.events.append("stop") },
        report: { [unowned self] result in
            precondition(self.events.last == "stop")
            precondition(!self.placement.isTracking)
            self.events.append(result.status)
            self.results.append(result)
        }
    )

    func begin(_ authorization: MobileARPlacement.Authorization = .prompt) {
        placement.begin(authorization) { self.permission = $0 }
    }
}

@main struct Checks {
    static func main() throws {
        let requests = try JSONDecoder().decode([MobileServiceRequest].self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        for request in requests { try request.validate() }
        precondition(requests[0].ar?.operation == .check && requests[1].ar?.operation == .place)
        for json in [
            #"{"id":"ar","ar":{"operation":"wrong"}}"#,
            #"{"id":"ar","ar":{"operation":"check"},"clipboard":{"text":"text"}}"#
        ] {
            do {
                try JSONDecoder().decode(MobileServiceRequest.self, from: Data(json.utf8)).validate()
                preconditionFailure("Accepted invalid AR request")
            } catch {}
        }

        let unavailable = MobileARCapabilities(worldTracking: false, cameraPurpose: "Place one anchor.")
        let unconfigured = MobileARCapabilities(worldTracking: true, cameraPurpose: " \n")
        let ready = MobileARCapabilities(worldTracking: true, cameraPurpose: "Place one anchor.")
        precondition(unavailable.availability == .unsupported && unavailable.placementUnavailable != nil)
        precondition(unconfigured.availability == .ready && unconfigured.placementUnavailable != nil)
        precondition(ready.availability == .ready && ready.placementUnavailable == nil)
        let check = MobileServiceResult(status: "completed", ar: MobileARResult(availability: unavailable.availability))
        let decoded = try JSONDecoder().decode(MobileServiceResult.self, from: Data(check.json.utf8))
        precondition(decoded.ar?.availability == .unsupported && decoded.ar?.position == nil)
        precondition(MobileServiceResult(status: "cancelled", ar: check.ar).wire["ar"] == nil)

        let id = UUID()
        let selected = PlacementFixture()
        selected.begin()
        precondition(selected.permission != nil && selected.events.isEmpty)
        selected.active = false
        selected.placement.suspend(preservePermissionPrompt: true)
        selected.permission?(true)
        precondition(selected.events.isEmpty)
        selected.active = true
        selected.placement.resume()
        selected.placement.resume()
        precondition(selected.events == ["start"])
        precondition(selected.placement.expectAnchor(id))
        precondition(!selected.placement.expectAnchor(UUID()))
        selected.placement.complete()
        precondition(!selected.placement.observedAnchor(UUID(), position: [1, 2, 3]))
        precondition(selected.results.isEmpty)
        precondition(selected.placement.observedAnchor(id, position: [1, -2, 3]))
        precondition(!selected.placement.observedAnchor(id, position: [1, 2, 3]))
        selected.placement.complete()
        selected.placement.cancel()
        precondition(selected.events == ["start", "stop", "completed"])
        let placed = try JSONDecoder().decode(MobileServiceResult.self, from: Data(selected.results[0].json.utf8))
        precondition(placed.ar?.position == [1, -2, 3] && placed.ar?.availability == nil)

        let denied = PlacementFixture()
        denied.begin()
        denied.permission?(false)
        denied.permission?(true)
        precondition(denied.events == ["stop", "denied"] && denied.results[0].ar == nil)
        let hidden = PlacementFixture()
        hidden.active = false
        hidden.begin()
        precondition(hidden.permission == nil && hidden.events == ["stop", "cancelled"])

        let pending = PlacementFixture()
        pending.begin()
        pending.placement.suspend(preservePermissionPrompt: false)
        pending.permission?(true)
        pending.placement.resume()
        precondition(pending.events == ["stop", "cancelled"] && pending.results[0].ar == nil)

        for end in ["interruption", "dismissal", "deactivation", "error", "unauthorized", "removed", "invalid"] {
            let running = PlacementFixture()
            running.begin(.granted)
            precondition(running.permission == nil && running.placement.expectAnchor(id))
            switch end {
            case "interruption": running.placement.cancel("Interrupted.")
            case "dismissal":
                precondition(running.placement.observedAnchor(id, position: [1, 2, 3]))
                running.placement.cancel()
            case "deactivation": running.placement.suspend(preservePermissionPrompt: true)
            case "error": running.placement.fail("Failed.")
            case "unauthorized": running.placement.fail("Camera access is off.", cameraDenied: true)
            case "removed": running.placement.removedAnchor(id)
            default: precondition(!running.placement.observedAnchor(id, position: [1, 2, .infinity]))
            }
            precondition(!running.placement.observedAnchor(id, position: [1, 2, 3]))
            running.placement.complete()
            let status = end == "unauthorized" ? "denied" : ["error", "removed", "invalid"].contains(end) ? "failed" : "cancelled"
            precondition(running.events == ["start", "stop", status] && running.results[0].ar == nil)
        }
    }
}
`
