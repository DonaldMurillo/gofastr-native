package ios

import "testing"

// TestUIKitComposerRuntime runs MobileComposerBar and NativeScreenController
// on Mac Catalyst: send enabling, accessibility labels, the length limit,
// clearing only after a confirmed send, composer actions committing, and
// which revealed screens re-read after navigation.
func TestUIKitComposerRuntime(t *testing.T) {
	t.Parallel()
	runUIKitCatalystChecks(t, `
import UIKit

private final class ComposerBackend {
    private let lock = NSLock()
    private var sent: [String] = []
    private var kinds: [String] = []
    private var replies: [String: String] = [:]
    private var transcript = "Welcome"
    private var dropComposer = false

    func removeComposer() { lock.withLock { dropComposer = true } }

    var bodies: [String] { lock.withLock { sent } }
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
                let body = (request["values"] as? [String: String])?["body"] ?? ""
                var reply = #"{"version":1,"revision":0,"response":{"version":1}}"#
                if action == "send" {
                    sent.append(body)
                    if body == "reject" {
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
                }
                replies[requestID] = reply
                return reply
            case "complete":
                return replies[requestID] ?? #"{"version":1,"error":{"code":"unknown","message":"No such request."}}"#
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
    }
}
`)
}
