package ios

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestDeviceSnapshotsAndSpeechSwiftContract(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	requests := []nativeui.ServiceRequest{
		{ID: "path", Network: &network.Request{Operation: network.Status}},
		{ID: "info", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo}},
		{ID: "battery", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadBattery}},
		{ID: "dictate", Speech: &speech.Request{Operation: speech.Recognize, Language: "en-US", Policy: speech.Default}},
		{ID: "speak", Speech: &speech.Request{Operation: speech.Speak, Text: "Hello", Policy: speech.Default}},
	}
	input, output := filepath.Join(dir, "requests.json"), filepath.Join(dir, "results.json")
	data, err := json.Marshal(requests)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(input, data, 0o600); err != nil {
		t.Fatal(err)
	}
	compileRunChecks(t, dir, "device-speech-checks", deviceSpeechChecks, "device and speech checks do not compile",
		"snapshot or speech wire, authorization, cancellation, or lifecycle regression",
		swiftSources(t, dir, Sources, rendererSourceFiles...), []string{input, output})
	data, err = os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var results []nativeui.ServiceResult
	if err := json.Unmarshal(data, &results); err != nil {
		t.Fatal(err)
	}
	if len(results) != len(requests) {
		t.Fatalf("expected %d results: %s", len(requests), data)
	}
	for _, result := range results {
		if result.Status != nativeui.EffectCompleted {
			t.Fatalf("expected completed result: %s", data)
		}
	}
	if got := results[0].Network; got == nil || !got.ValidationUnknown || got.Validated || !got.Connected || !got.Metered {
		t.Fatalf("incorrect path: %s", data)
	}
	if err := requests[0].Network.Accept(*results[0].Network); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		if results[i].DeviceInfo == nil {
			t.Fatalf("missing snapshot: %s", data)
		}
		if err := requests[i].DeviceInfo.Accept(*results[i].DeviceInfo); err != nil {
			t.Fatal(err)
		}
	}
	if battery := results[2].DeviceInfo.Battery; battery.LevelKnown || battery.Level != 0 ||
		battery.PowerSource != deviceinfo.UnknownSource || battery.State != deviceinfo.UnknownState || !battery.PowerSave {
		t.Fatalf("unknown battery fields were lost: %s", data)
	}
	for i := 3; i <= 4; i++ {
		if err := requests[i].Speech.Accept(results[i].Transcript); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSpeechPolicyUIKit(t *testing.T) {
	var snapshots []nativeui.ServiceResult
	runUIKitCatalystCommandChecks(t, `
import UIKit
import Speech

@main enum Checks {
    static func main() throws {
        let provider = GofastrSpeechProvider()
        for local in [false, true] {
            let buffer = GofastrSpeechProvider.recognitionRequest(onDevice: local)
            precondition(buffer.requiresOnDeviceRecognition == local)
        }
        let unavailable = MobileSpeechRequest(operation: .speak, text: "private", language: "fr-CA", policy: .requireOnDevice)
        precondition(!provider.supportsOnDevice(unavailable))
        for local in [true, false] {
            do {
                try provider.start(unavailable, onDevice: local) { _ in preconditionFailure() }
                preconditionFailure("sent text without a verified local voice")
            } catch MobileServiceFailure.unsupported {}
        }
        let presenter = UIViewController()
        let runner = GofastrServiceRunner(presenter: presenter, openRoute: { _ in false }, nativeServices: true, admittedAction: true)
        for operation in ["recognition-status", "synthesis-status"] {
            var result: String?
            let json = #"{"id":"check","speech":{"operation":"\#(operation)","language":"fr-CA"}}"#
            runner.perform(requestJSON: json) { result = $0 }
            let end = Date().addingTimeInterval(10)
            while result == nil && Date() < end { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
            precondition(presenter.presentedViewController == nil)
            FileHandle.standardOutput.write(Data((result! + "\n").utf8))
            _ = readLine()
        }
    }
}`, func(line string) (string, error) {
		var result nativeui.ServiceResult
		if err := json.Unmarshal([]byte(line), &result); err != nil {
			return "", err
		}
		snapshots = append(snapshots, result)
		return "ok", nil
	})
	if len(snapshots) != 2 {
		t.Fatalf("missing snapshots: %+v", snapshots)
	}
	for index, op := range []speech.Operation{speech.RecognitionStatus, speech.SynthesisStatus} {
		result := snapshots[index]
		request := speech.Request{Operation: op, Language: "fr-CA"}
		if err := request.AcceptCapabilities(result.SpeechCapabilities); err != nil || result.Status != nativeui.EffectCompleted || result.SpeechCapabilities.Configured != (op == speech.SynthesisStatus) {
			t.Fatalf("%s: %+v %+v %v", op, result, result.SpeechCapabilities, err)
		}
	}
}

const deviceSpeechChecks = `
import Foundation

final class SpeechProvider: MobileSpeechProviding {
    var mic = MobileSpeechAuthorization.undetermined
    var speech = MobileSpeechAuthorization.undetermined
    var requests: [MobileSpeechPermission] = []
    var pending: ((MobileSpeechAuthorization) -> Void)?
    var event: ((MobileSpeechEvent) -> Void)?
    var startCount = 0
    var localAvailable = false
    var routes: [Bool] = []
    var probes = 0
    var endCount = 0
    var stopCount = 0

    func authorization(for permission: MobileSpeechPermission) -> MobileSpeechAuthorization {
        permission == .microphone ? mic : speech
    }
    func requestAuthorization(for permission: MobileSpeechPermission, completion: @escaping (MobileSpeechAuthorization) -> Void) {
        requests.append(permission)
        pending = completion
    }
    func answer(_ authorization: MobileSpeechAuthorization) {
        if requests.last == .microphone { mic = authorization }
        else { speech = authorization }
        let callback = pending
        pending = nil
        callback?(authorization)
    }
    func supportsOnDevice(_ request: MobileSpeechRequest) -> Bool { probes += 1; return localAvailable }
    func start(_ request: MobileSpeechRequest, onDevice: Bool, event: @escaping (MobileSpeechEvent) -> Void) throws {
        routes.append(onDevice)
        startCount += 1
        self.event = event
    }
    func endInput() { endCount += 1 }
    func stop() {
        stopCount += 1
        event?(.cancelled) // Some providers call back synchronously while stopping.
    }
}

final class Operation {
    let provider = SpeechProvider()
    var active = true
    var result: MobileServiceResult?
    var count = 0
    lazy var session = MobileSpeechSession(request, provider: provider, isActive: { [weak self] in self?.active == true },
        update: { _ in }, completion: { [weak self] result in
            guard let self else { preconditionFailure("lost operation") }
            precondition(self.provider.stopCount == 1, "settled before releasing provider")
            self.result = result
            self.count += 1
        })
    let request: MobileSpeechRequest

    init(_ request: MobileSpeechRequest) { self.request = request }
    func expect(_ status: String) {
        precondition(count == 1 && result?.status == status && session.phase == .finished)
        if status != "completed" { precondition(result?.wire["transcript"] == nil) }
    }
}

@main struct Checks {
    static func main() throws {
        let decoder = JSONDecoder()
        let requests = try decoder.decode([MobileServiceRequest].self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        for request in requests { try request.validate() }
        let roundTrip = try decoder.decode([MobileServiceRequest].self, from: JSONEncoder().encode(requests))
        precondition(roundTrip[0].network?.operation == "status" && roundTrip[4].speech?.text == "Hello")
        for invalid in [
            #"{"id":"bad","network":{"operation":"subscribe"}}"#,
            #"{"id":"bad","speech":{"operation":"speak","text":" "}}"#,
            #"{"id":"bad","speech":{"operation":"speak","text":"hi\u0000"}}"#,
            #"{"id":"bad","speech":{"operation":"recognize","language":"en_US"}}"#,
            #"{"id":"bad","speech":{"operation":"recognize","text":"extra"}}"#,
            #"{"id":"bad","speech":{"operation":"recognize"},"deviceInfo":{"operation":"battery"}}"#
        ] {
            let request = try decoder.decode(MobileServiceRequest.self, from: Data(invalid.utf8))
            precondition((try? request.validate()) == nil)
        }
        let disconnected = MobileNetworkResult(connected: false, transport: "wifi", expensive: true)
        precondition(disconnected.transport == "none" && !disconnected.metered && !disconnected.validationUnknown)
        let charged = MobileDeviceInfoResult.Battery(fraction: 0.417, state: .charging, powerSave: false)
        precondition(charged.levelKnown && charged.level == 42 && charged.powerSource == "unknown")
        let unplugged = MobileDeviceInfoResult.Battery(fraction: 0, state: .discharging, powerSave: true)
        precondition(unplugged.levelKnown && unplugged.level == 0 && unplugged.powerSource == "none")
        let info = MobileDeviceInfoResult.Info(model: "iPhone", osVersion: "16.0", locale: "en-US", appVersion: "1.0")
        let invalidLocale = MobileDeviceInfoResult.Info(model: "iPhone", osVersion: "16.0", locale: "invalid_locale", appVersion: "1.0")
        precondition(invalidLocale.locale == "und")

        let dictate = roundTrip[3].speech!
        let speak = roundTrip[4].speech!
        for original in [dictate, speak] {
            for policy: MobileSpeechRequest.Policy? in [nil, .default, .preferOnDevice, .requireOnDevice] {
                for local in [false, true] {
                    var request = original
                    request.policy = policy
                    let operation = Operation(try decoder.decode(MobileSpeechRequest.self, from: JSONEncoder().encode(request)))
                    operation.provider.localAvailable = local
                    if policy == nil {
                        do {
                            try operation.request.validate()
                            preconditionFailure("UIKit speech requires an explicit policy")
                        } catch MobileServiceFailure.unsupported {}
                        operation.session.begin()
                        operation.expect("unsupported")
                        precondition(operation.provider.requests.isEmpty && operation.provider.routes.isEmpty)
                        precondition(operation.provider.probes == 0)
                        continue
                    }
                    try operation.request.validate()
                    operation.provider.mic = .granted
                    operation.provider.speech = .granted
                    operation.session.begin()
                    let optedIn = policy == .requireOnDevice || policy == .preferOnDevice
                    precondition(operation.provider.probes == (optedIn ? 1 : 0))
                    if policy == .requireOnDevice && !local {
                        operation.expect("unsupported")
                        precondition(operation.provider.routes.isEmpty)
                    } else {
                        precondition(operation.provider.routes == [optedIn && local])
                        operation.provider.event?(.unsupported)
                        operation.expect("unsupported")
                        precondition(operation.provider.routes.count == 1)
                    }
                }
            }
        }
        let probed = Operation(dictate)
        for (mic, recognition, expected) in [(nil, nil, "unavailable"), ("mic", " ", "unavailable"), (nil, "recognize", "unavailable"), ("mic", "recognize", "available")] {
            let caps = MobileSpeechCapabilities(microphonePurpose: mic, recognitionPurpose: recognition).facts
            precondition(caps["text-to-speech/v1"] == "available" && caps["speech-recognition/v1"] == expected)
        }
        precondition(probed.provider.requests.isEmpty && probed.provider.startCount == 0)

        let deniedMic = Operation(dictate)
        deniedMic.session.begin()
        precondition(deniedMic.provider.requests == [.microphone])
        deniedMic.provider.answer(.denied)
        deniedMic.expect("denied")
        precondition(deniedMic.provider.startCount == 0 && deniedMic.provider.requests == [.microphone])

        let deniedSpeech = Operation(dictate)
        deniedSpeech.provider.mic = .granted
        deniedSpeech.session.begin()
        precondition(deniedSpeech.provider.requests == [.speech])
        deniedSpeech.provider.answer(.denied)
        deniedSpeech.expect("denied")
        precondition(deniedSpeech.provider.startCount == 0)

        let previouslyDenied = Operation(dictate)
        previouslyDenied.provider.speech = .denied
        previouslyDenied.session.begin()
        previouslyDenied.expect("denied")
        precondition(previouslyDenied.provider.requests.isEmpty)

        for background in [false, true] {
            let pending = Operation(dictate)
            pending.session.begin()
            if background { pending.session.background() } else { pending.session.cancel() }
            pending.provider.answer(.granted)
            pending.session.resumeAuthorization()
            pending.expect("cancelled")
            precondition(pending.provider.requests == [.microphone] && pending.provider.startCount == 0)
        }

        let recognized = Operation(dictate)
        recognized.session.begin()
        recognized.active = false
        recognized.session.deactivate() // The microphone prompt made the scene inactive.
        recognized.provider.answer(.granted)
        precondition(recognized.count == 0 && recognized.provider.requests == [.microphone])
        recognized.active = true
        recognized.session.resumeAuthorization()
        recognized.session.resumeAuthorization()
        precondition(recognized.provider.requests == [.microphone, .speech])
        recognized.provider.answer(.granted)
        precondition(recognized.provider.startCount == 1 && recognized.session.phase == .listening)
        recognized.provider.event?(.partial("Hello"))
        precondition(recognized.count == 0)
        recognized.session.endInput()
        recognized.session.endInput()
        precondition(recognized.provider.endCount == 1 && recognized.session.phase == .processing)
        recognized.provider.event?(.recognized("Hello from UIKit"))
        recognized.provider.event?(.failed)
        recognized.expect("completed")

        for background in [false, true] {
            let running = Operation(dictate)
            running.provider.mic = .granted
            running.provider.speech = .granted
            running.session.begin()
            precondition(running.provider.startCount == 1 && running.provider.requests.isEmpty)
            if background { running.session.endInput(); running.session.background() }
            else { running.session.cancel() }
            running.provider.event?(.recognized("late"))
            running.expect("cancelled")
        }

        let synthesis = Operation(speak)
        synthesis.session.begin()
        precondition(synthesis.provider.startCount == 1 && synthesis.provider.requests.isEmpty)
        synthesis.provider.event?(.spoke)
        synthesis.expect("completed")
        precondition(synthesis.result?.transcript == nil)

        let backgrounded = Operation(speak)
        backgrounded.session.begin()
        backgrounded.session.deactivate()
        backgrounded.session.background()
        backgrounded.provider.event?(.spoke)
        backgrounded.expect("cancelled")

        let results: [MobileServiceResult] = [
            .init(status: "completed", network: .init(connected: true, transport: "wifi", expensive: true)),
            .init(status: "completed", deviceInfo: .init(info: info)),
            .init(status: "completed", deviceInfo: .init(battery: .init(fraction: -1, state: .unknown, powerSave: true))),
            recognized.result!, synthesis.result!
        ]
        try JSONSerialization.data(withJSONObject: results.map(\.wire)).write(to: URL(fileURLWithPath: CommandLine.arguments[2]))
    }
}
`
