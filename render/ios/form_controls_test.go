package ios

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestFormAndProgressControlsSwiftContracts(t *testing.T) {
	requireSwift(t)
	ctx := context.Background()
	app, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: drafts})
	if err != nil {
		t.Fatal(err)
	}
	send := func(cmd nativeui.Command) nativeui.Reply {
		t.Helper()
		cmd.Version = nativeui.ProtocolVersion
		return rt.Handle(ctx, cmd)
	}
	hello := send(nativeui.Command{
		Kind: "hello",
		Hello: &nativeui.Hello{
			Minimum:  1,
			Maximum:  1,
			Renderer: "uikit",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation:      nativeui.SupportAvailable,
				nativeui.CapabilityEditor:          nativeui.SupportAvailable,
				nativeui.CapabilityDrafts:          nativeui.SupportAvailable,
				nativeui.CapabilityNumberField:     nativeui.SupportAvailable,
				nativeui.CapabilitySecureTextField: nativeui.SupportAvailable,
				nativeui.CapabilitySlider:          nativeui.SupportAvailable,
				nativeui.CapabilityProgress:        nativeui.SupportAvailable,
				nativeui.CapabilityAnnouncement:    nativeui.SupportAvailable,
			},
		},
	})
	if hello.Error != nil || hello.Connection == "" {
		t.Fatalf("uikit hello failed: %+v", hello)
	}

	openRoute := func(route string) nativeui.Reply {
		t.Helper()
		reply := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: route})
		if reply.Error != nil || reply.Screen == nil {
			t.Fatalf("open %s failed: %+v", route, reply)
		}
		return reply
	}

	numberReply := openRoute("/gallery/number")
	secureReply := openRoute("/gallery/secure-text")
	sliderReply := openRoute("/gallery/slider")
	progressInitial := openRoute("/gallery/progress")

	// Advance progress once through the real Go runtime and reopen to capture updated state.
	advance := send(nativeui.Command{
		Kind:       "action",
		Connection: hello.Connection,
		Instance:   progressInitial.Instance,
		Revision:   progressInitial.Revision,
		RequestID:  "advance-1",
		Action:     "advance",
	})
	if advance.Error != nil {
		t.Fatalf("advance progress failed: %+v", advance)
	}
	completed := send(nativeui.Command{
		Kind:       "complete",
		Connection: hello.Connection,
		Instance:   progressInitial.Instance,
		Revision:   progressInitial.Revision,
		RequestID:  "advance-1",
	})
	if completed.Error != nil {
		t.Fatalf("complete advance failed: %+v", completed)
	}
	progressAdvanced := openRoute("/gallery/progress")

	// Verify read-only and disabled secure text fields through real Go runtime marshaling.
	customApp, err := nativeui.New("/secure", nativeui.Route{
		Path: "/secure",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Credentials",
				Actions: []nativeui.Action{{ID: "submit", Label: "Submit", Primary: true, Commit: true}},
				Form: &nativeui.Form{
					Fields: []nativeui.Field{
						{Key: "token", Label: "Token", Kind: nativeui.FieldSecureText, Required: true},
						{Key: "readonly", Label: "Read-only token", Kind: nativeui.FieldSecureText, ReadOnly: true},
						{Key: "disabled", Label: "Disabled token", Kind: nativeui.FieldSecureText, Disabled: true},
						{Key: "note", Label: "Note", Kind: "text", Value: "Initial"},
					},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"submit": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Announcement: "Accepted."}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	customRT, err := nativeui.NewRuntime(customApp, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	customHello := customRT.Handle(ctx, nativeui.Command{
		Version: nativeui.ProtocolVersion,
		Kind:    "hello",
		Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "uikit",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation:      nativeui.SupportAvailable,
				nativeui.CapabilityEditor:          nativeui.SupportAvailable,
				nativeui.CapabilitySecureTextField: nativeui.SupportAvailable,
				nativeui.CapabilityAnnouncement:    nativeui.SupportAvailable,
			},
		},
	})
	if customHello.Error != nil {
		t.Fatalf("custom hello failed: %+v", customHello)
	}
	customSecure := customRT.Handle(ctx, nativeui.Command{
		Version:    nativeui.ProtocolVersion,
		Kind:       "open",
		Connection: customHello.Connection,
		Route:      "/secure",
	})
	if customSecure.Error != nil || customSecure.Screen == nil {
		t.Fatalf("custom secure open failed: %+v", customSecure)
	}

	directory := t.TempDir()
	fixtures, err := json.Marshal(struct {
		Number           nativeui.Reply `json:"number"`
		Secure           nativeui.Reply `json:"secure"`
		CustomSecure     nativeui.Reply `json:"customSecure"`
		Slider           nativeui.Reply `json:"slider"`
		ProgressInitial  nativeui.Reply `json:"progressInitial"`
		ProgressAdvanced nativeui.Reply `json:"progressAdvanced"`
	}{
		Number:           numberReply,
		Secure:           secureReply,
		CustomSecure:     customSecure,
		Slider:           sliderReply,
		ProgressInitial:  progressInitial,
		ProgressAdvanced: progressAdvanced,
	})
	if err != nil {
		t.Fatal(err)
	}
	fixturePath := filepath.Join(directory, "form-controls-fixtures.json")
	if err := os.WriteFile(fixturePath, fixtures, 0o600); err != nil {
		t.Fatal(err)
	}

	arguments := append([]string{"-O"}, swiftSources(t, directory, Sources, rendererSourceFiles...)...)
	compileRunChecks(t, directory, "form-controls-checks", "import Foundation\n"+draftDTOs(t)+formControlsChecks,
		"form and progress control Foundation checks do not compile",
		"form, secure-text, slider, progress, or hello-downgrade contract regression",
		arguments, []string{fixturePath})
}

func TestFormAndProgressUIKitControlsCompileAndTypecheck(t *testing.T) {
	directory := t.TempDir()
	arguments := uikitSimulatorArguments(t, directory,
		"-O", "-parse-as-library", "-emit-library", "-module-name", "GofastrFormControlsChecks",
		"-emit-module", "-emit-module-path", filepath.Join(directory, "GofastrFormControlsChecks.swiftmodule"))
	arguments = append(arguments, swiftDirectorySources(t, directory, Sources)...)
	harness := filepath.Join(directory, "FormControlsUIKitHarness.swift")
	if err := os.WriteFile(harness, []byte(formControlsUIKitHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	arguments = append(arguments, harness, "-o", filepath.Join(directory, "libGofastrFormControlsChecks.dylib"))
	requireXcrun(t, "UIKit form and progress controls do not compile/link for iOS simulator", arguments...)
}

func TestFormAndProgressUIKitSourceContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`"number-field/v1": "available"`, `"secure-text-field/v1": "available"`, `"slider/v1": "available"`, `"progress/v1": "available"`,
			`MobileHelloNegotiation(capabilities: capabilities, operations: operations)`,
			`next.downgradeForInvalidCommand()`, `next.downgradeForErrorMessage(message)`,
			`var progress: MobileProgress?`,
			`retainedScreens.forEach { $0.remaskSecureFields() }`,
			`clearSecureFields()`, `remaskSecureFields()`, `clearAcceptedSecureFields(secureSnapshot)`,
			`for field in fields where !field.isSecureText`,
			`secureStore.stripSecure(from:`,
			`let secureSnapshot = secureStore.snapshotForAction()`,
			`let submissionValues = secureStore.actionValues(merging: values, snapshot: secureSnapshot)`,
			`send("action", extra: ["requestId": request, "action": action, "values": submissionValues])`,
			`MobileNumberTextField(field`, `MobileSecureTextControl(field)`, `MobileSliderControl(field)`, `MobileProgressView()`,
			`slider.configure(field, enabled: field.disabled != true && !modalOrBusy)`,
			`else if self.screen.progress != nil { self.refreshProgress() }`,
			`progressView?.stop()`, `progressView?.update(model.progress, animated: true)`,
		},
		"GofastrFormControls.swift": {
			`final class MobileNumberTextField: UITextField`,
			`case .decimalPad: keyboardType = .decimalPad`,
			`case .numberPad: keyboardType = .numberPad`,
			`case .numbersAndPunctuation: keyboardType = .numbersAndPunctuation`,
			`final class MobileSecureInputField: UITextField`,
			`isSecureTextEntry = true`, `autocorrectionType = .no`, `autocapitalizationType = .none`,
			`spellCheckingType = .no`, `smartQuotesType = .no`, `smartDashesType = .no`, `smartInsertDeleteType = .no`,
			`override var accessibilityValue: String?`, `override var accessibilityHint: String?`,
			`UIResponderStandardEditActions.copy(_:)`, `UIResponderStandardEditActions.cut(_:)`,
			`final class MobileSecureTextControl: UIStackView`,
			`"Show \(field.label)"`, `"Hide \(field.label)"`, `func remask()`, `func clearSecret()`,
			`final class MobileSteppedSlider: UISlider`,
			`override func accessibilityIncrement()`, `override func accessibilityDecrement()`,
			`final class MobileSliderControl: UIStackView`,
			`final class MobileProgressView: UIStackView`,
			`UIProgressView(progressViewStyle: .default)`, `UIActivityIndicatorView(style: .medium)`,
			`spinner.stopAnimating()`, `"native.progress"`,
		},
	}, "%s lost form/progress control contract")
}

const formControlsUIKitHarness = `
import UIKit

func exerciseUIKitFormAndProgressControls() throws {
    let decoder = JSONDecoder()
    let numberField = try decoder.decode(MobileField.self, from: Data(#"{"key":"offset","label":"Offset (mm)","value":"-1.5","kind":"number","number":{"min":-10.5,"max":10.5}}"#.utf8))
    let numberControl = MobileNumberTextField(numberField)
    precondition(numberControl.keyboardType == .numbersAndPunctuation)
    numberControl.configure(numberField, enabled: true)

    let secureField = try decoder.decode(MobileField.self, from: Data(#"{"key":"sample","label":"Sample text","value":"","kind":"secure-text","required":true}"#.utf8))
    let secureControl = MobileSecureTextControl(secureField)
    precondition(secureControl.isMasked)
    precondition(secureControl.inputField.isSecureTextEntry)
    precondition(secureControl.inputField.accessibilityValue == nil)
    precondition(secureControl.inputField.accessibilityHint == nil)
    secureControl.remask()
    secureControl.clearSecret()

    let sliderField = try decoder.decode(MobileField.self, from: Data(#"{"key":"gain","label":"Gain (dB)","value":"0","kind":"slider","slider":{"min":-12,"max":12,"step":3}}"#.utf8))
    let sliderControl = MobileSliderControl(sliderField)
    precondition(sliderControl.value == "0")
    sliderControl.step(by: 1)
    precondition(sliderControl.value == "3")
    sliderControl.configure(sliderField, enabled: false)
    sliderControl.step(by: 1)
    precondition(sliderControl.value == "3")

    let progressView = MobileProgressView()
    progressView.update(MobileProgress(label: "Files copied", value: 2, max: 4), animated: false)
    precondition(progressView.accessibilityLabel == "Files copied")
    precondition(progressView.accessibilityValue == "50%, 2 of 4")
    progressView.update(MobileProgress(label: "Working", value: 0, max: 0, indeterminate: true), animated: false)
    precondition(progressView.accessibilityValue == "In progress")
    progressView.update(nil, animated: false)
    progressView.stop()
}
`

const formControlsChecks = `
struct FormControlFixtures: Decodable {
    let number: MobileReply
    let secure: MobileReply
    let customSecure: MobileReply
    let slider: MobileReply
    let progressInitial: MobileReply
    let progressAdvanced: MobileReply
}

@main
enum FormControlsChecks {
    static func main() throws {
        let path = CommandLine.arguments[1]
        let data = try Data(contentsOf: URL(fileURLWithPath: path))
        let decoder = JSONDecoder()
        let fixtures = try decoder.decode(FormControlFixtures.self, from: data)

        // 1. Real Go-marshaled Gallery number field screen
        let numberScreen = fixtures.number.screen!
        precondition(numberScreen.route == "/gallery/number")
        let numberFields = numberScreen.form!.fields
        precondition(numberFields.count == 2)
        let offsetField = numberFields[0]
        precondition(offsetField.key == "offset" && offsetField.kind == "number")
        precondition(offsetField.number == MobileNumberRange(min: -10.5, max: 10.5))
        precondition(offsetField.number?.keyboardStyle == .numbersAndPunctuation, "negative ranges must allow entering minus")
        let refNumberField = numberFields[1]
        precondition(refNumberField.disabled == true && refNumberField.value == "0")
        precondition(refNumberField.number == MobileNumberRange(min: 0, max: 0))
        precondition(refNumberField.number?.keyboardStyle == .numberPad)

        // Keyboard selection across positive decimal, fractional step, positive integer, and negative ranges
        let decRange = try decoder.decode(MobileNumberRange.self, from: Data(#"{"min":0,"max":100}"#.utf8))
        precondition(decRange.keyboardStyle == .decimalPad)
        let fracStepRange = try decoder.decode(MobileNumberRange.self, from: Data(#"{"min":0,"max":10,"step":0.5}"#.utf8))
        precondition(fracStepRange.keyboardStyle == .decimalPad)
        let intStepRange = try decoder.decode(MobileNumberRange.self, from: Data(#"{"min":0,"max":100,"step":1}"#.utf8))
        precondition(intStepRange.keyboardStyle == .numberPad)
        let negIntStepRange = try decoder.decode(MobileNumberRange.self, from: Data(#"{"min":-5,"max":5,"step":1}"#.utf8))
        precondition(negIntStepRange.keyboardStyle == .numbersAndPunctuation)

        // 2. Real Go-marshaled Gallery secure text field screen + custom read-only/disabled screen
        let secureScreen = fixtures.secure.screen!
        precondition(secureScreen.route == "/gallery/secure-text")
        let secureFields = secureScreen.form!.fields
        precondition(secureFields.count == 2)
        precondition(secureFields[0].isSecureText && secureFields[0].required == true && secureFields[0].value.isEmpty)
        precondition(fixtures.secure.editor?.baseline["sample"] == nil, "Go baseline omits secure fields")

        let customFields = fixtures.customSecure.screen!.form!.fields
        precondition(customFields[0].isSecureText && customFields[0].readOnly != true && customFields[0].disabled != true)
        precondition(customFields[1].isSecureText && customFields[1].isReadOnly)
        precondition(customFields[2].isSecureText && customFields[2].disabled == true)

        var secureStore = MobileSecureFieldStore()
        secureStore.register(fields: customFields)
        precondition(secureStore.isMasked(for: "token") && secureStore.value(for: "token").isEmpty)
        secureStore.setValue("blue kite", for: "token")
        secureStore.setValue("should-not-write", for: "readonly")
        secureStore.setValue("should-not-write", for: "disabled")
        precondition(secureStore.value(for: "token") == "blue kite")
        precondition(secureStore.value(for: "readonly").isEmpty, "read-only secure field refuses edits")
        precondition(secureStore.value(for: "disabled").isEmpty, "disabled secure field refuses edits")

        // Draft/checkpoint filtering excludes every secure field key
        let draftCandidate = ["token": "blue kite", "readonly": "x", "disabled": "y", "note": "Keep me"]
        let filteredDraft = secureStore.stripSecure(from: draftCandidate)
        precondition(filteredDraft == ["note": "Keep me"], "secure fields must never enter drafts or checkpoints")

        // Show/Hide toggle works only on editable secure fields and re-masks on background/resign
        precondition(secureStore.toggleMask(for: "token") == false)
        precondition(secureStore.isMasked(for: "token") == false)
        precondition(secureStore.toggleMask(for: "readonly") == true, "read-only secure field cannot reveal")
        precondition(secureStore.toggleMask(for: "disabled") == true, "disabled secure field cannot reveal")
        secureStore.remaskAll()
        precondition(secureStore.isMasked(for: "token") == true)
        precondition(secureStore.value(for: "token") == "blue kite", "re-mask preserves volatile value while screen stays active")

        // Action submission includes volatile secret; accepted completion clears it and re-masks
        _ = secureStore.toggleMask(for: "token")
        let snapshot = secureStore.snapshotForAction()
        let submitted = secureStore.actionValues(merging: ["note": "Updated", "token": "stale"], snapshot: snapshot)
        precondition(submitted == ["note": "Updated", "token": "blue kite"])
        let cleared = secureStore.clearAccepted(snapshot)
        precondition(cleared == ["token"])
        precondition(secureStore.value(for: "token").isEmpty && secureStore.isMasked(for: "token"))

        // Newer typing after an action snapshot is not clobbered when the earlier submission clears
        secureStore.setValue("first secret", for: "token")
        let firstSnapshot = secureStore.snapshotForAction()
        secureStore.setValue("second secret", for: "token")
        precondition(secureStore.clearAccepted(firstSnapshot).isEmpty)
        precondition(secureStore.value(for: "token") == "second secret")

        // Screen leave/unmount clears all volatile secrets and re-masks
        _ = secureStore.toggleMask(for: "token")
        secureStore.clearAll()
        precondition(secureStore.value(for: "token").isEmpty && secureStore.isMasked(for: "token"))

        // 3. Real Go-marshaled Gallery slider screen + snapping & VoiceOver stepping
        let sliderScreen = fixtures.slider.screen!
        precondition(sliderScreen.route == "/gallery/slider")
        let sliderFields = sliderScreen.form!.fields
        precondition(sliderFields.count == 2)
        let gainField = sliderFields[0]
        let gainRange = gainField.slider!
        precondition(gainField.kind == "slider" && gainField.value == "0")
        precondition(gainRange == MobileSliderRange(min: -12, max: 12, step: 3))
        precondition(sliderFields[1].disabled == true && sliderFields[1].value == "0")

        // Exact step snapping without float drift
        precondition(gainRange.snap(-100.0) == -12 && gainRange.format(gainRange.snap(-100.0)) == "-12")
        precondition(gainRange.snap(-10.6) == -12)
        precondition(gainRange.snap(-10.4) == -9)
        precondition(gainRange.snap(-0.0) == 0 && gainRange.format(gainRange.snap(-0.0)) == "0")
        precondition(gainRange.snap(1.4) == 0)
        precondition(gainRange.snap(1.6) == 3)
        precondition(gainRange.snap(12.0) == 12)
        precondition(gainRange.snap(99.0) == 12)
        precondition(gainRange.snap(.nan) == -12)
        precondition(gainRange.parse("-9") == -9)
        precondition(gainRange.parse("2") == 3)
        precondition(gainRange.parse("bad", fallback: 6) == 6)

        // VoiceOver increment / decrement stepping
        precondition(gainRange.incremented(from: 0) == 3)
        precondition(gainRange.incremented(from: 12) == 12)
        precondition(gainRange.decremented(from: 0) == -3)
        precondition(gainRange.decremented(from: -12) == -12)

        let wideRange = MobileSliderRange(min: -32768, max: 32767, step: 65535)
        precondition(wideRange.snap(-32768) == -32768)
        precondition(wideRange.snap(32767) == 32767)
        precondition(wideRange.incremented(from: -32768) == 32767)
        precondition(wideRange.decremented(from: 32767) == -32768)

        // 4. Real Go-marshaled Gallery progress screen + clamping & indeterminate transitions
        let initialProgress = fixtures.progressInitial.screen!.progress!
        let advancedProgress = fixtures.progressAdvanced.screen!.progress!
        precondition(initialProgress == MobileProgress(label: "Files copied", value: 0, max: 4))
        precondition(!initialProgress.isIndeterminate && initialProgress.clampedFraction == 0.0 && initialProgress.percentage == 0)
        precondition(advancedProgress == MobileProgress(label: "Files copied", value: 1, max: 4))
        precondition(advancedProgress.clampedFraction == 0.25 && advancedProgress.percentage == 25)
        precondition(advancedProgress.accessibilityValueText == "25%, 1 of 4")

        let belowZero = MobileProgress(label: "Copy", value: -5, max: 4)
        precondition(belowZero.clampedValue == 0 && belowZero.clampedFraction == 0.0)
        let aboveMax = MobileProgress(label: "Copy", value: 9, max: 4)
        precondition(aboveMax.clampedValue == 4 && aboveMax.clampedFraction == 1.0 && aboveMax.percentage == 100)
        let indeterminateFlag = MobileProgress(label: "Syncing", value: 2, max: 4, indeterminate: true)
        precondition(indeterminateFlag.isIndeterminate && indeterminateFlag.clampedFraction == 0.0 && indeterminateFlag.accessibilityValueText == "In progress")
        let zeroMax = MobileProgress(label: "Waiting", value: 0, max: 0)
        precondition(zeroMax.isIndeterminate && zeroMax.detailText == "In progress")

        // 5. Legacy hello capability downgrade
        let baseCaps = [
            "navigation/v1": "available",
            "editor/v1": "available",
            "drafts/v1": "available",
            "number-field/v1": "available",
            "secure-text-field/v1": "available",
            "slider/v1": "available",
            "progress/v1": "available",
            "lifecycle/v1": "available"
        ]
        var negotiation = MobileHelloNegotiation(capabilities: baseCaps, operations: ["network/v1": ["status"]])
        precondition(negotiation.helloPayload()["operations"] != nil)
        for rejected in ["number-field/v1", "secure-text-field/v1", "slider/v1", "progress/v1", "lifecycle/v1"] {
            precondition(negotiation.downgradeForErrorMessage("nativeui: invalid capability \"\(rejected)\""), "should downgrade \(rejected)")
            precondition(negotiation.capabilities[rejected] == nil)
            precondition(!negotiation.downgradeForErrorMessage("nativeui: invalid capability \"\(rejected)\""), "must not repeat downgrade for \(rejected)")
        }
        precondition(negotiation.capabilities["navigation/v1"] == "available" && negotiation.capabilities["editor/v1"] == "available")
        precondition(!negotiation.downgradeForErrorMessage("nativeui: invalid capability \"navigation/v1\""), "must never downgrade required capabilities")

        var legacyCommand = MobileHelloNegotiation(capabilities: baseCaps, operations: ["network/v1": ["status"]])
        precondition(legacyCommand.downgradeForInvalidCommand())
        precondition(legacyCommand.helloPayload()["operations"] == nil)
        for dropped in MobileHelloNegotiation.downgradableCapabilities {
            precondition(legacyCommand.capabilities[dropped] == nil)
        }
        precondition(!legacyCommand.downgradeForInvalidCommand(), "invalid command fallback runs at most once")
    }
}
`
