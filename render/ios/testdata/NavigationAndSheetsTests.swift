import UIKit
import XCTest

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

    private func pushGrid() async throws -> (UIWindow, UINavigationController, NativeScreenController) {
        let parent = UIViewController()
        parent.title = "Lists"
        let navigation = UINavigationController(rootViewController: parent)
        let window = try await mount(navigation)
        let refreshed = grid.replacingOccurrences(of: "Pears", with: "Apples")
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/lists" },
            render: { _, _ in #"{"version":1,"screen":\#(refreshed)}"# },
            dispatch: { _, _, _ in #"{"version":1,"announcement":"Order reversed."}"# }))
        let screen = try JSONDecoder().decode(MobileScreen.self, from: Data(grid.utf8))
        let controller = NativeScreenController(screen, host: host)
        navigation.pushViewController(controller, animated: false)
        window.layoutIfNeeded()
        return (window, navigation, controller)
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

    func testTransientActionOnlyLocksItsOwnScreen() async throws {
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
        XCTAssertFalse(try XCTUnwrap(navigation.interactivePopGestureRecognizer).isEnabled)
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

    private func checkServiceDraft(editDuringService: Bool) async throws {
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
        input.text = "Draft"
        controller.textViewDidChange(input)
        let leave = try XCTUnwrap(controller.navigationItem.leftBarButtonItem)
        XCTAssertEqual(leave.title, "Leave")
        controller.perform("insert")
        await fulfillment(of: [submitted], timeout: 4)
        XCTAssertFalse(leave.isEnabled)
        if editDuringService {
            input.text = "Newer typing"
            controller.textViewDidChange(input)
        }
        release.signal()
        try await waitUntil { !controller.navigationBlocked }
        XCTAssertEqual(input.text, editDuringService ? "Newer typing" : "Draft + contact")
        XCTAssertTrue(controller.navigationItem.hidesBackButton)
        XCTAssertTrue(controller.navigationItem.leftBarButtonItem === leave)
        XCTAssertTrue(leave.isEnabled)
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
}
