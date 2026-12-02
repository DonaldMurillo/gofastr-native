import Foundation

/// The wire form of a service extension request: the library's name and its
/// JSON payload, at most 8 KiB.
struct MobileServiceExtensionOperation: Codable, Equatable {
    static let maximumPayloadBytes = 8192
    static let maximumResultBytes = 64 * 1024
    let name: String
    let payload: String

    func validate() throws {
        guard !name.isEmpty, name.utf8.count <= 84, !payload.isEmpty, payload.utf8.count <= Self.maximumPayloadBytes,
              (try? JSONSerialization.jsonObject(with: Data(payload.utf8), options: [.fragmentsAllowed])) != nil else {
            throw MobileServiceFailure.invalid
        }
    }
}

/// One outcome of a service extension (adapter API 2). A completed result
/// carries the library's JSON result, at most 64 KiB; Go checks it again.
enum MobileServiceExtensionResult {
    case completed(String)
    case cancelled
    case denied(String?)
    case unsupported(String?)
    case failed(String?)
}

#if canImport(UIKit)
import UIKit

/// A "service" extension's UIKit adapter (adapter API 2).
protocol MobileServiceExtensionFactory {
    static var name: String { get }
    /// Reports each declared capability as "available", "fallback" or "unavailable". Main thread; never prompts.
    static func capabilities() -> [String: String]
    /// Does the work for payload. Runs on main. presenter, when present, may
    /// present one view controller. Call respond exactly once, on any thread.
    static func perform(payload: String, presenter: UIViewController?, respond: @escaping (MobileServiceExtensionResult) -> Void)
}

enum MobileServiceExtensions {
    private(set) static var factories: [String: MobileServiceExtensionFactory.Type] = [:]

    static func install(_ definitions: [MobileServiceExtensionFactory.Type]) {
        precondition(Thread.isMainThread)
        precondition(Set(definitions.map { $0.name }).count == definitions.count)
        factories = Dictionary(uniqueKeysWithValues: definitions.map { ($0.name, $0) })
    }

    static func capabilities() -> [String: String] {
        precondition(Thread.isMainThread)
        return factories.values.reduce(into: [:]) { result, factory in
            result.merge(factory.capabilities()) { first, _ in first }
        }
    }

    /// Runs the operation and settles once on main with a core service result.
    static func perform(_ operation: MobileServiceExtensionOperation, presenter: UIViewController?, respond: @escaping (MobileServiceResult) -> Void) {
        precondition(Thread.isMainThread)
        guard let factory = factories[operation.name], factory.capabilities()[operation.name] == "available" else {
            respond(MobileServiceResult(status: "unsupported", message: "This service is not compiled into this app."))
            return
        }
        var settled = false
        factory.perform(payload: operation.payload, presenter: presenter) { outcome in
            DispatchQueue.main.async {
                guard !settled else { return }
                settled = true
                switch outcome {
                case .completed(let json):
                    guard !json.isEmpty, json.utf8.count <= MobileServiceExtensionOperation.maximumResultBytes,
                          (try? JSONSerialization.jsonObject(with: Data(json.utf8), options: [.fragmentsAllowed])) != nil else {
                        respond(MobileServiceResult(status: "failed", message: "The service returned an invalid result."))
                        return
                    }
                    var result = MobileServiceResult(status: "completed")
                    result.extensionResult = json
                    respond(result)
                case .cancelled: respond(MobileServiceResult(status: "cancelled"))
                case .denied(let message): respond(MobileServiceResult(status: "denied", message: message))
                case .unsupported(let message): respond(MobileServiceResult(status: "unsupported", message: message))
                case .failed(let message): respond(MobileServiceResult(status: "failed", message: message))
                }
            }
        }
    }
}
#endif
