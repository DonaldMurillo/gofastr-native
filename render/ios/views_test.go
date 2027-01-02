package ios

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/device/iap"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func swiftMethodBody(t *testing.T, source, signature string) string {
	t.Helper()
	_, after, exists := strings.Cut(source, signature)
	body, _, closed := strings.Cut(after, "\n    }\n")
	if !exists || !closed {
		t.Fatalf("missing UIKit method %s", signature)
	}
	return body
}

func runSwiftComponentsDriver(t *testing.T, binName string, wireData []byte, driver, wantPass string, withCache bool) {
	t.Helper()
	requireMac(t, "Swift host checks require macOS")
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("swiftc unavailable")
	}
	dir := t.TempDir()
	wirePath := filepath.Join(dir, "wire.json")
	writeFile(t, wirePath, wireData)
	compSwift := swiftSources(t, dir, Sources, "GofastrComponents.swift")[0]
	driverPath := filepath.Join(dir, "main.swift")
	writeFile(t, driverPath, []byte(driver))
	binPath := filepath.Join(dir, binName)
	args := []string{}
	if withCache {
		args = append(args, "-module-cache-path", filepath.Join(dir, "module-cache"))
	}
	args = append(args, "-o", binPath, compSwift, driverPath)
	if out, err := exec.Command(swiftc, args...).CombinedOutput(); err != nil {
		t.Fatalf("swiftc compile failed: %v\n%s", err, out)
	}
	out, err := exec.Command(binPath, wirePath).CombinedOutput()
	if err != nil {
		t.Fatalf("%s failed: %v\n%s", binName, err, out)
	}
	if !strings.Contains(string(out), wantPass) {
		t.Fatalf("unexpected output: %s", out)
	}
}

func TestUIKitViewActionQueueLifecycleContracts(t *testing.T) {
	native := readSource(t, Sources, "GofastrNative.swift")
	requireTokens(t, swiftMethodBody(t, native, "private func performViewAction("), "view action admission changed",
		"busy && screen.view != nil && screen.form == nil", "queuedViewActions.count < Self.maxQueuedViewActions",
		"queuedViewActions.append(QueuedViewAction(action: action, extraValues: extraValues))")
	for _, signature := range []string{"func perform(_ action:", "private func complete(_ request:"} {
		t.Run(signature, func(t *testing.T) {
			body := swiftMethodBody(t, native, signature)
			requireTokens(t, body, "UIKit settlement must fence queued view actions",
				"response.navigation == nil && response.presentation == nil && response.files == nil && response.service == nil",
				"response.share == nil, response.screen == nil", "let next = self.queuedViewActions.removeFirst()",
				"self.performQueued(next)",
				"} else {\n                    self.discardQueuedViewActions()\n                }")
			drain, refresh := strings.Index(body, "self.performQueued(next)"), strings.Index(body, "self.refreshViewTree()")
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
			requireTokens(t, swiftMethodBody(t, native, signature), "UIKit lifecycle must discard queued view actions", "discardQueuedViewActions()")
		})
	}
	requireTokens(t, swiftMethodBody(t, native, "private func discardQueuedViewActions("), "a dropped node must return with its discarded action",
		"queuedViewActions.removeAll()", "viewTreeHost?.actionRejected()")
	requireTokens(t, swiftMethodBody(t, native, "private func performQueued("), "a dropped node must return when its action cannot start",
		"if !accepted { self?.viewTreeHost?.actionRejected() }")
	tree := readSource(t, Sources, "GofastrViewTree.swift")
	for _, signature := range []string{"private func placeOptimistically(", "private func restorePendingPlacement("} {
		if strings.Contains(swiftMethodBody(t, tree, signature), "removeFromSuperview") {
			t.Fatalf("%s must move the node inside its window: leaving it ends a touch that lifts the node again", signature)
		}
	}
}

func TestUIKitFailedActionKeepsTheScreenUsable(t *testing.T) {
	native := readSource(t, Sources, "GofastrNative.swift")
	requireTokens(t, native, "a known failure must not block the screen",
		`var outcomeUnknown: Bool { code == "unknown" || code == "pending" }`)
	allowed := []string{
		"private var operationUnconfirmed = false",
		"if error.outcomeUnknown { operationUnconfirmed = true }",
		"if reply.error == nil { self.operationUnconfirmed = reply.editor?.unknown == true || reply.editor?.pending == true }",
	}
	if found := strings.Count(native, "operationUnconfirmed = "); found != len(allowed) {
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
	requireTokens(t, swiftMethodBody(t, native, "private func startWatch("), "live watch must wait for an in-flight view read", "!viewLoading")
	for _, signature := range []string{"override func viewWillDisappear(", "func suspendReads("} {
		t.Run(signature, func(t *testing.T) {
			body := swiftMethodBody(t, native, signature)
			bump, mark := strings.Index(body, "revision += 1"), strings.Index(body, "if viewLoading { viewNeedsRefresh = true }\n        viewLoading = false\n")
			if bump < 0 || mark < 0 || mark < bump {
				t.Fatal("dropping a view read by bumping revision must clear viewLoading and mark the view for refresh")
			}
		})
	}
	for _, signature := range []string{"override func viewWillAppear(", "func resumeVisibleReads("} {
		t.Run(signature, func(t *testing.T) {
			requireTokens(t, swiftMethodBody(t, native, signature), "returning to a view screen must repeat a dropped view read",
				"screen.view != nil && (readFailed || viewNeedsRefresh || renderedMutationRevision != host.mutationRevision) { refreshViewTree() }")
		})
	}
	refresh := swiftMethodBody(t, native, "private func refreshViewTree(")
	if reset, start := strings.Index(refresh, "viewNeedsRefresh = false"), strings.Index(refresh, "viewLoading = true"); reset < 0 || start < 0 || reset > start {
		t.Fatal("refreshViewTree must clear viewNeedsRefresh when it starts a read")
	}
}

//gofastr:no-ci
func TestUIKitViewTreeSwiftDecodeAndSwirl(t *testing.T) {
	def := extension.Definition{
		Manifest: extension.Manifest{
			Name: "example.slot/v1", API: extension.APIVersion, Kind: extension.ComponentKind,
			Capabilities: []string{"example.slot/v1"},
			IOS:          extension.IOS{Factory: "ExampleSlot", Sources: []string{"ExampleSlot.swift"}},
		},
		Assets: fstest.MapFS{
			extension.ManifestName: {Data: []byte(`{"name":"example.slot/v1","api":2,"kind":"component","capabilities":["example.slot/v1"],"ios":{"factory":"ExampleSlot","sources":["ExampleSlot.swift"]}}`)},
			"ExampleSlot.swift":    {Data: []byte(`// fixture`)},
		},
		ValidateComponent: func(extension.Component) error { return nil },
	}
	app := mustVal(nativeui.NewWithExtensions("/view", []extension.Definition{def}, nativeui.Route{
		Path: "/view",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			root := nativeui.ZStack(
				nativeui.VStack(8,
					nativeui.Box(nativeui.TextNode("40", &nativeui.TextStyle{Size: 56, Weight: "bold", ColorHex: "#F8FAFC", Tabular: true, Align: "center"})).
						WithID("tile-1").WithStyle(nativeui.ViewStyle{
						Background: nativeui.LinearGradientFill(180, nativeui.ColorStop{ColorHex: "#1E3A8A", Location: 0}, nativeui.ColorStop{ColorHex: "#06070B", Location: 1}),
						Blur:       "ultra-thin-dark", Border: &nativeui.BorderStyle{ColorHex: "#38BDF8", Width: 2, Radius: 20},
						Shadow:  &nativeui.ShadowStyle{ColorHex: "#2F81F7", Radius: 12, Opacity: 0.6},
						Padding: nativeui.UniformPadding(12), RotationDeg: 180, MultiTouch: true,
					}).WithGestures(nativeui.ViewGestures{
						OnTap:      &nativeui.ViewAction{Action: "tap", Values: map[string]string{"id": "1"}, Haptic: "light", GuardInset: 22},
						OnHold:     &nativeui.HoldAction{Action: "tap", Values: map[string]string{"id": "1", "delta": "5"}, DelayMs: 380, RepeatMs: 300},
						DropTarget: &nativeui.DropZone{Action: "drop", Values: map[string]string{"id": "1"}, HighlightTintHex: "#7AE038", Banner: "STACK"},
					}),
					nativeui.SlotNode("slot-a"),
				),
			).WithID("root").WithAnimation(nativeui.ViewAnimation{Kind: "spring", DurationMs: 220, Damping: 0.72})
			return nativeui.Screen{
				Title:      "View Demo",
				Theme:      &nativeui.ScreenTheme{Appearance: "dark", Background: nativeui.Solid("#06070B"), AccentHex: "#F59E0B", FullBleed: true, SheetStyle: "frosted-dark"},
				Components: []extension.Component{{ID: "slot-a", Name: "example.slot/v1", Payload: `{"k":"v"}`}},
				View:       &root,
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"tap":  func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			"drop": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
		},
	}))(t)
	wire := mustVal(app.RenderJSON(t.Context(), "/view", "{}"))(t)
	runSwiftComponentsDriver(t, "viewtest", []byte(wire), viewTreeSwirlDriver, "PASS: view/v1", false)
}

//gofastr:no-ci
func TestUIKitViewTreeCompilesWithIOSSimulatorSDK(t *testing.T) {
	dir := t.TempDir()
	args := append(uikitSimulatorArguments(t, dir, "-typecheck"), swiftDirectorySources(t, dir, Sources)...)
	requireXcrun(t, "iOS simulator swiftc typecheck failed", args...)
}

//gofastr:no-ci
func TestMobileServiceResultExtensionWireRoundTrip(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	compileRunChecks(t, dir, "ExtensionWireRoundTripCheck", extensionWireRoundTripCheck,
		"swift compile failed", "extension wire round-trip check failed", swiftSources(t, dir, Sources, rendererSourceFiles...), nil)
}

//gofastr:ci-uikit
func TestUIKitViewPatchAndMotionRoundTrip(t *testing.T) {
	t.Parallel()
	makeMotion := func(initialSnap string) nativeui.ViewMotion {
		return nativeui.ViewMotion{
			Axis: "x", MinX: -120, MaxX: 0, RubberBand: true,
			SnapPoints:    []nativeui.MotionSnap{{ID: "closed", X: 0}, {ID: "open", X: -120}},
			InitialSnapID: initialSnap,
			OnSnap:        &nativeui.ViewAction{Action: "drawer-snap", Values: map[string]string{"panel": "left"}, Haptic: "light"},
			Bindings: []nativeui.MotionBinding{
				{TargetID: "score", Input: "progress", Property: "opacity", InputMin: 0, InputMax: 1, OutputMin: 1.0, OutputMax: 0.4, Clamp: true},
				{TargetID: "drawer", Input: "press", Property: "scale", InputMin: 0, InputMax: 1, OutputMin: 1.0, OutputMax: 0.96, Clamp: true},
			},
		}
	}
	before := nativeui.VStack(8,
		nativeui.TextNode("RemovedAtZero", nil).WithID("drop-zero"),
		nativeui.TextNode("40", &nativeui.TextStyle{Size: 48, Weight: "bold", ColorHex: "#FFFFFF"}).WithID("score"),
		nativeui.Box(nativeui.TextNode("Drag me", nil).WithID("drawer-label")).WithID("drawer").WithMotion(makeMotion("closed")),
		nativeui.SwitchNode("Muted", true, "toggle", map[string]string{"item": "a"}).WithID("mute"),
		nativeui.VectorNode("M0 0 L24 24", "#FFFFFF", 24, 2).WithID("icon"),
		nativeui.ButtonNode("Old", "old-act", map[string]string{"k": "1"}).WithID("act-btn"),
		nativeui.BadgeNode("READY", nil, nil).WithID("status"),
	).WithID("root")
	after := nativeui.VStack(8,
		nativeui.TextNode("InsertedAtZero", nil).WithID("ins-zero"),
		nativeui.BadgeNode("LIVE", nil, nil).WithID("status"),
		nativeui.TextNode("39", &nativeui.TextStyle{Size: 48, Weight: "bold", ColorHex: "#7AE038"}).WithID("score"),
		nativeui.Box(nativeui.TextNode("Pinned", nil).WithID("drawer-label")).WithID("drawer").WithMotion(makeMotion("open")),
		nativeui.SwitchNode("Muted", false, "toggle-new", map[string]string{"item": "b"}).WithID("mute"),
		nativeui.VectorNode("M2 2 L22 22", "#F59E0B", 24, 3).WithID("icon"),
		nativeui.ButtonNode("New", "new-act", map[string]string{"k": "2"}).WithID("act-btn"),
	).WithID("root")
	patch, ok := nativeui.DiffView(&before, &after)
	if !ok || patch == nil {
		t.Fatalf("expected compact patch from DiffView")
	}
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
		"path past end": {Op: "set-text", Path: []int{n}, Text: "Outside"}, "path negative": {Op: "set-text", Path: []int{-1}, Text: "Outside"},
		"replace missing node": {Op: "replace", Path: []int{0}}, "replace past end": {Op: "replace", Path: []int{n}, Node: &inserted},
		"remove missing index": {Op: "remove"}, "remove past end": {Op: "remove", Index: at(n)}, "remove negative": {Op: "remove", Index: at(-1)},
		"insert missing index": {Op: "insert", Node: &inserted}, "insert missing node": {Op: "insert", Index: at(0)},
		"insert past end": {Op: "insert", Index: at(n + 1), Node: &inserted}, "insert negative": {Op: "insert", Index: at(-1), Node: &inserted},
		"reorder short": {Op: "reorder", Order: []int{0}}, "reorder duplicate": {Op: "reorder", Order: duplicate}, "reorder out of range": {Op: "reorder", Order: outOfRange},
		"unknown op": {Op: "set-everything", Path: []int{0}}, "checked missing": {Op: "set-checked", Path: []int{0}}, "disabled missing": {Op: "set-disabled", Path: []int{0}},
	} {
		rejects[name] = nativeui.ViewPatch{Ops: []nativeui.ViewPatchOp{{Op: "set-text", Path: []int{0}, Text: "Changed"}, op}}
	}
	payload := mustVal(json.Marshal(struct {
		Before  nativeui.View                 `json:"before"`
		After   nativeui.View                 `json:"after"`
		Patch   *nativeui.ViewPatch           `json:"patch"`
		Rejects map[string]nativeui.ViewPatch `json:"rejects"`
	}{Before: before, After: after, Patch: patch, Rejects: rejects}))(t)
	runSwiftComponentsDriver(t, "patchtest", payload, viewPatchMotionDriver, "PASS: view-patch/v1", false)
}

func TestUIKitViewStyleKeyboardAndTZSourceContracts(t *testing.T) {
	viewTree := readSource(t, Sources, "GofastrViewTree.swift")
	controls := readSource(t, Sources, "GofastrViewTreeControls.swift")
	nativeHost := readSource(t, Sources, "GofastrNative.swift")
	applyStyleIdx, makeGradIdx := strings.Index(viewTree, "func applyStyle(_ s: MobileViewStyle)"), strings.Index(viewTree, "private func makeGradientLayer")
	if applyStyleIdx < 0 || makeGradIdx <= applyStyleIdx || !strings.Contains(viewTree[applyStyleIdx:makeGradIdx], "syncLayerGeometry()") {
		t.Fatalf("applyStyle must call syncLayerGeometry() before makeGradientLayer")
	}
	requireTokens(t, viewTree, "view tree scroll and keyboard dismissal contracts",
		"scroll.keyboardDismissMode = .onDrag",
		"hug.priority = UILayoutPriority(UILayoutPriority.defaultHigh.rawValue - 1)",
		"hug.priority = UILayoutPriority(UILayoutPriority.defaultHigh.rawValue - 2)",
		"self.endEditing(true)", "window?.endEditing(true)")
	retIdx, endIdx := strings.Index(controls, "func textFieldShouldReturn"), strings.Index(controls, "func textFieldDidEndEditing")
	if retIdx < 0 || endIdx <= retIdx || !strings.Contains(controls[retIdx:endIdx], "textField.resignFirstResponder()") {
		t.Fatalf("textFieldShouldReturn must resign first responder to dismiss the iOS keyboard")
	}
	tzIdx, startCallIdx := strings.Index(nativeHost, `setenv("TZ", TimeZone.current.identifier, 0)`), strings.Index(nativeHost, "try backend.start(directory)")
	if tzIdx < 0 || startCallIdx < 0 || tzIdx > startCallIdx {
		t.Fatalf("GofastrNative.swift must export TZ before backend.start(directory) (tzIdx=%d startIdx=%d)", tzIdx, startCallIdx)
	}
}

func TestUIKitViewScrubSourceContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrComponents.swift": {
			"struct MobileViewScrubAction: Decodable, Equatable", "let instantDrag: Bool?",
			"struct MobileViewSwipeAction: Decodable, Equatable", "let onSwipe: MobileViewSwipeAction?",
			"let onScrub: MobileViewScrubAction?", "let tapMultiply: Bool?",
		},
		"GofastrViewTree.swift": {
			"var hasScrubRecognizer = false", "var hasSwipeRecognizer = false",
			"tapAction != nil || holdAction != nil || multiTapAction != nil || hasDragRecognizer || hasMotionRecognizer || hasScrubRecognizer || hasSwipeRecognizer",
			"tapAction != nil || holdAction != nil || multiTapAction != nil || hasScrubRecognizer || hasDragRecognizer || hasSwipeRecognizer || offersMotionActions",
			"let scrubDisabled = m.node.disabled == true", "wrapper.hasScrubRecognizer = true", "lp.isEnabled = !scrubDisabled", "pan.isEnabled = !scrubDisabled",
			"wrapper.actionsDisabled || mounted?.node.disabled == true", "resolveScrubOverlayHost(for: hostView)", "cancelActiveScrub()",
			"let inDeadzone = abs(state.norm) < 0.14", "else if inDeadzone, let tapHold = scrub.tapHoldAction",
			"private final class MobileSwipeGestureRecognizer: UISwipeGestureRecognizer", "Self.enableMultiTouchSubtree(wrapper)",
			"gr.isEnabled = m.node.disabled != true", "wrapper.actionsDisabled || gr.mounted?.node.disabled == true",
			"if activeDragSource != nil || activeScrub != nil { return }", "if (CACurrentMediaTime() - lastSwipeEndedTime) < 0.24 { return }",
			"lastSwipeEndedTime = CACurrentMediaTime()", "|| (now - lastSwipeEndedTime) < 0.24",
			"if self?.isDragActiveOrCoolingDown == true { return }", "handleAdditionalTouchesBegan", "src.tapMultiply == true",
			`name: "Increase \(label) by \(step)"`, `name: "Decrease \(label) by \(step)"`,
			`name: "Increase \(label) by \(fast)"`, `name: "Decrease \(label) by \(fast)"`, `name: "Set exact \(label)"`,
		},
	}, "%s lost scrub/swipe contract")
}

//gofastr:ci-uikit
func TestUIKitIAPJWSOverlayAndDynamicTypeContracts(t *testing.T) {
	t.Parallel()
	requireTokenMap(t, map[string][]string{
		"GofastrIAPWire.swift": {
			"struct MobileIAPTransaction: Codable", "let jwsRepresentation: String?",
			fmt.Sprintf("static let maxJWSRepresentationBytes = %d", iap.MaxJWSRepresentationBytes),
			"jwsRepresentation.isEmpty || jwsRepresentation.utf8.count > maxJWSRepresentationBytes ? nil : jwsRepresentation",
		},
		"GofastrStoreKit.swift": {
			"update.jwsRepresentation", "result.jwsRepresentation", "status.transaction.jwsRepresentation",
			"jwsRepresentation: jws", "let jws = MobileIAPTransaction.wireJWS(jwsRepresentation)",
		},
		"GofastrViewTree.swift": {
			"traits.horizontalSizeClass == .regular ? 620 : 420", "centerMaxWidthConstraint = maxWidth",
			"    override func didMoveToSuperview() {\n        super.didMoveToSuperview()\n        updateCenterMaxWidth()\n    }",
			"    override func didMoveToWindow() {\n        super.didMoveToWindow()\n        updateCenterMaxWidth()\n",
			"    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {\n        super.traitCollectionDidChange(previousTraitCollection)\n        if previousTraitCollection?.horizontalSizeClass != traitCollection.horizontalSizeClass {\n            updateCenterMaxWidth()\n        }\n    }",
			"    private func updateCenterMaxWidth() {\n        centerMaxWidthConstraint?.constant = Self.centerMaxWidth(for: traitCollection)\n    }",
			"let maxPt: CGFloat = size >= 36 ? size * 1.15 : min(size * 1.45, 40)",
			"label.font = UIFontMetrics.default.scaledFont(for: baseFont, maximumPointSize: maxPt)",
			"label.adjustsFontForContentSizeCategory = true",
		},
	}, "%s lost IAP JWS / overlay / Dynamic Type contract")
	requireSwift(t)
	dir := t.TempDir()
	compileRunChecks(t, dir, "IAPJWSWireRoundTripCheck", iapJWSWireRoundTripCheck,
		"swift compile failed", "IAP JWS wire round-trip check failed", swiftSources(t, dir, Sources, rendererSourceFiles...), nil)
}

//gofastr:ci-uikit
func TestUIKitViewNodeDeepDecodeOn512KBStackAndCOW(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	dir := t.TempDir()
	compileRunChecks(t, dir, "ViewNode512KBStackCheck", viewNode512KBStackCheck,
		"swift compile failed", "ViewNode 512KB stack check failed", swiftSources(t, dir, Sources, rendererSourceFiles...), nil)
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

	matches := regexp.MustCompile(`(?m)^\s+var\s+([A-Za-z_][A-Za-z0-9_]*)\s*:`).FindAllStringSubmatch(storageHeaderBody, -1)
	if len(matches) < 50 {
		t.Fatalf("expected at least 50 MobileViewNode.Storage fields, parsed %d", len(matches))
	}
	keyWordRe := regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]*\b`)
	codingKeys := map[string]bool{}
	for line := range strings.SplitSeq(codingKeysBody, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "case "); ok {
			for _, tok := range keyWordRe.FindAllString(rest, -1) {
				codingKeys[tok] = true
			}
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
			if !strings.Contains(decodeBody, fmt.Sprintf("box.%s = try container.decodeIfPresent(", field)) || !strings.Contains(decodeBody, fmt.Sprintf("forKey: .%s)", field)) {
				t.Errorf("Storage field %q missing from decodeNonChildren", field)
			}
			if !strings.Contains(copyBody, fmt.Sprintf("clone.%s = %s", field, field)) {
				t.Errorf("Storage field %q missing from Storage.copy()", field)
			}
		}
		if !strings.Contains(eqBody, fmt.Sprintf("lhs.%s == rhs.%s", field, field)) {
			t.Errorf("Storage field %q missing from Storage.==", field)
		}
		if want := fmt.Sprintf("get { storage.%s } set { ensureUnique(); storage.%s = newValue }", field, field); !strings.Contains(accessorsBody, want) {
			t.Errorf("Storage field %q missing copy-on-write accessor %q", field, want)
		}
	}
}

//gofastr:ci-uikit
func TestUIKitViewPrimitivePatchRoundTrip(t *testing.T) {
	t.Parallel()
	options := []nativeui.ViewPickerOption{{Value: "s", Label: "Small"}, {Value: "m", Label: "Medium"}}
	build := func(after bool) nativeui.View {
		img := nativeui.ImageNode("asset:cover", "cover", "Cover").WithID("cover").WithStyle(nativeui.ViewStyle{AspectRatio: 1.5, WidthFraction: 0.5, ClipShape: "circle"})
		input := nativeui.TextInputNode("Name", "Ada", "Your name", "save", map[string]string{"form": "a"}).WithID("name")
		slider := nativeui.SliderNode("Volume", 0.25, 0, 1, 0.05, "volume", nil).WithID("volume")
		picker := nativeui.PickerNode("Size", options, "s", "", "size", nil).WithID("size")
		overlay := nativeui.OverlayNode(false, "center", "", nativeui.TextNode("Hello", nil)).WithID("dialog")
		if after {
			img.ImageSource, img.ContentMode, img.PlaceholderHex = "https://example.com/cover.png", "contain", "#336699"
			input.Value, input.Placeholder, input.Secure, input.Keyboard, input.MaxLength, input.ChangeAction = "Grace", "Full name", true, "email", 40, "draft"
			slider.SliderValue, slider.Min, slider.Max, slider.Step = 7, -10, 10, 0.5
			picker.Options, picker.Selected = append(options, nativeui.ViewPickerOption{Value: "l", Label: "Large"}), "l"
			overlay.Open, overlay.BackdropHex, overlay.DismissAction = true, "#00000080", "close"
		}
		return nativeui.VStack(8, img, input, slider, picker, nativeui.GridNode(2, 8, nativeui.TextNode("A", nil), nativeui.TextNode("B", nil)).WithID("grid"), overlay).WithID("root")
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
	payload := mustVal(json.Marshal(struct {
		Before nativeui.View       `json:"before"`
		After  nativeui.View       `json:"after"`
		Patch  *nativeui.ViewPatch `json:"patch"`
	}{Before: before, After: after, Patch: patch}))(t)
	runSwiftComponentsDriver(t, "primitivepatch", payload, viewPrimitivePatchDriver, "PASS: view/v1 primitive patches", true)
}

//gofastr:ci-uikit
func TestUIKitViewPrimitiveControls(t *testing.T) {
	t.Parallel()
	program := strings.NewReplacer("// TEXT-FIT-CASES", swiftTextFitCases(t), "IMAGE-DIR", uikitImageFixtures(t)).Replace(viewPrimitiveControlsChecks)
	runUIKitCatalystChecks(t, program)
}

func swiftString(text string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range text {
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

func swiftTextFitCases(t *testing.T) string {
	t.Helper()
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
	must(t, json.Unmarshal(mustVal(os.ReadFile(filepath.Join("..", "..", "nativeui", "testdata", "text_input_fit.json")))(t), &fixture))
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
		fmt.Fprintf(&out, "        fit(%s, %s, %s, %t, %d, %s)\n", swiftString(c.Name), pieces(c.Existing), pieces(c.Insert), c.Multiline, c.MaxLength, pieces(c.Want))
	}
	return out.String()
}

func uikitImageFixtures(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	encode := func(img image.Image) []byte {
		var out bytes.Buffer
		must(t, png.Encode(&out, img))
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
		"wide.png": encode(image.NewGray(image.Rect(0, 0, 5000, 50))), "huge.png": encode(image.NewGray(image.Rect(0, 0, 20000, 1))),
		"under.txt": []byte(under), "over.txt": []byte(over),
	} {
		writeFile(t, filepath.Join(dir, name), data)
	}
	return dir
}

//gofastr:ci-uikit
func TestUIKitViewAccessibilityContracts(t *testing.T) {
	t.Parallel()
	runUIKitCatalystChecks(t, viewAccessibilityChecks)
}

func TestUIKitViewAccessibilitySourceContracts(t *testing.T) {
	source := readSource(t, Sources, "GofastrViewTree.swift")
	if got := strings.Count(source, "UIAccessibility.isReduceMotionEnabled"); got != 1 {
		t.Errorf("Reduce Motion must be read only through reducesMotion, found %d direct reads", got)
	}
	requireTokens(t, source, "view tree accessibility contract",
		"UIAccessibility.reduceMotionStatusDidChangeNotification",
		"flash.accessibilityElementsHidden = true", "hl.accessibilityElementsHidden = true",
		"banner.accessibilityElementsHidden = true", "dragPuck.accessibilityElementsHidden = true",
		"dragSnapshotView.accessibilityElementsHidden = true", "if actionsDisabled { return }",
		"let dur = reducesMotion() ? 0.0", "animateMotion(0.22, damping: 0.68")
	requireTokens(t, source, "swipe accessibility must respect the mounted control's disabled state",
		"if node.disabled != true, let swipe = node.gestures?.onSwipe {",
		"guard let self, self.active, let m, m.node.disabled != true,",
		"m.node.gestures?.onSwipe == swipe else { return false }")
	requireTokens(t, source, "OnMultiTap touch wiring",
		"multiTracker.begin(tracked(touches), at: CACurrentMediaTime(), multiTap: multiTapAction != nil)",
		"if multiTapAction != nil && multiTracker.maxTouches >= 2 {",
		"if onCancelHold?() == true {\n                multiTracker.holdFired = true",
		"if joining { return }",
		"$0 is UIPanGestureRecognizer && ($0.state == .began || $0.state == .changed) }) {\n            // A touch that has started a drag or motion pan is not a multi-tap.\n            multiTracker.abandon()",
		"multiTracker.move(tracked(touches), limit: MobileMultiTapTracker.movementLimit(dragCancelPt: holdAction?.dragCancelPt))",
		"guard multiTracker.end(lifted) else {",
		"let fireMulti = multiTap != nil && multiTracker.shouldFire(touches: multiTap?.touches, at: CACurrentMediaTime(), holdFired: holdHadFired, ignored: ignored)",
		"if multiTracker.cancel(cancelled) {",
		"} else if m.drawPanRecognizer != nil || next.gestures?.onMultiTap != nil {")
	requireTokens(t, strings.Join(strings.Fields(source), " "), "view tree Reduce Motion paths",
		"m.motionPressActive = pressed let dur = self.reducesMotion() ? 0.0",
		"if !reducesMotion() { dragPuck.transform = CGAffineTransform(scaleX: 1.30, y: 1.30)",
		"completion: ((Bool) -> Void)? = nil) { if reducesMotion() { changes() completion?(true)")
}

//gofastr:ci-uikit
func TestUIKitViewLocalStateAndSequences(t *testing.T) {
	t.Parallel()
	runUIKitCatalystChecks(t, viewLocalStateChecks)
}

//gofastr:no-ci
func TestUIKitToastSpacerSwipeAndLargeTitleScroll(t *testing.T) {
	t.Parallel()
	rt := newTestRuntime(t, "/", nativeui.Route{
		Path: "/",
		Screen: func(_ context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			locked := nativeui.Box(nativeui.Text("Locked").Font(15, "semibold", "#FFFFFF")).Named("disabled-swipe").
				WithMotion(nativeui.ViewMotion{
					Axis:          "x",
					MinX:          -160,
					MaxX:          0,
					InitialSnapID: "closed",
					SnapPoints:    []nativeui.MotionSnap{{ID: "closed", X: 0}, {ID: "open", X: -160}},
				})
			locked.Disabled = true
			root := nativeui.ScrollView("vertical",
				nativeui.VStack(8,
					nativeui.HStack(8,
						nativeui.Text("In review").Font(14.5, "bold", "#FFFFFF"),
						nativeui.Spacer(1),
						nativeui.Text("0").Font(13, "semibold", "#94A3B8"),
					).Named("header-row").AlignItems("center").PaddingXY(4, 4),
					nativeui.Text("No tasks").Font(13, "regular", "#94A3B8"),
					nativeui.Spacer(1),
				).Named("board-review").AlignItems("fill").Width(272).MinSize(272, 320).Padding(10),
				nativeui.Box(nativeui.Text("Task").Font(15, "semibold", "#FFFFFF")).Named("swipe-card").
					WithMotion(nativeui.ViewMotion{
						Axis:          "x",
						MinX:          -160,
						MaxX:          0,
						InitialSnapID: "closed",
						SnapPoints:    []nativeui.MotionSnap{{ID: "closed", X: 0}, {ID: "open", X: -160}},
					}),
				locked,
				nativeui.Button("Copy", "copy_link").Named("copy-btn"),
			).Named("root-scroll")
			return nativeui.Screen{
				Title:      "Docs",
				LargeTitle: true,
				View:       &root,
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"copy_link": func(_ context.Context, _ nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Announcement: "Link copied"}, nil
			},
		},
	})
	runUIKitCatalystCommandChecks(t, toastSpacerSwipeChecks, func(line string) (string, error) {
		return rt.CommandJSON(t.Context(), line)
	})
}

//gofastr:ci-uikit
func TestViewportSwiftContract(t *testing.T) {
	t.Parallel()
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`"viewport/v1": "available"`, "MobileViewport.attach(viewport, to: &payload, negotiated: routeCapabilities)",
			"override func viewWillTransition(to size: CGSize, with coordinator: UIViewControllerTransitionCoordinator)",
			"observeViewport()", "refreshViewTree(viewportChange: true)", `kind = "viewport"`,
		},
		"GofastrViewport.swift": {
			`static let capability = "viewport/v1"`, "window.traitCollection.displayScale",
			"UIDevice.current.userInterfaceIdiom", `command(["kind": "viewport", "viewport": viewport.wire])`,
		},
	}, "%s lost viewport/v1 wiring")
	rt := newTestRuntime(t, "/", nativeui.Route{Path: "/", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
		if !request.Viewport.IsZero() {
			return nativeui.Screen{}, errors.New("legacy open received a viewport")
		}
		return nativeui.Screen{Title: "Legacy", Text: "Connected without viewport."}, nil
	}})
	var legacyHellos int
	runUIKitCatalystCommandChecks(t, viewportCatalystChecks, func(line string) (string, error) {
		decoder := json.NewDecoder(bytes.NewReader([]byte(line)))
		decoder.DisallowUnknownFields()
		var command nativeui.Command
		if err := decoder.Decode(&command); err != nil {
			return "", fmt.Errorf("decode %s: %w", line, err)
		}
		if command.Hello != nil {
			legacyHellos++
			if command.Hello.Viewport != nil {
				return "", errors.New("legacy runtime could not decode hello.viewport")
			}
			if _, advertised := command.Hello.Capabilities[nativeui.CapabilityViewport]; advertised {
				raw, err := json.Marshal(nativeui.Reply{Version: nativeui.ProtocolVersion, Error: &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid capability "viewport/v1"`}})
				return string(raw), err
			}
			return rt.CommandJSON(t.Context(), line)
		}
		if command.Connection != "" {
			if command.Kind != "open" || command.Viewport != nil {
				return "", fmt.Errorf("unexpected command for legacy runtime: %s", line)
			}
			return rt.CommandJSON(t.Context(), line)
		}
		if command.Viewport == nil {
			return "", errors.New("command has no viewport: " + line)
		}
		normalized, err := nativeui.NormalizeViewport(*command.Viewport)
		if err != nil {
			return "", fmt.Errorf("viewport %+v: %w", *command.Viewport, err)
		}
		if normalized != *command.Viewport {
			return "", fmt.Errorf("viewport %+v normalizes to %+v", *command.Viewport, normalized)
		}
		return "ok", nil
	})
	if legacyHellos != 2 {
		t.Fatalf("legacy runtime received %d hellos, want two", legacyHellos)
	}
}

//gofastr:no-ci
func TestScreenLocalizationSwiftContract(t *testing.T) {
	t.Parallel()
	requireTokenMap(t, map[string][]string{
		"GofastrComponents.swift": {"struct MobileScreenLocalization: Decodable, Equatable"},
		"GofastrNative.swift": {
			"var localization: MobileScreenLocalization?",
			"previous.navigationItem.backButtonTitle = desired",
			"view.semanticContentAttribute = semantic",
		},
		"GofastrAppearance.swift": {
			`localization.text("hide_details", fallback: "Hide details")`,
			`localization.text("show_details", fallback: "Show details")`,
		},
		"GofastrTableGridRichText.swift": {
			`localization.text("no_rows", fallback: "No rows.")`,
		},
		"GofastrViewTree.swift": {
			`localization.text("dismiss", fallback: "Dismiss")`,
		},
		"GofastrFieldControl.swift": {
			"picker.locale = loc.resolvedLocale ?? .current",
			`loc.text("clear", fallback: "Clear")`,
			`loc.text("none", fallback: "None")`,
		},
		"GofastrFormControls.swift": {
			"let localization: MobileScreenLocalization",
			`currentChrome.localization.text("required_suffix", fallback: " (required)")`,
		},
	}, "%s lost ScreenLocalization wiring")
	wire := mustVal(json.Marshal(nativeui.ScreenLocalization{
		Locale: "es-MX",
		Strings: map[string]string{
			nativeui.ChromeStringBack:        "Atrás",
			nativeui.ChromeStringClearPrefix: "Borrar {1}",
		},
	}))(t)
	driver := `
import Foundation
let data = try Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1]))
let loc = try JSONDecoder().decode(MobileScreenLocalization.self, from: data)
precondition(loc.resolvedLocale?.identifier == "es-MX")
precondition(loc.resolvedDirection == "ltr")
precondition(!loc.isRTL)
precondition(loc.text("back", fallback: "Back") == "Atrás")
precondition(loc.text("done", fallback: "Done") == "Done")
precondition(loc.prefixed("clear_prefix", fallbackPrefix: "Clear", value: "Fecha") == "Borrar Fecha")
precondition(loc.prefixed("set_prefix", fallbackPrefix: "Set", value: "Fecha") == "Set Fecha")
let stringsOnly = MobileScreenLocalization(strings: ["back": "Atrás"])
precondition(stringsOnly.resolvedDirection == nil)
precondition(!stringsOnly.isRTL)
let rtl = MobileScreenLocalization(locale: "ar")
precondition(rtl.resolvedDirection == "rtl")
precondition(rtl.isRTL)
let forcedLTR = MobileScreenLocalization(locale: "ar", direction: "ltr")
precondition(forcedLTR.resolvedDirection == "ltr")
precondition(!forcedLTR.isRTL)
print("LOCALIZATION_OK")
`
	runSwiftComponentsDriver(t, "loc_check", wire, driver, "LOCALIZATION_OK", true)
}

//gofastr:no-ci
func TestTabBadgeSwiftContract(t *testing.T) {
	t.Parallel()
	requireTokenMap(t, map[string][]string{
		"GofastrComponents.swift": {"struct MobileTabItem: Decodable, Equatable", "struct MobileTab: Decodable, Equatable", "let badge: String?", "let badgeColor: String?", "let sheet: Bool?", "var items: [MobileTabItem]?"},
		"GofastrNavigation.swift": {"func syncTabs(_ tabs: [MobileTab]?, generation: Int)", "generation > appliedTabMetadataGeneration", "item.badgeValue = badge", "item.badgeColor = MobileViewTreeHost.color(hex: hex)", "private func presentSheetTab(_ tab: MobileTab, from current: UINavigationController)", "private func presentTabMenu(at target: Int, from current: UINavigationController)", "tabModels[target].isMenuTab", "tabModels[target].sheet == true", "host.open(route, from: retaining, replacing: false", "self.syncTabs(screen.tabs, generation: controller.tabMetadataGeneration)"},
		"GofastrNative.swift":     {"private var owningTabController: MobileTabController?", "private func syncTabBadges()", "tabController.syncTabs(tabs, generation: tabMetadataGeneration)", "func nextTabMetadataGeneration() -> Int", "private func dismissOrPopOnLeave()"},
	}, "%s lost Tab.Badge, Tab.Sheet, or Tab.Items wiring")
	wire := mustVal(json.Marshal(nativeui.Tab{
		ID: "more", Label: "More", Route: "/more", Badge: "3", BadgeColor: "#6366F1",
		Items: []nativeui.TabItem{{ID: "chat", Label: "Chat", Route: "/chat?tab=more", Icon: "bubble.left", Badge: "3"}},
	}))(t)
	driver := `
import Foundation
let data = try Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1]))
let tab = try JSONDecoder().decode(MobileTab.self, from: data)
precondition(tab.id == "more")
precondition(tab.badge == "3")
precondition(tab.badgeColor == "#6366F1")
precondition(tab.isMenuTab)
precondition(tab.items?.count == 1 && tab.items?[0].route == "/chat?tab=more" && tab.items?[0].badge == "3")
print("TAB_BADGE_OK")
`
	runSwiftComponentsDriver(t, "tab_badge_check", wire, driver, "TAB_BADGE_OK", true)
}

const viewTreeSwirlDriver = `
import Foundation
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
guard env.screen.theme?.fullBleed == true, env.screen.theme?.appearance == "dark", let root = env.screen.view, root.kind == "zstack",
      root.animation?.kind == "spring", let vstack = root.children?.first, let tile = vstack.children?.first, tile.style?.rotationDeg == 180,
      tile.gestures?.onTap?.guardInset == 22, tile.gestures?.dropTarget?.action == "drop", vstack.children?.last?.kind == "slot", vstack.children?.last?.componentId == "slot-a" else {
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

const extensionWireRoundTripCheck = `
import Foundation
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

const viewPatchMotionDriver = `
import Foundation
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
guard let drawer = fx.before.children?.first(where: { $0.id == "drawer" }), let motion = drawer.gestures?.motion, motion.axis == "x", motion.minX == -120,
      (motion.maxX ?? 0) == 0, motion.rubberBand == true, motion.snapPoints?.count == 2, motion.bindings?.count == 2, motion.onSnap?.action == "drawer-snap" else {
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

const iapJWSWireRoundTripCheck = `
import Foundation
@main
struct IAPJWSWireRoundTripCheck {
    static func main() throws {
        let jws = "eyJhbGciOiJFUzI1NiJ9.eyJ0cmFuc2FjdGlvbklkIjoiMSJ9.c2lnbmF0dXJl"
        let withJWS = MobileIAPTransaction(id: "1", originalId: "1", productId: "demo.unlock", type: "nonConsumable", purchasedAt: 1700000000000, expiresAt: nil, revokedAt: nil, isUpgraded: false, jwsRepresentation: jws)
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
        let withoutJWS = MobileIAPTransaction(id: "2", originalId: "2", productId: "demo.unlock", type: "nonConsumable",
            purchasedAt: 1700000000000, expiresAt: nil, revokedAt: nil, isUpgraded: false, jwsRepresentation: nil)
        let emptyData = try JSONEncoder().encode(withoutJWS)
        let emptyText = String(decoding: emptyData, as: UTF8.self)
        guard !emptyText.contains("jwsRepresentation") else {
            fputs("nil jwsRepresentation should be omitted: \(emptyText)\n", stderr)
            exit(1)
        }
        let atLimit = String(repeating: "x", count: MobileIAPTransaction.maxJWSRepresentationBytes)
        guard MobileIAPTransaction.wireJWS(atLimit) == atLimit, MobileIAPTransaction.wireJWS(atLimit + "x") == nil,
              MobileIAPTransaction.wireJWS(String(repeating: "\u{e9}", count: MobileIAPTransaction.maxJWSRepresentationBytes / 2 + 1)) == nil, MobileIAPTransaction.wireJWS("") == nil,
              MobileIAPTransaction.wireJWS(jws) == jws else {
            fputs("wireJWS does not drop empty or oversize JWS by UTF-8 length\n", stderr)
            exit(1)
        }
        print("PASS: MobileIAPTransaction jwsRepresentation wire round-trip")
    }
}
`

const viewNode512KBStackCheck = `
import Foundation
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
        let strideBytes = MemoryLayout<MobileViewNode>.stride
        guard strideBytes <= 16 else {
            fputs("MobileViewNode stride too large for 512 KB iOS worker threads: \(strideBytes) bytes\n", stderr)
            exit(1)
        }
        let payload = makeDeepJSON(depth: 48)
        let sem = DispatchSemaphore(value: 0)
        var decodedRoot: MobileViewNode?
        var decodeError: Error?
        let worker = Thread {
            do {
                decodedRoot = try JSONDecoder().decode(MobileViewNode.self, from: payload)
            } catch { decodeError = error }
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

const viewPrimitivePatchDriver = `
import Foundation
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
check(image.kind == "image" && image.imageSource == "https://example.com/cover.png" && image.contentMode == "contain" && image.placeholderHex == "#336699", "image decode")
check(image.style?.aspectRatio == 1.5 && image.style?.widthFraction == 0.5 && image.style?.clipShape == "circle", "style decode")
check(input.kind == "text-input" && input.value == "Grace" && input.placeholder == "Full name" && input.secure == true &&
      input.keyboard == "email" && input.maxLength == 40 && input.changeAction == "draft", "text input decode")
check(slider.sliderValue == 7 && slider.min == -10 && slider.max == 10 && slider.step == 0.5, "slider decode")
check(picker.options?.map(\.value) == ["s", "m", "l"] && picker.selected == "l", "picker decode")
check(grid.kind == "grid" && grid.columns == 2 && grid.children?.count == 2, "grid decode")
check(overlay.open == true && overlay.overlayStyle == "center" && overlay.backdropHex == "#00000080" && overlay.dismissAction == "close", "overlay decode")
guard let applied = fx.before.applying(fx.patch) else { check(false, "applying patch returned nil"); exit(1) }
check(applied == fx.after, "patched tree mismatch:\nACTUAL: \(applied)\nEXPECT: \(fx.after)")
var back = fx.patch.ops.map { $0 }
for i in back.indices where back[i].op == "set-open" { back[i].open = false; back[i].backdropHex = nil; back[i].dismissAction = nil }
let closed = applied.applying(MobileViewPatch(ops: back.filter { $0.op == "set-open" }))
check(closed?.children?[5].open == nil && closed?.children?[5].dismissAction == nil, "set-open false must clear open")
var invalid = back.filter { $0.op == "set-open" }
invalid[0].open = nil
check(applied.applying(MobileViewPatch(ops: invalid)) == nil, "set-open without open must be rejected")
print("PASS: view/v1 primitive patches")
`

const viewPrimitiveControlsChecks = `
import UIKit
@main
enum ViewPrimitiveChecks {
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
    static func node(_ json: String) -> MobileViewNode { try! JSONDecoder().decode(MobileViewNode.self, from: Data(json.utf8)) }
    static func patch(_ json: String) -> MobileViewPatch { try! JSONDecoder().decode(MobileViewPatch.self, from: Data(json.utf8)) }
    static func all(_ view: UIView) -> [UIView] { view.subviews + view.subviews.flatMap(all) }
    static func find<T: UIView>(_ id: String, _ type: T.Type, in view: UIView) -> T {
        guard let hit = all(view).first(where: { $0.accessibilityIdentifier == id && $0 is T }) as? T else { fatalError("no \(T.self) \(id)") }
        return hit
    }
    static func settle(_ seconds: TimeInterval) { RunLoop.main.run(until: Date().addingTimeInterval(seconds)) }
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
        guard let overlay = all(host).compactMap({ $0 as? MobileDrawOverlayView }).first else { fatalError("draw overlay was not mounted") }
        precondition(overlay.isUserInteractionEnabled)
        precondition(overlay.isMultipleTouchEnabled, "draw overlay must accept multi-finger strokes")
        overlay.bounds = CGRect(x: 0, y: 0, width: 200, height: 200)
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
        precondition(dualStrokes == [[[200, 200], [200, 700], [200, 800]], [[800, 200], [800, 700], [800, 800]]], "drawing must preserve per-finger points in lift order")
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
        precondition(drawHost.isMultipleTouchEnabled && all(drawHost).allSatisfy { $0.isMultipleTouchEnabled }, "the draw pan host and its content must accept multiple touches")
        precondition(!drawPans[0].delaysTouchesBegan && !drawPans[0].delaysTouchesEnded, "the draw pan must allow single-finger touches to reach content without delay")
        host.reconcile(twoFingerTree(width: 190), components: [])
        precondition(drawHost.isMultipleTouchEnabled && all(drawHost).allSatisfy { $0.isMultipleTouchEnabled }, "style patches must preserve multi-touch input")
        host.reconcile(drawTree(), components: [])
        stroke(overlay, y: 20)
        host.reconcile(node(#"{"id":"ink","kind":"box","style":{"width":200,"height":200}}"#), components: [])
        settle(0.2)
        precondition(overlay.superview == nil && actions.count == 1, "removing OnDraw kept its overlay or commit")
        host.reconcile(drawTree(), components: [])
        guard let recreated = all(host).compactMap({ $0 as? MobileDrawOverlayView }).first else { fatalError("draw overlay was not remounted") }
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
        guard let scroll = all(host).compactMap({ $0 as? MobileScrollView }).first, let ink = all(scroll).compactMap({ $0 as? MobileDrawOverlayView }).first else {
            fatalError("scroll view and drawing surface must mount")
        }
        scroll.layoutIfNeeded()
        precondition(!scroll.delaysContentTouches && scroll.canCancelContentTouches && scroll.isScrollEnabled, "a scroll node must let a drag take over touches on controls")
        let cancellableControls: [UIControl] = [UIButton(type: .system), UISwitch(), UITextField(), UISegmentedControl(items: ["One", "Two"]), UIControl()]
        for control in cancellableControls {
            precondition(scroll.touchesShouldCancel(in: control), "drag cannot scroll over \(type(of: control))")
        }
        precondition(!scroll.touchesShouldCancel(in: UISlider()) && !scroll.touchesShouldCancel(in: ink), "scrolling must preserve slider tracking and direct drawing")
        let drawingPoint = ink.convert(CGPoint(x: ink.bounds.midX, y: ink.bounds.midY), to: scroll)
        precondition(scroll.hitsDrawingSurface(at: drawingPoint), "the scroll pan must yield over an interactive drawing surface")
        precondition(!scroll.hitsDrawingSurface(at: CGPoint(x: scroll.bounds.minX - 1, y: scroll.bounds.minY)), "the drawing guard must only match hits on the drawing surface")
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
        guard let panelScroll = all(overlayHost).compactMap({ $0 as? MobileScrollView }).first else { fatalError("overlay scroll view must mount") }
        panelScroll.layoutIfNeeded()
        precondition(panelScroll.bounds.height > 0 && !panelScroll.isScrollEnabled, "a fitting overlay must disable its outer scroll")
        precondition(!panelScroll.delaysContentTouches && panelScroll.canCancelContentTouches, "the overlay scroll must let a drag take over touches on controls")
        precondition(panelScroll.superview?.superview?.layer.shadowPath != nil, "the default center panel shadow must have a path")
        overlayHost.reconcile(overlayTree(overflow: true), components: [])
        overlayHost.layoutIfNeeded()
        panelScroll.layoutIfNeeded()
        precondition(panelScroll.contentSize.height > panelScroll.bounds.height && panelScroll.isScrollEnabled, "adding content past the panel height must enable the retained scroll view")
        panelScroll.setContentOffset(CGPoint(x: 0, y: 50), animated: false)
        overlayHost.reconcile(overlayTree(overflow: false), components: [])
        overlayHost.layoutIfNeeded()
        panelScroll.layoutIfNeeded()
        precondition(!panelScroll.isScrollEnabled && panelScroll.contentOffset.y == -panelScroll.adjustedContentInset.top, "shrinking the overlay must restore the top and disable scrolling")
        overlayHost.dispose()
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
        guard let sheetScroll = all(sheetHost).compactMap({ $0 as? MobileScrollView }).first else { fatalError("sheet scroll view must mount") }
        sheetScroll.layoutIfNeeded()
        let rowLabels = all(sheetScroll).compactMap { $0 as? UILabel }.filter { $0.text?.hasPrefix("Row") == true }
        precondition(rowLabels.count == 24, "sheet rows = \(rowLabels.count)")
        precondition(rowLabels.allSatisfy { $0.bounds.height >= $0.intrinsicContentSize.height - 1 }, "a tall sheet must not flatten its text")
        precondition(sheetScroll.contentSize.height > sheetScroll.bounds.height && sheetScroll.isScrollEnabled, "a tall sheet must scroll")
        sheetHost.dispose()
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
        guard let outer = nestedScrolls.first(where: { candidate in nestedScrolls.contains { $0 !== candidate && $0.isDescendant(of: candidate) } }), let inner = nestedScrolls.first(where: { $0 !== outer }) else {
            fatalError("the sheet and its list must both mount a scroll view")
        }
        outer.layoutIfNeeded()
        inner.layoutIfNeeded()
        precondition(outer.contentSize.height <= outer.bounds.height + 1 && !outer.isScrollEnabled, "the panel must not scroll while its list can shrink: \(outer.contentSize.height) in \(outer.bounds.height)")
        precondition(inner.bounds.height > 0 && inner.bounds.height < 280 && inner.contentSize.height >= 600, "the list must give up the height, got \(inner.bounds.height)")
        nestedHost.dispose()
        let heldHost = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 320, height: 360))
        heldHost.reducesMotion = { true }
        let heldTree = node("""
        {"id":"root","kind":"vstack","children":[
          {"id":"held-menu","kind":"overlay","overlayStyle":"sheet","open":true,"children":[
            {"id":"held-row","kind":"box","style":{"height":40}}]}]}
        """)
        func menuShows() -> Bool {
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
        precondition(returnHost.primaryVerticalScrollView?.contentOffset.y == 240, "a scrolled page must return to its place, got \(String(describing: returnHost.primaryVerticalScrollView?.contentOffset.y))")
        returnHost.dispose()
        returnHost.activate(node("""
        {"id":"page","kind":"scroll","children":[{"id":"tall","kind":"box","style":{"height":400}}]}
        """), components: [])
        returnHost.layoutIfNeeded()
        if let shorter = returnHost.primaryVerticalScrollView {
            let end = shorter.contentSize.height - shorter.bounds.height + shorter.adjustedContentInset.bottom
            precondition(end < 240 && abs(shorter.contentOffset.y - end) < 1, "a page that got shorter must return at its end, got \(shorter.contentOffset.y) of \(end)")
        }
        returnHost.dispose()
        final class CanvasHitScrollView: MobileScrollView {
            let canvas = MobileDrawOverlayView(frame: .zero)
            override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? { canvas }
        }
        let panProbe = CanvasHitScrollView(frame: CGRect(x: 0, y: 0, width: 120, height: 120))
        panProbe.contentSize = CGSize(width: 120, height: 240)
        precondition(!panProbe.gestureRecognizerShouldBegin(panProbe.panGestureRecognizer), "the scroll pan must decline touches over the canvas")
        let sizingScroll = MobileScrollView(frame: CGRect(x: 0, y: 0, width: 120, height: 120))
        sizingScroll.disableScrollWhenFitting = true
        sizingScroll.contentSize = CGSize(width: 120, height: 80)
        precondition(!sizingScroll.isScrollEnabled, "content size changes must update fit before layout")
        sizingScroll.frame.size.height = 60
        sizingScroll.setNeedsLayout()
        sizingScroll.layoutIfNeeded()
        precondition(sizingScroll.isScrollEnabled, "a smaller viewport must enable scrolling without a content size change")
    }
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
            let drawn = button.convert(button.bounds, to: host).inset(by: UIEdgeInsets(top: -8, left: -CGFloat(left), bottom: -8, right: -CGFloat(right)))
            for point in [CGPoint(x: drawn.minX + 1, y: drawn.minY + 1), CGPoint(x: drawn.maxX - 1, y: drawn.maxY - 1), CGPoint(x: drawn.midX, y: drawn.midY)] {
                precondition(host.hitTest(point, with: nil) === button, "a tap at \(point) in \(drawn) must reach the button")
            }
            for x in [drawn.minX - 2, drawn.maxX + 2] {
                precondition(host.hitTest(CGPoint(x: x, y: drawn.midY), with: nil) !== button, "a tap beside the button must miss it")
            }
        }
    }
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
        guard let held = all(host).first(where: { $0.accessibilityIdentifier == "held" }) else { fatalError("the drag source must mount") }
        guard let press = held.gestureRecognizers?.compactMap({ $0 as? MobileDragSourceHoldRecognizer }).first else { fatalError("HoldDelayMs must install the hold recognizer") }
        precondition(abs(press.minimumPressDuration - 0.4) < 1e-9, "minimumPressDuration = \(press.minimumPressDuration)")
        precondition(press.allowableMovement == 14 && press.cancelsTouchesInView && !press.delaysTouchesBegan, "hold recognizer movement = \(press.allowableMovement)")
        precondition(!(held.gestureRecognizers ?? []).contains { $0 is UIPanGestureRecognizer }, "a hold-to-drag source must not also drag on pan")
        host.reconcile(dragTree(hold: nil), components: [])
        host.layoutIfNeeded()
        guard let plain = all(host).first(where: { $0.accessibilityIdentifier == "held" }) else { fatalError("the drag source must stay mounted") }
        precondition(!(plain.gestureRecognizers ?? []).contains { $0 is MobileDragSourceHoldRecognizer } && (plain.gestureRecognizers ?? []).contains { $0 is UIPanGestureRecognizer },
                     "removing HoldDelayMs must restore pan-to-drag")
        host.reconcile(dragTree(hold: 400), components: [])
        host.layoutIfNeeded()
        guard let art = all(host).first(where: { $0.accessibilityIdentifier == "art" }), let source = all(host).first(where: { $0.accessibilityIdentifier == "held" }) else {
            fatalError("the extracted node and drag source must mount")
        }
        let rest = CGAffineTransform(rotationAngle: 0.2)
        art.transform = rest
        precondition(abs(art.alpha - 0.5) < 0.001, "style opacity must set the wrapper alpha, got \(art.alpha)")
        func dragSource(_ json: String) -> MobileViewDragSource { try! JSONDecoder().decode(MobileViewDragSource.self, from: Data(json.utf8)) }
        let src = dragSource(#"{"payload":"tea","holdDelayMs":400,"extractFromId":"art"}"#)
        let finger = CGPoint(x: 40, y: 160)
        for end in [UIGestureRecognizer.State.cancelled, .ended] {
            host.handleDragGesture(src: src, view: source, state: .began, pt: finger, touches: 1)
            precondition(abs(art.alpha - 0.13) < 0.001 && art.transform != rest, "beginning the drag must dim and pull in the extracted node, alpha \(art.alpha)")
            host.handleDragGesture(src: src, view: source, state: end, pt: finger, touches: 1)
            precondition(abs(art.alpha - 0.5) < 0.001 && art.transform == rest, "\(end == .ended ? "ending" : "cancelling") the drag must restore alpha 0.5 and the transform, got \(art.alpha)")
        }
        for json in [#"{"payload":"tea","extractFromId":"missing"}"#, #"{"payload":"tea","extractFromId":"art","snapshotSource":true}"#] {
            let other = dragSource(json)
            host.handleDragGesture(src: other, view: source, state: .began, pt: finger, touches: 1)
            precondition(abs(art.alpha - 0.5) < 0.001 && art.transform == rest, "\(json) must not extract the node")
            host.handleDragGesture(src: other, view: source, state: .cancelled, pt: finger, touches: 1)
        }
        precondition(sent.isEmpty, "no drag above dropped: \(sent)")
        func handleTree(handleID: String?) -> MobileViewNode {
            let handleJSON = handleID.map { #","handleId":"\#($0)""# } ?? ""
            return node("""
            {"kind":"vstack","children":[
              {"id":"outside","kind":"box","style":{"width":32,"height":32}},
              {"id":"card","kind":"hstack","style":{"width":320,"height":56},
               "gestures":{"draggable":{"payload":"pin-1","holdDelayMs":350,"snapshotSource":true\(handleJSON)}},
               "children":[
                 {"id":"grip","kind":"text","text":"≡","style":{"width":28,"height":44}},
                 {"id":"more","kind":"button","label":"More","action":"open_menu"}]}]}
            """)
        }
        host.reconcile(handleTree(handleID: "grip"), components: [])
        host.layoutIfNeeded()
        guard let card = all(host).first(where: { $0.accessibilityIdentifier == "card" }),
              let grip = all(host).first(where: { $0.accessibilityIdentifier == "grip" }) else {
            fatalError("card and grip must mount")
        }
        guard let handlePan = grip.gestureRecognizers?.compactMap({ $0 as? MobileDragSourcePanRecognizer }).first else {
            fatalError("DragHandle must install an instant pan recognizer on the handle view")
        }
        precondition(handlePan.isHandle && handlePan.dragSourceView === card && grip.isUserInteractionEnabled,
                     "DragHandle recognizer must bind to the parent draggable card and enable interaction")
        let gripCenterInCard = card.convert(CGPoint(x: grip.bounds.midX, y: grip.bounds.midY), from: grip)
        precondition(card.hitTest(gripCenterInCard, with: nil) === grip,
                     "transparent drag handle must receive hit-test touches directly")
        guard let cardHold = card.gestureRecognizers?.compactMap({ $0 as? MobileDragSourceHoldRecognizer }).first else {
            fatalError("DragHandle must keep the parent HoldDelayMs recognizer intact")
        }
        let scrollPan = UIScrollView().panGestureRecognizer
        let edgePan = UIScreenEdgePanGestureRecognizer()
        precondition(handlePan.gestureRecognizer(handlePan, shouldBeRequiredToFailBy: scrollPan) &&
                     handlePan.gestureRecognizer(handlePan, shouldBeRequiredToFailBy: cardHold) &&
                     !handlePan.gestureRecognizer(handlePan, shouldBeRequiredToFailBy: edgePan),
                     "handle pan must win over scroll and hold without blocking screen-edge back swipe")
        host.reconcile(handleTree(handleID: "outside"), components: [])
        host.layoutIfNeeded()
        guard let outside = all(host).first(where: { $0.accessibilityIdentifier == "outside" }) else { fatalError("outside must mount") }
        precondition(!(outside.gestureRecognizers ?? []).contains { $0 is MobileDragSourcePanRecognizer },
                     "non-descendant handleId must be ignored")
        precondition(!(grip.gestureRecognizers ?? []).contains { $0 is MobileDragSourcePanRecognizer },
                     "old handle recognizer must detach when handleId changes")
        host.dispose()
        let anchorHost = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 320, height: 120))
        var anchoredView: UIView?
        anchorHost.onAction = { _, _ in anchoredView = anchorHost.takeActionAnchorView() }
        anchorHost.reconcile(handleTree(handleID: nil), components: [])
        anchorHost.layoutIfNeeded()
        guard let moreBtn = all(anchorHost).first(where: { $0.accessibilityIdentifier == "more" }) as? UIButton else {
            fatalError("more button must mount")
        }
        moreBtn.sendActions(for: .primaryActionTriggered)
        precondition(anchoredView === moreBtn && anchorHost.takeActionAnchorView() == nil,
                     "button action must record and clear its popover anchor view")
        anchorHost.dispose()
    }
    // A card board: a place among items, the early placement and its undo,
    // moving without dragging, and the reading place of a thread.
    static func checkBoardDrags() {
        let spans: ([Double], [Double]) = ([40, 90, 140], [80, 130, 180])
        precondition(MobileDragBoard.index(starts: spans.0, ends: spans.1, position: 59, reversed: false) == 0 &&
                     MobileDragBoard.index(starts: spans.0, ends: spans.1, position: 61, reversed: false) == 1 &&
                     MobileDragBoard.index(starts: spans.0, ends: spans.1, position: 9000, reversed: false) == 3 &&
                     MobileDragBoard.index(starts: [200, 100, 0], ends: [280, 180, 80], position: 150, reversed: true) == 1,
                     "the middle of an item decides the place, also right to left")
        let ids = ["a", "b", "c"]
        precondition(MobileDragBoard.slot(itemIDs: ids, dragID: "a", index: 1) == MobileDragBoard.Slot(index: 1, before: "c", after: "b", same: false), "a place between two items")
        precondition(MobileDragBoard.slot(itemIDs: ids, dragID: "b", index: 1).same && MobileDragBoard.slot(itemIDs: ids, dragID: "c", index: nil).same &&
                     !MobileDragBoard.slot(itemIDs: ids, dragID: "x", index: nil).same &&
                     MobileDragBoard.slot(itemIDs: [], dragID: "x", index: nil) == MobileDragBoard.Slot(index: 0, before: "", after: "", same: false),
                     "its own place, a node from elsewhere and an empty target")
        precondition(MobileDragBoard.edgeVelocity(position: 790, low: 0, high: 800, zoneLimit: 64, maxSpeed: 900) > 0 &&
                     MobileDragBoard.edgeVelocity(position: 10, low: 0, high: 800, zoneLimit: 64, maxSpeed: 900) < 0 &&
                     MobileDragBoard.edgeVelocity(position: 400, low: 0, high: 800, zoneLimit: 64, maxSpeed: 900) == 0 &&
                     MobileDragBoard.edgeVelocity(position: 820, low: 0, high: 800, zoneLimit: 64, maxSpeed: 900) == 900 &&
                     MobileDragBoard.edgeVelocity(position: 900, low: 0, high: 800, zoneLimit: 64, maxSpeed: 900) == 0 &&
                     MobileDragBoard.edgeSpeed(distance: 16, zone: 64, maxSpeed: 900) > MobileDragBoard.edgeSpeed(distance: 48, zone: 64, maxSpeed: 900),
                     "edge scrolling is faster nearer the edge and stops away from it")
        precondition(MobileDragBoard.revealDelta(position: "center", itemTop: 300, itemHeight: 40, viewportHeight: 600) == 20 &&
                     MobileDragBoard.revealDelta(position: nil, itemTop: 300, itemHeight: 40, viewportHeight: 600) == 300, "top and center")
        precondition(MobileDragBoard.anchorIndex(tops: [-500, -480, -30, 50, 130], heights: [2000, 1900, 80, 80, 80], viewportHeight: 600) == 3 &&
                     MobileDragBoard.anchorIndex(tops: [0, 0, 80], heights: [900, 80, 80], viewportHeight: 600) == 1 &&
                     MobileDragBoard.anchorIndex(tops: [700], heights: [80], viewportHeight: 600) == nil, "the first row that starts in view anchors the place")
        precondition(MobileDragBoard.keptInOrder(before: ["a", "b", "c", "d"], after: ["b", "c", "d", "a"]) == ["b", "c", "d"] &&
                     MobileDragBoard.keptInOrder(before: ["a", "b", "c", "d"], after: ["new", "d", "a", "c"]) == ["a", "c"] &&
                     MobileDragBoard.keptInOrder(before: [], after: ["a"]).isEmpty, "a moved, an added and a removed item did not keep their order")
        precondition(MobileDragBoard.scrollKey(id: "", position: nil, highlight: nil, token: nil).isEmpty &&
                     MobileDragBoard.scrollKey(id: "r", position: nil, highlight: nil, token: "1") != MobileDragBoard.scrollKey(id: "r", position: nil, highlight: nil, token: "2") &&
                     MobileDragBoard.scrollKey(id: "r", position: "", highlight: false, token: "") == MobileDragBoard.scrollKey(id: "r", position: nil, highlight: nil, token: nil),
                     "a ScrollTo is new when its value is")

        let host = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 320, height: 640))
        host.reducesMotion = { true }
        var sent: [(String, [String: String])] = []
        host.onAction = { sent.append(($0, $1)) }
        func card(_ id: String) -> String {
            #"{"id":"card-\#(id)","kind":"box","accessibilityLabel":"Card \#(id)","style":{"height":40},"gestures":{"draggable":{"payload":"\#(id)","holdDelayMs":350,"snapshotSource":true,"edgeScroll":true,"moveLabel":"Move card"}}}"#
        }
        func column(_ id: String, _ cards: [String]) -> String {
            #"{"id":"column-\#(id)","kind":"vstack","accessibilityLabel":"\#(id)","style":{"width":140,"minHeight":200},"gestures":{"dropTarget":{"action":"move","values":{"column":"\#(id)"},"positions":{"containerId":"cards-\#(id)","beforeLabel":"Drop before this card"}}},"children":[{"kind":"text","text":"\#(id)"},{"id":"cards-\#(id)","kind":"vstack","spacing":10,"children":[\#(cards.map(card).joined(separator: ","))]}]}"#
        }
        func board(_ todo: [String], _ done: [String]) -> MobileViewNode {
            node(#"{"kind":"hstack","spacing":10,"align":"top","children":[\#(column("todo", todo)),\#(column("done", done))]}"#)
        }
        host.reconcile(board(["a", "b", "c"], []), components: [])
        host.layoutIfNeeded()
        func frame(_ id: String) -> CGRect {
            guard let found = all(host).first(where: { $0.accessibilityIdentifier == id }) else { fatalError("\(id) must mount") }
            return found.convert(found.bounds, to: host)
        }
        func source(_ id: String) -> MobileViewDragSource {
            try! JSONDecoder().decode(MobileViewDragSource.self, from: Data(#"{"payload":"\#(id)","holdDelayMs":350,"snapshotSource":true,"edgeScroll":true,"moveLabel":"Move card"}"#.utf8))
        }
        func drag(_ id: String, to point: CGPoint, end: UIGestureRecognizer.State = .ended) {
            guard let view = all(host).first(where: { $0.accessibilityIdentifier == "card-" + id }) else { fatalError("card \(id) must mount") }
            let start = frame("card-" + id)
            host.handleDragGesture(src: source(id), view: view, state: .began, pt: CGPoint(x: start.midX, y: start.midY), touches: 1)
            host.handleDragGesture(src: source(id), view: view, state: .changed, pt: point, touches: 1)
            host.handleDragGesture(src: source(id), view: view, state: end, pt: point, touches: 1)
        }
        // Between b and c: before the middle of c.
        drag("a", to: CGPoint(x: frame("card-c").midX, y: frame("card-c").minY + 4))
        precondition(sent.count == 1 && sent[0].0 == "move" &&
                     sent[0].1 == ["column": "todo", "dragPayload": "a", "dropTarget": "column-todo", "count": "1", "remove": "false", "dropBefore": "card-c", "dropAfter": "card-b"],
                     "a positional drop names its neighbors: \(sent)")
        precondition(host.arrangedPlace(ofNode: "card-a") == 1 && host.arrangedPlace(ofNode: "card-b") == 0, "the node sits in its new place while the action runs")
        // Go's tree is the authority: the same tree puts the node back where Go has it.
        host.reconcile(board(["a", "b", "c"], []), components: [])
        host.layoutIfNeeded()
        precondition(host.arrangedPlace(ofNode: "card-a") == 0 && host.arrangedPlace(ofNode: "card-b") == 1, "the next tree from Go decides the place")
        // Its own place, from either side, sends nothing.
        drag("b", to: CGPoint(x: frame("card-b").midX, y: frame("card-b").minY + 2))
        drag("b", to: CGPoint(x: frame("card-b").midX, y: frame("card-b").maxY - 2))
        drag("c", to: CGPoint(x: frame("card-c").midX, y: frame("card-c").maxY - 2))
        precondition(sent.count == 1 && host.arrangedPlace(ofNode: "card-b") == 1, "a drop in place sends nothing: \(sent)")
        // A cancelled drag drops nothing.
        drag("a", to: CGPoint(x: frame("card-c").midX, y: frame("card-c").minY + 4), end: .cancelled)
        precondition(sent.count == 1 && host.arrangedPlace(ofNode: "card-a") == 0, "a cancelled drag moves nothing")
        // An empty column takes the node with no neighbors; a refused action puts it back.
        drag("a", to: CGPoint(x: frame("column-done").midX, y: frame("column-done").maxY - 6))
        precondition(sent.count == 2 && sent[1].1["column"] == "done" && sent[1].1["dropBefore"] == "" && sent[1].1["dropAfter"] == "", "an empty column has no neighbors: \(sent)")
        precondition(host.arrangedPlace(ofNode: "card-a") == 0 && host.arrangedPlace(ofNode: "card-b") == 0, "the node moved into the empty column")
        host.actionRejected()
        precondition(host.arrangedPlace(ofNode: "card-a") == 0 && host.arrangedPlace(ofNode: "card-b") == 1, "a refused move puts the node back")
        // A dropped node keeps its own opacity, there and back.
        guard let faded = all(host).first(where: { $0.accessibilityIdentifier == "card-a" }) else { fatalError("card a must mount") }
        faded.alpha = 0.5
        drag("a", to: CGPoint(x: frame("column-done").midX, y: frame("column-done").maxY - 6))
        precondition(faded.alpha == 0.5 && host.arrangedPlace(ofNode: "card-b") == 0, "a dropped node keeps its opacity, got \(faded.alpha)")
        host.actionRejected()
        precondition(faded.alpha == 0.5 && host.arrangedPlace(ofNode: "card-b") == 1, "a returned node keeps its opacity: \(faded.alpha)")
        drag("a", to: CGPoint(x: frame("card-c").midX, y: frame("card-c").minY + 4), end: .cancelled)
        precondition(faded.alpha == 0.5, "a cancelled drag keeps the opacity, got \(faded.alpha)")
        faded.alpha = 1
        sent.removeLast()
        // A refused drop into another column leaves the flex shares of both columns as they were.
        let shares = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 320, height: 640))
        shares.reducesMotion = { true }
        func share(_ id: String, _ flex: Int) -> String {
            #"{"id":"share-\#(id)","kind":"box","style":{"flex":\#(flex)},"gestures":{"draggable":{"payload":"\#(id)"}}}"#
        }
        func pile(_ id: String, _ cards: String) -> String {
            #"{"id":"pile-\#(id)","kind":"vstack","style":{"width":140},"gestures":{"dropTarget":{"action":"move","positions":{"containerId":"shares-\#(id)"}}},"children":[{"id":"shares-\#(id)","kind":"vstack","children":[\#(cards)]}]}"#
        }
        let piles = node(#"{"kind":"hstack","align":"top","children":[\#(pile("one", share("a", 1) + "," + share("b", 2))),\#(pile("two", share("c", 1)))]}"#)
        func heights() -> [CGFloat] {
            shares.reconcile(piles, components: [])
            shares.layoutIfNeeded()
            return ["share-a", "share-b"].map { id in all(shares).first(where: { $0.accessibilityIdentifier == id })?.bounds.height.rounded() ?? -1 }
        }
        let asked = heights()
        shares.pickUp(nodeID: "share-a")
        precondition(shares.dropPicked(on: "pile-two", besideID: "share-c", after: true) && shares.arrangedPlace(ofNode: "share-b") == 0, "the card moves to the other column")
        shares.actionRejected()
        precondition(shares.arrangedPlace(ofNode: "share-a") == 0 && heights() == asked && asked[0] > 0 && abs(asked[1] - 2 * asked[0]) <= 2, "a refused drop keeps the flex shares: \(asked) became \(heights())")
        // Without dragging: pick a node up, then drop it before or after an item.
        host.pickUp(nodeID: "card-c")
        precondition(host.dropPicked(on: "column-todo", besideID: "card-a", after: false), "the picked-up node drops before an item")
        precondition(sent.count == 3 && sent[2].1["dragPayload"] == "c" && sent[2].1["dropBefore"] == "card-a" && sent[2].1["dropAfter"] == "" &&
                     host.arrangedPlace(ofNode: "card-c") == 0, "drop before: \(sent)")
        host.actionRejected()
        host.pickUp(nodeID: "card-b")
        precondition(host.dropPicked(on: "column-todo", besideID: "card-a", after: true) && sent.count == 3, "dropping a node where it is sends nothing")
        precondition(!host.dropPicked(on: "column-todo", besideID: "card-a", after: true), "nothing stays picked up after a drop")
        host.pickUp(nodeID: "card-gone")
        host.reconcile(board(["a", "b"], ["c"]), components: [])
        host.layoutIfNeeded()
        precondition(!host.dropPicked(on: "column-todo", besideID: "card-a", after: true) && sent.count == 3, "a picked-up node that left the tree drops nothing")
        host.dispose()

        // A thread: rows added above the reader, or rows above that change height, leave the visible rows in place.
        let reader = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 320, height: 300))
        reader.reducesMotion = { true }
        func thread(_ first: Int, tall: Int? = nil, order: [Int]? = nil) -> MobileViewNode {
            let rows = (order ?? Array(first...60)).map { #"{"id":"m\#($0)","kind":"box","style":{"height":\#($0 == tall ? 90 : 50)}}"# }.joined(separator: ",")
            return node(#"{"id":"thread","kind":"scroll","children":[\#(rows)]}"#)
        }
        func top(_ id: String) -> CGFloat {
            guard let found = all(reader).first(where: { $0.accessibilityIdentifier == id }) else { fatalError("\(id) must mount") }
            return found.convert(found.bounds, to: reader).minY
        }
        reader.reconcile(thread(41), components: [])
        reader.layoutIfNeeded()
        guard let scroll = reader.primaryVerticalScrollView else { fatalError("the thread must be a scroll view") }
        scroll.layoutIfNeeded()
        scroll.contentOffset = CGPoint(x: 0, y: 230)
        let before = top("m46")
        precondition(before > 0 && before < 300, "the sixth row is in view, got \(before)")
        reader.reconcile(thread(21), components: [])
        reader.layoutIfNeeded()
        precondition(abs(top("m46") - before) < 0.5 && scroll.contentOffset.y > 1000, "rows added above must leave the visible rows in place: \(top("m46")) at \(scroll.contentOffset.y)")
        let grown = scroll.contentOffset.y
        reader.reconcile(thread(21, tall: 30), components: [])
        reader.layoutIfNeeded()
        precondition(abs(top("m46") - before) < 0.5 && scroll.contentOffset.y == grown + 40, "a row above that changes height must leave them in place: \(top("m46")) at \(scroll.contentOffset.y) from \(grown)")
        // The first row that starts in view moves to the end, then the next one to the top: the rows that did not move stay.
        let after = top("m47")
        precondition(top("m45") >= 0 && top("m45") < 50, "m45 is the first row that starts in view: \(top("m45"))")
        var moved: [Int] = Array(21...60)
        moved.removeAll { $0 == 45 }
        moved.append(45)
        reader.reconcile(thread(21, tall: 30, order: moved), components: [])
        reader.layoutIfNeeded()
        precondition(abs(top("m47") - after) < 0.5, "a row that moved to the end must not take the reader along: \(top("m47")) from \(after)")
        precondition(top("m44") >= 0 && top("m44") < 50, "m44 is now the first row that starts in view: \(top("m44"))")
        moved.removeAll { $0 == 44 }
        moved.insert(44, at: 0)
        reader.reconcile(thread(21, tall: 30, order: moved), components: [])
        reader.layoutIfNeeded()
        precondition(abs(top("m47") - after) < 0.5, "a row that moved to the top must not take the reader along: \(top("m47")) from \(after)")
        // Rows removed below leave no blank space under the last one.
        scroll.contentOffset = CGPoint(x: 0, y: scroll.contentSize.height - scroll.bounds.height)
        let atEnd = scroll.contentOffset.y
        reader.reconcile(thread(21, tall: 30, order: Array(21...57)), components: [])
        reader.layoutIfNeeded()
        precondition(scroll.contentSize.height < atEnd + scroll.bounds.height - 100, "the rows below must be gone: \(scroll.contentSize.height)")
        precondition(abs(scroll.contentOffset.y - (scroll.contentSize.height - scroll.bounds.height)) < 0.5, "no blank space below: \(scroll.contentOffset.y) of \(scroll.contentSize.height)")
        reader.reconcile(thread(21, tall: 30), components: [])
        reader.layoutIfNeeded()
        // ScrollTo: the center, the top, and an ID that is not there.
        precondition(reader.reveal(nodeID: "m35", position: "center", highlight: true, tint: nil) && abs(top("m35") + 25 - 150) < 1, "center: \(top("m35"))")
        precondition(reader.reveal(nodeID: "m50", position: nil, highlight: false, tint: nil) && abs(top("m50")) < 1, "top: \(top("m50"))")
        let unmoved = scroll.contentOffset
        precondition(!reader.reveal(nodeID: "missing", position: nil, highlight: true, tint: nil) && scroll.contentOffset == unmoved, "an ID that is not on the screen moves nothing")
        // At the very top new rows show, unless they are an earlier page.
        scroll.contentOffset = .zero
        reader.reconcile(thread(11), components: [])
        reader.layoutIfNeeded()
        precondition(scroll.contentOffset.y == 0, "at the top a new first row shows")
        reader.keepsPlaceAtTop = true
        let first = top("m11")
        reader.reconcile(thread(1), components: [])
        reader.layoutIfNeeded()
        precondition(abs(top("m11") - first) < 0.5 && scroll.contentOffset.y > 400, "with an earlier page the top row stays: \(top("m11")) from \(first) at \(scroll.contentOffset.y) of \(scroll.contentSize.height)")
        reader.dispose()
        checkReturnedCardMarksNoPlace()
    }
    // A card dropped where the reader is, which Go leaves where it was while it
    // adds a note above: the rows the reader sees stay where they are.
    static func checkReturnedCardMarksNoPlace() {
        for from in [3, 19] {
            let list = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 320, height: 300))
            list.reducesMotion = { true }
            func tree(note: Bool) -> MobileViewNode {
                let card = #""gestures":{"draggable":{"payload":"p","holdDelayMs":350}},"style":{"height":50}"#
                var rows: [String] = (0..<40).map { #"{"id":"row-\#($0)","kind":"box",\#(card)}"# }
                if note { rows.insert(#"{"id":"note","kind":"box","style":{"height":28}}"#, at: 0) }
                let drop = #""gestures":{"dropTarget":{"action":"move","positions":{"containerId":"rows"}}}"#
                return node(#"{"id":"page","kind":"scroll","children":[{"id":"rows","kind":"vstack",\#(drop),"children":[\#(rows.joined(separator: ","))]}]}"#)
            }
            list.reconcile(tree(note: false), components: [])
            list.layoutIfNeeded()
            guard let scroll = list.primaryVerticalScrollView else { fatalError("the list must be a scroll view") }
            scroll.layoutIfNeeded()
            scroll.contentOffset = CGPoint(x: 0, y: 500)
            func view(_ id: String) -> UIView {
                guard let found = all(list).first(where: { $0.accessibilityIdentifier == id }) else { fatalError("\(id) must mount") }
                return found
            }
            let target = view("row-10")
            let point = target.convert(CGPoint(x: 100, y: 4), to: list)
            let source = view("row-\(from)")
            let src = try! JSONDecoder().decode(MobileViewDragSource.self, from: Data(#"{"payload":"p","holdDelayMs":350}"#.utf8))
            list.handleDragGesture(src: src, view: source, state: .began, pt: point, touches: 1)
            list.handleDragGesture(src: src, view: source, state: .changed, pt: point, touches: 1)
            list.handleDragGesture(src: src, view: source, state: .ended, pt: point, touches: 1)
            list.layoutIfNeeded()
            let early = list.arrangedPlace(ofNode: "row-\(from)")
            precondition(early == (from < 10 ? 9 : 10), "row \(from) sits at the drop: \(String(describing: early))")
            scroll.contentOffset = CGPoint(x: 0, y: 500)
            let seen = view("row-12").convert(CGPoint.zero, to: list).y
            precondition(seen > 0 && seen < 300, "row 12 is in view: \(seen)")
            list.reconcile(tree(note: true), components: [])
            list.layoutIfNeeded()
            precondition(list.arrangedPlace(ofNode: "row-\(from)") == from + 1, "Go left row \(from) where it was")
            let now = view("row-12").convert(CGPoint.zero, to: list).y
            precondition(abs(now - seen) < 0.5, "a returned card must not take the reader along: \(now) from \(seen), row \(from), at \(scroll.contentOffset.y)")
            list.dispose()
        }
    }
    static func main() {
        checkDrawOverlay()
        checkScrollViews()
        checkButtonPadding(mirrored: false)
        checkButtonPadding(mirrored: true)
        checkDragHoldAndExtract()
        checkBoardDrags()
        let host = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 390, height: 1600))
        host.reducesMotion = { true }
        var sent: [(String, [String: String])] = []
        host.onAction = { sent.append(($0, $1)) }
        host.reconcile(node(tree()), components: [])
        host.layoutIfNeeded()
        host.layoutIfNeeded()
        let photo = find("photo", UIImageView.self, in: host)
        precondition(photo.image?.size == CGSize(width: 2, height: 1), "data image must decode, got \(String(describing: photo.image?.size))")
        precondition(photo.contentMode == .scaleAspectFill, "cover maps to aspect fill")
        precondition(photo.isAccessibilityElement && photo.accessibilityTraits.contains(.image) && photo.accessibilityLabel == "Profile photo", "labeled image must be an image element")
        let deco = find("deco", UIImageView.self, in: host)
        precondition(!deco.isAccessibilityElement && deco.accessibilityElementsHidden, "unlabeled image is decoration")
        let photoBox = all(host).first { $0.accessibilityIdentifier == "photo" && !($0 is UIImageView) }!
        precondition(abs(photoBox.bounds.width - 120) < 0.5 && abs(photoBox.bounds.height - 60) < 0.5, "aspectRatio 2 at width 120 must be 60 tall, got \(photoBox.bounds.size)")
        precondition(abs(photoBox.layer.cornerRadius - 30) < 0.5, "circle clip radius = \(photoBox.layer.cornerRadius)")
        let half = all(host).first { $0.accessibilityIdentifier == "half" }!
        precondition(abs(half.bounds.width - 195) < 0.5, "widthFraction 0.5 of 390 = \(half.bounds.width)")
        let name = find("name", MobileViewTextInput.self, in: host)
        guard let field = name.field else { fatalError("single-line input must be a text field") }
        precondition(field.text == "Ada" && field.placeholder == "Your name" && field.keyboardType == .emailAddress, "field config")
        precondition(field.accessibilityLabel == "Name" && field.accessibilityIdentifier == "name", "field label and id")
        precondition(name.textField(field, shouldChangeCharactersIn: NSRange(location: 3, length: 0), replacementString: "x") , "an edit within maxLength is allowed")
        precondition(!name.textField(field, shouldChangeCharactersIn: NSRange(location: 3, length: 0), replacementString: "xyz"), "maxLength 5 must refuse a sixth character")
        precondition(field.text == "Adaxy", "maxLength 5 keeps what fits of a longer insertion, got \(field.text ?? "")")
        field.text = "Adam"
        name.textChanged()
        precondition(host.hasUnsentInput, "a delayed input change must protect the source screen")
        precondition(!sent.contains { $0.0 == "draft" }, "the change action waits for a pause in typing")
        settle(0.3)
        precondition(!host.hasUnsentInput, "a submitted input should no longer prevent departure")
        precondition(sent.last?.0 == "draft" && sent.last?.1 == ["form": "a", "value": "Adam"], "change = \(String(describing: sent.last))")
        precondition(!name.textFieldShouldReturn(field) && sent.last?.0 == "save" && sent.last?.1["value"] == "Adam", "Return must submit")
        host.reconcile(node(tree().replacingOccurrences(of: #""text":"Edit""#, with: #""text":"Edit name""#)), components: [])
        precondition(find("name", MobileViewTextInput.self, in: host) === name && field.text == "Adam", "unchanged value keeps typed text")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-value","path":[2],"value":"Grace","placeholder":"Full name","changeAction":"draft"}]}"#), components: nil), "set-value patch failed")
        precondition(find("name", MobileViewTextInput.self, in: host) === name && field.text == "Grace" && field.placeholder == "Full name", "set-value must update the same field")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-value","path":[2],"value":"Grace","secure":true}]}"#), components: nil) &&
                     field.isSecureTextEntry && field.text == "Grace", "set-value can make the field secure")
        let pin = find("pin", MobileViewTextInput.self, in: host)
        precondition(pin.field?.isSecureTextEntry == true && pin.field?.textContentType == .password, "secure input")
        let notes = find("notes", MobileViewTextInput.self, in: host)
        precondition(notes.area != nil && notes.field == nil && notes.isMultiline, "multiline input must be a text view")
        let volume = find("volume", MobileViewSlider.self, in: host)
        precondition(volume.value == 0.5 && volume.minimumValue == 0 && volume.maximumValue == 1, "slider config")
        precondition(volume.accessibilityValue == "0.5" && volume.accessibilityLabel == "Volume", "slider accessibility")
        volume.accessibilityIncrement()
        precondition(abs(volume.value - 0.75) < 0.0001 && sent.last?.0 == "volume" && sent.last?.1 == ["value": "0.75"], "increment = \(volume.value) \(String(describing: sent.last))")
        volume.accessibilityDecrement()
        precondition(sent.last?.1 == ["value": "0.5"], "decrement = \(String(describing: sent.last))")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-slider","path":[5],"sliderValue":3,"min":0,"max":10,"step":1}]}"#), components: nil) &&
                     find("volume", MobileViewSlider.self, in: host) === volume && volume.value == 3 && volume.maximumValue == 10, "set-slider")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-slider","path":[5],"min":-10,"max":10,"step":1}]}"#), components: nil) && volume.minimumValue == -10 && volume.maximumValue == 10 && volume.value == 0,
                     "omitted sliderValue must preserve zero, got \(volume.value)")
        precondition(mobileViewSnapSlider(0.37, min: 0, max: 1, step: 0.1) == 0.4 && mobileViewNumber(0.30000000000000004) == "0.30000000000000004" && mobileViewNumber(2) == "2", "slider number helpers")
        let size = find("size", MobileViewPicker.self, in: host)
        guard let segments = size.segments else { fatalError("default picker must be segmented") }
        precondition(segments.numberOfSegments == 3 && segments.selectedSegmentIndex == 1, "segments config")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-picker","path":[6],"options":[{"value":"s","label":"Small"},{"value":"l","label":"Large"}],"selected":"l"}]}"#), components: nil),
                     "set-picker patch failed")
        precondition(find("size", MobileViewPicker.self, in: host) === size && segments.numberOfSegments == 2 && segments.selectedSegmentIndex == 1, "set-picker must update the same control")
        let sort = find("sort", MobileViewPicker.self, in: host)
        guard let menu = sort.menuButton else { fatalError("menu picker must be a menu button") }
        precondition(menu.showsMenuAsPrimaryAction && menu.configuration?.title == "Oldest" && menu.accessibilityValue == "Oldest", "menu button")
        let items = menu.menu?.children.compactMap { $0 as? UIAction } ?? []
        precondition(items.map(\.title) == ["Newest", "Oldest"] && items[1].state == .on && items[0].state == .off, "menu items")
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
        let panel = all(host).first { $0.accessibilityIdentifier == "sheet" && !$0.isHidden }!
        let layer = panel.superview!
        precondition(layer.isHidden && layer.accessibilityViewIsModal, "closed overlay must be hidden")
        let anchor = all(host).first { $0.accessibilityIdentifier == "sheet" && $0.isHidden }!
        precondition(anchor.isHidden, "the overlay's place in the tree is a hidden anchor")
        let rootIndex = host.subviews.firstIndex { all($0).contains(anchor) }!
        precondition(host.subviews.firstIndex(of: layer)! > rootIndex, "overlay layer must sit above the root view")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-open","path":[11],"open":true,"dismissAction":"close"}]}"#), components: nil), "set-open patch failed")
        precondition(panel.superview === layer && !layer.isHidden && !layer.accessibilityElementsHidden, "set-open must show the same layer")
        precondition(layer.keyCommands?.contains { $0.input == UIKeyCommand.inputEscape } == true, "an open overlay answers Escape")
        precondition(layer.accessibilityPerformEscape() && sent.last?.0 == "close" && sent.last?.1 == ["from": "sheet"], "escape = \(String(describing: sent.last))")
        let scrim = layer.subviews.first { $0 is UIControl }!
        precondition(scrim.isAccessibilityElement && scrim.accessibilityLabel == "Dismiss", "a dismissible scrim is a button")
        let doneButton = all(panel).compactMap { $0 as? UIButton }.first
        precondition(doneButton?.titleLabel?.text == "Done" || doneButton?.title(for: .normal) == "Done", "panel holds the overlay children")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-open","path":[11],"open":false}]}"#), components: nil) && layer.isHidden, "closing must hide the layer at once without a window")
        precondition(layer.keyCommands == nil, "a closed overlay ignores Escape")
        host.reconcile(node(tree(open: true)), components: [])
        precondition(!layer.isHidden, "reconcile can reopen the same layer")
        let nestedClosed = #"{"kind":"vstack","children":[{"id":"outer","kind":"overlay","overlayStyle":"sheet","children":[{"id":"inner","kind":"overlay","open":true,"overlayStyle":"center","children":[{"kind":"text","text":"Inner"}]}]}]}"#
        host.reconcile(node(nestedClosed), components: [])
        let outerLayer = all(host).first { $0.accessibilityIdentifier == "outer" && !$0.isHidden }!.superview!
        let innerLayer = all(host).first { $0.accessibilityIdentifier == "inner" && !$0.isHidden }!.superview!
        precondition(outerLayer.isHidden && innerLayer.isHidden, "nested open overlay inside closed parent must stay hidden")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-open","path":[0],"open":true}]}"#), components: nil) && !outerLayer.isHidden && !innerLayer.isHidden, "opening parent reveals nested open overlay")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-open","path":[0],"open":false}]}"#), components: nil) && outerLayer.isHidden && innerLayer.isHidden, "closing parent hides nested open overlay")
        host.reconcile(node(#"{"kind":"vstack","children":[{"kind":"text","text":"gone"}]}"#), components: [])
        precondition(layer.superview == nil, "removing the overlay removes its layer")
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
        precondition(notes.textView(notesArea, shouldChangeTextIn: NSRange(location: 4, length: 0), replacementText: "d"), "text that fits goes through unchanged")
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
                     !MobileViewImageLoader.acceptsSourceSize(width: 0, height: 1), "source size bounds")
        precondition(MobileViewImageLoader.shared.immediate(under) != nil, "a data image within Go's limit decodes")
        precondition(MobileViewImageLoader.shared.immediate(over) == nil, "a data image over Go's 512 KiB limit is refused")
        let url = URL(string: "https://example.com/a.png")!
        precondition(!MobileViewImageLoader.Download(source: "", done: { _ in }).accept(HTTPURLResponse(url: url, statusCode: 404, httpVersion: "HTTP/1.1", headerFields: nil)!), "a 404 is refused")
        precondition(!MobileViewImageLoader.Download(source: "", done: { _ in }).accept(HTTPURLResponse(url: url, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: ["Content-Length": "8388609"])!),
            "a declared length over the cap is refused")
        let download = MobileViewImageLoader.Download(source: url.absoluteString, done: { _ in })
        precondition(download.accept(HTTPURLResponse(url: url, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: nil)!), "a 200 without a length is accepted")
        precondition(download.append(Data(count: MobileViewImageLoader.maxDownloadBytes)), "the cap itself fits")
        precondition(!download.append(Data(count: 1)) && download.refused && download.data.isEmpty, "one byte past the cap is refused")
        let config = MobileViewImageLoader.shared.session.configuration
        precondition(config.httpCookieAcceptPolicy == .never && !config.httpShouldSetCookies && config.httpCookieStorage == nil && config.urlCache == nil, "image requests carry no cookies and use no shared cache")
        print("PASS: view/v1 primitives")
    }
}
`

const viewAccessibilityChecks = `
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
    static func node(_ json: String) -> MobileViewNode { try! JSONDecoder().decode(MobileViewNode.self, from: Data(json.utf8)) }
    static func find(_ id: String, in view: UIView) -> UIView {
        func search(_ view: UIView) -> UIView? {
            if view.accessibilityIdentifier == id { return view }
            for sub in view.subviews { if let hit = search(sub) { return hit } }
            return nil
        }
        guard let hit = search(view) else { fatalError("no view \(id)") }
        return hit
    }
    static func descendants(_ view: UIView) -> [UIView] { view.subviews + view.subviews.flatMap(descendants) }
    static func names(_ object: NSObject) -> [String] { (object.accessibilityCustomActions ?? []).map(\.name) }
    static func perform(_ object: NSObject, _ name: String) -> Bool {
        guard let action = object.accessibilityCustomActions?.first(where: { $0.name == name }), let handler = action.actionHandler else { fatalError("no action \(name) on \(object)") }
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
        let card = find("card", in: host)
        precondition(card.isAccessibilityElement && card.accessibilityTraits.contains(.button), "tap card must be one button element")
        precondition(card.accessibilityLabel == "Title, Subtitle", "card label = \(card.accessibilityLabel ?? "nil")")
        precondition(names(card) == ["Hold"], "card actions = \(names(card))")
        let glyph = find("glyph", in: host)
        precondition(!glyph.isAccessibilityElement && glyph.accessibilityElementsHidden, "unlabeled vector must be hidden")
        precondition(card.accessibilityActivate() && sent.last?.0 == "open", "activating the card must send its tap")
        precondition(perform(card, "Hold") && sent.last?.0 == "peek", "Hold action must send the hold")
        let row = find("row", in: host)
        let delete = find("delete", in: host)
        precondition(!row.isAccessibilityElement, "row with a nested button must stay a container")
        guard let elements = row.accessibilityElements, elements.count == 2, let proxy = elements[0] as? UIAccessibilityElement else { fatalError("row elements = \(String(describing: row.accessibilityElements))") }
        precondition(elements[1] as AnyObject === delete, "nested button must follow the row proxy")
        precondition(proxy.accessibilityLabel == "Row", "proxy must read only static text, got \(proxy.accessibilityLabel ?? "nil")")
        precondition(proxy.accessibilityTraits.contains(.button) && proxy.accessibilityIdentifier == "row", "proxy traits and id")
        let before = sent.count
        precondition(proxy.accessibilityActivate() && sent.count == before + 1 && sent.last?.0 == "open", "proxy must send the row tap")
        let off = find("off", in: host)
        precondition(off.accessibilityTraits.contains(.notEnabled) && off.accessibilityTraits.contains(.selected), "disabled checked traits")
        let quiet = sent.count
        precondition(!off.accessibilityActivate() && sent.count == quiet, "a disabled node must not send its tap")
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
        guard let swipe = swipeActions(swipeWrapper).first(where: { $0.name == "Swipe: next" }), let handler = swipe.actionHandler else { fatalError("enabled button has no swipe action") }
        precondition(handler(swipe) && sent.last?.0 == "next" && sent.last?.1 == ["page": "2"], "enabled swipe must send its action")
        let beforeDisabledSwipe = sent.count
        let disabledSwipe = swipeJSON.replacingOccurrences(of: #""disabled":false"#, with: #""disabled":true"#)
        swipeHost.reconcile(node(disabledSwipe), components: [])
        let disabledWrapper = find("swipe-button", in: swipeHost)
        precondition(disabledWrapper === swipeWrapper, "disabling must keep the mounted button")
        precondition(!swipeActions(disabledWrapper).contains(where: { $0.name == "Swipe: next" }), "disabled button still exposes swipe")
        precondition(!handler(swipe) && sent.count == beforeDisabledSwipe, "the retained swipe action fired after the button was disabled")
        let chip = find("chip", in: host)
        precondition(chip.isAccessibilityElement && chip.accessibilityLabel == "Tea", "drag source must be an element")
        precondition(names(chip) == ["Drop on Seat 1", "Remove from Seat 1", "Drop on Window seat", "Remove from Window seat"], "drag actions = \(names(chip))")
        precondition(perform(chip, "Drop on Seat 1"), "drop action failed")
        precondition(sent.last!.0 == "place" && sent.last!.1 == ["table": "4", "dragPayload": "tea", "dropTarget": "seat_1", "count": "1", "remove": "false"], "drop values = \(sent.last!.1)")
        precondition(perform(chip, "Remove from Window seat"), "remove action failed")
        precondition(sent.last!.1 == ["dragPayload": "tea", "dropTarget": "seat_2", "count": "-1", "remove": "true"], "remove values = \(sent.last!.1)")
        let seat = find("seat_1", in: host)
        let feedback = descendants(seat).filter { $0.accessibilityElementsHidden }
        precondition(feedback.count >= 2, "drop highlight and banner must be hidden from VoiceOver")
        for case let banner as UILabel in feedback { banner.text = "  Seat 1  "; banner.alpha = 1 }
        precondition(seat.accessibilityLabel == "Seat one", "drop banner leaked into label: \(seat.accessibilityLabel ?? "nil")")
        precondition(names(seat).isEmpty && !find("seat_2", in: host).isAccessibilityElement, "drop targets carry no actions of their own")
        let drawer = find("drawer", in: host)
        precondition(names(drawer) == ["Move to closed", "Move to half open"], "snap actions = \(names(drawer))")
        precondition(perform(drawer, "Move to half open"), "snap action failed")
        precondition(sent.last!.0 == "snapped" && sent.last!.1 == ["snapId": "half-open", "x": "120", "y": "0"], "snap values = \(sent.last!.1)")
        precondition(abs(drawer.transform.tx - 120) < 0.5, "Reduce Motion snap must land at once, tx = \(drawer.transform.tx)")
        let pressable = find("pressable", in: host)
        precondition(!pressable.isAccessibilityElement && names(pressable).isEmpty, "press motion alone is not actionable")
        let gear = descendants(find("gear", in: host)).compactMap { $0 as? UIButton }.first
        precondition(gear?.accessibilityLabel == "Settings", "styled icon button label = \(gear?.accessibilityLabel ?? "nil")")
        let spinner = find("spinner", in: host)
        precondition(spinner.layer.animation(forKey: "gofastr.view.spin") == nil, "spin must not run under Reduce Motion")
        reduced = false
        host.reduceMotionStatusDidChange()
        precondition(spinner.layer.animation(forKey: "gofastr.view.spin") != nil, "spin must resume when Reduce Motion turns off")
        reduced = true
        host.reduceMotionStatusDidChange()
        precondition(spinner.layer.animation(forKey: "gofastr.view.spin") == nil, "spin must stop when Reduce Motion turns on")
        host.reconcile(node(tree.replacingOccurrences(of: #""text":"Title""#, with: #""text":"Renamed""#)), components: [])
        precondition(find("card", in: host).accessibilityLabel == "Renamed, Subtitle", "derived label must follow text")
        host.reconcile(node(tree.replacingOccurrences(of: #""id":"card","kind":"vstack","#, with: #""id":"card","kind":"vstack","accessibilityLabel":"Card","#)), components: [])
        precondition(find("card", in: host).accessibilityLabel == "Card", "explicit label must win")
        host.reconcile(node(tree), components: [])
        precondition(find("card", in: host).accessibilityLabel == "Title, Subtitle", "removed explicit label must fall back to text")
        precondition(names(find("chip", in: host)).count == 4, "actions must survive reconcile")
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
        guard let revealed = dragWrap.accessibilityElements, revealed.count == 2 else { fatalError("animated button must appear once visible without re-reconcile: \(String(describing: dragWrap.accessibilityElements))") }
        precondition(revealed[1] as AnyObject === revealBtn, "revealed button must follow the wrapper proxy")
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
          },"children":[{"kind":"text","text":"Locked"}]},
          {"id":"mt_only","kind":"box","gestures":{
            "onMultiTap":{"action":"only","touches":2,"accessibilityLabel":"Unused"}
          },"children":[{"kind":"text","text":"Only"}]}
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
        let mtOnly = find("mt_only", in: mtHost)
        precondition(mtOnly.accessibilityTraits.contains(.button), "onMultiTap-only node must be a button")
        precondition(names(mtOnly).isEmpty, "onMultiTap-only node must not add a custom action: \(names(mtOnly))")
        mtSent.removeAll()
        precondition(mtOnly.accessibilityActivate(), "onMultiTap-only activation was not handled")
        precondition(mtSent.count == 1 && mtSent[0].0 == "only", "onMultiTap-only activation sent \(mtSent)")
        func multiTouchChain(_ wrapper: UIView) -> Bool {
            guard wrapper.isMultipleTouchEnabled, let label = descendants(wrapper).first(where: { $0 is UILabel }) else { return false }
            var cur: UIView? = label.superview
            while let v = cur, v !== wrapper {
                if !v.isMultipleTouchEnabled { return false }
                cur = v.superview
            }
            return true
        }
        precondition(multiTouchChain(mtCustom), "onMultiTap must enable multi-touch from the wrapper to its content")
        let mtStyled = mtJSON.replacingOccurrences(of: #"{"id":"mt_custom","kind":"box","gestures""#, with: #"{"id":"mt_custom","kind":"box","style":{"opacity":0.9},"gestures""#)
        precondition(mtStyled != mtJSON, "style patch fixture did not change the tree")
        mtHost.reconcile(node(mtStyled), components: [])
        precondition(find("mt_custom", in: mtHost) === mtCustom, "a style patch must update the multi-tap wrapper in place")
        precondition(multiTouchChain(mtCustom), "a style-only patch turned multi-touch off on a multi-tap node")
        let staleAction = mtCustom.accessibilityCustomActions?.first
        let mtLocked = mtStyled.replacingOccurrences(of: #"{"id":"mt_custom","kind":"box","style""#, with: #"{"id":"mt_custom","kind":"box","disabled":true,"style""#)
        mtHost.reconcile(node(mtLocked), components: [])
        precondition(find("mt_custom", in: mtHost) === mtCustom, "a disabled patch must update the multi-tap wrapper in place")
        mtSent.removeAll()
        precondition(staleAction?.actionHandler?(staleAction!) == false && mtSent.isEmpty, "a multi-tap custom action ran after its node was disabled: \(mtSent)")
        let mtRemoved = mtStyled.replacingOccurrences(of: #""onMultiTap":{"action":"dec","values":{"delta":"-1"},"touches":2,"accessibilityLabel":"Decrease by 1"}"#, with: #""onHold":{"action":"held"}"#)
        precondition(mtRemoved != mtStyled, "removal fixture did not change the tree")
        mtHost.reconcile(node(mtRemoved), components: [])
        precondition(find("mt_custom", in: mtHost) === mtCustom, "a gesture patch must update the wrapper in place")
        precondition(!mtCustom.isMultipleTouchEnabled, "removing onMultiTap left multi-touch enabled on the wrapper")
        let fingers = (0..<4).map { _ in NSObject() }
        let ids = fingers.map { ObjectIdentifier($0) }
        func tap(_ count: Int, touches: Int?, held: CFTimeInterval = 0.1, multiTap: Bool = true, holdFired: Bool = false, ignored: Bool = false) -> Bool {
            var tr = MobileMultiTapTracker()
            for i in 0..<count {
                tr.begin([(ids[i], CGPoint(x: 10 * i, y: 0))], at: 100, multiTap: multiTap)
            }
            for i in (1..<count).reversed() {
                precondition(!tr.end([ids[i]]), "end reported no fingers left while finger 0 was down")
            }
            precondition(tr.end([ids[0]]), "end did not report the last finger lifting")
            return tr.shouldFire(touches: touches, at: 100 + held, holdFired: holdFired, ignored: ignored)
        }
        precondition(tap(2, touches: nil), "a 2-finger tap must fire the default multi-tap")
        precondition(!tap(1, touches: nil), "one finger must not fire a multi-tap")
        precondition(!tap(2, touches: 3), "two fingers must not fire a 3-finger multi-tap")
        precondition(tap(3, touches: 3), "three fingers must fire a 3-finger multi-tap")
        precondition(!tap(3, touches: 9) && tap(4, touches: 9), "touches above 4 must clamp to 4")
        precondition(tap(2, touches: 1), "touches below 2 must clamp to 2")
        precondition(MobileMultiTapTracker.requiredTouches(nil) == 2 && MobileMultiTapTracker.requiredTouches(0) == 2, "the default multi-tap needs two fingers")
        precondition(tap(2, touches: nil, held: 0.44) && !tap(2, touches: nil, held: 0.5), "the multi-tap window must be 0.45 s")
        precondition(!tap(2, touches: nil, holdFired: true), "a hold that fired must suppress the multi-tap")
        precondition(!tap(2, touches: nil, ignored: true), "a gesture cooldown must suppress the multi-tap")
        precondition(!tap(2, touches: nil, multiTap: false), "without OnMultiTap a second finger must not be tracked")
        var moved = MobileMultiTapTracker()
        moved.begin([(ids[0], .zero), (ids[1], CGPoint(x: 40, y: 0))], at: 5, multiTap: true)
        precondition(MobileMultiTapTracker.movementLimit(dragCancelPt: nil) == 24 && MobileMultiTapTracker.movementLimit(dragCancelPt: 40) == 40, "multi-tap slop must be max(24, dragCancelPt)")
        moved.move([(ids[1], CGPoint(x: 60, y: 0))], limit: 24)
        precondition(!moved.movedTooFar, "20 pt of movement must stay a multi-tap")
        moved.move([(ids[1], CGPoint(x: 70, y: 0))], limit: 24)
        precondition(moved.movedTooFar, "30 pt of movement must end the multi-tap")
        _ = moved.end([ids[0], ids[1]])
        precondition(!moved.shouldFire(touches: nil, at: 5.1, holdFired: false, ignored: false), "a moved touch fired the multi-tap")
        moved.begin([(ids[0], .zero), (ids[1], CGPoint(x: 40, y: 0))], at: 9, multiTap: true)
        _ = moved.end([ids[0], ids[1]])
        precondition(moved.shouldFire(touches: nil, at: 9.1, holdFired: false, ignored: false), "a new touch kept the last touch's movement")
        var held = MobileMultiTapTracker()
        held.begin([(ids[0], .zero)], at: 1, multiTap: true)
        held.holdFired = true
        held.begin([(ids[1], .zero)], at: 1.05, multiTap: true)
        _ = held.end([ids[0], ids[1]])
        precondition(!held.shouldFire(touches: nil, at: 1.1, holdFired: false, ignored: false), "a hold that fired before the second finger allowed the multi-tap")
        var cancelled = MobileMultiTapTracker()
        cancelled.begin([(ids[0], .zero), (ids[1], .zero)], at: 1, multiTap: true)
        precondition(!cancelled.cancel([ids[1]]), "cancel reported no fingers left while one was down")
        precondition(cancelled.end([ids[0]]), "the last lift after a cancel was not reported")
        precondition(!cancelled.shouldFire(touches: nil, at: 1.1, holdFired: false, ignored: false), "a cancelled touch fired the multi-tap")
        var dragged = MobileMultiTapTracker()
        dragged.begin([(ids[0], .zero), (ids[1], .zero)], at: 1, multiTap: true)
        dragged.abandon()
        _ = dragged.end([ids[0], ids[1]])
        precondition(!dragged.shouldFire(touches: nil, at: 1.1, holdFired: false, ignored: false), "a touch that started a drag fired the multi-tap")
        withExtendedLifetime(fingers) {}
        print("PASS: view/v1 accessibility")
    }
}
`

const viewLocalStateChecks = `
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
    static func node(_ json: String) -> MobileViewNode { try! JSONDecoder().decode(MobileViewNode.self, from: Data(json.utf8)) }
    static func patch(_ json: String) -> MobileViewPatch { try! JSONDecoder().decode(MobileViewPatch.self, from: Data(json.utf8)) }
    static func all(_ view: UIView) -> [UIView] { view.subviews + view.subviews.flatMap(all) }
    static func label(_ id: String, in host: UIView) -> String? {
        (all(host).first { $0.accessibilityIdentifier == id && $0 is UILabel } as? UILabel)?.text
    }
    static func tap(_ id: String, in host: UIView) {
        guard let button = all(host).first(where: { $0.accessibilityIdentifier == id && $0 is UIButton }) as? UIButton else { fatalError("no button \(id)") }
        button.sendActions(for: .primaryActionTriggered)
    }
    static func die(in host: UIView) -> UIView {
        guard let view = all(host).first(where: { $0.accessibilityIdentifier == "die" }) else { fatalError("no die") }
        return view
    }
    static func settle(_ seconds: TimeInterval) { RunLoop.main.run(until: Date().addingTimeInterval(seconds)) }
    static func main() {
        let host = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 390, height: 1200))
        host.reducesMotion = { false }
        var clock = 100.0
        host.sequenceClock = { clock }
        var sent: [(String, [String: String])] = []
        host.onAction = { sent.append(($0, $1)) }
        host.reconcile(node(tree()), components: [])
        host.layoutIfNeeded()
        precondition(label("count", in: host) == "5 likes", "count = \(String(describing: label("count", in: host)))")
        precondition(label("details", in: host) == nil, "details must wait for wifi")
        for _ in 0..<3 { tap("plus", in: host) }
        precondition(label("count", in: host) == "7 likes", "after three taps: \(String(describing: label("count", in: host)))")
        precondition(sent.count == 3 && sent.allSatisfy { $0.0 == "like" }, "sent = \(sent)")
        host.reconcile(node(tree()), components: [])
        precondition(label("count", in: host) == "7 likes", "unchanged declaration reset the count")
        host.reconcile(node(tree(likes: 3)), components: [])
        precondition(label("count", in: host) == "3 likes", "server value not taken: \(String(describing: label("count", in: host)))")
        precondition(host.localValue("likes", scope: "#root")?.number == 3, "store value")
        guard let toggle = all(host).first(where: { $0 is UISwitch }) as? UISwitch else { fatalError("no switch") }
        toggle.setOn(true, animated: false)
        toggle.sendActions(for: .valueChanged)
        precondition(label("details", in: host) == "Details", "wifi on must show details")
        precondition(toggle.isOn && host.localValue("wifi", scope: "#root")?.bool == true, "switch state")
        precondition(sent.count == 3, "a local-only switch sent \(sent)")
        tap("opener", in: host)
        guard let panel = all(host).first(where: { $0.accessibilityIdentifier == "sheet" && !$0.isHidden }), let layer = panel.superview else { fatalError("no sheet panel") }
        precondition(!layer.isHidden, "openKey must open the sheet")
        precondition(layer.accessibilityPerformEscape(), "the local sheet must be dismissible")
        settle(0.6)
        precondition(layer.isHidden && host.localValue("open", scope: "#root")?.bool == false, "dismiss must close the sheet")
        precondition(sent.count == 3, "local dismissal sent \(sent)")
        precondition(host.applyPatch(patch(#"{"ops":[{"op":"set-bindings","path":[1],"bindings":{"textTemplate":"{{likes}}!"}}]}"#), components: nil), "set-bindings patch failed")
        precondition(label("count", in: host) == "3!", "patched template = \(String(describing: label("count", in: host)))")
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
        precondition(label("stage", in: host) == "done" && sent.last?.0 == "rolled" && sent.last?.1 == ["die": "1"], "end: stage \(String(describing: label("stage", in: host))), sent \(sent)")
        precondition(!host.sequencesRunning, "finished sequence still runs")
        let final = die(in: host)
        precondition(abs(final.alpha - 0.6) < 0.01 && abs(final.layer.transform.m11 - 1.2) < 0.01, "final pose: alpha \(final.alpha), m11 \(final.layer.transform.m11)")
        tap("roll", in: host)
        clock += 0.1
        tap("roll", in: host)
        clock += 0.65
        host.stepSequences()
        precondition(sent.filter { $0.0 == "rolled" }.count == 1, "a replaced run completed: \(sent)")
        host.dispose()
        precondition(!host.sequencesRunning, "dispose must cancel sequences")
        let reduced = MobileViewTreeHost(frame: CGRect(x: 0, y: 0, width: 390, height: 1200))
        reduced.reducesMotion = { true }
        reduced.sequenceClock = { clock }
        var reducedSent: [(String, [String: String])] = []
        reduced.onAction = { reducedSent.append(($0, $1)) }
        reduced.reconcile(node(tree()), components: [])
        reduced.layoutIfNeeded()
        tap("roll", in: reduced)
        let still = die(in: reduced)
        precondition(abs(still.alpha - 0.6) < 0.01 && CATransform3DIsIdentity(still.layer.transform), "reduced pose: alpha \(still.alpha)")
        reduced.stepSequences()
        precondition(label("stage", in: reduced) == "done" && reducedSent.count == 1 && reducedSent[0].0 == "rolled", "reduced completions: stage \(String(describing: label("stage", in: reduced))), sent \(reducedSent)")
        precondition(!reduced.sequencesRunning, "reduced sequence still runs")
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
        precondition(hideTip.title(for: .normal) == "Hide tip" && !all(hiding).contains { $0 === hideTip }, "the hidden button was rebound: \(String(describing: hideTip.title(for: .normal)))")
        precondition(hidingSent.isEmpty, "a local-only button sent \(hidingSent)")
        hiding.dispose()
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
        precondition(mobileLocalNumberText(0.1 + 0.2) == "0.30000000000000004" && mobileLocalNumberText(1e21) == "1000000000000000000000" &&
                     mobileLocalNumberText(-2.5e-7) == "-0.00000025" && mobileLocalNumberText(7) == "7", "number text")
        let spin = MobileSeq.pose([MobileViewAnimationStep(kind: "spin", durationMs: 100)], at: 0.05)
        precondition(abs(spin.pose.rot - 180) < 0.001 && spin.done == 0, "half a spin = \(spin)")
        print("view local checks passed")
    }
}
`

const viewportCatalystChecks = `
import UIKit
@main enum ViewportChecks {
    static func send(_ wire: String) -> String {
        print(wire)
        fflush(stdout)
        return readLine() ?? ""
    }
    static func send(_ object: [String: Any]) -> String {
        let data = try! JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])
        return send(String(decoding: data, as: UTF8.self))
    }
    static func wait(_ ready: () -> Bool) {
        let deadline = Date().addingTimeInterval(5)
        while !ready() && Date() < deadline { RunLoop.current.run(until: Date().addingTimeInterval(0.01)) }
        precondition(ready(), "The command did not finish")
    }
    static func main() {
        let phone = MobileViewport(size: CGSize(width: 390.4, height: 844.2), scale: 3, idiom: .phone)!
        precondition(phone.width == 390 && phone.height == 844 && phone.scale == 3)
        precondition(phone.orientation == "portrait" && phone.sizeClass == "compact" && phone.deviceClass == "phone")
        let jitter = MobileViewport(size: CGSize(width: 389.6, height: 843.8), scale: 3, idiom: .phone)!
        precondition(jitter == phone, "sub-point layout changes are the same viewport")
        let rotated = MobileViewport(size: CGSize(width: 844, height: 390), scale: 3, idiom: .phone)!
        precondition(rotated != phone && rotated.orientation == "landscape" && rotated.sizeClass == "expanded")
        let pad = MobileViewport(size: CGSize(width: 744, height: 1133), scale: 2, idiom: .pad)!
        precondition(pad.deviceClass == "tablet" && pad.sizeClass == "medium" && pad.orientation == "portrait")
        precondition(MobileViewport.deviceClass(for: .mac) == "desktop")
        precondition(MobileViewport(size: .zero, scale: 2, idiom: .phone) == nil)
        precondition(MobileViewport(size: CGSize(width: 20000, height: 10), scale: 2, idiom: .phone) == nil)
        precondition(MobileViewport(size: CGSize(width: CGFloat.nan, height: 10), scale: 2, idiom: .phone) == nil)
        precondition(MobileViewport(size: CGSize(width: 100, height: 100), scale: 0.5, idiom: .phone)!.scale == 1)
        precondition(MobileViewport(size: CGSize(width: 100, height: 100), scale: 9, idiom: .phone)!.scale == 6)
        precondition(MobileViewport(width: 100, height: 100, scale: 2, deviceClass: "watch") == nil)
        let negotiation = MobileHelloNegotiation(capabilities: ["navigation/v1": "available", "editor/v1": "available", "viewport/v1": "available", ], operations: [:])
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" }, render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: { send($0) }))
        host.viewport = phone
        var connected = false
        host.connect(negotiation) { result in
            precondition(try! result.get().error == nil)
            precondition(host.isConnected && !host.supports(MobileViewport.capability))
            connected = true
        }
        wait { connected }
        var opened = false
        host.command(["kind": "open", "route": "/"]) { result in
            precondition(try! result.get().screen?.title == "Legacy")
            opened = true
        }
        wait { opened }
        var open: [String: Any] = ["kind": "open", "version": 1, "route": "/"]
        precondition(!MobileViewport.attach(rotated, to: &open, negotiated: [:]), "open waits for Go to accept viewport/v1")
        precondition(MobileViewport.attach(rotated, to: &open, negotiated: ["viewport/v1": "available"]))
        precondition(send(open) == "ok")
        var collection: [String: Any] = ["kind": "open-collection", "version": 1, "route": "/"]
        precondition(MobileViewport.attach(rotated, to: &collection, negotiated: ["viewport/v1": "available"]))
        precondition(send(collection) == "ok")
        var action: [String: Any] = ["kind": "action"]
        precondition(!MobileViewport.attach(pad, to: &action, negotiated: ["viewport/v1": "available"]))
        precondition(action["viewport"] == nil)
        precondition(send(["kind": "viewport", "version": 1, "instance": "screen", "viewRevision": 3, "viewport": pad.wire]) == "ok")
    }
}
`

const toastSpacerSwipeChecks = `
import UIKit
@main enum ToastSpacerSwipeChecks {
    static func send(_ wire: String) -> String {
        print(wire)
        fflush(stdout)
        return readLine() ?? ""
    }
    static func wait(_ ready: () -> Bool) {
        let deadline = Date().addingTimeInterval(5)
        while !ready() && Date() < deadline { RunLoop.current.run(until: Date().addingTimeInterval(0.01)) }
        precondition(ready(), "The command did not finish")
    }
    static func all(_ view: UIView) -> [UIView] { view.subviews + view.subviews.flatMap(all) }
    static func main() {
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" }, render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: { send($0) }))
        var connected = false
        host.connect(MobileHelloNegotiation(capabilities: [
            "navigation/v1": "available", "editor/v1": "available", "view/v1": "available",
            "announcement/v1": "available", "haptics/v1": "available",
        ], operations: [:])) { result in
            precondition(try! result.get().error == nil)
            connected = true
        }
        wait { connected }
        var opened: MobileReply?
        host.command(["kind": "open", "route": "/"]) { result in opened = try! result.get() }
        wait { opened != nil }
        guard let reply = opened, let screen = reply.screen else { fatalError("missing screen") }
        let controller = NativeScreenController(screen, host: host, reply: reply)
        controller.loadViewIfNeeded()
        controller.view.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        controller.view.layoutIfNeeded()
        controller.viewWillAppear(false)
        controller.viewDidAppear(false)
        controller.view.layoutIfNeeded()

        guard let scroll = all(controller.view).compactMap({ $0 as? MobileScrollView }).first else {
            fatalError("vertical scroll view missing")
        }
        precondition(controller.contentScrollView(for: .top) === scroll, "view-tree controller must register primaryVerticalScrollView for large titles")

        // Popping back restores the scroll registration immediately in viewWillAppear.
        controller.viewWillDisappear(false)
        controller.viewWillAppear(false)
        controller.view.layoutIfNeeded()
        guard let restoredScroll = all(controller.view).compactMap({ $0 as? MobileScrollView }).first else {
            fatalError("vertical scroll view missing after reappear")
        }
        precondition(controller.contentScrollView(for: .top) === restoredScroll, "reappearing view-tree controller must re-register primaryVerticalScrollView")

        // Spacer absorbs extra height inside a 320pt board column so the header stays pinned at the top.
        guard let column = all(controller.view).first(where: { $0.accessibilityIdentifier == "board-review" }),
              let header = all(controller.view).first(where: { $0.accessibilityIdentifier == "header-row" }) else {
            fatalError("board column or header missing")
        }
        let headerInColumn = header.convert(header.bounds, to: column)
        precondition(column.bounds.height >= 319, "board column minHeight not applied: \(column.bounds.height)")
        precondition(headerInColumn.height < 52 && headerInColumn.minY < 20, "header stretched instead of spacer: \(headerInColumn)")

        // Horizontal ViewMotion pan cancels tap touches and requires failure of the vertical scroll pan.
        guard let swipeCard = all(controller.view).first(where: { $0.accessibilityIdentifier == "swipe-card" }),
              let motionPan = (swipeCard.gestureRecognizers ?? []).compactMap({ $0 as? UIPanGestureRecognizer }).first else {
            fatalError("swipe-card motion pan recognizer missing")
        }
        precondition(motionPan.cancelsTouchesInView, "horizontal motion pan must cancel tap touches")
        guard let del = motionPan.delegate else { fatalError("motion pan missing delegate") }
        let requires = del.gestureRecognizer?(motionPan, shouldBeRequiredToFailBy: restoredScroll.panGestureRecognizer) ?? false
        precondition(requires, "vertical scroll pan must wait for horizontal motion pan failure")
        guard let disabledCard = all(controller.view).first(where: { $0.accessibilityIdentifier == "disabled-swipe" }),
              let disabledPan = (disabledCard.gestureRecognizers ?? []).compactMap({ $0 as? UIPanGestureRecognizer }).first else {
            fatalError("disabled-swipe motion pan recognizer missing")
        }
        precondition(!disabledPan.isEnabled, "disabled motion node must disable its pan recognizer")

        // View-tree announcements render a visible toast pill when status is unmounted.
        guard let copyBtn = all(controller.view).compactMap({ $0 as? UIButton }).first(where: { $0.title(for: .normal) == "Copy" }) else {
            fatalError("copy button missing")
        }
        copyBtn.sendActions(for: .primaryActionTriggered)
        wait {
            guard let toast = all(controller.view).first(where: { $0.accessibilityIdentifier == "native.announcement-toast" }) else { return false }
            let labels = all(toast).compactMap { $0 as? UILabel }
            return toast.alpha > 0.5 && labels.contains { $0.text == "Link copied" }
        }
        controller.viewWillDisappear(false)
        if let toast = all(controller.view).first(where: { $0.accessibilityIdentifier == "native.announcement-toast" }) {
            precondition(toast.alpha == 0, "announcement toast must hide on disappear")
        }
    }
}
`
