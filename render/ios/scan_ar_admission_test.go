package ios

import (
	"strings"
	"testing"
)

// branch returns the source from the first occurrence of start up to the
// first occurrence of end after it.
func scanARBranch(t *testing.T, source, start, end string) string {
	t.Helper()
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

// The core scanner/v1 and ar/v1 services open UI only for an admitted action
// while the initiating screen is in the foreground. Runs on any OS.
func TestUIKitScanARAdmissionSourceContract(t *testing.T) {
	runner := readSource(t, Sources, "GofastrServiceRunner.swift")
	requireTokens(t, runner, "GofastrServiceRunner.swift lost the scan/AR admission gate",
		"private var canPresent: Bool { admittedAction && isForegroundActive() }",
		`static let scanRequiresAction = "Barcode scanning requires a user action."`,
		`static let arRequiresAction = "AR placement requires a user action."`,
		// The public initializer, used by WKWebView hosts, never admits.
		"self.init(presenter: presenter, openRoute: openRoute, nativeServices: false, admittedAction: false)",
	)
	if n := strings.Count(runner, "guard canPresent else {"); n != 2 {
		t.Fatalf("want canPresent guards only in the scan and AR branches, found %d", n)
	}

	scan := scanARBranch(t, runner, "else if let scan = request.scan {", "else if let signIn = request.authentication {")
	gate := `guard canPresent else {
                finish(token, MobileServiceResult(status: "cancelled", message: Self.scanRequiresAction))
                return
            }`
	if !strings.HasPrefix(scan, "else if let scan = request.scan {\n            "+gate) {
		t.Fatal("the scan branch must start with the admission gate")
	}
	if strings.Count(scan, "presenter.present(") != 2 {
		t.Fatal("the scan branch should present only the picker and the live scanner")
	}
	for _, ui := range []string{"MobileImageScanner(", "MobileScannerController(", "presenter.present("} {
		if i := strings.Index(scan, ui); i < strings.Index(scan, gate) {
			t.Fatalf("%s runs before the scan admission gate", ui)
		}
	}

	ar := scanARBranch(t, runner, "private func performAR(", "private func performPasskeys(")
	check := strings.Index(ar, "if request.operation == .check {")
	arGate := strings.Index(ar, `guard canPresent else {
            finish(token, MobileServiceResult(status: "cancelled", message: Self.arRequiresAction))
            return
        }`)
	placement := strings.Index(ar, "MobileARPlacementController(window: window)")
	present := strings.Index(ar, "presenter.present(placement")
	if check < 0 || arGate < 0 || placement < 0 || present < 0 || !(check < arGate && arGate < placement && placement < present) {
		t.Fatal("AR check must run without admission, and the gate must precede the placement screen")
	}

	// Continuations and legacy replies never count as admitted.
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`let admittedAction = foregroundID == nil
                    && actionGeneration != nil
                    && actionGeneration == self.host.foregroundGeneration`,
			"admittedAction: Bool = false, actionGeneration: Int? = nil) {",
			"self.complete(request, clipboardGeneration: clipboardGeneration, foregroundID: identifier,",
			"self.complete(request, clipboardGeneration: clipboardGeneration, foregroundID: presentationID,",
			"self.apply(response)\n",
		},
		"GofastrForeground.swift": {
			"admittedAction: Bool = false,",
			"admittedAction: admittedAction, isForegroundActive: isForegroundActive,",
		},
	}, "%s lost the admitted-action wiring for scan and AR")
	native := readSource(t, Sources, "GofastrNative.swift")
	if strings.Count(native, "admittedAction: admittedAction, actionGeneration: actionGeneration)") != 1 {
		t.Fatal("only the action's own reply may pass admittedAction to apply")
	}
}

// Runs the real GofastrServiceRunner with UIKit on the macOS test host.
func TestUIKitScanARAdmissionGate(t *testing.T) {
	runUIKitCatalystChecks(t, scanARAdmissionCatalystChecks)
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
    }
}
`
