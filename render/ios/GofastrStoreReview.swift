import Foundation

struct MobileStoreReviewRequest: Codable {
    static let capability = "store-review/v1"
    static let requestOperation = "request"
    static let operations = [requestOperation]

    let operation: String

    func validate() throws {
        guard operation == Self.requestOperation else { throw MobileServiceFailure.unsupported }
    }
}

struct MobileStoreReviewResult: Codable, Equatable {
    /// Confirms only that iOS accepted the StoreKit review handoff.
    /// It never proves that StoreKit displayed a prompt (Apple rate-limits
    /// prompts and suppresses them in some builds) or that a review was submitted.
    let handedOff: Bool
}

protocol MobileStoreReview {
    /// Invokes the platform store-review handoff for an active foreground scene.
    /// Returns true only when an active foreground scene was available and the
    /// OS accepted the handoff call.
    func requestReview() -> Bool
}

enum MobileStoreReviewCoordinator {
    static func perform(
        _ request: MobileStoreReviewRequest,
        nativeServices: Bool,
        admittedAction: Bool,
        isForegroundActive: Bool,
        provider: MobileStoreReview,
        completion: @escaping (MobileServiceResult) -> Void
    ) {
        var settled = false
        let settle: (MobileServiceResult) -> Void = { result in
            guard !settled else { return }
            settled = true
            completion(result)
        }
        guard nativeServices else {
            settle(MobileServiceResult(status: "unsupported", message: "This device service requires the native iOS renderer."))
            return
        }
        guard request.operation == MobileStoreReviewRequest.requestOperation else {
            settle(MobileServiceResult(status: "unsupported", message: "This store review operation is unavailable."))
            return
        }
        guard admittedAction, isForegroundActive else {
            settle(MobileServiceResult(status: "cancelled", message: "Store review request cancelled."))
            return
        }
        guard provider.requestReview() else {
            settle(MobileServiceResult(status: "cancelled", message: "Store review requires an active foreground window."))
            return
        }
        // HandedOff reports only that iOS accepted the StoreKit handoff,
        // never that StoreKit showed a prompt or that a review was submitted.
        settle(MobileServiceResult(
            status: "completed",
            message: "Store review request handed off to iOS.",
            storeReview: MobileStoreReviewResult(handedOff: true)
        ))
    }
}

struct MobileHelloPayload {
    var capabilities: [String: String]
    var operations: [String: [String]]
    var includeOperations: Bool = true

    func wire(renderer: String = "uikit") -> [String: Any] {
        var hello: [String: Any] = [
            "minimum": 1,
            "maximum": 1,
            "renderer": renderer,
            "capabilities": capabilities
        ]
        if includeOperations && !operations.isEmpty {
            hello["operations"] = operations
        }
        return hello
    }

    /// Selectively removes an unsupported capability or the operations field
    /// when connecting to an older Go runtime, returning nil if no downgrade applies.
    func downgraded(errorDescription: String?, replyErrorMessage: String?) -> MobileHelloPayload? {
        if includeOperations, errorDescription == "nativeui: invalid command" {
            var next = self
            next.includeOperations = false
            next.capabilities.removeValue(forKey: "lifecycle/v1")
            next.capabilities.removeValue(forKey: MobileStoreReviewRequest.capability)
            next.operations.removeAll()
            return next
        }
        for capability in [MobileStoreReviewRequest.capability, "lifecycle/v1"] {
            if replyErrorMessage == "nativeui: invalid capability \"\(capability)\"",
               capabilities[capability] != nil {
                var next = self
                next.capabilities.removeValue(forKey: capability)
                next.operations.removeValue(forKey: capability)
                return next
            }
        }
        return nil
    }
}

#if canImport(UIKit)
import StoreKit
import UIKit

struct GofastrStoreReviewProvider: MobileStoreReview {
    weak var presenter: UIViewController?

    func requestReview() -> Bool {
        precondition(Thread.isMainThread)
        guard UIApplication.shared.applicationState == .active,
              let presenter,
              presenter.presentedViewController == nil,
              let window = presenter.viewIfLoaded?.window,
              let windowScene = window.windowScene,
              windowScene.activationState == .foregroundActive else {
            return false
        }
        SKStoreReviewController.requestReview(in: windowScene)
        return true
    }
}
#endif
