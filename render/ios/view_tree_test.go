package ios

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/device/iap"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestUIKitViewActionQueueLifecycleContracts(t *testing.T) {
	native := readSource(t, Sources, "GofastrNative.swift")
	method := func(t *testing.T, signature string) string {
		t.Helper()
		_, after, exists := strings.Cut(native, signature)
		body, _, closed := strings.Cut(after, "\n    }\n")
		if !exists || !closed {
			t.Fatalf("missing UIKit method %s", signature)
		}
		return body
	}
	requireTokens(t, method(t, "private func performViewAction("), "view action admission changed",
		"busy && screen.view != nil && screen.form == nil", "queuedViewActions.count < Self.maxQueuedViewActions",
		"queuedViewActions.append(QueuedViewAction(action: action, extraValues: extraValues))")
	for _, signature := range []string{"func perform(_ action:", "private func complete(_ request:"} {
		t.Run(signature, func(t *testing.T) {
			body := method(t, signature)
			requireTokens(t, body, "UIKit settlement must fence queued view actions",
				"response.navigation == nil && response.presentation == nil && response.files == nil && response.service == nil",
				"response.share == nil, response.screen == nil", "let next = self.queuedViewActions.removeFirst()",
				"self.perform(next.action, extraValues: next.extraValues)",
				"} else {\n                    self.queuedViewActions.removeAll()\n                }")
			drain := strings.Index(body, "self.perform(next.action, extraValues: next.extraValues)")
			refresh := strings.Index(body, "self.refreshViewTree()")
			if drain < 0 || refresh < 0 || drain >= refresh {
				t.Fatal("successful UIKit settlement must dispatch the next queued action before refreshing")
			}
		})
	}
	for _, signature := range []string{
		"override func viewWillDisappear(", "private func closeInstance(", "func retireProtectedScreen(",
		"func suspendReads(", "private func report(",
	} {
		t.Run(signature, func(t *testing.T) {
			requireTokens(t, method(t, signature), "UIKit lifecycle must discard queued view actions", "queuedViewActions.removeAll()")
		})
	}
}

// TestUIKitFailedActionKeepsTheScreenUsable pins which failures block the
// screen: only the ones that leave the result in doubt. Go answers a plain
// handler error with "internal", and the screen must still work after it.
func TestUIKitFailedActionKeepsTheScreenUsable(t *testing.T) {
	native := readSource(t, Sources, "GofastrNative.swift")
	requireTokens(t, native, "a known failure must not block the screen",
		`var outcomeUnknown: Bool { code == "unknown" || code == "pending" }`)
	const set = "operationUnconfirmed = "
	allowed := []string{
		"private var operationUnconfirmed = false",
		"if error.outcomeUnknown { operationUnconfirmed = true }",
		"if reply.error == nil { self.operationUnconfirmed = reply.editor?.unknown == true || reply.editor?.pending == true }",
	}
	if found := strings.Count(native, set); found != len(allowed) {
		t.Fatalf("%d places set operationUnconfirmed, want %d", found, len(allowed))
	}
	requireTokens(t, native, "unexpected reason to block the screen", allowed...)
}

// TestUIKitViewRefreshSurvivesDisappear pins the view-screen read flag.
// refreshViewTree sets viewLoading and only its reply clears it, but
// disappearing or suspending bumps revision, which drops that reply. Unless
// those paths clear viewLoading, startWatch never runs again on that screen.
// The dropped read is also repeated on the next appearance, because Go may
// already hold the viewport it carried.
func TestUIKitViewRefreshSurvivesDisappear(t *testing.T) {
	native := readSource(t, Sources, "GofastrNative.swift")
	method := func(t *testing.T, signature string) string {
		t.Helper()
		_, after, exists := strings.Cut(native, signature)
		body, _, closed := strings.Cut(after, "\n    }\n")
		if !exists || !closed {
			t.Fatalf("missing UIKit method %s", signature)
		}
		return body
	}
	requireTokens(t, method(t, "private func startWatch("), "live watch must wait for an in-flight view read", "!viewLoading")
	for _, signature := range []string{"override func viewWillDisappear(", "func suspendReads("} {
		t.Run(signature, func(t *testing.T) {
			body := method(t, signature)
			bump := strings.Index(body, "revision += 1")
			mark := strings.Index(body, "if viewLoading { viewNeedsRefresh = true }\n        viewLoading = false\n")
			if bump < 0 || mark < 0 || mark < bump {
				t.Fatal("dropping a view read by bumping revision must clear viewLoading and mark the view for refresh")
			}
		})
	}
	for _, signature := range []string{"override func viewWillAppear(", "func resumeVisibleReads("} {
		t.Run(signature, func(t *testing.T) {
			requireTokens(t, method(t, signature), "returning to a view screen must repeat a dropped view read",
				"screen.view != nil && (readFailed || viewNeedsRefresh || renderedMutationRevision != host.mutationRevision) { refreshViewTree() }")
		})
	}
	refresh := method(t, "private func refreshViewTree(")
	reset := strings.Index(refresh, "viewNeedsRefresh = false")
	start := strings.Index(refresh, "viewLoading = true")
	if reset < 0 || start < 0 || reset > start {
		t.Fatal("refreshViewTree must clear viewNeedsRefresh when it starts a read")
	}
}

func TestUIKitViewTreeSwiftDecodeAndSwirl(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Swift host checks require macOS")
	}
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("swiftc unavailable")
	}

	def := extension.Definition{
		Manifest: extension.Manifest{
			Name:         "example.slot/v1",
			API:          extension.APIVersion,
			Kind:         extension.ComponentKind,
			Capabilities: []string{"example.slot/v1"},
			IOS:          extension.IOS{Factory: "ExampleSlot", Sources: []string{"ExampleSlot.swift"}},
		},
		Assets: fstest.MapFS{
			extension.ManifestName: {Data: []byte(`{"name":"example.slot/v1","api":2,"kind":"component","capabilities":["example.slot/v1"],"ios":{"factory":"ExampleSlot","sources":["ExampleSlot.swift"]}}`)},
			"ExampleSlot.swift":    {Data: []byte(`// fixture`)},
		},
		ValidateComponent: func(extension.Component) error { return nil },
	}

	app, err := nativeui.NewWithExtensions("/view", []extension.Definition{def},
		nativeui.Route{
			Path: "/view",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				root := nativeui.ZStack(
					nativeui.VStack(8,
						nativeui.Box(
							nativeui.TextNode("40", &nativeui.TextStyle{Size: 56, Weight: "bold", ColorHex: "#F8FAFC", Tabular: true, Align: "center"}),
						).WithID("tile-1").WithStyle(nativeui.ViewStyle{
							Background: nativeui.LinearGradientFill(180,
								nativeui.ColorStop{ColorHex: "#1E3A8A", Location: 0},
								nativeui.ColorStop{ColorHex: "#06070B", Location: 1},
							),
							Blur:        "ultra-thin-dark",
							Border:      &nativeui.BorderStyle{ColorHex: "#38BDF8", Width: 2, Radius: 20},
							Shadow:      &nativeui.ShadowStyle{ColorHex: "#2F81F7", Radius: 12, Opacity: 0.6},
							Padding:     nativeui.UniformPadding(12),
							RotationDeg: 180,
							MultiTouch:  true,
						}).WithGestures(nativeui.ViewGestures{
							OnTap:  &nativeui.ViewAction{Action: "tap", Values: map[string]string{"id": "1"}, Haptic: "light", GuardInset: 22},
							OnHold: &nativeui.HoldAction{Action: "tap", Values: map[string]string{"id": "1", "delta": "5"}, DelayMs: 380, RepeatMs: 300},
							DropTarget: &nativeui.DropZone{
								Action:           "drop",
								Values:           map[string]string{"id": "1"},
								HighlightTintHex: "#7AE038",
								Banner:           "STACK",
							},
						}),
						nativeui.SlotNode("slot-a"),
					),
				).WithID("root").WithAnimation(nativeui.ViewAnimation{Kind: "spring", DurationMs: 220, Damping: 0.72})

				return nativeui.Screen{
					Title: "View Demo",
					Theme: &nativeui.ScreenTheme{
						Appearance: "dark",
						Background: nativeui.Solid("#06070B"),
						AccentHex:  "#F59E0B",
						FullBleed:  true,
						SheetStyle: "frosted-dark",
					},
					Components: []extension.Component{
						{ID: "slot-a", Name: "example.slot/v1", Payload: `{"k":"v"}`},
					},
					View: &root,
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"tap":  func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
				"drop": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			},
		},
	)
	if err != nil {
		t.Fatalf("new app: %v", err)
	}
	wire, err := app.RenderJSON(t.Context(), "/view", "{}")
	if err != nil {
		t.Fatalf("RenderJSON: %v", err)
	}

	dir := t.TempDir()
	wirePath := filepath.Join(dir, "wire.json")
	if err := os.WriteFile(wirePath, []byte(wire), 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := Sources.ReadFile("GofastrComponents.swift")
	if err != nil {
		t.Fatal(err)
	}
	treeSwift := filepath.Join(dir, "GofastrComponents.swift")
	if err := os.WriteFile(treeSwift, src, 0o600); err != nil {
		t.Fatal(err)
	}

	driver := `import Foundation

struct WireEnvelope: Decodable {
    struct ScreenPayload: Decodable {
        let title: String
        let theme: MobileScreenTheme?
        let view: MobileViewNode?
    }
    let screen: ScreenPayload
}

let raw = try Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1]))
let env = try JSONDecoder().decode(WireEnvelope.self, from: raw)
guard env.screen.theme?.fullBleed == true,
      env.screen.theme?.appearance == "dark",
      let root = env.screen.view,
      root.kind == "zstack",
      root.animation?.kind == "spring",
      let vstack = root.children?.first,
      let tile = vstack.children?.first,
      tile.style?.rotationDeg == 180,
      tile.gestures?.onTap?.guardInset == 22,
      tile.gestures?.dropTarget?.action == "drop",
      vstack.children?.last?.kind == "slot",
      vstack.children?.last?.componentId == "slot-a" else {
    fputs("decoded wire mismatch\n", stderr)
    exit(1)
}

var swirl = MobileSwirlTracker(maxCount: 20)
for i in 0...20 { _ = swirl.step(x: 325, y: 480 + Double(i) * 7) }
for i in 0...192 {
    let a = Double(i) / 64.0 * 2.0 * .pi
    _ = swirl.step(x: 300 + cos(a) * 25, y: 620 + sin(a) * 25)
}
guard swirl.count == 4 else {
    fputs("expected swirl count 4 after 3 loops, got \(swirl.count)\n", stderr)
    exit(1)
}

var straight = MobileSwirlTracker(maxCount: 20)
for i in 0...40 { _ = straight.step(x: 200 + Double(i) * 3, y: 460 + Double(i) * 5) }
guard straight.count == 1 else {
    fputs("expected straight drag count 1, got \(straight.count)\n", stderr)
    exit(1)
}
print("PASS: view/v1 wire decode and swirl math")
`
	driverPath := filepath.Join(dir, "main.swift")
	if err := os.WriteFile(driverPath, []byte(driver), 0o600); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(dir, "viewtest")
	if out, err := exec.Command(swiftc, "-o", binPath, treeSwift, driverPath).CombinedOutput(); err != nil {
		t.Fatalf("swiftc compile failed: %v\n%s", err, out)
	}
	out, err := exec.Command(binPath, wirePath).CombinedOutput()
	if err != nil {
		t.Fatalf("viewtest failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "PASS: view/v1") {
		t.Fatalf("unexpected output: %s", out)
	}
}

func TestUIKitViewTreeCompilesWithIOSSimulatorSDK(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("iOS simulator SDK check requires macOS")
	}
	sdkOut, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").CombinedOutput()
	if err != nil {
		t.Skipf("iphonesimulator SDK unavailable: %v", err)
	}
	sdk := strings.TrimSpace(string(sdkOut))
	dir := t.TempDir()
	entries, err := Sources.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	args := []string{
		"--sdk", "iphonesimulator", "swiftc",
		"-typecheck",
		"-target", "arm64-apple-ios16.0-simulator",
		"-sdk", sdk,
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".swift") {
			continue
		}
		data, err := Sources.ReadFile(entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, entry.Name())
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, p)
	}
	if out, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("iOS simulator swiftc typecheck failed: %v\n%s", err, out)
	}
}

func TestMobileServiceResultExtensionWireRoundTrip(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	var sources []string
	for _, name := range rendererSourceFiles {
		data, err := Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, p)
	}
	checks := `import Foundation

@main
struct ExtensionWireRoundTripCheck {
    static func main() throws {
        let payload = #"{"played":true,"style":"light"}"#
        let original = MobileServiceResult(status: "completed", extensionResult: payload)
        let wire = original.wire
        guard let wireExt = wire["extension"] as? String, wireExt == payload else {
            fputs("missing extension in wire: \(wire)\n", stderr)
            exit(1)
        }
        let data = try JSONSerialization.data(withJSONObject: wire)
        let decoded = try JSONDecoder().decode(MobileServiceResult.self, from: data)
        guard decoded.status == "completed", decoded.extensionResult == payload else {
            fputs("extensionResult lost on decode: \(String(describing: decoded.extensionResult))\n", stderr)
            exit(1)
        }
        guard let reencoded = decoded.wire["extension"] as? String, reencoded == payload else {
            fputs("re-encoded wire lost extension: \(decoded.wire)\n", stderr)
            exit(1)
        }
        print("PASS: MobileServiceResult extension wire round-trip")
    }
}
`
	compileRunChecks(t, dir, "ExtensionWireRoundTripCheck", checks, "swift compile failed", "extension wire round-trip check failed", sources, nil)
}

func TestUIKitViewPatchAndMotionRoundTrip(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("Swift host checks require macOS")
	}
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("swiftc unavailable")
	}

	before := nativeui.VStack(8,
		nativeui.TextNode("RemovedAtZero", nil).WithID("drop-zero"),
		nativeui.TextNode("40", &nativeui.TextStyle{Size: 48, Weight: "bold", ColorHex: "#FFFFFF"}).WithID("score"),
		nativeui.Box(
			nativeui.TextNode("Drag me", nil).WithID("drawer-label"),
		).WithID("drawer").WithMotion(nativeui.ViewMotion{
			Axis:          "x",
			MinX:          -120,
			MaxX:          0,
			RubberBand:    true,
			SnapPoints:    []nativeui.MotionSnap{{ID: "closed", X: 0}, {ID: "open", X: -120}},
			InitialSnapID: "closed",
			OnSnap:        &nativeui.ViewAction{Action: "drawer-snap", Values: map[string]string{"panel": "left"}, Haptic: "light"},
			Bindings: []nativeui.MotionBinding{
				{TargetID: "score", Input: "progress", Property: "opacity", InputMin: 0, InputMax: 1, OutputMin: 1.0, OutputMax: 0.4, Clamp: true},
				{TargetID: "drawer", Input: "press", Property: "scale", InputMin: 0, InputMax: 1, OutputMin: 1.0, OutputMax: 0.96, Clamp: true},
			},
		}),
		nativeui.SwitchNode("Muted", true, "toggle", map[string]string{"item": "a"}).WithID("mute"),
		nativeui.VectorNode("M0 0 L24 24", "#FFFFFF", 24, 2).WithID("icon"),
		nativeui.ButtonNode("Old", "old-act", map[string]string{"k": "1"}).WithID("act-btn"),
		nativeui.BadgeNode("READY", nil, nil).WithID("status"),
	).WithID("root")

	after := nativeui.VStack(8,
		nativeui.TextNode("InsertedAtZero", nil).WithID("ins-zero"),
		nativeui.BadgeNode("LIVE", nil, nil).WithID("status"),
		nativeui.TextNode("39", &nativeui.TextStyle{Size: 48, Weight: "bold", ColorHex: "#7AE038"}).WithID("score"),
		nativeui.Box(
			nativeui.TextNode("Pinned", nil).WithID("drawer-label"),
		).WithID("drawer").WithMotion(nativeui.ViewMotion{
			Axis:          "x",
			MinX:          -120,
			MaxX:          0,
			RubberBand:    true,
			SnapPoints:    []nativeui.MotionSnap{{ID: "closed", X: 0}, {ID: "open", X: -120}},
			InitialSnapID: "open",
			OnSnap:        &nativeui.ViewAction{Action: "drawer-snap", Values: map[string]string{"panel": "left"}, Haptic: "light"},
			Bindings: []nativeui.MotionBinding{
				{TargetID: "score", Input: "progress", Property: "opacity", InputMin: 0, InputMax: 1, OutputMin: 1.0, OutputMax: 0.4, Clamp: true},
				{TargetID: "drawer", Input: "press", Property: "scale", InputMin: 0, InputMax: 1, OutputMin: 1.0, OutputMax: 0.96, Clamp: true},
			},
		}),
		nativeui.SwitchNode("Muted", false, "toggle-new", map[string]string{"item": "b"}).WithID("mute"),
		nativeui.VectorNode("M2 2 L22 22", "#F59E0B", 24, 3).WithID("icon"),
		nativeui.ButtonNode("New", "new-act", map[string]string{"k": "2"}).WithID("act-btn"),
	).WithID("root")

	patch, ok := nativeui.DiffView(&before, &after)
	if !ok || patch == nil {
		t.Fatalf("expected compact patch from DiffView")
	}

	// Each malformed patch follows a valid op with a bad one. Swift must
	// refuse the whole patch, and never index past a child list.
	n := len(before.Children)
	at := func(i int) *int { return &i }
	inserted := nativeui.TextNode("New", nil)
	duplicate, outOfRange := make([]int, n), make([]int, n)
	for i := range n {
		duplicate[i], outOfRange[i] = i, i
	}
	duplicate[n-1], outOfRange[n-1] = 0, n
	rejects := map[string]nativeui.ViewPatch{}
	for name, op := range map[string]nativeui.ViewPatchOp{
		"path past end":        {Op: "set-text", Path: []int{n}, Text: "Outside"},
		"path negative":        {Op: "set-text", Path: []int{-1}, Text: "Outside"},
		"replace missing node": {Op: "replace", Path: []int{0}},
		"replace past end":     {Op: "replace", Path: []int{n}, Node: &inserted},
		"remove missing index": {Op: "remove"},
		"remove past end":      {Op: "remove", Index: at(n)},
		"remove negative":      {Op: "remove", Index: at(-1)},
		"insert missing index": {Op: "insert", Node: &inserted},
		"insert missing node":  {Op: "insert", Index: at(0)},
		"insert past end":      {Op: "insert", Index: at(n + 1), Node: &inserted},
		"insert negative":      {Op: "insert", Index: at(-1), Node: &inserted},
		"reorder short":        {Op: "reorder", Order: []int{0}},
		"reorder duplicate":    {Op: "reorder", Order: duplicate},
		"reorder out of range": {Op: "reorder", Order: outOfRange},
		"unknown op":           {Op: "set-everything", Path: []int{0}},
		"checked missing":      {Op: "set-checked", Path: []int{0}},
		"disabled missing":     {Op: "set-disabled", Path: []int{0}},
	} {
		rejects[name] = nativeui.ViewPatch{Ops: []nativeui.ViewPatchOp{{Op: "set-text", Path: []int{0}, Text: "Changed"}, op}}
	}

	payload, err := json.Marshal(struct {
		Before  nativeui.View                 `json:"before"`
		After   nativeui.View                 `json:"after"`
		Patch   *nativeui.ViewPatch           `json:"patch"`
		Rejects map[string]nativeui.ViewPatch `json:"rejects"`
	}{Before: before, After: after, Patch: patch, Rejects: rejects})
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	wirePath := filepath.Join(dir, "patch.json")
	if err := os.WriteFile(wirePath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := Sources.ReadFile("GofastrComponents.swift")
	if err != nil {
		t.Fatal(err)
	}
	compSwift := filepath.Join(dir, "GofastrComponents.swift")
	if err := os.WriteFile(compSwift, src, 0o600); err != nil {
		t.Fatal(err)
	}

	driver := `import Foundation

struct Fixture: Decodable {
    let before: MobileViewNode
    let after: MobileViewNode
    let patch: MobileViewPatch
    let rejects: [String: MobileViewPatch]
}

let raw = try Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1]))
let fx = try JSONDecoder().decode(Fixture.self, from: raw)
for (name, bad) in fx.rejects.sorted(by: { $0.key < $1.key }) where fx.before.applying(bad) != nil {
    fputs("malformed patch was applied: \(name)\n", stderr)
    exit(1)
}
guard let drawer = fx.before.children?.first(where: { $0.id == "drawer" }),
      let motion = drawer.gestures?.motion,
      motion.axis == "x",
      motion.minX == -120,
      (motion.maxX ?? 0) == 0,
      motion.rubberBand == true,
      motion.snapPoints?.count == 2,
      motion.bindings?.count == 2,
      motion.onSnap?.action == "drawer-snap" else {
    fputs("motion decode mismatch\n", stderr)
    exit(1)
}
guard let applied = fx.before.applying(fx.patch) else {
    fputs("applying patch returned nil\n", stderr)
    exit(1)
}
guard applied == fx.after else {
    fputs("patched tree mismatch:\nACTUAL: \(applied)\nEXPECT: \(fx.after)\n", stderr)
    exit(1)
}
print("PASS: view-patch/v1 and ViewMotion round-trip")
`
	driverPath := filepath.Join(dir, "main.swift")
	if err := os.WriteFile(driverPath, []byte(driver), 0o600); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(dir, "patchtest")
	if out, err := exec.Command(swiftc, "-o", binPath, compSwift, driverPath).CombinedOutput(); err != nil {
		t.Fatalf("swiftc compile failed: %v\n%s", err, out)
	}
	out, err := exec.Command(binPath, wirePath).CombinedOutput()
	if err != nil {
		t.Fatalf("patchtest failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "PASS: view-patch/v1") {
		t.Fatalf("unexpected output: %s", out)
	}
}

func TestUIKitViewStyleKeyboardAndTZSourceContracts(t *testing.T) {
	viewTree := readSource(t, Sources, "GofastrViewTree.swift")
	controls := readSource(t, Sources, "GofastrViewTreeControls.swift")
	nativeHost := readSource(t, Sources, "GofastrNative.swift")

	// 1. Live style patches must immediately sync gradient/blur/shadow layer frames.
	applyStyleIdx := strings.Index(viewTree, "func applyStyle(_ s: MobileViewStyle)")
	makeGradIdx := strings.Index(viewTree, "private func makeGradientLayer")
	if applyStyleIdx < 0 || makeGradIdx <= applyStyleIdx {
		t.Fatalf("missing applyStyle or makeGradientLayer in GofastrViewTree.swift")
	}
	if !strings.Contains(viewTree[applyStyleIdx:makeGradIdx], "syncLayerGeometry()") {
		t.Fatalf("applyStyle must call syncLayerGeometry() so patched gradient/blur layers resize without a bounds change")
	}

	// 2. An overlay panel's height (749) and a vertical MaxHeight scroll's height (748)
	// stay below UILabel compression resistance (750), in that order, and scroll views
	// dismiss the keyboard on drag.
	requireTokens(t, viewTree, "view tree scroll and keyboard dismissal contracts",
		"scroll.keyboardDismissMode = .onDrag",
		"hug.priority = UILayoutPriority(UILayoutPriority.defaultHigh.rawValue - 1)",
		"hug.priority = UILayoutPriority(UILayoutPriority.defaultHigh.rawValue - 2)",
		"self.endEditing(true)",
		"window?.endEditing(true)",
	)

	// 3. Single-line text inputs dismiss the keyboard on Return/Done.
	retIdx := strings.Index(controls, "func textFieldShouldReturn")
	endIdx := strings.Index(controls, "func textFieldDidEndEditing")
	if retIdx < 0 || endIdx <= retIdx {
		t.Fatalf("missing textFieldShouldReturn in GofastrViewTreeControls.swift")
	}
	if !strings.Contains(controls[retIdx:endIdx], "textField.resignFirstResponder()") {
		t.Fatalf("textFieldShouldReturn must resign first responder to dismiss the iOS keyboard")
	}

	// 4. Device TZ must be exported before backend.start runs.
	tzIdx := strings.Index(nativeHost, `setenv("TZ", TimeZone.current.identifier, 0)`)
	startCallIdx := strings.Index(nativeHost, "try backend.start(directory)")
	if tzIdx < 0 || startCallIdx < 0 || tzIdx > startCallIdx {
		t.Fatalf("GofastrNative.swift must export TZ before backend.start(directory) (tzIdx=%d startIdx=%d)", tzIdx, startCallIdx)
	}
}

func TestUIKitViewScrubSourceContracts(t *testing.T) {
	viewTree := readSource(t, Sources, "GofastrViewTree.swift")
	components := readSource(t, Sources, "GofastrComponents.swift")

	requireTokens(t, components, "MobileViewScrubAction, MobileViewSwipeAction, and TapMultiply wire model",
		"struct MobileViewScrubAction: Decodable, Equatable",
		"let instantDrag: Bool?",
		"struct MobileViewSwipeAction: Decodable, Equatable",
		"let onSwipe: MobileViewSwipeAction?",
		"let onScrub: MobileViewScrubAction?",
		"let tapMultiply: Bool?",
	)

	requireTokens(t, viewTree, "UIKit OnScrub, InstantDrag, OnSwipe, and TapMultiply contracts",
		"var hasScrubRecognizer = false",
		"var hasSwipeRecognizer = false",
		"tapAction != nil || holdAction != nil || multiTapAction != nil || hasDragRecognizer || hasMotionRecognizer || hasScrubRecognizer || hasSwipeRecognizer",
		"tapAction != nil || holdAction != nil || multiTapAction != nil || hasScrubRecognizer || hasDragRecognizer || hasSwipeRecognizer || offersMotionActions",
		"let scrubDisabled = m.node.disabled == true",
		"wrapper.hasScrubRecognizer = true",
		"lp.isEnabled = !scrubDisabled",
		"pan.isEnabled = !scrubDisabled",
		"wrapper.actionsDisabled || mounted?.node.disabled == true",
		"resolveScrubOverlayHost(for: hostView)",
		"cancelActiveScrub()",
		"let inDeadzone = abs(state.norm) < 0.14",
		"else if inDeadzone, let tapHold = scrub.tapHoldAction",
		"private final class MobileSwipeGestureRecognizer: UISwipeGestureRecognizer",
		"Self.enableMultiTouchSubtree(wrapper)",
		"gr.isEnabled = m.node.disabled != true",
		"wrapper.actionsDisabled || gr.mounted?.node.disabled == true",
		"if activeDragSource != nil || activeScrub != nil { return }",
		"if (CACurrentMediaTime() - lastSwipeEndedTime) < 0.24 { return }",
		"lastSwipeEndedTime = CACurrentMediaTime()",
		"|| (now - lastSwipeEndedTime) < 0.24",
		"if self?.isDragActiveOrCoolingDown == true { return }",
		"handleAdditionalTouchesBegan",
		"src.tapMultiply == true",
		`name: "Increase \(label) by \(step)"`,
		`name: "Decrease \(label) by \(step)"`,
		`name: "Increase \(label) by \(fast)"`,
		`name: "Decrease \(label) by \(fast)"`,
		`name: "Set exact \(label)"`,
	)
}

func TestUIKitIAPJWSOverlayAndDynamicTypeContracts(t *testing.T) {
	t.Parallel()
	iapWire := readSource(t, Sources, "GofastrIAPWire.swift")
	storeKit := readSource(t, Sources, "GofastrStoreKit.swift")
	viewTree := readSource(t, Sources, "GofastrViewTree.swift")

	requireTokens(t, iapWire, "MobileIAPTransaction jwsRepresentation wire field",
		"struct MobileIAPTransaction: Codable",
		"let jwsRepresentation: String?",
	)
	requireTokens(t, storeKit, "StoreKit 2 jwsRepresentation propagation",
		"update.jwsRepresentation",
		"result.jwsRepresentation",
		"status.transaction.jwsRepresentation",
		"jwsRepresentation: jws",
		"let jws = MobileIAPTransaction.wireJWS(jwsRepresentation)",
	)
	requireTokens(t, iapWire, "oversize StoreKit JWS is dropped on its own transaction",
		fmt.Sprintf("static let maxJWSRepresentationBytes = %d", iap.MaxJWSRepresentationBytes),
		"jwsRepresentation.isEmpty || jwsRepresentation.utf8.count > maxJWSRepresentationBytes ? nil : jwsRepresentation",
	)
	requireTokens(t, viewTree, "UIKit responsive center overlay cap and bounded Dynamic Type scaling",
		"traits.horizontalSizeClass == .regular ? 620 : 420",
		"centerMaxWidthConstraint = maxWidth",
		// The cap is built in init, before the layer has a window or a size
		// class, so it only reaches 620pt if these call sites run.
		`    override func didMoveToSuperview() {
        super.didMoveToSuperview()
        updateCenterMaxWidth()
    }`,
		`    override func didMoveToWindow() {
        super.didMoveToWindow()
        updateCenterMaxWidth()
`,
		`    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        if previousTraitCollection?.horizontalSizeClass != traitCollection.horizontalSizeClass {
            updateCenterMaxWidth()
        }
    }`,
		`    private func updateCenterMaxWidth() {
        centerMaxWidthConstraint?.constant = Self.centerMaxWidth(for: traitCollection)
    }`,
		"let maxPt: CGFloat = size >= 36 ? size * 1.15 : min(size * 1.45, 40)",
		"label.font = UIFontMetrics.default.scaledFont(for: baseFont, maximumPointSize: maxPt)",
		"label.adjustsFontForContentSizeCategory = true",
	)

	// Verify Swift Foundation JSON round-trip of MobileIAPTransaction with and without jwsRepresentation.
	requireSwift(t)
	dir := t.TempDir()
	var sources []string
	for _, name := range rendererSourceFiles {
		data, err := Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, p)
	}
	checks := `import Foundation

@main
struct IAPJWSWireRoundTripCheck {
    static func main() throws {
        let jws = "eyJhbGciOiJFUzI1NiJ9.eyJ0cmFuc2FjdGlvbklkIjoiMSJ9.c2lnbmF0dXJl"
        let withJWS = MobileIAPTransaction(
            id: "1", originalId: "1", productId: "demo.unlock", type: "nonConsumable",
            purchasedAt: 1700000000000, expiresAt: nil, revokedAt: nil, isUpgraded: false,
            jwsRepresentation: jws
        )
        let data = try JSONEncoder().encode(withJWS)
        let text = String(decoding: data, as: UTF8.self)
        guard text.contains("\"jwsRepresentation\":\"\(jws)\"") else {
            fputs("missing jwsRepresentation in encoded JSON: \(text)\n", stderr)
            exit(1)
        }
        let decoded = try JSONDecoder().decode(MobileIAPTransaction.self, from: data)
        guard decoded.jwsRepresentation == jws else {
            fputs("jwsRepresentation mismatch: \(String(describing: decoded.jwsRepresentation))\n", stderr)
            exit(1)
        }
        let withoutJWS = MobileIAPTransaction(
            id: "2", originalId: "2", productId: "demo.unlock", type: "nonConsumable",
            purchasedAt: 1700000000000, expiresAt: nil, revokedAt: nil, isUpgraded: false,
            jwsRepresentation: nil
        )
        let emptyData = try JSONEncoder().encode(withoutJWS)
        let emptyText = String(decoding: emptyData, as: UTF8.self)
        guard !emptyText.contains("jwsRepresentation") else {
            fputs("nil jwsRepresentation should be omitted: \(emptyText)\n", stderr)
            exit(1)
        }
        let atLimit = String(repeating: "x", count: MobileIAPTransaction.maxJWSRepresentationBytes)
        guard MobileIAPTransaction.wireJWS(atLimit) == atLimit,
              MobileIAPTransaction.wireJWS(atLimit + "x") == nil,
              MobileIAPTransaction.wireJWS(String(repeating: "\u{e9}", count: MobileIAPTransaction.maxJWSRepresentationBytes / 2 + 1)) == nil,
              MobileIAPTransaction.wireJWS("") == nil,
              MobileIAPTransaction.wireJWS(jws) == jws else {
            fputs("wireJWS does not drop empty or oversize JWS by UTF-8 length\n", stderr)
            exit(1)
        }
        print("PASS: MobileIAPTransaction jwsRepresentation wire round-trip")
    }
}
`
	compileRunChecks(t, dir, "IAPJWSWireRoundTripCheck", checks, "swift compile failed", "IAP JWS wire round-trip check failed", sources, nil)
}

func TestUIKitViewNodeDeepDecodeOn512KBStackAndCOW(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	dir := t.TempDir()
	var sources []string
	for _, name := range rendererSourceFiles {
		data, err := Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, p)
	}
	checks := `import Foundation

@main
struct ViewNode512KBStackCheck {
    static func makeDeepJSON(depth: Int) -> Data {
        var json = "{\"id\":\"leaf\",\"kind\":\"text\",\"text\":\"40\",\"typography\":{\"size\":48,\"weight\":\"heavy\",\"colorHex\":\"#F8FAFC\"}}"
        for i in stride(from: depth - 1, through: 0, by: -1) {
            json = "{\"id\":\"n\(i)\",\"kind\":\"vstack\",\"spacing\":4,\"style\":{\"opacity\":1,\"padding\":{\"top\":2,\"leading\":2,\"bottom\":2,\"trailing\":2}},\"children\":[\(json)]}"
        }
        return Data(json.utf8)
    }

    static func main() throws {
        // Verify MobileViewNode is heap-backed pointer-sized so recursive calls never copy kilobytes.
        let strideBytes = MemoryLayout<MobileViewNode>.stride
        guard strideBytes <= 16 else {
            fputs("MobileViewNode stride too large for 512 KB iOS worker threads: \(strideBytes) bytes\n", stderr)
            exit(1)
        }

        // Decode a 48-level-deep tree on a 512 KB thread (matching real arm64 iOS GCD worker stacks).
        let payload = makeDeepJSON(depth: 48)
        let sem = DispatchSemaphore(value: 0)
        var decodedRoot: MobileViewNode?
        var decodeError: Error?
        let worker = Thread {
            do {
                decodedRoot = try JSONDecoder().decode(MobileViewNode.self, from: payload)
            } catch {
                decodeError = error
            }
            sem.signal()
        }
        worker.stackSize = 512 * 1024
        worker.start()
        sem.wait()

        if let err = decodeError {
            fputs("deep decode failed: \(err)\n", stderr)
            exit(1)
        }
        guard let root = decodedRoot else {
            fputs("decoded root was nil\n", stderr)
            exit(1)
        }

        // Walk down to leaf and verify copy-on-write value semantics.
        var cur = root
        var count = 0
        while let kids = cur.children, let first = kids.first {
            cur = first
            count += 1
        }
        guard count == 48, cur.id == "leaf", cur.text == "40" else {
            fputs("unexpected tree shape: depth=\(count) id=\(String(describing: cur.id)) text=\(String(describing: cur.text))\n", stderr)
            exit(1)
        }

        var copy = root
        copy.id = "mutated-root"
        guard root.id == "n0", copy.id == "mutated-root", root != copy else {
            fputs("copy-on-write mutation leaked to original node\n", stderr)
            exit(1)
        }

        let patchJSON = Data("{\"ops\":[{\"op\":\"set-text\",\"path\":[\(Array(repeating: "0", count: 48).joined(separator: ","))],\"text\":\"39\"}]}".utf8)
        let patch = try JSONDecoder().decode(MobileViewPatch.self, from: patchJSON)
        guard let patched = root.applying(patch) else {
            fputs("applying deep patch failed\n", stderr)
            exit(1)
        }
        var origLeaf = root
        while let next = origLeaf.children?.first { origLeaf = next }
        var patchedLeaf = patched
        while let next = patchedLeaf.children?.first { patchedLeaf = next }
        guard origLeaf.text == "40", patchedLeaf.text == "39" else {
            fputs("deep patch did not preserve value semantics: orig=\(String(describing: origLeaf.text)) patched=\(String(describing: patchedLeaf.text))\n", stderr)
            exit(1)
        }

        print("PASS: MobileViewNode stride=\(strideBytes)B, 48-level 512KB decode + CoW + deep patch OK")
    }
}
`
	compileRunChecks(t, dir, "ViewNode512KBStackCheck", checks, "swift compile failed", "ViewNode 512KB stack check failed", sources, nil)
}

func TestUIKitViewNodeStorageFieldListCompleteness(t *testing.T) {
	src := readSource(t, Sources, "GofastrComponents.swift")
	_, nodeBlock, ok := strings.Cut(src, "struct MobileViewNode: Decodable, Equatable {")
	if !ok {
		t.Fatal("missing MobileViewNode definition in GofastrComponents.swift")
	}
	nodeBlock, _, ok = strings.Cut(nodeBlock, "\nstruct MobileViewPatch:")
	if !ok {
		t.Fatal("missing MobileViewPatch boundary after MobileViewNode")
	}

	section := func(startMarker, endMarker string) string {
		t.Helper()
		_, after, found := strings.Cut(nodeBlock, startMarker)
		if !found {
			t.Fatalf("missing section start %q in MobileViewNode", startMarker)
		}
		if endMarker == "" {
			return after
		}
		body, _, foundEnd := strings.Cut(after, endMarker)
		if !foundEnd {
			t.Fatalf("missing section end %q after %q in MobileViewNode", endMarker, startMarker)
		}
		return body
	}

	codingKeysBody := section("private enum CodingKeys: String, CodingKey {", "\n    }\n")
	storageHeaderBody := section("private final class Storage: Equatable {", "\n        init(kind: String) {")
	decodeBody := section("static func decodeNonChildren(from container: KeyedDecodingContainer<CodingKeys>) throws -> Storage {", "\n        func copy() -> Storage {")
	initFromBody := section("init(from decoder: Decoder) throws {", "\n    }\n")
	copyBody := section("func copy() -> Storage {", "\n        static func == (lhs: Storage, rhs: Storage) -> Bool {")
	eqBody := section("static func == (lhs: Storage, rhs: Storage) -> Bool {", "\n    }\n\n    private var storage: Storage")
	accessorsBody := section("private var storage: Storage", "\n    func applying(_ patch: MobileViewPatch)")

	fieldRe := regexp.MustCompile(`(?m)^\s+var\s+([A-Za-z_][A-Za-z0-9_]*)\s*:`)
	matches := fieldRe.FindAllStringSubmatch(storageHeaderBody, -1)
	if len(matches) < 50 {
		t.Fatalf("expected at least 50 MobileViewNode.Storage fields, parsed %d", len(matches))
	}

	keyWordRe := regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]*\b`)
	codingKeys := make(map[string]bool)
	for _, line := range strings.Split(codingKeysBody, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "case ") {
			continue
		}
		for _, tok := range keyWordRe.FindAllString(strings.TrimPrefix(trimmed, "case "), -1) {
			codingKeys[tok] = true
		}
	}

	for _, m := range matches {
		field := m[1]
		if !codingKeys[field] {
			t.Errorf("Storage field %q missing from MobileViewNode.CodingKeys", field)
		}
		switch field {
		case "kind":
			if !strings.Contains(decodeBody, "forKey: .kind") {
				t.Errorf("Storage field %q missing from decodeNonChildren", field)
			}
			if !strings.Contains(copyBody, "Storage(kind: kind)") {
				t.Errorf("Storage field %q missing from Storage.copy()", field)
			}
		case "children":
			if !strings.Contains(initFromBody, "box.children = try container.decodeIfPresent([MobileViewNode].self, forKey: .children)") {
				t.Errorf("Storage field %q missing from MobileViewNode.init(from:)", field)
			}
			if !strings.Contains(copyBody, "clone.children = children") {
				t.Errorf("Storage field %q missing from Storage.copy()", field)
			}
		default:
			if !strings.Contains(decodeBody, fmt.Sprintf("box.%s = try container.decodeIfPresent(", field)) ||
				!strings.Contains(decodeBody, fmt.Sprintf("forKey: .%s)", field)) {
				t.Errorf("Storage field %q missing from decodeNonChildren", field)
			}
			if !strings.Contains(copyBody, fmt.Sprintf("clone.%s = %s", field, field)) {
				t.Errorf("Storage field %q missing from Storage.copy()", field)
			}
		}
		if !strings.Contains(eqBody, fmt.Sprintf("lhs.%s == rhs.%s", field, field)) {
			t.Errorf("Storage field %q missing from Storage.==", field)
		}
		wantAccessor := fmt.Sprintf("get { storage.%s } set { ensureUnique(); storage.%s = newValue }", field, field)
		if !strings.Contains(accessorsBody, wantAccessor) {
			t.Errorf("Storage field %q missing copy-on-write accessor %q", field, wantAccessor)
		}
	}
}
