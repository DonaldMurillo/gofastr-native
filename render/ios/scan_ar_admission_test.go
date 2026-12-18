package ios

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/ar"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// compactSwift removes all whitespace, so the source checks below survive
// reindentation, line wrapping and argument layout.
func compactSwift(source string) string {
	return strings.Join(strings.Fields(source), "")
}

// scanARBranch returns the compacted source from the first occurrence of
// start up to the first occurrence of end after it. start and end are
// compacted too.
func scanARBranch(t *testing.T, source, start, end string) string {
	t.Helper()
	start, end = compactSwift(start), compactSwift(end)
	_, after, found := strings.Cut(source, start)
	if !found {
		t.Fatalf("missing %q", start)
	}
	body, _, closed := strings.Cut(after, end)
	if !closed {
		t.Fatalf("missing %q after %q", end, start)
	}
	return start + body
}

// requireCompact fails for each token that the compacted source lacks.
func requireCompact(t *testing.T, source, message string, tokens ...string) {
	t.Helper()
	for _, token := range tokens {
		if !strings.Contains(source, compactSwift(token)) {
			t.Errorf("%s: %s", message, token)
		}
	}
}

// scanARGate matches a compacted refusal of the form
// `guard canPresent else { finish(token, ...); return }`, or the same with
// `if !canPresent`.
func scanARGate(message string) *regexp.Regexp {
	return regexp.MustCompile(`(?:guardcanPresentelse|if!canPresent)\{finish\(token,MobileServiceResult\(status:"cancelled",message:Self\.` +
		message + `\)\)return\}`)
}

// The core scanner/v1 and ar/v1 services open UI only for an admitted action
// while the initiating screen is in the foreground. Runs on any OS.
func TestUIKitScanARAdmissionSourceContract(t *testing.T) {
	runner := compactSwift(readSource(t, Sources, "GofastrServiceRunner.swift"))
	requireCompact(t, runner, "GofastrServiceRunner.swift lost the scan/AR admission gate",
		"private var canPresent: Bool { admittedAction && isForegroundActive() }",
		`static let scanRequiresAction = "Barcode scanning requires a user action."`,
		`static let arRequiresAction = "AR placement requires a user action."`,
		// The public initializer, used by WKWebView hosts, never admits.
		"self.init(presenter: presenter, openRoute: openRoute, nativeServices: false, admittedAction: false)",
	)

	scan := scanARBranch(t, runner, "else if let scan = request.scan {", "else if let signIn = request.authentication {")
	gate := scanARGate("scanRequiresAction").FindStringIndex(scan)
	if gate == nil || gate[0] != len(compactSwift("else if let scan = request.scan {")) {
		t.Fatal("the scan branch must start with the admission gate")
	}
	for _, ui := range []string{"MobileImageScanner(", "MobileScannerController(", "presenter.present("} {
		if i := strings.Index(scan, ui); i < gate[1] {
			t.Fatalf("%s runs before the scan admission gate", ui)
		}
	}

	ar := scanARBranch(t, runner, "private func performAR(", "private func performPasskeys(")
	check := strings.Index(ar, compactSwift("if request.operation == .check {"))
	arGate := -1
	if found := scanARGate("arRequiresAction").FindStringIndex(ar); found != nil {
		arGate = found[0]
	}
	placement := strings.Index(ar, "MobileARPlacementController(window:window)")
	present := strings.Index(ar, "presenter.present(placement")
	if check < 0 || arGate < 0 || placement < 0 || present < 0 || !(check < arGate && arGate < placement && placement < present) {
		t.Fatal("AR check must run without admission, and the gate must precede the placement screen")
	}

	// Continuations and legacy replies never count as admitted.
	native := compactSwift(readSource(t, Sources, "GofastrNative.swift"))
	requireCompact(t, native, "GofastrNative.swift lost the admitted-action wiring for scan and AR",
		`let admittedAction = foregroundID == nil
			&& actionGeneration != nil
			&& actionGeneration == self.host.foregroundGeneration`,
		"admittedAction: Bool = false, actionGeneration: Int? = nil) {",
		"self.complete(request, clipboardGeneration: clipboardGeneration, foregroundID: identifier,",
		"self.complete(request, clipboardGeneration: clipboardGeneration, foregroundID: presentationID,",
		"self.apply(response)\n",
		"let admittedClipboard = service.clipboard?.requiresForegroundAdmission == true && clipboardGeneration != nil",
	)
	if n := strings.Count(native, compactSwift("admittedAction: admittedAction, actionGeneration: actionGeneration)")); n != 1 {
		t.Fatalf("only the action's own reply may pass admittedAction to apply, found %d", n)
	}
	foreground := compactSwift(readSource(t, Sources, "GofastrForeground.swift"))
	requireCompact(t, foreground, "GofastrForeground.swift lost the admitted-action wiring for scan and AR",
		"admittedAction: Bool = false,",
		"admittedAction: admittedAction, isForegroundActive: isForegroundActive,",
	)

	// apply hands the computed admission, and a closure that re-checks the
	// foreground when the runner executes, to the service runner.
	show := scanARBranch(t, native, "host.foreground.show(service,", "allowAudioRouteSelection:")
	argument, closure, found := strings.Cut(strings.TrimPrefix(show, compactSwift("host.foreground.show(service, identifier: serviceID, from: self,")),
		",isForegroundActive:{")
	if !found || !strings.HasPrefix(argument, "admittedAction:") {
		t.Fatalf("show(service, ...) lost its admittedAction or isForegroundActive argument: %s", show)
	}
	if value := strings.TrimPrefix(argument, "admittedAction:"); value != "admittedAction||admittedClipboard" && value != "admittedClipboard||admittedAction" {
		t.Fatalf("show(service, ...) must pass admittedAction || admittedClipboard, not %s", value)
	}
	guardPrefix := compactSwift("[weak self] in guard let self, let actionGeneration else { return false } return")
	expression, closed := strings.CutSuffix(closure, "},")
	if !strings.HasPrefix(expression, guardPrefix) || !closed {
		t.Fatalf("the isForegroundActive closure must refuse without the action's generation: %s", closure)
	}
	navigation := compactSwift("(self.navigationController == nil || self.navigationController?.topViewController === self)")
	terms := map[string]bool{}
	for _, term := range strings.Split(strings.TrimPrefix(expression, guardPrefix), "&&") {
		if strings.Contains(term, "||") && term != navigation {
			t.Fatalf("the isForegroundActive closure must be a conjunction, found %s", term)
		}
		terms[term] = true
	}
	for _, term := range []string{
		"self.host.active", "!self.host.privacyShielded", "!self.hasUncertainEditor",
		"self.host.foregroundGeneration == actionGeneration", "self.liveVisible", "!self.privacyRevoked",
		"self.viewIfLoaded?.window != nil", navigation, "UIApplication.shared.applicationState == .active",
	} {
		if !terms[compactSwift(term)] {
			t.Errorf("the isForegroundActive closure lost %s", term)
		}
	}
}

// scanARRequiresAction is the result the AR gate reports.
const scanARRequiresAction = "cancelled: AR placement requires a user action."

// scanARAdmissionRuntime serves /place. Its action asks for AR placement, and
// the first result of each action chains a second placement, so every action
// produces one action reply and one continuation. results receives each
// service result as "status: message".
func scanARAdmissionRuntime(t *testing.T, results *[]string) func(string) (string, error) {
	t.Helper()
	place := &nativeui.ServiceRequest{ID: "place", AR: &ar.Request{Operation: ar.Place}}
	route := nativeui.Route{
		Path: "/place",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Place", Text: "Place an anchor", Actions: []nativeui.Action{{ID: "place", Label: "Place"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"place": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: place}, nil
		}},
		Services: map[string]nativeui.ServiceRespond{"place": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
			*results = append(*results, string(result.Status)+": "+result.Message)
			if len(*results)%2 == 1 {
				return nativeui.Result{Service: place}, nil
			}
			return nativeui.Result{}, nil
		}},
	}
	return formControlsRuntimeCommand(t, route, nativeui.RuntimeOptions{}, func(command nativeui.Command, reply nativeui.Reply) {
		if reply.Error != nil {
			t.Errorf("%s: %v", command.Kind, reply.Error)
		}
	})
}

// Runs the real GofastrServiceRunner with UIKit on the macOS test host, then
// drives AR placement replies through NativeScreenController and the
// foreground coordinator: an action reply, its continuation, an app that
// leaves the foreground between the reply and execution, and a reply that was
// not admitted when it arrived.
func TestUIKitScanARAdmissionGate(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	var results []string
	runUIKitCatalystCommandChecks(t, scanARAdmissionCatalystChecks, scanARAdmissionRuntime(t, &results))
	if len(results) != 6 {
		t.Fatalf("AR service results = %q, want three actions and three continuations", results)
	}
	// Admitted, the placement reaches the device check and reports unsupported
	// (the test host cannot place AR anchors). It reports the gate's
	// cancellation instead when the Catalyst application is not active.
	if first := results[0]; !strings.HasPrefix(first, "unsupported: ") && first != scanARRequiresAction {
		t.Errorf("the foreground action reply settled %q", first)
	}
	for i, result := range results[1:] {
		if result != scanARRequiresAction {
			t.Errorf("result %d settled %q, want %q", i+1, result, scanARRequiresAction)
		}
	}
}

const scanARAdmissionCatalystChecks = `
import UIKit

final class ScanARAdmissionApp: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let configuration = UISceneConfiguration(name: nil, sessionRole: session.role)
        configuration.delegateClass = ScanARAdmissionScene.self
        return configuration
    }
}

final class ScanARAdmissionScene: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?

    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        let win = UIWindow(windowScene: scene as! UIWindowScene)
        window = win
        RunLoop.main.perform {
            ScanARAdmissionChecks.run(window: win)
            exit(EXIT_SUCCESS)
        }
    }
}

@main
enum ScanARAdmissionChecks {
    static func main() {
        UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(ScanARAdmissionApp.self))
    }

    static func runRunner(_ runner: GofastrServiceRunner, _ requestJSON: String) -> [String: Any] {
        var replyJSON: String?
        runner.perform(requestJSON: requestJSON) { replyJSON = $0 }
        let deadline = Date().addingTimeInterval(10)
        while replyJSON == nil && Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        precondition(replyJSON != nil, "runner did not settle: \(requestJSON)")
        return try! JSONSerialization.jsonObject(with: Data(replyJSON!.utf8)) as! [String: Any]
    }

    static func run(window: UIWindow) {
        let vc = UIViewController()
        window.rootViewController = vc
        window.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        window.isHidden = false
        window.layoutIfNeeded()
        _ = vc.view

        let scans = [
            #"{"id":"scan","scan":{"title":"Scan","mode":"image"}}"#,
            #"{"id":"scan","scan":{"title":"Scan","mode":"live"}}"#,
            #"{"id":"scan","scan":{"title":"Scan"}}"#,
        ]
        let place = #"{"id":"place","ar":{"operation":"place"}}"#
        let check = #"{"id":"check","ar":{"operation":"check"}}"#

        // Not admitted (a continuation or deferred reply), or admitted but no
        // longer in the foreground: nothing opens and the request is cancelled.
        var foregroundReads = 0
        for (admitted, foreground) in [(false, true), (false, false), (true, false)] {
            let runner = GofastrServiceRunner(presenter: vc, openRoute: { _ in false }, nativeServices: true,
                                              admittedAction: admitted, isForegroundActive: {
                foregroundReads += 1
                return foreground
            })
            for scan in scans {
                let reply = runRunner(runner, scan)
                precondition(reply["status"] as? String == "cancelled", "scan admitted=\(admitted) foreground=\(foreground): \(reply)")
                precondition(reply["message"] as? String == "Barcode scanning requires a user action.", "\(reply)")
                precondition(reply["scan"] == nil)
                precondition(vc.presentedViewController == nil, "a scan presented UI without an admitted action")
            }
            let refused = runRunner(runner, place)
            precondition(refused["status"] as? String == "cancelled", "AR admitted=\(admitted) foreground=\(foreground): \(refused)")
            precondition(refused["message"] as? String == "AR placement requires a user action.", "\(refused)")
            precondition(refused["ar"] == nil)
            precondition(vc.presentedViewController == nil, "AR placement presented UI without an admitted action")

            // The availability check shows no UI and still runs.
            let checked = runRunner(runner, check)
            precondition(checked["status"] as? String == "completed", "\(checked)")
            precondition((checked["ar"] as? [String: Any])?["availability"] != nil, "\(checked)")
        }
        // The foreground is read at execution time when the action is admitted.
        precondition(foregroundReads > 0, "the gate did not read the foreground state")

        // Admitted and in the foreground: the gate lets the request through to
        // the existing checks. This bundle has no camera purpose text, so AR
        // placement reports unsupported rather than opening the camera.
        let admitted = GofastrServiceRunner(presenter: vc, openRoute: { _ in false }, nativeServices: true,
                                            admittedAction: true, isForegroundActive: { true })
        let placed = runRunner(admitted, place)
        precondition(placed["status"] as? String == "unsupported", "\(placed)")
        precondition(placed["message"] as? String != "AR placement requires a user action.")
        let live = runRunner(admitted, scans[1])
        precondition(live["message"] as? String != "Barcode scanning requires a user action.", "\(live)")
        precondition(vc.presentedViewController == nil)

        // The public initializer, used by WKWebView hosts, never admits a scan.
        let web = GofastrServiceRunner(presenter: vc, openRoute: { _ in false })
        let webScan = runRunner(web, scans[0])
        precondition(webScan["status"] as? String == "cancelled", "\(webScan)")
        precondition(vc.presentedViewController == nil)

        runScreen(window: window)
    }

    static func wait(_ message: String, for ready: () -> Bool) {
        let end = Date().addingTimeInterval(10)
        while !ready() && Date() < end { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        precondition(ready(), message)
    }

    // Drives AR placement replies from the Go runtime (over stdout and stdin)
    // through NativeScreenController.apply and MobileForegroundCoordinator,
    // which compute admittedAction and the run-time foreground check.
    static func runScreen(window: UIWindow) {
        let pipe = NSLock()
        var results: [String] = []
        // Holding this queue keeps a shown service from reaching the runner,
        // so state can change between the reply and execution.
        let wire = DispatchQueue(label: "scan-ar.service-wire")
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/place" },
            render: { _, _ in #"{"version":1}"# }, dispatch: { _, _, _ in preconditionFailure() },
            command: { outgoing in
                try pipe.withLock {
                    if let fields = try? JSONSerialization.jsonObject(with: Data(outgoing.utf8)) as? [String: Any],
                       fields["kind"] as? String == "service-result",
                       let result = fields["serviceResult"] as? [String: Any] {
                        results.append("\(result["status"] as? String ?? ""): \(result["message"] as? String ?? "")")
                    }
                    FileHandle.standardOutput.write(Data((outgoing + "\n").utf8))
                    guard let reply = readLine() else { throw URLError(.networkConnectionLost) }
                    return reply
                }
            }), foreground: MobileForegroundCoordinator(serviceWireQueue: wire))
        func settled() -> [String] { pipe.withLock { results } }

        let negotiation = MobileHelloNegotiation(capabilities: ["navigation/v1": "available", "editor/v1": "available", "ar/v1": "available"],
                                                 operations: ["ar/v1": ["check", "place"]])
        var connected = false
        host.connect(negotiation) { connected = (try? $0.get().connection) != nil }
        wait("The runtime did not negotiate ar/v1") { connected }
        var opened: MobileReply?
        host.command(["kind": "open", "route": "/place"]) { opened = try? $0.get() }
        wait("The runtime did not open the screen") { opened != nil }
        precondition(opened?.error == nil && opened?.screen != nil, "The runtime refused the screen")
        let controller = NativeScreenController(opened!.screen!, host: host, reply: opened!)
        window.rootViewController = controller
        window.isHidden = false
        window.layoutIfNeeded()
        controller.loadViewIfNeeded()
        controller.viewDidAppear(false)
        precondition(controller.view.window === window, "The screen is not in the window")
        let gate = "cancelled: AR placement requires a user action."
        let applicationActive = UIApplication.shared.applicationState == .active
        func place() {
            wait("The screen is still busy") { !controller.navigationBlocked }
            controller.perform("place")
            precondition(controller.navigationBlocked, "The place action was not dispatched")
        }

        // 1. The action's own reply, then a continuation (the reply to its
        // service result). Only the action's reply is admitted.
        place()
        wait("The foreground placement did not settle: \(settled())") { settled().count == 2 && !controller.navigationBlocked }
        if applicationActive {
            precondition(settled()[0].hasPrefix("unsupported: "), "An admitted foreground placement stopped at the gate: \(settled())")
        } else {
            FileHandle.standardError.write(Data("The application is not active; the admitted placement settles at the gate.\n".utf8))
            precondition(settled()[0] == gate, "\(settled())")
        }
        precondition(settled()[1] == gate, "A continuation reply opened AR placement: \(settled())")

        // 2. The app leaves the foreground after the admitted reply and before
        // the runner executes it. The run-time check refuses it.
        wire.suspend()
        place()
        wait("The placement reply was not shown") { host.foreground.isActive }
        host.active = false
        wire.resume()
        wait("The backgrounded placement did not settle: \(settled())") { settled().count >= 3 }
        host.active = true
        wait("The backgrounded continuation did not settle: \(settled())") { settled().count == 4 && !controller.navigationBlocked }
        precondition(settled()[2] == gate, "AR placement opened after the app left the foreground: \(settled())")
        precondition(settled()[3] == gate, "\(settled())")

        // 3. A reply that was not admitted when it arrived stays refused even
        // if the screen is in the foreground again when the runner executes.
        wire.suspend()
        place()
        host.privacyShielded = true
        wait("The shielded placement reply was not shown") { host.foreground.isActive }
        host.privacyShielded = false
        wire.resume()
        wait("The shielded placement did not settle: \(settled())") { settled().count == 6 && !controller.navigationBlocked }
        precondition(settled()[4] == gate, "A reply that arrived without admission opened AR placement: \(settled())")
        precondition(settled()[5] == gate, "\(settled())")
        precondition(controller.presentedViewController == nil, "AR placement presented UI")
    }
}
`
