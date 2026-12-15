import UIKit

/// viewport/v1: the window's logical size and layout class. The host sends
/// it with hello and open, and a screen sends a viewport command once a
/// rotation or resize settles, so Go screens can choose a phone, tablet or
/// landscape layout. Sizes are rounded to whole points so layout passes
/// that only move by a fraction of a point are not reported.
struct MobileViewport: Equatable {
    static let capability = "viewport/v1"
    /// How long a resize must hold still before Go hears it.
    static let settleDelay: TimeInterval = 0.15

    let width: Int
    let height: Int
    let scale: Double
    let deviceClass: String

    init?(width: CGFloat, height: CGFloat, scale: CGFloat, deviceClass: String) {
        guard width.isFinite, height.isFinite, scale.isFinite else { return nil }
        let roundedWidth = Int(width.rounded()), roundedHeight = Int(height.rounded())
        guard roundedWidth > 0, roundedHeight > 0, roundedWidth <= 16384, roundedHeight <= 16384,
              ["phone", "tablet", "desktop", "foldable"].contains(deviceClass) else { return nil }
        self.width = roundedWidth
        self.height = roundedHeight
        self.scale = (min(max(Double(scale), 1), 6) * 100).rounded() / 100
        self.deviceClass = deviceClass
    }

    init?(size: CGSize, scale: CGFloat, idiom: UIUserInterfaceIdiom) {
        self.init(width: size.width, height: size.height, scale: scale, deviceClass: Self.deviceClass(for: idiom))
    }

    static func deviceClass(for idiom: UIUserInterfaceIdiom) -> String {
        switch idiom {
        case .pad: return "tablet"
        case .mac: return "desktop"
        default: return "phone"
        }
    }

    var orientation: String { width > height ? "landscape" : "portrait" }

    var sizeClass: String { width >= 840 ? "expanded" : width >= 600 ? "medium" : "compact" }

    var wire: [String: Any] {
        ["width": width, "height": height, "orientation": orientation, "sizeClass": sizeClass,
         "deviceClass": deviceClass, "scale": scale]
    }

    /// The viewport of view's window, or of the app's key window before a
    /// screen is shown.
    static func current(in view: UIView?) -> MobileViewport? {
        let window = view?.window ?? UIApplication.shared.connectedScenes
            .compactMap { $0 as? UIWindowScene }
            .flatMap(\.windows)
            .first { $0.isKeyWindow }
        guard let window else { return nil }
        return MobileViewport(size: window.bounds.size, scale: window.traitCollection.displayScale,
                              idiom: UIDevice.current.userInterfaceIdiom)
    }

    /// Adds the viewport to an outgoing command: to the hello when it
    /// advertises viewport/v1, and to open commands once Go accepted it.
    static func attach(_ viewport: MobileViewport?, to payload: inout [String: Any], negotiated: [String: String]?) -> Bool {
        guard let viewport, let kind = payload["kind"] as? String else { return false }
        switch kind {
        case "hello":
            guard var hello = payload["hello"] as? [String: Any],
                  (hello["capabilities"] as? [String: String])?[capability] == "available" else { return false }
            hello["viewport"] = viewport.wire
            payload["hello"] = hello
            return true
        case "open", "open-collection":
            guard negotiated?[capability] == "available" else { return false }
            payload["viewport"] = viewport.wire
            return true
        default:
            return false
        }
    }
}

extension MobileHost {
    /// Records the window's latest viewport and reports whether Go has not
    /// heard it yet.
    func observeViewport(_ next: MobileViewport) -> Bool {
        viewport = next
        return isConnected && supports(MobileViewport.capability) && next != reportedViewport
    }

    /// The viewport to send with a screen's viewport command, marked as
    /// reported, or nil when Go already has it.
    func takeViewportReport() -> MobileViewport? {
        guard isConnected, supports(MobileViewport.capability), let viewport, viewport != reportedViewport else { return nil }
        reportedViewport = viewport
        return viewport
    }

    /// Tells Go the connection's viewport without rendering a screen.
    func reportViewport() {
        guard let viewport = takeViewportReport() else { return }
        command(["kind": "viewport", "viewport": viewport.wire]) { _ in }
    }
}
