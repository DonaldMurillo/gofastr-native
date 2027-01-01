import Foundation

struct MobileStatusBarRequest: Codable {
    let operation: String

    func validate() throws {
        guard ["light-icons", "dark-icons", "reset"].contains(operation) else {
            throw MobileServiceFailure.unsupported
        }
    }
}

enum MobileStatusBarStyle: Equatable {
    case defaultTheme
    case lightIcons
    case darkIcons
}

/// Manages foreground screen status-bar icon appearance overrides on the main thread.
final class MobileStatusBarController {
    private var owner: AnyHashable?
    private var overrideStyle: MobileStatusBarStyle?

    static func isViewControllerBased(infoDictionary: [String: Any]?) -> Bool {
        if let flag = infoDictionary?["UIViewControllerBasedStatusBarAppearance"] as? Bool {
            return flag
        }
        return true
    }

    static func advertisedOperations(viewControllerBased: Bool, supportsStatusBar: Bool) -> [String] {
        guard viewControllerBased && supportsStatusBar else { return [] }
        return ["light-icons", "dark-icons", "reset"]
    }

    var hasOverride: Bool { overrideStyle != nil }

    func effectiveStyle(for owner: AnyHashable) -> MobileStatusBarStyle {
        guard self.owner == owner else { return .defaultTheme }
        return overrideStyle ?? .defaultTheme
    }

    func perform(_ request: MobileStatusBarRequest,
                 owner: AnyHashable,
                 canApply: Bool,
                 viewControllerBased: Bool,
                 supportsStatusBar: Bool,
                 controlsStatusBarAppearance: Bool,
                 applyAppearance: () -> Void) -> MobileServiceResult {
        guard canApply else {
            return MobileServiceResult(status: "cancelled", message: "The screen left the foreground.")
        }
        guard viewControllerBased && supportsStatusBar else {
            return MobileServiceResult(status: "unsupported", message: "Status-bar appearance is controlled by the system on this host.")
        }
        switch request.operation {
        case "light-icons":
            guard controlsStatusBarAppearance else {
                return MobileServiceResult(status: "unsupported", message: "Modal sheets do not control the system status bar.")
            }
            self.owner = owner
            self.overrideStyle = .lightIcons
            applyAppearance()
            return MobileServiceResult(status: "completed")
        case "dark-icons":
            guard controlsStatusBarAppearance else {
                return MobileServiceResult(status: "unsupported", message: "Modal sheets do not control the system status bar.")
            }
            self.owner = owner
            self.overrideStyle = .darkIcons
            applyAppearance()
            return MobileServiceResult(status: "completed")
        case "reset":
            let hadOverride = overrideStyle != nil || self.owner != nil
            self.owner = nil
            self.overrideStyle = nil
            if hadOverride {
                applyAppearance()
            }
            return MobileServiceResult(status: "completed")
        default:
            return MobileServiceResult(status: "unsupported")
        }
    }

    func release(owner: AnyHashable, applyAppearance: () -> Void) {
        guard self.owner == owner else { return }
        releaseAll(applyAppearance: applyAppearance)
    }

    func releaseAll(applyAppearance: () -> Void) {
        guard overrideStyle != nil || owner != nil else { return }
        owner = nil
        overrideStyle = nil
        applyAppearance()
    }
}

#if canImport(UIKit)
import UIKit

extension MobileStatusBarStyle {
    var uiStatusBarStyle: UIStatusBarStyle {
        switch self {
        case .defaultTheme: return .default
        case .lightIcons: return .lightContent
        case .darkIcons: return .darkContent
        }
    }
}

enum MobileStatusBarEnvironment {
    static var supportsStatusBar: Bool {
        #if targetEnvironment(macCatalyst)
        return false
        #else
        return true
        #endif
    }

    static var isViewControllerBased: Bool {
        MobileStatusBarController.isViewControllerBased(infoDictionary: Bundle.main.infoDictionary)
    }

    static var advertisedOperations: [String] {
        MobileStatusBarController.advertisedOperations(
            viewControllerBased: isViewControllerBased,
            supportsStatusBar: supportsStatusBar
        )
    }

    /// Card modals (.pageSheet / .formSheet) do not control the status bar
    /// unless modalPresentationCapturesStatusBarAppearance is enabled.
    static func controlsStatusBarAppearance(for controller: UIViewController) -> Bool {
        var presentedRoot = controller
        while let parent = presentedRoot.parent { presentedRoot = parent }
        guard presentedRoot.presentingViewController != nil else {
            return true
        }
        if presentedRoot.modalPresentationCapturesStatusBarAppearance || controller.modalPresentationCapturesStatusBarAppearance {
            return true
        }
        switch presentedRoot.modalPresentationStyle {
        case .fullScreen, .overFullScreen:
            return true
        default:
            return false
        }
    }

    static func refreshStatusBarAppearance(from controller: UIViewController?, in window: UIWindow?) {
        controller?.setNeedsStatusBarAppearanceUpdate()
        controller?.navigationController?.setNeedsStatusBarAppearanceUpdate()
        controller?.tabBarController?.setNeedsStatusBarAppearanceUpdate()
        if let root = window?.rootViewController {
            root.setNeedsStatusBarAppearanceUpdate()
            var presented = root.presentedViewController
            while let current = presented {
                current.setNeedsStatusBarAppearanceUpdate()
                presented = current.presentedViewController
            }
        }
    }
}
#endif
