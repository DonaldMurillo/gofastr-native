import Foundation

struct MobileScreenOrientationRequest: Codable {
    let operation: String

    func validate() throws {
        guard ["portrait", "landscape", "reset"].contains(operation) else {
            throw MobileServiceFailure.unsupported
        }
    }
}

/// Platform-independent bitmask mirroring UIInterfaceOrientationMask so
/// Info.plist parsing and orientation policy run in Foundation unit tests.
struct MobileOrientationMask: OptionSet, Equatable {
    let rawValue: UInt

    static let portrait = MobileOrientationMask(rawValue: 1 << 0)
    static let portraitUpsideDown = MobileOrientationMask(rawValue: 1 << 1)
    static let landscapeLeft = MobileOrientationMask(rawValue: 1 << 2)
    static let landscapeRight = MobileOrientationMask(rawValue: 1 << 3)

    static let allPortrait: MobileOrientationMask = [.portrait, .portraitUpsideDown]
    static let landscape: MobileOrientationMask = [.landscapeLeft, .landscapeRight]
    static let allButUpsideDown: MobileOrientationMask = [.portrait, .landscapeLeft, .landscapeRight]
    static let all: MobileOrientationMask = [.portrait, .portraitUpsideDown, .landscapeLeft, .landscapeRight]

    static func fromInfoPlistStrings(_ values: [String]) -> MobileOrientationMask {
        var mask: MobileOrientationMask = []
        for value in values {
            switch value {
            case "UIInterfaceOrientationPortrait": mask.insert(.portrait)
            case "UIInterfaceOrientationPortraitUpsideDown": mask.insert(.portraitUpsideDown)
            case "UIInterfaceOrientationLandscapeLeft": mask.insert(.landscapeLeft)
            case "UIInterfaceOrientationLandscapeRight": mask.insert(.landscapeRight)
            default: break
            }
        }
        return mask
    }

    static func declaredMask(infoDictionary: [String: Any]?, isPad: Bool) -> MobileOrientationMask {
        if isPad, let ipad = infoDictionary?["UISupportedInterfaceOrientations~ipad"] as? [String] {
            return fromInfoPlistStrings(ipad)
        }
        if let standard = infoDictionary?["UISupportedInterfaceOrientations"] as? [String] {
            return fromInfoPlistStrings(standard)
        }
        return isPad ? .all : .allButUpsideDown
    }

    static func advertisedOperations(declared: MobileOrientationMask, supportsGeometryUpdate: Bool) -> [String] {
        guard supportsGeometryUpdate else { return [] }
        var ops: [String] = []
        if !declared.intersection(.allPortrait).isEmpty { ops.append("portrait") }
        if !declared.intersection(.landscape).isEmpty { ops.append("landscape") }
        guard !ops.isEmpty else { return [] }
        ops.append("reset")
        return ops
    }

    func resolvedTarget(for operation: String) -> MobileOrientationMask {
        switch operation {
        case "portrait":
            if contains(.portrait) { return .portrait }
            return intersection(.portraitUpsideDown)
        case "landscape":
            return intersection(.landscape)
        default:
            return []
        }
    }
}

/// Manages foreground screen-orientation preference overrides on the main thread.
final class MobileScreenOrientationController {
    private var owner: AnyHashable?
    private var activeOverride: MobileOrientationMask?
    private var generation: UInt64 = 0

    var hasOverride: Bool { activeOverride != nil }

    func effectiveMask(declared: MobileOrientationMask) -> MobileOrientationMask {
        activeOverride ?? declared
    }

    func isOwned(by owner: AnyHashable) -> Bool {
        self.owner == owner && activeOverride != nil
    }

    func perform(_ request: MobileScreenOrientationRequest,
                 owner: AnyHashable,
                 canApply: Bool,
                 supportsGeometryUpdate: Bool,
                 isFullScreenScene: Bool,
                 declared: MobileOrientationMask,
                 applyMask: (MobileOrientationMask, @escaping () -> Void) -> Void,
                 refreshAfterRollback: @escaping () -> Void = {}) -> MobileServiceResult {
        guard canApply else {
            return MobileServiceResult(status: "cancelled", message: "The screen left the foreground.")
        }
        guard supportsGeometryUpdate else {
            return MobileServiceResult(status: "unsupported", message: "This platform cannot change screen orientation.")
        }
        switch request.operation {
        case "portrait", "landscape":
            guard isFullScreenScene else {
                return MobileServiceResult(status: "unsupported", message: "iOS cannot change orientation while sharing the screen with other apps.")
            }
            let target = declared.resolvedTarget(for: request.operation)
            guard !target.isEmpty else {
                return MobileServiceResult(status: "unsupported", message: "This app does not declare the requested orientation.")
            }
            let previousOwner = self.owner
            let previousOverride = self.activeOverride
            generation &+= 1
            let appliedGeneration = generation
            self.owner = owner
            self.activeOverride = target
            var rejectedSynchronously = false
            var insideApply = true
            applyMask(target) { [weak self] in
                guard let self, self.generation == appliedGeneration else { return }
                self.owner = previousOwner
                self.activeOverride = previousOverride
                if insideApply {
                    rejectedSynchronously = true
                } else {
                    refreshAfterRollback()
                }
            }
            insideApply = false
            if rejectedSynchronously {
                refreshAfterRollback()
                return MobileServiceResult(status: "unsupported", message: "iOS declined the orientation request.")
            }
            return MobileServiceResult(status: "completed", message: "App orientation request accepted.")
        case "reset":
            generation &+= 1
            let hadOverride = activeOverride != nil
            self.owner = nil
            self.activeOverride = nil
            if hadOverride {
                applyMask(declared) {}
            }
            return MobileServiceResult(status: "completed", message: "App orientation preference restored.")
        default:
            return MobileServiceResult(status: "unsupported")
        }
    }

    func release(owner: AnyHashable,
                 declared: MobileOrientationMask,
                 applyMask: (MobileOrientationMask, @escaping () -> Void) -> Void) {
        guard self.owner == owner else { return }
        releaseAll(declared: declared, applyMask: applyMask)
    }

    func releaseAll(declared: MobileOrientationMask,
                    applyMask: (MobileOrientationMask, @escaping () -> Void) -> Void) {
        generation &+= 1
        guard activeOverride != nil else {
            self.owner = nil
            return
        }
        self.owner = nil
        self.activeOverride = nil
        applyMask(declared) {}
    }
}

#if canImport(UIKit)
import UIKit

extension MobileOrientationMask {
    var uiInterfaceOrientationMask: UIInterfaceOrientationMask {
        var mask: UIInterfaceOrientationMask = []
        if contains(.portrait) { mask.insert(.portrait) }
        if contains(.portraitUpsideDown) { mask.insert(.portraitUpsideDown) }
        if contains(.landscapeLeft) { mask.insert(.landscapeLeft) }
        if contains(.landscapeRight) { mask.insert(.landscapeRight) }
        return mask.isEmpty ? .allButUpsideDown : mask
    }
}

enum MobileScreenOrientationEnvironment {
    static var supportsGeometryUpdate: Bool {
        #if targetEnvironment(macCatalyst)
        return false
        #else
        if #available(iOS 16.0, *) { return true }
        return false
        #endif
    }

    static func declaredMask() -> MobileOrientationMask {
        MobileOrientationMask.declaredMask(
            infoDictionary: Bundle.main.infoDictionary,
            isPad: UIDevice.current.userInterfaceIdiom == .pad
        )
    }

    static var advertisedOperations: [String] {
        MobileOrientationMask.advertisedOperations(
            declared: declaredMask(),
            supportsGeometryUpdate: supportsGeometryUpdate
        )
    }

    static func isFullScreenScene(window: UIWindow?) -> Bool {
        guard let window, let scene = window.windowScene else { return false }
        #if targetEnvironment(macCatalyst)
        return false
        #else
        if UIDevice.current.userInterfaceIdiom != .pad {
            return true
        }
        let windowSize = window.bounds.size
        let screenSize = scene.screen.bounds.size
        guard screenSize.width > 0, screenSize.height > 0 else { return false }
        let matchesDirect = abs(windowSize.width - screenSize.width) <= 2 && abs(windowSize.height - screenSize.height) <= 2
        let matchesSwapped = abs(windowSize.width - screenSize.height) <= 2 && abs(windowSize.height - screenSize.width) <= 2
        return matchesDirect || matchesSwapped
        #endif
    }

    static func refreshSupportedOrientations(in window: UIWindow?) {
        guard #available(iOS 16.0, *), let root = window?.rootViewController else { return }
        root.setNeedsUpdateOfSupportedInterfaceOrientations()
        var presented = root.presentedViewController
        while let current = presented {
            current.setNeedsUpdateOfSupportedInterfaceOrientations()
            presented = current.presentedViewController
        }
    }

    static func applyMask(_ mask: MobileOrientationMask, in window: UIWindow?, onRejected: @escaping () -> Void) {
        refreshSupportedOrientations(in: window)
        #if !targetEnvironment(macCatalyst)
        if #available(iOS 16.0, *), let scene = window?.windowScene {
            let preferences = UIWindowScene.GeometryPreferences.iOS(interfaceOrientations: mask.uiInterfaceOrientationMask)
            scene.requestGeometryUpdate(preferences) { _ in
                DispatchQueue.main.async { onRejected() }
            }
        }
        #else
        _ = onRejected
        #endif
    }
}
#endif
