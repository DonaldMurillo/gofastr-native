package ios

import "testing"

// TestUIKitComposerRuntime runs MobileComposerBar and NativeScreenController
// on Mac Catalyst: send enabling, accessibility labels, the length limit,
// clearing only after a confirmed send, composer actions committing, and
// which revealed screens re-read after navigation, when overlays reappear, and
// that an opening chat starts at its newest message.
func TestUIKitComposerRuntime(t *testing.T) {
	t.Parallel()
	runUIKitCatalystChecks(t, `
import UIKit

final class ComposerBackend {
    private let lock = NSLock()
    private var sent: [String] = []
    private var sentEditIDs: [String?] = []
    private var actionsFired: [String] = []
    private var kinds: [String] = []
    private var replies: [String: String] = [:]
    private var transcript = "Welcome"
    private var dropComposer = false
    private var viewMode = false

    func removeComposer() { lock.withLock { dropComposer = true } }
    func enableViewMode() { lock.withLock { viewMode = true } }

    var bodies: [String] { lock.withLock { sent } }
    var editIDs: [String?] { lock.withLock { sentEditIDs } }
    var firedActions: [String] { lock.withLock { actionsFired } }
    var commands: [String] { lock.withLock { kinds } }

    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        let kind = request["kind"] as? String ?? ""
        let requestID = request["requestId"] as? String ?? ""
        return lock.withLock { () -> String in
            kinds.append(kind)
            switch kind {
            case "action":
                let action = request["action"] as? String ?? ""
                let values = request["values"] as? [String: String]
                let body = values?["body"] ?? ""
                var reply = #"{"version":1,"revision":0,"response":{"version":1}}"#
                if action == "send" {
                    sent.append(body)
                    sentEditIDs.append(values?["_gfw_composer_edit"])
                    if body == "reject" || body == "reject\nline2" {
                        // The runtime answers a handler validation error with
                        // both a response and an error, on action and complete.
                        reply = #"{"version":1,"revision":0,"response":{"version":0},"error":{"code":"validation","message":"Rejected."}}"#
                    } else if body == "close" {
                        reply = #"{"version":1,"revision":0,"response":{"version":1,"navigation":{"kind":"pop"}}}"#
                    } else {
                        transcript += "\n" + body
                    }
                } else if action == "cancel" {
                    reply = #"{"version":1,"revision":0,"response":{"version":1,"navigation":{"kind":"pop"}}}"#
                } else if !action.isEmpty {
                    actionsFired.append(action)
                }
                replies[requestID] = reply
                return reply
            case "complete":
                return replies[requestID] ?? #"{"version":1,"error":{"code":"unknown","message":"No such request."}}"#
            case "open":
                if viewMode {
                    let screen: [String: Any] = [
                        "route": "/chat",
                        "title": "Tally",
                        "view": [
                            "kind": "scroll",
                            "id": "chat-scroll",
                            "axis": "vertical",
                            "children": [
                                ["kind": "text", "text": "First message"],
                                ["kind": "spacer", "style": ["height": 1200]],
                                ["kind": "text", "text": transcript]
                            ]
                        ],
                        "composer": [
                            "action": "send", "valueKey": "body", "placeholder": "Message Tally…", "sendLabel": "Send",
                            "autoScroll": true, "maxLength": 24, "multiline": true,
                            "leadingActions": [
                                ["id": "attach", "label": "Attach file", "icon": "file"],
                                ["id": "locked", "label": "Locked action", "icon": "photo", "disabled": true]
                            ],
                            "trailingActions": [
                                ["id": "voice", "label": "Voice input", "icon": "audio"]
                            ]
                        ]
                    ]
                    let data = try! JSONSerialization.data(withJSONObject: ["version": 1, "instance": "chat-multi-\(sent.count)", "screen": screen] as [String: Any])
                    return String(decoding: data, as: UTF8.self)
                }
                return #"{"version":1}"#
            case "render-screen":
                var screen: [String: Any] = ["route": "/chat", "title": "Chat", "text": transcript]
                if !dropComposer {
                    screen["composer"] = ["action": "send", "valueKey": "body", "placeholder": "Message #launch", "sendLabel": "Post", "maxLength": 12] as [String: Any]
                }
                let data = try! JSONSerialization.data(withJSONObject: ["version": 1, "instance": "chat", "screen": screen] as [String: Any])
                return String(decoding: data, as: UTF8.self)
            default:
                return #"{"version":1}"#
            }
        }
    }
}

// Answers like a runtime that retired the first instance when another screen
// opened: refresh-view still works on it, watch does not.
final class RetiredBackend {
    private let lock = NSLock()
    private var kinds: [String] = []
    private var watched: [String] = []
    private var opened = 0
    private let refusesEveryWatch: Bool

    init(refusesEveryWatch: Bool) { self.refusesEveryWatch = refusesEveryWatch }

    func count(_ kind: String) -> Int { lock.withLock { kinds.filter { $0 == kind }.count } }
    var watchedInstances: [String] { lock.withLock { watched } }

    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        let kind = request["kind"] as? String ?? ""
        let instance = request["instance"] as? String ?? ""
        return lock.withLock { () -> String in
            kinds.append(kind)
            switch kind {
            case "hello":
                return #"{"version":1,"connection":"c","contract":{"capabilities":{"view/v1":"available","view-patch/v1":"available","live/v1":"available"}}}"#
            case "refresh-view":
                return #"{"version":1,"changed":false,"viewRevision":1,"dataVersion":"v1"}"#
            case "open":
                opened += 1
                return Self.screen("chat-\(opened)", text: "Fresh")
            case "watch":
                watched.append(instance)
                if refusesEveryWatch || instance == "chat-0" {
                    return #"{"version":1,"error":{"code":"stale","message":"This live read belongs to an obsolete screen."}}"#
                }
                return #"{"version":1,"changed":false,"dataVersion":"v1"}"#
            default:
                return #"{"version":1}"#
            }
        }
    }

    static func screen(_ instance: String, text: String) -> String {
        #"{"version":1,"instance":"\#(instance)","viewRevision":1,"dataVersion":"v1","screen":{"route":"/chat","title":"Chat","live":{"version":"v1"},"view":{"kind":"text","text":"\#(text)"}}}"#
    }
}

final class OverlayReturnBackend {
    private let lock = NSLock()
    private let releaseReply = DispatchSemaphore(value: 0)
    private var reads = 0
    private let menuRemainsOpen: Bool

    init(menuRemainsOpen: Bool) { self.menuRemainsOpen = menuRemainsOpen }

    var returnReads: Int { lock.withLock { reads } }

    func finishReturnRead() { releaseReply.signal() }

    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        switch request["kind"] as? String {
        case "action", "complete":
            return #"{"version":1,"revision":0,"response":{"version":1,"navigation":{"kind":"push","route":"/detail"}}}"#
        case "open":
            switch request["route"] as? String {
            case "/detail":
                return #"{"version":1,"instance":"detail","screen":{"route":"/detail","title":"Detail","text":"Detail"}}"#
            case "/menu":
                lock.withLock { reads += 1 }
                precondition(releaseReply.wait(timeout: .now() + 12) == .success, "the fixture did not release the return read")
                return Self.screen("menu-return", title: "Returned", open: menuRemainsOpen)
            default:
                preconditionFailure("unexpected open route")
            }
        default:
            return #"{"version":1}"#
        }
    }

    static func screen(_ instance: String, title: String, open: Bool) -> String {
        #"""
        {"version":1,"instance":"\#(instance)","screen":{"route":"/menu","title":"\#(title)",
         "view":{"kind":"vstack","children":[
           {"id":"return-menu","kind":"overlay","overlayStyle":"sheet","open":\#(open),"children":[
             {"id":"return-menu-row","kind":"box","style":{"height":40}}]}]}}}
        """#
    }
}

@main
enum ComposerChecks {
    static func wait(_ message: String, for ready: () -> Bool) {
        let end = Date().addingTimeInterval(5)
        while !ready() && Date() < end { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        precondition(ready(), message)
    }

    static func settle() { RunLoop.main.run(until: Date().addingTimeInterval(0.3)) }

    static func find<T: UIView>(_ type: T.Type, _ identifier: String, in view: UIView) -> T? {
        if let match = view as? T, match.accessibilityIdentifier == identifier { return match }
        return view.subviews.lazy.compactMap { find(type, identifier, in: $0) }.first
    }

    static func enter(_ text: String, in field: UITextField, bar: MobileComposerBar) {
        field.text = text
        // No UIApplicationMain here: deliver the editing event directly.
        let action = field.actions(forTarget: bar, forControlEvent: .editingChanged)!.first!
        _ = bar.perform(NSSelectorFromString(action))
    }

    static func host(_ backend: ComposerBackend, root: String) -> MobileHost {
        MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { root },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
            command: backend.command))
    }

    static func checkOverlayOnReturn(_ decoder: JSONDecoder) throws {
        for menuRemainsOpen in [false, true] {
            let backend = OverlayReturnBackend(menuRemainsOpen: menuRemainsOpen)
            let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/menu" },
                render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
                command: backend.command))
            let initial = OverlayReturnBackend.screen("menu-start", title: "Menu", open: true)
            let reply = try decoder.decode(MobileReply.self, from: Data(initial.utf8))
            let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
            let navigation = UINavigationController(rootViewController: controller)
            controller.loadViewIfNeeded()
            controller.viewWillAppear(false)
            controller.viewDidAppear(false)

            func menuShows() -> Bool {
                var next = find(UIView.self, "return-menu-row", in: controller.view)
                while let view = next {
                    if view.isHidden { return false }
                    if view === controller.view { return true }
                    next = view.superview
                }
                return false
            }

            precondition(menuShows(), "the menu must be open before the action")
            let mutationRevision = host.mutationRevision
            controller.perform("open-detail")
            wait("the action must push the detail controller") { navigation.topViewController?.title == "Detail" }
            precondition(backend.returnReads == 0, "the source should read again only on return")
            precondition(host.mutationRevision == mutationRevision, "the action must exercise the refresh flag without a host mutation")
            controller.viewWillDisappear(false)
            controller.viewDidDisappear(false)
            navigation.popViewController(animated: false)
            controller.viewWillAppear(false)
            controller.viewDidAppear(false)
            wait("the returning controller must read its source screen again") { backend.returnReads == 1 }
            precondition(!menuShows(), "the old menu must stay hidden while the return read is blocked")

            backend.finishReturnRead()
            wait("the return reply must be applied") { controller.title == "Returned" }
            if menuRemainsOpen {
                wait("the hold must release an overlay that the return reply keeps open") { menuShows() }
            } else {
                settle()
                precondition(!menuShows(), "the overlay must stay closed when the reply closes it")
            }
            precondition(backend.returnReads == 1, "the controller must read the source once")
        }
    }

    static func main() throws {
        let decoder = JSONDecoder()

        // Revealed-screen refresh policy.
        precondition(MobileRevealRefresh.navigationMarksMutation("pop", committing: true))
        precondition(MobileRevealRefresh.navigationMarksMutation("dismiss", committing: true))
        precondition(!MobileRevealRefresh.navigationMarksMutation("pop", committing: false), "a non-committing pop must not mark screens stale")
        precondition(!MobileRevealRefresh.navigationMarksMutation("dismiss", committing: false), "a Cancel dismissal must not mark screens stale")
        precondition(!MobileRevealRefresh.navigationMarksMutation("push", committing: true))
        let plain = try decoder.decode(MobileScreen.self, from: Data(#"{"route":"/a","title":"A","text":"Hi"}"#.utf8))
        let preview = try decoder.decode(MobileScreen.self, from: Data(#"{"route":"/f","title":"F","text":"Hi","filePreview":{"file":{"id":"f","name":"a.pdf","mediaType":"application/pdf","size":1,"destination":"/f"}}}"#.utf8))
        let list = try decoder.decode(MobileScreen.self, from: Data(#"{"route":"/l","title":"L","list":{"rows":[]}}"#.utf8))
        precondition(MobileRevealRefresh.refreshesComponents(plain, hasComponentViews: true, renderedRevision: 0, currentRevision: 1))
        precondition(!MobileRevealRefresh.refreshesComponents(plain, hasComponentViews: true, renderedRevision: 1, currentRevision: 1), "a plain screen re-reads only after a mutation")
        precondition(!MobileRevealRefresh.refreshesComponents(plain, hasComponentViews: false, renderedRevision: 0, currentRevision: 1))
        precondition(!MobileRevealRefresh.refreshesComponents(preview, hasComponentViews: true, renderedRevision: 0, currentRevision: 1), "file previews keep their media refresh")
        precondition(!MobileRevealRefresh.refreshesComponents(list, hasComponentViews: true, renderedRevision: 0, currentRevision: 1))

        // Wire decoding and the length default.
        let composerScreen = try decoder.decode(MobileScreen.self, from: Data(##"{"route":"/chat/1","title":"#Launch","text":"Hi","composer":{"action":"send","valueKey":"body","placeholder":"Message #Launch…","sendLabel":"Send","autoScroll":true,"maxLength":40}}"##.utf8))
        precondition(composerScreen.composer?.action == "send" && composerScreen.composer?.valueKey == "body" && composerScreen.composer?.autoScroll == true)
        precondition(composerScreen.composer?.resolvedMaxLength == 40)
        let bare = try decoder.decode(MobileComposer.self, from: Data(#"{"action":"send"}"#.utf8))
        precondition(bare.resolvedMaxLength == 2000 && bare.maxLength == nil)

        // Protected screens opt the field out of autocorrection and prediction.
        let protectedBar = MobileComposerBar(bare, protected: true)
        let protectedField = find(UITextField.self, "native.composer.input", in: protectedBar)!
        precondition(protectedField.autocorrectionType == .no && protectedField.spellCheckingType == .no)
        let openBar = MobileComposerBar(bare)
        precondition(find(UITextField.self, "native.composer.input", in: openBar)!.autocorrectionType == .yes)

        // A composer screen: labels, send enabling and the length limit.
        let backend = ComposerBackend()
        let chatHost = host(backend, root: "/chat")
        let reply = try decoder.decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"chat","screen":{"route":"/chat","title":"Chat","text":"Welcome",
             "composer":{"action":"send","valueKey":"body","placeholder":"Message #launch","sendLabel":"Post","maxLength":12}}}
            """#.utf8))
        let controller = NativeScreenController(reply.screen!, host: chatHost, reply: reply)
        controller.loadViewIfNeeded()
        let bar = controller.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
        let field = find(UITextField.self, "native.composer.input", in: bar)!
        let send = find(UIButton.self, "native.composer.send", in: bar)!
        precondition(field.accessibilityLabel == "Message #launch", "the field's VoiceOver label is the placeholder")
        precondition(send.accessibilityLabel == "Post", "the icon-only send button's VoiceOver label is SendLabel")
        precondition(field.returnKeyType == .send)
        precondition(!send.isEnabled, "an empty composer cannot send")
        enter("   ", in: field, bar: bar)
        precondition(!send.isEnabled, "whitespace-only text cannot send")
        enter("hi", in: field, bar: bar)
        precondition(send.isEnabled, "text enables send")
        bar.setBusy(true)
        precondition(!send.isEnabled, "a busy screen cannot send")
        bar.setBusy(false)
        bar.setSending(true)
        precondition(!send.isEnabled, "an in-flight send cannot send again")
        precondition(!bar.textField(field, shouldChangeCharactersIn: NSRange(location: 2, length: 0), replacementString: "!"), "text is locked while sending")
        bar.setSending(false)
        let disabled = try decoder.decode(MobileComposer.self, from: Data(#"{"action":"send","disabled":true}"#.utf8))
        bar.update(disabled)
        precondition(!send.isEnabled && !field.isEnabled, "a disabled composer cannot send")
        bar.update(reply.screen!.composer!)
        precondition(send.isEnabled && field.isEnabled)
        field.text = "hello world!"
        precondition(!bar.textField(field, shouldChangeCharactersIn: NSRange(location: 12, length: 0), replacementString: "x"), "input stops at maxLength")
        precondition(bar.textField(field, shouldChangeCharactersIn: NSRange(location: 6, length: 6), replacementString: "there!"), "a same-length replacement fits")
        field.text = "hello"
        precondition(bar.textField(field, shouldChangeCharactersIn: NSRange(location: 5, length: 0), replacementString: " world!"))

        // Whitespace is never dispatched.
        enter("   ", in: field, bar: bar)
        _ = bar.textFieldShouldReturn(field)
        settle()
        precondition(backend.bodies.isEmpty, "whitespace-only text must not reach Go")

        // A handler validation error keeps the text.
        enter("reject", in: field, bar: bar)
        _ = bar.textFieldShouldReturn(field)
        wait("The rejected send did not settle") { backend.commands.contains("complete") && !controller.navigationBlocked }
        settle()
        precondition(backend.bodies == ["reject"])
        precondition(field.text == "reject", "a rejected send must keep the text")
        precondition(send.isEnabled, "the kept text can be sent again")

        // A confirmed send clears the trimmed text and refreshes in place.
        enter("  hello  ", in: field, bar: bar)
        _ = bar.textFieldShouldReturn(field)
        wait("The confirmed send did not clear the field") { field.text == "" && !controller.navigationBlocked }
        precondition(backend.bodies == ["reject", "hello"], "the composer sends trimmed text")
        wait("The screen did not refresh after the send") { backend.commands.contains("render-screen") }

        enter("draft", in: field, bar: bar)
        let editingMessage = try decoder.decode(MobileComposer.self, from: Data(#"{"action":"send","edit":{"id":"m4","content":[{"text":"message"}]}}"#.utf8))
        bar.update(editingMessage)
        enter("updated", in: field, bar: bar)
        _ = bar.textFieldShouldReturn(field)
        wait("The edited send did not restore the draft") { field.text == "draft" && !controller.navigationBlocked }
        precondition(backend.bodies == ["reject", "hello", "updated"] && backend.editIDs == ["", "", "m4"],
                     "the active edit ID must accompany the edited text only")

        // A refresh without a composer hides the bar.
        backend.removeComposer()
        enter("bye", in: field, bar: bar)
        _ = bar.textFieldShouldReturn(field)
        wait("A refresh without a composer must hide the bar") { bar.isHidden }
        precondition(!send.isEnabled)

        // Composer sends commit: their pop marks revealed screens stale, a
        // non-committing Cancel does not.
        let threadBackend = ComposerBackend()
        let threadHost = host(threadBackend, root: "/thread")
        let thread = try decoder.decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"thread","screen":{"route":"/thread","title":"Thread","text":"Hi",
             "composer":{"action":"send"},"actions":[{"id":"cancel","label":"Cancel"}]}}
            """#.utf8))
        let threadController = NativeScreenController(thread.screen!, host: threadHost, reply: thread)
        threadController.loadViewIfNeeded()
        let before = threadHost.mutationRevision
        threadController.perform("cancel")
        wait("Cancel did not settle") { threadBackend.commands.contains("complete") && !threadController.navigationBlocked }
        settle()
        precondition(threadHost.mutationRevision == before, "a non-committing pop must not mark revealed screens stale")
        let threadBar = threadController.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
        let threadField = find(UITextField.self, "native.composer.input", in: threadBar)!
        enter("close", in: threadField, bar: threadBar)
        _ = threadBar.textFieldShouldReturn(threadField)
        wait("The composer pop did not mark revealed screens stale") { threadHost.mutationRevision == before + 1 }

        // A revealed plain screen re-reads only after a mutation.
        let revealBackend = ComposerBackend()
        let revealHost = host(revealBackend, root: "/chat")
        let plainReply = try decoder.decode(MobileReply.self, from: Data(#"{"version":1,"instance":"chat","screen":{"route":"/chat","title":"Chat","text":"Welcome"}}"#.utf8))
        let revealed = NativeScreenController(plainReply.screen!, host: revealHost, reply: plainReply)
        revealed.loadViewIfNeeded()
        revealed.viewWillAppear(false)
        revealed.viewWillAppear(false)
        settle()
        precondition(!revealBackend.commands.contains("render-screen"), "re-appearing without a mutation must not re-read the screen")
        revealHost.mutationRevision += 1
        revealed.viewWillAppear(false)
        wait("Re-appearing after a mutation must re-read the screen") { revealBackend.commands.contains("render-screen") }

        try checkOverlayOnReturn(decoder)

        // A returning view screen whose instance was retired opens a new one and
        // watches that. If Go refuses the new one too, reading stops.
        for refusesEveryWatch in [false, true] {
            let retired = RetiredBackend(refusesEveryWatch: refusesEveryWatch)
            let retiredHost = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/chat" },
                render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
                command: retired.command))
            var connected = false
            retiredHost.connect(MobileHelloNegotiation(capabilities: ["view/v1": "available", "view-patch/v1": "available", "live/v1": "available"], operations: [:])) { _ in connected = true }
            wait("The retired backend did not connect") { connected }
            precondition(retiredHost.supports("view-patch/v1"), "the check needs a host that patches views")
            let retiredReply = try decoder.decode(MobileReply.self, from: Data(RetiredBackend.screen("chat-0", text: "Old").utf8))
            let returning = NativeScreenController(retiredReply.screen!, host: retiredHost, reply: retiredReply)
            returning.loadViewIfNeeded()
            returning.viewWillAppear(false)
            returning.viewDidAppear(false)
            wait("A refused watch must open the screen again") { retired.count("open") > 0 && retired.watchedInstances.contains("chat-1") }
            for _ in 0..<4 { settle() }
            precondition(retired.count("open") == 1, "a refused watch reopens the screen once, got \(retired.count("open"))")
            precondition(retired.count("refresh-view") == 0, "a retired instance must not be patched and watched again")
            precondition(retired.watchedInstances.filter { $0 == "chat-0" }.count == 1, "a retired instance must be watched once")
            let watches = retired.watchedInstances.filter { $0 == "chat-1" }.count
            precondition(refusesEveryWatch ? watches == 1 : watches > 1,
                         "a refused replacement stops and an accepted one keeps watching, got \(watches) watches")
            returning.viewWillDisappear(false)
            returning.viewDidDisappear(false)
        }

        // Pure scroll-pinning policy math.
        precondition(MobileComposerScrollPolicy.bottomInset(composerHeight: 0, keyboardOverlap: 0, safeAreaBottom: 34) == 0)
        precondition(MobileComposerScrollPolicy.bottomInset(composerHeight: 56, keyboardOverlap: 300, safeAreaBottom: 34) == 56 + (300 - 34) + 8)
        precondition(MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: 1200, viewportHeight: 500, topInset: 0, bottomInset: 308) == 1008)
        precondition(MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: 120, viewportHeight: 500, topInset: 44, bottomInset: 8) == -44)
        precondition(MobileComposerScrollPolicy.isNearBottom(contentOffsetY: 960, contentHeight: 1200, viewportHeight: 500, topInset: 0, bottomInset: 308, threshold: 64))
        precondition(!MobileComposerScrollPolicy.isNearBottom(contentOffsetY: 200, contentHeight: 1200, viewportHeight: 500, topInset: 0, bottomInset: 308, threshold: 64))

        // Pure viewport-resize pinning policy (keyboardLayoutGuide shrink / composer growth / hide).
        let resizedAtBottom = MobileComposerScrollPolicy.pinnedOffsetOnViewportResize(
            oldViewportHeight: 680, newViewportHeight: 380,
            contentHeight: 1400, contentOffsetY: 728,
            topInset: 0, bottomInset: 8
        )
        precondition(resizedAtBottom == 1028, "at bottom + viewport shrink must pin to new maxY (got \(String(describing: resizedAtBottom)))")
        let resizedShortChat = MobileComposerScrollPolicy.pinnedOffsetOnViewportResize(
            oldViewportHeight: 680, newViewportHeight: 380,
            contentHeight: 520, contentOffsetY: 0,
            topInset: 0, bottomInset: 8
        )
        precondition(resizedShortChat == 148, "short chat becoming scrollable on shrink must pin to new maxY (got \(String(describing: resizedShortChat)))")
        precondition(MobileComposerScrollPolicy.pinnedOffsetOnViewportResize(
            oldViewportHeight: 680, newViewportHeight: 380,
            contentHeight: 1400, contentOffsetY: 120,
            topInset: 0, bottomInset: 8
        ) == nil, "scrolled up + viewport shrink must not jump to bottom")
        precondition(MobileComposerScrollPolicy.pinnedOffsetOnViewportResize(
            oldViewportHeight: 380, newViewportHeight: 680,
            contentHeight: 1400, contentOffsetY: 1028,
            topInset: 0, bottomInset: 8
        ) == nil, "viewport growth (keyboard hide) must return nil")

        // Multiline composer with leading/trailing accessories on a Screen.View with ViewScroll.
        let multiBackend = ComposerBackend()
        multiBackend.enableViewMode()
        let multiHost = host(multiBackend, root: "/chat")
        let multiReply = try decoder.decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"chat-multi","screen":{
              "route":"/chat","title":"Tally","view":{
                "kind":"scroll","id":"chat-scroll","axis":"vertical","children":[
                  {"kind":"text","text":"First message"},
                  {"kind":"spacer","style":{"height":1200}},
                  {"kind":"text","text":"Latest message at bottom"}
                ]
              },
              "composer":{
                "action":"send","valueKey":"body","placeholder":"Message Tally…","sendLabel":"Send",
                "autoScroll":true,"maxLength":24,"multiline":true,
                "leadingActions":[
                  {"id":"attach","label":"Attach file","icon":"file"},
                  {"id":"locked","label":"Locked action","icon":"photo","disabled":true}
                ],
                "trailingActions":[
                  {"id":"voice","label":"Voice input","icon":"audio"}
                ]
              }
            }}
            """#.utf8))
        let multiController = NativeScreenController(multiReply.screen!, host: multiHost, reply: multiReply)
        multiController.loadViewIfNeeded()
        multiController.view.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        multiController.view.layoutIfNeeded()

        let multiBar = multiController.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
        let textView = find(UITextView.self, "native.composer.input", in: multiBar)!
        let multiSend = find(UIButton.self, "native.composer.send", in: multiBar)!
        let attachBtn = find(UIButton.self, "native.composer.action.attach", in: multiBar)!
        let lockedBtn = find(UIButton.self, "native.composer.action.locked", in: multiBar)!
        let voiceBtn = find(UIButton.self, "native.composer.action.voice", in: multiBar)!
        let placeholder = textView.superview!.subviews.compactMap { $0 as? UILabel }.first(where: { $0.text == "Message Tally…" })!

        precondition(textView.returnKeyType == .default, "multiline composer must use .default return key so Return inserts newline")
        precondition(textView.accessibilityLabel == "Message Tally…")
        precondition(!placeholder.isHidden, "placeholder visible when empty")
        precondition(!multiSend.isEnabled)
        precondition(attachBtn.accessibilityLabel == "Attach file" && attachBtn.isEnabled)
        precondition(lockedBtn.accessibilityLabel == "Locked action" && !lockedBtn.isEnabled)
        precondition(voiceBtn.accessibilityLabel == "Voice input" && voiceBtn.isEnabled)

        // Protected multiline screen opts UITextView out of autocorrection.
        let protectedMultiBar = MobileComposerBar(multiReply.screen!.composer!, protected: true)
        let protectedTV = find(UITextView.self, "native.composer.input", in: protectedMultiBar)!
        precondition(protectedTV.autocorrectionType == .no && protectedTV.spellCheckingType == .no)

        // Typing a newline inserts '\n' and does NOT send.
        precondition(multiBar.textView(textView, shouldChangeTextIn: NSRange(location: 0, length: 0), replacementText: "Hello"))
        textView.text = "Hello"
        multiBar.textViewDidChange(textView)
        precondition(placeholder.isHidden, "placeholder hides once text is entered")
        precondition(multiBar.textView(textView, shouldChangeTextIn: NSRange(location: 5, length: 0), replacementText: "\n"))
        textView.text = "Hello\nWorld"
        multiBar.textViewDidChange(textView)
        settle()
        precondition(multiBackend.bodies.isEmpty, "inserting newline in multiline composer must not dispatch send")
        precondition(multiSend.isEnabled)

        // maxLength stops over-long multiline edits.
        precondition(!multiBar.textView(textView, shouldChangeTextIn: NSRange(location: 11, length: 0), replacementText: String(repeating: "x", count: 14)), "multiline input stops at maxLength")
        precondition(multiBar.textView(textView, shouldChangeTextIn: NSRange(location: 11, length: 0), replacementText: String(repeating: "x", count: 13)), "exact maxLength fits")

        // Rejected multiline send keeps text; confirmed multiline send preserves '\n' and clears.
        textView.text = "reject\nline2"
        multiBar.textViewDidChange(textView)
        multiSend.sendActions(for: .touchUpInside)
        wait("Rejected multiline send did not settle") { multiBackend.bodies.count == 1 && !multiController.navigationBlocked }
        settle()
        precondition(textView.text == "reject\nline2", "rejected multiline send must keep text")

        textView.text = "Line 1\nLine 2"
        multiBar.textViewDidChange(textView)
        multiSend.sendActions(for: .touchUpInside)
        wait("Confirmed multiline send did not clear") { textView.text == "" && !multiController.navigationBlocked }
        precondition(multiBackend.bodies == ["reject\nline2", "Line 1\nLine 2"], "multiline send must preserve newlines")
        precondition(!placeholder.isHidden, "placeholder reappears after clear")

        // Accessory actions respect busy/disabled and dispatch declared route action IDs.
        multiBar.setBusy(true)
        precondition(!attachBtn.isEnabled && !voiceBtn.isEnabled)
        multiBar.setBusy(false)
        precondition(attachBtn.isEnabled && !lockedBtn.isEnabled && voiceBtn.isEnabled)
        attachBtn.sendActions(for: .touchUpInside)
        wait("Attach accessory action did not dispatch") { multiBackend.firedActions == ["attach"] && !multiController.navigationBlocked }
        voiceBtn.sendActions(for: .touchUpInside)
        wait("Voice accessory action did not dispatch") { multiBackend.firedActions == ["attach", "voice"] && !multiController.navigationBlocked }

        // Live scroll pinning on ViewScroll when keyboard opens and when multiline composer grows.
        let viewScroll = multiController.view.subviews.compactMap { v -> UIScrollView? in
            func findScroll(_ root: UIView) -> UIScrollView? {
                if let sv = root as? UIScrollView, !(sv is UITextView) { return sv }
                for s in root.subviews { if let f = findScroll(s) { return f } }
                return nil
            }
            return findScroll(v)
        }.first!
        viewScroll.layoutIfNeeded()
        precondition(viewScroll.contentSize.height >= 1200, "scroll content must overflow viewport")
        let initialPinned = MobileComposerScrollPolicy.pinnedContentOffsetY(
            contentHeight: viewScroll.contentSize.height,
            viewportHeight: viewScroll.bounds.height,
            topInset: viewScroll.adjustedContentInset.top,
            bottomInset: viewScroll.adjustedContentInset.bottom
        )
        viewScroll.contentOffset = CGPoint(x: 0, y: initialPinned)

        let kbNote = Notification(
            name: UIResponder.keyboardWillChangeFrameNotification,
            object: nil,
            userInfo: [
                UIResponder.keyboardFrameEndUserInfoKey: NSValue(cgRect: CGRect(x: 0, y: 544, width: 390, height: 300)),
                UIResponder.keyboardAnimationDurationUserInfoKey: NSNumber(value: 0.0),
                UIResponder.keyboardAnimationCurveUserInfoKey: NSNumber(value: 7)
            ]
        )
        multiController.handleKeyboardNotification(kbNote, hiding: false)
        precondition(viewScroll.contentInset.bottom >= 260, "keyboard notification must expand bottom inset when keyboard overlaps viewport")
        precondition(viewScroll.contentOffset.y > initialPinned + 200, "keyboard show while near bottom must pin latest message above keyboard")

        // Multiline composer height growth keeps content pinned above the growing card.
        let offsetBeforeGrow = viewScroll.contentOffset.y
        textView.text = "Line 1\nLine 2\nLine 3\nLine 4"
        multiBar.textViewDidChange(textView)
        multiController.view.layoutIfNeeded()
        precondition(viewScroll.contentOffset.y >= offsetBeforeGrow, "multiline composer growth must keep bottom message pinned")

        let kbHide = Notification(
            name: UIResponder.keyboardWillHideNotification,
            object: nil,
            userInfo: [
                UIResponder.keyboardAnimationDurationUserInfoKey: NSNumber(value: 0.0)
            ]
        )
        multiController.handleKeyboardNotification(kbHide, hiding: true)
        precondition(viewScroll.contentInset.bottom < 40, "keyboard hide must restore bottom inset")

        // Near-bottom scroll view must NOT snap back down to bottom when hiding: true fires.
        let nearBottomNoKb = max(0, initialPinned - 24)
        viewScroll.contentOffset = CGPoint(x: 0, y: nearBottomNoKb)
        multiController.handleKeyboardNotification(kbHide, hiding: true)
        precondition(abs(viewScroll.contentOffset.y - nearBottomNoKb) < 1, "keyboard hide while near bottom must not snap scroll down to bottom")

        // Initial auto-scroll fires at most once across repeated viewDidAppear / viewDidLayoutSubviews.
        multiController.viewDidAppear(false)
        settle()
        viewScroll.contentOffset = CGPoint(x: 0, y: 100)
        multiController.viewDidLayoutSubviews()
        multiController.viewDidAppear(false)
        settle()
        precondition(abs(viewScroll.contentOffset.y - 100) < 1, "initial auto-scroll must not re-fire once already done")

        // Scrolled-up scroll view with autoScroll=true stays scrolled up across:
        // (a) keyboard show, (b) keyboard hide, (c) composer height growth, (d) composer focus.
        textView.text = ""
        multiBar.textViewDidChange(textView)
        multiController.view.layoutIfNeeded()
        viewScroll.contentOffset = CGPoint(x: 0, y: 100)

        // (a) Keyboard show while scrolled up.
        multiController.handleKeyboardNotification(kbNote, hiding: false)
        precondition(viewScroll.contentInset.bottom >= 260, "keyboard show still expands bottom inset while scrolled up")
        precondition(abs(viewScroll.contentOffset.y - 100) < 1, "keyboard show while scrolled up must not jump to bottom even with autoScroll=true")

        // (c) Composer height growth while scrolled up (with keyboard visible).
        textView.text = "Line 1\nLine 2\nLine 3\nLine 4"
        multiBar.textViewDidChange(textView)
        multiController.handleComposerHeightChange()
        precondition(abs(viewScroll.contentOffset.y - 100) < 1, "composer height growth while scrolled up must not jump to bottom even with autoScroll=true")

        // (b) Keyboard hide while scrolled up.
        multiController.handleKeyboardNotification(kbHide, hiding: true)
        precondition(viewScroll.contentInset.bottom < 40, "keyboard hide restores bottom inset while scrolled up")
        precondition(abs(viewScroll.contentOffset.y - 100) < 1, "keyboard hide while scrolled up must not jump to bottom even with autoScroll=true")

        // (d) Composer focus while scrolled up.
        multiBar.textViewDidBeginEditing(textView)
        settle()
        precondition(abs(viewScroll.contentOffset.y - 100) < 1, "focusing composer while scrolled up must not jump to bottom even with autoScroll=true")

        // Sending a message on a Screen.View chat screen while scrolled up DOES scroll to bottom after refresh.
        let opensBeforeSend = multiBackend.commands.filter { $0 == "open" }.count
        viewScroll.contentOffset = CGPoint(x: 0, y: 100)
        textView.text = "Ping"
        multiBar.textViewDidChange(textView)
        multiSend.sendActions(for: .touchUpInside)
        wait("Screen.View refresh did not run after composer send") {
            multiBackend.commands.filter { $0 == "open" }.count > opensBeforeSend && !multiController.navigationBlocked
        }
        settle()
        let pinnedAfterSend = MobileComposerScrollPolicy.pinnedContentOffsetY(
            contentHeight: viewScroll.contentSize.height,
            viewportHeight: viewScroll.bounds.height,
            topInset: viewScroll.adjustedContentInset.top,
            bottomInset: viewScroll.adjustedContentInset.bottom
        )
        precondition(viewScroll.contentOffset.y >= pinnedAfterSend - 2, "sending a message on Screen.View with autoScroll=true must scroll to bottom after refresh (got \(viewScroll.contentOffset.y), expected >= \(pinnedAfterSend - 2))")

        // Covering a chat disposes its tree. On return a chat left at the newest
        // message is pinned there again, and a reader in history stays put.
        func chatScroll() -> UIScrollView {
            func search(_ root: UIView) -> UIScrollView? {
                if let sv = root as? UIScrollView, !(sv is UITextView) { return sv }
                return root.subviews.lazy.compactMap(search).first
            }
            return multiController.view.subviews.lazy.compactMap(search).first!
        }
        let coveredAtBottom = chatScroll()
        multiController.viewWillDisappear(false)
        // A smaller viewport on return tells a new pin from the restored offset.
        multiController.view.frame = CGRect(x: 0, y: 0, width: 390, height: 600)
        multiController.viewWillAppear(false)
        multiController.view.layoutIfNeeded()
        settle()
        let returned = chatScroll()
        precondition(returned !== coveredAtBottom, "covering the chat must remount its scroll view")
        let returnedPin = MobileComposerScrollPolicy.pinnedContentOffsetY(
            contentHeight: returned.contentSize.height,
            viewportHeight: returned.bounds.height,
            topInset: returned.adjustedContentInset.top,
            bottomInset: returned.adjustedContentInset.bottom
        )
        precondition(abs(returned.contentOffset.y - returnedPin) < 2, "a chat left at the bottom must return to the bottom (got \(returned.contentOffset.y), expected \(returnedPin))")

        returned.contentOffset = CGPoint(x: 0, y: 100)
        multiController.viewWillDisappear(false)
        multiController.viewWillAppear(false)
        multiController.view.layoutIfNeeded()
        settle()
        precondition(abs(chatScroll().contentOffset.y - 100) < 1, "a chat left in history must return to the same place (got \(chatScroll().contentOffset.y))")

        // An opening chat is at its newest message in its first layout, before the
        // push ends, and stays there while its content gets its size.
        for startsLoading in [false, true] {
            let openingBackend = ComposerBackend()
            openingBackend.enableViewMode()
            let openingHost = host(openingBackend, root: "/chat")
            let body = startsLoading
                ? #"{"kind":"text","text":"Loading"}"#
                : #"{"kind":"text","text":"First message"},{"kind":"spacer","style":{"height":1200}},{"kind":"text","text":"Latest"}"#
            let openingReply = try decoder.decode(MobileReply.self, from: Data(#"""
                {"version":1,"instance":"opening","screen":{"route":"/chat","title":"Tally",
                 "view":{"kind":"scroll","id":"chat-scroll","axis":"vertical","children":[\#(body)]},
                 "composer":{"action":"send","valueKey":"body","placeholder":"Message Tally…","autoScroll":true}}}
                """#.utf8))
            let opening = NativeScreenController(openingReply.screen!, host: openingHost, reply: openingReply)
            opening.loadViewIfNeeded()
            // Outside a window the keyboard guide leaves the content no height.
            let openingBar = opening.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
            for c in opening.view.constraints where c.firstItem === openingBar && c.firstAttribute == .bottom { c.isActive = false }
            openingBar.bottomAnchor.constraint(equalTo: opening.view.bottomAnchor).isActive = true
            opening.view.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
            opening.viewWillAppear(false)
            opening.view.layoutIfNeeded()

            func views<T: UIView>(_ type: T.Type, in root: UIView) -> [T] {
                (root as? T).map { [$0] } ?? root.subviews.flatMap { views(type, in: $0) }
            }
            let openingScroll = views(UIScrollView.self, in: opening.view).first { !($0 is UITextView) }!
            precondition(openingScroll.bounds.height > 400, "the fixture must have a viewport")
            func fromBottom() -> CGFloat {
                MobileComposerScrollPolicy.pinnedContentOffsetY(
                    contentHeight: openingScroll.contentSize.height,
                    viewportHeight: openingScroll.bounds.height,
                    topInset: openingScroll.adjustedContentInset.top,
                    bottomInset: openingScroll.adjustedContentInset.bottom
                ) - openingScroll.contentOffset.y
            }
            // UIKit marks changed views for layout itself only inside a window.
            func layOut() {
                func mark(_ root: UIView) { root.setNeedsLayout(); root.subviews.forEach(mark) }
                mark(opening.view)
                opening.view.layoutIfNeeded()
            }
            func heightConstraints(in root: UIView) -> [NSLayoutConstraint] {
                root.constraints.filter { $0.firstAttribute == .height } + root.subviews.flatMap { heightConstraints(in: $0) }
            }
            func grow(by points: CGFloat) {
                let spacer = heightConstraints(in: openingScroll).filter { $0.constant >= 1200 }
                precondition(!spacer.isEmpty, "the fixture must have a sized spacer")
                let height = openingScroll.contentSize.height
                spacer.forEach { $0.constant += points }
                layOut()
                precondition(abs(openingScroll.contentSize.height - height - points) < 1, "the fixture must grow the content")
            }

            if startsLoading {
                opening.viewDidAppear(false)
                openingHost.mutationRevision += 1
                opening.viewWillAppear(false)
                // One source at a time, so that a layout lands between the new
                // content and the scroll that follows it.
                let end = Date().addingTimeInterval(5)
                layOut()
                while openingScroll.contentSize.height <= 1200, Date() < end {
                    RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01))
                    layOut()
                }
                precondition(openingScroll.contentSize.height > 1200, "the loaded content did not arrive")
                precondition(abs(fromBottom()) < 1, "content that replaces a loading state must show its newest message at once (\(fromBottom()) points away)")
                settle()
                precondition(abs(fromBottom()) < 1, "the newest message must stay in place after the loading state (\(fromBottom()) points away)")
            } else {
                precondition(openingScroll.contentSize.height > 1200, "the opening content must overflow")
                precondition(abs(fromBottom()) < 1, "a chat must be at its newest message before the push ends (\(fromBottom()) points away)")
            }
            grow(by: 150)
            precondition(abs(fromBottom()) < 1, "content that gets its size later must keep the newest message in place (\(fromBottom()) points away)")

            // The reader scrolls up without a drag, as VoiceOver does.
            openingScroll.contentOffset = CGPoint(x: 0, y: 100)
            openingScroll.layoutIfNeeded()
            grow(by: 200)
            opening.viewDidAppear(false)
            settle()
            precondition(abs(openingScroll.contentOffset.y - 100) < 1, "a reader who scrolled up must stay in place (got \(openingScroll.contentOffset.y))")
        }

        // Real-device keyboardLayoutGuide viewport-resize regression suite.
        // Replaces bar.bottomAnchor == keyboardLayoutGuide.topAnchor with an
        // explicit controllable bottom offset constraint so we can drive real
        // Auto Layout viewport shrinks/grows BEFORE keyboard notifications fire.
        func makeViewportRaceController(spacerHeight: Int) throws -> (NativeScreenController, MobileComposerBar, UIScrollView, NSLayoutConstraint, ComposerBackend) {
            let b = ComposerBackend()
            b.enableViewMode()
            let h = host(b, root: "/chat")
            let r = try decoder.decode(MobileReply.self, from: Data("""
                {"version":1,"instance":"race","screen":{
                  "route":"/chat","title":"Race","view":{
                    "kind":"scroll","id":"race-scroll","axis":"vertical","children":[
                      {"kind":"text","text":"First message"},
                      {"kind":"spacer","style":{"height":\(spacerHeight)}},
                      {"kind":"text","text":"Final message"}
                    ]
                  },
                  "composer":{
                    "action":"send","valueKey":"body","placeholder":"Message…","sendLabel":"Send",
                    "autoScroll":true,"multiline":true
                  }
                }}
                """.utf8))
            let vc = NativeScreenController(r.screen!, host: h, reply: r)
            vc.loadViewIfNeeded()
            let cBar = vc.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
            for c in vc.view.constraints where (c.firstItem === cBar && c.firstAttribute == .bottom) || (c.secondItem === cBar && c.secondAttribute == .bottom) {
                c.isActive = false
            }
            let kbBottom = cBar.bottomAnchor.constraint(equalTo: vc.view.bottomAnchor, constant: 0)
            kbBottom.isActive = true
            vc.view.frame = CGRect(x: 0, y: 0, width: 390, height: 736)
            vc.view.layoutIfNeeded()
            vc.viewDidLayoutSubviews()
            let sv = vc.view.subviews.compactMap { v -> UIScrollView? in
                func findSV(_ root: UIView) -> UIScrollView? {
                    if let s = root as? UIScrollView, !(s is UITextView) { return s }
                    for sub in root.subviews { if let f = findSV(sub) { return f } }
                    return nil
                }
                return findSV(v)
            }.first!
            // Calibrate vc.view height so scroll.bounds.height == 680 exactly.
            let delta = 680 - sv.bounds.height
            vc.view.frame = CGRect(x: 0, y: 0, width: 390, height: 736 + delta)
            vc.view.layoutIfNeeded()
            vc.viewDidLayoutSubviews()
            sv.layoutIfNeeded()
            precondition(abs(sv.bounds.height - 680) < 1, "expected calibrated viewport height 680, got \(sv.bounds.height)")
            return (vc, cBar, sv, kbBottom, b)
        }

        // Test 1: Exact keyboardLayoutGuide race (bounds shrink 680 -> 380 BEFORE handleKeyboardNotification).
        let (race1VC, _, race1Scroll, race1KbBottom, _) = try makeViewportRaceController(spacerHeight: 1360)
        precondition(race1Scroll.contentSize.height >= 1380, "Test 1 content must overflow 680pt viewport (got \(race1Scroll.contentSize.height))")
        let race1OldMaxY = MobileComposerScrollPolicy.pinnedContentOffsetY(
            contentHeight: race1Scroll.contentSize.height,
            viewportHeight: race1Scroll.bounds.height,
            topInset: race1Scroll.adjustedContentInset.top,
            bottomInset: race1Scroll.adjustedContentInset.bottom
        )
        race1Scroll.contentOffset = CGPoint(x: 0, y: race1OldMaxY)
        // Shrink viewport 680 -> 380 BEFORE keyboard notification fires.
        race1KbBottom.constant = -300
        race1VC.view.setNeedsLayout()
        race1VC.view.layoutIfNeeded()
        race1Scroll.layoutIfNeeded()
        precondition(abs(race1Scroll.bounds.height - 380) < 1, "Test 1 expected shrunk viewport 380, got \(race1Scroll.bounds.height)")
        let race1ExpectedBeforeKbNote = MobileComposerScrollPolicy.pinnedContentOffsetY(
            contentHeight: race1Scroll.contentSize.height,
            viewportHeight: race1Scroll.bounds.height,
            topInset: race1Scroll.adjustedContentInset.top,
            bottomInset: race1Scroll.adjustedContentInset.bottom
        )
        precondition(abs(race1Scroll.contentOffset.y - race1ExpectedBeforeKbNote) < 1,
            "Test 1: keyboardLayoutGuide bounds shrink must pin immediately (got \(race1Scroll.contentOffset.y), want \(race1ExpectedBeforeKbNote))")
        let race1KbNote = Notification(
            name: UIResponder.keyboardWillChangeFrameNotification,
            object: nil,
            userInfo: [
                UIResponder.keyboardFrameEndUserInfoKey: NSValue(cgRect: CGRect(x: 0, y: race1VC.view.bounds.maxY, width: 390, height: 0)),
                UIResponder.keyboardAnimationDurationUserInfoKey: NSNumber(value: 0.0)
            ]
        )
        race1VC.handleKeyboardNotification(race1KbNote, hiding: false)
        let race1ExpectedAfterKbNote = MobileComposerScrollPolicy.pinnedContentOffsetY(
            contentHeight: race1Scroll.contentSize.height,
            viewportHeight: race1Scroll.bounds.height,
            topInset: race1Scroll.adjustedContentInset.top,
            bottomInset: race1Scroll.adjustedContentInset.bottom
        )
        precondition(abs(race1Scroll.contentOffset.y - race1ExpectedAfterKbNote) < 1,
            "Test 1: scroll must remain pinned to newMaxY after handleKeyboardNotification (got \(race1Scroll.contentOffset.y), want \(race1ExpectedAfterKbNote))")

        // Test 1b: Plain UIScrollView (contentScroll, no onBoundsHeightChange) shrinks BEFORE handleKeyboardNotification.
        let plainRaceBackend = ComposerBackend()
        let plainRaceHost = host(plainRaceBackend, root: "/chat")
        let longText = (1...80).map { "Message line \($0)" }.joined(separator: "\n")
        let plainRaceReply = try decoder.decode(MobileReply.self, from: Data("""
            {"version":1,"instance":"plain-race","screen":{"route":"/chat","title":"Plain","text":"\(longText.replacingOccurrences(of: "\n", with: "\\n"))",
             "composer":{"action":"send","valueKey":"body","placeholder":"Message…","autoScroll":true}}}
            """.utf8))
        let plainRaceVC = NativeScreenController(plainRaceReply.screen!, host: plainRaceHost, reply: plainRaceReply)
        plainRaceVC.loadViewIfNeeded()
        let plainRaceBar = plainRaceVC.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
        for c in plainRaceVC.view.constraints where (c.firstItem === plainRaceBar && c.firstAttribute == .bottom) || (c.secondItem === plainRaceBar && c.secondAttribute == .bottom) {
            c.isActive = false
        }
        let plainRaceKbBottom = plainRaceBar.bottomAnchor.constraint(equalTo: plainRaceVC.view.bottomAnchor, constant: 0)
        plainRaceKbBottom.isActive = true
        plainRaceVC.view.frame = CGRect(x: 0, y: 0, width: 390, height: 736)
        plainRaceVC.view.layoutIfNeeded()
        plainRaceVC.viewDidLayoutSubviews()
        let plainRaceScroll = plainRaceVC.view.subviews.compactMap { $0 as? UIScrollView }.first!
        plainRaceScroll.layoutIfNeeded()
        let plainOldMaxY = MobileComposerScrollPolicy.pinnedContentOffsetY(
            contentHeight: plainRaceScroll.contentSize.height,
            viewportHeight: plainRaceScroll.bounds.height,
            topInset: plainRaceScroll.adjustedContentInset.top,
            bottomInset: plainRaceScroll.adjustedContentInset.bottom
        )
        precondition(plainOldMaxY > 200, "Test 1b text scroll must overflow viewport")
        plainRaceScroll.contentOffset = CGPoint(x: 0, y: plainOldMaxY)
        // Shrink bounds BEFORE handleKeyboardNotification without calling viewDidLayoutSubviews first.
        plainRaceKbBottom.constant = -300
        plainRaceVC.view.setNeedsLayout()
        plainRaceVC.view.layoutIfNeeded()
        plainRaceScroll.layoutIfNeeded()
        plainRaceVC.handleKeyboardNotification(race1KbNote, hiding: false)
        let plainNewMaxY = MobileComposerScrollPolicy.pinnedContentOffsetY(
            contentHeight: plainRaceScroll.contentSize.height,
            viewportHeight: plainRaceScroll.bounds.height,
            topInset: plainRaceScroll.adjustedContentInset.top,
            bottomInset: plainRaceScroll.adjustedContentInset.bottom
        )
        precondition(abs(plainRaceScroll.contentOffset.y - plainNewMaxY) < 1,
            "Test 1b: plain UIScrollView shrunk before handleKeyboardNotification must pin using prior viewport height (got \(plainRaceScroll.contentOffset.y), want \(plainNewMaxY))")

        // Test 2: Short chat (contentHeight ~520 < oldHeight 680, offsetY = 0) becomes scrollable on keyboard show.
        let (race2VC, _, race2Scroll, race2KbBottom, _) = try makeViewportRaceController(spacerHeight: 480)
        precondition(race2Scroll.contentSize.height > 480 && race2Scroll.contentSize.height < 640,
            "Test 2 content should fit in 680pt but overflow 380pt (got \(race2Scroll.contentSize.height))")
        race2Scroll.contentOffset = CGPoint(x: 0, y: 0)
        race2KbBottom.constant = -300
        race2VC.view.setNeedsLayout()
        race2VC.view.layoutIfNeeded()
        race2Scroll.layoutIfNeeded()
        race2VC.handleKeyboardNotification(race1KbNote, hiding: false)
        let race2NewMaxY = MobileComposerScrollPolicy.pinnedContentOffsetY(
            contentHeight: race2Scroll.contentSize.height,
            viewportHeight: race2Scroll.bounds.height,
            topInset: race2Scroll.adjustedContentInset.top,
            bottomInset: race2Scroll.adjustedContentInset.bottom
        )
        precondition(race2NewMaxY > 100, "Test 2 shrunk short chat must require scrolling (newMaxY=\(race2NewMaxY), contentH=\(race2Scroll.contentSize.height), boundsH=\(race2Scroll.bounds.height), inset=\(race2Scroll.adjustedContentInset))")
        precondition(abs(race2Scroll.contentOffset.y - race2NewMaxY) < 1,
            "Test 2: short chat becoming scrollable on keyboard show must pin to bottom (got \(race2Scroll.contentOffset.y), want \(race2NewMaxY))")

        // Test 3: Scrolled up (offsetY = 120) stays at 120 across keyboard show (680->380), composer growth (380->320), and keyboard hide (320->680).
        let (race3VC, race3Bar, race3Scroll, race3KbBottom, _) = try makeViewportRaceController(spacerHeight: 1360)
        let race3TextView = find(UITextView.self, "native.composer.input", in: race3Bar)!
        race3Scroll.contentOffset = CGPoint(x: 0, y: 120)
        // (a) Keyboard show: 680 -> 380
        race3KbBottom.constant = -300
        race3VC.view.setNeedsLayout()
        race3VC.view.layoutIfNeeded()
        race3Scroll.layoutIfNeeded()
        race3VC.handleKeyboardNotification(race1KbNote, hiding: false)
        precondition(abs(race3Scroll.contentOffset.y - 120) < 1, "Test 3a: scrolled-up chat must stay at 120 on keyboard show (got \(race3Scroll.contentOffset.y))")
        // (b) Composer growth: ~380 -> ~320
        race3TextView.text = "Line 1\nLine 2\nLine 3\nLine 4"
        race3Bar.textViewDidChange(race3TextView)
        race3VC.view.setNeedsLayout()
        race3VC.view.layoutIfNeeded()
        race3Scroll.layoutIfNeeded()
        precondition(race3Scroll.bounds.height < 365, "Test 3b: multiline composer growth must shrink scroll viewport (got \(race3Scroll.bounds.height))")
        precondition(abs(race3Scroll.contentOffset.y - 120) < 1, "Test 3b: scrolled-up chat must stay at 120 on composer growth (got \(race3Scroll.contentOffset.y))")
        // (c) Keyboard hide: ~320 -> ~680
        race3TextView.text = ""
        race3Bar.textViewDidChange(race3TextView)
        race3KbBottom.constant = 0
        race3VC.view.setNeedsLayout()
        race3VC.view.layoutIfNeeded()
        race3Scroll.layoutIfNeeded()
        race3VC.handleKeyboardNotification(kbHide, hiding: true)
        precondition(abs(race3Scroll.contentOffset.y - 120) < 1, "Test 3c: scrolled-up chat must stay at 120 on keyboard hide (got \(race3Scroll.contentOffset.y))")

        // Test 4: Keyboard hide while at/near bottom does NOT force-scroll back down mid-drag.
        let (race4VC, _, race4Scroll, race4KbBottom, _) = try makeViewportRaceController(spacerHeight: 1360)
        let race4NoKbMaxY = MobileComposerScrollPolicy.pinnedContentOffsetY(
            contentHeight: race4Scroll.contentSize.height,
            viewportHeight: race4Scroll.bounds.height,
            topInset: race4Scroll.adjustedContentInset.top,
            bottomInset: race4Scroll.adjustedContentInset.bottom
        )
        race4Scroll.contentOffset = CGPoint(x: 0, y: race4NoKbMaxY)
        race4KbBottom.constant = -300
        race4VC.view.setNeedsLayout()
        race4VC.view.layoutIfNeeded()
        race4Scroll.layoutIfNeeded()
        // Simulate user starting to drag upward (above no-keyboard bottom) as keyboard dismisses (380 -> 680).
        let midDragOffset = race4NoKbMaxY - 40
        race4Scroll.contentOffset = CGPoint(x: 0, y: midDragOffset)
        race4KbBottom.constant = 0
        race4VC.view.setNeedsLayout()
        race4VC.view.layoutIfNeeded()
        race4Scroll.layoutIfNeeded()
        race4VC.handleKeyboardNotification(kbHide, hiding: true)
        precondition(abs(race4Scroll.contentOffset.y - midDragOffset) < 1,
            "Test 4: keyboard hide (380->680) must not snap scroll back down to bottom (got \(race4Scroll.contentOffset.y), want \(midDragOffset))")

        // Test 5: Explicit Send while scrolled up at 120 jumps to bottom after refresh.
        let (race5VC, race5Bar, race5Scroll, _, race5Backend) = try makeViewportRaceController(spacerHeight: 1360)
        let race5TextView = find(UITextView.self, "native.composer.input", in: race5Bar)!
        let race5Send = find(UIButton.self, "native.composer.send", in: race5Bar)!
        race5Scroll.contentOffset = CGPoint(x: 0, y: 120)
        let race5OpensBefore = race5Backend.commands.filter { $0 == "open" }.count
        race5TextView.text = "Hello from scrolled up"
        race5Bar.textViewDidChange(race5TextView)
        race5Send.sendActions(for: .touchUpInside)
        wait("Test 5: send refresh did not complete") {
            race5Backend.commands.filter { $0 == "open" }.count > race5OpensBefore && !race5VC.navigationBlocked
        }
        settle()
        // The reply names another scroll view, so look at the one now shown.
        func shownScroll(_ root: UIView) -> UIScrollView? {
            if let scroll = root as? UIScrollView, !(scroll is UITextView) { return scroll }
            return root.subviews.lazy.compactMap(shownScroll).first
        }
        let race5Shown = shownScroll(race5VC.view)!
        precondition(race5Shown !== race5Scroll && race5Shown.contentSize.height > race5Shown.bounds.height,
            "Test 5: the refreshed chat must show a new, scrollable view")
        let race5Pinned = MobileComposerScrollPolicy.pinnedContentOffsetY(
            contentHeight: race5Shown.contentSize.height,
            viewportHeight: race5Shown.bounds.height,
            topInset: race5Shown.adjustedContentInset.top,
            bottomInset: race5Shown.adjustedContentInset.bottom
        )
        precondition(race5Shown.contentOffset.y >= race5Pinned - 2,
            "Test 5: explicit send while scrolled up must jump to bottom (got \(race5Shown.contentOffset.y), want >= \(race5Pinned - 2))")

        // Header view, triggers (popover/sheet/action + queryAction), and styled inline tokens.
        let triggerJSON = #"""
            {"version":1,"instance":"chat-trig","screen":{
              "route":"/chat","title":"Chat","text":"Welcome",
              "composer":{
                "action":"send","valueKey":"body","placeholder":"Message…","sendLabel":"Send",
                "autoScroll":true,"multiline":true,"maxLength":200,
                "header":{
                  "kind":"hstack","id":"hdr_row","spacing":8,"children":[
                    {"kind":"text","id":"hdr_txt","text":"Replying to launch note"},
                    {"kind":"button","id":"hdr_clear","label":"Dismiss","action":"clear_header"}
                  ]
                },
                "triggers":[
                  {
                    "prefix":"@","label":"Members","presentation":"popover","queryAction":"search_members",
                    "items":[
                      {"id":"u1","label":"Alice Chen","subtitle":"Design","badge":"lead","icon":"info","tint":"#3B82F6","keywords":"ui ux","insertText":"<@u1>","tokenLabel":"@Alice"},
                      {"id":"u2","label":"Invite Bot","action":"invite_member","values":{"role":"editor"}}
                    ]
                  },
                  {
                    "prefix":"[[","label":"Docs","presentation":"sheet","queryAction":"search_docs",
                    "items":[
                      {"id":"d1","label":"Launch Plan","insertText":"[[d1]]","tokenLabel":"Launch Plan","tint":"#10B981"}
                    ]
                  },
                  {
                    "prefix":"/","label":"Commands","presentation":"action","action":"run_slash"
                  }
                ]
              }
            }}
            """#
        let trigReply = try decoder.decode(MobileReply.self, from: Data(triggerJSON.utf8))
        let trigComp = trigReply.screen!.composer!
        precondition(trigComp.header?.id == "hdr_row" && trigComp.triggers?.count == 3, "header and triggers must decode")
        precondition(trigComp.usesCardLayout)

        // Pure trigger engine detection & filtering.
        let triggers = trigComp.triggers!
        let mAt = MobileComposerTriggerEngine.detect(in: "Hi @al" as NSString, cursorLocation: 6, triggers: triggers)
        precondition(mAt?.trigger.prefix == "@" && mAt?.query == "al" && mAt?.replaceRange == NSRange(location: 3, length: 3))
        precondition(MobileComposerTriggerEngine.detect(in: "foo@bar" as NSString, cursorLocation: 7, triggers: triggers) == nil, "mid-word @ must not trigger")
        let mWiki = MobileComposerTriggerEngine.detect(in: "See [[Launch Pl" as NSString, cursorLocation: 15, triggers: triggers)
        precondition(mWiki?.trigger.prefix == "[[" && mWiki?.query == "Launch Pl" && mWiki?.replaceRange == NSRange(location: 4, length: 11))
        precondition(MobileComposerTriggerEngine.detect(in: "See [[Launch Plan]]" as NSString, cursorLocation: 19, triggers: triggers) == nil, "closed ]] must not trigger")
        let filteredUX = MobileComposerTriggerEngine.filter(items: triggers[0].items ?? [], query: "ux")
        precondition(filteredUX.count == 1 && filteredUX[0].id == "u1", "keywords must match")

        // Live MobileComposerBar: header, popover, styled inline token, atomic backspace, wire serialization,
        // action-only item, sheet request, action trigger, and queryAction debounce.
        var headerActionsFired: [(String, [String: String])] = []
        var triggerActionsFired: [(String, [String: String])] = []
        var triggerQueriesFired: [(String, [String: String])] = []
        var sentPayloads: [String] = []
        var lastPopoverItems: [MobileComposerTriggerItem] = []
        var lastSheetMatch: MobileComposerTriggerEngine.Match?

        let trigBar = MobileComposerBar(trigComp)
        trigBar.frame = CGRect(x: 0, y: 0, width: 390, height: 140)
        trigBar.layoutIfNeeded()
        trigBar.onHeaderAction = { act, vals in headerActionsFired.append((act, vals)) }
        trigBar.onTriggerAction = { act, vals in triggerActionsFired.append((act, vals)) }
        trigBar.onTriggerQuery = { act, vals in triggerQueriesFired.append((act, vals)) }
        trigBar.onTriggerPopoverUpdate = { _, items in lastPopoverItems = items }
        trigBar.onTriggerSheetRequest = { match, _ in lastSheetMatch = match }
        trigBar.onSend = { body in sentPayloads.append(body) }

        let hdrHost = find(MobileViewTreeHost.self, "native.composer.header", in: trigBar)!
        precondition(!hdrHost.isHidden, "header host must be visible when header is set")
        func findButtonWithTitle(_ title: String, in root: UIView) -> UIButton? {
            if let b = root as? UIButton, b.title(for: .normal) == title { return b }
            for sub in root.subviews { if let f = findButtonWithTitle(title, in: sub) { return f } }
            return nil
        }
        let dismissHdrBtn = findButtonWithTitle("Dismiss", in: hdrHost)!
        dismissHdrBtn.sendActions(for: .touchUpInside)
        precondition(headerActionsFired.count == 1 && headerActionsFired[0].0 == "clear_header", "header button must dispatch action")

        // Typing @al opens popover, selecting Alice inserts styled inline token, draft survives header removal!
        let trigTV = find(UITextView.self, "native.composer.input", in: trigBar)!
        trigTV.text = "Hello @al"
        trigTV.selectedRange = NSRange(location: 9, length: 0)
        trigBar.textViewDidChange(trigTV)
        precondition(lastPopoverItems.count == 1 && lastPopoverItems[0].id == "u1", "popover must filter to Alice")

        // Wait for debounced queryAction to fire with {trigger, query}.
        wait("debounced queryAction did not fire") { !triggerQueriesFired.isEmpty }
        precondition(triggerQueriesFired[0].0 == "search_members" && triggerQueriesFired[0].1["trigger"] == "@" && triggerQueriesFired[0].1["query"] == "al")

        trigBar.selectTriggerItem(lastPopoverItems[0])
        precondition(lastPopoverItems.isEmpty, "selecting item closes popover")
        let attrAfterToken = trigTV.attributedText!
        var foundWire: String?
        var tokenRange = NSRange(location: NSNotFound, length: 0)
        attrAfterToken.enumerateAttribute(.composerTokenInsertText, in: NSRange(location: 0, length: attrAfterToken.length), options: []) { val, rng, _ in
            if let s = val as? String {
                foundWire = s
                tokenRange = rng
            }
        }
        precondition(foundWire == "<@u1>" && tokenRange.location != NSNotFound, "token must store wire insertText attribute")
        precondition(trigBar.currentSerializedText == "Hello <@u1> ", "serialized text must substitute token wire text (got \(trigBar.currentSerializedText))")

        // Updating composer to remove header preserves the draft & inline token.
        let noHeaderComp = try decoder.decode(MobileComposer.self, from: Data(#"""
            {"action":"send","valueKey":"body","multiline":true,"maxLength":200,
             "triggers":[
               {"prefix":"@","label":"Members","presentation":"popover","items":[{"id":"u2","label":"Invite Bot","action":"invite_member","values":{"role":"editor"}}]},
               {"prefix":"[[","label":"Docs","presentation":"sheet","queryAction":"search_docs","items":[{"id":"d1","label":"Launch Plan","insertText":"[[d1]]","tokenLabel":"Launch Plan"}]},
               {"prefix":"/","label":"Commands","presentation":"action","action":"run_slash"}
             ]}
            """#.utf8))
        trigBar.update(noHeaderComp)
        precondition(hdrHost.isHidden, "header hides when cleared")
        precondition(trigBar.currentSerializedText == "Hello <@u1> ", "header removal must preserve draft and token")

        // Sending serializes token to exact wire insertText!
        let trigSend = find(UIButton.self, "native.composer.send", in: trigBar)!
        trigSend.sendActions(for: .touchUpInside)
        precondition(sentPayloads == ["Hello <@u1>"], "send must serialize inline token to wire insertText (got \(sentPayloads))")

        // Atomic backspace deletes entire token in one keystroke.
        let backspaceLoc = NSMaxRange(tokenRange) - 1
        let allowDefault = trigBar.textView(trigTV, shouldChangeTextIn: NSRange(location: backspaceLoc, length: 1), replacementText: "")
        precondition(!allowDefault, "atomic token backspace must be intercepted")
        precondition(trigBar.currentSerializedText == "Hello  ", "atomic backspace must remove entire token (got \(trigBar.currentSerializedText))")

        // Action-only item removes trigger query and dispatches item.action with values + trigger + itemId.
        trigBar.clearText()
        trigTV.text = "Ping @inv"
        trigTV.selectedRange = NSRange(location: 9, length: 0)
        trigBar.textViewDidChange(trigTV)
        precondition(lastPopoverItems.count == 1 && lastPopoverItems[0].id == "u2")
        trigBar.selectTriggerItem(lastPopoverItems[0])
        precondition(trigBar.currentSerializedText == "Ping ", "action-only item removes trigger query")
        precondition(triggerActionsFired.last?.0 == "invite_member" &&
            triggerActionsFired.last?.1["role"] == "editor" &&
            triggerActionsFired.last?.1["trigger"] == "@" &&
            triggerActionsFired.last?.1["itemId"] == "u2")

        // Opening a sheet requests presentation once. A refreshed model only updates the sheet.
        var sheetRequests = 0
        trigBar.onTriggerSheetRequest = { match, _ in
            sheetRequests += 1
            lastSheetMatch = match
        }
        trigBar.clearText()
        trigTV.text = "See [[Launch"
        trigTV.selectedRange = NSRange(location: 12, length: 0)
        trigBar.textViewDidChange(trigTV)
        precondition(lastSheetMatch?.trigger.prefix == "[[" && lastSheetMatch?.query == "Launch", "sheet trigger must request sheet")
        let sheet = MobileComposerTriggerSheetController(trigger: lastSheetMatch!.trigger, initialQuery: "Roadmap", theme: nil)
        sheet.loadViewIfNeeded()
        let table = UITableView()
        precondition(sheet.tableView(table, numberOfRowsInSection: 0) == 0, "old suggestions do not match the sheet query")
        trigBar.onTriggerSheetUpdate = { triggers in
            guard let trigger = triggers.first(where: { $0.prefix == sheet.triggerPrefix }) else { return }
            sheet.update(trigger: trigger, items: trigger.items ?? [])
        }
        trigBar.dispatchTriggerQuery(trigger: lastSheetMatch!.trigger, query: "Roadmap")
        wait("debounced sheet query did not fire") { triggerQueriesFired.last?.0 == "search_docs" }
        precondition(triggerQueriesFired.last?.1["query"] == "Roadmap")
        let queryCount = triggerQueriesFired.count
        let refreshedJSON = triggerJSON.replacingOccurrences(of: "Launch Plan", with: "Roadmap")
        let refreshed = try decoder.decode(MobileReply.self, from: Data(refreshedJSON.utf8))
        trigBar.update(refreshed.screen!.composer!)
        settle()
        precondition(sheetRequests == 1 && triggerQueriesFired.count == queryCount,
                     "model reconciliation must not reopen the sheet or start another query")
        precondition(sheet.tableView(table, numberOfRowsInSection: 0) == 1,
                     "open sheet must show refreshed suggestions matching its own search text")

        // Action presentation immediately removes prefix and dispatches trigger.action with {trigger}.
        trigBar.clearText()
        trigTV.text = "/"
        trigTV.selectedRange = NSRange(location: 1, length: 0)
        trigBar.textViewDidChange(trigTV)
        precondition(trigBar.currentSerializedText == "", "action presentation must remove prefix")
        precondition(triggerActionsFired.last?.0 == "run_slash" && triggerActionsFired.last?.1["trigger"] == "/")

        // Test 6: IconAdd (34x34 SF Symbol), native UIMenu + activateTrigger, Result.ComposerInsert, and inline dictation.
        final class FakeSpeechProvider: MobileSpeechProviding {
            var emit: ((MobileSpeechEvent) -> Void)?
            var ended = false
            var stopped = false
            func authorization(for permission: MobileSpeechPermission) -> MobileSpeechAuthorization { .granted }
            func requestAuthorization(for permission: MobileSpeechPermission, completion: @escaping (MobileSpeechAuthorization) -> Void) { completion(.granted) }
            func supportsOnDevice(_ request: MobileSpeechRequest) -> Bool { true }
            func start(_ request: MobileSpeechRequest, onDevice: Bool, event: @escaping (MobileSpeechEvent) -> Void) throws {
                self.emit = event
            }
            func endInput() { ended = true }
            func stop() { stopped = true }
        }

        let upgradeJSON = ##"""
        {"action":"send","valueKey":"body","multiline":true,"maxLength":400,
         "leadingActions":[{"id":"add_menu","label":"Add","icon":"add","menu":[
           {"id":"pick_file","label":"Attach File","icon":"file","action":"attach_file","values":{"kind":"file"}},
           {"id":"link_issue","label":"Link Issue","activateTrigger":"#"}
         ]}],
         "trailingActions":[{"id":"dictate","label":"Dictate","icon":"audio","dictate":{"policy":"preferOnDevice"}}],
         "triggers":[{"prefix":"#","label":"Issues","presentation":"popover","items":[
           {"id":"t42","label":"ENG-42","insertText":"[ENG-42](/task/ENG-42)","tokenLabel":"#ENG-42","tint":"#10B981"}
         ]}]}
        """##
        let upgradeComp = try decoder.decode(MobileComposer.self, from: Data(upgradeJSON.utf8))
        let upBar = MobileComposerBar(upgradeComp)
        var upPopoverMatch: MobileComposerTriggerEngine.Match?
        var upPopoverItems: [MobileComposerTriggerItem] = []
        upBar.onTriggerPopoverUpdate = { m, items in
            upPopoverMatch = m
            upPopoverItems = items
        }
        let upHost = UIViewController()
        upHost.view.addSubview(upBar)
        upBar.frame = CGRect(x: 0, y: 0, width: 375, height: 110)
        upBar.layoutIfNeeded()

        let addBtn = find(UIButton.self, "native.composer.action.add_menu", in: upBar)!
        precondition(addBtn.image(for: .normal) != nil, "IconAdd must render SF Symbol image, not text fallback")
        precondition(addBtn.showsMenuAsPrimaryAction && addBtn.menu != nil && addBtn.menu!.children.count == 2,
                     "ComposerAction.menu must attach native UIMenu with 2 items")

        // Activating # trigger opens inline popover (no modal) and inserts styled pill into textView.
        upBar.activateTrigger(prefix: "#")
        precondition(upPopoverMatch?.trigger.prefix == "#" && upPopoverItems.count == 1, "activateTrigger must open inline popover")
        upBar.selectTriggerItem(upPopoverItems[0])
        precondition(upBar.currentSerializedText == "[ENG-42](/task/ENG-42) ", "selecting issue inserts wire token (got \(upBar.currentSerializedText))")

        // Result.ComposerInsert appends styled file pill right into textView without wiping existing tokens.
        let ins = try decoder.decode(MobileComposerInsert.self, from: Data(##"{"text":"[spec.pdf](/files/9)","tokenLabel":"spec.pdf","tint":"#6366F1"}"##.utf8))
        upBar.insertFromResult(ins)
        precondition(upBar.currentSerializedText == "[ENG-42](/task/ENG-42) [spec.pdf](/files/9) ",
                     "insertFromResult must append token cleanly (got \(upBar.currentSerializedText))")

        // Inline dictation streams partials and final transcript straight into textView on the same screen.
        let fakeSpeech = FakeSpeechProvider()
        upBar.dictationProviderFactory = { fakeSpeech }
        upBar.dictationIsActiveOverride = { true }
        let micBtn = find(UIButton.self, "native.composer.action.dictate", in: upBar)!
        micBtn.sendActions(for: .touchUpInside)
        precondition(upBar.isDictating, "tapping dictate must start inline dictation")
        precondition(upHost.presentedViewController == nil, "inline dictation must NOT present any modal screen")
        precondition(micBtn.tintColor == .systemRed, "dictating button must tint red while recording")
        fakeSpeech.emit?(.partial("check this"))
        precondition(upBar.currentSerializedText == "[ENG-42](/task/ENG-42) [spec.pdf](/files/9) check this",
                     "partial dictation must stream directly into textView (got \(upBar.currentSerializedText))")
        fakeSpeech.emit?(.recognized("check this out"))
        precondition(!upBar.isDictating, "final recognition must stop dictating")
        precondition(upBar.currentSerializedText == "[ENG-42](/task/ENG-42) [spec.pdf](/files/9) check this out",
                     "final transcript must replace partial directly in textView (got \(upBar.currentSerializedText))")
        upBar.dispose()

        // An edit sets the draft aside, keeps what is typed across refreshes and
        // gives the draft back when the app or a confirmed send ends it.
        func editing(_ extra: String) throws -> MobileComposer {
            try decoder.decode(MobileComposer.self, from: Data(#"{"action":"send","multiline":true\#(extra)}"#.utf8))
        }
        let edit4 = #","edit":{"id":"m4","content":[{"text":"See "},{"text":"[spec.pdf](/files/9)","tokenLabel":"spec.pdf"},{"text":"\ntoday"}]}"#
        let edit5 = #","edit":{"id":"m5","content":[{"text":"Other"}]}"#
        let editBar = MobileComposerBar(try editing(""))
        let editHost = UIViewController()
        editHost.view.addSubview(editBar)
        editBar.frame = CGRect(x: 0, y: 0, width: 375, height: 110)
        editBar.layoutIfNeeded()
        let editView = find(UITextView.self, "native.composer.input", in: editBar)!
        let editSend = find(UIButton.self, "native.composer.send", in: editBar)!
        editBar.insertFromResult(try decoder.decode(MobileComposerInsert.self, from: Data(#"{"text":"my draft"}"#.utf8)))
        editBar.update(try editing(edit4))
        precondition(editBar.editID == "m4" && editBar.currentSerializedText == "See [spec.pdf](/files/9)\ntoday",
                     "an edit must show the text with its tokens (got \(editBar.currentSerializedText))")
        precondition(editSend.isEnabled && editView.selectedRange.location == (editView.text as NSString).length)
        editView.text = "Changed"
        editBar.update(try editing(edit4))
        precondition(editBar.currentSerializedText == "Changed", "a refresh must keep the typed text")
        editBar.update(try editing(edit5))
        precondition(editBar.currentSerializedText == "Other", "another id must replace the text")
        editBar.update(try editing(""))
        precondition(editBar.editID == nil && editBar.currentSerializedText == "my draft",
                     "ending the edit must restore the draft (got \(editBar.currentSerializedText))")

        editBar.update(try editing(edit4))
        editBar.finishSend(of: "m4")
        precondition(editBar.currentSerializedText == "my draft", "a confirmed edit must restore the draft")
        editBar.update(try editing(edit4))
        precondition(editBar.currentSerializedText == "my draft", "a late screen must not reopen a sent edit")
        editBar.update(try editing(""))
        editBar.finishSend(of: "m4")
        precondition(editBar.currentSerializedText == "my draft", "a late confirmation must not clear the draft")
        editBar.update(try editing(edit4))
        precondition(editBar.editID == "m4", "the same text can be edited again")
        editBar.finishSend(of: nil)
        editBar.update(try editing(""))
        precondition(editBar.currentSerializedText.isEmpty, "a draft sent before the edit began must not come back")

        precondition(!editSend.isEnabled, "an empty composer cannot send")
        editBar.update(try editing(#","allowEmpty":true"#))
        var emptySends: [String] = []
        editBar.onSend = { emptySends.append($0) }
        precondition(editSend.isEnabled, "allowEmpty must enable Send")
        editSend.sendActions(for: .touchUpInside)
        precondition(emptySends == [""], "allowEmpty must send an empty text")
        editBar.dispose()

        // The document limit counts Unicode scalars in the submitted text.
        for multiline in [false, true] {
            let model = try decoder.decode(MobileComposer.self, from: Data(#"{"action":"send","multiline":\#(multiline),"maxLength":4,"edit":{"id":"emoji","content":[{"text":"😀😀😀😀"}]}}"#.utf8))
            let bar = MobileComposerBar(model)
            precondition(bar.currentSerializedText == "😀😀😀😀")
            let deletion = NSRange(location: 6, length: 2)
            let insertion = NSRange(location: 8, length: 0)
            if multiline {
                let view = find(UITextView.self, "native.composer.input", in: bar)!
                precondition(bar.textView(view, shouldChangeTextIn: deletion, replacementText: ""), "deleting an emoji must work at the limit")
                precondition(!bar.textView(view, shouldChangeTextIn: insertion, replacementText: "x"), "a fifth code point must be refused")
                bar.textViewDidChange(view)
                precondition(bar.currentSerializedText == "😀😀😀😀", "valid text must survive the change callback")
                let send = find(UIButton.self, "native.composer.send", in: bar)!
                view.text = "😀😀😀😀😀😀"
                bar.textViewDidChange(view)
                precondition(bar.currentSerializedText == "😀😀😀😀😀😀", "an oversized buffer must stay editable")
                precondition(!send.isEnabled, "an oversized buffer cannot be sent")
                precondition(bar.textView(view, shouldChangeTextIn: deletion, replacementText: ""), "an edit can shorten an oversized buffer")
            } else {
                let field = find(UITextField.self, "native.composer.input", in: bar)!
                precondition(bar.textField(field, shouldChangeCharactersIn: deletion, replacementString: ""), "deleting an emoji must work at the limit")
                precondition(!bar.textField(field, shouldChangeCharactersIn: insertion, replacementString: "x"), "a fifth code point must be refused")
            }
            bar.dispose()
        }
    }
}
`)
}
