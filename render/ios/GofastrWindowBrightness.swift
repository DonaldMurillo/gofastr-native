import Foundation

struct MobileWindowBrightnessRequest: Codable {
    let operation: String
    var percent: Int? = nil

    func validate() throws {
        switch operation {
        case "set":
            guard let percent, (0...100).contains(percent) else {
                throw MobileServiceFailure.invalid
            }
        case "reset":
            guard percent == nil else {
                throw MobileServiceFailure.invalid
            }
        default:
            throw MobileServiceFailure.unsupported
        }
    }
}

/// Manages temporary display-level brightness overrides on iOS on the main thread.
///
/// iOS exposes display-wide brightness (`UIWindowScene.screen.brightness`) rather
/// than a per-window brightness attribute. To protect user preferences:
/// - Only full-screen active foreground screens may apply an override.
/// - Repeated overrides on the same screen preserve the original user baseline.
/// - Any subsequent user or system brightness change (observed via notification
///   or brightness drift beyond `comparisonTolerance`) yields ownership so reset,
///   navigation, backgrounding, or stop never overwrites the user's newer setting.
final class MobileWindowBrightnessController {
    static let comparisonTolerance: Double = 0.005

    private var owner: AnyHashable?
    private var baselineBrightness: Double?
    private var appliedBrightness: Double?
    private var targetBrightness: Double?
    private var writing = false
    private var userModifiedSinceApply = false

    static func advertisedOperations(supportsDisplayBrightness: Bool) -> [String] {
        supportsDisplayBrightness ? ["set", "reset"] : []
    }

    var hasActiveOverride: Bool { owner != nil && baselineBrightness != nil }

    func isOwned(by owner: AnyHashable) -> Bool {
        self.owner == owner && baselineBrightness != nil
    }

    /// Called when the OS reports an external brightness change notification.
    func externalBrightnessChanged(current: Double?) {
        guard !writing, owner != nil else { return }
        if let current {
            let matchesApplied = appliedBrightness.map { abs(current - $0) <= Self.comparisonTolerance } ?? false
            let matchesTarget = targetBrightness.map { abs(current - $0) <= Self.comparisonTolerance } ?? false
            if matchesApplied || matchesTarget {
                appliedBrightness = current
                return
            }
        }
        owner = nil
        baselineBrightness = nil
        appliedBrightness = nil
        targetBrightness = nil
        userModifiedSinceApply = true
    }

    func perform(_ request: MobileWindowBrightnessRequest,
                 owner: AnyHashable,
                 canApply: Bool,
                 supportsDisplayBrightness: Bool,
                 isFullScreenScene: Bool,
                 hasScreen: Bool = true,
                 readBrightness: () -> Double,
                 writeBrightness: (Double) -> Void) -> MobileServiceResult {
        guard canApply else {
            return MobileServiceResult(status: "cancelled", message: "The screen no longer has foreground focus.")
        }
        guard supportsDisplayBrightness, hasScreen else {
            return MobileServiceResult(status: "unsupported", message: "Display brightness adjustment is unavailable on this platform.")
        }
        switch request.operation {
        case "set":
            guard isFullScreenScene else {
                return MobileServiceResult(status: "unsupported", message: "iOS cannot change display brightness while sharing the screen with other apps.")
            }
            guard let percent = request.percent, (0...100).contains(percent) else {
                return MobileServiceResult(status: "failed", message: "Enter a brightness from 0 to 100%.")
            }
            let current = readBrightness()
            let hasUnmodifiedBaseline = self.owner != nil
                && baselineBrightness != nil
                && (appliedBrightness.map { abs(current - $0) <= Self.comparisonTolerance } == true
                    || targetBrightness.map { abs(current - $0) <= Self.comparisonTolerance } == true)
            if !hasUnmodifiedBaseline {
                baselineBrightness = current
            }
            let target = Double(percent) / 100.0
            writing = true
            writeBrightness(target)
            let observed = readBrightness()
            writing = false
            self.owner = owner
            self.appliedBrightness = observed
            self.targetBrightness = target
            self.userModifiedSinceApply = false
            return MobileServiceResult(status: "completed", message: "Display brightness set to \(percent)% while this screen stays active.")
        case "reset":
            guard request.percent == nil else {
                return MobileServiceResult(status: "failed", message: "Reset takes no brightness value.")
            }
            if self.owner == nil {
                if userModifiedSinceApply {
                    userModifiedSinceApply = false
                    return MobileServiceResult(status: "completed", message: "Display brightness left at the current user setting.")
                }
                return MobileServiceResult(status: "completed", message: "Display brightness restored.")
            }
            let restored = restoreIfUnmodified(readBrightness: readBrightness, writeBrightness: writeBrightness)
            return MobileServiceResult(
                status: "completed",
                message: restored
                    ? "Display brightness restored."
                    : "Display brightness left at the current user setting."
            )
        default:
            return MobileServiceResult(status: "unsupported", message: "This brightness operation is unavailable.")
        }
    }

    func release(owner: AnyHashable,
                 readBrightness: () -> Double,
                 writeBrightness: (Double) -> Void) {
        guard self.owner == owner else { return }
        _ = restoreIfUnmodified(readBrightness: readBrightness, writeBrightness: writeBrightness)
    }

    func releaseAll(readBrightness: () -> Double,
                    writeBrightness: (Double) -> Void) {
        if owner != nil {
            _ = restoreIfUnmodified(readBrightness: readBrightness, writeBrightness: writeBrightness)
        }
        userModifiedSinceApply = false
    }

    func recheckFullScreenEligibility(isFullScreenScene: Bool,
                                      readBrightness: () -> Double,
                                      writeBrightness: (Double) -> Void) {
        guard !isFullScreenScene, owner != nil else { return }
        _ = restoreIfUnmodified(readBrightness: readBrightness, writeBrightness: writeBrightness)
    }

    @discardableResult
    private func restoreIfUnmodified(readBrightness: () -> Double,
                                     writeBrightness: (Double) -> Void) -> Bool {
        let savedBaseline = baselineBrightness
        let savedApplied = appliedBrightness
        let savedTarget = targetBrightness
        owner = nil
        baselineBrightness = nil
        appliedBrightness = nil
        targetBrightness = nil
        userModifiedSinceApply = false
        guard let savedBaseline else { return false }
        let current = readBrightness()
        let matchesApplied = savedApplied.map { abs(current - $0) <= Self.comparisonTolerance } ?? false
        let matchesTarget = savedTarget.map { abs(current - $0) <= Self.comparisonTolerance } ?? false
        guard matchesApplied || matchesTarget else {
            return false
        }
        writing = true
        writeBrightness(savedBaseline)
        writing = false
        return true
    }
}

#if canImport(UIKit)
import UIKit

enum MobileWindowBrightnessEnvironment {
    static var supportsDisplayBrightness: Bool {
        #if targetEnvironment(macCatalyst)
        return false
        #else
        return true
        #endif
    }

    static var advertisedOperations: [String] {
        MobileWindowBrightnessController.advertisedOperations(supportsDisplayBrightness: supportsDisplayBrightness)
    }

    static func screen(for window: UIWindow?) -> UIScreen? {
        #if targetEnvironment(macCatalyst)
        return nil
        #else
        if let screen = window?.windowScene?.screen {
            return screen
        }
        let appScenes = UIApplication.shared.connectedScenes
            .compactMap { $0 as? UIWindowScene }
            .filter { $0.session.role == .windowApplication }
        if let active = appScenes.first(where: { $0.activationState == .foregroundActive }) {
            return active.screen
        }
        return appScenes.first?.screen
        #endif
    }

    static func isFullScreenScene(window: UIWindow?, presenter: UIViewController? = nil) -> Bool {
        MobileScreenOrientationEnvironment.isFullScreenScene(window: window, presenter: presenter)
    }

    static func readBrightness(for window: UIWindow?) -> Double {
        #if targetEnvironment(macCatalyst)
        return 0
        #else
        return Double(screen(for: window)?.brightness ?? 0)
        #endif
    }

    static func writeBrightness(_ value: Double, for window: UIWindow?) {
        #if !targetEnvironment(macCatalyst)
        screen(for: window)?.brightness = CGFloat(min(max(value, 0), 1))
        #endif
    }
}
#endif
