package ios

import (
	"encoding/json"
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
func TestUIKitViewPrimitiveControls(t *testing.T) {
	runUIKitCatalystChecks(t, `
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

    static func main() {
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
        print("PASS: view/v1 primitives")
    }
}
`)
}
