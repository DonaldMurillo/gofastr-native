package ios

import "testing"

// The extension host's event sink, encodable results and error mapping run
// with Foundation on macOS.
func TestExtensionHostEventsAndResultsFoundation(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	sources := swiftSources(t, directory, Sources, rendererSourceFiles...)
	compileRunChecks(t, directory, "ExtensionHostChecks", `import Foundation

struct Reading: Codable { let z: Int; let a: String }
struct Broken: LocalizedError { var errorDescription: String? { "The sensor is busy." } }

@main
struct ExtensionHostChecks {
    static func main() throws {
        precondition(MobileExtensionHost.validEvent(extensionName: "example.sensor/v1", payload: #"{"a":1}"#))
        precondition(!MobileExtensionHost.validEvent(extensionName: "example.sensor/v1", payload: "[1]"))
        precondition(!MobileExtensionHost.validEvent(extensionName: "example.sensor/v1", payload: "{"))
        precondition(!MobileExtensionHost.validEvent(extensionName: "", payload: "{}"))
        precondition(!MobileExtensionHost.validEvent(extensionName: String(repeating: "a", count: 86), payload: "{}"))
        let large = #"{"a":""# + String(repeating: "x", count: MobileExtensionHost.maximumEventPayloadBytes) + #""}"#
        precondition(!MobileExtensionHost.validEvent(extensionName: "example.sensor/v1", payload: large))

        // No connection: nothing is sent.
        precondition(!MobileExtensionHost.emitEvent(extensionName: "example.sensor/v1", payload: "{}"))

        var received: [(String, String)] = []
        let first = MobileExtensionHost.installEventSink { name, payload in received.append((name, payload)); return true }
        precondition(MobileExtensionHost.emitEvent(extensionName: "example.sensor/v1", payload: #"{"n":1}"#))
        precondition(received.count == 1 && received[0].0 == "example.sensor/v1" && received[0].1 == #"{"n":1}"#)
        precondition(!MobileExtensionHost.emitEvent(extensionName: "example.sensor/v1", payload: "[]"))
        precondition(MobileExtensionHost.emitEvent(extensionName: "example.sensor/v1", encodable: Reading(z: 2, a: "b")))
        precondition(received.last?.1 == #"{"a":"b","z":2}"#, "encodable events use sorted keys")

        // From another thread the event is sent on main.
        var mainDelivery = false
        let second = MobileExtensionHost.installEventSink { _, _ in mainDelivery = Thread.isMainThread; return true }
        MobileExtensionHost.uninstallEventSink(first) // a stale token leaves the newer sink
        let sent = DispatchSemaphore(value: 0)
        var queued = false
        DispatchQueue.global().async {
            queued = MobileExtensionHost.emitEvent(extensionName: "example.sensor/v1", payload: "{}")
            sent.signal()
        }
        sent.wait()
        let deadline = Date().addingTimeInterval(5)
        while !mainDelivery && Date() < deadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        precondition(queued && mainDelivery, "background emit must reach the sink on main")
        MobileExtensionHost.uninstallEventSink(second)
        precondition(!MobileExtensionHost.emitEvent(extensionName: "example.sensor/v1", payload: "{}"))

        guard case .completed(let json) = try MobileServiceExtensionResult.completed(encodable: Reading(z: 1, a: "x")) else {
            preconditionFailure("completed(encodable:)")
        }
        precondition(json == #"{"a":"x","z":1}"#)

        func message(_ error: Error) -> String {
            switch MobileServiceExtensionError.outcome(for: error) {
            case .completed(let value): return "completed " + value
            case .cancelled: return "cancelled"
            case .denied(let text): return "denied " + (text ?? "-")
            case .unsupported(let text): return "unsupported " + (text ?? "-")
            case .failed(let text): return "failed " + (text ?? "-")
            }
        }
        precondition(message(CancellationError()) == "cancelled")
        precondition(message(MobileServiceExtensionError.denied("No access.")) == "denied No access.")
        precondition(message(MobileServiceExtensionError.unsupported(nil)) == "unsupported -")
        precondition(message(MobileServiceExtensionError.cancelled) == "cancelled")
        precondition(message(Broken()) == "failed The sensor is busy.")
        precondition(message(URLError(.badURL)).hasPrefix("failed "))
        precondition(message(NSError(domain: "x", code: 1)) == "failed -" || message(NSError(domain: "x", code: 1)).hasPrefix("failed "))
        do {
            _ = try JSONDecoder().decode(Reading.self, from: Data("{}".utf8))
            preconditionFailure("decoded")
        } catch {
            precondition(message(error) == "failed The request is not valid.")
        }
        print("ok")
    }
}
`, "compile extension host checks", "run extension host checks", sources, nil)
}

// SwiftUI components and async service adapters run under UIKit (Mac
// Catalyst).
func TestSwiftUIBridgeAndAsyncServiceFactory(t *testing.T) {
	runUIKitCatalystChecks(t, `import SwiftUI
import UIKit

struct BadgeProps: Decodable, Equatable { let title: String; let count: Int }

enum BadgeFactory: MobileComponentExtensionFactory {
    static let name = "example.badge/v1"
    static func capabilities() -> [String: String] { [name: "available"] }
    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView {
        try MobileSwiftUIComponentView(payload: payload, compact: compact, emit: emit) { (props: BadgeProps, context) in
            Button("\(props.title) \(props.count)") { context.emit("open") }
                .font(.headline)
        }
    }
}

struct Request: Decodable { let delayMillis: Int; let fail: String? }
struct Answer: Encodable { let echoed: Int }

enum SlowService: MobileAsyncServiceExtensionFactory {
    static let name = "example.slow/v1"
    static func capabilities() -> [String: String] { [name: "available"] }
    @MainActor
    static func performAsync(payload: String, presenter: UIViewController?, context: MobileServiceExtensionContext) async throws -> MobileServiceExtensionResult {
        precondition(Thread.isMainThread)
        let request = try JSONDecoder().decode(Request.self, from: Data(payload.utf8))
        try await Task.sleep(nanoseconds: UInt64(request.delayMillis) * 1_000_000)
        if let fail = request.fail { throw MobileServiceExtensionError.denied(fail) }
        return try .completed(encodable: Answer(echoed: request.delayMillis))
    }
}

func describe(_ result: MobileServiceExtensionResult) -> String {
    switch result {
    case .completed(let json): return "completed " + json
    case .cancelled: return "cancelled"
    case .denied(let text): return "denied " + (text ?? "-")
    case .unsupported(let text): return "unsupported " + (text ?? "-")
    case .failed(let text): return "failed " + (text ?? "-")
    }
}

func wait(until done: () -> Bool) {
    let deadline = Date().addingTimeInterval(5)
    while !done() && Date() < deadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
    precondition(done(), "timed out")
}

@main
struct Checks {
    static func main() {
        // SwiftUI component through the factory: decode, size, update, dispose.
        let made = try! BadgeFactory.make(payload: #"{"title":"Inbox","count":3}"#, compact: true) { _ in }
        let view = made.view
        precondition(!view.translatesAutoresizingMaskIntoConstraints)
        precondition(view.backgroundColor == .clear)
        // The check process has no window scene; a stack view lays it out.
        let container = UIStackView(arrangedSubviews: [view])
        container.frame = CGRect(x: 0, y: 0, width: 320, height: 480)
        container.layoutIfNeeded()
        let size = view.systemLayoutSizeFitting(UIView.layoutFittingCompressedSize)
        precondition(size.height > 0 && size.width > 0, "SwiftUI content must size the hosted view: \(size)")
        try! made.update(payload: #"{"title":"Inbox","count":4}"#) { _ in }
        for invalid in [#"{"title":"Inbox"}"#, "", "[]"] {
            do {
                _ = try BadgeFactory.make(payload: invalid, compact: false) { _ in }
                preconditionFailure("invalid payload decoded: \(invalid)")
            } catch {}
        }
        made.dispose()
        precondition(view.superview == nil, "dispose removes the hosted view")

        // Props, failed updates, emitter rebinding and disposal.
        var events: [String] = []
        let direct = try! MobileSwiftUIComponentView(payload: #"{"title":"A","count":1}"#, emit: { events.append("first:" + $0) }) { (props: BadgeProps, context) in
            Text(props.title)
        }
        precondition(direct.props == BadgeProps(title: "A", count: 1))
        try! direct.update(payload: #"{"title":"B","count":2}"#) { events.append("second:" + $0) }
        precondition(direct.props == BadgeProps(title: "B", count: 2))
        do {
            try direct.update(payload: #"{"title":"C"}"#) { _ in }
            preconditionFailure("invalid update decoded")
        } catch {}
        precondition(direct.props == BadgeProps(title: "B", count: 2), "a failed update keeps the props")
        let context = MobileSwiftUIComponentContext(compact: true) { events.append("context:" + $0) }
        context.emit("open")
        precondition(context.compact && events == ["context:open"])
        direct.dispose()
        direct.dispose()
        try! direct.update(payload: #"{"title":"D","count":3}"#) { _ in }
        precondition(direct.props == BadgeProps(title: "B", count: 2), "updates after dispose are ignored")
        runServices()
    }

    static func runServices() {
        // Async service: completes, throws, and cancels.
        var outcomes: [String] = []
        SlowService.perform(payload: #"{"delayMillis":1}"#, presenter: nil) { outcomes.append(describe($0)) }
        precondition(MobileAsyncServiceTasks.isRunning(SlowService.name))
        wait { outcomes.count == 1 }
        precondition(outcomes[0] == #"completed {"echoed":1}"#, outcomes[0])
        precondition(!MobileAsyncServiceTasks.isRunning(SlowService.name))

        SlowService.perform(payload: #"{"delayMillis":1,"fail":"No sensor access."}"#, presenter: nil) { outcomes.append(describe($0)) }
        wait { outcomes.count == 2 }
        precondition(outcomes[1] == "denied No sensor access.", outcomes[1])

        SlowService.perform(payload: "not json", presenter: nil) { outcomes.append(describe($0)) }
        wait { outcomes.count == 3 }
        precondition(outcomes[2] == "failed The request is not valid.", outcomes[2])

        SlowService.perform(payload: #"{"delayMillis":5000}"#, presenter: nil) { outcomes.append(describe($0)) }
        SlowService.cancel()
        wait { outcomes.count == 4 }
        precondition(outcomes[3] == "cancelled", outcomes[3])
        precondition(!MobileAsyncServiceTasks.isRunning(SlowService.name))

        // A newer request replaces a running one; each settles once.
        SlowService.perform(payload: #"{"delayMillis":5000}"#, presenter: nil) { outcomes.append("replaced " + describe($0)) }
        SlowService.perform(payload: #"{"delayMillis":2}"#, presenter: nil) { outcomes.append(describe($0)) }
        wait { outcomes.count == 6 }
        precondition(outcomes.contains("replaced cancelled") && outcomes.contains(#"completed {"echoed":2}"#), "\(outcomes)")
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        precondition(outcomes.count == 6, "a request settled twice")
        print("ok")
    }
}
`)
}
