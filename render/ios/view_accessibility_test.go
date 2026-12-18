package ios

import (
	"strings"
	"testing"
)

// TestUIKitViewAccessibilityContracts mounts a view/v1 tree in real UIKit
// (Mac Catalyst) and checks what VoiceOver would be offered: elements,
// labels, traits, custom actions and the actions they dispatch. It does not
// run VoiceOver itself.
func TestUIKitViewAccessibilityContracts(t *testing.T) {
	t.Parallel()
	runUIKitCatalystChecks(t, `
import UIKit

@main
enum ViewAccessibilityChecks {
    static let tree = #"""
    {"kind":"vstack","children":[
      {"id":"card","kind":"vstack","style":{},"gestures":{"onTap":{"action":"open"},"onHold":{"action":"peek"}},"children":[
        {"kind":"text","text":"Title"},{"kind":"text","text":"Subtitle"},{"id":"glyph","kind":"vector","pathData":"M0 0 L10 10"}]},
      {"id":"row","kind":"hstack","style":{},"gestures":{"onTap":{"action":"open"}},"children":[
        {"kind":"text","text":"Row"},{"id":"delete","kind":"button","label":"Delete","action":"remove"}]},
      {"id":"off","kind":"box","disabled":true,"checked":true,"gestures":{"onTap":{"action":"open"}},"children":[{"kind":"text","text":"Off"}]},
      {"id":"chip","kind":"box","gestures":{"draggable":{"payload":"tea","multiTouchRemove":true,"excludeTargetId":"tray"}},"children":[{"kind":"text","text":"Tea"}]},
      {"id":"seat_1","kind":"box","gestures":{"onTap":{"action":"open"},"dropTarget":{"action":"place","values":{"table":"4"},"banner":"Seat 1"}},"children":[{"kind":"text","text":"Seat one"}]},
      {"id":"seat_2","kind":"box","gestures":{"dropTarget":{"action":"place"}},"children":[{"kind":"text","text":"Window seat"}]},
      {"id":"tray","kind":"box","gestures":{"dropTarget":{"action":"place","banner":"Tray"}},"children":[{"kind":"text","text":"Tray"}]},
      {"id":"locked","kind":"box","disabled":true,"gestures":{"dropTarget":{"action":"place","banner":"Locked"}},"children":[{"kind":"text","text":"Locked"}]},
      {"id":"drawer","kind":"box","gestures":{"motion":{"axis":"x","minX":0,"maxX":120,"snapPoints":[{"id":"closed","x":0},{"id":"half-open","x":120}],"onSnap":{"action":"snapped"}}},"children":[{"kind":"text","text":"Drawer"}]},
      {"id":"pressable","kind":"box","gestures":{"motion":{"axis":"press"}},"children":[{"kind":"text","text":"Press"}]},
      {"id":"gear","kind":"button","icon":"gear","action":"settings","accessibilityLabel":"Settings","style":{}},
      {"id":"spinner","kind":"box","style":{},"animation":{"kind":"spin","repeatCount":-1},"children":[{"kind":"text","text":"Loading"}]}
    ]}
    """#

    static func node(_ json: String) -> MobileViewNode {
        try! JSONDecoder().decode(MobileViewNode.self, from: Data(json.utf8))
    }

    static func find(_ id: String, in view: UIView) -> UIView {
        func search(_ view: UIView) -> UIView? {
            if view.accessibilityIdentifier == id { return view }
            for sub in view.subviews { if let hit = search(sub) { return hit } }
            return nil
        }
        guard let hit = search(view) else { fatalError("no view \(id)") }
        return hit
    }

    static func descendants(_ view: UIView) -> [UIView] {
        view.subviews + view.subviews.flatMap(descendants)
    }

    static func names(_ object: NSObject) -> [String] {
        (object.accessibilityCustomActions ?? []).map(\.name)
    }

    static func perform(_ object: NSObject, _ name: String) -> Bool {
        guard let action = object.accessibilityCustomActions?.first(where: { $0.name == name }),
              let handler = action.actionHandler else { fatalError("no action \(name) on \(object)") }
        return handler(action)
    }

    static func main() {
        let host = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 390, height: 1400))
        var reduced = true
        host.reducesMotion = { reduced }
        var sent: [(String, [String: String])] = []
        host.onAction = { sent.append(($0, $1)) }
        host.reconcile(node(tree), components: [])
        host.layoutIfNeeded()

        // One element for an actionable node with text children; decoration is hidden.
        let card = find("card", in: host)
        precondition(card.isAccessibilityElement && card.accessibilityTraits.contains(.button), "tap card must be one button element")
        precondition(card.accessibilityLabel == "Title, Subtitle", "card label = \(card.accessibilityLabel ?? "nil")")
        precondition(names(card) == ["Hold"], "card actions = \(names(card))")
        let glyph = find("glyph", in: host)
        precondition(!glyph.isAccessibilityElement && glyph.accessibilityElementsHidden, "unlabeled vector must be hidden")
        precondition(card.accessibilityActivate() && sent.last?.0 == "open", "activating the card must send its tap")
        precondition(perform(card, "Hold") && sent.last?.0 == "peek", "Hold action must send the hold")

        // Nested controls stay reachable: a proxy carries the row's tap, then the button.
        let row = find("row", in: host)
        let delete = find("delete", in: host)
        precondition(!row.isAccessibilityElement, "row with a nested button must stay a container")
        guard let elements = row.accessibilityElements, elements.count == 2,
              let proxy = elements[0] as? UIAccessibilityElement else { fatalError("row elements = \(String(describing: row.accessibilityElements))") }
        precondition(elements[1] as AnyObject === delete, "nested button must follow the row proxy")
        precondition(proxy.accessibilityLabel == "Row", "proxy must read only static text, got \(proxy.accessibilityLabel ?? "nil")")
        precondition(proxy.accessibilityTraits.contains(.button) && proxy.accessibilityIdentifier == "row", "proxy traits and id")
        let before = sent.count
        precondition(proxy.accessibilityActivate() && sent.count == before + 1 && sent.last?.0 == "open", "proxy must send the row tap")

        // Disabled and checked state.
        let off = find("off", in: host)
        precondition(off.accessibilityTraits.contains(.notEnabled) && off.accessibilityTraits.contains(.selected), "disabled checked traits")
        let quiet = sent.count
        precondition(!off.accessibilityActivate() && sent.count == quiet, "a disabled node must not send its tap")

        // The native button owns its disabled state. A retained VoiceOver
        // custom action must also refuse activation after it is disabled.
        let swipeHost = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 390, height: 200))
        swipeHost.onAction = { sent.append(($0, $1)) }
        let swipeJSON = #"""
        {"kind":"button","id":"swipe-button","label":"Browse","disabled":false,
         "action":"open","gestures":{"onSwipe":{"direction":"right","action":"next","values":{"page":"2"}}}}
        """#
        func swipeActions(_ wrapper: UIView) -> [UIAccessibilityCustomAction] {
            let elements = wrapper.accessibilityElements?.compactMap { $0 as? NSObject } ?? []
            return ([wrapper as NSObject] + elements).flatMap { $0.accessibilityCustomActions ?? [] }
        }
        swipeHost.reconcile(node(swipeJSON), components: [])
        swipeHost.layoutIfNeeded()
        let swipeWrapper = find("swipe-button", in: swipeHost)
        guard let swipe = swipeActions(swipeWrapper).first(where: { $0.name == "Swipe: next" }),
              let handler = swipe.actionHandler else { fatalError("enabled button has no swipe action") }
        precondition(handler(swipe) && sent.last?.0 == "next" && sent.last?.1 == ["page": "2"], "enabled swipe must send its action")
        let beforeDisabledSwipe = sent.count
        let disabledSwipe = swipeJSON.replacingOccurrences(of: #""disabled":false"#, with: #""disabled":true"#)
        swipeHost.reconcile(node(disabledSwipe), components: [])
        let disabledWrapper = find("swipe-button", in: swipeHost)
        precondition(disabledWrapper === swipeWrapper, "disabling must keep the mounted button")
        precondition(!swipeActions(disabledWrapper).contains(where: { $0.name == "Swipe: next" }), "disabled button still exposes swipe")
        precondition(!handler(swipe) && sent.count == beforeDisabledSwipe, "the retained swipe action fired after the button was disabled")

        // Drag and drop without a finger path.
        let chip = find("chip", in: host)
        precondition(chip.isAccessibilityElement && chip.accessibilityLabel == "Tea", "drag source must be an element")
        precondition(names(chip) == ["Drop on Seat 1", "Remove from Seat 1", "Drop on Window seat", "Remove from Window seat"],
                     "drag actions = \(names(chip))")
        precondition(perform(chip, "Drop on Seat 1"), "drop action failed")
        precondition(sent.last!.0 == "place" && sent.last!.1 == ["table": "4", "dragPayload": "tea", "dropTarget": "seat_1", "count": "1", "remove": "false"],
                     "drop values = \(sent.last!.1)")
        precondition(perform(chip, "Remove from Window seat"), "remove action failed")
        precondition(sent.last!.1 == ["dragPayload": "tea", "dropTarget": "seat_2", "count": "-1", "remove": "true"], "remove values = \(sent.last!.1)")

        // Drop feedback never reaches VoiceOver, even while visible.
        let seat = find("seat_1", in: host)
        let feedback = descendants(seat).filter { $0.accessibilityElementsHidden }
        precondition(feedback.count >= 2, "drop highlight and banner must be hidden from VoiceOver")
        for case let banner as UILabel in feedback { banner.text = "  Seat 1  "; banner.alpha = 1 }
        precondition(seat.accessibilityLabel == "Seat one", "drop banner leaked into label: \(seat.accessibilityLabel ?? "nil")")
        precondition(names(seat).isEmpty && !find("seat_2", in: host).isAccessibilityElement, "drop targets carry no actions of their own")

        // Snap points as actions.
        let drawer = find("drawer", in: host)
        precondition(names(drawer) == ["Move to closed", "Move to half open"], "snap actions = \(names(drawer))")
        precondition(perform(drawer, "Move to half open"), "snap action failed")
        precondition(sent.last!.0 == "snapped" && sent.last!.1 == ["snapId": "half-open", "x": "120", "y": "0"], "snap values = \(sent.last!.1)")
        precondition(abs(drawer.transform.tx - 120) < 0.5, "Reduce Motion snap must land at once, tx = \(drawer.transform.tx)")
        let pressable = find("pressable", in: host)
        precondition(!pressable.isAccessibilityElement && names(pressable).isEmpty, "press motion alone is not actionable")

        // A styled button's label reaches the control VoiceOver focuses.
        let gear = descendants(find("gear", in: host)).compactMap { $0 as? UIButton }.first
        precondition(gear?.accessibilityLabel == "Settings", "styled icon button label = \(gear?.accessibilityLabel ?? "nil")")

        // Repeating animations follow the Reduce Motion setting as it changes.
        let spinner = find("spinner", in: host)
        precondition(spinner.layer.animation(forKey: "gofastr.view.spin") == nil, "spin must not run under Reduce Motion")
        reduced = false
        host.reduceMotionStatusDidChange()
        precondition(spinner.layer.animation(forKey: "gofastr.view.spin") != nil, "spin must resume when Reduce Motion turns off")
        reduced = true
        host.reduceMotionStatusDidChange()
        precondition(spinner.layer.animation(forKey: "gofastr.view.spin") == nil, "spin must stop when Reduce Motion turns on")

        // Labels follow text changes and explicit labels come and go.
        host.reconcile(node(tree.replacingOccurrences(of: #""text":"Title""#, with: #""text":"Renamed""#)), components: [])
        precondition(find("card", in: host).accessibilityLabel == "Renamed, Subtitle", "derived label must follow text")
        host.reconcile(node(tree.replacingOccurrences(of: #""id":"card","kind":"vstack","#, with: #""id":"card","kind":"vstack","accessibilityLabel":"Card","#)), components: [])
        precondition(find("card", in: host).accessibilityLabel == "Card", "explicit label must win")
        host.reconcile(node(tree), components: [])
        precondition(find("card", in: host).accessibilityLabel == "Title, Subtitle", "removed explicit label must fall back to text")
        precondition(names(find("chip", in: host)).count == 4, "actions must survive reconcile")

        // A draggable wrapper containing a button with an ease-out entrance stays a
        // container while the button starts transparent, and exposes the button as
        // soon as its alpha rises without needing another reconciliation.
        let animHost = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 390, height: 300))
        animHost.reducesMotion = { false }
        let animJSON = #"""
        {"id":"drag_wrap","kind":"hstack","gestures":{"draggable":{"payload":"card"}},"children":[
          {"kind":"text","text":"Item"},
          {"id":"reveal_btn","kind":"button","label":"Inspect","action":"inspect","animation":{"kind":"ease-out","durationMs":200}}
        ]}
        """#
        animHost.reconcile(node(animJSON), components: [])
        animHost.layoutIfNeeded()
        let dragWrap = find("drag_wrap", in: animHost)
        let revealBtn = find("reveal_btn", in: animHost)
        precondition(!dragWrap.isAccessibilityElement, "draggable wrapper with animated child button must stay a container")
        precondition(revealBtn.alpha < 0.01, "ease-out button should start transparent before animation completes")
        precondition((dragWrap.accessibilityElements?.count ?? 0) == 1, "transparent animated button must wait until visible")
        revealBtn.alpha = 1
        guard let revealed = dragWrap.accessibilityElements, revealed.count == 2 else {
            fatalError("animated button must appear once visible without re-reconcile: \(String(describing: dragWrap.accessibilityElements))")
        }
        precondition(revealed[1] as AnyObject === revealBtn, "revealed button must follow the wrapper proxy")

        // Multi-tap gesture enables multi-touch, exposes a VoiceOver custom action,
        // and respects disabled state.
        let mtHost = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 390, height: 300))
        var mtSent: [(String, [String: String])] = []
        mtHost.onAction = { a, v in mtSent.append((a, v)) }
        let mtJSON = #"""
        {"kind":"vstack","children":[
          {"id":"mt_custom","kind":"box","gestures":{
            "onTap":{"action":"inc","values":{"delta":"1"}},
            "onMultiTap":{"action":"dec","values":{"delta":"-1"},"touches":2,"accessibilityLabel":"Decrease by 1"}
          },"children":[{"kind":"text","text":"Counter"}]},
          {"id":"mt_default","kind":"box","gestures":{
            "onTap":{"action":"inc"},
            "onMultiTap":{"action":"dec3","touches":3}
          },"children":[{"kind":"text","text":"Three"}]},
          {"id":"mt_disabled","kind":"box","disabled":true,"gestures":{
            "onTap":{"action":"inc"},
            "onMultiTap":{"action":"dec","touches":2,"accessibilityLabel":"Decrease disabled"}
          },"children":[{"kind":"text","text":"Locked"}]}
        ]}
        """#
        mtHost.reconcile(node(mtJSON), components: [])
        let mtCustom = find("mt_custom", in: mtHost)
        precondition(mtCustom.isMultipleTouchEnabled, "onMultiTap must enable multi-touch on the wrapper")
        precondition(names(mtCustom) == ["Decrease by 1"], "custom multi-tap label mismatch: \(names(mtCustom))")
        let mtCustomAction = mtCustom.accessibilityCustomActions?.first
        precondition(mtCustomAction?.actionHandler?(mtCustomAction!) == true, "custom multi-tap VoiceOver action did not fire")
        precondition(mtSent.count == 1 && mtSent[0].0 == "dec" && mtSent[0].1["delta"] == "-1", "multi-tap VoiceOver action payload mismatch: \(mtSent)")
        let mtDefault = find("mt_default", in: mtHost)
        precondition(names(mtDefault) == ["3-finger tap"], "default multi-tap label mismatch: \(names(mtDefault))")
        let mtDisabled = find("mt_disabled", in: mtHost)
        precondition(names(mtDisabled).isEmpty, "disabled onMultiTap must not expose VoiceOver custom actions")
        print("PASS: view/v1 accessibility")
    }
}
`)
}

// TestUIKitViewAccessibilitySourceContracts pins the Reduce Motion and
// decoration rules that the executable check cannot drive with touches.
func TestUIKitViewAccessibilitySourceContracts(t *testing.T) {
	source := readSource(t, Sources, "GofastrViewTree.swift")
	if got := strings.Count(source, "UIAccessibility.isReduceMotionEnabled"); got != 1 {
		t.Errorf("Reduce Motion must be read only through reducesMotion, found %d direct reads", got)
	}
	requireTokens(t, source, "view tree accessibility contract",
		"UIAccessibility.reduceMotionStatusDidChangeNotification",
		"flash.accessibilityElementsHidden = true",
		"hl.accessibilityElementsHidden = true",
		"banner.accessibilityElementsHidden = true",
		"dragPuck.accessibilityElementsHidden = true",
		"dragSnapshotView.accessibilityElementsHidden = true",
		"if actionsDisabled { return }",
		"let dur = reducesMotion() ? 0.0",
		"animateMotion(0.22, damping: 0.68",
	)
	requireTokens(t, source, "swipe accessibility must respect the mounted control's disabled state",
		"if node.disabled != true, let swipe = node.gestures?.onSwipe {",
		"guard let self, self.active, let m, m.node.disabled != true,",
		"m.node.gestures?.onSwipe == swipe else { return false }",
	)
	requireTokens(t, strings.Join(strings.Fields(source), " "), "view tree Reduce Motion paths",
		"m.motionPressActive = pressed let dur = self.reducesMotion() ? 0.0",
		"if !reducesMotion() { dragPuck.transform = CGAffineTransform(scaleX: 1.30, y: 1.30)",
		"completion: ((Bool) -> Void)? = nil) { if reducesMotion() { changes() completion?(true)",
	)
}
