package ios

import (
	"bytes"
	"context"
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
	t.Parallel()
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
	app, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
		if !request.Viewport.IsZero() {
			return nativeui.Screen{}, errors.New("legacy open received a viewport")
		}
		return nativeui.Screen{Title: "Legacy", Text: "Connected without viewport."}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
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
				receipt := nativeui.Reply{Version: nativeui.ProtocolVersion,
					Error: &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid capability "viewport/v1"`}}
				raw, err := json.Marshal(receipt)
				return string(raw), err
			}
			return runtime.CommandJSON(t.Context(), line)
		}
		if command.Connection != "" {
			if command.Kind != "open" || command.Viewport != nil {
				return "", fmt.Errorf("unexpected command for legacy runtime: %s", line)
			}
			return runtime.CommandJSON(t.Context(), line)
		}
		reported := command.Viewport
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
	if legacyHellos != 2 {
		t.Fatalf("legacy runtime received %d hellos, want two", legacyHellos)
	}
}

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
        while !ready() && Date() < deadline {
            RunLoop.current.run(until: Date().addingTimeInterval(0.01))
        }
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

        let negotiation = MobileHelloNegotiation(capabilities: [
            "navigation/v1": "available", "editor/v1": "available", "viewport/v1": "available",
        ], operations: [:])
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
            command: { send($0) }))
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
