import Foundation

/// The wire form of a service extension request: the library's name and its
/// JSON payload, at most 8 KiB.
struct MobileServiceExtensionOperation: Codable, Equatable {
    static let maximumPayloadBytes = 8192
    static let maximumResultBytes = 64 * 1024
    let name: String
    let payload: String

    func validate() throws {
        guard !name.isEmpty, name.utf8.count <= 85, !payload.isEmpty, payload.utf8.count <= Self.maximumPayloadBytes,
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

    /// A completed outcome whose JSON result is value encoded with sorted
    /// keys, such as a type from gofastr-native extension gen.
    static func completed<T: Encodable>(encodable value: T, encoder: JSONEncoder? = nil) throws -> MobileServiceExtensionResult {
        let encoder = encoder ?? {
            let encoder = JSONEncoder()
            encoder.outputFormatting = [.sortedKeys]
            return encoder
        }()
        return .completed(String(decoding: try encoder.encode(value), as: UTF8.self))
    }
}

/// An error an async service adapter throws to settle with a specific
/// outcome instead of a generic failure.
enum MobileServiceExtensionError: Error, Equatable {
    case cancelled
    case denied(String?)
    case unsupported(String?)
    case failed(String?)

    /// The outcome the error settles with. CancellationError settles as
    /// cancelled, a decoding error as an invalid request, a LocalizedError
    /// with its description and anything else as a failure without a message.
    static func outcome(for error: Error) -> MobileServiceExtensionResult {
        switch error {
        case let error as MobileServiceExtensionError:
            switch error {
            case .cancelled: return .cancelled
            case .denied(let message): return .denied(message)
            case .unsupported(let message): return .unsupported(message)
            case .failed(let message): return .failed(message)
            }
        case is CancellationError:
            return .cancelled
        case is DecodingError:
            return .failed("The request is not valid.")
        case let error as LocalizedError:
            return .failed(error.errorDescription)
        default:
            return .failed(nil)
        }
    }
}

/// Check on main immediately before presenting action-only UI. The host's
/// closure compares the initiating generation with the current one.
struct MobileServiceExtensionContext {
    let admittedAction: Bool
    let isForegroundActive: () -> Bool

    var canPresent: Bool { admittedAction && isForegroundActive() }
    static let unadmitted = Self(admittedAction: false, isForegroundActive: { false })
}

#if canImport(UIKit)
import UIKit

/// A "service" extension's UIKit adapter (adapter API 2).
protocol MobileServiceExtensionFactory {
    static var name: String { get }
    /// Reports each declared capability as "available", "fallback" or "unavailable". Main thread; never prompts.
    static func capabilities() -> [String: String]
    /// Does the work for payload. Runs on main. presenter, when present, is
    /// in a window and may present one view controller. Call respond exactly
    /// once, from any thread; until then no other device service can start.
    static func perform(payload: String, presenter: UIViewController?, respond: @escaping (MobileServiceExtensionResult) -> Void)
    static func perform(payload: String, presenter: UIViewController?, context: MobileServiceExtensionContext,
                        respond: @escaping (MobileServiceExtensionResult) -> Void)
    /// Asks the running perform to stop, for example when the app leaves the
    /// foreground. Runs on main. Dismiss anything you presented, then respond
    /// with .cancelled (or the outcome you already have). The default does nothing.
    static func cancel()
}

extension MobileServiceExtensionFactory {
    static func perform(payload: String, presenter: UIViewController?, context: MobileServiceExtensionContext,
                        respond: @escaping (MobileServiceExtensionResult) -> Void) {
        perform(payload: payload, presenter: presenter, respond: respond)
    }

    static func cancel() {}
}

/// A service adapter written with Swift concurrency (adapter API 2). It
/// supplies performAsync; the protocol supplies perform and cancel, so the
/// type installs like any MobileServiceExtensionFactory.
///
/// performAsync runs on the main actor. Its returned outcome settles the
/// request once. A thrown MobileServiceExtensionError settles with its own
/// outcome, CancellationError (including from cancel()) settles as
/// cancelled, a DecodingError fails as an invalid request, and any other
/// error fails with its LocalizedError description, if any.
protocol MobileAsyncServiceExtensionFactory: MobileServiceExtensionFactory {
    @MainActor
    static func performAsync(payload: String, presenter: UIViewController?,
                             context: MobileServiceExtensionContext) async throws -> MobileServiceExtensionResult
}

/// The task each async service adapter is running, so cancel() can stop it.
/// Main thread only, like the factory methods that use it.
enum MobileAsyncServiceTasks {
    private static var running: [String: (id: UUID, task: Task<Void, Never>)] = [:]

    static func start(_ name: String, operation: @escaping @MainActor () async -> MobileServiceExtensionResult,
                      respond: @escaping (MobileServiceExtensionResult) -> Void) {
        precondition(Thread.isMainThread)
        running[name]?.task.cancel()
        let id = UUID()
        let task = Task { @MainActor in
            let outcome = await operation()
            if running[name]?.id == id { running[name] = nil }
            respond(outcome)
        }
        running[name] = (id, task)
    }

    static func cancel(_ name: String) {
        precondition(Thread.isMainThread)
        running[name]?.task.cancel()
    }

    static func isRunning(_ name: String) -> Bool {
        precondition(Thread.isMainThread)
        return running[name] != nil
    }
}

extension MobileAsyncServiceExtensionFactory {
    static func perform(payload: String, presenter: UIViewController?, respond: @escaping (MobileServiceExtensionResult) -> Void) {
        perform(payload: payload, presenter: presenter, context: .unadmitted, respond: respond)
    }

    static func perform(payload: String, presenter: UIViewController?, context: MobileServiceExtensionContext,
                        respond: @escaping (MobileServiceExtensionResult) -> Void) {
        MobileAsyncServiceTasks.start(name, operation: {
            do {
                return try await performAsync(payload: payload, presenter: presenter, context: context)
            } catch {
                return MobileServiceExtensionError.outcome(for: error)
            }
        }, respond: respond)
    }

    static func cancel() {
        MobileAsyncServiceTasks.cancel(name)
    }
}

/// Settles one extension request exactly once.
private final class MobileServiceExtensionSettlement {
    var settled = false
}

enum MobileServiceExtensions {
    private(set) static var factories: [String: MobileServiceExtensionFactory.Type] = [:]

    static func install(_ definitions: [MobileServiceExtensionFactory.Type]) {
        precondition(Thread.isMainThread)
        precondition(Set(definitions.map { $0.name }).count == definitions.count)
        precondition(definitions.allSatisfy { !$0.name.isEmpty && $0.capabilities()[$0.name] != nil })
        factories = Dictionary(uniqueKeysWithValues: definitions.map { ($0.name, $0) })
    }

    static func capabilities() -> [String: String] {
        precondition(Thread.isMainThread)
        return factories.values.reduce(into: [:]) { result, factory in
            result.merge(factory.capabilities()) { first, _ in first }
        }
    }

    /// The factory that serves name, if it is installed and available.
    static func factory(for name: String) -> MobileServiceExtensionFactory.Type? {
        guard let factory = factories[name], factory.capabilities()[name] == "available" else { return nil }
        return factory
    }

    /// Runs the operation and settles once on main with a core service result.
    static func perform(_ operation: MobileServiceExtensionOperation, presenter: UIViewController?,
                        context: MobileServiceExtensionContext,
                        respond: @escaping (MobileServiceResult) -> Void) {
        precondition(Thread.isMainThread)
        guard let adapter = factory(for: operation.name) else {
            respond(MobileServiceResult(status: "unsupported", message: "This service is not compiled into this app."))
            return
        }
        let settlement = MobileServiceExtensionSettlement()
        adapter.perform(payload: operation.payload, presenter: presenter, context: context) { outcome in
            DispatchQueue.main.async {
                guard !settlement.settled else { return }
                settlement.settled = true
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
