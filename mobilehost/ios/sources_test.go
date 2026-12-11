package ios

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func TestTrustedOriginAndLocalRoutePolicy(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Swift execution requires macOS")
	}
	compiler, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("Swift compiler is unavailable")
	}
	source, err := Sources.ReadFile("GofastrServiceOrigin.swift")
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	main := filepath.Join(directory, "main.swift")
	harness := `
let policy = GofastrServiceOrigin(url: URL(string: "gofastr://app")!)
let current = URL(string: "gofastr://app/notes")!
precondition(policy.permits(mainFrame: true, scheme: "gofastr", host: "app", port: 0, current: current))
precondition(!policy.permits(mainFrame: false, scheme: "gofastr", host: "app", port: 0, current: current))
precondition(!policy.permits(mainFrame: true, scheme: "https", host: "app", port: 0, current: current))
precondition(!policy.permits(mainFrame: true, scheme: "gofastr", host: "other", port: 0, current: current))
precondition(!policy.permits(mainFrame: true, scheme: "gofastr", host: "app", port: 443, current: current))
precondition(!policy.permits(mainFrame: true, scheme: "gofastr", host: "app", port: 0, current: nil))
precondition(!policy.permits(mainFrame: true, scheme: "gofastr", host: "app", port: 0, current: URL(string: "https://app/notes")!))
precondition(!policy.permits(mainFrame: true, scheme: "gofastr", host: "app", port: 0, current: URL(string: "gofastr://app:444/notes")!))
precondition(policy.destination("/notes/123?view=active")?.host == "app")
for route in ["", "notes", "//example.com/notes", "https://example.com/notes", "/notes\\escape", "/notes\n", String(repeating: "/", count: 2049)] {
    precondition(policy.destination(route) == nil, "admitted unsafe route")
}
print("trusted service origin and local route policy passed")
`
	if err := os.WriteFile(main, append(source, []byte(harness)...), 0o600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(directory, "policy")
	if output, err := exec.Command(compiler, "-O", main, "-o", binary).CombinedOutput(); err != nil {
		t.Fatalf("compile: %v\n%s", err, output)
	}
	if output, err := exec.Command(binary).CombinedOutput(); err != nil {
		t.Fatalf("policy: %v\n%s", err, output)
	}
}

func TestWebViewServiceBridgeLifecycleAndPolicy(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Swift execution requires macOS")
	}
	compiler, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("Swift compiler is unavailable")
	}
	directory := t.TempDir()
	var sources []string
	for _, name := range []string{"GofastrServiceOrigin.swift", "GofastrWebViewServiceBridge.swift"} {
		data, err := Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(directory, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, path)
	}
	mainPath := filepath.Join(directory, "main.swift")
	if err := os.WriteFile(mainPath, []byte(webViewBridgeChecks), 0o600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(directory, "bridge-checks")
	args := append([]string{"-O", "-parse-as-library"}, sources...)
	args = append(args, mainPath, "-o", binary)
	if output, err := exec.Command(compiler, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile bridge checks: %v\n%s", err, output)
	}
	if output, err := exec.Command(binary).CombinedOutput(); err != nil {
		t.Fatalf("bridge checks: %v\n%s", err, output)
	}
}

func TestWebViewServiceAdapterTypechecksWithoutBindings(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("WebKit SDK requires Xcode on macOS")
	}
	sdk, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").Output()
	if err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
	}
	architecture := "arm64"
	if runtime.GOARCH == "amd64" {
		architecture = "x86_64"
	}
	directory := t.TempDir()
	stub := filepath.Join(directory, "Runner.swift")
	if err := os.WriteFile(stub, []byte(`import UIKit
public final class GofastrServiceRunner {
    public init(presenter: UIViewController, openRoute: @escaping (String) -> Bool) {}
    public static func capabilities() -> [String: String] { [:] }
    public func perform(requestJSON: String, completion: @escaping (String) -> Void) {}
    public func cancel() {}
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--sdk", "iphonesimulator", "swiftc", "-parse-as-library", "-typecheck", "-target", architecture + "-apple-ios16.0-simulator", "-sdk", strings.TrimSpace(string(sdk)), stub}
	entries, err := Sources.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		source, err := Sources.ReadFile(entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		destination := filepath.Join(directory, entry.Name())
		if err := os.WriteFile(destination, source, 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, destination)
	}
	if output, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("WebView service adapter: %v\n%s", err, output)
	}
}

func TestWebViewServiceAdapterTypechecksWithServiceRunner(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("WebKit SDK requires Xcode on macOS")
	}
	sdk, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").Output()
	if err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
	}
	architecture := "arm64"
	if runtime.GOARCH == "amd64" {
		architecture = "x86_64"
	}
	directory := t.TempDir()
	args := []string{"--sdk", "iphonesimulator", "swiftc", "-parse-as-library", "-typecheck", "-target", architecture + "-apple-ios16.0-simulator", "-sdk", strings.TrimSpace(string(sdk))}
	for _, set := range []struct {
		dir string
		fs  interface {
			ReadDir(string) ([]os.DirEntry, error)
			ReadFile(string) ([]byte, error)
		}
	}{
		{"renderer", renderios.Sources},
		{"host", Sources},
	} {
		outDir := filepath.Join(directory, set.dir)
		if err := os.MkdirAll(outDir, 0o700); err != nil {
			t.Fatal(err)
		}
		entries, err := set.fs.ReadDir(".")
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".swift") {
				continue
			}
			data, err := set.fs.ReadFile(entry.Name())
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(outDir, entry.Name())
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			args = append(args, path)
		}
	}
	if output, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("WebView service adapter with real runner: %v\n%s", err, output)
	}
}

const webViewBridgeChecks = `
import Foundation

final class FakeRunner: GofastrWebViewServicePerforming {
    var performed: [String] = []
    var cancelCount = 0
    var pendingCompletion: ((String) -> Void)?
    var synchronousReply: String?

    func perform(requestJSON: String, completion: @escaping (String) -> Void) {
        performed.append(requestJSON)
        if let reply = synchronousReply {
            completion(reply)
            return
        }
        pendingCompletion = completion
    }

    func cancel() {
        cancelCount += 1
    }

    func finish(_ json: String) {
        let completion = pendingCompletion
        pendingCompletion = nil
        completion?(json)
    }
}

@main struct BridgeChecks {
    static func main() {
        let origin = GofastrServiceOrigin(url: URL(string: "gofastr://app")!)
        var currentURL: URL? = URL(string: "gofastr://app/notes")!
        var runnerCaps: [String: String] = [
            "browser/v1": "available",
            "calendar/v1": "available",
            "location/v1": "available",
            "network/v1": "available",
            "deviceinfo/v1": "available",
            "notifications/v1": "available",
            "sharing/v1": "available",
            "clipboard/v1": "available",
            "contacts/v1": "available",
            "audio/v1": "available",
            "iap/v1": "available",
            "push/v1": "available",
            "ar/v1": "available",
            "open-url/v1": "available",
            "secure-storage/v1": "available",
            "speech-recognition/v1": "available",
            "text-to-speech/v1": "available",
            "scanner/v1": "available",
            "oauth-web-login/v1": "available",
            "sign-in-with-apple/v1": "available",
            "widgets/v1": "available",
            "incoming-shares/v1": "available",
            "background-refresh/v1": "available"
        ]
        let runner = FakeRunner()
        let session = GofastrWebViewServiceSession(
            origin: origin,
            capabilitiesProvider: { runnerCaps },
            currentURL: { currentURL },
            runner: runner
        )

        func send(_ body: Any, mainFrame: Bool = true, scheme: String = "gofastr", host: String = "app", port: Int = 0) -> (Any?, String?) {
            var got: (Any?, String?) = (nil, nil)
            var count = 0
            session.handle(mainFrame: mainFrame, scheme: scheme, host: host, port: port, body: body) { value, error in
                count += 1
                got = (value, error)
            }
            precondition(count == 1, "expected immediate single reply")
            return got
        }

        func admit(_ serviceID: String, _ request: [String: Any], expectedGeneration: Int? = nil) -> String {
            let envelope: [String: Any] = [
                "status": 200,
                "url": "gofastr://app/_mobile/actions",
                "body": "e30=",
                "iosService": ["serviceId": serviceID, "service": request],
            ]
            let data = try! JSONSerialization.data(withJSONObject: envelope)
            let raw = String(data: data, encoding: .utf8)!
            let sanitized = session.observeGoReply(raw, expectedGeneration: expectedGeneration)
            precondition(!sanitized.contains("iosService"), "iosService metadata leaked to JS: \(sanitized)")
            return sanitized
        }

        func retire(_ serviceID: String, expectedGeneration: Int? = nil) {
            let envelope: [String: Any] = [
                "status": 200,
                "url": "gofastr://app/_mobile/actions",
                "body": "e30=",
                "iosService": ["serviceId": serviceID],
            ]
            let data = try! JSONSerialization.data(withJSONObject: envelope)
            let raw = String(data: data, encoding: .utf8)!
            let sanitized = session.observeGoReply(raw, expectedGeneration: expectedGeneration)
            precondition(!sanitized.contains("iosService"), "iosService retirement leaked to JS: \(sanitized)")
        }

        var admissionSeq = 0
        func nextID(_ prefix: String) -> String {
            admissionSeq += 1
            return "\(prefix)-\(admissionSeq)"
        }

        // 1. Discovery exposes per-capability and per-operation facts while filtering UIKit-only capabilities and IAP.
        let (discVal, discErr) = send(["kind": "capabilities"])
        precondition(discErr == nil)
        let discovery = discVal as! [String: Any]
        precondition(discovery["browser/v1"] as? String == "available")
        precondition(discovery["calendar/v1"] as? String == "available")
        precondition(discovery["location/v1"] as? String == "available")
        precondition(discovery["network/v1"] as? String == "available")
        precondition(discovery["deviceinfo/v1"] as? String == "available")
        precondition(discovery["notifications/v1"] as? String == "available")
        precondition(discovery["sharing/v1"] as? String == "available")
        precondition(discovery["clipboard/v1"] as? String == "available")
        precondition(discovery["contacts/v1"] as? String == "available")
        precondition(discovery["audio/v1"] as? String == "available")
        precondition(discovery["iap/v1"] as? String == "unavailable")
        for uikitOnly in ["push/v1", "ar/v1", "open-url/v1", "secure-storage/v1", "speech-recognition/v1", "text-to-speech/v1", "scanner/v1", "oauth-web-login/v1", "sign-in-with-apple/v1", "widgets/v1", "incoming-shares/v1", "background-refresh/v1"] {
            precondition(discovery[uikitOnly] == nil, "leaked UIKit-only capability: \(uikitOnly)")
        }
        let ops = discovery["operations"] as! [String: [String]]
        precondition(ops["browser/v1"] == ["open"])
        precondition(ops["calendar/v1"] == ["status", "add", "read", "edit", "calendars", "update", "delete"])
        precondition(ops["location/v1"] == ["status", "authorize", "current", "track"])
        precondition(ops["network/v1"] == ["status"])
        precondition(ops["deviceinfo/v1"] == ["info", "battery"])
        precondition(ops["notifications/v1"] == ["status", "schedule", "cancel"])
        precondition(ops["sharing/v1"] == ["text", "files"])
        precondition(ops["clipboard/v1"] == ["write"])
        precondition(ops["contacts/v1"] == ["single-phone", "single-email", "single-postal", "session"])
        precondition(ops["iap/v1"] == nil)

        // Direct operations query matches.
        let (opsVal, opsErr) = send(["kind": "operations"])
        precondition(opsErr == nil && (opsVal as? [String: [String]]) == ops)

        // 2. Rejected origins and subframes never reach discovery or runner.
        let untrustedReq: [String: Any] = ["id": "s1", "browser": ["url": "https://example.com"]]
        _ = admit("admitted-for-origin-test", untrustedReq)
        for (mainFrame, scheme, host, port, url) in [
            (false, "gofastr", "app", 0, URL(string: "gofastr://app/notes")),
            (true, "https", "app", 0, URL(string: "gofastr://app/notes")),
            (true, "gofastr", "evil", 0, URL(string: "gofastr://app/notes")),
            (true, "gofastr", "app", 443, URL(string: "gofastr://app/notes")),
            (true, "gofastr", "app", 0, nil),
            (true, "gofastr", "app", 0, URL(string: "https://app/notes")),
        ] {
            let saved = currentURL
            currentURL = url
            for body in [["kind": "capabilities"], ["kind": "operations"], ["kind": "perform", "serviceId": "admitted-for-origin-test", "request": untrustedReq]] as [[String: Any]] {
                let (val, err) = send(body, mainFrame: mainFrame, scheme: scheme, host: host, port: port)
                precondition(val == nil && err != nil, "untrusted frame admitted")
            }
            currentURL = saved
        }
        precondition(runner.performed.isEmpty)

        // 3. Go-admission enforcement: unadmitted IDs, mismatched operations, tampered payloads, replays, retirement, and navigation invalidation are all rejected.
        for forged in [
            ["id": "cal", "calendar": ["operation": "delete", "identifier": "ev-1"]],
            ["id": "cal", "calendar": ["operation": "read", "start": "2028-01-01T00:00:00Z", "end": "2028-01-02T00:00:00Z"]],
            ["id": "loc", "location": ["operation": "current"]],
            ["id": "web", "browser": ["url": "https://example.com"]],
            ["id": "net", "network": ["operation": "status"]],
            ["id": "dev", "deviceInfo": ["operation": "info"]],
        ] as [[String: Any]] {
            let (val, err) = send(["kind": "perform", "serviceId": "never-issued-by-go", "request": forged])
            precondition(val == nil && err?.contains("not admitted") == true, "forged request admitted: \(forged)")
        }
        precondition(runner.performed.isEmpty, "forged request invoked runner")

        // Mismatched operation for an admitted serviceId is rejected.
        let calStatusID = nextID("cal-op")
        _ = admit(calStatusID, ["id": "cal", "calendar": ["operation": "status"]])
        let (misOpVal, misOpErr) = send(["kind": "perform", "serviceId": calStatusID, "request": ["id": "cal", "calendar": ["operation": "delete", "identifier": "ev-1"]]])
        precondition(misOpVal == nil && misOpErr?.contains("not admitted") == true)
        precondition(runner.performed.isEmpty)

        // Mismatched service kind for an admitted serviceId is rejected.
        let (misKindVal, misKindErr) = send(["kind": "perform", "serviceId": calStatusID, "request": ["id": "loc", "location": ["operation": "status"]]])
        precondition(misKindVal == nil && misKindErr?.contains("not admitted") == true)
        precondition(runner.performed.isEmpty)

        // Tampered payload for an admitted serviceId is rejected.
        let calAddID = nextID("cal-tamper")
        let admittedAdd: [String: Any] = ["id": "cal", "calendar": ["operation": "add", "event": ["title": "Team sync", "start": "2028-01-01T09:00:00Z", "end": "2028-01-01T10:00:00Z", "allDay": false]]]
        let tamperedAdd: [String: Any] = ["id": "cal", "calendar": ["operation": "add", "event": ["title": "Tampered", "start": "2028-01-01T09:00:00Z", "end": "2028-01-01T10:00:00Z", "allDay": false]]]
        _ = admit(calAddID, admittedAdd)
        let (tamperVal, tamperErr) = send(["kind": "perform", "serviceId": calAddID, "request": tamperedAdd])
        precondition(tamperVal == nil && tamperErr?.contains("not admitted") == true)
        precondition(runner.performed.isEmpty)

        let browserTamperID = nextID("browser-tamper")
        _ = admit(browserTamperID, ["id": "web", "browser": ["url": "https://example.com"]])
        let (bTamperVal, bTamperErr) = send(["kind": "perform", "serviceId": browserTamperID, "request": ["id": "web", "browser": ["url": "https://evil.example"]]])
        precondition(bTamperVal == nil && bTamperErr?.contains("not admitted") == true)
        precondition(runner.performed.isEmpty)

        // Admission invalidated by navigationStarted() cannot be executed on the new document.
        let navInvalidID = nextID("nav-invalid")
        let navInvalidReq: [String: Any] = ["id": "cal", "calendar": ["operation": "delete", "identifier": "ev-1"]]
        _ = admit(navInvalidID, navInvalidReq)
        let oldGen = session.currentGeneration
        session.navigationStarted()
        let (afterNavInvalidVal, afterNavInvalidErr) = send(["kind": "perform", "serviceId": navInvalidID, "request": navInvalidReq])
        precondition(afterNavInvalidVal == nil && afterNavInvalidErr?.contains("not admitted") == true)
        precondition(runner.performed.isEmpty)

        // Stale-generation observeGoReply (in-flight reply from before navigation) is ignored.
        let staleGenID = nextID("stale-gen")
        _ = admit(staleGenID, navInvalidReq, expectedGeneration: oldGen)
        let (staleGenVal, staleGenErr) = send(["kind": "perform", "serviceId": staleGenID, "request": navInvalidReq])
        precondition(staleGenVal == nil && staleGenErr?.contains("not admitted") == true)
        precondition(runner.performed.isEmpty)

        // Admission retired by service-result cannot be executed or re-admitted.
        let retiredID = nextID("retired")
        let retiredReq: [String: Any] = ["id": "loc", "location": ["operation": "current"]]
        _ = admit(retiredID, retiredReq)
        retire(retiredID)
        let (retVal, retErr) = send(["kind": "perform", "serviceId": retiredID, "request": retiredReq])
        precondition(retVal == nil && retErr?.contains("not admitted") == true)
        _ = admit(retiredID, retiredReq)
        let (reAdmitVal, reAdmitErr) = send(["kind": "perform", "serviceId": retiredID, "request": retiredReq])
        precondition(reAdmitVal == nil && reAdmitErr?.contains("not admitted") == true)
        precondition(runner.performed.isEmpty)

        // 4. Success paths for browser, calendar, location, network, deviceInfo, and existing bridged services, plus replay rejection.
        runner.synchronousReply = #"{"status":"completed","network":{"connected":true,"transport":"wifi","metered":false,"validated":false,"validationUnknown":true}}"#
        let netID = nextID("net")
        let netReq: [String: Any] = ["id": "net", "network": ["operation": "status"]]
        _ = admit(netID, netReq)
        let (netVal, netErr) = send(["kind": "perform", "serviceId": netID, "request": netReq])
        precondition(netErr == nil && (netVal as? [String: Any])?["status"] as? String == "completed")

        // Replaying the consumed serviceId (directly or after re-observing) is rejected.
        let countAfterNet = runner.performed.count
        let (replayVal, replayErr) = send(["kind": "perform", "serviceId": netID, "request": netReq])
        precondition(replayVal == nil && replayErr?.contains("not admitted") == true)
        _ = admit(netID, netReq)
        let (replay2Val, replay2Err) = send(["kind": "perform", "serviceId": netID, "request": netReq])
        precondition(replay2Val == nil && replay2Err?.contains("not admitted") == true)
        precondition(runner.performed.count == countAfterNet, "replayed serviceId invoked runner")

        runner.synchronousReply = #"{"status":"completed","deviceInfo":{"info":{"platform":"ios","manufacturer":"Apple","model":"iPhone","osVersion":"18.0","apiLevel":0,"locale":"en-US","appVersion":"1.0"}}}"#
        for op in ["info", "battery"] {
            let sid = nextID("dev")
            let req: [String: Any] = ["id": "dev", "deviceInfo": ["operation": op]]
            _ = admit(sid, req)
            let (val, err) = send(["kind": "perform", "serviceId": sid, "request": req])
            precondition(err == nil && (val as? [String: Any])?["status"] as? String == "completed")
        }

        runner.synchronousReply = #"{"status":"completed"}"#
        let webID = nextID("web")
        let webReq: [String: Any] = ["id": "web", "browser": ["url": "https://example.com", "readerMode": true]]
        _ = admit(webID, webReq)
        let (browserVal, browserErr) = send(["kind": "perform", "serviceId": webID, "request": webReq])
        precondition(browserErr == nil && (browserVal as? [String: Any])?["status"] as? String == "completed")

        runner.synchronousReply = #"{"status":"completed","calendar":{"authorization":"full"}}"#
        for op in ["status", "add", "read", "edit", "calendars", "update", "delete"] {
            let sid = nextID("cal")
            let req: [String: Any] = ["id": "cal", "calendar": ["operation": op]]
            _ = admit(sid, req)
            let (val, err) = send(["kind": "perform", "serviceId": sid, "request": req])
            precondition(err == nil && (val as? [String: Any])?["status"] as? String == "completed")
        }

        runner.synchronousReply = #"{"status":"completed","location":{"permission":"when_in_use","servicesEnabled":true,"precise":true}}"#
        for op in ["status", "authorize", "current", "track"] {
            let sid = nextID("loc")
            let req: [String: Any] = ["id": "loc", "location": ["operation": op]]
            _ = admit(sid, req)
            let (val, err) = send(["kind": "perform", "serviceId": sid, "request": req])
            precondition(err == nil && (val as? [String: Any])?["status"] as? String == "completed")
        }

        runner.synchronousReply = #"{"status":"completed"}"#
        for req in [
            ["id": "n1", "notification": ["operation": "status", "identifier": "r1"]],
            ["id": "c1", "clipboard": ["text": "hello"]],
            ["id": "c2", "clipboard": ["operation": "write", "text": "hello"]],
            ["id": "s1", "share": ["text": "hello"]],
            ["id": "p1", "contacts": ["multiple": false]],
            ["id": "a1", "audio": ["title": "Voice note"]]
        ] as [[String: Any]] {
            let sid = nextID("svc")
            _ = admit(sid, req)
            let (val, err) = send(["kind": "perform", "serviceId": sid, "request": req])
            precondition(err == nil && (val as? [String: Any])?["status"] as? String == "completed")
        }

        // 5. Explicit IAP, UIKit-only, unsupported operation, and disabled opt-in refusals never invoke runner.
        let performedBeforeRefusals = runner.performed.count
        for (req, expectMessage) in [
            (["id": "i1", "iap": ["operation": "purchase", "productId": "pro"]], "In-app purchases"),
            (["id": "u1", "speech": ["operation": "speak", "text": "hi"]], "native iOS renderer"),
            (["id": "u2", "openURL": ["url": "https://example.com"]], "native iOS renderer"),
            (["id": "u3", "ar": ["operation": "check"]], "native iOS renderer"),
            (["id": "u4", "push": ["operation": "status"]], "native iOS renderer"),
            (["id": "u5", "secureStorage": ["operation": "status"]], "native iOS renderer"),
            (["id": "u6", "authentication": ["operation": "apple"]], "native iOS renderer"),
            (["id": "u7", "scan": ["mode": "live"]], "native iOS renderer"),
            (["id": "u8", "extension": ["name": "x", "payload": "{}"]], "native iOS renderer"),
            (["id": "u9", "unknownService": ["operation": "run"]], "native iOS renderer"),
            (["id": "o1", "deviceInfo": ["operation": "locale"]], "device snapshot operation"),
            (["id": "o2", "deviceInfo": ["operation": "thermal"]], "device snapshot operation"),
            (["id": "o3", "network": ["operation": "observe"]], "network operation"),
            (["id": "o4", "calendar": ["operation": "subscribe"]], "calendar operation"),
            (["id": "o5", "location": ["operation": "background"]], "location operation"),
            (["id": "o6", "notification": ["operation": "schedule", "identifier": "r1", "repeat": "every-24-hours"]], "Repeating reminders"),
            (["id": "o7", "clipboard": ["operation": "read"]], "clipboard text writes only"),
            (["id": "o8", "clipboard": ["operation": "write-image"]], "clipboard text writes only")
        ] as [([String: Any], String)] {
            let sid = nextID("refuse")
            let (val, err) = send(["kind": "perform", "serviceId": sid, "request": req])
            let dict = val as? [String: Any]
            precondition(err == nil && dict?["status"] as? String == "unsupported", "expected unsupported for \(req)")
            precondition((dict?["message"] as? String)?.contains(expectMessage) == true, "unexpected message: \(String(describing: dict))")
        }
        precondition(runner.performed.count == performedBeforeRefusals, "refused request invoked runner")

        // Disabled opt-ins report unavailable and omit operations.
        runnerCaps["calendar/v1"] = "unavailable"
        runnerCaps["location/v1"] = "unavailable"
        runnerCaps["audio/v1"] = "unavailable"
        let (disabledVal, _) = send(["kind": "capabilities"])
        let disabledDisc = disabledVal as! [String: Any]
        let disabledOps = disabledDisc["operations"] as! [String: [String]]
        precondition(disabledDisc["calendar/v1"] as? String == "unavailable" && disabledOps["calendar/v1"] == nil)
        precondition(disabledDisc["location/v1"] as? String == "unavailable" && disabledOps["location/v1"] == nil)
        precondition(disabledDisc["audio/v1"] as? String == "unavailable")
        for req in [
            ["id": "c", "calendar": ["operation": "status"]],
            ["id": "l", "location": ["operation": "status"]],
            ["id": "a", "audio": ["title": "Voice note"]]
        ] as [[String: Any]] {
            let sid = nextID("disabled")
            _ = admit(sid, req)
            let (val, err) = send(["kind": "perform", "serviceId": sid, "request": req])
            precondition(err == nil && (val as? [String: Any])?["status"] as? String == "unsupported")
        }
        precondition(runner.performed.count == performedBeforeRefusals)

        // Restore opt-ins for async lifecycle tests.
        runnerCaps["calendar/v1"] = "available"
        runnerCaps["location/v1"] = "available"
        runner.synchronousReply = nil

        // 6. Busy rejection while active does not cancel or disrupt the first request.
        var firstReplies: [(Any?, String?)] = []
        let firstID = nextID("first")
        let firstReq: [String: Any] = ["id": "first", "browser": ["url": "https://example.com"]]
        _ = admit(firstID, firstReq)
        session.handle(mainFrame: true, scheme: "gofastr", host: "app", port: 0,
                       body: ["kind": "perform", "serviceId": firstID, "request": firstReq]) { v, e in
            firstReplies.append((v, e))
        }
        let secondID = nextID("second")
        let secondReq: [String: Any] = ["id": "second", "network": ["operation": "status"]]
        _ = admit(secondID, secondReq)
        let cancelCountBeforeBusy = runner.cancelCount
        let (busyVal, busyErr) = send(["kind": "perform", "serviceId": secondID, "request": secondReq])
        precondition(busyErr == nil && (busyVal as? [String: Any])?["status"] as? String == "failed")
        precondition(runner.cancelCount == cancelCountBeforeBusy && firstReplies.isEmpty)
        runner.finish(#"{"status":"cancelled"}"#)
        precondition(firstReplies.count == 1 && firstReplies[0].1 == nil && (firstReplies[0].0 as? [String: Any])?["status"] as? String == "cancelled")

        // 7. Navigation revocation clears active immediately so a new document is never wedged even if the cancelled runner completes late or never calls back.
        var revokedReplies: [(Any?, String?)] = []
        let navID = nextID("nav")
        let navReq: [String: Any] = ["id": "nav", "location": ["operation": "current"]]
        _ = admit(navID, navReq)
        session.handle(mainFrame: true, scheme: "gofastr", host: "app", port: 0,
                       body: ["kind": "perform", "serviceId": navID, "request": navReq]) { v, e in
            revokedReplies.append((v, e))
        }
        let staleCompletion = runner.pendingCompletion
        runner.pendingCompletion = nil
        let cancelBeforeNav = runner.cancelCount
        session.navigationStarted()
        precondition(runner.cancelCount == cancelBeforeNav + 1)
        precondition(revokedReplies.count == 1 && revokedReplies[0].0 == nil && revokedReplies[0].1?.contains("screen changed") == true)

        // New document runs a fresh service immediately BEFORE the cancelled runner calls back.
        var afterNavReplies: [(Any?, String?)] = []
        let afterID = nextID("after")
        let afterReq: [String: Any] = ["id": "after", "browser": ["url": "https://example.com"]]
        _ = admit(afterID, afterReq)
        session.handle(mainFrame: true, scheme: "gofastr", host: "app", port: 0,
                       body: ["kind": "perform", "serviceId": afterID, "request": afterReq]) { v, e in
            afterNavReplies.append((v, e))
        }
        precondition(afterNavReplies.isEmpty, "fresh async service should be pending, not rejected as busy")
        // Late completion from the old cancelled runner must neither re-invoke the old replyHandler nor disturb the new active service.
        staleCompletion?(#"{"status":"completed","location":{"permission":"when_in_use","servicesEnabled":true,"precise":true}}"#)
        precondition(revokedReplies.count == 1, "late runner completion invoked old replyHandler twice")
        precondition(afterNavReplies.isEmpty, "late runner completion disturbed new active service")
        runner.finish(#"{"status":"completed"}"#)
        precondition(afterNavReplies.count == 1 && afterNavReplies[0].1 == nil && (afterNavReplies[0].0 as? [String: Any])?["status"] as? String == "completed")

        // 8. Untrusted currentURL change before completion revokes reply even without navigationStarted.
        runner.synchronousReply = nil
        var urlChangeReplies: [(Any?, String?)] = []
        let urlID = nextID("url")
        let urlReq: [String: Any] = ["id": "url", "network": ["operation": "status"]]
        _ = admit(urlID, urlReq)
        session.handle(mainFrame: true, scheme: "gofastr", host: "app", port: 0,
                       body: ["kind": "perform", "serviceId": urlID, "request": urlReq]) { v, e in
            urlChangeReplies.append((v, e))
        }
        currentURL = URL(string: "https://evil.example/")!
        runner.finish(#"{"status":"completed","network":{"connected":true,"transport":"wifi","metered":false,"validated":false,"validationUnknown":true}}"#)
        precondition(urlChangeReplies.count == 1 && urlChangeReplies[0].0 == nil && urlChangeReplies[0].1?.contains("screen changed") == true)
        currentURL = URL(string: "gofastr://app/notes")!

        // 9. Malformed requests (including missing/empty serviceId) and invalid runner results are rejected cleanly.
        for bad in [
            ["kind": "unknown"],
            ["kind": "capabilities", "extra": 1],
            ["kind": "operations", "extra": 1],
            ["kind": "perform", "request": ["id": "missing-sid", "network": ["operation": "status"]]],
            ["kind": "perform", "serviceId": "", "request": ["id": "empty-sid", "network": ["operation": "status"]]],
            ["kind": "perform", "serviceId": "s1", "extra": 1, "request": ["id": "extra", "network": ["operation": "status"]]],
            ["kind": "perform", "serviceId": "s1", "request": ["id": "mixed", "browser": ["url": "https://example.com"], "network": ["operation": "status"]]],
            ["kind": "perform", "serviceId": "s1", "request": ["id": "empty"]],
            ["kind": "perform", "serviceId": "s1", "request": ["id": "badtype", "browser": "https://example.com"]]
        ] as [[String: Any]] {
            let (val, err) = send(bad)
            precondition(val == nil && err != nil, "accepted malformed message: \(bad)")
        }
        runner.synchronousReply = "not-json"
        let badResID = nextID("badres")
        let badResReq: [String: Any] = ["id": "badres", "network": ["operation": "status"]]
        _ = admit(badResID, badResReq)
        let (badResVal, badResErr) = send(["kind": "perform", "serviceId": badResID, "request": badResReq])
        precondition(badResVal == nil && badResErr?.contains("Invalid native service result") == true)

        // 10. Deallocation while a service is active settles replyHandler once and cancels runner.
        var closedReplies: [(Any?, String?)] = []
        let closingRunner = FakeRunner()
        do {
            let ephemeral = GofastrWebViewServiceSession(
                origin: origin,
                capabilitiesProvider: { runnerCaps },
                currentURL: { currentURL },
                runner: closingRunner
            )
            let closeReq: [String: Any] = ["id": "close", "browser": ["url": "https://example.com"]]
            let env: [String: Any] = ["status": 200, "url": "gofastr://app/_mobile/actions", "body": "e30=", "iosService": ["serviceId": "close-1", "service": closeReq]]
            let envStr = String(data: try! JSONSerialization.data(withJSONObject: env), encoding: .utf8)!
            _ = ephemeral.observeGoReply(envStr)
            ephemeral.handle(mainFrame: true, scheme: "gofastr", host: "app", port: 0,
                             body: ["kind": "perform", "serviceId": "close-1", "request": closeReq]) { v, e in
                closedReplies.append((v, e))
            }
        }
        precondition(closingRunner.cancelCount == 1)
        precondition(closedReplies.count == 1 && closedReplies[0].0 == nil && closedReplies[0].1 == "The app window closed.")
        closingRunner.finish(#"{"status":"completed"}"#)
        precondition(closedReplies.count == 1)

        print("WebView service bridge lifecycle and policy passed")
    }
}
`
