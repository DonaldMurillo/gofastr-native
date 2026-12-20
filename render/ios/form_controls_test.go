package ios

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestFormAndProgressControlsSwiftContracts(t *testing.T) {
	t.Parallel()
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
	advertised := nativeui.Hello{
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
	}
	hello := send(nativeui.Command{Kind: "hello", Hello: &advertised})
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
	progressRender, err := app.RenderJSON(ctx, "/gallery/progress", "{}")
	if err != nil {
		t.Fatal(err)
	}
	if requirements := progressAdvanced.Screen.Requires; len(requirements) != 1 || requirements[0].Capability != nativeui.CapabilityProgress {
		t.Fatalf("progress route requirements = %+v, want only progress/v1", requirements)
	}
	retry := advertised
	retry.Capabilities = maps.Clone(advertised.Capabilities)
	delete(retry.Capabilities, nativeui.CapabilityProgress)
	downgradedHello := send(nativeui.Command{Kind: "hello", Hello: &retry})
	if downgradedHello.Error != nil || downgradedHello.Connection == "" {
		t.Fatalf("uikit hello retry failed: %+v", downgradedHello)
	}
	refused := send(nativeui.Command{Kind: "open", Connection: downgradedHello.Connection, Route: "/gallery/progress"})
	if refused.Error == nil || refused.Error.Code != "unsupported" || refused.Instance != "" {
		t.Fatalf("Go admitted progress after hello downgrade: %+v", refused)
	}

	// Verify read-only and disabled secure text fields through real Go runtime marshaling.
	var submittedTokens []string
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
						{Key: "note", Label: "Note", Kind: "text", Value: "Initial", Required: true},
					},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"submit": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				submittedTokens = append(submittedTokens, request.Values["token"])
				return nativeui.Result{}, errors.New("commit acknowledgement lost")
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
				nativeui.CapabilityDrafts:          nativeui.SupportAvailable,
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

	secureAction := nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "action", Connection: customHello.Connection,
		Instance: customSecure.Instance, Revision: customSecure.Revision,
		RequestID: "validate", Action: "submit", Values: map[string]string{"token": "e\u0301", "note": ""},
	}
	validation := customRT.Handle(ctx, secureAction)
	if validation.Error == nil || validation.Error.Code != "validation" || validation.Response != nil || len(submittedTokens) != 0 {
		t.Fatalf("pre-admission validation = %+v, handler calls = %d", validation, len(submittedTokens))
	}
	rejectedComplete := customRT.Handle(ctx, nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "complete", Connection: customHello.Connection,
		Instance: customSecure.Instance, Revision: customSecure.Revision, RequestID: secureAction.RequestID,
	})
	if rejectedComplete.Error == nil || rejectedComplete.Error.Code != "pending" || rejectedComplete.Response != nil {
		t.Fatalf("completion of unadmitted action = %+v", rejectedComplete)
	}
	secureAction.RequestID = "uncertain"
	secureAction.Values["note"] = "Initial"
	unknownAction := customRT.Handle(ctx, secureAction)
	if unknownAction.Error == nil || unknownAction.Error.Code != "unknown" || unknownAction.Response == nil ||
		len(submittedTokens) != 1 || submittedTokens[0] != "e\u0301" {
		t.Fatalf("admitted unknown action = %+v, handler calls = %d", unknownAction, len(submittedTokens))
	}
	unknownComplete := customRT.Handle(ctx, nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "complete", Connection: customHello.Connection,
		Instance: customSecure.Instance, Revision: customSecure.Revision, RequestID: secureAction.RequestID,
	})
	if unknownComplete.Error == nil || unknownComplete.Error.Code != "unknown" || unknownComplete.Response == nil ||
		unknownComplete.Editor == nil || !unknownComplete.Editor.Unknown || len(submittedTokens) != 1 {
		t.Fatalf("admitted unknown completion = %+v, handler calls = %d", unknownComplete, len(submittedTokens))
	}

	directory := t.TempDir()
	fixtures, err := json.Marshal(map[string]any{
		"number": numberReply, "secure": secureReply, "customSecure": customSecure, "slider": sliderReply,
		"progressInitial": progressInitial, "progressAdvanced": progressAdvanced, "progressRender": progressRender,
		"hello": hello, "downgradedHello": downgradedHello, "helloWithoutDrafts": customHello,
		"validation": validation, "rejectedComplete": rejectedComplete,
		"unknownAction": unknownAction, "unknownComplete": unknownComplete, "successfulAction": advance,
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
			`retry(transportError: error.localizedDescription)`, `retry(protocolError: reply.error?.message)`,
			`reply.acceptedCapabilities(negotiation)`, `routeCapabilities = capabilities`,
			`guard capabilities != nil || duringStartup`,
			`MobileResponse.routeScreen(from: encoded, capabilities: capabilities)`,
			`guard let target = host.routeScreen(route, duringStartup: starting)`,
			`if let route = pending?.routeIfSupported(by: host.routeCapabilities)`, `_ = openLocalRoute(route)`,
			`var progress: MobileProgress?`,
			`retainedScreens.forEach { $0.remaskSecureFields() }`,
			`clearSecureFields()`, `remaskSecureFields()`, `clearAcceptedSecureFields(secureSnapshot)`,
			`for field in fields where !field.isSecureText`, `let canonical = number.wireValue(locale: locale)`,
			`secureStore.stripSecure(from:`,
			`let secureSnapshot = secureStore.snapshotForAction()`,
			`let submissionValues = secureStore.actionValues(merging: submitted, snapshot: secureSnapshot)`,
			`send("action", extra: ["requestId": request, "action": action, "values": submissionValues], numbers: numbers)`,
			`if reply.acceptsSecureSubmission`,
			`secureSnapshot: secureSnapshot, numbers: settlementNumbers, fileGeneration: fileGeneration)`,
			`if let secureSnapshot, reply.acceptsSecureSubmission`,
			`MobileNumberTextField(field`, `MobileSecureTextControl(field)`, `MobileSliderControl(field)`, `MobileProgressView()`,
			`slider.configure(field, enabled: field.disabled != true && !modalOrBusy)`,
			`else if self.screen.progress != nil { self.refreshProgress() }`,
			`progressView?.update(model.progress, animated: true)`,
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
			`UIProgressView(progressViewStyle: .default)`, `"native.progress"`,
		},
	}, "%s lost form/progress control contract")
}

const formControlsUIKitHarness = `
import UIKit

func exerciseUIKitFormAndProgressControls(window: UIWindow? = nil) throws {
    let decoder = JSONDecoder()
    let numberField = try decoder.decode(MobileField.self, from: Data(#"{"key":"offset","label":"Offset (mm)","value":"-1.5","kind":"number","number":{"min":-10.5,"max":10.5}}"#.utf8))
    let numberControl = MobileNumberTextField(numberField)
    precondition(numberControl.keyboardType == .numbersAndPunctuation)
    numberControl.configure(numberField, enabled: true)
    numberControl.text = "-1,5"
    precondition(numberControl.wireValue(locale: Locale(identifier: "fr_FR")) == "-1.5")
    precondition(numberControl.text == "-1,5")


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
    progressView.update(MobileProgress(label: "Files copied", value: 4, max: 4), animated: false)
    precondition(progressView.accessibilityValue == "100%, 4 of 4")
    progressView.update(nil, animated: false)
    precondition(progressView.isHidden && progressView.accessibilityValue == nil)

    func rgb(_ color: UIColor) -> (CGFloat, CGFloat, CGFloat) {
        var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 1
        precondition(color.getRed(&r, green: &g, blue: &b, alpha: &a), "expected RGB color")
        return (r, g, b)
    }
    func approx(_ lhs: (CGFloat, CGFloat, CGFloat), _ rhs: (CGFloat, CGFloat, CGFloat), tol: CGFloat = 0.015) -> Bool {
        abs(lhs.0 - rhs.0) <= tol && abs(lhs.1 - rhs.1) <= tol && abs(lhs.2 - rhs.2) <= tol
    }

    // 1. Explicit dark theme and inferred dark/light appearance from solidHex without appearance.
    let darkTheme = MobileScreenTheme(
        appearance: "dark",
        background: MobileViewFill(solidHex: "#0B0E14", gradient: nil),
        accentHex: "#6366F1",
        fullBleed: false,
        sheetStyle: nil
    )
    let darkChrome = MobileFormChrome(theme: darkTheme)
    precondition(darkChrome.interfaceStyle == .dark && darkChrome.keyboardAppearance == .dark)
    precondition(darkChrome.accentColor != nil)

    let inferredDarkNil = MobileFormChrome(theme: MobileScreenTheme(
        appearance: nil,
        background: MobileViewFill(solidHex: "#0B0E14", gradient: nil),
        accentHex: nil,
        fullBleed: false,
        sheetStyle: nil
    ))
    precondition(inferredDarkNil.interfaceStyle == .dark && inferredDarkNil.keyboardAppearance == .dark,
        "dark solidHex with nil appearance must infer .dark interfaceStyle and keyboardAppearance")

    let inferredDarkEmpty = MobileFormChrome(theme: MobileScreenTheme(
        appearance: "",
        background: MobileViewFill(solidHex: "#0B0E14", gradient: nil),
        accentHex: nil,
        fullBleed: false,
        sheetStyle: nil
    ))
    precondition(inferredDarkEmpty.interfaceStyle == .dark && inferredDarkEmpty.keyboardAppearance == .dark,
        "dark solidHex with empty appearance must infer .dark interfaceStyle and keyboardAppearance")

    let lightTheme = MobileScreenTheme(
        appearance: "",
        background: MobileViewFill(solidHex: "#FFFFFF", gradient: nil),
        accentHex: "#0066CC",
        fullBleed: false,
        sheetStyle: nil
    )
    let lightChrome = MobileFormChrome(theme: lightTheme)
    precondition(lightChrome.interfaceStyle == .light && lightChrome.keyboardAppearance == .light,
        "light solidHex with empty appearance must infer .light interfaceStyle and keyboardAppearance")

    // 2. Derived surface and border RGB differ from canvas and from each other.
    let darkCanvas = rgb(MobileViewTreeHost.color(hex: "#0B0E14"))
    let darkSurface = rgb(darkChrome.surface)
    let darkBorder = rgb(darkChrome.border)
    precondition(!approx(darkSurface, darkCanvas) && !approx(darkBorder, darkCanvas) && !approx(darkSurface, darkBorder),
        "dark surface and border must differ from canvas and each other")
    precondition(MobileFormChrome.cornerRadius == 12, "form cornerRadius must be 12pt")
    precondition(approx(darkSurface, (31.0 / 255.0, 33.0 / 255.0, 39.0 / 255.0)), "dark surface delta (+8%)")
    precondition(approx(darkBorder, (50.0 / 255.0, 53.0 / 255.0, 58.0 / 255.0)), "dark border delta (+16%)")

    let lightCanvas = rgb(MobileViewTreeHost.color(hex: "#FFFFFF"))
    let lightSurface = rgb(lightChrome.surface)
    let lightBorder = rgb(lightChrome.border)
    precondition(!approx(lightSurface, lightCanvas) && !approx(lightBorder, lightCanvas) && !approx(lightSurface, lightBorder),
        "light surface and border must differ from canvas and each other")
    precondition(!approx(darkSurface, lightSurface) && !approx(darkBorder, lightBorder),
        "dark and light surfaces/borders must differ")
    precondition(approx(lightSurface, (247.0 / 255.0, 247.0 / 255.0, 247.0 / 255.0)), "light surface delta (-3%)")
    precondition(approx(lightBorder, (209.0 / 255.0, 209.0 / 255.0, 209.0 / 255.0)), "light border delta (-18%)")

    // 3. Nil-theme fallback restores unthemed defaults.
    let nilChrome = MobileFormChrome(theme: nil)
    precondition(nilChrome.interfaceStyle == .unspecified && nilChrome.keyboardAppearance == .default)
    precondition(nilChrome.accentColor == nil)
    precondition(nilChrome.surface == .secondarySystemBackground && nilChrome.border == .separator)

    // 4. MobileMultilineTextView placeholder, placeholderLabel.isHidden toggle, accessibilityHint, and tintColor reset.
    let multiline = MobileMultilineTextView(placeholder: "Add details", documentField: false)
    precondition(multiline.placeholder == "Add details", "init must populate placeholder property")
    precondition(!multiline.placeholderLabel.isHidden, "empty multiline must show placeholderLabel")
    precondition(multiline.accessibilityHint == "Add details", "empty multiline must expose placeholder as accessibilityHint")
    multiline.applyChrome(darkChrome, documentField: false)
    precondition(multiline.layer.borderWidth == MobileFormChrome.borderWidth)
    precondition(multiline.layer.cornerRadius == MobileFormChrome.cornerRadius)
    precondition(multiline.textContainerInset == UIEdgeInsets(top: 11, left: 11, bottom: 11, right: 11))
    multiline.text = "Hello"
    precondition(multiline.placeholderLabel.isHidden, "non-empty multiline must hide placeholderLabel")
    precondition(multiline.accessibilityHint == nil, "non-empty multiline must clear placeholder accessibilityHint")
    multiline.text = ""
    precondition(!multiline.placeholderLabel.isHidden, "clearing multiline must show placeholderLabel again")
    precondition(multiline.accessibilityHint == "Add details")

    let docMultiline = MobileMultilineTextView(placeholder: "Write", documentField: true)
    docMultiline.applyChrome(darkChrome, documentField: true)
    precondition(docMultiline.layer.borderWidth == 0 && docMultiline.backgroundColor == .clear)

    // 5. MobileTypedControl.setInteractionEnabled syncs select.isEnabled and enforces fixed 12pt cornerStyle (never capsule).
    let selectField = try decoder.decode(MobileField.self, from: Data(#"{"key":"team","label":"Team","value":"eng","kind":"select","options":[{"value":"eng","label":"Engineering"}]}"#.utf8))
    let selectControl = MobileTypedControl(selectField)
    selectControl.applyChrome(darkChrome)
    precondition(selectControl.value == "eng" && selectControl.select.isEnabled)
    precondition(selectControl.select.configuration?.cornerStyle == .fixed, "select button must use .fixed cornerStyle so iOS 26 does not render a capsule pill")
    precondition(selectControl.select.configuration?.background.cornerRadius == MobileFormChrome.cornerRadius, "standalone select must use 12pt cornerRadius")
    selectControl.setInteractionEnabled(false)
    precondition(!selectControl.select.isEnabled, "setInteractionEnabled(false) must disable select button")
    selectControl.setInteractionEnabled(true)
    precondition(selectControl.select.isEnabled, "setInteractionEnabled(true) must re-enable select button")

    // 5b. Combobox control + MobileComboboxPickerController filtering, selection, disabled guard, and optional clear.
    let comboboxField = try decoder.decode(MobileField.self, from: Data(#"{"key":"project","label":"Project","placeholder":"Choose project","value":"alpha","kind":"combobox","options":[{"value":"alpha","label":"Alpha Launch"},{"value":"beta","label":"Beta Migration"},{"value":"old","label":"Old Archive","disabled":true}]}"#.utf8))
    let comboboxControl = MobileTypedControl(comboboxField, groupedRow: true)
    comboboxControl.applyChrome(darkChrome)
    precondition(comboboxControl.value == "alpha")
    precondition(comboboxControl.select.configuration?.cornerStyle == .fixed)
    precondition(comboboxControl.select.accessibilityIdentifier == "native.field.project")
    var comboboxChanges = 0
    comboboxControl.changed = { comboboxChanges += 1 }
    let picker = comboboxControl.makeComboboxPicker()
    picker.loadViewIfNeeded()
    precondition(picker.filteredOptions.count == 3 && picker.emptyLabel.isHidden)
    precondition(picker.navigationItem.leftBarButtonItem?.accessibilityIdentifier == "native.combobox.clear")
    picker.applyFilter("MIGRA")
    precondition(picker.filteredOptions.count == 1 && picker.filteredOptions[0].value == "beta")
    precondition(picker.emptyLabel.isHidden)
    picker.applyFilter("old")
    precondition(picker.filteredOptions.count == 1 && picker.filteredOptions[0].disabled == true)
    let disabledCell = picker.tableView(picker.tableView, cellForRowAt: IndexPath(row: 0, section: 0))
    precondition(disabledCell.accessibilityTraits.contains(.notEnabled), "disabled combobox option cell must include .notEnabled trait")
    picker.selectOption(at: 0)
    precondition(comboboxControl.value == "alpha" && comboboxChanges == 0, "disabled combobox option must not be selectable")
    picker.applyFilter("nomatch-xyz")
    precondition(picker.filteredOptions.isEmpty && !picker.emptyLabel.isHidden, "empty search results must show empty state")
    picker.applyFilter("beta")
    let enabledCell = picker.tableView(picker.tableView, cellForRowAt: IndexPath(row: 0, section: 0))
    precondition(!enabledCell.accessibilityTraits.contains(.notEnabled), "enabled combobox option cell must not include .notEnabled trait")
    picker.selectOption(at: 0)
    precondition(comboboxControl.value == "beta" && comboboxChanges == 1, "selecting filtered combobox option must update value and fire changed")
    let pickerAfterSelect = comboboxControl.makeComboboxPicker()
    pickerAfterSelect.loadViewIfNeeded()
    pickerAfterSelect.clearSelection()
    precondition(comboboxControl.value.isEmpty && comboboxChanges == 2, "clearing optional combobox must reset value to empty")

    let requiredComboField = try decoder.decode(MobileField.self, from: Data(#"{"key":"owner","label":"Owner","value":"alice","kind":"combobox","required":true,"options":[{"value":"alice","label":"Alice"},{"value":"bob","label":"Bob"}]}"#.utf8))
    let requiredCombo = MobileTypedControl(requiredComboField, groupedRow: true)
    precondition(requiredCombo.select.accessibilityLabel == "Owner (required)", "required combobox must include (required) in accessibilityLabel")
    let requiredPicker = requiredCombo.makeComboboxPicker()
    requiredPicker.loadViewIfNeeded()
    precondition(requiredPicker.navigationItem.leftBarButtonItem == nil, "required combobox must not show Clear button")
    requiredPicker.clearSelection()
    precondition(requiredCombo.value == "alice", "required combobox must ignore clearSelection")

    // 5c. Inset grouped card layout, accessibility order, natural-case VoiceOver labels, document ungrouped rule, and draft==nil vs draft!=nil checkpoint status.
    let groupedHost = MobileHost(GofastrNativeBackend(
        start: { _ in }, stop: {}, root: { "/issue" },
        render: { _, _ in #"{"version":1}"# }, dispatch: { _, _, _ in #"{"version":1}"# }
    ))
    let groupedFormReply = try decoder.decode(MobileReply.self, from: Data(##"{"version":1,"instance":"issue","screen":{"route":"/issue","title":"New Issue","theme":{"appearance":"dark","background":{"solidHex":"#0B0E14"},"accentHex":"#6366F1"},"form":{"fields":[{"key":"title","label":"Title","value":"","kind":"text"},{"key":"team","label":"Team","value":"eng","kind":"select","options":[{"value":"eng","label":"Engineering"}]},{"key":"project","label":"Project","value":"alpha","kind":"combobox","options":[{"value":"alpha","label":"Alpha"}]},{"key":"urgent","label":"Urgent","value":"false","kind":"toggle"}]}}}"##.utf8))
    let groupedVC = NativeScreenController(groupedFormReply.screen!, host: groupedHost, reply: groupedFormReply)
    groupedVC.loadViewIfNeeded()
    func collectViews<T: UIView>(_ type: T.Type, in root: UIView) -> [T] {
        var found: [T] = []
        if let match = root as? T { found.append(match) }
        for child in root.subviews { found.append(contentsOf: collectViews(type, in: child)) }
        return found
    }
    let cards = collectViews(MobileGroupedCardView.self, in: groupedVC.view)
    precondition(cards.count == 1, "consecutive select/combobox/toggle fields must group into one inset-grouped card, got \(cards.count)")
    precondition(cards[0].layer.cornerRadius == MobileFormChrome.cornerRadius)
    let allViews = collectViews(UIView.self, in: groupedVC.view)
    for id in ["native.field.title", "native.field.team", "native.field.project", "native.field.urgent"] {
        precondition(allViews.contains(where: { $0.accessibilityIdentifier == id }), "missing accessibility id \(id)")
    }
    // Non-compact field label uses localized uppercase text while keeping natural-case accessibilityLabel.
    let titleFieldLabels = collectViews(UILabel.self, in: groupedVC.view).filter { $0.text == "Title".localizedUppercase }
    precondition(titleFieldLabels.contains(where: { $0.accessibilityLabel == "Title" }),
        "non-compact form field label must preserve natural-case accessibilityLabel for VoiceOver")

    // Accessibility order inside grouped cards: label before control, error label immediately after its row.
    let cardSubviews = cards[0].stack.arrangedSubviews
    let errorIds = ["native.field.team.error", "native.field.project.error", "native.field.urgent.error"]
    for errId in errorIds {
        guard let errIdx = cardSubviews.firstIndex(where: { $0.accessibilityIdentifier == errId }), errIdx > 0 else {
            preconditionFailure("missing error label \(errId) in grouped card")
        }
        let rowBefore = cardSubviews[errIdx - 1]
        let controlId = errId.replacingOccurrences(of: ".error", with: "")
        precondition(collectViews(UIView.self, in: rowBefore).contains(where: { $0.accessibilityIdentifier == controlId }),
            "error label \(errId) must immediately follow its row containing \(controlId)")
        if errId == "native.field.urgent.error" {
            guard let rowStack = rowBefore as? UIStackView, rowStack.arrangedSubviews.count == 2 else {
                preconditionFailure("toggle grouped row must be a 2-element stack (label then control)")
            }
            precondition((rowStack.arrangedSubviews[0] as? UILabel)?.text == "Urgent",
                "grouped toggle row must place label before control")
            precondition(collectViews(UIView.self, in: rowStack.arrangedSubviews[1]).contains(where: { $0.accessibilityIdentifier == "native.field.urgent" }),
                "grouped toggle row must place control after label")
        }
    }

    // Document-style forms stay ungrouped even with consecutive toggle/select/combobox/date fields.
    let docFormReply = try decoder.decode(MobileReply.self, from: Data(##"{"version":1,"instance":"doc-1","screen":{"route":"/doc","title":"Note","form":{"style":"document","fields":[{"key":"title","label":"Title","value":"Hello","kind":"text","style":"title"},{"key":"team","label":"Team","value":"eng","kind":"select","options":[{"value":"eng","label":"Engineering"}]},{"key":"project","label":"Project","value":"alpha","kind":"combobox","options":[{"value":"alpha","label":"Alpha"}]},{"key":"due","label":"Due","value":"2026-12-20","kind":"date"},{"key":"pinned","label":"Pinned","value":"true","kind":"toggle"}]}}}"##.utf8))
    let docVC = NativeScreenController(docFormReply.screen!, host: groupedHost, reply: docFormReply)
    docVC.loadViewIfNeeded()
    let docCards = collectViews(MobileGroupedCardView.self, in: docVC.view)
    precondition(docCards.isEmpty, "document-style forms must stay ungrouped, got \(docCards.count) cards")

    // Dirty/checkpoint status with draft == nil vs draft != nil when draftStored == false.
    var checkpointCalls = 0
    let checkpointHost = MobileHost(GofastrNativeBackend(
        start: { _ in }, stop: {}, root: { "/issue" },
        render: { _, _ in #"{"version":1}"# }, dispatch: { _, _, _ in #"{"version":1}"# },
        command: { payload in
            if payload.contains(#""kind":"hello""#) {
                return #"{"version":1,"connection":"c1","contract":{"capabilities":{"navigation/v1":"available","editor/v1":"available"}}}"#
            }
            if payload.contains(#""kind":"checkpoint""#) {
                checkpointCalls += 1
            }
            return #"{"version":1,"revision":1,"editor":{"baseline":{"title":""},"values":{"title":"Edited"},"dirty":true,"pending":false,"unknown":false,"restored":false,"draftStored":false,"canLeave":false,"canNavigate":false}}"#
        }
    ))
    let noDraftReply = try decoder.decode(MobileReply.self, from: Data(##"{"version":1,"instance":"no-draft","screen":{"route":"/issue","title":"Quick","form":{"fields":[{"key":"title","label":"Title","value":"","kind":"text"}]}}}"##.utf8))
    let noDraftVC = NativeScreenController(noDraftReply.screen!, host: checkpointHost, reply: noDraftReply)
    noDraftVC.loadViewIfNeeded()
    if let tf = collectViews(UITextField.self, in: noDraftVC.view).first(where: { $0.accessibilityIdentifier == "native.field.title" }) {
        tf.text = "Edited"
        tf.sendActions(for: .editingChanged)
    }
    var noDraftDone = false
    noDraftVC.checkpointForBackground { _ in noDraftDone = true }
    let noDraftDeadline = Date().addingTimeInterval(2.0)
    while !noDraftDone && Date() < noDraftDeadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
    precondition(noDraftDone && checkpointCalls == 1, "no-draft checkpoint must complete via command backend")
    let noDraftStatus = collectViews(UILabel.self, in: noDraftVC.view).first(where: { $0.accessibilityIdentifier == "native.status" })?.text ?? ""
    precondition(!noDraftStatus.contains("Draft recovery is unavailable"),
        "form with draft == nil must not show draft recovery unavailable notice, got: \(noDraftStatus)")

    let withDraftReply = try decoder.decode(MobileReply.self, from: Data(##"{"version":1,"instance":"with-draft","screen":{"route":"/issue","title":"Drafted","form":{"draft":{"key":"d1","changed":"Unsaved draft","restored":"Restored","backLabel":"Back","title":"Unsaved changes","message":"Keep draft?","keepEditing":"Keep editing","keepDraft":"Keep","discard":"Discard"},"fields":[{"key":"title","label":"Title","value":"","kind":"text"}]}}}"##.utf8))
    let withDraftVC = NativeScreenController(withDraftReply.screen!, host: checkpointHost, reply: withDraftReply)
    withDraftVC.loadViewIfNeeded()
    if let tf = collectViews(UITextField.self, in: withDraftVC.view).first(where: { $0.accessibilityIdentifier == "native.field.title" }) {
        tf.text = "Edited"
        tf.sendActions(for: .editingChanged)
    }
    let pendingDraftStatus = collectViews(UILabel.self, in: withDraftVC.view).first(where: { $0.accessibilityIdentifier == "native.status" })?.text ?? ""
    precondition(pendingDraftStatus.contains("checkpointing"), "form with draft != nil must show checkpointing status while dirty")
    var withDraftDone = false
    withDraftVC.checkpointForBackground { _ in withDraftDone = true }
    let withDraftDeadline = Date().addingTimeInterval(2.0)
    while !withDraftDone && Date() < withDraftDeadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
    precondition(withDraftDone && checkpointCalls == 2, "with-draft checkpoint must complete via command backend")
    let withDraftStatus = collectViews(UILabel.self, in: withDraftVC.view).first(where: { $0.accessibilityIdentifier == "native.status" })?.text ?? ""
    precondition(withDraftStatus == "Draft recovery is unavailable. Save before leaving.",
        "form with draft != nil and draftStored == false must show draft recovery notice, got: \(withDraftStatus)")

    // 6. MobileComposerBar.applyTheme(nil) resets tintColor.
    let composerModel = try decoder.decode(MobileComposer.self, from: Data(#"{"action":"send","placeholder":"Write a message"}"#.utf8))
    let composerBar = MobileComposerBar(composerModel)
    let defaultTint = composerBar.tintColor
    composerBar.applyTheme(darkTheme)
    precondition(approx(rgb(composerBar.tintColor), rgb(MobileViewTreeHost.color(hex: "#6366F1"))),
        "composerBar must adopt theme accent tintColor")
    composerBar.applyTheme(nil)
    precondition(!approx(rgb(composerBar.tintColor), rgb(MobileViewTreeHost.color(hex: "#6366F1"))),
        "composerBar.applyTheme(nil) must reset tintColor")
    if let defaultTint {
        precondition(approx(rgb(composerBar.tintColor), rgb(defaultTint)),
            "composerBar.applyTheme(nil) must restore inherited/default tintColor")
    }

    // 7. Modal sheet themed screen must NOT clobber window.tintColor; unthemed screen preserves host nav overrideUserInterfaceStyle.
    if let window {
        let noopHost = MobileHost(GofastrNativeBackend(
            start: { _ in },
            stop: {},
            root: { "/home" },
            render: { _, _ in #"{"version":1}"# },
            dispatch: { _, _, _ in #"{"version":1}"# }
        ))
        let unthemedReply = try decoder.decode(MobileReply.self, from: Data(#"{"version":1,"instance":"home","screen":{"route":"/home","title":"Home","text":"Hello"}}"#.utf8))
        let modalReply = try decoder.decode(MobileReply.self, from: Data(##"{"version":1,"instance":"sheet","screen":{"route":"/sheet","title":"Sheet","text":"Modal","theme":{"appearance":"dark","background":{"solidHex":"#0B0E14"},"accentHex":"#FF00FF"}}}"##.utf8))

        let hostTint = UIColor(red: 0.05, green: 0.5, blue: 0.25, alpha: 1.0)
        window.tintColor = hostTint
        let rootVC = NativeScreenController(unthemedReply.screen!, host: noopHost, reply: unthemedReply)
        let nav = UINavigationController(rootViewController: rootVC)
        nav.overrideUserInterfaceStyle = .dark
        window.rootViewController = nav
        window.makeKeyAndVisible()
        rootVC.loadViewIfNeeded()
        rootVC.viewWillAppear(false)
        rootVC.viewDidAppear(false)
        precondition(nav.overrideUserInterfaceStyle == .dark,
            "unthemed screen must not clobber host app's pre-existing navigationController.overrideUserInterfaceStyle")

        let modalVC = NativeScreenController(modalReply.screen!, host: noopHost, reply: modalReply)
        let modalNav = UINavigationController(rootViewController: modalVC)
        nav.present(modalNav, animated: false)
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        modalVC.loadViewIfNeeded()
        modalVC.viewWillAppear(false)
        modalVC.viewDidAppear(false)
        precondition(modalVC.presentingViewController != nil || modalVC.navigationController?.presentingViewController != nil,
            "modal sheet must be presented modally")
        precondition(modalVC.overrideUserInterfaceStyle == .dark, "modal controller itself must adopt dark theme")
        precondition(approx(rgb(modalVC.view.tintColor), rgb(MobileViewTreeHost.color(hex: "#FF00FF"))),
            "modal controller view must adopt modal accent tint")
        precondition(!approx(rgb(window.tintColor), rgb(MobileViewTreeHost.color(hex: "#FF00FF"))),
            "modal sheet themed screen must NOT clobber window.tintColor")
        precondition(approx(rgb(window.tintColor), rgb(hostTint)),
            "modal sheet must leave window.tintColor unchanged")
    }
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
    let progressRender: String
    let hello: MobileReply
    let downgradedHello: MobileReply
    let helloWithoutDrafts: MobileReply
    let validation: MobileReply
    let rejectedComplete: MobileReply
    let unknownAction: MobileReply
    let unknownComplete: MobileReply
    let successfulAction: MobileReply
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
        let french = Locale(identifier: "fr_FR")
        let english = Locale(identifier: "en_US")
        precondition(MobileNumberRange.wireValue("1,5", locale: french) == "1.5")
        precondition(MobileNumberRange.wireValue("-1,5", locale: french) == "-1.5")
        precondition(MobileNumberRange.wireValue("1.5", locale: french) == "1.5")
        precondition(MobileNumberRange.wireValue("1,5", locale: english) == "1,5")
        precondition(MobileNumberRange.wireValue("1.234,5", locale: french) == "1.234,5")
        precondition(MobileNumberRange.wireValue("1,", locale: french) == "1,")
        precondition(MobileNumberRange.wireValue("1,5,9", locale: french) == "1,5,9")
        precondition(MobileNumberRange.wireValue("1,50", locale: french) == "1.50")
        precondition(MobileNumberRange.wireValue("1,5\n", locale: french) == "1,5\n")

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

        let precomposed = "\u{00E9}"
        let decomposed = "e\u{0301}"
        precondition(precomposed == decomposed && !precomposed.utf8.elementsEqual(decomposed.utf8))
        secureStore.setValue(precomposed, for: "token")
        let older = secureStore.snapshotForAction()
        secureStore.setValue(decomposed, for: "token")
        let current = secureStore.snapshotForAction()
        let submittedBytes = secureStore.actionValues(merging: [:], snapshot: current)["token"]!.utf8
        precondition(submittedBytes.elementsEqual(decomposed.utf8), "the action must receive the precise bytes last entered")
        precondition(secureStore.clearAccepted(older).isEmpty, "accepting older bytes must preserve the newer edit")
        var mismatched = current
        mismatched["token"]?.value = precomposed
        precondition(secureStore.clearAccepted(mismatched).isEmpty, "matching revisions must still compare bytes")

        // Go rejects the action before admission when the ordinary note is missing.
        for reply in [fixtures.validation, fixtures.rejectedComplete] where reply.acceptsSecureSubmission {
            _ = secureStore.clearAccepted(current)
        }
        precondition(secureStore.value(for: "token").utf8.elementsEqual(decomposed.utf8),
                     "validation rejection must preserve the entered secret")

        // The unknown outcome confirms admission in both the action reply and
        // read-only completion, including when the action acknowledgement was lost.
        for reply in [fixtures.unknownAction, fixtures.unknownComplete] {
            precondition(reply.acceptsSecureSubmission, "an admitted unknown outcome consumes the submitted secret")
            var unchanged = secureStore
            _ = unchanged.toggleMask(for: "token")
            precondition(unchanged.clearAccepted(current) == ["token"])
            precondition(unchanged.value(for: "token").isEmpty && unchanged.isMasked(for: "token"))
            precondition(unchanged.clearAccepted(current).isEmpty, "completion must tolerate prior clearing")

            var edited = secureStore
            edited.setValue(precomposed, for: "token")
            precondition(edited.clearAccepted(current).isEmpty)
            precondition(edited.value(for: "token").utf8.elementsEqual(precomposed.utf8))
        }
        let unconfirmed = try decoder.decode(MobileReply.self, from: Data(#"{"version":1,"error":{"code":"unknown","message":"Unconfirmed"}}"#.utf8))
        precondition(!unconfirmed.acceptsSecureSubmission)
        precondition(fixtures.successfulAction.acceptsSecureSubmission)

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

        // 4. Real Go-marshaled determinate Gallery progress and display bounds.
        let initialProgress = fixtures.progressInitial.screen!.progress!
        let advancedProgress = fixtures.progressAdvanced.screen!.progress!
        precondition(initialProgress == MobileProgress(label: "Files copied", value: 0, max: 4))
        precondition(initialProgress.clampedFraction == 0.0 && initialProgress.percentage == 0)
        precondition(advancedProgress == MobileProgress(label: "Files copied", value: 1, max: 4))
        precondition(advancedProgress.clampedFraction == 0.25 && advancedProgress.percentage == 25)
        precondition(advancedProgress.accessibilityValueText == "25%, 1 of 4")

        let belowZero = MobileProgress(label: "Copy", value: -5, max: 4)
        precondition(belowZero.clampedValue == 0 && belowZero.clampedFraction == 0.0)
        let aboveMax = MobileProgress(label: "Copy", value: 9, max: 4)
        precondition(aboveMax.clampedValue == 4 && aboveMax.clampedFraction == 1.0 && aboveMax.percentage == 100)
        let extraFlag = try decoder.decode(MobileProgress.self, from: Data(#"{"label":"Copy","value":2,"max":4,"indeterminate":true}"#.utf8))
        precondition(extraFlag.accessibilityValueText == "50%, 2 of 4", "an extra wire key must not activate a spinner")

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
        precondition(MobileResponse.routeScreen(from: fixtures.progressRender,
                                                capabilities: fixtures.hello.acceptedCapabilities(negotiation)!) != nil)
        precondition(fixtures.helloWithoutDrafts.acceptedCapabilities(negotiation)?["drafts/v1"] == "unavailable")
        for rejected in ["number-field/v1", "secure-text-field/v1", "slider/v1", "progress/v1", "lifecycle/v1"] {
            precondition(negotiation.downgradeForErrorMessage("nativeui: invalid capability \"\(rejected)\""), "should downgrade \(rejected)")
            precondition(negotiation.capabilities[rejected] == nil)
            precondition(!negotiation.downgradeForErrorMessage("nativeui: invalid capability \"\(rejected)\""), "must not repeat downgrade for \(rejected)")
        }
        precondition(negotiation.capabilities["navigation/v1"] == "available" && negotiation.capabilities["editor/v1"] == "available")
        precondition(!negotiation.downgradeForErrorMessage("nativeui: invalid capability \"navigation/v1\""), "must never downgrade required capabilities")

        var progressDowngrade = MobileHelloNegotiation(capabilities: baseCaps, operations: [:])
        precondition(progressDowngrade.downgradeForErrorMessage("nativeui: invalid capability \"progress/v1\""))
        let accepted = fixtures.downgradedHello.acceptedCapabilities(progressDowngrade)!
        precondition(accepted["slider/v1"] == "available", "unrelated capabilities survive the retry")
        precondition(MobileResponse.routeScreen(from: fixtures.progressRender, capabilities: accepted) == nil,
                     "preflight must refuse the route that Go refuses after hello drops progress/v1")
        let legacyHello = try decoder.decode(MobileReply.self, from: Data(#"{"version":1,"connection":"legacy"}"#.utf8))
        let legacyAccepted = legacyHello.acceptedCapabilities(progressDowngrade)!
        precondition(MobileResponse.routeScreen(from: fixtures.progressRender, capabilities: legacyAccepted) == nil)

        var legacyCommand = MobileHelloNegotiation(capabilities: baseCaps, operations: ["network/v1": ["status"]])
        precondition(legacyCommand.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacyCommand.helloPayload()["operations"] == nil)
        for dropped in MobileHelloNegotiation.downgradableCapabilities {
            precondition(legacyCommand.capabilities[dropped] == nil)
        }
        precondition(!legacyCommand.downgrade(commandError: "nativeui: invalid command"), "invalid command fallback runs at most once")

        // 6. Combobox case-insensitive label/value filtering
        let comboOpts = [
            MobileOption(value: "proj-alpha", label: "Alpha Roadmap", disabled: nil),
            MobileOption(value: "proj-beta", label: "Beta Launch", disabled: nil),
            MobileOption(value: "ops-infra", label: "Infrastructure", disabled: true),
        ]
        precondition(MobileComboboxFilter.filter(options: comboOpts, query: "").count == 3)
        precondition(MobileComboboxFilter.filter(options: comboOpts, query: "  ").count == 3)
        precondition(MobileComboboxFilter.filter(options: comboOpts, query: "ROAD").map(\.value) == ["proj-alpha"])
        precondition(MobileComboboxFilter.filter(options: comboOpts, query: "OPS-INFRA").map(\.value) == ["ops-infra"])
        precondition(MobileComboboxFilter.filter(options: comboOpts, query: "missing").isEmpty)
    }
}
`

func TestUIKitSecureSettlementAndNegotiatedPreflight(t *testing.T) {
	t.Parallel()
	runUIKitCatalystChecks(t, `
import UIKit

private final class FormBackend {
    enum Outcome: CaseIterable {
        case rejected, unknown, edited, lostReply
    }

    let outcome: Outcome
    private let lock = NSLock()
    private let actionReply = DispatchSemaphore(value: 0)
    private var submitted: String?
    private var completed = false

    init(_ outcome: Outcome) { self.outcome = outcome }
    var token: String? { lock.withLock { submitted } }
    var readOutcome: Bool { lock.withLock { completed } }

    func finishAction() { actionReply.signal() }

    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        switch request["kind"] as? String {
        case "action":
            lock.withLock { submitted = (request["values"] as? [String: String])?["token"] }
            precondition(actionReply.wait(timeout: .now() + 5) == .success)
            if outcome == .rejected {
                return #"{"version":1,"error":{"code":"validation","message":"Choose an allowed value."}}"#
            }
            if outcome == .lostReply { throw URLError(.networkConnectionLost) }
            return #"{"version":1,"response":{"version":1},"error":{"code":"unknown","message":"The outcome is unconfirmed."}}"#
        case "complete":
            lock.withLock { completed = true }
            return #"{"version":1,"response":{"version":1},"error":{"code":"unknown","message":"The outcome is unconfirmed."}}"#
        default:
            return #"{"version":1}"#
        }
    }
}

private final class ProgressBackend {
    private let lock = NSLock()
    private var watching: [String] = []
    private var opened = 0
    private var closed = false
    let failsOpen: Bool
    let deliverOldWatch = DispatchSemaphore(value: 0)
    let deliverNewInstance = DispatchSemaphore(value: 0)

    var watchedInstances: [String] { lock.withLock { watching } }
    init(failsOpen: Bool = false) { self.failsOpen = failsOpen }
    var openAttempts: Int { lock.withLock { opened } }
    var isOpening: Bool { openAttempts > 0 }
    var retiredOldInstance: Bool { lock.withLock { closed } }

    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        switch request["kind"] as? String {
        case "watch":
            let instance = request["instance"] as! String
            let first = lock.withLock {
                watching.append(instance)
                return watching.count == 1
            }
            if failsOpen { return #"{"version":1,"changed":true,"dataVersion":"stale"}"# }
            if first {
                precondition(deliverOldWatch.wait(timeout: .now() + 10) == .success)
                return #"{"version":1,"changed":true,"dataVersion":"stale"}"#
            }
            throw URLError(.networkConnectionLost)
        case "action", "complete":
            return #"{"version":1,"revision":0,"response":{"version":1}}"#
        case "open":
            lock.withLock { opened += 1 }
            if failsOpen { return #"{"version":1,"error":{"code":"busy","message":"Too many open screens."}}"# }
            precondition(deliverNewInstance.wait(timeout: .now() + 10) == .success)
            return #"{"version":1,"instance":"new","screen":{"route":"/progress","title":"New progress","progress":{"label":"Copy","value":2,"max":4},"live":{"version":"two"}}}"#
        case "close":
            lock.withLock { closed = request["instance"] as? String == "old" }
            fallthrough
        default:
            return #"{"version":1}"#
        }
    }
}

private final class NumberBackend {
    private let lock = NSLock()
    private var stored: [String: String] = [:]

    func amount(for command: String) -> String? { lock.withLock { stored[command] } }

    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        let kind = request["kind"] as! String
        let amount = (request["values"] as? [String: String])?["amount"]
        lock.withLock { stored[kind] = amount }
        if kind == "complete" || kind == "action" && amount == "1.5" {
            return #"{"version":1,"revision":0,"response":{"version":1}}"#
        }
        return #"{"version":1,"error":{"code":"validation","message":"Enter a decimal number."}}"#
    }
}

@main
enum FormSettlementChecks {
    static func wait(_ message: String, for ready: () -> Bool) {
        let end = Date().addingTimeInterval(5)
        while !ready() && Date() < end { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        precondition(ready(), message)
    }

    static func secureControl(in view: UIView) -> MobileSecureTextControl? {
        if let match = view as? MobileSecureTextControl { return match }
        return view.subviews.lazy.compactMap { secureControl(in: $0) }.first
    }

    static func enter(_ value: String, in control: MobileSecureTextControl) {
        control.inputField.text = value
        // This test runs without UIApplicationMain. Invoke the registered
        // control target directly to deliver the editing event.
        let action = control.inputField.actions(forTarget: control, forControlEvent: .editingChanged)!.first!
        _ = control.perform(NSSelectorFromString(action))
    }

    static func numberControl(in view: UIView) -> MobileNumberTextField? {
        if let match = view as? MobileNumberTextField { return match }
        return view.subviews.lazy.compactMap { numberControl(in: $0) }.first
    }

    static func checkNumberDraft() throws {
        let wire = NumberBackend()
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/number" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
            command: wire.command))
        let reply = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"number","screen":{"route":"/number","title":"Amount",
             "form":{"fields":[{"key":"amount","label":"Amount","kind":"number","value":"","number":{"min":0,"max":5}}]},
             "actions":[{"id":"save","label":"Save","primary":true,"commit":true},{"id":"preview","label":"Preview"}]}}
            """#.utf8))
        let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
        controller.loadViewIfNeeded()
        let control = numberControl(in: controller.view)!
        control.text = "1,5"
        controller.checkpointForBackground { _ in }
        wait("Checkpoint did not keep the entered decimal separator") { wire.amount(for: "checkpoint") == "1,5" }
        control.text = "1.234,5"
        controller.perform("save")
        wait("Malformed text did not reach Go unchanged") { wire.amount(for: "action") == "1.234,5" }
        wait("The rejected action did not return to editing") { !controller.navigationBlocked }
        control.text = "1,5"
        controller.perform("preview", numberLocale: Locale(identifier: "fr_FR"))
        wait("The preview did not settle") { wire.amount(for: "complete") != nil }
        precondition(wire.amount(for: "action") == "1.5", "The handler must receive the canonical value")
        precondition(wire.amount(for: "complete") == "1,5", "A non-committing preview must settle with the raw draft")
    }

    static func checkProgressWatchReplacement() throws {
        let wire = ProgressBackend()
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/progress" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
            command: wire.command))
        let reply = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"old","screen":{"route":"/progress","title":"Old progress",
             "progress":{"label":"Copy","value":1,"max":4},"live":{"version":"one"},
             "actions":[{"id":"advance","label":"Advance","primary":true}]}}
            """#.utf8))
        let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
        controller.loadViewIfNeeded()
        controller.viewDidAppear(false)
        controller.startProgressWatch(applicationActive: true)
        wait("Original watch did not start") { wire.watchedInstances == ["old"] }
        controller.perform("advance")
        wait("Action did not open replacement progress") { wire.isOpening }
        controller.startProgressWatch(applicationActive: true)
        wire.deliverNewInstance.signal()
        wait("The replacement was not installed") {
            wire.retiredOldInstance && controller.title == "New progress"
        }
        controller.startProgressWatch(applicationActive: true)
        wire.deliverOldWatch.signal()
        wait("A late old watch prevented watching the replacement") { wire.watchedInstances.count >= 2 }
        precondition(wire.watchedInstances == ["old", "new"], "A watch restarted on the retiring instance")
    }

    static func checkFailedProgressWatch() throws {
        let wire = ProgressBackend(failsOpen: true)
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/progress" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
            command: wire.command))
        let reply = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"old","screen":{"route":"/progress","title":"Progress",
             "progress":{"label":"Copy","value":1,"max":4},"live":{"version":"one"}}}
            """#.utf8))
        let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
        controller.loadViewIfNeeded()
        func findStatus(in view: UIView) -> UILabel? {
            if let label = view as? UILabel, label.accessibilityIdentifier == "native.status" { return label }
            return view.subviews.lazy.compactMap { findStatus(in: $0) }.first
        }
        let status = findStatus(in: controller.view)!
        controller.viewDidAppear(false)
        controller.startProgressWatch(applicationActive: true)
        wait("The failed progress refresh was not reported") { status.text == "Progress could not be refreshed." }
        controller.startProgressWatch(applicationActive: true)
        RunLoop.main.run(until: Date().addingTimeInterval(0.2))
        precondition(wire.openAttempts == 1 && wire.watchedInstances == ["old"],
                     "A failed reopen must pause the old watch")
    }

    static func main() throws {
        try checkNumberDraft()
        try checkProgressWatchReplacement()
        try checkFailedProgressWatch()
        for outcome in FormBackend.Outcome.allCases {
            let wire = FormBackend(outcome)
            let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/editor" },
                render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
                command: wire.command))
            let reply = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
                {"version":1,"instance":"editor","screen":{"route":"/editor","title":"Editor",
                "form":{"fields":[{"key":"token","label":"Token","kind":"secure-text","value":""}]},
                "actions":[{"id":"save","label":"Save","primary":true,"commit":true}]}}
                """#.utf8))
            let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
            controller.loadViewIfNeeded()
            let control = secureControl(in: controller.view)!
            let secret = "e\u{0301}"
            enter(secret, in: control)
            controller.perform("save")
            wait("Action did not reach the backend") { wire.token != nil }
            precondition(wire.token?.utf8.elementsEqual(secret.utf8) == true, "Action did not send the entered bytes")
            let laterEdit = "\u{00E9}"
            if outcome == .edited { enter(laterEdit, in: control) }
            wire.finishAction()
            if outcome == .rejected {
                wait("A rejected action did not return to editing") { !controller.navigationBlocked }
                precondition(control.inputField.text?.utf8.elementsEqual(secret.utf8) == true)
                precondition(!wire.readOutcome)
            } else {
                wait("An admitted unknown outcome did not settle") {
                    wire.readOutcome && controller.hasUncertainEditor
                }
                let expected = outcome == .edited ? laterEdit : ""
                precondition(control.inputField.text?.utf8.elementsEqual(expected.utf8) == true,
                             "Settlement must clear the submitted revision and keep later edits")
            }
        }

        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { route, _ in
                if route == "/draft" {
                    return #"{"version":1,"screen":{"route":"/draft","title":"Draft","requires":[{"capability":"drafts/v1"}]}}"#
                }
                return #"{"version":1,"screen":{"route":"/progress","title":"Progress","requires":[{"capability":"progress/v1"}]}}"#
            }, dispatch: { _, _, _ in preconditionFailure() }, command: { wire in
                let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
                let hello = request["hello"] as! [String: Any]
                let capabilities = hello["capabilities"] as! [String: String]
                if capabilities["progress/v1"] != nil {
                    return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid capability \"progress/v1\""}}"#
                }
                precondition(capabilities["drafts/v1"] == "available")
                return #"{"version":1,"connection":"accepted","contract":{"capabilities":{"navigation/v1":"available","editor/v1":"available","drafts/v1":"unavailable"}}}"#
            }))
        precondition(host.routeScreen("/progress", duringStartup: true) != nil)
        precondition(host.routeScreen("/draft", duringStartup: true) != nil)
        var connected = false
        host.connect { result in
            if case .success(let reply) = result, reply.connection == "accepted" { connected = true }
        }
        wait("Legacy hello did not settle") { connected }
        precondition(host.routeScreen("/progress") == nil)
        precondition(host.routeScreen("/draft") == nil)
    }
}
`)
}
