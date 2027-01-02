//gofastr:test-reads render/ios/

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
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func TestIOSAdapterCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("slow: typechecks the UIKit renderer")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("UIKit compilation requires macOS and Xcode")
	}
	if _, err := swiftcheck.SDKPath("iphonesimulator"); err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
	}
	dir := t.TempDir()
	catalog := filepath.Join(dir, "CanvasCatalog.swift")
	mustErr(t, os.WriteFile(catalog, []byte("func installCanvas() { MobileComponentExtensions.install([GofastrCanvasComponent.self]) }\n"), 0o600))
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSSimulatorSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	mustErrf(t, err, "prepare UIKit simulator renderer")
	if _, err := pre.CompileExtras(t.Context(), dir, true, nil, catalog, "GofastrCanvas.swift"); err != nil {
		t.Fatalf("compile UIKit adapter with renderer: %v", err)
	}
}

//gofastr:ci-uikit
func TestCanvasUIKitAccessibility(t *testing.T) {
	t.Parallel()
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
	mustErr(t, err)
	static, err := canvas.Block("icon", canvas.NewScene(24, 24).WithLabel("Settings").
		AddLayer(canvas.NewLayer("icon", canvas.Circle(12, 12, 9).Stroked("#111827", 2))), nil)
	mustErr(t, err)
	dir := t.TempDir()
	fixture := filepath.Join(dir, "fixture.json")
	data, err := json.Marshal(map[string]string{"interactive": interactive.Payload, "static": static.Payload})
	mustErr(t, err)
	mustErr(t, os.WriteFile(fixture, data, 0o600))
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

func runCanvasCatalyst(t *testing.T, dir, program string, arguments ...string) {
	t.Helper()
	spec, err := swiftcheck.MacCatalystSpec(t, swiftcheck.SourcesFromFS(t, renderios.Sources))
	if err != nil {
		t.Skipf("macOS SDK unavailable: %v", err)
	}
	contents := filepath.Join(dir, "CanvasChecks.app", "Contents")
	mustErr(t, os.MkdirAll(filepath.Join(contents, "MacOS"), 0o700))
	const info = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>dev.gofastr.canvas-checks</string>
<key>CFBundleExecutable</key><string>CanvasChecks</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
</dict></plist>`
	mustErr(t, os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(info), 0o600))
	checks := filepath.Join(dir, "CanvasChecks.swift")
	mustErr(t, os.WriteFile(checks, []byte(program), 0o600))
	executable := filepath.Join(contents, "MacOS", "CanvasChecks")
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	pre, err := swiftcheck.Prepare(ctx, t, spec)
	mustErrf(t, err, "compile canvas UIKit check")
	mustErrf(t, pre.LinkExecutable(ctx, dir, executable, true, nil, "GofastrCanvas.swift", checks), "compile canvas UIKit check")
	run, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	output, err := exec.CommandContext(run, executable, arguments...).CombinedOutput()
	mustErrIf(t, err != nil, "run canvas UIKit check: %v\n%s", err, output)
	mustErrIf(t, !strings.Contains(string(output), "PASS: canvas accessibility"), "unexpected output: %s", output)
}
