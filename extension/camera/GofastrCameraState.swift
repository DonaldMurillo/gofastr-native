import Foundation

struct IOSCameraConfig: Decodable {
    enum Lens: String, Decodable { case back, front }
    enum Torch: String, Decodable { case off, on, auto }

    struct Focus: Decodable, Equatable {
        enum Mode: String, Decodable { case continuous = "continuous-auto", point, locked }
        let mode: Mode
        let pointX, pointY: Double?

        var valid: Bool {
            if mode != .point { return pointX == nil && pointY == nil }
            guard let pointX, let pointY else { return false }
            return (0...1).contains(pointX) && (0...1).contains(pointY)
        }
    }

    struct Exposure: Decodable {
        enum Mode: String, Decodable { case auto, locked }
        let mode: Mode
        var compensationEV: Double
    }

    // The host resolves destinations from its own validated event table.
    struct Action: Decodable {
        let id, label: String
        var key: String { "action." + id }
        var valid: Bool {
            !id.isEmpty && id != "." && id != ".." && id.utf8.count <= 64 &&
                id.utf8.allSatisfy { (48...57).contains($0) || (65...90).contains($0) ||
                    (97...122).contains($0) || [45, 46, 58, 95].contains($0) } &&
                !label.isEmpty && IOSCameraConfig.validText(label, limit: 64)
        }
    }

    let lens: Lens
    var zoom: Double
    var torch: Torch
    var focus: Focus
    var exposure: Exposure
    let allowZoom, allowTorch, allowFocus, allowExposure: Bool
    let heightDp: Int
    let label: String?
    let actions: [Action]?

    private enum CodingKeys: String, CodingKey {
        case lens, zoom, torch, focus, exposure, allowZoom, allowTorch, allowFocus, allowExposure
        case heightDp, label, actions
    }

    init(from decoder: Decoder) throws {
        let fields = try decoder.container(keyedBy: CodingKeys.self)
        lens = try fields.decode(Lens.self, forKey: .lens)
        zoom = try fields.decode(Double.self, forKey: .zoom)
        torch = try fields.decode(Torch.self, forKey: .torch)
        focus = try fields.decode(Focus.self, forKey: .focus)
        exposure = try fields.decode(Exposure.self, forKey: .exposure)
        allowZoom = try fields.decodeIfPresent(Bool.self, forKey: .allowZoom) ?? false
        allowTorch = try fields.decodeIfPresent(Bool.self, forKey: .allowTorch) ?? false
        allowFocus = try fields.decodeIfPresent(Bool.self, forKey: .allowFocus) ?? false
        allowExposure = try fields.decodeIfPresent(Bool.self, forKey: .allowExposure) ?? false
        heightDp = try fields.decode(Int.self, forKey: .heightDp)
        label = try fields.decodeIfPresent(String.self, forKey: .label)
        actions = try fields.decodeIfPresent([Action].self, forKey: .actions)
    }

    private static func validText(_ text: String, limit: Int) -> Bool {
        text.utf8.count <= limit && !text.unicodeScalars.contains { $0.properties.generalCategory == .control }
    }

    static func decode(_ payload: String) throws -> Self {
        guard payload.utf8.count <= MobileComponent.maximumPayloadBytes,
              let value = try? JSONDecoder().decode(Self.self, from: Data(payload.utf8)),
              (1...10).contains(value.zoom), (-4...4).contains(value.exposure.compensationEV),
              value.focus.valid, (160...640).contains(value.heightDp),
              validText(value.label ?? "", limit: 128) else { throw MobileComponentFailure.invalidPayload }
        let actions = value.actions ?? []
        guard actions.count <= 4, Set(actions.map(\.id)).count == actions.count,
              actions.allSatisfy(\.valid) else { throw MobileComponentFailure.invalidPayload }
        return value
    }

    mutating func tap(x: Double, y: Double) {
        guard allowFocus, x.isFinite, y.isFinite else { return }
        focus = Focus(mode: .point, pointX: min(1, max(0, x)), pointY: min(1, max(0, y)))
    }

    mutating func adjust(_ control: IOSCameraControl, limits: IOSCameraLimits) {
        switch control {
        case .zoomOut, .zoomIn:
            guard allowZoom, let range = limits.zoom else { return }
            zoom = range.bound(range.bound(zoom) + (control == .zoomIn ? 0.5 : -0.5))
        case .torch:
            guard allowTorch, limits.torch else { return }
            torch = torch == .on ? .off : .on
        case .darker, .brighter:
            guard allowExposure, let range = limits.exposure else { return }
            let current = range.bound(exposure.compensationEV)
            exposure.compensationEV = range.bound(current + (control == .brighter ? 0.5 : -0.5))
        }
    }
}

enum IOSCameraControl { case zoomOut, zoomIn, torch, darker, brighter }

private extension ClosedRange where Bound == Double {
    func bound(_ value: Double) -> Double { Swift.min(upperBound, Swift.max(lowerBound, value)) }
}

struct IOSCameraLimits {
    let zoom, exposure: ClosedRange<Double>?
    let torch, point: Bool

    init(minZoom: Double, maxZoom: Double, minEV: Double, maxEV: Double, torch: Bool, point: Bool) {
        func intersect(_ low: Double, _ high: Double, _ allowed: ClosedRange<Double>) -> ClosedRange<Double>? {
            guard low.isFinite, high.isFinite, low <= high, allowed.overlaps(low...high) else { return nil }
            return allowed.clamped(to: low...high)
        }
        zoom = intersect(minZoom, maxZoom, 1...10)
        exposure = intersect(minEV, maxEV, -4...4)
        self.torch = torch
        self.point = point
    }

    func zoomFactor(_ value: Double) -> Double? { zoom?.bound(value) }
    func bias(_ value: Double) -> Double? { exposure?.bound(value) }
}

enum IOSCameraPhotoPriority {
    case systemDefault, speed

    init(exposureLocked: Bool) {
        self = exposureLocked ? .speed : .systemDefault
    }
}

struct IOSCameraStill {
    static let maxBytes = 1 << 20
    let jpeg: Data

    init?(jpeg: Data) {
        guard (1...Self.maxBytes).contains(jpeg.count) else { return nil }
        self.jpeg = jpeg
    }
}
