package canvas_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/extension/canvas"
)

// TestCanvasUIKitAccessibility mounts the UIKit adapter in real UIKit (Mac
// Catalyst) and checks the elements VoiceOver would be offered for a scene
// with hit regions and for a static scene, plus Reduce Motion handling. It
// does not run VoiceOver itself.
func TestCanvasUIKitAccessibility(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: compiles the UIKit renderer")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("UIKit checks require macOS")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("Xcode unavailable")
	}
	interactive, err := canvas.Block("meter", rich(), destinations())
	if err != nil {
		t.Fatal(err)
	}
	static, err := canvas.Block("icon", canvas.NewScene(24, 24).WithLabel("Settings").
		AddLayer(canvas.NewLayer("icon", canvas.Circle(12, 12, 9).Stroked("#111827", 2))), nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	fixture := filepath.Join(dir, "fixture.json")
	data, err := json.Marshal(map[string]string{"interactive": interactive.Payload, "static": static.Payload})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixture, data, 0o600); err != nil {
		t.Fatal(err)
	}
	const program = `import UIKit

@main
enum CanvasAccessibilityChecks {
    static func animated(_ layer: CALayer) -> Bool {
        if !(layer.animationKeys() ?? []).isEmpty { return true }
        return (layer.sublayers ?? []).contains(where: animated)
    }

    static func main() throws {
        let fixture = try JSONDecoder().decode([String: String].self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        var reduced = true
        var emitted: [String] = []
        let canvas = try GofastrCanvasView(payload: fixture["interactive"]!, emit: { emitted.append($0) })
        canvas.reducesMotion = { reduced }
        let host = canvas.view
        host.frame = CGRect(x: 0, y: 0, width: 200, height: 200)
        host.layoutIfNeeded()

        // A summary image, then one button per hit region in visual reading order
        // (matching Full Keyboard Access Tab order: badge at (10,10) precedes details at (20,20)).
        precondition(!host.isAccessibilityElement, "a scene with hit regions must be a container")
        guard let elements = host.accessibilityElements, elements.count == 3,
              let summary = elements[0] as? UIAccessibilityElement,
              let badge = elements[1] as? UIButton, let details = elements[2] as? UIButton else {
            fatalError("elements = \(String(describing: host.accessibilityElements))")
        }
        precondition(summary.accessibilityLabel == "Speed 72 percent" && summary.accessibilityTraits == .image, "summary image")
        precondition(summary.accessibilityFrameInContainerSpace == host.bounds, "summary frame")
        precondition(details.isAccessibilityElement && details.accessibilityTraits.contains(.button), "region traits")
        precondition(details.accessibilityLabel == "Open speed details" && badge.accessibilityLabel == "Live status", "region labels")
        precondition(details.accessibilityIdentifier == "native.canvas.region.details", "region id")
        precondition(badge.accessibilityIdentifier == "native.canvas.region.badge", "badge id")
        precondition(details.frame == CGRect(x: 20, y: 20, width: 160, height: 160), "details frame = \(details.frame)")
        precondition(badge.frame == CGRect(x: 10, y: 10, width: 48, height: 24), "badge frame = \(badge.frame)")
        // Subviews stay in declaration z-order so the later badge sits above details for touches.
        precondition(host.subviews.last === badge, "later overlapping region must stay on top in z-order")
        // Full Keyboard Access (Space/Return) sends .primaryActionTriggered; VoiceOver calls accessibilityActivate().
        details.sendActions(for: .primaryActionTriggered)
        precondition(emitted == ["details"], "primaryActionTriggered must emit the region key, got \(emitted)")
        precondition(badge.accessibilityActivate() && emitted == ["details", "badge"], "accessibilityActivate must emit the region key, got \(emitted)")

        // Updating with the same region keys reuses the UIButton instances so keyboard focus survives.
        try canvas.update(payload: fixture["interactive"]!, emit: { emitted.append($0) })
        guard let updatedElements = host.accessibilityElements, updatedElements.count == 3,
              let updatedBadge = updatedElements[1] as? UIButton, let updatedDetails = updatedElements[2] as? UIButton else {
            fatalError("updated elements = \(String(describing: host.accessibilityElements))")
        }
        precondition(updatedBadge === badge && updatedDetails === details, "region buttons must be reused across updates")

        // Region frames follow the fitted scene when the view resizes.
        host.frame = CGRect(x: 0, y: 0, width: 400, height: 400)
        host.layoutIfNeeded()
        precondition(details.frame == CGRect(x: 40, y: 40, width: 320, height: 320), "resized frame = \(details.frame)")
        precondition(summary.accessibilityFrameInContainerSpace == host.bounds, "resized summary frame")

        // Animations follow the Reduce Motion setting as it changes.
        precondition(!animated(host.layer), "no animation may run under Reduce Motion")
        reduced = false
        NotificationCenter.default.post(name: UIAccessibility.reduceMotionStatusDidChangeNotification, object: nil)
        precondition(animated(host.layer), "animations must resume when Reduce Motion turns off")
        reduced = true
        NotificationCenter.default.post(name: UIAccessibility.reduceMotionStatusDidChangeNotification, object: nil)
        precondition(!animated(host.layer), "animations must stop when Reduce Motion turns on")

        canvas.dispose()
        details.sendActions(for: .primaryActionTriggered)
        _ = details.accessibilityActivate()
        precondition(emitted == ["details", "badge"] && host.accessibilityElements == nil, "a disposed canvas must not emit")
        NotificationCenter.default.post(name: UIAccessibility.reduceMotionStatusDidChangeNotification, object: nil)

        // A static scene is one labeled image.
        let still = try GofastrCanvasView(payload: fixture["static"]!, emit: { _ in })
        precondition(still.view.isAccessibilityElement && still.view.accessibilityLabel == "Settings", "static label")
        precondition(still.view.accessibilityTraits == .image && still.view.accessibilityElements == nil, "static traits")
        print("PASS: canvas accessibility")
    }
}
`
	runCanvasCatalyst(t, dir, program, fixture)
}

// runCanvasCatalyst compiles the UIKit renderer, the canvas adapter and
// program for Mac Catalyst, then runs it inside an app bundle.
func runCanvasCatalyst(t *testing.T, dir, program string, arguments ...string) {
	t.Helper()
	sdkOutput, err := exec.Command("xcrun", "--sdk", "macosx", "--show-sdk-path").Output()
	if err != nil {
		t.Skipf("macOS SDK unavailable: %v", err)
	}
	sdk := strings.TrimSpace(string(sdkOutput))
	renderer, err := filepath.Glob(filepath.Join("..", "..", "render", "ios", "*.swift"))
	if err != nil || len(renderer) == 0 {
		t.Fatalf("locate UIKit sources: %v", err)
	}
	contents := filepath.Join(dir, "CanvasChecks.app", "Contents")
	if err := os.MkdirAll(filepath.Join(contents, "MacOS"), 0o700); err != nil {
		t.Fatal(err)
	}
	const info = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>dev.gofastr.canvas-checks</string>
<key>CFBundleExecutable</key><string>CanvasChecks</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(info), 0o600); err != nil {
		t.Fatal(err)
	}
	checks := filepath.Join(dir, "CanvasChecks.swift")
	if err := os.WriteFile(checks, []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x86_64"
	}
	executable := filepath.Join(contents, "MacOS", "CanvasChecks")
	args := []string{"--sdk", "macosx", "swiftc", "-parse-as-library", "-sdk", sdk,
		"-target", arch + "-apple-ios16.0-macabi",
		"-F", filepath.Join(sdk, "System", "iOSSupport", "System", "Library", "Frameworks"),
		"-module-cache-path", filepath.Join(dir, "module-cache"), "GofastrCanvas.swift", checks}
	args = append(args, renderer...)
	args = append(args, "-o", executable)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	if output, err := exec.CommandContext(ctx, "xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile canvas UIKit check: %v\n%s", err, output)
	}
	run, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	output, err := exec.CommandContext(run, executable, arguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("run canvas UIKit check: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "PASS: canvas accessibility") {
		t.Fatalf("unexpected output: %s", output)
	}
}

// TestCanvasAccessibilitySourceContracts pins adapter rules that need a
// device or emulator to exercise: TalkBack node roles, the system animator
// scale and Reduce Motion observation.
func TestCanvasAccessibilitySourceContracts(t *testing.T) {
	read := func(name string) string {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	require := func(name, source string, tokens ...string) {
		for _, token := range tokens {
			if !strings.Contains(source, token) {
				t.Errorf("%s no longer contains %q", name, token)
			}
		}
	}
	java := read("GofastrCanvas.java")
	require("GofastrCanvas.java", java,
		`info.setClassName("android.widget.Button")`,
		`info.setClassName("android.widget.ImageView")`,
		"view.setImportantForAccessibility(IMPORTANT_FOR_ACCESSIBILITY_YES)",
		"view.setFocusable(true)",
		"view.setClickable(true)",
		`host.identifyView(view, "native.canvas.region." + key)`,
		"!ValueAnimator.areAnimatorsEnabled()",
		"ValueAnimator.registerDurationScaleChangeListener",
		"ValueAnimator.unregisterDurationScaleChangeListener",
	)
	require("GofastrCanvas.java animator scale lifecycle", strings.Join(strings.Fields(java), " "),
		"void dispose() { disposed = true; unwatchAnimatorScale();",
		"void onAttachedToWindow() { super.onAttachedToWindow(); watchAnimatorScale();",
		"void onDetachedFromWindow() { unwatchAnimatorScale();",
		"listener = scale -> post(() -> { if (disposed) return; if (!suspended) play(); invalidate();",
	)
	swift := read("GofastrCanvas.swift")
	if got := strings.Count(swift, "UIAccessibility.isReduceMotionEnabled"); got != 1 {
		t.Errorf("GofastrCanvas.swift must read Reduce Motion only through reducesMotion, found %d direct reads", got)
	}
	require("GofastrCanvas.swift", swift,
		"NotificationCenter.default.removeObserver(self, name: UIAccessibility.reduceMotionStatusDidChangeNotification",
		"button.accessibilityTraits = .button",
		".primaryActionTriggered",
		"override func accessibilityActivate() -> Bool",
	)
	require("GofastrCanvas.swift Reduce Motion observer", strings.Join(strings.Fields(swift), " "),
		"NotificationCenter.default.addObserver(self, selector: #selector(reduceMotionStatusDidChange), name: UIAccessibility.reduceMotionStatusDidChangeNotification",
	)
	js := read("canvas.js")
	require("canvas.js", js,
		"(prefers-reduced-motion: reduce)",
		"document.createElement('button')",
		"button.setAttribute('aria-label', region.label)",
		"surface.setAttribute('role', 'img')",
		"surface.setAttribute('aria-hidden', 'true')",
	)
}
