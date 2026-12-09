import Foundation

struct MobileARRequest: Codable {
    enum Operation: String, Codable { case check, place }
    let operation: Operation
}

struct MobileARResult: Codable {
    enum Availability: String, Codable { case ready, unsupported }
    let availability: Availability?
    let position: [Double]?

    init(availability: Availability) {
        self.availability = availability
        position = nil
    }

    init?(position: [Double]) {
        guard position.count == 3, position.allSatisfy(\.isFinite) else { return nil }
        availability = nil
        self.position = position
    }

    var wire: [String: Any] {
        if let availability { return ["availability": availability.rawValue] }
        if let position { return ["position": position] }
        return [:]
    }
}

struct MobileARCapabilities {
    let worldTracking: Bool
    let cameraPurpose: String?

    var availability: MobileARResult.Availability { worldTracking ? .ready : .unsupported }
    var placementUnavailable: String? {
        if !worldTracking { return "This device does not support ARKit world tracking." }
        if cameraPurpose?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty != false {
            return "This app has no camera purpose text for AR."
        }
        return nil
    }
}

// A placement is single-use. The UI serializes all calls, including provider
// callbacks, on the main thread.
final class MobileARPlacement {
    enum Authorization { case granted, prompt, denied }
    private enum Phase { case idle, authorizing, authorized, tracking, ended }
    private var phase = Phase.idle
    private var anchorID: UUID?
    private var anchor: MobileARResult?
    private let isActive: () -> Bool
    private let start: () -> Void
    private let stop: () -> Void
    private let report: (MobileServiceResult) -> Void

    init(isActive: @escaping () -> Bool, start: @escaping () -> Void, stop: @escaping () -> Void,
         report: @escaping (MobileServiceResult) -> Void) {
        self.isActive = isActive
        self.start = start
        self.stop = stop
        self.report = report
    }

    var isTracking: Bool { phase == .tracking }
    var canPlace: Bool { isTracking && anchorID == nil }

    func begin(_ authorization: Authorization, requestAccess: (@escaping (Bool) -> Void) -> Void) {
        guard phase == .idle else { return }
        guard isActive() else { cancel(); return }
        phase = .authorizing
        switch authorization {
        case .granted: authorized(true)
        case .denied: authorized(false)
        case .prompt: requestAccess { [weak self] in self?.authorized($0) }
        }
    }

    private func authorized(_ granted: Bool) {
        guard phase == .authorizing else { return }
        guard granted else {
            finish(MobileServiceResult(status: "denied", message: "Camera access is required to place an AR anchor."))
            return
        }
        phase = .authorized
        resume()
    }

    func resume() {
        guard phase == .authorized, isActive() else { return }
        phase = .tracking
        start()
    }

    func suspend(preservePermissionPrompt: Bool) {
        if preservePermissionPrompt, phase == .authorizing || phase == .authorized { return }
        cancel()
    }

    func expectAnchor(_ id: UUID) -> Bool {
        guard canPlace else { return false }
        anchorID = id
        return true
    }

    func observedAnchor(_ id: UUID, position: [Double]) -> Bool {
        guard isTracking, anchorID == id, anchor == nil else { return false }
        guard let result = MobileARResult(position: position) else {
            fail("ARKit returned an invalid anchor position.")
            return false
        }
        anchor = result
        return true
    }

    func removedAnchor(_ id: UUID) {
        guard isTracking, anchorID == id else { return }
        fail("ARKit lost the selected anchor.")
    }

    func complete() {
        guard isTracking, let anchor else { return }
        finish(MobileServiceResult(status: "completed", ar: anchor))
    }

    func cancel(_ message: String? = nil) {
        finish(MobileServiceResult(status: "cancelled", message: message))
    }

    func fail(_ message: String, cameraDenied: Bool = false) {
        guard isTracking else { return }
        finish(MobileServiceResult(status: cameraDenied ? "denied" : "failed", message: message))
    }

    private func finish(_ result: MobileServiceResult) {
        guard phase != .ended else { return }
        phase = .ended
        anchorID = nil
        anchor = nil
        stop()
        report(result)
    }
}
