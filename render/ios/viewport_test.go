package ios

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// TestViewportSwiftContract runs the UIKit viewport model and checks that
// every viewport it puts on the wire decodes as a nativeui command and is
// already normalized the way the Go runtime would normalize it.
func TestViewportSwiftContract(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`"viewport/v1": "available"`,
			"MobileViewport.attach(viewport, to: &payload, negotiated: routeCapabilities)",
			"override func viewWillTransition(to size: CGSize, with coordinator: UIViewControllerTransitionCoordinator)",
			"observeViewport()",
			"refreshViewTree(viewportChange: true)",
			`kind = "viewport"`,
		},
		"GofastrViewport.swift": {
			`static let capability = "viewport/v1"`,
			"window.traitCollection.displayScale",
			"UIDevice.current.userInterfaceIdiom",
			`command(["kind": "viewport", "viewport": viewport.wire])`,
		},
	}, "%s lost viewport/v1 wiring")
	runUIKitCatalystCommandChecks(t, viewportCatalystChecks, func(line string) (string, error) {
		decoder := json.NewDecoder(bytes.NewReader([]byte(line)))
		decoder.DisallowUnknownFields()
		var command nativeui.Command
		if err := decoder.Decode(&command); err != nil {
			return "", fmt.Errorf("decode %s: %w", line, err)
		}
		reported := command.Viewport
		if command.Hello != nil {
			reported = command.Hello.Viewport
		}
		if reported == nil {
			return "", errors.New("command has no viewport: " + line)
		}
		normalized, err := nativeui.NormalizeViewport(*reported)
		if err != nil {
			return "", fmt.Errorf("viewport %+v: %w", *reported, err)
		}
		if normalized != *reported {
			return "", fmt.Errorf("viewport %+v normalizes to %+v", *reported, normalized)
		}
		return "ok", nil
	})
}

const viewportCatalystChecks = `
import UIKit

@main enum ViewportChecks {
    static func send(_ object: [String: Any]) -> String {
        let data = try! JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])
        print(String(decoding: data, as: UTF8.self))
        fflush(stdout)
        return readLine() ?? ""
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

        var hello: [String: Any] = ["kind": "hello", "version": 1, "hello": [
            "minimum": 1, "maximum": 1, "renderer": "uikit",
            "capabilities": ["navigation/v1": "available", "editor/v1": "available", "viewport/v1": "available"],
        ]]
        precondition(MobileViewport.attach(phone, to: &hello, negotiated: nil))
        precondition(send(hello) == "ok")

        var legacy: [String: Any] = ["kind": "hello", "hello": ["capabilities": ["navigation/v1": "available"]]]
        precondition(!MobileViewport.attach(phone, to: &legacy, negotiated: nil))
        precondition((legacy["hello"] as! [String: Any])["viewport"] == nil, "a hello without viewport/v1 has no viewport")

        var open: [String: Any] = ["kind": "open", "version": 1, "route": "/"]
        precondition(!MobileViewport.attach(rotated, to: &open, negotiated: [:]), "open waits for Go to accept viewport/v1")
        precondition(MobileViewport.attach(rotated, to: &open, negotiated: ["viewport/v1": "available"]))
        precondition(send(open) == "ok")

        var action: [String: Any] = ["kind": "action"]
        precondition(!MobileViewport.attach(pad, to: &action, negotiated: ["viewport/v1": "available"]))
        precondition(action["viewport"] == nil)

        precondition(send(["kind": "viewport", "version": 1, "instance": "screen", "viewRevision": 3, "viewport": pad.wire]) == "ok")
    }
}
`
