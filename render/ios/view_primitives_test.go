package ios

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// TestUIKitViewPrimitivePatchRoundTrip decodes Go-built image, text input,
// slider, picker, grid and overlay trees in the Swift wire model and checks
// that the set-image, set-value, set-slider, set-picker and set-open ops
// DiffView sends turn the old tree into the new one.
func TestUIKitViewPrimitivePatchRoundTrip(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("Swift host checks require macOS")
	}
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("swiftc unavailable")
	}
	options := []nativeui.ViewPickerOption{{Value: "s", Label: "Small"}, {Value: "m", Label: "Medium"}}
	build := func(after bool) nativeui.View {
		image := nativeui.ImageNode("asset:cover", "cover", "Cover").WithID("cover").
			WithStyle(nativeui.ViewStyle{AspectRatio: 1.5, WidthFraction: 0.5, ClipShape: "circle"})
		input := nativeui.TextInputNode("Name", "Ada", "Your name", "save", map[string]string{"form": "a"}).WithID("name")
		slider := nativeui.SliderNode("Volume", 0.25, 0, 1, 0.05, "volume", nil).WithID("volume")
		picker := nativeui.PickerNode("Size", options, "s", "", "size", nil).WithID("size")
		overlay := nativeui.OverlayNode(false, "center", "", nativeui.TextNode("Hello", nil)).WithID("dialog")
		if after {
			image.ImageSource = "https://example.com/cover.png"
			image.ContentMode = "contain"
			image.PlaceholderHex = "#336699"
			input.Value = "Grace"
			input.Placeholder = "Full name"
			input.Secure = true
			input.Keyboard = "email"
			input.MaxLength = 40
			input.ChangeAction = "draft"
			slider.SliderValue = 7
			slider.Min = -10
			slider.Max = 10
			slider.Step = 0.5
			picker.Options = append(options, nativeui.ViewPickerOption{Value: "l", Label: "Large"})
			picker.Selected = "l"
			overlay.Open = true
			overlay.BackdropHex = "#00000080"
			overlay.DismissAction = "close"
		}
		return nativeui.VStack(8, image, input, slider, picker,
			nativeui.GridNode(2, 8, nativeui.TextNode("A", nil), nativeui.TextNode("B", nil)).WithID("grid"),
			overlay).WithID("root")
	}
	before, after := build(false), build(true)
	patch, ok := nativeui.DiffView(&before, &after)
	if !ok || patch == nil {
		t.Fatal("expected a patch from DiffView")
	}
	ops := map[string]bool{}
	for _, op := range patch.Ops {
		ops[op.Op] = true
	}
	for _, want := range []string{"set-image", "set-value", "set-slider", "set-picker", "set-open"} {
		if !ops[want] {
			t.Fatalf("DiffView sent no %s op: %+v", want, patch.Ops)
		}
	}
	payload, err := json.Marshal(struct {
		Before nativeui.View       `json:"before"`
		After  nativeui.View       `json:"after"`
		Patch  *nativeui.ViewPatch `json:"patch"`
	}{Before: before, After: after, Patch: patch})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	wirePath := filepath.Join(dir, "patch.json")
	if err := os.WriteFile(wirePath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	components := swiftSources(t, dir, Sources, "GofastrComponents.swift")
	driver := `import Foundation

struct Fixture: Decodable {
    let before: MobileViewNode
    let after: MobileViewNode
    let patch: MobileViewPatch
}

func check(_ ok: Bool, _ message: String) {
    if !ok { fputs(message + "\n", stderr); exit(1) }
}

let raw = try Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1]))
let fx = try JSONDecoder().decode(Fixture.self, from: raw)
let kids = fx.after.children ?? []
check(kids.count == 6, "after children = \(kids.count)")
let image = kids[0], input = kids[1], slider = kids[2], picker = kids[3], grid = kids[4], overlay = kids[5]
check(image.kind == "image" && image.imageSource == "https://example.com/cover.png" && image.contentMode == "contain" &&
      image.placeholderHex == "#336699", "image decode")
check(image.style?.aspectRatio == 1.5 && image.style?.widthFraction == 0.5 && image.style?.clipShape == "circle", "style decode")
check(input.kind == "text-input" && input.value == "Grace" && input.placeholder == "Full name" && input.secure == true &&
      input.keyboard == "email" && input.maxLength == 40 && input.changeAction == "draft", "text input decode")
check(slider.sliderValue == 7 && slider.min == -10 && slider.max == 10 && slider.step == 0.5, "slider decode")
check(picker.options?.map(\.value) == ["s", "m", "l"] && picker.selected == "l", "picker decode")
check(grid.kind == "grid" && grid.columns == 2 && grid.children?.count == 2, "grid decode")
check(overlay.open == true && overlay.overlayStyle == "center" && overlay.backdropHex == "#00000080" &&
      overlay.dismissAction == "close", "overlay decode")
guard let applied = fx.before.applying(fx.patch) else { check(false, "applying patch returned nil"); exit(1) }
check(applied == fx.after, "patched tree mismatch:\nACTUAL: \(applied)\nEXPECT: \(fx.after)")

// The reverse patch clears the optional fields again.
var back = fx.patch.ops.map { $0 }
for i in back.indices where back[i].op == "set-open" { back[i].open = false; back[i].backdropHex = nil; back[i].dismissAction = nil }
let closed = applied.applying(MobileViewPatch(ops: back.filter { $0.op == "set-open" }))
check(closed?.children?[5].open == nil && closed?.children?[5].dismissAction == nil, "set-open false must clear open")
var invalid = back.filter { $0.op == "set-open" }
invalid[0].open = nil
check(applied.applying(MobileViewPatch(ops: invalid)) == nil, "set-open without open must be rejected")
print("PASS: view/v1 primitive patches")
`
	driverPath := filepath.Join(dir, "main.swift")
	if err := os.WriteFile(driverPath, []byte(driver), 0o600); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(dir, "primitivepatch")
	if out, err := exec.Command(swiftc, "-module-cache-path", filepath.Join(dir, "module-cache"), "-o", binPath, components[0], driverPath).CombinedOutput(); err != nil {
		t.Fatalf("swiftc compile failed: %v\n%s", err, out)
	}
	out, err := exec.Command(binPath, wirePath).CombinedOutput()
	if err != nil {
		t.Fatalf("primitive patch check failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "PASS: view/v1 primitive patches") {
		t.Fatalf("unexpected output: %s", out)
	}
}

// TestUIKitViewPrimitiveControls mounts every new view/v1 primitive in the
// real UIKit host under Mac Catalyst and drives it: values reach actions,
// patches update controls in place, grids place their children, overlays
// open, trap VoiceOver and dismiss, and the new style properties size and
// clip their nodes.
//
// It also checks the bounds on untrusted input: images by bytes and by the
// header's pixel size before decoding, HTTPS downloads as they stream, and
// text inputs by nativeui's shared fitting cases.
func TestUIKitViewPrimitiveControls(t *testing.T) {
	t.Parallel()
	images := uikitImageFixtures(t)
	program := strings.NewReplacer("// TEXT-FIT-CASES", swiftTextFitCases(t), "IMAGE-DIR", images).Replace(`
import UIKit

@main
enum ViewPrimitiveChecks {
    // A 2x1 PNG: one opaque black pixel, one clear pixel.
    static let png = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAIAAAABCAYAAAD0In+KAAAAD0lEQVR4nGNgYGD4D8QMAAUEAQCwBUiSAAAAAElFTkSuQmCC"

    static func tree(open: Bool = false, value: String = "Ada") -> String {
        """
        {"kind":"vstack","align":"leading","children":[
          {"id":"photo","kind":"image","imageSource":"\(png)","contentMode":"cover","accessibilityLabel":"Profile photo",
           "style":{"width":120,"aspectRatio":2,"clipShape":"circle"}},
          {"id":"deco","kind":"image","imageSource":"\(png)"},
          {"id":"name","kind":"text-input","label":"Name","value":"\(value)","placeholder":"Your name","action":"save",
           "changeAction":"draft","maxLength":5,"keyboard":"email","values":{"form":"a"}},
          {"id":"pin","kind":"text-input","label":"PIN","secure":true,"action":"unlock"},
          {"id":"notes","kind":"text-input","label":"Notes","multiline":true,"placeholder":"Notes"},
          {"id":"volume","kind":"slider","label":"Volume","sliderValue":0.5,"min":0,"max":1,"step":0.25,"action":"volume"},
          {"id":"size","kind":"picker","label":"Size","options":[{"value":"s","label":"Small"},{"value":"m","label":"Medium"},{"value":"l","label":"Large"}],
           "selected":"m","action":"size"},
          {"id":"sort","kind":"picker","label":"Sort","pickerStyle":"menu","options":[{"value":"new","label":"Newest"},{"value":"old","label":"Oldest"}],
           "selected":"old","action":"sort"},
          {"id":"half","kind":"box","style":{"widthFraction":0.5,"background":{"solidHex":"#336699"}},"children":[{"kind":"text","text":"Half"}]},
          {"id":"grid","kind":"grid","columns":3,"spacing":10,"columnSpacing":6,"children":[
            {"id":"g1","kind":"text","text":"1"},{"id":"g2","kind":"text","text":"2"},{"id":"g3","kind":"text","text":"3"},
            {"id":"g4","kind":"text","text":"4"},{"id":"g5","kind":"text","text":"5"}]},
          {"id":"auto","kind":"grid","minItemWidth":100,"spacing":4,"children":[
            {"kind":"text","text":"a"},{"kind":"text","text":"b"},{"kind":"text","text":"c"},{"kind":"text","text":"d"}]},
          {"id":"sheet","kind":"overlay","open":\(open),"dismissAction":"close","values":{"from":"sheet"},"children":[
            {"id":"sheet-title","kind":"text","text":"Edit"},
            {"id":"sheet-ok","kind":"button","label":"Done","action":"done"}]}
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

    static func find<T: UIView>(_ id: String, _ type: T.Type, in view: UIView) -> T {
        guard let hit = all(view).first(where: { $0.accessibilityIdentifier == id && $0 is T }) as? T else {
            fatalError("no \(T.self) \(id)")
        }
        return hit
    }

    static func settle(_ seconds: TimeInterval) {
        RunLoop.main.run(until: Date().addingTimeInterval(seconds))
    }

    static func checkDrawOverlay() {
        let host = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 200, height: 200))
        var actions: [[String: String]] = []
        host.onAction = { action, values in
            precondition(action == "draw")
            actions.append(values)
        }
        func drawTree(disabled: Bool = false) -> MobileViewNode {
            node("""
            {"id":"ink","kind":"box","disabled":\(disabled),"style":{"width":200,"height":200},
             "gestures":{"onDraw":{"action":"draw","commitDelayMs":100,"values":{"source":"ink"}}}}
            """)
        }
        func stroke(_ overlay: MobileDrawOverlayView, y: CGFloat, end: CGFloat = 150) {
            overlay.beginStroke(at: CGPoint(x: 50, y: y))
            overlay.appendStrokePoint(CGPoint(x: (50 + end) / 2, y: y))
            overlay.endStroke(at: CGPoint(x: end, y: y))
        }
        host.reconcile(drawTree(), components: [])
        host.layoutIfNeeded()
        guard let overlay = all(host).compactMap({ $0 as? MobileDrawOverlayView }).first else {
            fatalError("draw overlay was not mounted")
        }
        precondition(overlay.isUserInteractionEnabled)
        precondition(overlay.isMultipleTouchEnabled, "draw overlay must accept multi-finger strokes")
        overlay.bounds = CGRect(x: 0, y: 0, width: 200, height: 200)
        // Simultaneous two-finger drawing must wait until both fingers lift and emit both strokes.
        let fingerA = NSObject()
        let fingerB = NSObject()
        overlay.beginStroke(at: CGPoint(x: 40, y: 40), key: ObjectIdentifier(fingerA))
        overlay.beginStroke(at: CGPoint(x: 160, y: 40), key: ObjectIdentifier(fingerB))
        overlay.appendStrokePoint(CGPoint(x: 40, y: 140), key: ObjectIdentifier(fingerA))
        overlay.appendStrokePoint(CGPoint(x: 160, y: 140), key: ObjectIdentifier(fingerB))
        overlay.endStroke(at: CGPoint(x: 40, y: 160), key: ObjectIdentifier(fingerA))
        settle(0.2)
        precondition(actions.isEmpty, "draw committed while a second finger was still active")
        overlay.endStroke(at: CGPoint(x: 160, y: 160), key: ObjectIdentifier(fingerB))
        settle(0.2)
        precondition(actions.count == 1, "two-finger simultaneous draw did not commit once both lifted")
        let dualData = Data((actions[0]["strokes"] ?? "").utf8)
        let dualStrokes = try! JSONDecoder().decode([[[Int]]].self, from: dualData)
        precondition(dualStrokes == [[[200, 200], [200, 700], [200, 800]],
                                    [[800, 200], [800, 700], [800, 800]]],
                     "drawing must preserve per-finger points in lift order")
        actions.removeAll()
        for y in 1...9 { stroke(overlay, y: CGFloat(y * 10)) }
        precondition(actions.isEmpty, "draw committed before the quiet period")
        settle(0.2)
        precondition(actions.count == 1, "multi-stroke draw did not settle once")
        let values = actions[0]
        let data = Data((values["strokes"] ?? "").utf8)
        let strokes = try! JSONDecoder().decode([[[Int]]].self, from: data)
        precondition(strokes.count == 8 && strokes[0].first == [250, 100], "draw must keep the newest eight strokes")
        precondition(values["cx"] == "500" && values["cy"] == "275" && values["source"] == "ink")

        stroke(overlay, y: 20, end: 52)
        settle(0.2)
        precondition(actions.count == 1, "short stroke dispatched")
        overlay.beginStroke(at: CGPoint(x: 50, y: 20))
        overlay.appendStrokePoint(CGPoint(x: 150, y: 20))
        overlay.touchesCancelled([], with: nil)
        let ink = overlay.layer.sublayers?.compactMap { $0 as? CAShapeLayer } ?? []
        precondition(!ink.isEmpty && ink.allSatisfy { $0.path == nil }, "interrupted draw left a trail")
        settle(0.2)
        precondition(actions.count == 1, "interrupted stroke dispatched")

        stroke(overlay, y: 20)
        host.reconcile(drawTree(disabled: true), components: [])
        settle(0.2)
        precondition(!overlay.isUserInteractionEnabled && actions.count == 1, "disabled draw kept pending work")

        // minTouches >= 2 leaves overlay passthrough for 1-finger touches and installs a multi-finger pan recognizer.
        func twoFingerTree(width: Int) -> MobileViewNode {
            node("""
            {"id":"ink","kind":"box","style":{"width":\(width),"height":200},
             "gestures":{"onDraw":{"action":"draw","commitDelayMs":100,"minTouches":2,"values":{"source":"ink"}}}}
            """)
        }
        host.reconcile(twoFingerTree(width: 200), components: [])
        precondition(!overlay.isUserInteractionEnabled, "minTouches >= 2 overlay must stay passthrough for 1-finger touches")
        let drawPans = all(host).flatMap { $0.gestureRecognizers ?? [] }.compactMap { $0 as? MobileDrawPanRecognizer }
        precondition(drawPans.count == 1 && drawPans[0].minimumNumberOfTouches == 2, "minTouches: 2 must install a 2-finger draw pan recognizer")
        guard let drawHost = drawPans[0].view else { fatalError("draw pan has no view") }
        precondition(drawHost.isMultipleTouchEnabled && all(drawHost).allSatisfy { $0.isMultipleTouchEnabled },
                     "the draw pan host and its content must accept multiple touches")
        precondition(!drawPans[0].delaysTouchesBegan && !drawPans[0].delaysTouchesEnded,
                     "the draw pan must allow single-finger touches to reach content without delay")
        host.reconcile(twoFingerTree(width: 190), components: [])
        precondition(drawHost.isMultipleTouchEnabled && all(drawHost).allSatisfy { $0.isMultipleTouchEnabled },
                     "style patches must preserve multi-touch input")

        host.reconcile(drawTree(), components: [])
        stroke(overlay, y: 20)
        host.reconcile(node(#"{"id":"ink","kind":"box","style":{"width":200,"height":200}}"#), components: [])
        settle(0.2)
        precondition(overlay.superview == nil && actions.count == 1, "removing OnDraw kept its overlay or commit")

        host.reconcile(drawTree(), components: [])
        guard let recreated = all(host).compactMap({ $0 as? MobileDrawOverlayView }).first else {
            fatalError("draw overlay was not remounted")
        }
        recreated.bounds = CGRect(x: 0, y: 0, width: 200, height: 200)
        stroke(recreated, y: 30)
        host.dispose()
        settle(0.2)
        precondition(actions.count == 1, "disposed drawing host dispatched an action")
    }

    static func checkScrollViews() {
        let host = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 320, height: 360))
        host.reconcile(node("""
        {"id":"scroller","kind":"scroll","children":[
          {"id":"canvas","kind":"box","style":{"height":96},
           "gestures":{"onDraw":{"action":"draw"}}},
          {"id":"content","kind":"box","style":{"height":300}}]}
        """), components: [])
        host.layoutIfNeeded()
        guard let scroll = all(host).compactMap({ $0 as? MobileScrollView }).first,
              let ink = all(scroll).compactMap({ $0 as? MobileDrawOverlayView }).first else {
            fatalError("scroll view and drawing surface must mount")
        }
        scroll.layoutIfNeeded()
        precondition(!scroll.delaysContentTouches && scroll.canCancelContentTouches && scroll.isScrollEnabled,
                     "a scroll node must let a drag take over touches on controls")
        let cancellableControls: [UIControl] = [UIButton(type: .system), UISwitch(), UITextField(),
                                                UISegmentedControl(items: ["One", "Two"]), UIControl()]
        for control in cancellableControls {
            precondition(scroll.touchesShouldCancel(in: control), "drag cannot scroll over \(type(of: control))")
        }
        precondition(!scroll.touchesShouldCancel(in: UISlider()) && !scroll.touchesShouldCancel(in: ink),
                     "scrolling must preserve slider tracking and direct drawing")
        let drawingPoint = ink.convert(CGPoint(x: ink.bounds.midX, y: ink.bounds.midY), to: scroll)
        precondition(scroll.hitsDrawingSurface(at: drawingPoint),
                     "the scroll pan must yield over an interactive drawing surface")
        precondition(!scroll.hitsDrawingSurface(at: CGPoint(x: scroll.bounds.minX - 1, y: scroll.bounds.minY)),
                     "the drawing guard must only match hits on the drawing surface")
        host.dispose()

        let overlayHost = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 320, height: 360))
        overlayHost.reducesMotion = { true }
        func overlayTree(overflow: Bool) -> MobileViewNode {
            let extra = overflow ? #",{"id":"extra","kind":"box","style":{"height":600}}"# : ""
            return node("""
            {"id":"root","kind":"vstack","children":[
              {"id":"panel","kind":"overlay","overlayStyle":"center","open":true,
               "children":[{"id":"brief","kind":"box","style":{"height":72}}\(extra)]}]}
            """)
        }
        overlayHost.reconcile(overlayTree(overflow: false), components: [])
        overlayHost.layoutIfNeeded()
        guard let panelScroll = all(overlayHost).compactMap({ $0 as? MobileScrollView }).first else {
            fatalError("overlay scroll view must mount")
        }
        panelScroll.layoutIfNeeded()
        precondition(panelScroll.bounds.height > 0 && !panelScroll.isScrollEnabled,
                     "a fitting overlay must disable its outer scroll")
        precondition(!panelScroll.delaysContentTouches && panelScroll.canCancelContentTouches,
                     "the overlay scroll must let a drag take over touches on controls")
        precondition(panelScroll.superview?.superview?.layer.shadowPath != nil,
                     "the default center panel shadow must have a path")

        overlayHost.reconcile(overlayTree(overflow: true), components: [])
        overlayHost.layoutIfNeeded()
        panelScroll.layoutIfNeeded()
        precondition(panelScroll.contentSize.height > panelScroll.bounds.height && panelScroll.isScrollEnabled,
                     "adding content past the panel height must enable the retained scroll view")
        panelScroll.setContentOffset(CGPoint(x: 0, y: 50), animated: false)
        overlayHost.reconcile(overlayTree(overflow: false), components: [])
        overlayHost.layoutIfNeeded()
        panelScroll.layoutIfNeeded()
        precondition(!panelScroll.isScrollEnabled && panelScroll.contentOffset.y == -panelScroll.adjustedContentInset.top,
                     "shrinking the overlay must restore the top and disable scrolling")
        overlayHost.dispose()

        // A sheet taller than its limit scrolls; its text keeps its height.
        let sheetHost = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 320, height: 360))
        sheetHost.reducesMotion = { true }
        let rows = (0..<12).map {
            #"{"id":"row-\#($0)","kind":"vstack","children":[{"kind":"text","text":"Row \#($0)"},{"kind":"text","text":"Row detail"}]}"#
        }.joined(separator: ",")
        sheetHost.reconcile(node("""
        {"id":"root","kind":"vstack","children":[
          {"id":"menu","kind":"overlay","overlayStyle":"sheet","open":true,"children":[
            {"id":"card","kind":"vstack","spacing":10,"children":[\(rows)]}]}]}
        """), components: [])
        sheetHost.layoutIfNeeded()
        guard let sheetScroll = all(sheetHost).compactMap({ $0 as? MobileScrollView }).first else {
            fatalError("sheet scroll view must mount")
        }
        sheetScroll.layoutIfNeeded()
        let rowLabels = all(sheetScroll).compactMap { $0 as? UILabel }.filter { $0.text?.hasPrefix("Row") == true }
        precondition(rowLabels.count == 24, "sheet rows = \(rowLabels.count)")
        precondition(rowLabels.allSatisfy { $0.bounds.height >= $0.intrinsicContentSize.height - 1 },
                     "a tall sheet must not flatten its text")
        precondition(sheetScroll.contentSize.height > sheetScroll.bounds.height && sheetScroll.isScrollEnabled,
                     "a tall sheet must scroll")
        sheetHost.dispose()

        // A MaxHeight list inside a full sheet shrinks; the header and button stay in view.
        let nestedHost = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 320, height: 360))
        nestedHost.reducesMotion = { true }
        nestedHost.reconcile(node("""
        {"id":"root","kind":"vstack","children":[
          {"id":"picker","kind":"overlay","overlayStyle":"sheet","open":true,"children":[
            {"id":"head","kind":"box","style":{"height":40}},
            {"id":"options","kind":"scroll","style":{"maxHeight":280},"children":[
              {"id":"long","kind":"box","style":{"height":600}}]},
            {"id":"foot","kind":"box","style":{"height":40}}]}]}
        """), components: [])
        nestedHost.layoutIfNeeded()
        let nestedScrolls = all(nestedHost).compactMap { $0 as? MobileScrollView }
        guard let outer = nestedScrolls.first(where: { candidate in nestedScrolls.contains { $0 !== candidate && $0.isDescendant(of: candidate) } }),
              let inner = nestedScrolls.first(where: { $0 !== outer }) else {
            fatalError("the sheet and its list must both mount a scroll view")
        }
        outer.layoutIfNeeded()
        inner.layoutIfNeeded()
        precondition(outer.contentSize.height <= outer.bounds.height + 1 && !outer.isScrollEnabled,
                     "the panel must not scroll while its list can shrink: \(outer.contentSize.height) in \(outer.bounds.height)")
        precondition(inner.bounds.height > 0 && inner.bounds.height < 280 && inner.contentSize.height >= 600,
                     "the list must give up the height, got \(inner.bounds.height)")
        nestedHost.dispose()

        // A returning screen holds its overlays closed until its own read settles.
        let heldHost = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 320, height: 360))
        heldHost.reducesMotion = { true }
        let heldTree = node("""
        {"id":"root","kind":"vstack","children":[
          {"id":"held-menu","kind":"overlay","overlayStyle":"sheet","open":true,"children":[
            {"id":"held-row","kind":"box","style":{"height":40}}]}]}
        """)
        func menuShows() -> Bool {
            // The overlay's placeholder in the page has the panel's ID, so look for a row.
            var next: UIView? = find("held-row", UIView.self, in: heldHost)
            while let view = next, view !== heldHost {
                if view.isHidden { return false }
                next = view.superview
            }
            return true
        }
        heldHost.reconcile(heldTree, components: [])
        precondition(menuShows(), "an open overlay must show")
        heldHost.dispose()
        heldHost.holdsOverlays = true
        heldHost.activate(heldTree, components: [])
        precondition(!menuShows(), "a held overlay must stay closed on return")
        heldHost.holdsOverlays = false
        precondition(menuShows(), "releasing the hold must show an overlay that is still open")
        heldHost.dispose()

        // Covering a screen disposes its tree; returning restores the scroll position.
        let returnHost = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 320, height: 360))
        let returnTree = node("""
        {"id":"page","kind":"scroll","children":[{"id":"tall","kind":"box","style":{"height":900}}]}
        """)
        returnHost.reconcile(returnTree, components: [])
        returnHost.layoutIfNeeded()
        guard let before = returnHost.primaryVerticalScrollView else { fatalError("page scroll must mount") }
        before.layoutIfNeeded()
        let topOffset = before.contentOffset.y
        returnHost.dispose()
        returnHost.activate(returnTree, components: [])
        returnHost.layoutIfNeeded()
        guard let atTop = returnHost.primaryVerticalScrollView, atTop !== before else { fatalError("activate must remount the page") }
        precondition(atTop.contentOffset.y == topOffset, "a page left at the top must return to the top")
        atTop.contentOffset = CGPoint(x: 0, y: 240)
        returnHost.dispose()
        returnHost.activate(returnTree, components: [])
        returnHost.layoutIfNeeded()
        precondition(returnHost.primaryVerticalScrollView?.contentOffset.y == 240,
                     "a scrolled page must return to its place, got \(String(describing: returnHost.primaryVerticalScrollView?.contentOffset.y))")
        returnHost.dispose()
        returnHost.activate(node("""
        {"id":"page","kind":"scroll","children":[{"id":"tall","kind":"box","style":{"height":400}}]}
        """), components: [])
        returnHost.layoutIfNeeded()
        if let shorter = returnHost.primaryVerticalScrollView {
            let end = shorter.contentSize.height - shorter.bounds.height + shorter.adjustedContentInset.bottom
            precondition(end < 240 && abs(shorter.contentOffset.y - end) < 1,
                         "a page that got shorter must return at its end, got \(shorter.contentOffset.y) of \(end)")
        }
        returnHost.dispose()

        // Supply the hit for the delegate check without synthesizing UIKit touches.
        final class CanvasHitScrollView: MobileScrollView {
            let canvas = MobileDrawOverlayView(frame: .zero)

            override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
                canvas
            }
        }
        let panProbe = CanvasHitScrollView(frame: CGRect(x: 0, y: 0, width: 120, height: 120))
        panProbe.contentSize = CGSize(width: 120, height: 240)
        precondition(!panProbe.gestureRecognizerShouldBegin(panProbe.panGestureRecognizer),
                     "the scroll pan must decline touches over the canvas")

        let sizingScroll = MobileScrollView(frame: CGRect(x: 0, y: 0, width: 120, height: 120))
        sizingScroll.disableScrollWhenFitting = true
        sizingScroll.contentSize = CGSize(width: 120, height: 80)
        precondition(!sizingScroll.isScrollEnabled, "content size changes must update fit before layout")
        sizingScroll.frame.size.height = 60
        sizingScroll.setNeedsLayout()
        sizingScroll.layoutIfNeeded()
        precondition(sizingScroll.isScrollEnabled, "a smaller viewport must enable scrolling without a content size change")
    }

    /// A button reacts on its padding too, also after a patch changes it.
    static func checkButtonPadding(mirrored: Bool) {
        let host = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 320, height: 200))
        func mount(_ leading: Int, _ trailing: Int) -> UIView {
            host.reconcile(node("""
            {"kind":"vstack","align":"start","children":[
              {"id":"go","kind":"button","label":"Go","action":"go",
               "style":{"padding":{"top":8,"leading":\(leading),"bottom":8,"trailing":\(trailing)},"background":{"solidHex":"#336699"}}}]}
            """), components: [])
            for view in [host] + all(host) {
                view.semanticContentAttribute = mirrored ? .forceRightToLeft : .forceLeftToRight
                view.setNeedsLayout()
            }
            host.layoutIfNeeded()
            guard let button = all(host).compactMap({ $0 as? UIButton }).first else { fatalError("the button must mount") }
            return button
        }
        for (leading, trailing) in [(13, 13), (30, 6)] {
            let button = mount(leading, trailing)
            let (left, right) = mirrored ? (trailing, leading) : (leading, trailing)
            let drawn = button.convert(button.bounds, to: host).inset(by: UIEdgeInsets(
                top: -8, left: -CGFloat(left), bottom: -8, right: -CGFloat(right)))
            for point in [CGPoint(x: drawn.minX + 1, y: drawn.minY + 1), CGPoint(x: drawn.maxX - 1, y: drawn.maxY - 1),
                          CGPoint(x: drawn.midX, y: drawn.midY)] {
                precondition(host.hitTest(point, with: nil) === button, "a tap at \(point) in \(drawn) must reach the button")
            }
            for x in [drawn.minX - 2, drawn.maxX + 2] {
                precondition(host.hitTest(CGPoint(x: x, y: drawn.midY), with: nil) !== button, "a tap beside the button must miss it")
            }
        }
    }

    /// DragSource.HoldDelayMs swaps pan-to-drag for a long press, and
    /// ExtractFromID dims and shrinks the named node during the drag and puts
    /// back its own alpha and transform when the drag ends or is cancelled.
    static func checkDragHoldAndExtract() {
        precondition(MobileViewTreeHost.dragHoldPressDuration(nil) == nil && MobileViewTreeHost.dragHoldPressDuration(0) == nil &&
                     MobileViewTreeHost.dragHoldPressDuration(-5) == nil, "no HoldDelayMs must keep pan-to-drag")
        precondition(MobileViewTreeHost.dragHoldPressDuration(20) == 0.05 && MobileViewTreeHost.dragHoldPressDuration(50) == 0.05 &&
                     MobileViewTreeHost.dragHoldPressDuration(400) == 0.4 && MobileViewTreeHost.dragHoldPressDuration(3000) == 3 &&
                     MobileViewTreeHost.dragHoldPressDuration(5000) == 3, "HoldDelayMs must clamp to 50...3000 ms")

        let host = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 320, height: 480))
        host.reducesMotion = { true }
        var sent: [String] = []
        host.onAction = { action, _ in sent.append(action) }
        func dragTree(hold: Int?) -> MobileViewNode {
            let holdJSON = hold.map { #","holdDelayMs":\#($0)"# } ?? ""
            return node("""
            {"kind":"vstack","children":[
              {"id":"art","kind":"box","style":{"width":120,"height":120,"opacity":0.5,"background":{"solidHex":"#336699"}}},
              {"id":"held","kind":"box","style":{"width":80,"height":80},
               "gestures":{"draggable":{"payload":"tea","extractFromId":"art"\(holdJSON)}}},
              {"id":"bin","kind":"box","style":{"width":80,"height":80},"gestures":{"dropTarget":{"action":"drop"}}}]}
            """)
        }
        host.reconcile(dragTree(hold: 400), components: [])
        host.layoutIfNeeded()
        guard let held = all(host).first(where: { $0.accessibilityIdentifier == "held" }) else {
            fatalError("the drag source must mount")
        }
        guard let press = held.gestureRecognizers?.compactMap({ $0 as? MobileDragSourceHoldRecognizer }).first else {
            fatalError("HoldDelayMs must install the hold recognizer")
        }
        precondition(abs(press.minimumPressDuration - 0.4) < 1e-9, "minimumPressDuration = \(press.minimumPressDuration)")
        // Moving 14 pt before the delay fails a long press; there is no pan to start the drag instead.
        precondition(press.allowableMovement == 14 && press.cancelsTouchesInView && !press.delaysTouchesBegan,
                     "hold recognizer movement = \(press.allowableMovement)")
        precondition(!(held.gestureRecognizers ?? []).contains { $0 is UIPanGestureRecognizer },
                     "a hold-to-drag source must not also drag on pan")
        host.reconcile(dragTree(hold: nil), components: [])
        host.layoutIfNeeded()
        guard let plain = all(host).first(where: { $0.accessibilityIdentifier == "held" }) else {
            fatalError("the drag source must stay mounted")
        }
        precondition(!(plain.gestureRecognizers ?? []).contains { $0 is MobileDragSourceHoldRecognizer } &&
                     (plain.gestureRecognizers ?? []).contains { $0 is UIPanGestureRecognizer },
                     "removing HoldDelayMs must restore pan-to-drag")
        host.reconcile(dragTree(hold: 400), components: [])
        host.layoutIfNeeded()

        guard let art = all(host).first(where: { $0.accessibilityIdentifier == "art" }),
              let source = all(host).first(where: { $0.accessibilityIdentifier == "held" }) else {
            fatalError("the extracted node and drag source must mount")
        }
        let rest = CGAffineTransform(rotationAngle: 0.2)
        art.transform = rest
        precondition(abs(art.alpha - 0.5) < 0.001, "style opacity must set the wrapper alpha, got \(art.alpha)")
        func dragSource(_ json: String) -> MobileViewDragSource {
            try! JSONDecoder().decode(MobileViewDragSource.self, from: Data(json.utf8))
        }
        let src = dragSource(#"{"payload":"tea","holdDelayMs":400,"extractFromId":"art"}"#)
        let finger = CGPoint(x: 40, y: 160)
        for end in [UIGestureRecognizer.State.cancelled, .ended] {
            host.handleDragGesture(src: src, view: source, state: .began, pt: finger, touches: 1)
            precondition(abs(art.alpha - 0.13) < 0.001 && art.transform != rest,
                         "beginning the drag must dim and pull in the extracted node, alpha \(art.alpha)")
            host.handleDragGesture(src: src, view: source, state: end, pt: finger, touches: 1)
            precondition(abs(art.alpha - 0.5) < 0.001 && art.transform == rest,
                         "\(end == .ended ? "ending" : "cancelling") the drag must restore alpha 0.5 and the transform, got \(art.alpha)")
        }
        // A missing node is a no-op; SnapshotSource skips extraction on UIKit.
        for json in [#"{"payload":"tea","extractFromId":"missing"}"#, #"{"payload":"tea","extractFromId":"art","snapshotSource":true}"#] {
            let other = dragSource(json)
            host.handleDragGesture(src: other, view: source, state: .began, pt: finger, touches: 1)
            precondition(abs(art.alpha - 0.5) < 0.001 && art.transform == rest, "\(json) must not extract the node")
            host.handleDragGesture(src: other, view: source, state: .cancelled, pt: finger, touches: 1)
        }
        precondition(sent.isEmpty, "no drag above dropped: \(sent)")
        host.dispose()
    }

    static func main() {
        checkDrawOverlay()
        checkScrollViews()
        checkButtonPadding(mirrored: false)
        checkButtonPadding(mirrored: true)
        checkDragHoldAndExtract()
        let host = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 390, height: 1600))
        host.reducesMotion = { true }
        var sent: [(String, [String: String])] = []
        host.onAction = { sent.append(($0, $1)) }
        host.reconcile(node(tree()), components: [])
        host.layoutIfNeeded()
        host.layoutIfNeeded()

        // Images decode data sources at once; a label makes an image element.
        let photo = find("photo", UIImageView.self, in: host)
        precondition(photo.image?.size == CGSize(width: 2, height: 1), "data image must decode, got \(String(describing: photo.image?.size))")
        precondition(photo.contentMode == .scaleAspectFill, "cover maps to aspect fill")
        precondition(photo.isAccessibilityElement && photo.accessibilityTraits.contains(.image) && photo.accessibilityLabel == "Profile photo",
                     "labeled image must be an image element")
        let deco = find("deco", UIImageView.self, in: host)
        precondition(!deco.isAccessibilityElement && deco.accessibilityElementsHidden, "unlabeled image is decoration")

        // aspectRatio and clipShape size and round the wrapper.
        let photoBox = all(host).first { $0.accessibilityIdentifier == "photo" && !($0 is UIImageView) }!
        precondition(abs(photoBox.bounds.width - 120) < 0.5 && abs(photoBox.bounds.height - 60) < 0.5,
                     "aspectRatio 2 at width 120 must be 60 tall, got \(photoBox.bounds.size)")
        precondition(abs(photoBox.layer.cornerRadius - 30) < 0.5, "circle clip radius = \(photoBox.layer.cornerRadius)")
        let half = all(host).first { $0.accessibilityIdentifier == "half" }!
        precondition(abs(half.bounds.width - 195) < 0.5, "widthFraction 0.5 of 390 = \(half.bounds.width)")

        // A text field shows its configuration and sends Return and debounced changes.
        let name = find("name", MobileViewTextInput.self, in: host)
        guard let field = name.field else { fatalError("single-line input must be a text field") }
        precondition(field.text == "Ada" && field.placeholder == "Your name" && field.keyboardType == .emailAddress, "field config")
        precondition(field.accessibilityLabel == "Name" && field.accessibilityIdentifier == "name", "field label and id")
        precondition(name.textField(field, shouldChangeCharactersIn: NSRange(location: 3, length: 0), replacementString: "x") ,
                     "an edit within maxLength is allowed")
        precondition(!name.textField(field, shouldChangeCharactersIn: NSRange(location: 3, length: 0), replacementString: "xyz"),
                     "maxLength 5 must refuse a sixth character")
        precondition(field.text == "Adaxy", "maxLength 5 keeps what fits of a longer insertion, got \(field.text ?? "")")
        field.text = "Adam"
        name.textChanged()
        precondition(!sent.contains { $0.0 == "draft" }, "the change action waits for a pause in typing")
        settle(0.3)
        precondition(sent.last?.0 == "draft" && sent.last?.1 == ["form": "a", "value": "Adam"], "change = \(String(describing: sent.last))")
        precondition(!name.textFieldShouldReturn(field) && sent.last?.0 == "save" && sent.last?.1["value"] == "Adam", "Return must submit")

        // An unrelated reconcile keeps typed text; a new value replaces it in place.
        host.reconcile(node(tree().replacingOccurrences(of: #""text":"Edit""#, with: #""text":"Edit name""#)), components: [])
        precondition(find("name", MobileViewTextInput.self, in: host) === name && field.text == "Adam", "unchanged value keeps typed text")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-value","path":[2],"value":"Grace","placeholder":"Full name","changeAction":"draft"}]}"#), components: nil),
                     "set-value patch failed")
        precondition(find("name", MobileViewTextInput.self, in: host) === name && field.text == "Grace" && field.placeholder == "Full name",
                     "set-value must update the same field")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-value","path":[2],"value":"Grace","secure":true}]}"#), components: nil) &&
                     field.isSecureTextEntry && field.text == "Grace", "set-value can make the field secure")

        let pin = find("pin", MobileViewTextInput.self, in: host)
        precondition(pin.field?.isSecureTextEntry == true && pin.field?.textContentType == .password, "secure input")
        let notes = find("notes", MobileViewTextInput.self, in: host)
        precondition(notes.area != nil && notes.field == nil && notes.isMultiline, "multiline input must be a text view")

        // A slider snaps to its step, reports its value and moves one step for VoiceOver.
        let volume = find("volume", MobileViewSlider.self, in: host)
        precondition(volume.value == 0.5 && volume.minimumValue == 0 && volume.maximumValue == 1, "slider config")
        precondition(volume.accessibilityValue == "0.5" && volume.accessibilityLabel == "Volume", "slider accessibility")
        volume.accessibilityIncrement()
        precondition(abs(volume.value - 0.75) < 0.0001 && sent.last?.0 == "volume" && sent.last?.1 == ["value": "0.75"],
                     "increment = \(volume.value) \(String(describing: sent.last))")
        volume.accessibilityDecrement()
        precondition(sent.last?.1 == ["value": "0.5"], "decrement = \(String(describing: sent.last))")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-slider","path":[5],"sliderValue":3,"min":0,"max":10,"step":1}]}"#), components: nil) &&
                     find("volume", MobileViewSlider.self, in: host) === volume && volume.value == 3 && volume.maximumValue == 10, "set-slider")
        // Omitted sliderValue (Go zero with omitempty) must decode as 0, not min.
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-slider","path":[5],"min":-10,"max":10,"step":1}]}"#), components: nil) &&
                     volume.minimumValue == -10 && volume.maximumValue == 10 && volume.value == 0,
                     "omitted sliderValue must preserve zero, got \(volume.value)")
        precondition(mobileViewSnapSlider(0.37, min: 0, max: 1, step: 0.1) == 0.4 && mobileViewNumber(0.30000000000000004) == "0.30000000000000004" &&
                     mobileViewNumber(2) == "2", "slider number helpers")

        // A segmented picker selects its option and sends a new choice.
        let size = find("size", MobileViewPicker.self, in: host)
        guard let segments = size.segments else { fatalError("default picker must be segmented") }
        precondition(segments.numberOfSegments == 3 && segments.selectedSegmentIndex == 1, "segments config")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-picker","path":[6],"options":[{"value":"s","label":"Small"},{"value":"l","label":"Large"}],"selected":"l"}]}"#), components: nil),
                     "set-picker patch failed")
        precondition(find("size", MobileViewPicker.self, in: host) === size && segments.numberOfSegments == 2 && segments.selectedSegmentIndex == 1,
                     "set-picker must update the same control")
        let sort = find("sort", MobileViewPicker.self, in: host)
        guard let menu = sort.menuButton else { fatalError("menu picker must be a menu button") }
        precondition(menu.showsMenuAsPrimaryAction && menu.configuration?.title == "Oldest" && menu.accessibilityValue == "Oldest", "menu button")
        let items = menu.menu?.children.compactMap { $0 as? UIAction } ?? []
        precondition(items.map(\.title) == ["Newest", "Oldest"] && items[1].state == .on && items[0].state == .off, "menu items")

        // A fixed grid lays out rows of equal columns; an adaptive one fits columns.
        let grid = find("grid", MobileViewGridView.self, in: host)
        grid.layoutIfNeeded()
        let cells = ["g1", "g2", "g3", "g4", "g5"].map { id in
            all(grid).first { $0.accessibilityIdentifier == id }!.convert(CGRect(origin: .zero, size: CGSize(width: 1, height: 1)), to: grid)
        }
        let colW = (grid.bounds.width - 12) / 3
        precondition(grid.bounds.width > 0 && grid.shownColumns == 3, "grid width = \(grid.bounds.width)")
        precondition(abs(cells[1].minX - (colW + 6)) < 0.5 && cells[0].minY == cells[2].minY, "grid row one = \(cells)")
        let rowOne = all(grid).first { $0.accessibilityIdentifier == "g1" }!.bounds.height
        precondition(cells[3].minX == 0 && abs(cells[3].minY - (rowOne + 10)) < 0.5, "grid row two = \(cells[3]) after \(rowOne)")
        let auto = find("auto", MobileViewGridView.self, in: host)
        precondition(auto.columnCount(for: 390) == 3 && auto.columnCount(for: 99) == 1, "adaptive columns = \(auto.columnCount(for: 390))")

        // A closed overlay takes no room and shows nothing.
        let panel = all(host).first { $0.accessibilityIdentifier == "sheet" && !$0.isHidden }!
        let layer = panel.superview!
        precondition(layer.isHidden && layer.accessibilityViewIsModal, "closed overlay must be hidden")
        let anchor = all(host).first { $0.accessibilityIdentifier == "sheet" && $0.isHidden }!
        precondition(anchor.isHidden, "the overlay's place in the tree is a hidden anchor")
        let rootIndex = host.subviews.firstIndex { all($0).contains(anchor) }!
        precondition(host.subviews.firstIndex(of: layer)! > rootIndex, "overlay layer must sit above the root view")

        // set-open opens it in place, modal for VoiceOver, and dismissal sends the action.
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-open","path":[11],"open":true,"dismissAction":"close"}]}"#), components: nil),
                     "set-open patch failed")
        precondition(panel.superview === layer && !layer.isHidden && !layer.accessibilityElementsHidden, "set-open must show the same layer")
        precondition(layer.keyCommands?.contains { $0.input == UIKeyCommand.inputEscape } == true, "an open overlay answers Escape")
        precondition(layer.accessibilityPerformEscape() && sent.last?.0 == "close" && sent.last?.1 == ["from": "sheet"],
                     "escape = \(String(describing: sent.last))")
        let scrim = layer.subviews.first { $0 is UIControl }!
        precondition(scrim.isAccessibilityElement && scrim.accessibilityLabel == "Dismiss", "a dismissible scrim is a button")
        let doneButton = all(panel).compactMap { $0 as? UIButton }.first
        precondition(doneButton?.titleLabel?.text == "Done" || doneButton?.title(for: .normal) == "Done", "panel holds the overlay children")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-open","path":[11],"open":false}]}"#), components: nil) && layer.isHidden,
                     "closing must hide the layer at once without a window")
        precondition(layer.keyCommands == nil, "a closed overlay ignores Escape")
        host.reconcile(node(tree(open: true)), components: [])
        precondition(!layer.isHidden, "reconcile can reopen the same layer")
        // A nested open overlay inside a closed ancestor overlay must stay hidden until its ancestor opens.
        let nestedClosed = #"{"kind":"vstack","children":[{"id":"outer","kind":"overlay","overlayStyle":"sheet","children":[{"id":"inner","kind":"overlay","open":true,"overlayStyle":"center","children":[{"kind":"text","text":"Inner"}]}]}]}"#
        host.reconcile(node(nestedClosed), components: [])
        let outerLayer = all(host).first { $0.accessibilityIdentifier == "outer" && !$0.isHidden }!.superview!
        let innerLayer = all(host).first { $0.accessibilityIdentifier == "inner" && !$0.isHidden }!.superview!
        precondition(outerLayer.isHidden && innerLayer.isHidden, "nested open overlay inside closed parent must stay hidden")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-open","path":[0],"open":true}]}"#), components: nil) &&
                     !outerLayer.isHidden && !innerLayer.isHidden, "opening parent reveals nested open overlay")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-open","path":[0],"open":false}]}"#), components: nil) &&
                     outerLayer.isHidden && innerLayer.isHidden, "closing parent hides nested open overlay")
        host.reconcile(node(#"{"kind":"vstack","children":[{"kind":"text","text":"gone"}]}"#), components: [])
        precondition(layer.superview == nil, "removing the overlay removes its layer")

        // Text inputs fit typed and pasted text as Go's validation accepts it.
        func fit(_ name: String, _ existing: String, _ insert: String, _ multiline: Bool, _ maxLength: Int, _ want: String) {
            let input = MobileViewTextInput(multiline: multiline)
            input.configure(node("{\"kind\":\"text-input\",\"maxLength\":\(maxLength)}"), label: nil)
            let end = NSRange(location: (existing as NSString).length, length: 0)
            let typed = existing + (input.fitted(existing, replacing: end, with: insert) ?? insert)
            precondition(typed == want, "\(name): typed \(typed.utf8.count) bytes, want \(want.utf8.count)")
            let all = existing + insert
            let pasted = input.fitted("", replacing: NSRange(location: 0, length: 0), with: all) ?? all
            precondition(pasted == want, "\(name): pasted \(pasted.utf8.count) bytes, want \(want.utf8.count)")
        }
        // TEXT-FIT-CASES
        guard let notesArea = notes.area else { fatalError("multiline input must be a text view") }
        notesArea.text = ""
        precondition(!notes.textView(notesArea, shouldChangeTextIn: NSRange(location: 0, length: 0), replacementText: "a\u{0}b\r\nc") &&
                     notesArea.text == "ab\nc", "a text view puts in the fitted text, got \(String(describing: notesArea.text))")
        precondition(notes.textView(notesArea, shouldChangeTextIn: NSRange(location: 4, length: 0), replacementText: "d"),
                     "text that fits goes through unchanged")

        // Images are bounded by bytes and by the header's size before decoding.
        let wide = try! Data(contentsOf: URL(fileURLWithPath: "IMAGE-DIR/wide.png"))
        let huge = try! Data(contentsOf: URL(fileURLWithPath: "IMAGE-DIR/huge.png"))
        let under = try! String(contentsOfFile: "IMAGE-DIR/under.txt", encoding: .utf8)
        let over = try! String(contentsOfFile: "IMAGE-DIR/over.txt", encoding: .utf8)
        guard let shrunk = MobileViewImageLoader.decode(wide)?.cgImage else { fatalError("a 5000 px wide image must decode") }
        precondition(shrunk.width == 4096 && shrunk.height <= 50, "a wide image decodes to 4096 px, got \(shrunk.width)x\(shrunk.height)")
        precondition(MobileViewImageLoader.decode(huge) == nil, "a 20000 px side is refused before decoding")
        precondition(MobileViewImageLoader.acceptsSourceSize(width: 16384, height: 1) && MobileViewImageLoader.acceptsSourceSize(width: 4096, height: 4096) &&
                     MobileViewImageLoader.acceptsSourceSize(width: 16384, height: 1024) &&
                     !MobileViewImageLoader.acceptsSourceSize(width: 16385, height: 1) && !MobileViewImageLoader.acceptsSourceSize(width: 1, height: 16385) &&
                     !MobileViewImageLoader.acceptsSourceSize(width: 4097, height: 4096) && !MobileViewImageLoader.acceptsSourceSize(width: 16384, height: 1025) &&
                     !MobileViewImageLoader.acceptsSourceSize(width: 0, height: 1),
                     "source size bounds")
        precondition(MobileViewImageLoader.shared.immediate(under) != nil, "a data image within Go's limit decodes")
        precondition(MobileViewImageLoader.shared.immediate(over) == nil, "a data image over Go's 512 KiB limit is refused")

        // HTTPS downloads stop at the byte cap and send no cookies.
        let url = URL(string: "https://example.com/a.png")!
        precondition(!MobileViewImageLoader.Download(source: "", done: { _ in }).accept(
            HTTPURLResponse(url: url, statusCode: 404, httpVersion: "HTTP/1.1", headerFields: nil)!), "a 404 is refused")
        precondition(!MobileViewImageLoader.Download(source: "", done: { _ in }).accept(
            HTTPURLResponse(url: url, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: ["Content-Length": "8388609"])!),
            "a declared length over the cap is refused")
        let download = MobileViewImageLoader.Download(source: url.absoluteString, done: { _ in })
        precondition(download.accept(HTTPURLResponse(url: url, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: nil)!),
                     "a 200 without a length is accepted")
        precondition(download.append(Data(count: MobileViewImageLoader.maxDownloadBytes)), "the cap itself fits")
        precondition(!download.append(Data(count: 1)) && download.refused && download.data.isEmpty, "one byte past the cap is refused")
        let config = MobileViewImageLoader.shared.session.configuration
        precondition(config.httpCookieAcceptPolicy == .never && !config.httpShouldSetCookies && config.httpCookieStorage == nil &&
                     config.urlCache == nil, "image requests carry no cookies and use no shared cache")
        print("PASS: view/v1 primitives")
    }
}
`)
	runUIKitCatalystChecks(t, program)
}

// swiftString quotes s as a Swift string literal.
func swiftString(s string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			out.WriteByte('\\')
			out.WriteRune(r)
		case r >= 0x20 && r < 0x7f:
			out.WriteRune(r)
		default:
			fmt.Fprintf(&out, "\\u{%X}", r)
		}
	}
	out.WriteByte('"')
	return out.String()
}

// swiftTextFitCases turns nativeui's shared text-input cases into calls of
// the Swift program's fit function.
func swiftTextFitCases(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "nativeui", "testdata", "text_input_fit.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		MaxBytes int `json:"maxBytes"`
		Cases    []struct {
			Name      string  `json:"name"`
			Existing  [][]any `json:"existing"`
			Insert    [][]any `json:"insert"`
			Multiline bool    `json:"multiline"`
			MaxLength int     `json:"maxLength"`
			Want      [][]any `json:"want"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if fixture.MaxBytes != nativeui.MaxTextInputBytes {
		t.Fatalf("fixture caps at %d bytes, nativeui at %d", fixture.MaxBytes, nativeui.MaxTextInputBytes)
	}
	pieces := func(list [][]any) string {
		parts := []string{`""`}
		for _, piece := range list {
			parts = append(parts, fmt.Sprintf("String(repeating: %s, count: %d)", swiftString(piece[0].(string)), int(piece[1].(float64))))
		}
		return strings.Join(parts, " + ")
	}
	var out strings.Builder
	fmt.Fprintf(&out, "precondition(mobileViewTextMaxBytes == %d, \"byte cap\")\n", nativeui.MaxTextInputBytes)
	for _, c := range fixture.Cases {
		fmt.Fprintf(&out, "        fit(%s, %s, %s, %t, %d, %s)\n", swiftString(c.Name), pieces(c.Existing), pieces(c.Insert),
			c.Multiline, c.MaxLength, pieces(c.Want))
	}
	return out.String()
}

// uikitImageFixtures writes the image inputs TestUIKitViewPrimitiveControls
// reads: wide.png (5000x50), huge.png (20000x1), and data: URIs just under
// (under.txt) and over (over.txt) Go's 512 KiB data-image limit.
func uikitImageFixtures(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	encode := func(img image.Image) []byte {
		var out bytes.Buffer
		if err := png.Encode(&out, img); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	noise := func(side int) string {
		img := image.NewGray(image.Rect(0, 0, side, side))
		random := rand.New(rand.NewPCG(1, uint64(side)))
		for i := range img.Pix {
			img.Pix[i] = byte(random.Uint32())
		}
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(encode(img))
	}
	const limit = 512 * 1024
	under, over := noise(580), noise(700)
	if len(under) > limit || len(under) < limit*3/4 || len(over) <= limit {
		t.Fatalf("data image sizes %d and %d do not straddle %d", len(under), len(over), limit)
	}
	for name, data := range map[string][]byte{
		"wide.png":  encode(image.NewGray(image.Rect(0, 0, 5000, 50))),
		"huge.png":  encode(image.NewGray(image.Rect(0, 0, 20000, 1))),
		"under.txt": []byte(under),
		"over.txt":  []byte(over),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
