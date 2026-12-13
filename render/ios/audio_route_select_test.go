package ios

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestAudioRouteSelectSwiftContracts(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	fixture := map[string]any{
		"explicit": nativeui.ServiceRequest{
			ID:         "route",
			AudioRoute: &audio.RouteSelectionRequest{Mode: audio.RouteSelectionSystemPicker},
		},
		"default": nativeui.ServiceRequest{
			ID:         "route-default",
			AudioRoute: &audio.RouteSelectionRequest{},
		},
	}
	encodedFixture, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	fixturePath := filepath.Join(directory, "requests.json")
	if err := os.WriteFile(fixturePath, encodedFixture, 0o600); err != nil {
		t.Fatal(err)
	}
	resultWithRoutePath := filepath.Join(directory, "result-with-route.json")
	resultNoRoutePath := filepath.Join(directory, "result-no-route.json")

	sources := swiftSources(t, directory, Sources, rendererSourceFiles...)
	compileRunChecks(t, directory, "audio-route-select-checks", "import Foundation\n"+draftDTOs(t)+audioRouteSelectChecks,
		"audio route selection checks do not compile", "audio route selection validation, hello downgrade, or settlement regression",
		append([]string{"-O"}, sources...), []string{fixturePath, resultWithRoutePath, resultNoRoutePath})

	// Verify both Swift outputs decode into nativeui.ServiceResult and pass Go's audio.RouteSelectionRequest.Accept.
	for _, tc := range []struct {
		name      string
		path      string
		wantRoute bool
	}{
		{"with-route", resultWithRoutePath, true},
		{"without-route", resultNoRoutePath, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := os.ReadFile(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			var result nativeui.ServiceResult
			if err := json.Unmarshal(encoded, &result); err != nil {
				t.Fatalf("Swift result did not decode into nativeui.ServiceResult: %v (%s)", err, encoded)
			}
			if result.Status != nativeui.EffectCompleted || result.AudioRoute == nil || !result.AudioRoute.HandedOff {
				t.Fatalf("Swift audioRoute result = %+v, want completed with HandedOff=true", result)
			}
			if err := (audio.RouteSelectionRequest{Mode: audio.RouteSelectionSystemPicker}).Accept(*result.AudioRoute); err != nil {
				t.Fatalf("Go audio.RouteSelectionRequest.Accept rejected Swift result: %v (%s)", err, encoded)
			}
			if result.Permission != "" || result.Identifier != "" || result.File != nil || result.DurationMillis != 0 || result.Transcript != "" {
				t.Fatalf("Swift audioRoute result carried unexpected extra fields: %+v", result)
			}
			if tc.wantRoute {
				if result.AudioRoute.Route == nil || !result.AudioRoute.Route.BluetoothActive || !result.AudioRoute.Route.HasExternalOutput {
					t.Fatalf("expected coarse Bluetooth route snapshot, got %+v", result.AudioRoute.Route)
				}
			} else if result.AudioRoute.Route != nil {
				t.Fatalf("expected nil route snapshot, got %+v", result.AudioRoute.Route)
			}
		})
	}
}

func TestAudioRouteSelectUIKitWiringAndSimulatorCompile(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrAudio.swift": {
			"import AVKit",
			"AVRoutePickerView",
			"AVRoutePickerViewDelegate",
			"UIAdaptivePresentationControllerDelegate",
			"final class MobileAudioRoutePickerController",
			"routePickerViewDidEndPresentingRoutes",
			"presentationControllerDidDismiss",
			"AVAudioSession.routeChangeNotification",
			"UIApplication.didEnterBackgroundNotification",
			"prioritizesVideoDevices = false",
			`"Audio output"`,
			`"native.audio.route.cancel"`,
			`"native.audio.route.done"`,
			`"native.audio.route.status"`,
			`"native.audio.route.picker"`,
			`"Choose audio output"`,
			"sheetPresentationController?.detents = [.medium()]",
			"protocol MobileAudioRoutePickerPresenter",
			"GofastrAudioRoutePickerPresenter",
			"GofastrAudioRouteSnapshot",
			"precondition(Thread.isMainThread)",
			"AVAudioSession.sharedInstance()",
		},
		"GofastrServiceRunner.swift": {
			"static var microphoneRecordingAvailable: Bool",
			`"audio/v1": "available"`,
			`"audio/v1": microphoneRecordingAvailable ? "available" : "unavailable"`,
			"request.audioRoute != nil",
			"if let audioRoute = request.audioRoute",
			"performAudioRoute(audioRoute, token: token)",
			"guard Self.microphoneRecordingAvailable else",
			"if let audioRouteCoordinator { audioRouteCoordinator.cancel(); return }",
		},
		"GofastrNative.swift": {
			`operations["audio/v1"] = ["select-route"]`,
			`if GofastrServiceRunner.microphoneRecordingAvailable { operations["audio/v1"]?.insert("record", at: 0) }`,
			"private(set) var supportsAudioRouteSelection = false",
			"var privacyShielded = false",
			"allowAudioRouteSelection: host.supportsAudioRouteSelection",
			"if !preservePermissionPrompts { host.foreground.suspendAudioRoute() }",
			"host.foreground.cancelAudioRoute(for: self)",
		},
		"GofastrForeground.swift": {
			"allowAudioRouteSelection: Bool = true",
			"func suspendAudioRoute()",
			"func cancelAudioRoute(for source: UIViewController)",
		},
		"GofastrServices.swift": {
			"var audioRoute: MobileAudioRouteSelectionRequest? = nil",
			"var audioRoute: MobileAudioRouteSelectionResult? = nil",
			`if let audioRoute { value["audioRoute"] = audioRoute.wire }`,
		},
		"GofastrComponents.swift": {
			`if let audioOps = operations["audio/v1"], audioOps == ["select-route"]`,
			`removeOperations(["select-route"], for: "audio/v1")`,
		},
	}, "%s lost audio route selection UIKit guard")

	// WebView-shared capabilities() must keep audio/v1 gated on microphoneRecordingAvailable.
	runner := readSource(t, Sources, "GofastrServiceRunner.swift")
	_, afterCaps, found := strings.Cut(runner, "public static func capabilities()")
	capsBlock, _, closed := strings.Cut(afterCaps, "public func perform(")
	if !found || !closed {
		t.Fatal("could not locate GofastrServiceRunner.capabilities()")
	}
	if strings.Contains(capsBlock, `"audio/v1": "available"`) {
		t.Fatal("WebView-shared capabilities() must not advertise audio/v1 unconditionally")
	}

	// Audio route dispatch must run before the generic missing-presenter failed guard
	// so detached/inactive callers settle as cancelled rather than failed.
	routeDispatch := strings.Index(runner, "if let audioRoute = request.audioRoute")
	missingPresenterGuard := strings.Index(runner, "The service has no available foreground presenter.")
	if routeDispatch < 0 || missingPresenterGuard < 0 || routeDispatch >= missingPresenterGuard {
		t.Fatal("audio route dispatch must run before the generic missing-presenter failed guard")
	}

	// Privacy, non-logging, and visible-picker invariants in GofastrAudio.swift.
	audioSource := readSource(t, Sources, "GofastrAudio.swift")
	for _, forbidden := range []string{
		"NSLog(", "print(", "os_log(", "Logger(", ".portName", ".uid",
		"sendActions(for: .touchUpInside)", "alpha = 0.01", "accessibilityElementsHidden = true",
	} {
		if strings.Contains(audioSource, forbidden) {
			t.Errorf("GofastrAudio.swift must not contain %s", forbidden)
		}
	}
	snapshotStart := strings.Index(audioSource, "enum GofastrAudioRouteSnapshot")
	snapshotEnd := strings.Index(audioSource, "final class MobileAudioRecorderController")
	if snapshotStart < 0 || snapshotEnd <= snapshotStart {
		t.Fatal("could not locate audio route selection UIKit block in GofastrAudio.swift")
	}
	snapshotBlock := audioSource[snapshotStart:snapshotEnd]
	for _, forbidden := range []string{"setCategory(", "setMode(", "setActive("} {
		if strings.Contains(snapshotBlock, forbidden) {
			t.Errorf("audio route selection UIKit code must not activate or reconfigure AVAudioSession: found %s", forbidden)
		}
	}

	// Compile every render/ios Swift file against the iOS Simulator SDK and enforce zero warnings
	// in all touched files.
	directory := t.TempDir()
	arguments := uikitSimulatorArguments(t, directory, "-parse-as-library", "-typecheck", "-module-name", "GofastrAudioRouteChecks")
	arguments = append(arguments, swiftDirectorySources(t, directory, Sources)...)
	output, err := exec.Command("xcrun", arguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("iOS Simulator SDK typecheck failed: %v\n%s", err, output)
	}
	checkedFiles := []string{
		"GofastrAudio.swift",
		"GofastrServiceRunner.swift",
		"GofastrServices.swift",
		"GofastrNative.swift",
		"GofastrComponents.swift",
		"GofastrForeground.swift",
	}
	for line := range strings.SplitSeq(string(output), "\n") {
		if !strings.Contains(line, "warning:") {
			continue
		}
		for _, name := range checkedFiles {
			if strings.Contains(line, name) {
				t.Errorf("unexpected Swift warning in %s: %s", name, line)
			}
		}
	}
}

func TestAudioRouteSelectUIKitCatalystEndToEnd(t *testing.T) {
	ctx := context.Background()
	var continuations int
	var observedOutcome nativeui.ServiceResult
	app, err := nativeui.New("/player", nativeui.Route{
		Path: "/player",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Player",
				Actions: []nativeui.Action{
					{ID: "output", Label: "Audio output"},
					{ID: "record", Label: "Record"},
				},
				Form: &nativeui.Form{
					Fields: []nativeui.Field{{Key: "notes", Label: "Notes", Kind: "multiline", Value: "saved"}},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"output": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{
					Service: &nativeui.ServiceRequest{
						ID:         "route",
						AudioRoute: &audio.RouteSelectionRequest{Mode: audio.RouteSelectionSystemPicker},
					},
				}, nil
			},
			"record": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{
					Service: &nativeui.ServiceRequest{
						ID:    "rec",
						Audio: &audio.Request{Title: "Voice note"},
					},
				}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"route": func(_ context.Context, req nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				continuations++
				observedOutcome = outcome
				if req.Values["notes"] != "newer draft" {
					t.Errorf("continuation notes = %q, want %q", req.Values["notes"], "newer draft")
				}
				return nativeui.Result{Announcement: "Audio output picker opened."}, nil
			},
			"rec": func(context.Context, nativeui.Request, nativeui.ServiceResult) (nativeui.Result, error) {
				return nativeui.Result{Announcement: "Recorded."}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	runUIKitCatalystCommandChecks(t, audioRouteCatalystChecks, func(line string) (string, error) {
		return runtime.CommandJSON(ctx, line)
	})

	if continuations != 1 {
		t.Fatalf("continuations = %d, want 1", continuations)
	}
	if observedOutcome.Status != nativeui.EffectCompleted ||
		observedOutcome.AudioRoute == nil ||
		!observedOutcome.AudioRoute.HandedOff ||
		observedOutcome.AudioRoute.Route == nil ||
		!observedOutcome.AudioRoute.Route.BluetoothActive ||
		!observedOutcome.AudioRoute.Route.HasExternalOutput {
		t.Fatalf("unexpected end-to-end outcome: %+v", observedOutcome)
	}
}

const audioRouteSelectChecks = `
final class FakeAudioRoutePresenter: MobileAudioRoutePickerPresenter {
    var outcome: MobileAudioRoutePickerOutcome
    var deferCompletion: Bool
    var duplicateCallback: Bool
    private(set) var presentCalls = 0
    private(set) var cancelCalls = 0
    private var pending: ((MobileAudioRoutePickerOutcome) -> Void)?

    init(
        outcome: MobileAudioRoutePickerOutcome = .handedOff(nil),
        deferCompletion: Bool = false,
        duplicateCallback: Bool = false
    ) {
        self.outcome = outcome
        self.deferCompletion = deferCompletion
        self.duplicateCallback = duplicateCallback
    }

    func presentRoutePicker(completion: @escaping (MobileAudioRoutePickerOutcome) -> Void) {
        presentCalls += 1
        if deferCompletion {
            pending = completion
            return
        }
        completion(outcome)
        if duplicateCallback {
            completion(.cancelled("late duplicate"))
        }
    }

    func finishDeferred(_ override: MobileAudioRoutePickerOutcome? = nil) {
        let cb = pending
        pending = nil
        cb?(override ?? outcome)
    }

    func cancel() {
        cancelCalls += 1
    }
}

struct AudioRouteFixtures: Decodable {
    let explicit: MobileServiceRequest
    let ` + "`default`" + `: MobileServiceRequest
}

@main
enum AudioRouteSelectChecks {
    static func main() throws {
        let decoder = JSONDecoder()
        let fixtures = try decoder.decode(AudioRouteFixtures.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        try fixtures.explicit.validate()
        try fixtures.` + "`default`" + `.validate()
        let explicitReq = fixtures.explicit.audioRoute!
        precondition(explicitReq.effectiveMode == "system-picker")
        precondition(fixtures.` + "`default`" + `.audioRoute!.effectiveMode == "system-picker")

        // Empty and null mode default cleanly to system-picker.
        for validJSON in [
            #"{"id":"r","audioRoute":{}}"#,
            #"{"id":"r","audioRoute":{"mode":""}}"#,
            #"{"id":"r","audioRoute":{"mode":null}}"#,
            #"{"id":"r","audioRoute":{"mode":"system-picker"}}"#
        ] {
            let decoded = try decoder.decode(MobileServiceRequest.self, from: Data(validJSON.utf8))
            try decoded.validate()
            precondition(decoded.audioRoute?.effectiveMode == "system-picker")
        }

        // Unknown modes fail validation with MobileServiceFailure.unsupported.
        for badMode in ["bluetooth", "airplay", "speaker", "SYSTEM-PICKER", "system-picker "] {
            let wire = Data("{\"id\":\"route\",\"audioRoute\":{\"mode\":\"\(badMode)\"}}".utf8)
            do {
                try decoder.decode(MobileServiceRequest.self, from: wire).validate()
                preconditionFailure("accepted invalid audioRoute mode: \(badMode)")
            } catch MobileServiceFailure.unsupported {}
        }

        // Unexpected/privacy-violating fields and non-object JSON must be rejected.
        for badWire in [
            #"{"id":"route","audioRoute":{"mode":"system-picker","deviceName":"AirPods"}}"#,
            #"{"id":"route","audioRoute":{"uid":"00:11:22:33:44:55"}}"#,
            #"{"id":"route","audioRoute":{"mode":123}}"#,
            #"{"id":"route","audioRoute":[]}"#,
            #"{"id":"route","audioRoute":"system-picker"}"#
        ] {
            do {
                let req = try decoder.decode(MobileServiceRequest.self, from: Data(badWire.utf8))
                try req.validate()
                preconditionFailure("accepted malformed audioRoute wire: \(badWire)")
            } catch {}
        }

        // Commit: true and combined service requests must be rejected as invalid.
        for badService in [
            #"{"id":"route","commit":true,"audioRoute":{"mode":"system-picker"}}"#,
            #"{"id":"two","audioRoute":{"mode":"system-picker"},"audio":{"title":"Voice"}}"#,
            #"{"id":"two","audioRoute":{"mode":"system-picker"},"clipboard":{"text":"x"}}"#
        ] {
            do {
                try decoder.decode(MobileServiceRequest.self, from: Data(badService.utf8)).validate()
                preconditionFailure("accepted invalid combined/committing service: \(badService)")
            } catch MobileServiceFailure.invalid {}
        }

        // Coarse route snapshot: canonical ordering, deduplication, bounds, flags, empty -> nil.
        precondition(MobileAudioRoute.snapshot(outputs: []) == nil)
        let speakerOnly = MobileAudioRoute.snapshot(outputs: [.speaker, .speaker])!
        precondition(speakerOnly.outputs == [.speaker])
        precondition(!speakerOnly.bluetoothActive && !speakerOnly.hasExternalOutput)

        let allOutputs = MobileAudioRoute.snapshot(outputs: [
            .other, .hdmi, .usb, .bluetoothLE, .bluetoothSCO, .bluetoothA2DP,
            .wiredHeadphones, .wiredHeadset, .earpiece, .speaker, .speaker, .bluetoothA2DP
        ])!
        precondition(allOutputs.outputs.count == MobileAudioRoute.maxOutputs)
        precondition(allOutputs.outputs == [
            .speaker, .earpiece, .wiredHeadset, .wiredHeadphones,
            .bluetoothA2DP, .bluetoothSCO, .bluetoothLE, .usb, .hdmi, .other
        ])
        precondition(allOutputs.bluetoothActive && allOutputs.hasExternalOutput)

        let usbOnly = MobileAudioRoute.snapshot(outputs: [.usb])!
        precondition(!usbOnly.bluetoothActive && usbOnly.hasExternalOutput)
        let otherOnly = MobileAudioRoute.snapshot(outputs: [.other])!
        precondition(!otherOnly.bluetoothActive && !otherOnly.hasExternalOutput)

        // 1. Admitted foreground native UIKit with coarse Bluetooth route + duplicate callback -> settles once.
        let btRoute = MobileAudioRoute.snapshot(outputs: [.bluetoothA2DP, .speaker, .bluetoothA2DP])!
        precondition(btRoute.outputs == [.speaker, .bluetoothA2DP])
        let activePresenter = FakeAudioRoutePresenter(outcome: .handedOff(btRoute), duplicateCallback: true)
        var completedResults: [MobileServiceResult] = []
        MobileAudioRouteCoordinator().perform(
            explicitReq,
            nativeServices: true,
            allowRouteSelection: true,
            admittedAction: true,
            isForegroundActive: true,
            presenter: activePresenter
        ) { completedResults.append($0) }
        precondition(activePresenter.presentCalls == 1)
        precondition(completedResults.count == 1, "expected strict single settlement")
        let completed = completedResults[0]
        precondition(completed.status == "completed")
        precondition(completed.audioRoute?.handedOff == true)
        precondition(completed.audioRoute?.route == btRoute)
        precondition(completed.permission == nil && completed.identifier == nil)
        try Data(completed.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[2]))

        // 2. Completed handoff without route snapshot (route omitted cleanly).
        let noRoutePresenter = FakeAudioRoutePresenter(outcome: .handedOff(nil))
        var noRouteResults: [MobileServiceResult] = []
        MobileAudioRouteCoordinator().perform(
            explicitReq,
            nativeServices: true,
            allowRouteSelection: true,
            admittedAction: true,
            isForegroundActive: true,
            presenter: noRoutePresenter
        ) { noRouteResults.append($0) }
        precondition(noRouteResults.count == 1 && noRouteResults[0].status == "completed")
        let noRouteWire = noRouteResults[0].wire["audioRoute"] as? [String: Any]
        precondition(noRouteWire?["handedOff"] as? Bool == true && noRouteWire?["route"] == nil)
        try Data(noRouteResults[0].json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[3]))

        // 3. Guard refusals: unadmitted, inactive/background, downgraded session, WebView, unknown mode -> zero presenter calls.
        func checkGuarded(
            request: MobileAudioRouteSelectionRequest = explicitReq,
            nativeServices: Bool = true,
            allowRouteSelection: Bool = true,
            admittedAction: Bool = true,
            isForegroundActive: Bool = true,
            wantStatus: String
        ) {
            let presenter = FakeAudioRoutePresenter(outcome: .handedOff(btRoute))
            var results: [MobileServiceResult] = []
            MobileAudioRouteCoordinator().perform(
                request,
                nativeServices: nativeServices,
                allowRouteSelection: allowRouteSelection,
                admittedAction: admittedAction,
                isForegroundActive: isForegroundActive,
                presenter: presenter
            ) { results.append($0) }
            precondition(presenter.presentCalls == 0, "guarded call must not invoke presenter")
            precondition(results.count == 1 && results[0].status == wantStatus)
            precondition(results[0].wire["audioRoute"] == nil)
        }
        checkGuarded(admittedAction: false, wantStatus: "cancelled")
        checkGuarded(isForegroundActive: false, wantStatus: "cancelled")
        checkGuarded(allowRouteSelection: false, wantStatus: "unsupported")
        checkGuarded(nativeServices: false, wantStatus: "unsupported")
        checkGuarded(request: MobileAudioRouteSelectionRequest(mode: "bluetooth"), wantStatus: "unsupported")

        // 4. Presenter failure/unsupported/cancelled outcomes carry no audioRoute payload.
        for (outcome, wantStatus) in [
            (MobileAudioRoutePickerOutcome.unsupported("No route button."), "unsupported"),
            (MobileAudioRoutePickerOutcome.cancelled("Dismissed."), "cancelled"),
            (MobileAudioRoutePickerOutcome.failed("Failed."), "failed")
        ] {
            let presenter = FakeAudioRoutePresenter(outcome: outcome)
            var results: [MobileServiceResult] = []
            MobileAudioRouteCoordinator().perform(
                explicitReq,
                nativeServices: true,
                allowRouteSelection: true,
                admittedAction: true,
                isForegroundActive: true,
                presenter: presenter
            ) { results.append($0) }
            precondition(presenter.presentCalls == 1)
            precondition(results.count == 1 && results[0].status == wantStatus)
            precondition(results[0].wire["audioRoute"] == nil)
        }

        // 5. Mid-flight cancellation settles once as cancelled and ignores late presenter completion.
        let asyncPresenter = FakeAudioRoutePresenter(outcome: .handedOff(btRoute), deferCompletion: true)
        let coordinator = MobileAudioRouteCoordinator()
        var asyncResults: [MobileServiceResult] = []
        coordinator.perform(
            explicitReq,
            nativeServices: true,
            allowRouteSelection: true,
            admittedAction: true,
            isForegroundActive: true,
            presenter: asyncPresenter
        ) { asyncResults.append($0) }
        precondition(asyncResults.isEmpty)
        coordinator.cancel()
        coordinator.cancel()
        asyncPresenter.finishDeferred()
        precondition(asyncPresenter.cancelCalls == 1)
        precondition(asyncResults.count == 1 && asyncResults[0].status == "cancelled")
        precondition(asyncResults[0].wire["audioRoute"] == nil)

        // Non-completed MobileServiceResult never emits audioRoute on the wire.
        for status in ["cancelled", "unsupported", "failed", "denied"] {
            let res = MobileServiceResult(status: status, audioRoute: MobileAudioRouteSelectionResult(handedOff: true, route: btRoute))
            precondition(res.wire["audioRoute"] == nil)
        }

        // 6. Selective legacy hello downgrade WITH microphone recording configured.
        let withMic = MobileHelloNegotiation(
            capabilities: [
                "navigation/v1": "available",
                "editor/v1": "available",
                "audio/v1": "available",
                "network/v1": "available"
            ],
            operations: [
                "audio/v1": ["record", "select-route"],
                "network/v1": ["status"]
            ]
        )
        let downgradedWithMic = withMic.retry(
            transportError: nil,
            protocolError: #"nativeui: invalid operation "select-route" for capability "audio/v1""#
        )!
        precondition(downgradedWithMic.capabilities["audio/v1"] == "available")
        precondition(downgradedWithMic.operations["audio/v1"] == ["record"])
        precondition(downgradedWithMic.operations["network/v1"] == ["status"])
        precondition(downgradedWithMic.includeOperations)
        // Repeating the same rejection does not loop.
        precondition(downgradedWithMic.retry(
            transportError: nil,
            protocolError: #"nativeui: invalid operation "select-route" for capability "audio/v1""#
        ) == nil)
        // Very old runtime rejecting operations keeps audio/v1=available when record was configured.
        let legacyWithMic = withMic.retry(transportError: "nativeui: invalid command", protocolError: nil)!
        precondition(!legacyWithMic.includeOperations)
        precondition(legacyWithMic.capabilities["audio/v1"] == "available")
        precondition(legacyWithMic.helloPayload()["operations"] == nil)

        // 7. Selective legacy hello downgrade WITHOUT microphone recording configured.
        let withoutMic = MobileHelloNegotiation(
            capabilities: [
                "navigation/v1": "available",
                "editor/v1": "available",
                "audio/v1": "available",
                "network/v1": "available"
            ],
            operations: [
                "audio/v1": ["select-route"],
                "network/v1": ["status"]
            ]
        )
        let downgradedWithoutMic = withoutMic.retry(
            transportError: nil,
            protocolError: #"nativeui: invalid operation for capability "audio/v1""#
        )!
        precondition(downgradedWithoutMic.capabilities["audio/v1"] == "unavailable")
        precondition(downgradedWithoutMic.operations["audio/v1"] == nil)
        precondition(downgradedWithoutMic.operations["network/v1"] == ["status"])
        precondition(downgradedWithoutMic.includeOperations)
        // Repeating does not loop.
        precondition(downgradedWithoutMic.retry(
            transportError: nil,
            protocolError: #"nativeui: invalid operation for capability "audio/v1""#
        ) == nil)
        // Very old runtime rejecting operations downgrades audio/v1 to unavailable when select-route was the only op.
        let legacyWithoutMic = withoutMic.retry(transportError: "nativeui: invalid command", protocolError: nil)!
        precondition(!legacyWithoutMic.includeOperations)
        precondition(legacyWithoutMic.capabilities["audio/v1"] == "unavailable")
        precondition(legacyWithoutMic.helloPayload()["operations"] == nil)
    }
}
`

const audioRouteCatalystChecks = `
import UIKit
import AVFoundation
import AVKit

final class StubAsyncRoutePresenter: MobileAudioRoutePickerPresenter {
    var pending: ((MobileAudioRoutePickerOutcome) -> Void)?
    private(set) var presentCalls = 0
    private(set) var cancelCalls = 0

    func presentRoutePicker(completion: @escaping (MobileAudioRoutePickerOutcome) -> Void) {
        presentCalls += 1
        pending = completion
    }

    func cancel() {
        cancelCalls += 1
    }
}

final class AudioRouteCatalystApp: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let configuration = UISceneConfiguration(name: nil, sessionRole: session.role)
        configuration.delegateClass = AudioRouteCatalystScene.self
        return configuration
    }
}

final class AudioRouteCatalystScene: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?

    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        let win = UIWindow(windowScene: scene as! UIWindowScene)
        window = win
        RunLoop.main.perform {
            do {
                try AudioRouteCatalystChecks.run(window: win)
                exit(EXIT_SUCCESS)
            } catch {
                FileHandle.standardError.write(Data("AudioRouteCatalystChecks error: \(error)\n".utf8))
                exit(EXIT_FAILURE)
            }
        }
    }
}

@main
enum AudioRouteCatalystChecks {
    static func sendGo(_ payload: [String: Any]) throws -> [String: Any] {
        let data = try JSONSerialization.data(withJSONObject: payload)
        FileHandle.standardOutput.write(data)
        FileHandle.standardOutput.write(Data("\n".utf8))
        guard let line = readLine() else { preconditionFailure("EOF from Go runtime") }
        return try JSONSerialization.jsonObject(with: Data(line.utf8)) as! [String: Any]
    }

    static func runRunner(_ runner: GofastrServiceRunner, requestJSON: String) -> [String: Any] {
        var replyJSON: String?
        runner.perform(requestJSON: requestJSON) { replyJSON = $0 }
        let deadline = Date().addingTimeInterval(10)
        while replyJSON == nil && Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        precondition(replyJSON != nil, "runner did not settle")
        return try! JSONSerialization.jsonObject(with: Data(replyJSON!.utf8)) as! [String: Any]
    }

    static func main() {
        UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(AudioRouteCatalystApp.self))
    }

    static func run(window: UIWindow) throws {
        // 1. AVAudioSession.Port -> MobileAudioRouteOutputKind mapping across all port types.
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .builtInSpeaker) == .speaker)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .builtInReceiver) == .earpiece)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .headphones, hasWiredHeadsetMic: false) == .wiredHeadphones)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .headphones, hasWiredHeadsetMic: true) == .wiredHeadset)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .bluetoothA2DP) == .bluetoothA2DP)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .bluetoothHFP) == .bluetoothSCO)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .bluetoothLE) == .bluetoothLE)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .usbAudio) == .usb)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .HDMI) == .hdmi)
        for otherPort: AVAudioSession.Port in [.airPlay, .carAudio, .lineOut, .displayPort, .thunderbolt, .fireWire, .PCI, .AVB, .virtual, AVAudioSession.Port(rawValue: "UnknownFuturePort")] {
            precondition(GofastrAudioRouteSnapshot.outputKind(for: otherPort) == .other)
        }
        precondition(GofastrAudioRouteSnapshot.snapshot(outputPorts: []) == nil)
        let wiredHeadsetSnap = GofastrAudioRouteSnapshot.snapshot(outputPorts: [.headphones, .headphones], inputPorts: [.headsetMic])!
        precondition(wiredHeadsetSnap.outputs == [.wiredHeadset] && !wiredHeadsetSnap.bluetoothActive && wiredHeadsetSnap.hasExternalOutput)
        let mixedSnap = GofastrAudioRouteSnapshot.snapshot(outputPorts: [.airPlay, .bluetoothA2DP, .builtInSpeaker, .bluetoothA2DP])!
        precondition(mixedSnap.outputs == [.speaker, .bluetoothA2DP, .other] && mixedSnap.bluetoothActive && mixedSnap.hasExternalOutput)
        // Reading live AVAudioSession.sharedInstance().currentRoute must never crash.
        _ = GofastrAudioRouteSnapshot.currentRoute()

        // 2. Capability checks on the Mac Catalyst bundle (no NSMicrophoneUsageDescription in Info.plist).
        precondition(!GofastrServiceRunner.microphoneRecordingAvailable)
        precondition(GofastrServiceRunner.capabilities()["audio/v1"] == "unavailable")
        precondition(GofastrServiceRunner.nativeCapabilities()["audio/v1"] == "available")

        func waitUntil(timeout: TimeInterval = 5, _ condition: () -> Bool) -> Bool {
            let deadline = Date().addingTimeInterval(timeout)
            while !condition() && Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            return condition()
        }

        // 3. Real GofastrAudioRoutePickerPresenter + MobileAudioRoutePickerController UIKit sheet checks.
        let detachedVC = UIViewController()
        _ = detachedVC.view
        var detachedOutcome: MobileAudioRoutePickerOutcome?
        GofastrAudioRoutePickerPresenter(presenter: detachedVC, isForegroundActive: { true }, requireForegroundActiveScene: false, animated: false)
            .presentRoutePicker { detachedOutcome = $0 }
        if case .cancelled = detachedOutcome {} else { preconditionFailure("detached presenter should cancel: \(String(describing: detachedOutcome))") }
        precondition(detachedVC.presentedViewController == nil)

        let vc = UIViewController()
        window.rootViewController = vc
        window.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        window.isHidden = false
        window.layoutIfNeeded()
        _ = vc.view

        // Inactive foreground (e.g. backgrounded, privacy-shielded, or locked editor) settles cancelled with no sheet presented.
        var inactiveOutcome: MobileAudioRoutePickerOutcome?
        GofastrAudioRoutePickerPresenter(presenter: vc, isForegroundActive: { false }, requireForegroundActiveScene: false, animated: false)
            .presentRoutePicker { inactiveOutcome = $0 }
        if case .cancelled = inactiveOutcome {} else { preconditionFailure("inactive presenter should cancel") }
        precondition(vc.presentedViewController == nil)

        // Inactive scene settles cancelled when requireForegroundActiveScene is true (production default).
        if window.windowScene?.activationState != .foregroundActive {
            var inactiveSceneOutcome: MobileAudioRoutePickerOutcome?
            GofastrAudioRoutePickerPresenter(presenter: vc, isForegroundActive: { true }, requireForegroundActiveScene: true, animated: false)
                .presentRoutePicker { inactiveSceneOutcome = $0 }
            if case .cancelled = inactiveSceneOutcome {} else { preconditionFailure("inactive windowScene should cancel") }
            precondition(vc.presentedViewController == nil)
        }

        // Already-presenting modal refuses presentation and settles cancelled without replacing the modal.
        let blockingModal = UIViewController()
        vc.present(blockingModal, animated: false)
        precondition(waitUntil { vc.presentedViewController === blockingModal }, "blocking modal did not present")
        var blockedOutcome: MobileAudioRoutePickerOutcome?
        GofastrAudioRoutePickerPresenter(presenter: vc, isForegroundActive: { true }, requireForegroundActiveScene: false, animated: false)
            .presentRoutePicker { blockedOutcome = $0 }
        if case .cancelled = blockedOutcome {} else { preconditionFailure("modal-blocked presenter should cancel") }
        precondition(vc.presentedViewController === blockingModal)
        blockingModal.dismiss(animated: false)
        precondition(waitUntil { vc.presentedViewController == nil }, "blocking modal did not dismiss")

        // 3a. Visible native "Audio output" sheet: real AVRoutePickerView, live route-change & delegate updates, Done settlement.
        let speakerRoute = GofastrAudioRouteSnapshot.snapshot(outputPorts: [.builtInSpeaker])!
        let stubPickerRoute = GofastrAudioRouteSnapshot.snapshot(outputPorts: [.bluetoothA2DP])!
        let wiredRoute = GofastrAudioRouteSnapshot.snapshot(outputPorts: [.headphones])!
        var currentStubRoute: MobileAudioRoute? = speakerRoute
        var routeReads = 0
        var doneOutcomes: [MobileAudioRoutePickerOutcome] = []
        let donePicker = AVRoutePickerView(frame: .zero)
        let donePresenter = GofastrAudioRoutePickerPresenter(
            presenter: vc,
            isForegroundActive: { true },
            requireForegroundActiveScene: false,
            makeRoutePickerView: { donePicker },
            readCurrentRoute: { routeReads += 1; return currentStubRoute },
            animated: false
        )
        donePresenter.presentRoutePicker { doneOutcomes.append($0) }
        precondition(waitUntil { vc.presentedViewController != nil }, "Audio output sheet did not present")
        guard let doneNav = vc.presentedViewController as? UINavigationController,
              let doneSheet = doneNav.viewControllers.first as? MobileAudioRoutePickerController else {
            preconditionFailure("expected UINavigationController wrapping MobileAudioRoutePickerController")
        }
        precondition(doneOutcomes.isEmpty, "sheet must wait for user interaction before settling")
        precondition(doneSheet.title == "Audio output")
        precondition(doneSheet.navigationItem.leftBarButtonItem?.title == "Cancel")
        precondition(doneSheet.navigationItem.leftBarButtonItem?.accessibilityIdentifier == "native.audio.route.cancel")
        precondition(doneSheet.navigationItem.rightBarButtonItem?.title == "Done")
        precondition(doneSheet.navigationItem.rightBarButtonItem?.accessibilityIdentifier == "native.audio.route.done")
        precondition(doneSheet.statusLabel.accessibilityIdentifier == "native.audio.route.status")
        precondition(doneSheet.statusLabel.text == "Current output: speaker")
        precondition(doneSheet.instructionLabel.text == "Tap the route button to choose an audio output device, then tap Done.")
        precondition(doneSheet.routePickerView === donePicker)
        precondition(donePicker.alpha == 1.0 && !donePicker.isHidden && donePicker.isUserInteractionEnabled)
        precondition(!donePicker.accessibilityElementsHidden)
        precondition(donePicker.accessibilityIdentifier == "native.audio.route.picker")
        precondition(donePicker.accessibilityLabel == "Choose audio output")
        precondition(!donePicker.prioritizesVideoDevices)
        precondition(donePicker.delegate === doneSheet)
        precondition(doneNav.presentationController?.delegate === doneSheet)
        doneSheet.view.frame = CGRect(x: 0, y: 0, width: 390, height: 420)
        doneSheet.view.setNeedsLayout()
        doneSheet.view.layoutIfNeeded()
        precondition(donePicker.frame.width >= 44 && donePicker.frame.height >= 44, "route picker touch target must be >= 44x44 pt, got \(donePicker.frame)")

        // willResignActive (e.g. AirPlay/Bluetooth popover opening) must NOT spuriously cancel the sheet.
        NotificationCenter.default.post(name: UIApplication.willResignActiveNotification, object: nil)
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        precondition(doneOutcomes.isEmpty && vc.presentedViewController === doneNav)

        // Live AVAudioSession.routeChangeNotification updates coarse output status without settling.
        currentStubRoute = stubPickerRoute
        NotificationCenter.default.post(name: AVAudioSession.routeChangeNotification, object: nil)
        precondition(waitUntil { doneSheet.statusLabel.text == "Current output: bluetooth-a2dp" }, "status label did not update on routeChangeNotification")
        precondition(doneOutcomes.isEmpty && vc.presentedViewController === doneNav)

        // AVRoutePickerViewDelegate routePickerViewDidEndPresentingRoutes refreshes coarse output status without settling.
        currentStubRoute = wiredRoute
        doneSheet.routePickerViewDidEndPresentingRoutes(donePicker)
        precondition(doneSheet.statusLabel.text == "Current output: wired-headphones")
        precondition(doneOutcomes.isEmpty && vc.presentedViewController === doneNav)

        // Tapping Done reads a fresh coarse snapshot, dismisses the sheet, cleans up delegates, and settles once.
        let readsBeforeDone = routeReads
        doneSheet.completeSelection()
        doneSheet.completeSelection()
        doneSheet.cancelSelection()
        donePresenter.cancel()
        precondition(waitUntil { doneOutcomes.count == 1 && vc.presentedViewController == nil }, "Done did not dismiss and settle once")
        precondition(doneOutcomes == [.handedOff(wiredRoute)] && routeReads == readsBeforeDone + 1)
        precondition(donePicker.delegate == nil && doneNav.presentationController?.delegate == nil)

        // 3b. Cancel bar button dismisses and settles once as cancelled.
        var cancelOutcomes: [MobileAudioRoutePickerOutcome] = []
        let cancelPicker = AVRoutePickerView(frame: .zero)
        let cancelPresenter = GofastrAudioRoutePickerPresenter(
            presenter: vc,
            isForegroundActive: { true },
            requireForegroundActiveScene: false,
            makeRoutePickerView: { cancelPicker },
            readCurrentRoute: { speakerRoute },
            animated: false
        )
        cancelPresenter.presentRoutePicker { cancelOutcomes.append($0) }
        precondition(waitUntil { vc.presentedViewController != nil }, "Cancel test sheet did not present")
        let cancelNav = vc.presentedViewController as! UINavigationController
        let cancelSheet = cancelNav.viewControllers.first as! MobileAudioRoutePickerController
        cancelSheet.cancelSelection()
        cancelSheet.completeSelection()
        precondition(waitUntil { cancelOutcomes.count == 1 && vc.presentedViewController == nil }, "Cancel did not dismiss and settle once")
        precondition(cancelOutcomes == [.cancelled("Audio route selection was cancelled.")])
        precondition(cancelPicker.delegate == nil)

        // 3c. Interactive swipe-to-dismiss settles once as cancelled.
        var swipeOutcomes: [MobileAudioRoutePickerOutcome] = []
        let swipePicker = AVRoutePickerView(frame: .zero)
        let swipePresenter = GofastrAudioRoutePickerPresenter(
            presenter: vc,
            isForegroundActive: { true },
            requireForegroundActiveScene: false,
            makeRoutePickerView: { swipePicker },
            readCurrentRoute: { speakerRoute },
            animated: false
        )
        swipePresenter.presentRoutePicker { swipeOutcomes.append($0) }
        precondition(waitUntil { vc.presentedViewController != nil }, "Swipe test sheet did not present")
        let swipeNav = vc.presentedViewController as! UINavigationController
        let swipeSheet = swipeNav.viewControllers.first as! MobileAudioRoutePickerController
        let swipePresentationController = swipeNav.presentationController!
        swipeNav.dismiss(animated: false)
        precondition(waitUntil { vc.presentedViewController == nil }, "Swipe test sheet did not dismiss")
        swipeSheet.presentationControllerDidDismiss(swipePresentationController)
        swipeSheet.presentationControllerDidDismiss(swipePresentationController)
        swipePresenter.cancel()
        precondition(swipeOutcomes == [.cancelled("Audio route selection was cancelled.")])
        precondition(swipePicker.delegate == nil)

        // 3d. Backgrounding (didEnterBackgroundNotification) dismisses sheet, removes observers, and settles once.
        var bgReads = 0
        var bgOutcomes: [MobileAudioRoutePickerOutcome] = []
        let bgPicker = AVRoutePickerView(frame: .zero)
        let bgPresenter = GofastrAudioRoutePickerPresenter(
            presenter: vc,
            isForegroundActive: { true },
            requireForegroundActiveScene: false,
            makeRoutePickerView: { bgPicker },
            readCurrentRoute: { bgReads += 1; return speakerRoute },
            animated: false
        )
        bgPresenter.presentRoutePicker { bgOutcomes.append($0) }
        precondition(waitUntil { vc.presentedViewController != nil }, "Background test sheet did not present")
        let bgReadsBeforeNotification = bgReads
        NotificationCenter.default.post(name: UIApplication.didEnterBackgroundNotification, object: nil)
        precondition(waitUntil { bgOutcomes.count == 1 && vc.presentedViewController == nil }, "Backgrounding did not dismiss and settle once")
        precondition(bgOutcomes == [.cancelled("Audio route selection was cancelled.")])
        precondition(bgPicker.delegate == nil)
        // Route change after background dismissal must not fire leaked observers.
        NotificationCenter.default.post(name: AVAudioSession.routeChangeNotification, object: nil)
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        precondition(bgReads == bgReadsBeforeNotification, "routeChangeNotification observer leaked after dismissal")

        // 3e. External cancel() (owner loss / privacy lock) dismisses sheet and settles once.
        var lockOutcomes: [MobileAudioRoutePickerOutcome] = []
        let lockPicker = AVRoutePickerView(frame: .zero)
        let lockPresenter = GofastrAudioRoutePickerPresenter(
            presenter: vc,
            isForegroundActive: { true },
            requireForegroundActiveScene: false,
            makeRoutePickerView: { lockPicker },
            readCurrentRoute: { speakerRoute },
            animated: false
        )
        lockPresenter.presentRoutePicker { lockOutcomes.append($0) }
        precondition(waitUntil { vc.presentedViewController != nil }, "Privacy-lock test sheet did not present")
        lockPresenter.cancel()
        lockPresenter.cancel()
        precondition(waitUntil { lockOutcomes.count == 1 && vc.presentedViewController == nil }, "External cancel() did not dismiss and settle once")
        precondition(lockOutcomes == [.cancelled("Audio route selection was cancelled.")])
        precondition(lockPicker.delegate == nil)

        // 4. Real GofastrServiceRunner: WebView refusal, downgraded session refusal, missing-mic record refusal, single active slot.
        let webViewRunner = GofastrServiceRunner(presenter: vc, openRoute: { _ in false }, nativeServices: false, admittedAction: true, isForegroundActive: { true })
        let webViewReply = runRunner(webViewRunner, requestJSON: #"{"id":"route","audioRoute":{"mode":"system-picker"}}"#)
        precondition(webViewReply["status"] as? String == "unsupported" && webViewReply["audioRoute"] == nil)

        let downgradedRunner = GofastrServiceRunner(
            presenter: vc,
            openRoute: { _ in false },
            nativeServices: true,
            admittedAction: true,
            isForegroundActive: { true },
            allowAudioRouteSelection: false
        )
        let downgradedReply = runRunner(downgradedRunner, requestJSON: #"{"id":"route","audioRoute":{"mode":"system-picker"}}"#)
        precondition(downgradedReply["status"] as? String == "unsupported" && downgradedReply["audioRoute"] == nil)

        // Record still requires NSMicrophoneUsageDescription even though nativeCapabilities advertises audio/v1=available.
        let recordRunner = GofastrServiceRunner(presenter: vc, openRoute: { _ in false }, nativeServices: true, admittedAction: true, isForegroundActive: { true })
        let recordReply = runRunner(recordRunner, requestJSON: #"{"id":"rec","audio":{"title":"Voice note"}}"#)
        precondition(recordReply["status"] as? String == "unsupported")

        // Single active service slot + mid-flight cancel + late callback ignored (resign-active does not double-settle).
        let asyncPresenter = StubAsyncRoutePresenter()
        let slotRunner = GofastrServiceRunner(
            presenter: vc,
            openRoute: { _ in false },
            nativeServices: true,
            admittedAction: true,
            isForegroundActive: { true },
            audioRoutePickerPresenterFactory: { _ in asyncPresenter }
        )
        var firstOutcomes: [String] = []
        slotRunner.perform(requestJSON: #"{"id":"route","audioRoute":{"mode":"system-picker"}}"#) { firstOutcomes.append($0) }
        let waitPresent = Date().addingTimeInterval(5)
        while asyncPresenter.presentCalls == 0 && Date() < waitPresent {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        precondition(asyncPresenter.presentCalls == 1)
        // Second concurrent call is rejected while slot is active.
        let busyReply = runRunner(slotRunner, requestJSON: #"{"id":"route-2","audioRoute":{"mode":"system-picker"}}"#)
        precondition(busyReply["status"] as? String == "failed")
        // Cancelling settles once, frees slot, and ignores late presenter completion.
        slotRunner.cancel()
        let waitCancel = Date().addingTimeInterval(5)
        while firstOutcomes.isEmpty && Date() < waitCancel {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        asyncPresenter.pending?(.handedOff(stubPickerRoute))
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        precondition(asyncPresenter.cancelCalls == 1)
        precondition(firstOutcomes.count == 1)
        let cancelledObj = try JSONSerialization.jsonObject(with: Data(firstOutcomes[0].utf8)) as! [String: Any]
        precondition(cancelledObj["status"] as? String == "cancelled" && cancelledObj["audioRoute"] == nil)

        // 5. Full end-to-end UIKit GofastrServiceRunner <-> real Go nativeui.Runtime round-trip.
        let hello = try sendGo([
            "version": 1,
            "kind": "hello",
            "hello": [
                "minimum": 1,
                "maximum": 1,
                "renderer": "uikit",
                "capabilities": [
                    "navigation/v1": "available",
                    "editor/v1": "available",
                    "audio/v1": "available"
                ],
                "operations": [
                    "audio/v1": ["select-route"]
                ]
            ]
        ])
        let connection = hello["connection"] as! String
        let contract = hello["contract"] as! [String: Any]
        let acceptedOps = (contract["operations"] as! [String: [String]])["audio/v1"]!
        precondition(acceptedOps == ["select-route"])

        let opened = try sendGo([
            "version": 1, "kind": "open", "connection": connection, "route": "/player"
        ])
        let instance = opened["instance"] as! String

        // Record action is refused by Go runtime when only select-route is advertised.
        _ = try sendGo([
            "version": 1, "kind": "action", "connection": connection, "instance": instance,
            "revision": 1, "requestId": "rec-1", "action": "record", "values": ["notes": "draft"]
        ])
        let recComplete = try sendGo([
            "version": 1, "kind": "complete", "connection": connection, "instance": instance,
            "revision": 1, "requestId": "rec-1", "values": ["notes": "draft"]
        ])
        precondition((recComplete["error"] as? [String: Any])?["code"] as? String == "unsupported")

        // Select-route action is admitted by Go runtime and executed by real GofastrServiceRunner.
        _ = try sendGo([
            "version": 1, "kind": "action", "connection": connection, "instance": instance,
            "revision": 1, "requestId": "route-1", "action": "output", "values": ["notes": "draft"]
        ])
        let routeComplete = try sendGo([
            "version": 1, "kind": "complete", "connection": connection, "instance": instance,
            "revision": 1, "requestId": "route-1", "values": ["notes": "draft"]
        ])
        let serviceID = routeComplete["serviceId"] as! String
        let response = routeComplete["response"] as! [String: Any]
        let serviceObj = response["service"] as! [String: Any]
        let serviceJSON = String(decoding: try JSONSerialization.data(withJSONObject: serviceObj), as: UTF8.self)

        // Exercise the real GofastrAudioRoutePickerPresenter sheet end-to-end with Go nativeui.Runtime.
        var e2eRoute = speakerRoute
        let e2eRunner = GofastrServiceRunner(
            presenter: vc,
            openRoute: { _ in false },
            nativeServices: true,
            admittedAction: true,
            isForegroundActive: { true },
            allowAudioRouteSelection: true,
            audioRoutePickerPresenterFactory: { hostPresenter in
                GofastrAudioRoutePickerPresenter(
                    presenter: hostPresenter,
                    isForegroundActive: { true },
                    requireForegroundActiveScene: false,
                    readCurrentRoute: { e2eRoute },
                    animated: false
                )
            }
        )
        var runnerReplyJSON: String?
        e2eRunner.perform(requestJSON: serviceJSON) { runnerReplyJSON = $0 }
        precondition(waitUntil { vc.presentedViewController != nil }, "E2E Audio output sheet did not present")
        let e2eNav = vc.presentedViewController as! UINavigationController
        let e2eSheet = e2eNav.viewControllers.first as! MobileAudioRoutePickerController
        e2eRoute = stubPickerRoute
        e2eSheet.completeSelection()
        precondition(waitUntil { runnerReplyJSON != nil && vc.presentedViewController == nil }, "E2E Audio output sheet did not settle")
        let runnerResult = try JSONSerialization.jsonObject(with: Data(runnerReplyJSON!.utf8)) as! [String: Any]
        precondition(runnerResult["status"] as? String == "completed")

        let settled = try sendGo([
            "version": 1, "kind": "service-result", "connection": connection, "instance": instance,
            "revision": 2, "requestId": "route-done", "serviceId": serviceID,
            "values": ["notes": "newer draft"],
            "serviceResult": runnerResult
        ])
        precondition(settled["error"] == nil)
        let done = try sendGo([
            "version": 1, "kind": "complete", "connection": connection, "instance": instance,
            "revision": 2, "requestId": "route-done", "values": ["notes": "newer draft"]
        ])
        precondition(done["error"] == nil)
        let doneResponse = done["response"] as! [String: Any]
        precondition(doneResponse["announcement"] as? String == "Audio output picker opened.")
        let doneEditor = done["editor"] as! [String: Any]
        precondition(doneEditor["dirty"] as? Bool == true)
        precondition((doneEditor["values"] as? [String: String])?["notes"] == "newer draft")
    }
}
`
