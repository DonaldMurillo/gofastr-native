package ios

import "testing"

// TestUIKitViewLocalStateAndSequences runs the view tree host on Mac
// Catalyst with a tree that declares local state: a local switch, an
// optimistic counter Go reconciles, a sheet opened by a local key, and a
// die whose sequence runs on a trigger, with and without Reduce Motion. An
// unkeyed button that hides itself must not hand its UIButton to the next
// unkeyed button, and a keyed sibling Go adds or removes before an unkeyed
// text input must leave the input its view and typed text.
func TestUIKitViewLocalStateAndSequences(t *testing.T) {
	t.Parallel()
	runUIKitCatalystChecks(t, `
import UIKit

@main
enum ViewLocalChecks {
    static func tree(likes: Int = 5) -> String {
        """
        {"kind":"vstack","id":"root","localState":{
          "likes":{"type":"number","number":\(likes),"reconcile":"server","min":0,"max":7},
          "wifi":{"type":"bool"},"open":{"type":"bool"},
          "stage":{"type":"string","string":"idle"},"rolls":{"type":"number"}},
         "children":[
          {"id":"plus","kind":"button","label":"+1","action":"like","localMutation":{"key":"likes","op":"increment"}},
          {"id":"count","kind":"text","bindings":{"textTemplate":"{{likes}} likes"}},
          {"id":"wifi","kind":"switch","label":"Wi-Fi","localMutation":{"key":"wifi","op":"set"},"bindings":{"checkedKey":"wifi"}},
          {"id":"details","kind":"text","text":"Details","bindings":{"visible":{"key":"wifi","op":"truthy"}}},
          {"id":"opener","kind":"button","label":"Open","localMutation":{"key":"open","op":"set","bool":true}},
          {"id":"sheet","kind":"overlay","bindings":{"openKey":"open"},"dismissLocalMutation":{"key":"open","op":"set"},
           "children":[{"id":"sheet-text","kind":"text","text":"Sheet"}]},
          {"id":"die","kind":"box","style":{"width":80,"height":80},"animation":{"kind":"","sequence":[
             {"kind":"spin","durationMs":400,"rotationDeg":720},
             {"kind":"spring","durationMs":300,"scale":1.2,"onComplete":{"key":"stage","op":"set","string":"sprung"}},
             {"kind":"fade-out","delayMs":100,"durationMs":200,"opacity":0.6}],
             "onComplete":{"key":"stage","op":"set","string":"done"},"onCompleteAction":"rolled",
             "onCompleteValues":{"die":"1"},"triggerKey":"rolls"},
           "children":[{"kind":"text","text":"?"}]},
          {"id":"roll","kind":"button","label":"Roll","localMutation":{"key":"rolls","op":"increment"}},
          {"id":"stage","kind":"text","bindings":{"textTemplate":"{{stage}}"}}
        ]}
        """
    }

    static func node(_ json: String) -> MobileViewNode {
        try! JSONDecoder().decode(MobileViewNode.self, from: Data(json.utf8))
    }

    static func patch(_ json: String) -> MobileViewPatch {
        try! JSONDecoder().decode(MobileViewPatch.self, from: Data(json.utf8))
    }

    static func all(_ view: UIView) -> [UIView] {
        view.subviews + view.subviews.flatMap(all)
    }

    static func label(_ id: String, in host: UIView) -> String? {
        (all(host).first { $0.accessibilityIdentifier == id && $0 is UILabel } as? UILabel)?.text
    }

    static func tap(_ id: String, in host: UIView) {
        guard let button = all(host).first(where: { $0.accessibilityIdentifier == id && $0 is UIButton }) as? UIButton else {
            fatalError("no button \(id)")
        }
        button.sendActions(for: .primaryActionTriggered)
    }

    static func die(in host: UIView) -> UIView {
        guard let view = all(host).first(where: { $0.accessibilityIdentifier == "die" }) else { fatalError("no die") }
        return view
    }

    static func settle(_ seconds: TimeInterval) {
        RunLoop.main.run(until: Date().addingTimeInterval(seconds))
    }

    static func main() {
        let host = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 390, height: 1200))
        host.reducesMotion = { false }
        var clock = 100.0
        host.sequenceClock = { clock }
        var sent: [(String, [String: String])] = []
        host.onAction = { sent.append(($0, $1)) }
        host.reconcile(node(tree()), components: [])
        host.layoutIfNeeded()

        // Bindings show declared values; a false visible condition leaves the node out.
        precondition(label("count", in: host) == "5 likes", "count = \(String(describing: label("count", in: host)))")
        precondition(label("details", in: host) == nil, "details must wait for wifi")

        // The optimistic counter changes at once, sends its action and stops at Max.
        for _ in 0..<3 { tap("plus", in: host) }
        precondition(label("count", in: host) == "7 likes", "after three taps: \(String(describing: label("count", in: host)))")
        precondition(sent.count == 3 && sent.allSatisfy { $0.0 == "like" }, "sent = \(sent)")
        // An unchanged declaration keeps the local value; a new one from Go replaces it.
        host.reconcile(node(tree()), components: [])
        precondition(label("count", in: host) == "7 likes", "unchanged declaration reset the count")
        host.reconcile(node(tree(likes: 3)), components: [])
        precondition(label("count", in: host) == "3 likes", "server value not taken: \(String(describing: label("count", in: host)))")
        precondition(host.localValue("likes", scope: "#root")?.number == 3, "store value")

        // The switch writes its new state, which shows the details row.
        guard let toggle = all(host).first(where: { $0 is UISwitch }) as? UISwitch else { fatalError("no switch") }
        toggle.setOn(true, animated: false)
        toggle.sendActions(for: .valueChanged)
        precondition(label("details", in: host) == "Details", "wifi on must show details")
        precondition(toggle.isOn && host.localValue("wifi", scope: "#root")?.bool == true, "switch state")
        precondition(sent.count == 3, "a local-only switch sent \(sent)")

        // A local key opens the sheet; Escape runs its dismiss mutation without an action.
        tap("opener", in: host)
        guard let panel = all(host).first(where: { $0.accessibilityIdentifier == "sheet" && !$0.isHidden }),
              let layer = panel.superview else { fatalError("no sheet panel") }
        precondition(!layer.isHidden, "openKey must open the sheet")
        precondition(layer.accessibilityPerformEscape(), "the local sheet must be dismissible")
        settle(0.6)
        precondition(layer.isHidden && host.localValue("open", scope: "#root")?.bool == false, "dismiss must close the sheet")
        precondition(sent.count == 3, "local dismissal sent \(sent)")

        // Patches replace bindings and declarations.
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-bindings","path":[1],"bindings":{"textTemplate":"{{likes}}!"}}]}"#), components: nil),
                     "set-bindings patch failed")
        precondition(label("count", in: host) == "3!", "patched template = \(String(describing: label("count", in: host)))")

        // A sequence with a trigger waits at rest, runs on the trigger and
        // completes each step, then the animation, then its action.
        precondition(!host.sequencesRunning && CATransform3DIsIdentity(die(in: host).layer.transform), "die must wait for its trigger")
        tap("roll", in: host)
        precondition(host.sequencesRunning, "roll must start the sequence")
        clock += 0.1
        host.stepSequences()
        precondition(!CATransform3DIsIdentity(die(in: host).layer.transform), "die must turn mid-spin")
        clock += 0.65
        host.stepSequences()
        precondition(label("stage", in: host) == "sprung", "after the spring: \(String(describing: label("stage", in: host)))")
        precondition(!sent.contains { $0.0 == "rolled" }, "action before the end")
        clock += 0.3
        host.stepSequences()
        precondition(label("stage", in: host) == "done" && sent.last?.0 == "rolled" && sent.last?.1 == ["die": "1"],
                     "end: stage \(String(describing: label("stage", in: host))), sent \(sent)")
        precondition(!host.sequencesRunning, "finished sequence still runs")
        let final = die(in: host)
        precondition(abs(final.alpha - 0.6) < 0.01 && abs(final.layer.transform.m11 - 1.2) < 0.01,
                     "final pose: alpha \(final.alpha), m11 \(final.layer.transform.m11)")
        // A retrigger replaces a run without its completions; dispose cancels.
        tap("roll", in: host)
        clock += 0.1
        tap("roll", in: host)
        clock += 0.65
        host.stepSequences()
        precondition(sent.filter { $0.0 == "rolled" }.count == 1, "a replaced run completed: \(sent)")
        host.dispose()
        precondition(!host.sequencesRunning, "dispose must cancel sequences")

        // With Reduce Motion the sequence ends at once: only its final
        // opacity shows, and every completion still runs in order.
        let reduced = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 390, height: 1200))
        reduced.reducesMotion = { true }
        reduced.sequenceClock = { clock }
        var reducedSent: [(String, [String: String])] = []
        reduced.onAction = { reducedSent.append(($0, $1)) }
        reduced.reconcile(node(tree()), components: [])
        reduced.layoutIfNeeded()
        tap("roll", in: reduced)
        let still = die(in: reduced)
        precondition(abs(still.alpha - 0.6) < 0.01 && CATransform3DIsIdentity(still.layer.transform),
                     "reduced pose: alpha \(still.alpha)")
        reduced.stepSequences()
        precondition(label("stage", in: reduced) == "done" && reducedSent.count == 1 && reducedSent[0].0 == "rolled",
                     "reduced completions: stage \(String(describing: label("stage", in: reduced))), sent \(reducedSent)")
        precondition(!reduced.sequencesRunning, "reduced sequence still runs")

        // A control that hides itself leaves its slot empty: the unkeyed
        // button after it keeps its own UIButton, so the pressed button's
        // view and focus are never rebound to the sibling's action.
        let hiding = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 390, height: 400))
        var hidingSent: [String] = []
        hiding.onAction = { name, _ in hidingSent.append(name) }
        hiding.reconcile(node(#"{"kind":"vstack","id":"root","localState":{"tip":{"type":"bool","bool":true}},"children":[{"kind":"button","label":"Hide tip","localMutation":{"key":"tip","op":"toggle"},"bindings":{"visible":{"key":"tip","op":"truthy"}}},{"kind":"button","label":"Delete account","action":"delete"}]}"#), components: [])
        hiding.layoutIfNeeded()
        func button(_ title: String) -> UIButton? {
            all(hiding).compactMap { $0 as? UIButton }.first { $0.title(for: .normal) == title }
        }
        guard let hideTip = button("Hide tip"), let deleteAccount = button("Delete account") else { fatalError("no hide-tip buttons") }
        hideTip.sendActions(for: .primaryActionTriggered)
        precondition(button("Hide tip") == nil, "the tip must hide itself")
        precondition(button("Delete account") === deleteAccount, "Delete account took over the hidden button's view")
        precondition(hideTip.title(for: .normal) == "Hide tip" && !all(hiding).contains { $0 === hideTip },
                     "the hidden button was rebound: \(String(describing: hideTip.title(for: .normal)))")
        precondition(hidingSent.isEmpty, "a local-only button sent \(hidingSent)")
        hiding.dispose()

        // A keyed sibling Go removes, then inserts, before an unkeyed text
        // input leaves the input its view and typed text. The tree starts
        // plain, so the first tree with local state adopts the views by index.
        func form(_ banner: String?, local: Bool = true) -> MobileViewNode {
            let state = local ? #""localState":{"n":{"type":"number"}},"# : ""
            let first = banner.map { #"{"kind":"text","id":"\#($0)","text":"\#($0)"},"# } ?? ""
            return node(#"{"kind":"vstack","id":"root",\#(state)"children":[\#(first){"kind":"text-input","label":"Name","value":"Ada","action":"save"},{"kind":"button","label":"Save","action":"save"}]}"#)
        }
        let formHost = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 390, height: 400))
        formHost.reconcile(form("banner", local: false), components: [])
        formHost.layoutIfNeeded()
        func nameInput() -> MobileViewTextInput? { all(formHost).compactMap { $0 as? MobileViewTextInput }.first }
        func saveButton() -> UIButton? { all(formHost).compactMap { $0 as? UIButton }.first { $0.title(for: .normal) == "Save" } }
        guard let input = nameInput(), let inputField = input.field, let saveView = saveButton() else { fatalError("no form views") }
        inputField.text = "Ada Lovelace"
        input.textChanged()
        formHost.reconcile(form("banner"), components: [])
        precondition(nameInput() === input && inputField.text == "Ada Lovelace", "the first local tree did not adopt the input")
        for (step, formTree) in [("removed", form(nil)), ("inserted", form("error"))] {
            formHost.reconcile(formTree, components: [])
            formHost.layoutIfNeeded()
            precondition(nameInput() === input, "the input lost its view when a keyed sibling was \(step)")
            precondition(inputField.text == "Ada Lovelace", "the input lost typed text when a keyed sibling was \(step): \(String(describing: inputField.text))")
            precondition(saveButton() === saveView, "Save lost its view when a keyed sibling was \(step)")
        }
        formHost.dispose()

        // Pose math and number text match Go.
        precondition(mobileLocalNumberText(0.1 + 0.2) == "0.30000000000000004" && mobileLocalNumberText(1e21) == "1000000000000000000000" &&
                     mobileLocalNumberText(-2.5e-7) == "-0.00000025" && mobileLocalNumberText(7) == "7", "number text")
        let spin = MobileSeq.pose([MobileViewAnimationStep(kind: "spin", durationMs: 100)], at: 0.05)
        precondition(abs(spin.pose.rot - 180) < 0.001 && spin.done == 0, "half a spin = \(spin)")
        print("view local checks passed")
    }
}
`)
}
