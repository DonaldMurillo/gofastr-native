import UIKit
import XCTest

private final class CompletedFile: MobileFileExtensionFactory, MobileForegroundTask {
    static let name = "fixture.file/v1"
    static func capabilities() -> [String: String] { [name: "available"] }
    static func valid(_ operation: MobileFileExtension) -> Bool { operation.name == name }
    static func make(_ operation: MobileFileExtension, identifier: String, source: UIViewController,
                     focus: MobileForegroundFocus, queue: DispatchQueue, respond: @escaping (MobileFileResult) -> Void) -> MobileForegroundTask? {
        CompletedFile(identifier, respond)
    }

    let identifier: String
    private let respond: (MobileFileResult) -> Void
    init(_ identifier: String, _ respond: @escaping (MobileFileResult) -> Void) {
        self.identifier = identifier
        self.respond = respond
    }

    func show() {
        respond(MobileFileResult(status: .completed, file: MobileFilePayload(name: "item.txt", mediaType: "text/plain", data: "YQ==")))
    }

    func finish(restoreFocus: Bool, completion: @escaping () -> Void) { completion() }
}

@MainActor
final class NavigationAndSheetsTests: XCTestCase {
    private let grid = #"""
        {"route":"/lists/grid","title":"Fruit grid","prompt":"Select up to three items.",
         "actions":[{"id":"reverse","label":"Reverse order","primary":true}],
         "list":{"grid":{"columns":4},"selection":{"key":"selected","maximum":3},
                 "rows":[{"id":"pears","title":"Pears","destination":"/lists/rows/1"}]}}
        """#

    private func mount(_ root: UIViewController) async throws -> UIWindow {
        try await waitUntil { UIApplication.shared.connectedScenes.contains { $0 is UIWindowScene } }
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        window.rootViewController = root
        window.makeKeyAndVisible()
        try await waitUntil { root.viewIfLoaded?.window === window && UIApplication.shared.applicationState == .active }
        return window
    }

    private func waitUntil(_ ready: () -> Bool) async throws {
        let deadline = Date().addingTimeInterval(4)
        while !ready(), Date() < deadline { try await Task.sleep(nanoseconds: 10_000_000) }
        XCTAssertTrue(ready(), "Timed out waiting for UIKit")
    }

    private func pushGrid(holdRead: DispatchSemaphore? = nil) async throws -> (UIWindow, UINavigationController, NativeScreenController) {
        let parent = UIViewController()
        parent.title = "Lists"
        let navigation = UINavigationController(rootViewController: parent)
        let window = try await mount(navigation)
        let refreshed = grid.replacingOccurrences(of: "Pears", with: "Apples")
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/lists" },
            render: { _, _ in
                if let holdRead { XCTAssertEqual(holdRead.wait(timeout: .now() + 5), .success) }
                return #"{"version":1,"screen":\#(refreshed)}"#
            },
            dispatch: { _, _, _ in #"{"version":1,"announcement":"Order reversed."}"# }))
        let screen = try JSONDecoder().decode(MobileScreen.self, from: Data(grid.utf8))
        let controller = NativeScreenController(screen, host: host)
        navigation.pushViewController(controller, animated: false)
        window.layoutIfNeeded()
        return (window, navigation, controller)
    }

    func testTabBarVisibilityFollowsStackDepthOnlyWhenRequested() async throws {
        let reply = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"screen":{"route":"/items","title":"Items","activeTab":"items","tabs":[
             {"id":"items","label":"Items","route":"/items","hideBarOnPush":true},
             {"id":"notes","label":"Notes","route":"/notes"}]}}
            """#.utf8))
        let root = "/items-\(UUID().uuidString)"
        defer { UserDefaults.standard.removeObject(forKey: "gofastr.native.navigation.v1." + root) }
        let notes = #"{"version":1,"screen":{"route":"/notes","title":"Notes"}}"#
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { root },
            render: { _, _ in notes }, dispatch: { _, _, _ in preconditionFailure() }, command: { _ in notes }))
        let tabs = MobileTabController(screen: try XCTUnwrap(reply.screen), host: host, reply: reply)
        let window = try await mount(tabs)
        defer { window.isHidden = true }
        tabs.restore()
        try await waitUntil { tabs.view.isUserInteractionEnabled }
        let navigation = try XCTUnwrap(tabs.activeNavigation)
        let list = try XCTUnwrap(navigation.topViewController)
        let detail = UIViewController(), editor = UIViewController()
        XCTAssertFalse(list.hidesBottomBarWhenPushed)
        navigation.pushViewController(detail, animated: false)
        XCTAssertTrue(detail.hidesBottomBarWhenPushed)
        navigation.pushViewController(editor, animated: false)
        XCTAssertTrue(editor.hidesBottomBarWhenPushed)
        navigation.popViewController(animated: false)
        XCTAssertTrue(navigation.topViewController === detail)
        XCTAssertTrue(try XCTUnwrap(navigation.interactivePopGestureRecognizer).isEnabled)
        navigation.popViewController(animated: false)
        XCTAssertTrue(navigation.topViewController === list)
        XCTAssertFalse(list.hidesBottomBarWhenPushed)
        let restored = UIViewController()
        navigation.setViewControllers([list, restored], animated: false)
        XCTAssertTrue(restored.hidesBottomBarWhenPushed)
        navigation.setViewControllers([restored], animated: false)
        XCTAssertFalse(restored.hidesBottomBarWhenPushed)
        tabs.selectedIndex = 1
        let other = try XCTUnwrap(tabs.activeNavigation)
        let note = UIViewController()
        other.pushViewController(note, animated: false)
        XCTAssertFalse(note.hidesBottomBarWhenPushed)
    }

    func testSlowCreateReplacesOnlyTheFormAndKeepsItsTitleUntilReady() async throws {
        let parent = UIViewController()
        parent.title = "Items"
        let navigation = UINavigationController(rootViewController: parent)
        let window = try await mount(navigation)
        defer { window.isHidden = true }
        let opened = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"form","revision":0,"screen":{"route":"/new","title":"Create",
             "actions":[{"id":"save","label":"Save","commit":true}],"form":{"fields":[
             {"key":"share","kind":"toggle","label":"Share with the whole engineering team and external collaborators (optional)","value":"0"}]}}}
            """#.utf8))
        let release = DispatchSemaphore(value: 0)
        let acknowledged = expectation(description: "Acknowledged the replacement")
        let closed = expectation(description: "Retired the form")
        let backend = GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
            command: { encoded in
                let command = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(encoded.utf8)) as? [String: Any])
                switch command["kind"] as? String {
                case "complete":
                    return #"{"version":1,"revision":0,"effectIds":{"navigation":"replace"},"response":{"version":1,"navigation":{"kind":"replace","route":"/items/1"}}}"#
                case "open":
                    XCTAssertEqual(command["instance"] as? String, "form")
                    XCTAssertNil(command["retaining"])
                    XCTAssertEqual(release.wait(timeout: .now() + 6), .success)
                    return #"{"version":1,"instance":"item","screen":{"route":"/items/1","title":"New item","text":"Saved"}}"#
                case "ack":
                    XCTAssertEqual(command["instance"] as? String, "form")
                    XCTAssertEqual(command["receipt"] as? [String: String], [
                        "id":"replace", "capability":"navigation/v1", "status":"completed"])
                    acknowledged.fulfill()
                case "close":
                    if command["instance"] as? String == "form" { closed.fulfill() }
                default: break
                }
                return #"{"version":1,"revision":0}"#
            })
        let host = MobileHost(backend)
        let form = NativeScreenController(try XCTUnwrap(opened.screen), host: host, reply: opened)
        navigation.pushViewController(form, animated: false)
        window.layoutIfNeeded()
        let toggle = try XCTUnwrap(descendants(form.view).compactMap { $0 as? UISwitch }.first)
        let label = try XCTUnwrap(descendants(form.view).compactMap { $0 as? UILabel }.first { $0.text?.hasPrefix("Share with") == true })
        let frame = toggle.convert(toggle.bounds, to: form.view)
        XCTAssertLessThanOrEqual(frame.maxX, form.view.bounds.maxX - 14)
        XCTAssertGreaterThanOrEqual(frame.width, toggle.intrinsicContentSize.width - 1)
        XCTAssertGreaterThan(label.bounds.height, label.font.lineHeight * 1.5)
        XCTAssertLessThanOrEqual(label.convert(label.bounds, to: form.view).maxX, frame.minX)
        form.perform("save")
        try await waitUntil { form.view.subviews.contains { $0.accessibilityIdentifier == "native.action.progress" } }
        XCTAssertTrue(form.navigationBlocked)
        XCTAssertEqual(navigation.navigationBar.topItem?.title, "Create")
        release.signal()
        try await waitUntil { navigation.topViewController?.title == "New item" && navigation.transitionCoordinator == nil }
        XCTAssertEqual(navigation.viewControllers.count, 2)
        XCTAssertEqual(navigation.navigationBar.backItem?.title, "Items")
        XCTAssertEqual(navigation.navigationBar.topItem?.title, "New item")
        XCTAssertEqual(host.mutationRevision, 1)
        XCTAssertFalse(form.view.subviews.contains { $0.accessibilityIdentifier == "native.action.progress" })
        navigation.popViewController(animated: false)
        XCTAssertTrue(navigation.topViewController === parent)
        await fulfillment(of: [acknowledged, closed], timeout: 2, enforceOrder: true)
    }

    func testDelayedReplacementAfterBackgroundClosesOnlyTheStaleDestination() async throws {
        let opened = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"form","revision":0,"screen":{"route":"/new","title":"Create",
             "actions":[{"id":"save","label":"Save","commit":true}],"form":{"fields":[
             {"key":"name","label":"Name","kind":"text","value":"Example"}]}}}
            """#.utf8))
        let loading = expectation(description: "Destination opening")
        let retired = expectation(description: "Stale destination closed")
        let teardown = DispatchSemaphore(value: 0)
        let release = DispatchSemaphore(value: 0)
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
            command: { encoded in
                let command = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(encoded.utf8)) as? [String: Any])
                switch command["kind"] as? String {
                case "complete":
                    return #"{"version":1,"revision":0,"response":{"version":1,"navigation":{"kind":"replace","route":"/item"}}}"#
                case "open":
                    loading.fulfill()
                    XCTAssertEqual(release.wait(timeout: .now() + 5), .success)
                    return #"{"version":1,"instance":"stale","screen":{"route":"/item","title":"Private","text":"New","protection":{"lockRoute":"/lock"}}}"#
                case "close":
                    if command["instance"] as? String == "form" {
                        XCTAssertEqual(teardown.wait(timeout: .now()), .success, "Retired the visible form")
                    } else {
                        XCTAssertEqual(command["instance"] as? String, "stale")
                        retired.fulfill()
                    }
                default: break
                }
                return #"{"version":1,"revision":0}"#
            }))
        let form = NativeScreenController(try XCTUnwrap(opened.screen), host: host, reply: opened)
        let navigation = UINavigationController(rootViewController: form)
        let window = try await mount(navigation)
        defer { window.isHidden = true }
        form.perform("save")
        await fulfillment(of: [loading], timeout: 2)
        host.active = false
        host.foregroundGeneration += 1
        host.active = true
        release.signal()
        await fulfillment(of: [retired], timeout: 2)
        XCTAssertTrue(navigation.topViewController === form)
        XCTAssertFalse(form.navigationBlocked)
        var resubmitted: Bool?
        form.perform("save") { resubmitted = $0 }
        XCTAssertEqual(resubmitted, false, "A confirmed write must not run again after an interrupted open")
        teardown.signal()
        form.closeSession()
    }

    func testNewSecureInputSurvivesSaveAndDestinationRead() async throws {
        for gate in ["action", "open"] {
            let held = expectation(description: "Delayed \(gate)")
            let release = DispatchSemaphore(value: 0)
            let opened = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
                {"version":1,"instance":"form","revision":0,"screen":{"route":"/new","title":"Connect",
                "actions":[{"id":"save","label":"Save","commit":true}],
                "form":{"fields":[{"key":"secret","kind":"secure-text","label":"Secret","value":""}]}}}
                """#.utf8))
            let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
                render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
                command: { encoded in
                    let command = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(encoded.utf8)) as? [String: Any])
                    let kind = command["kind"] as? String
                    if kind == gate {
                        held.fulfill()
                        XCTAssertEqual(release.wait(timeout: .now() + 6), .success)
                    }
                    if kind != "action" { XCTAssertNil((command["values"] as? [String: String])?["secret"]) }
                    switch kind {
                    case "action": return #"{"version":1,"revision":0,"response":{"version":1}}"#
                    case "complete": return #"{"version":1,"revision":0,"response":{"version":1,"navigation":{"kind":"replace","route":"/item"}}}"#
                    case "open": return #"{"version":1,"instance":"item","screen":{"route":"/item","title":"Item"}}"#
                    default: return #"{"version":1,"revision":0}"#
                    }
                }))
            let form = NativeScreenController(try XCTUnwrap(opened.screen), host: host, reply: opened)
            let nav = UINavigationController(rootViewController: form)
            let window = try await mount(nav)
            defer { window.isHidden = true }
            let input = try XCTUnwrap(descendants(form.view).compactMap { $0 as? MobileSecureInputField }.first)
            input.text = "first"
            input.sendActions(for: .editingChanged)
            form.perform("save")
            await fulfillment(of: [held], timeout: 4)
            if gate == "open" { XCTAssertEqual(input.text, "", "Programmatic clearing should allow navigation") }
            input.text = "newer"
            input.sendActions(for: .editingChanged)
            release.signal()
            try await waitUntil { !form.navigationBlocked }
            XCTAssertTrue(nav.topViewController === form, "A secure edit during \(gate) disappeared")
            XCTAssertEqual(input.text, "newer")
            form.closeSession()
        }
    }

    func testCheckpointDoesNotWaitForDestinationRead() async throws {
        for kind in ["push", "sheet", "replace"] {
            try await checkCheckpointDuringOpen(kind)
        }
    }

    private func checkCheckpointDuringOpen(_ kind: String) async throws {
        let held = expectation(description: "Reading destination")
        let stored = expectation(description: "Checkpointed newer text")
        let writing = expectation(description: "Another checkpoint is in flight")
        let confirmed = expectation(description: "Receipt preserved the checkpoint")
        let cancelled = expectation(description: "Cancelled \(kind)")
        let release = DispatchSemaphore(value: 0)
        let finishWrite = DispatchSemaphore(value: 0)
        var checkpoints = 0
        let opened = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"form","revision":0,"screen":{"route":"/new","title":"Create",
            "actions":[{"id":"save","label":"Save","commit":true}],
            "form":{"fields":[{"key":"body","kind":"multiline","label":"Body","value":"Original"}]}}}
            """#.utf8))
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
            command: { encoded in
                let command = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(encoded.utf8)) as? [String: Any])
                switch command["kind"] as? String {
                case "hello": return #"{"version":1,"connection":"connected","retainingOpen":true}"#
                case "complete": return #"{"version":1,"revision":0,"effectIds":{"navigation":"open"},"response":{"version":1,"navigation":{"kind":"\#(kind)","route":"/item"}}}"#
                case "open":
                    XCTAssertEqual(command["instance"] as? String, kind == "replace" ? "form" : nil)
                    XCTAssertEqual(command["retaining"] as? String, kind == "replace" ? nil : "form")
                    held.fulfill()
                    XCTAssertEqual(release.wait(timeout: .now() + 6), .success)
                    return #"{"version":1,"instance":"other","screen":{"route":"/item","title":"Item"}}"#
                case "ack":
                    XCTAssertNil(command["values"])
                    XCTAssertEqual((command["receipt"] as? [String: String])?["status"], "cancelled")
                    cancelled.fulfill()
                    return #"{"version":1}"#
                case "checkpoint":
                    XCTAssertEqual(command["instance"] as? String, "form")
                    XCTAssertEqual((command["values"] as? [String: String])?["body"], "Newer")
                    checkpoints += 1
                    if checkpoints == 2 {
                        writing.fulfill()
                        XCTAssertEqual(finishWrite.wait(timeout: .now() + 6), .success)
                    }
                    return #"""
                        {"version":1,"revision":1,"editor":{"values":{"body":"Newer"},"baseline":{"body":"Original"},"dirty":true,
                         "pending":false,"unknown":false,"restored":false,"draftStored":true,"canLeave":false,"canNavigate":false}}
                        """#
                default: return #"{"version":1,"revision":0}"#
                }
            }))
        let hello = MobileHelloNegotiation(capabilities: ["navigation/v1":"available", "editor/v1":"available"],
                                           operations: ["navigation/v1":["deferred-open", "replace"]])
        let connected = try await withCheckedThrowingContinuation { completion in
            host.connect(hello) { completion.resume(with: $0) }
        }
        XCTAssertNil(connected.error)
        let form = NativeScreenController(try XCTUnwrap(opened.screen), host: host, reply: opened)
        let nav = UINavigationController(rootViewController: form)
        let window = try await mount(nav)
        defer { window.isHidden = true }
        form.perform("save")
        await fulfillment(of: [held], timeout: 3)
        let input = try XCTUnwrap(descendants(form.view).compactMap { $0 as? UITextView }.first)
        input.text = "Newer"
        form.textViewDidChange(input)
        form.checkpointForBackground { ok in XCTAssertTrue(ok); stored.fulfill() }
        await fulfillment(of: [stored], timeout: 2)
        form.checkpointForBackground { ok in XCTAssertTrue(ok); confirmed.fulfill() }
        await fulfillment(of: [writing], timeout: 2)
        release.signal()
        try await waitUntil { !form.navigationBlocked }
        finishWrite.signal()
        await fulfillment(of: [confirmed, cancelled], timeout: 2)
        XCTAssertTrue(nav.topViewController === form)
        XCTAssertEqual(input.text, "Newer")
        let retained = await withCheckedContinuation { completion in
            form.checkpointForBackground { completion.resume(returning: $0) }
        }
        XCTAssertTrue(retained)
        form.closeSession()
    }

    func testAuthenticationReturnRequiresTheSamePromptAndAConfirmedResult() async throws {
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }))
        let unlock = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(#"""
            {"id":"unlock","secureStorage":{"operation":"get","protection":"biometric","key":"note","reason":"Unlock"}}
            """#.utf8))
        let info = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(#"{"id":"lookup","deviceInfo":{"operation":"info"}}"#.utf8))
        let accepted = MobileServiceResult(status: "completed", secureStorage: MobileSecureStorageResult(found: true))
        host.foregroundGeneration = 2
        host.interruptedServiceID = "prompt"
        XCTAssertTrue(host.authenticatedReturn("prompt", service: unlock, result: accepted, origin: 1))
        XCTAssertFalse(host.authenticatedReturn("prompt", service: info, result: accepted, origin: 1))
        XCTAssertFalse(host.authenticatedReturn("other", service: unlock, result: accepted, origin: 1))
        XCTAssertFalse(host.authenticatedReturn("prompt", service: unlock, result: accepted, origin: 0))
        XCTAssertFalse(host.authenticatedReturn("prompt", service: unlock, result: MobileServiceResult(status: "cancelled"), origin: 1))
        host.interruptedServiceID = nil
        XCTAssertFalse(host.authenticatedReturn("prompt", service: unlock, result: accepted, origin: 1))
    }

    func testContinuationKeepsForegroundAndCommitThroughRecovery() async throws {
        for kind in ["push", "sheet", "replace"] {
            for interrupted in [true, false] {
                try await checkContinuation(kind, result: "service-result", interrupted: interrupted)
            }
        }
    }

    func testConfirmedChoiceAndFileKeepOriginalSubmission() async throws {
        let installed = Array(MobileFileExtensions.factories.values)
        MobileFileExtensions.install([CompletedFile.self])
        defer { MobileFileExtensions.install(installed) }
        for interrupted in [true, false] {
            try await checkContinuation("sheet", result: "respond", interrupted: interrupted)
            try await checkContinuation("replace", result: "file-result", interrupted: interrupted)
        }
    }

    private func checkContinuation(_ kind: String, result: String, interrupted: Bool) async throws {
        let opened = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"source","revision":0,"screen":{"route":"/new","title":"Create",
             "actions":[{"id":"start","label":"Start"}],
             "form":{"fields":[{"key":"name","kind":"text","label":"Name","value":"First"}]}}}
            """#.utf8))
        let held = expectation(description: "Completing the original action")
        let release = DispatchSemaphore(value: 0)
        let received = expectation(description: "Settled \(kind)")
        var requests: [String] = []
        var recovered = false
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
            command: { encoded in
                let command = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(encoded.utf8)) as? [String: Any])
                let request = command["requestId"] as? String
                switch command["kind"] as? String {
                case "action", "service-result", "respond", "file-result":
                    XCTAssertEqual(command["instance"] as? String, "source")
                    requests.append(try XCTUnwrap(request))
                    if requests.count == 2 {
                        XCTAssertEqual(command["kind"] as? String, result)
                        if result == "respond" {
                            XCTAssertEqual(command["choice"] as? String, "yes")
                        } else {
                            let key = result == "file-result" ? "fileResult" : "serviceResult"
                            XCTAssertEqual((command[key] as? [String: Any])?["status"] as? String, "completed")
                        }
                        throw URLError(.networkConnectionLost)
                    }
                case "complete":
                    XCTAssertEqual(request, requests.last)
                    if requests.count == 1 {
                        held.fulfill()
                        XCTAssertEqual(release.wait(timeout: .now() + 6), .success)
                        if result == "respond" {
                            return #"""
                                {"version":1,"revision":0,"presentationId":"one","response":{"version":1,
                                 "presentation":{"id":"confirm","kind":"sheet","title":"Confirm","commit":true,
                                  "dismissible":false,"choices":[{"id":"yes","label":"Yes","disabled":false}]}}}
                                """#
                        }
                        if result == "file-result" {
                            return #"{"version":1,"revision":0,"fileId":"one","response":{"version":1,"files":{"id":"pick","commit":true,"extension":{"name":"fixture.file/v1","payload":"{}"}}}}"#
                        }
                        return #"{"version":1,"revision":0,"serviceId":"one","response":{"version":1,"service":{"id":"lookup","commit":true,"deviceInfo":{"operation":"info"}}}}"#
                    }
                    if !recovered {
                        recovered = true
                        return #"{"version":1,"error":{"code":"stale","message":"Read again"}}"#
                    }
                    if requests.count == 2 && kind != "push" {
                        return #"{"version":1,"revision":0,"committed":true,"serviceId":"two","response":{"version":1,"service":{"id":"check","deviceInfo":{"operation":"info"}}}}"#
                    }
                    let commit = kind == "push" ? #""committed":true,"# : ""
                    return #"{"version":1,"revision":0,\#(commit)"effectIds":{"navigation":"forward"},"response":{"version":1,"navigation":{"kind":"\#(kind)","route":"/private"}}}"#
                case "open":
                    XCTAssertFalse(interrupted, "The continuation revived the original action")
                    return #"{"version":1,"error":{"code":"offline","message":"Offline"}}"#
                case "ack":
                    XCTAssertEqual(request, requests.last)
                    XCTAssertEqual(command["instance"] as? String, "source")
                    XCTAssertEqual(command["receipt"] as? [String: String], [
                        "id":"forward", "capability":"navigation/v1", "status":interrupted ? "cancelled" : "failed"])
                    received.fulfill()
                default: break
                }
                return #"{"version":1,"revision":0}"#
            }))
        let form = NativeScreenController(try XCTUnwrap(opened.screen), host: host, reply: opened)
        let nav = UINavigationController(rootViewController: form)
        let window = try await mount(nav)
        defer { window.isHidden = true }
        form.perform("start")
        await fulfillment(of: [held], timeout: 3)
        if interrupted {
            host.active = false
            host.foregroundGeneration += 1
            host.active = true
        }
        release.signal()
        if result == "respond" {
            try await waitUntil { form.presentedViewController is UINavigationController && form.presentedViewController?.transitionCoordinator == nil }
            let sheet = try XCTUnwrap(form.presentedViewController as? UINavigationController)
            let table = try XCTUnwrap((sheet.topViewController as? UITableViewController)?.tableView)
            table.delegate?.tableView?(table, didSelectRowAt: IndexPath(row: 0, section: table.numberOfSections - 1))
        }
        await fulfillment(of: [received], timeout: 4)
        XCTAssertEqual(requests.count, kind == "push" ? 2 : 3)
        XCTAssertEqual(Set(requests).count, requests.count)
        XCTAssertTrue(nav.topViewController === form)
        XCTAssertFalse(form.navigationBlocked)
        if !interrupted {
            let alert = try XCTUnwrap(form.presentedViewController as? UIAlertController)
            XCTAssertEqual(alert.title, "Saved, but couldn’t open")
            try await waitUntil { alert.transitionCoordinator == nil }
            alert.dismiss(animated: false)
            try await waitUntil { form.presentedViewController == nil }
        }
        XCTAssertNil(form.presentedViewController)
        var accepted: Bool?
        form.perform("start") { accepted = $0 }
        XCTAssertEqual(accepted, false, "A committed continuation must guard the action that started it")
        form.closeSession()
    }

    func testSavedForwardActionsSurviveInterruptedAndFailedReads() async throws {
        for kind in ["push", "sheet", "replace"] {
            let service = kind == "replace"
            let held = expectation(description: "Blocked \(kind)")
            let release = DispatchSemaphore(value: 0)
            let opened = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
                {"version":1,"instance":"form","revision":0,"screen":{"route":"/new","title":"Create",
                 "actions":[{"id":"create","label":"Create","commit":\#(!service)}],
                 "form":{"fields":[{"key":"title","kind":"text","label":"Name","value":"Example"}]}}}
                """#.utf8))
            var serviceRequest: String?
            var writes = 0
            let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
                render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
                command: { encoded in
                    let command = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(encoded.utf8)) as? [String: Any])
                    switch command["kind"] as? String {
                    case "action": writes += 1
                    case "service-result":
                        serviceRequest = command["requestId"] as? String
                        held.fulfill()
                        XCTAssertEqual(release.wait(timeout: .now() + 6), .success)
                    case "complete":
                        if service && command["requestId"] as? String != serviceRequest {
                            return #"{"version":1,"revision":0,"serviceId":"lookup","response":{"version":1,"service":{"id":"lookup","commit":true,"deviceInfo":{"operation":"info"}}}}"#
                        }
                        let saved = service ? #""saved":{"route":"/item","values":{"title":"Example"}},"# : ""
                        return #"{"version":1,"revision":0,"response":{"version":1,\#(saved)"navigation":{"kind":"\#(kind)","route":"/item"}}}"#
                    case "open":
                        if !service {
                            held.fulfill()
                            XCTAssertEqual(release.wait(timeout: .now() + 6), .success)
                        }
                        if kind == "push" { return #"{"version":1,"error":{"code":"offline","message":"Offline"}}"# }
                        return #"{"version":1,"instance":"stale","screen":{"route":"/item","title":"Private","protection":{"lockRoute":"/lock"}}}"#
                    default: break
                    }
                    return #"{"version":1,"revision":0}"#
                }))
            let form = NativeScreenController(try XCTUnwrap(opened.screen), host: host, reply: opened)
            let nav = UINavigationController(rootViewController: form)
            let window = try await mount(nav)
            defer { window.isHidden = true }
            form.perform("create")
            await fulfillment(of: [held], timeout: 4)
            if kind != "push" {
                host.active = false
                host.foregroundGeneration += 1
                host.active = true
            }
            release.signal()
            try await waitUntil { !form.navigationBlocked }
            XCTAssertTrue(nav.topViewController === form)
            if let alert = form.presentedViewController as? UIAlertController {
                alert.dismiss(animated: false)
                try await waitUntil { form.presentedViewController == nil }
            }
            XCTAssertNil(form.presentedViewController)
            var accepted: Bool?
            form.perform("create") { accepted = $0 }
            XCTAssertEqual(accepted, false, "Unexpected repeat after \(kind)")
            XCTAssertEqual(writes, 1)
            form.closeSession()
        }
    }

    func testNextMessageSurvivesDeferredOpenAndRemainsSendable() async throws {
        for (kind, gate) in [("push", "complete"), ("push", "open"), ("replace", "open"), ("sheet", "failed")] {
            let multiline = kind != "push"
            let held = expectation(description: "Waiting for \(gate) after send")
            let release = DispatchSemaphore(value: 0)
            let settled = expectation(description: "Settled the destination")
            let screen = #"{"route":"/chat","title":"Chat","text":"Welcome","composer":{"action":"send","multiline":\#(multiline)}}"#
            let opened = try JSONDecoder().decode(MobileReply.self, from: Data(#"{"version":1,"instance":"chat","revision":0,"screen":\#(screen)}"#.utf8))
            var sent: [String] = []
            let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
                render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
                command: { encoded in
                    let command = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(encoded.utf8)) as? [String: Any])
                    switch command["kind"] as? String {
                    case "action":
                        sent.append(try XCTUnwrap((command["values"] as? [String: String])?["body"]))
                    case "complete":
                        XCTAssertEqual(command["revision"] as? Int, 0)
                        if sent.count > 1 { return #"{"version":1,"revision":0,"response":{"version":1}}"# }
                        if gate == "complete" {
                            held.fulfill()
                            XCTAssertEqual(release.wait(timeout: .now() + 6), .success)
                        }
                        return #"{"version":1,"revision":0,"effectIds":{"navigation":"sent"},"response":{"version":1,"navigation":{"kind":"\#(kind)","route":"/sent"}}}"#
                    case "open":
                        XCTAssertNotEqual(gate, "complete", "Newer typing should prevent the read")
                        held.fulfill()
                        XCTAssertEqual(release.wait(timeout: .now() + 6), .success)
                        if gate == "failed" { return #"{"version":1,"error":{"code":"offline","message":"Offline"}}"# }
                        return #"{"version":1,"instance":"next","screen":{"route":"/sent","title":"Sent"}}"#
                    case "ack":
                        XCTAssertNil((command["values"] as? [String: String])?["body"])
                        XCTAssertEqual((command["receipt"] as? [String: String])?["status"], gate == "failed" ? "failed" : "cancelled")
                        settled.fulfill()
                    case "render-screen": return #"{"version":1,"instance":"chat","screen":\#(screen)}"#
                    default: break
                    }
                    return #"{"version":1,"revision":0}"#
                }))
            let chat = NativeScreenController(try XCTUnwrap(opened.screen), host: host, reply: opened)
            let nav = UINavigationController(rootViewController: chat)
            let window = try await mount(nav)
            defer { window.isHidden = true }
            let bar = try XCTUnwrap(descendants(chat.view).compactMap { $0 as? MobileComposerBar }.first)
            let input = try XCTUnwrap(descendants(bar).first { $0.accessibilityIdentifier == "native.composer.input" })
            let send = try XCTUnwrap(descendants(bar).first { $0.accessibilityIdentifier == "native.composer.send" } as? UIButton)
            func typeMessage(_ message: String) {
                if let field = input as? UITextField {
                    field.text = message
                    field.sendActions(for: .editingChanged)
                } else if let view = input as? UITextView {
                    view.text = message
                    bar.textViewDidChange(view)
                }
            }
            typeMessage("A")
            send.sendActions(for: .touchUpInside)
            await fulfillment(of: [held], timeout: 3)
            XCTAssertEqual(bar.currentSerializedText, gate == "complete" ? "A" : "")
            if gate != "failed" { typeMessage("B") }
            release.signal()
            await fulfillment(of: [settled], timeout: 3)
            XCTAssertTrue(nav.topViewController === chat)
            if gate == "failed" {
                let alert = try XCTUnwrap(chat.presentedViewController as? UIAlertController)
                try await waitUntil { alert.transitionCoordinator == nil }
                alert.dismiss(animated: false)
                try await waitUntil { chat.presentedViewController == nil }
                typeMessage("B")
            }
            XCTAssertNil(chat.presentedViewController)
            XCTAssertEqual(bar.currentSerializedText, "B")
            XCTAssertTrue(send.isEnabled)
            send.sendActions(for: .touchUpInside)
            try await waitUntil { !chat.navigationBlocked }
            XCTAssertEqual(sent, ["A", "B"])
            XCTAssertTrue(bar.currentSerializedText.isEmpty)
            chat.closeSession()
        }
    }

    func testInlineDraftSurvivesFailedSendAndNewerEdits() async throws {
        let screen = #"{"route":"/room","title":"Room","text":"Hi","composer":{"action":"send","multiline":true,"autoScroll":true,"draftKey":"room","initialText":"seed","persistDraft":true}}"#
        let opened = try JSONDecoder().decode(MobileReply.self, from: Data(#"{"version":1,"instance":"room","screen":\#(screen)}"#.utf8))
        let held = expectation(description: "Second send in flight")
        let release = DispatchSemaphore(value: 0)
        let cleared = expectation(description: "Cleared the sent revision")
        var writes: [String] = []
        var attempts = 0
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/room" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
            command: { encoded in
                let command = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(encoded.utf8)) as? [String: Any])
                switch command["kind"] as? String {
                case "composer-draft":
                    let text = try XCTUnwrap((command["values"] as? [String: String])?["text"])
                    writes.append(text)
                    if text.isEmpty { cleared.fulfill() }
                    let revision = try XCTUnwrap(command["revision"] as? Int)
                    return #"{"version":1,"revision":\#(revision)}"#
                case "action":
                    attempts += 1
                    if attempts == 1 { return #"{"version":1,"error":{"code":"validation","message":"Try again"}}"# }
                case "complete":
                    if attempts == 2 {
                        held.fulfill()
                        XCTAssertEqual(release.wait(timeout: .now() + 5), .success)
                    }
                    return #"{"version":1,"revision":0,"committed":true,"response":{"version":1}}"#
                default: break
                }
                return #"{"version":1,"revision":0}"#
            }))
        let chat = NativeScreenController(try XCTUnwrap(opened.screen), host: host, reply: opened)
        let window = try await mount(UINavigationController(rootViewController: chat))
        defer { window.isHidden = true }
        let bar = try XCTUnwrap(descendants(chat.view).compactMap { $0 as? MobileComposerBar }.first)
        let input = try XCTUnwrap(descendants(bar).first { $0.accessibilityIdentifier == "native.composer.input" } as? UITextView)
        let send = try XCTUnwrap(descendants(bar).first { $0.accessibilityIdentifier == "native.composer.send" } as? UIButton)
        XCTAssertEqual(input.text, "seed")
        input.text = " message\none "
        bar.textViewDidChange(input)
        send.sendActions(for: .touchUpInside)
        try await waitUntil { !chat.navigationBlocked }
        XCTAssertEqual(input.text, " message\none ")
        if let alert = chat.presentedViewController {
            try await waitUntil { alert.transitionCoordinator == nil }
            alert.dismiss(animated: false)
            try await waitUntil { chat.presentedViewController == nil }
        }
        send.sendActions(for: .touchUpInside)
        await fulfillment(of: [held], timeout: 3)
        input.text = "next"
        bar.textViewDidChange(input)
        release.signal()
        try await waitUntil { !chat.navigationBlocked }
        XCTAssertEqual(input.text, "next")
        send.sendActions(for: .touchUpInside)
        await fulfillment(of: [cleared], timeout: 3)
        XCTAssertEqual(writes, [" message\none ", "next", ""])
        XCTAssertTrue(bar.currentSerializedText.isEmpty)
        chat.closeSession()
    }

    func testLegacyReplacementRetainsUnsavedInput() async throws {
        let original = #"""
            {"route":"/form","title":"Example","actions":[{"id":"more","label":"More"}],
             "form":{"fields":[{"key":"enabled","kind":"toggle","label":"Enable","value":"false"}]}}
            """#
        let model = try JSONDecoder().decode(MobileScreen.self, from: Data(original.utf8))
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { route, _ in
                XCTAssertEqual(route, "/form")
                return #"{"version":1,"screen":\#(original)}"#
            }, dispatch: { _, _, _ in
                #"{"version":1,"navigation":{"kind":"replace","route":"/more"},"screen":{"route":"/more","title":"More","text":"Extra"}}"#
            }))
        let form = NativeScreenController(model, host: host)
        let navigation = UINavigationController(rootViewController: form)
        let window = try await mount(navigation)
        defer { window.isHidden = true }
        let toggle = try XCTUnwrap(descendants(form.view).compactMap { $0 as? UISwitch }.first)
        toggle.isOn = true
        toggle.sendActions(for: .valueChanged)
        form.perform("more")
        try await waitUntil { navigation.topViewController?.title == "More" && navigation.transitionCoordinator == nil }
        XCTAssertEqual(navigation.viewControllers.count, 2)
        navigation.popViewController(animated: false)
        try await waitUntil { form.view.window === window && navigation.transitionCoordinator == nil }
        XCTAssertTrue(navigation.topViewController === form)
        XCTAssertTrue(toggle.isDescendant(of: form.view))
        XCTAssertTrue(toggle.isOn)
    }

    func testGridSelectionPreservesSystemBackAndPop() async throws {
        let (window, navigation, controller) = try await pushGrid()
        defer { window.isHidden = true }
        let item = controller.navigationItem
        XCTAssertTrue(controller.view.subviews.contains { $0 is MobileCollectionGridView })
        XCTAssertEqual(item.leftBarButtonItem?.accessibilityIdentifier, "native.selection-mode")
        XCTAssertTrue(navigation.navigationBar.topItem === item)
        XCTAssertEqual(navigation.navigationBar.backItem?.title, "Lists")
        XCTAssertTrue(item.leftItemsSupplementBackButton)
        XCTAssertFalse(item.hidesBackButton)
        XCTAssertTrue(try XCTUnwrap(navigation.interactivePopGestureRecognizer).isEnabled)
        XCTAssertTrue(navigation.popViewController(animated: false) === controller)
        XCTAssertEqual(navigation.topViewController?.title, "Lists")
        XCTAssertTrue(navigation.navigationBar.isUserInteractionEnabled)
    }

    func testActionAndRefreshLeaveNavigationItemsAlone() async throws {
        let (window, navigation, controller) = try await pushGrid()
        defer { window.isHidden = true }
        let item = controller.navigationItem
        let action = try XCTUnwrap(item.rightBarButtonItem)
        var backWrites = 0
        var titleWrites = 0
        let backObserver = item.observe(\.hidesBackButton) { _, _ in backWrites += 1 }
        let titleObserver = item.observe(\.title) { _, _ in titleWrites += 1 }
        defer { backObserver.invalidate(); titleObserver.invalidate() }
        controller.perform("reverse")
        XCTAssertTrue(controller.navigationBlocked)
        XCTAssertTrue(action.isEnabled)
        XCTAssertFalse(item.hidesBackButton)
        XCTAssertFalse(navigation.navigationBar.isUserInteractionEnabled)
        XCTAssertFalse(try XCTUnwrap(navigation.interactivePopGestureRecognizer).isEnabled)
        try await waitUntil { self.descendants(controller.view).contains { $0.accessibilityLabel?.contains("Apples") == true } }
        XCTAssertFalse(controller.navigationBlocked)
        XCTAssertTrue(navigation.navigationBar.isUserInteractionEnabled)
        XCTAssertTrue(try XCTUnwrap(navigation.interactivePopGestureRecognizer).isEnabled)
        XCTAssertTrue(item.rightBarButtonItem === action)
        XCTAssertEqual(backWrites, 0)
        XCTAssertEqual(titleWrites, 0)
        var renamed = try JSONDecoder().decode(MobileScreen.self, from: Data(grid.utf8))
        renamed.title = "New title"
        controller.applyRefreshedList(renamed, list: try XCTUnwrap(renamed.list), values: [:])
        XCTAssertEqual(item.title, "New title")
        XCTAssertEqual(titleWrites, 1)
    }

    private func assertPopBlocked(_ navigation: UINavigationController, _ blocked: Bool) throws {
        XCTAssertEqual(try XCTUnwrap(navigation.interactivePopGestureRecognizer).isEnabled, !blocked)
        #if compiler(>=6.2)
        if #available(iOS 26.0, macCatalyst 26.0, *) {
            XCTAssertEqual(try XCTUnwrap(navigation.interactiveContentPopGestureRecognizer).isEnabled, !blocked)
        }
        #endif
        XCTAssertEqual(navigation.isModalInPresentation, blocked)
    }

    func testCommitAndNavigationKeepCleanDraftChromeStable() async throws {
        let navigation = UINavigationController(rootViewController: UIViewController())
        let window = try await mount(navigation)
        defer { window.isHidden = true }
        let opened = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"note","revision":0,"screen":{"route":"/note","title":"Note",
             "actions":[{"id":"save","label":"Save","commit":true}],"form":{"fields":[
             {"key":"type","kind":"select","label":"Type","value":"a","options":[{"value":"a","label":"A"}]},
             {"key":"level","kind":"slider","label":"Level","value":"1","slider":{"min":0,"max":5,"step":1}}],
             "draft":{"key":"note","changed":"Changed","restored":"Restored","backLabel":"Leave","title":"Keep?",
             "message":"Keep changes?","keepEditing":"Edit","keepDraft":"Keep","discard":"Discard"}}}}
            """#.utf8))
        let backend = GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
            command: { encoded in
                let command = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(encoded.utf8)) as? [String: Any])
                if command["kind"] as? String == "complete" {
                    return #"{"version":1,"revision":0,"response":{"version":1,"announcement":"Saved"}}"#
                }
                return #"{"version":1,"revision":0}"#
            })
        let controller = NativeScreenController(try XCTUnwrap(opened.screen), host: MobileHost(backend), reply: opened)
        navigation.pushViewController(controller, animated: false)
        try await waitUntil { controller.viewIfLoaded?.window === window }
        let item = controller.navigationItem
        let save = try XCTUnwrap(item.rightBarButtonItem)
        let select = try XCTUnwrap(descendants(controller.view).first { $0.accessibilityIdentifier == "native.field.type" } as? UIButton)
        let menu = try XCTUnwrap(select.menu)
        let slider = try XCTUnwrap(descendants(controller.view).compactMap { $0 as? MobileSliderControl }.first)
        var writes = 0
        let observers = [item.observe(\.hidesBackButton) { _, _ in writes += 1 },
                         item.observe(\.title) { _, _ in writes += 1 },
                         save.observe(\.isEnabled) { _, _ in writes += 1 }]
        defer { observers.forEach { $0.invalidate() } }
        for commit in [true, false] {
            if commit { controller.perform("save") } else { controller.setNavigationInFlight(true) }
            XCTAssertTrue(controller.navigationBlocked)
            XCTAssertFalse(item.hidesBackButton)
            XCTAssertNil(item.leftBarButtonItem)
            XCTAssertFalse(navigation.navigationBar.isUserInteractionEnabled)
            try assertPopBlocked(navigation, true)
            slider.step(by: 1)
            XCTAssertEqual(slider.value, "1")
            if !commit { controller.setNavigationInFlight(false) }
            try await waitUntil { !controller.navigationBlocked }
            XCTAssertTrue(navigation.navigationBar.isUserInteractionEnabled)
            try assertPopBlocked(navigation, false)
            XCTAssertTrue(item.rightBarButtonItem === save)
            XCTAssertTrue(select.menu === menu)
            XCTAssertEqual(writes, 0)
        }
    }

    func testSortKeepsMountedHeader() async throws {
        let screen = try JSONDecoder().decode(MobileScreen.self, from: Data(#"""
            {"route":"/table","title":"Fruit","table":{"columns":[{"id":"name","label":"Name","sort":"text"}],
             "rows":[{"id":"2","cells":["Pear"]},{"id":"1","cells":["Apple"]}]}}
            """#.utf8))
        let backend = GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() })
        let controller = NativeScreenController(screen, host: MobileHost(backend))
        let window = try await mount(UINavigationController(rootViewController: controller))
        defer { window.isHidden = true }
        try await waitUntil { controller.viewIfLoaded?.window === window }
        let header = try XCTUnwrap(descendants(controller.view).first { $0.accessibilityIdentifier == "native.table.header.name" } as? UIButton)
        for value in ["Sorted ascending", "Sorted descending"] {
            header.sendActions(for: .touchUpInside)
            XCTAssertTrue(header.window === window)
            XCTAssertEqual(header.accessibilityValue, value)
        }
    }

    func testUncertainCleanEditorStillHidesBack() async throws {
        for pending in [true, false] {
            let navigation = UINavigationController(rootViewController: UIViewController())
            let window = try await mount(navigation)
            defer { window.isHidden = true }
            let opened = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
                {"version":1,"instance":"note","revision":0,"screen":{"route":"/note","title":"Note",
                 "form":{"fields":[{"key":"body","kind":"multiline","label":"Body","value":"Original"}]}},
                 "editor":{"values":{"body":"Original"},"baseline":{"body":"Original"},"dirty":false,
                 "pending":\#(pending),"unknown":\#(!pending),"restored":false,"draftStored":false,
                 "canLeave":false,"canNavigate":false}}
                """#.utf8))
            let backend = GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
                render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() })
            let controller = NativeScreenController(try XCTUnwrap(opened.screen), host: MobileHost(backend), reply: opened)
            navigation.pushViewController(controller, animated: false)
            try await waitUntil { controller.viewIfLoaded?.window === window }
            controller.setNavigationInFlight(false)
            XCTAssertTrue(controller.navigationBlocked)
            XCTAssertTrue(controller.navigationItem.hidesBackButton)
            try assertPopBlocked(navigation, true)
        }
    }

    func testUnchangedListRefreshKeepsRowActionsMounted() async throws {
        let screen = try JSONDecoder().decode(MobileScreen.self, from: Data(#"""
            {"route":"/list","title":"Fruit","list":{"rows":[{"id":"pear","title":"Pear","destination":"",
             "trailingActions":[{"id":"save","label":"Save"}]}]}}
            """#.utf8))
        let backend = GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() })
        let controller = NativeScreenController(screen, host: MobileHost(backend))
        let window = try await mount(UINavigationController(rootViewController: controller))
        defer { window.isHidden = true }
        try await waitUntil { controller.viewIfLoaded?.window === window }
        window.layoutIfNeeded()
        let button = try XCTUnwrap(descendants(controller.view).first { $0.accessibilityIdentifier == "native.row-actions.pear" })
        var renamed = screen
        renamed.title = "Fresh fruit"
        controller.applyRefreshedList(renamed, list: try XCTUnwrap(renamed.list), values: [:])
        window.layoutIfNeeded()
        XCTAssertEqual(controller.navigationItem.title, renamed.title)
        XCTAssertTrue(button.window === window)
    }

    private func mountListRefresh(_ content: String, refreshedContent: String? = nil, holdSave: DispatchSemaphore? = nil,
                                  holdRead: DispatchSemaphore? = nil) async throws -> (UIWindow, NativeScreenController, UITableView) {
        let initial = #"{"route":"/fruit","title":"Fruit",\#(content)}"#
        let refreshed = #"{"route":"/fruit","title":"Fresh fruit",\#(refreshedContent ?? content)}"#
        let screen = try JSONDecoder().decode(MobileScreen.self, from: Data(initial.utf8))
        let backend = GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/fruit" }, render: { _, _ in
            if let holdRead { XCTAssertEqual(holdRead.wait(timeout: .now() + 5), .success) }
            return #"{"version":1,"screen":\#(refreshed)}"#
        }, dispatch: { _, action, _ in
            XCTAssertEqual(action, "save")
            if let holdSave { XCTAssertEqual(holdSave.wait(timeout: .now() + 5), .success) }
            return #"{"version":1}"#
        })
        let controller = NativeScreenController(screen, host: MobileHost(backend))
        let window = try await mount(UINavigationController(rootViewController: controller))
        try await waitUntil { controller.viewIfLoaded?.window === window }
        window.layoutIfNeeded()
        let table = try XCTUnwrap(descendants(controller.view).compactMap { $0 as? UITableView }.first)
        return (window, controller, table)
    }

    func testTableSelectionAfterDynamicTypeChangeDuringSave() async throws {
        for disabled in [false, true] {
            let release = DispatchSemaphore(value: 0)
            let (window, controller, table) = try await mountListRefresh(#"""
                "actions":[{"id":"save","label":"Save"}],"table":{"selection":{"key":"selected","maximum":1},
                "columns":[{"id":"name","label":"Name","sort":"text"}],
                "rows":[{"id":"a","cells":["Apple"],"disabled":\#(disabled)}]}
                """#, holdSave: release)
            defer { release.signal(); window.isHidden = true }
            func selectionButton() throws -> UIButton {
                try XCTUnwrap(descendants(table).first { $0.accessibilityIdentifier == "native.table.select.a" } as? UIButton)
            }
            XCTAssertEqual(try selectionButton().isEnabled, !disabled)
            controller.perform("save")
            window.traitOverrides.preferredContentSizeCategory = .accessibilityLarge
            window.layoutIfNeeded()
            try await waitUntil { table.traitCollection.preferredContentSizeCategory == .accessibilityLarge }
            table.layoutIfNeeded()
            XCTAssertTrue(controller.navigationBlocked)
            XCTAssertFalse(table.isUserInteractionEnabled)
            try selectionButton().sendActions(for: .touchUpInside)
            release.signal()
            try await waitUntil { controller.title == "Fresh fruit" && !controller.navigationBlocked }
            window.layoutIfNeeded()
            XCTAssertTrue(table.isUserInteractionEnabled)
            XCTAssertEqual(try selectionButton().isEnabled, !disabled)
            XCTAssertEqual(try selectionButton().accessibilityValue, "Not selected")
            try selectionButton().sendActions(for: .touchUpInside)
            table.layoutIfNeeded()
            XCTAssertEqual(try selectionButton().accessibilityValue, disabled ? "Not selected" : "Selected")
        }
    }

    private var reorderList: String {
        let rows = (0..<90).map { #"{"id":"\#($0)","title":"Fruit \#($0)","destination":""}"# }.joined(separator: ",")
        return #""list":{"refreshable":true,"reorderAction":"move","rows":[\#(rows)]}"#
    }

    private func scrollAwayAndBack(_ table: UITableView) {
        for row in [70, 0] {
            let index = IndexPath(row: row, section: 0)
            table.scrollToRow(at: index, at: .top, animated: false)
            table.layoutIfNeeded()
            XCTAssertNotNil(table.cellForRow(at: index))
        }
    }

    func testReusedRowKeepsReorderActionsAcrossFastRefresh() async throws {
        let (window, controller, table) = try await mountListRefresh(reorderList)
        defer { window.isHidden = true }
        let first = IndexPath(row: 0, section: 0)
        func moveDown() throws -> UIAccessibilityCustomAction {
            let cell = try XCTUnwrap(table.cellForRow(at: first))
            XCTAssertNotNil(cell.accessoryView)
            return try XCTUnwrap(cell.contentView.accessibilityCustomActions?.first { $0.name == "Move down" })
        }
        _ = try moveDown()
        try XCTUnwrap(table.refreshControl).sendActions(for: .valueChanged)
        scrollAwayAndBack(table)
        let accessory = try XCTUnwrap(table.cellForRow(at: first)?.accessoryView)
        let move = try moveDown()
        let invoke = try XCTUnwrap(move.actionHandler)
        XCTAssertFalse(invoke(move))
        try await waitUntil { controller.title == "Fresh fruit" }
        window.layoutIfNeeded()
        XCTAssertTrue(try moveDown() === move)
        XCTAssertTrue(table.cellForRow(at: first)?.accessoryView === accessory)
        controller.setNavigationInFlight(true)
        XCTAssertFalse(invoke(move))
        controller.setNavigationInFlight(false)
    }

    private func dragHandle(_ table: UITableView) throws -> UIView {
        table.layoutIfNeeded()
        XCTAssertTrue(table.isEditing)
        let cell = try XCTUnwrap(table.cellForRow(at: IndexPath(row: 0, section: 0)))
        let handles = descendants(cell).filter { String(describing: type(of: $0)).contains("ReorderControl") }
        XCTAssertEqual(handles.count, 1)
        return try XCTUnwrap(handles.first)
    }

    func testReusedRowRestoresDragHandleAfterRefreshInReorderMode() async throws {
        for held in [false, true] {
            for changed in [false, true] {
                let release = held ? DispatchSemaphore(value: 0) : nil
                let content = changed ? reorderList.replacingOccurrences(of: "Fruit 0", with: "Apple") : reorderList
                let (window, controller, table) = try await mountListRefresh(reorderList, refreshedContent: content, holdRead: release)
                defer { release?.signal(); window.isHidden = true }
                let first = IndexPath(row: 0, section: 0)
                controller.setReorderMode(true, animated: false)
                _ = try dragHandle(table)
                try XCTUnwrap(table.refreshControl).sendActions(for: .valueChanged)
                if held { try await waitUntil { table.tableFooterView != nil } }
                scrollAwayAndBack(table)
                XCTAssertFalse(controller.tableView(table, canEditRowAt: first))
                XCTAssertFalse(controller.tableView(table, canMoveRowAt: first))
                release?.signal()
                try await waitUntil { controller.title == "Fresh fruit" }
                XCTAssertTrue(controller.tableView(table, canMoveRowAt: first))
                _ = try dragHandle(table)
                XCTAssertEqual(table.cellForRow(at: first)?.contentView.accessibilityLabel, changed ? "Apple" : "Fruit 0")
            }
        }
    }

    func testStationaryReorderControlsStayMountedDuringRefresh() async throws {
        let (window, controller, table) = try await mountListRefresh(reorderList)
        defer { window.isHidden = true }
        controller.setReorderMode(true, animated: false)
        let handle = try dragHandle(table)
        try XCTUnwrap(table.refreshControl).sendActions(for: .valueChanged)
        try await waitUntil { controller.title == "Fresh fruit" }
        XCTAssertTrue(try dragHandle(table) === handle)
    }

    func testReorderRejectsDragDuringReadAndSave() async throws {
        let content = #""actions":[{"id":"save","label":"Save","commit":true}],\#(reorderList)"#
        for saving in [false, true] {
            let release = DispatchSemaphore(value: 0)
            let (window, controller, table) = try await mountListRefresh(
                content, holdSave: saving ? release : nil, holdRead: saving ? nil : release)
            defer { release.signal(); window.isHidden = true }
            let first = IndexPath(row: 0, section: 0)
            let second = IndexPath(row: 1, section: 0)
            controller.setReorderMode(true, animated: false)
            _ = try dragHandle(table)
            if saving {
                controller.perform("save")
                XCTAssertTrue(controller.navigationBlocked)
            } else {
                try XCTUnwrap(table.refreshControl).sendActions(for: .valueChanged)
            }
            XCTAssertFalse(controller.tableView(table, canMoveRowAt: first))
            XCTAssertEqual(controller.tableView(table, targetIndexPathForMoveFromRowAt: first, toProposedIndexPath: second), first)
            controller.tableView(table, moveRowAt: first, to: second)
            table.layoutIfNeeded()
            XCTAssertEqual(table.cellForRow(at: first)?.accessibilityIdentifier, "native.row.0")
            release.signal()
            try await waitUntil { controller.title == "Fresh fruit" }
            _ = try dragHandle(table)
        }
    }

    func testSelectDuringFastRefreshLeavesNoStaleCancel() async throws {
        let reads = DispatchSemaphore(value: 1)
        let (window, controller, table) = try await mountListRefresh(#"""
            "list":{"refreshable":true,"selection":{"key":"selected"},"rows":[{"id":"a","title":"Apple","destination":""}]}
            """#, holdRead: reads)
        defer { reads.signal(); window.isHidden = true }
        func cancelButton() -> UIButton? {
            table.tableFooterView.flatMap { descendants($0).first { $0.accessibilityIdentifier == "native.list.cancel" } as? UIButton }
        }
        let refresh = try XCTUnwrap(table.refreshControl)
        let select = try XCTUnwrap(controller.navigationItem.leftBarButtonItem?.primaryAction)
        refresh.sendActions(for: .valueChanged)
        UIButton().sendAction(select)
        XCTAssertEqual(controller.navigationItem.leftBarButtonItem?.title, "Done")
        XCTAssertNil(cancelButton())
        try await waitUntil { controller.title == "Fresh fruit" }
        try await Task.sleep(nanoseconds: 200_000_000)
        XCTAssertNil(table.tableFooterView)
        XCTAssertNil(cancelButton())

        let selection = try XCTUnwrap(descendants(table).first { $0.accessibilityIdentifier == "native.select.a" })
        refresh.sendActions(for: .valueChanged)
        try await waitUntil { cancelButton() != nil }
        let stale = try XCTUnwrap(cancelButton())
        XCTAssertEqual(stale.accessibilityLabel, "Cancel loading")
        reads.signal()
        try await waitUntil { table.tableFooterView == nil }
        stale.sendActions(for: .touchUpInside)
        XCTAssertNil(table.tableFooterView)
        XCTAssertFalse(descendants(controller.view).contains { $0.accessibilityIdentifier == "native.list.retry" })
        XCTAssertTrue(selection.window === window)

        refresh.sendActions(for: .valueChanged)
        stale.sendActions(for: .touchUpInside)
        try await waitUntil { cancelButton() != nil }
        reads.signal()
        try await waitUntil { table.tableFooterView == nil }
    }

    func testSlowRefreshStillOffersCancellation() async throws {
        let release = DispatchSemaphore(value: 0)
        let (window, _, controller) = try await pushGrid(holdRead: release)
        defer { release.signal(); window.isHidden = true }
        controller.perform("reverse")
        try await waitUntil { self.descendants(controller.view).contains { $0.accessibilityIdentifier == "native.list.cancel" } }
        let cancel = try XCTUnwrap(descendants(controller.view).first { $0.accessibilityIdentifier == "native.list.cancel" } as? UIButton)
        cancel.sendActions(for: .touchUpInside)
        try await waitUntil { self.descendants(controller.view).contains { $0.accessibilityIdentifier == "native.list.retry" } }
        XCTAssertTrue(descendants(controller.view).contains { $0.accessibilityLabel?.contains("Pears") == true })
    }

    func testPrivacyLockRetiresBusyEditorWithoutLockingParent() async throws {
        let screen = try JSONDecoder().decode(MobileScreen.self, from: Data(#"""
            {"route":"/note","title":"Note","protection":{"lockRoute":"/locked"},
             "form":{"fields":[{"key":"body","kind":"multiline","label":"Body","value":"Private"}]}}
            """#.utf8))
        let backend = GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() })
        let host = MobileHost(backend)
        let parent = NativeScreenController(try JSONDecoder().decode(MobileScreen.self, from: Data(grid.utf8)), host: host)
        let navigation = UINavigationController(rootViewController: parent)
        let window = try await mount(navigation)
        defer { window.isHidden = true }
        let controller = NativeScreenController(screen, host: host)
        navigation.pushViewController(controller, animated: false)
        try await waitUntil { controller.viewIfLoaded?.window === window }
        let input = try XCTUnwrap(descendants(controller.view).compactMap { $0 as? UITextView }.first)
        controller.setNavigationInFlight(true)
        XCTAssertFalse(navigation.navigationBar.isUserInteractionEnabled)
        controller.retireProtectedScreen()
        parent.skipRefreshOnAppear = true
        navigation.setViewControllers([parent], animated: false)
        try await waitUntil { parent.viewIfLoaded?.window === window }
        XCTAssertTrue(controller.navigationBlocked)
        XCTAssertEqual(input.text, "")
        XCTAssertTrue(controller.view.subviews.isEmpty)
        XCTAssertTrue(navigation.navigationBar.isUserInteractionEnabled)
        try assertPopBlocked(navigation, false)
    }

    func testActionOnlyLocksItsOwnScreen() async throws {
        let (window, navigation, controller) = try await pushGrid()
        defer { window.isHidden = true }
        controller.perform("reverse")
        XCTAssertFalse(navigation.navigationBar.isUserInteractionEnabled)
        let next = UIViewController()
        navigation.pushViewController(next, animated: false)
        try await waitUntil { !controller.navigationBlocked && next.viewIfLoaded?.window === window }
        XCTAssertTrue(navigation.navigationBar.isUserInteractionEnabled)
        navigation.popViewController(animated: false)
        XCTAssertTrue(navigation.navigationBar.isUserInteractionEnabled)
    }

    private func descendants(_ root: UIView) -> [UIView] {
        [root] + root.subviews.flatMap(descendants)
    }

    func testResumeRestoresDirtyDraftLeaveControl() async throws {
        for (pending, unknown) in [(false, false), (true, false), (false, true)] {
            try await checkDraftLeaveAfterResume(pending: pending, unknown: unknown)
        }
    }

    func testResumeDuringAnimatedPopRestoresDraftLeaveControl() async throws {
        for (pending, unknown) in [(false, false), (true, false), (false, true)] {
            try await checkDraftLeaveAfterResume(pending: pending, unknown: unknown, duringPop: true)
        }
    }

    private func checkDraftLeaveAfterResume(pending: Bool, unknown: Bool, duringPop: Bool = false) async throws {
        let root = #"{"version":1,"screen":{"route":"/","title":"Notes"}}"#
        var preparingNavigation = duringPop
        let backend = GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in root }, dispatch: { _, _, _ in preconditionFailure() },
            command: { encoded in
                let command = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(encoded.utf8)) as? [String: Any])
                switch command["kind"] as? String {
                case "hello": return #"{"version":1,"connection":"connection"}"#
                case "open": return root
                case "checkpoint": break
                default: return #"{"version":1}"#
                }
                XCTAssertEqual((command["values"] as? [String: String])?["body"], "Draft")
                let revision = try XCTUnwrap(command["revision"] as? Int)
                defer { preparingNavigation = false }
                return #"""
                    {"version":1,"revision":\#(revision),
                     "editor":{"values":{"body":"Draft"},"baseline":{"body":"Original"},"dirty":true,
                     "pending":\#(!preparingNavigation && pending),"unknown":\#(!preparingNavigation && unknown),
                     "restored":false,"draftStored":true,
                     "canLeave":false,"canNavigate":false}}
                    """#
            })
        let opened = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"note","revision":0,"screen":{"route":"/note","title":"Note",
             "form":{"fields":[{"key":"body","kind":"multiline","label":"Body","value":"Original"}],
             "draft":{"key":"note","changed":"Changed","restored":"Restored","backLabel":"Leave","title":"Keep?",
             "message":"Keep changes?","keepEditing":"Edit","keepDraft":"Keep","discard":"Discard"}}}}
            """#.utf8))
        let host = MobileHost(backend)
        let renderer = GofastrNativeRenderer(host: host)
        try await waitUntil { UIApplication.shared.connectedScenes.contains { $0 is UIWindowScene } }
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = renderer.makeWindow(scene: scene)
        defer { renderer.stop(); window.isHidden = true }
        let navigation = try XCTUnwrap(window.rootViewController as? UINavigationController)
        try await waitUntil { navigation.topViewController is NativeScreenController && UIApplication.shared.applicationState == .active }
        let controller = NativeScreenController(try XCTUnwrap(opened.screen), host: host, reply: opened)
        navigation.pushViewController(controller, animated: false)
        try await waitUntil { controller.viewIfLoaded?.window === window }
        let input = try XCTUnwrap(descendants(controller.view).compactMap { $0 as? UITextView }.first)
        input.text = "Draft"
        controller.textViewDidChange(input)
        let leave = try XCTUnwrap(controller.navigationItem.leftBarButtonItem)
        XCTAssertEqual(leave.title, "Leave")
        XCTAssertTrue(leave.isEnabled)

        let status = try XCTUnwrap(descendants(controller.view).first { $0.accessibilityIdentifier == "native.status" } as? UILabel)
        if duringPop {
            let ready = await withCheckedContinuation { continuation in
                controller.prepareForNavigation { continuation.resume(returning: $0) }
            }
            XCTAssertTrue(ready)
            let child = UIViewController()
            navigation.pushViewController(child, animated: false)
            try await waitUntil { child.viewIfLoaded?.window === window }
            XCTAssertTrue(navigation.popViewController(animated: true) === child)
            try await waitUntil { controller.viewIfLoaded?.window === window && navigation.transitionCoordinator != nil }
        }
        renderer.suspend()
        try await waitUntil { status.text == "Changed" && !leave.isEnabled }
        XCTAssertTrue(controller.navigationBlocked)
        XCTAssertFalse(leave.isEnabled)

        if duringPop { XCTAssertNotNil(navigation.transitionCoordinator) }
        renderer.resume()
        if duringPop { try await waitUntil { navigation.transitionCoordinator == nil } }
        XCTAssertTrue(host.active)
        XCTAssertEqual(controller.navigationBlocked, pending || unknown)
        XCTAssertEqual(leave.isEnabled, !pending && !unknown)
        XCTAssertEqual(input.text, "Draft")
        XCTAssertTrue(controller.navigationItem.hidesBackButton)
        XCTAssertTrue(controller.navigationItem.leftBarButtonItem === leave)
        try assertPopBlocked(navigation, true)
        XCTAssertTrue(UIApplication.shared.sendAction(try XCTUnwrap(leave.action), to: leave.target, from: leave, for: nil))
        if pending || unknown {
            XCTAssertNil(controller.presentedViewController)
        } else {
            let prompt = try XCTUnwrap(controller.presentedViewController as? UIAlertController)
            try await waitUntil { prompt.viewIfLoaded?.window === window && prompt.transitionCoordinator == nil }
            XCTAssertEqual(prompt.actions.compactMap(\.title), ["Edit", "Keep", "Discard"])
            controller.dismiss(animated: false)
        }
    }

    func testServiceAppliesDirtyDraftWithoutClearingLeaveProtection() async throws {
        try await checkServiceDraft(editDuringService: false)
    }

    func testServiceDoesNotReplaceNewerTyping() async throws {
        try await checkServiceDraft(editDuringService: true)
    }

    func testNonpresentingServiceKeepsBackUntilDraftBecomesDirty() async throws {
        try await checkServiceDraft(editDuringService: false, initiallyDirty: false)
    }

    private func checkServiceDraft(editDuringService: Bool, initiallyDirty: Bool = true) async throws {
        let navigation = UINavigationController(rootViewController: UIViewController())
        let window = try await mount(navigation)
        defer { window.isHidden = true }
        let submitted = expectation(description: "Service outcome submitted")
        let release = DispatchSemaphore(value: 0)
        var serviceRequest: String?
        let backend = GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
            command: { encoded in
                let command = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(encoded.utf8)) as? [String: Any])
                let revision = command["revision"] as? Int ?? 0
                switch command["kind"] as? String {
                case "service-result":
                    serviceRequest = command["requestId"] as? String
                    XCTAssertEqual((command["serviceResult"] as? [String: Any])?["status"] as? String, "completed")
                    submitted.fulfill()
                    XCTAssertEqual(release.wait(timeout: .now() + 5), .success)
                case "complete":
                    if command["requestId"] as? String == serviceRequest {
                        return #"""
                            {"version":1,"revision":\#(revision),"response":{"version":1,"announcement":"Inserted"},
                             "editor":{"values":{"body":"Draft + contact"},"baseline":{"body":"Original"},"dirty":true,
                             "pending":false,"unknown":false,"restored":false,"draftStored":true,"canLeave":false,"canNavigate":false}}
                            """#
                    }
                    return #"{"version":1,"revision":\#(revision),"serviceId":"opaque","response":{"version":1,"service":{"id":"insert","deviceInfo":{"operation":"info"}}}}"#
                default: break
                }
                return #"{"version":1,"revision":\#(revision)}"#
            })
        let opened = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"note","revision":0,"screen":{"route":"/note","title":"Note",
             "actions":[{"id":"insert","label":"Insert"}],"form":{"fields":[{"key":"body","kind":"multiline","label":"Body","value":"Original"}],
             "draft":{"key":"note","changed":"Changed","restored":"Restored","backLabel":"Leave","title":"Keep?",
             "message":"Keep changes?","keepEditing":"Edit","keepDraft":"Keep","discard":"Discard"}}}}
            """#.utf8))
        let controller = NativeScreenController(try XCTUnwrap(opened.screen), host: MobileHost(backend), reply: opened)
        navigation.pushViewController(controller, animated: false)
        let input = try XCTUnwrap(descendants(controller.view).compactMap { $0 as? UITextView }.first)
        if initiallyDirty {
            input.text = "Draft"
            controller.textViewDidChange(input)
        }
        let leave = controller.navigationItem.leftBarButtonItem
        XCTAssertEqual(leave?.title, initiallyDirty ? "Leave" : nil)
        controller.perform("insert")
        await fulfillment(of: [submitted], timeout: 4)
        XCTAssertEqual(controller.navigationItem.hidesBackButton, initiallyDirty)
        XCTAssertTrue(controller.navigationItem.leftBarButtonItem === leave)
        if let leave { XCTAssertFalse(leave.isEnabled) }
        XCTAssertFalse(navigation.navigationBar.isUserInteractionEnabled)
        try assertPopBlocked(navigation, true)
        if editDuringService {
            input.text = "Newer typing"
            controller.textViewDidChange(input)
        }
        release.signal()
        try await waitUntil { !controller.navigationBlocked }
        XCTAssertEqual(input.text, editDuringService ? "Newer typing" : "Draft + contact")
        XCTAssertTrue(controller.navigationItem.hidesBackButton)
        let settledLeave = try XCTUnwrap(controller.navigationItem.leftBarButtonItem)
        if let leave { XCTAssertTrue(settledLeave === leave) }
        XCTAssertEqual(settledLeave.title, "Leave")
        XCTAssertTrue(settledLeave.isEnabled)
        XCTAssertFalse(try XCTUnwrap(navigation.interactivePopGestureRecognizer).isEnabled)
    }

    func testSheetFitsSingleActionAtMedium() async throws {
        try await checkSheet(message: "Dismiss closes the sheet.", expectMedium: true)
    }

    func testSheetFitsSingleActionWithLargeText() async throws {
        guard #available(iOS 17.0, *) else { throw XCTSkip("Requires trait overrides") }
        try await checkSheet(message: "A sheet holds more content than a dialog.", largeText: true)
    }

    func testSingleSelectionFitsLastChoice() async throws {
        let options = ["Red", "Green", "Blue", "Gray"].map { color in
            MobilePresentationOption(id: color, label: color,
                detail: color == "Blue" ? "Selected by default in the single-choice demo" : nil, disabled: color == "Gray")
        }
        try await checkSheet(selection: MobilePresentationSelection(options: options, selected: ["Blue"], multiple: false, min: 1, max: 1))
    }

    private func checkSheet(message: String? = nil, selection: MobilePresentationSelection? = nil,
                            largeText: Bool = false, expectMedium: Bool = false) async throws {
        let source = UIViewController()
        let window = try await mount(source)
        defer { window.isHidden = true }
        if #available(iOS 17.0, *), largeText { window.traitOverrides.preferredContentSizeCategory = .accessibilityExtraLarge }
        var choices = [MobilePresentationChoice(id: "choose", label: "Choose", role: nil, disabled: false)]
        if selection != nil { choices.insert(MobilePresentationChoice(id: "cancel", label: "Cancel", role: "cancel", disabled: false), at: 0) }
        let model = MobilePresentation(id: "sample", kind: "sheet", title: selection == nil ? "Sheet" : "Pick one color",
            message: message, choices: choices, selection: selection, dismissible: true, commit: false)
        let foreground = MobileForegroundCoordinator()
        var response: String?
        XCTAssertTrue(foreground.show(model, identifier: "sheet", from: source) { choice, _ in response = choice })
        defer { source.dismiss(animated: false) }
        let navigation = try XCTUnwrap(source.presentedViewController as? UINavigationController)
        try await waitUntil { navigation.viewIfLoaded?.window != nil && navigation.transitionCoordinator == nil }
        window.layoutIfNeeded()
        let table = try XCTUnwrap((navigation.topViewController as? UITableViewController)?.tableView)
        if largeText { XCTAssertTrue(table.traitCollection.preferredContentSizeCategory.isAccessibilityCategory) }
        if expectMedium {
            let sheet = try XCTUnwrap(navigation.sheetPresentationController)
            XCTAssertEqual(sheet.selectedDetentIdentifier ?? sheet.detents.first?.identifier, .medium)
        }
        let row = IndexPath(row: choices.count - 1, section: table.numberOfSections - 1)
        if selection != nil && table.rectForRow(at: row).maxY > table.bounds.inset(by: table.adjustedContentInset).height {
            XCTAssertEqual(navigation.sheetPresentationController?.selectedDetentIdentifier, .large)
            table.scrollToRow(at: row, at: .bottom, animated: false)
            table.layoutIfNeeded()
        }
        let frame = table.convert(table.rectForRow(at: row), to: navigation.view)
        let safe = table.convert(table.safeAreaLayoutGuide.layoutFrame, to: navigation.view).intersection(navigation.view.safeAreaLayoutGuide.layoutFrame)
        XCTAssertTrue(safe.contains(frame), "Action \(frame) outside visible area \(safe), window \(window.bounds), table \(table.bounds), insets \(table.adjustedContentInset)")
        XCTAssertEqual(table.cellForRow(at: row)?.accessibilityIdentifier, "native.presentation.choice.choose")
        XCTAssertNil(response)
        XCTAssertEqual(table.delegate?.tableView?(table, willSelectRowAt: row), row)
        table.delegate?.tableView?(table, didSelectRowAt: row)
        XCTAssertEqual(response, "choose")
    }

    func testMenuPopoverAnchorsToTriggerInsteadOfTrailingNavButton() async throws {
        let source = UIViewController()
        let doneButton = UIBarButtonItem(title: "Done", style: .done, target: nil, action: nil)
        source.navigationItem.rightBarButtonItems = [doneButton]
        let trigger = UIButton(frame: CGRect(x: 280, y: 220, width: 36, height: 36))
        source.view.addSubview(trigger)
        let window = try await mount(source)
        defer { window.isHidden = true }
        window.layoutIfNeeded()

        let menu = MobilePresentation(
            id: "row-menu",
            kind: "menu",
            title: "Row options",
            message: nil,
            choices: [MobilePresentationChoice(id: "delete", label: "Delete", role: "destructive", disabled: false)],
            selection: nil,
            dismissible: true,
            commit: false
        )
        let foreground = MobileForegroundCoordinator()
        XCTAssertTrue(foreground.show(menu, identifier: "menu-view", from: source, anchor: .view(trigger)) { _, _ in })
        let alertFromView = try XCTUnwrap(source.presentedViewController as? UIAlertController)
        if let popover = alertFromView.popoverPresentationController {
            XCTAssertNil(popover.barButtonItem)
            XCTAssertTrue(popover.sourceView === trigger)
            XCTAssertEqual(popover.sourceRect, trigger.bounds)
        }
        foreground.cancel()
        try await waitUntil { source.presentedViewController == nil }

        XCTAssertTrue(foreground.show(menu, identifier: "menu-nav", from: source, anchor: .barButtonItem(doneButton)) { _, _ in })
        let alertFromNav = try XCTUnwrap(source.presentedViewController as? UIAlertController)
        if let popover = alertFromNav.popoverPresentationController {
            XCTAssertTrue(popover.barButtonItem === doneButton)
        }
        foreground.cancel()
        try await waitUntil { source.presentedViewController == nil }

        XCTAssertTrue(foreground.show(menu, identifier: "menu-none", from: source, anchor: .none) { _, _ in })
        let alertUnanchored = try XCTUnwrap(source.presentedViewController as? UIAlertController)
        if let popover = alertUnanchored.popoverPresentationController {
            XCTAssertNil(popover.barButtonItem)
            XCTAssertTrue(popover.sourceView === source.view)
        }
        foreground.cancel()
    }
}
