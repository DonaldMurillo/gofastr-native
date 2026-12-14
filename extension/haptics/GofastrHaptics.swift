import Foundation

/// A validated gofastr.haptics/v1 request. Go validates it first; the adapter
/// checks it again so a malformed payload never reaches UIKit.
struct GofastrHapticsRequest: Equatable {
    static let impactStyles: Set<String> = ["light", "medium", "heavy", "rigid", "soft"]
    static let styles: Set<String> = impactStyles.union(["selection", "success", "warning", "error"])

    let style: String
    /// nil means the platform default intensity.
    let intensity: Double?

    init?(_ payload: String) {
        guard !payload.isEmpty, payload.utf8.count <= 8192,
              let body = try? JSONSerialization.jsonObject(with: Data(payload.utf8)) as? [String: Any],
              Set(body.keys).isSubset(of: ["style", "intensity"]),
              let style = body["style"] as? String, Self.styles.contains(style) else { return nil }
        self.style = style
        guard let raw = body["intensity"], !(raw is NSNull) else {
            intensity = nil
            return
        }
        // JSONSerialization bridges booleans to NSNumber too.
        guard let number = raw as? NSNumber, CFGetTypeID(number) != CFBooleanGetTypeID() else { return nil }
        let value = number.doubleValue
        guard value.isFinite, value >= 0, value <= 1,
              value == 0 || Self.impactStyles.contains(style) else { return nil }
        intensity = value == 0 ? nil : value
    }
}

#if canImport(UIKit)
import UIKit
import CoreHaptics

enum GofastrHaptics: MobileServiceExtensionFactory {
    static let name = "gofastr.haptics/v1"

    /// Keeps the last generator alive until the next request so the Taptic
    /// Engine is not released mid-pattern.
    @MainActor private static var retained: UIFeedbackGenerator?

    static func capabilities() -> [String: String] { [name: "available"] }

    static func perform(payload: String, presenter: UIViewController?,
                        respond: @escaping (MobileServiceExtensionResult) -> Void) {
        let context = MobileServiceExtensionContext(admittedAction: false, isForegroundActive: {
            UIApplication.shared.applicationState == .active
        })
        perform(payload: payload, presenter: presenter, context: context, respond: respond)
    }

    static func perform(payload: String, presenter: UIViewController?, context: MobileServiceExtensionContext,
                        respond: @escaping (MobileServiceExtensionResult) -> Void) {
        MainActor.assumeIsolated {
            guard let request = GofastrHapticsRequest(payload) else {
                respond(.failed("The haptics request is invalid."))
                return
            }
            // Feedback in the background never plays, and iPads and the
            // simulator have no haptic actuator: report that honestly.
            guard context.isForegroundActive(), CHHapticEngine.capabilitiesForHardware().supportsHaptics else {
                respond(.completed(#"{"played":false}"#))
                return
            }
            play(request)
            respond(.completed(#"{"played":true}"#))
        }
    }

    @MainActor private static func play(_ request: GofastrHapticsRequest) {
        switch request.style {
        case "selection":
            let generator = UISelectionFeedbackGenerator()
            generator.prepare()
            generator.selectionChanged()
            retained = generator
        case "success", "warning", "error":
            let generator = UINotificationFeedbackGenerator()
            generator.prepare()
            let type: UINotificationFeedbackGenerator.FeedbackType =
                request.style == "success" ? .success : request.style == "warning" ? .warning : .error
            generator.notificationOccurred(type)
            retained = generator
        default:
            let style: UIImpactFeedbackGenerator.FeedbackStyle
            switch request.style {
            case "light": style = .light
            case "heavy": style = .heavy
            case "rigid": style = .rigid
            case "soft": style = .soft
            default: style = .medium
            }
            let generator = UIImpactFeedbackGenerator(style: style)
            generator.prepare()
            if let intensity = request.intensity {
                generator.impactOccurred(intensity: CGFloat(intensity))
            } else {
                generator.impactOccurred()
            }
            retained = generator
        }
    }
}
#endif
