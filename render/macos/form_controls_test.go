package macos

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// writeFormControlFixtures generates real Go-marshaled nativeui replies from
// Gallery's number, secure-text, slider and progress screens so the Swift
// AppKit test decodes the exact wire payloads produced by nativeui.Runtime.
func writeFormControlFixtures(t *testing.T, dir string) string {
	t.Helper()
	ctx := context.Background()
	app, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	helloPayload, err := json.Marshal(nativeui.Command{
		Version: nativeui.ProtocolVersion,
		Kind:    "hello",
		Hello: &nativeui.Hello{
			Minimum:  1,
			Maximum:  1,
			Renderer: "appkit",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation:      nativeui.SupportAvailable,
				nativeui.CapabilityEditor:          nativeui.SupportAvailable,
				nativeui.CapabilityDrafts:          nativeui.SupportAvailable,
				nativeui.CapabilityAnnouncement:    nativeui.SupportAvailable,
				nativeui.CapabilityPresentation:    nativeui.SupportAvailable,
				nativeui.CapabilitySheets:          nativeui.SupportAvailable,
				nativeui.CapabilityFiles:           nativeui.SupportAvailable,
				nativeui.CapabilityClipboard:       nativeui.SupportAvailable,
				nativeui.CapabilityOpenURL:         nativeui.SupportAvailable,
				nativeui.CapabilitySharing:         nativeui.SupportAvailable,
				nativeui.CapabilityNumberField:     nativeui.SupportAvailable,
				nativeui.CapabilitySecureTextField: nativeui.SupportAvailable,
				nativeui.CapabilitySlider:          nativeui.SupportAvailable,
				nativeui.CapabilityProgress:        nativeui.SupportAvailable,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	helloRaw, err := rt.CommandJSON(ctx, string(helloPayload))
	if err != nil {
		t.Fatal(err)
	}
	var helloReply nativeui.Reply
	if err := json.Unmarshal([]byte(helloRaw), &helloReply); err != nil || helloReply.Error != nil || helloReply.Connection == "" {
		t.Fatalf("hello failed: err=%v reply=%s", err, helloRaw)
	}

	openRoute := func(route string) (string, nativeui.Reply) {
		t.Helper()
		cmd, err := json.Marshal(nativeui.Command{
			Version:    nativeui.ProtocolVersion,
			Kind:       "open",
			Connection: helloReply.Connection,
			Route:      route,
		})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := rt.CommandJSON(ctx, string(cmd))
		if err != nil {
			t.Fatal(err)
		}
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(raw), &reply); err != nil || reply.Error != nil || reply.Screen == nil {
			t.Fatalf("open %s failed: err=%v reply=%s", route, err, raw)
		}
		return raw, reply
	}

	numberRaw, _ := openRoute("/gallery/number")
	secureRaw, _ := openRoute("/gallery/secure-text")
	sliderRaw, _ := openRoute("/gallery/slider")
	progress0Raw, progress0 := openRoute("/gallery/progress")

	advanceProgress := func(instance, reqID string) string {
		t.Helper()
		actionCmd, _ := json.Marshal(nativeui.Command{
			Version:    nativeui.ProtocolVersion,
			Kind:       "action",
			Connection: helloReply.Connection,
			Instance:   instance,
			RequestID:  reqID,
			Action:     "advance",
		})
		if _, err := rt.CommandJSON(ctx, string(actionCmd)); err != nil {
			t.Fatal(err)
		}
		completeCmd, _ := json.Marshal(nativeui.Command{
			Version:    nativeui.ProtocolVersion,
			Kind:       "complete",
			Connection: helloReply.Connection,
			Instance:   instance,
			RequestID:  reqID,
		})
		if _, err := rt.CommandJSON(ctx, string(completeCmd)); err != nil {
			t.Fatal(err)
		}
		raw, _ := openRoute("/gallery/progress")
		return raw
	}

	_ = advanceProgress(progress0.Instance, "adv-1")
	progress2Raw := advanceProgress(progress0.Instance, "adv-2")
	_ = advanceProgress(progress0.Instance, "adv-3")
	progress4Raw := advanceProgress(progress0.Instance, "adv-4")

	fixtures := map[string]string{
		"number":    numberRaw,
		"secure":    secureRaw,
		"slider":    sliderRaw,
		"progress0": progress0Raw,
		"progress2": progress2Raw,
		"progress4": progress4Raw,
	}
	encoded, err := json.Marshal(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "gallery-form-controls.json")
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestAppKitFormControlGalleryContracts exercises real Gallery routes through
// nativeui.Runtime under AppKit's capability set on every host OS.
func TestAppKitFormControlGalleryContracts(t *testing.T) {
	path := writeFormControlFixtures(t, t.TempDir())
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fixtures map[string]string
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"number", "secure", "slider", "progress0", "progress2", "progress4"} {
		if !strings.Contains(fixtures[key], `"screen"`) {
			t.Fatalf("fixture %s missing screen payload: %s", key, fixtures[key])
		}
	}
	if !strings.Contains(fixtures["number"], `"min":-10.5`) || !strings.Contains(fixtures["number"], `"max":10.5`) {
		t.Fatalf("number fixture missing expected bounds: %s", fixtures["number"])
	}
	if !strings.Contains(fixtures["secure"], `"kind":"secure-text"`) {
		t.Fatalf("secure fixture missing secure-text field: %s", fixtures["secure"])
	}
	if !strings.Contains(fixtures["slider"], `"step":3`) {
		t.Fatalf("slider fixture missing step: %s", fixtures["slider"])
	}
	if !strings.Contains(fixtures["progress2"], `"value":2`) || !strings.Contains(fixtures["progress4"], `"value":4`) {
		t.Fatalf("progress fixtures did not advance: %s / %s", fixtures["progress2"], fixtures["progress4"])
	}
}

const formControlChecks = `
func loadFormFixtures(at path: String) throws -> [String: String] {
    let data = try Data(contentsOf: URL(fileURLWithPath: path))
    return try JSONDecoder().decode([String: String].self, from: data)
}

func checkGalleryDecodingAndControls(fixturesPath: String) throws {
    let fixtures = try loadFormFixtures(at: fixturesPath)

    // 1. Decode real Go-marshaled Gallery screens.
    let numberReply = try decodeReply(fixtures["number"]!)
    let numberScreen = numberReply.screen!
    expect(numberScreen.route == "/gallery/number", "gallery number route")
    let numberFields = numberScreen.form!.fields
    expect(numberFields.count == 2, "gallery number field count")
    expect(numberFields[0].key == "offset" && numberFields[0].kind == "number", "offset is number field")
    expect(numberFields[0].number == MacNumberRange(min: -10.5, max: 10.5), "offset bounds decoded")
    expect(numberFields[1].key == "reference" && numberFields[1].disabled == true && numberFields[1].value == "0", "reference number disabled")
    expect(numberFields[1].number == MacNumberRange(min: 0, max: 0), "reference zero bounds decoded")

    let secureReply = try decodeReply(fixtures["secure"]!)
    let secureScreen = secureReply.screen!
    expect(secureScreen.route == "/gallery/secure-text", "gallery secure-text route")
    let secureFields = secureScreen.form!.fields
    expect(secureFields.count == 2, "gallery secure field count")
    expect(secureFields[0].key == "sample" && secureFields[0].isSecureText && secureFields[0].required == true && secureFields[0].value == "", "sample is secure-text")
    expect(secureFields[1].key == "note" && secureFields[1].kind == "text", "note is ordinary text")

    let sliderReply = try decodeReply(fixtures["slider"]!)
    let sliderScreen = sliderReply.screen!
    expect(sliderScreen.route == "/gallery/slider", "gallery slider route")
    let sliderFields = sliderScreen.form!.fields
    expect(sliderFields.count == 2, "gallery slider field count")
    expect(sliderFields[0].key == "gain" && sliderFields[0].kind == "slider" && sliderFields[0].slider == MacSliderRange(min: -12, max: 12, step: 3), "gain slider decoded")
    expect(sliderFields[1].key == "reference" && sliderFields[1].disabled == true && sliderFields[1].value == "0", "reference slider disabled")

    let progress0Reply = try decodeReply(fixtures["progress0"]!)
    let progress2Reply = try decodeReply(fixtures["progress2"]!)
    let progress4Reply = try decodeReply(fixtures["progress4"]!)
    expect(progress0Reply.screen?.progress == MacProgress(label: "Files copied", value: 0, max: 4), "gallery progress 0/4 decoded")
    expect(progress2Reply.screen?.progress == MacProgress(label: "Files copied", value: 2, max: 4), "gallery progress 2/4 decoded")
    expect(progress4Reply.screen?.progress == MacProgress(label: "Files copied", value: 4, max: 4), "gallery progress 4/4 decoded")

    // 2. Number field control: rendering, edits, disabled state, validation errors.
    let numPane = MacPaneController(column: .detail)
    numPane.view.frame = NSRect(x: 0, y: 0, width: 520, height: 420)
    var numEdits: [(String, String)] = []
    numPane.onFieldChange = { numEdits.append(($0, $1)) }
    numPane.show(MacSession(instance: numberReply.instance!, screen: numberScreen, editor: numberReply.editor))
    let offsetField = numPane.formView?.control(for: "offset") as? MacNumberField
    let refNumberField = numPane.formView?.control(for: "reference") as? MacNumberField
    expect(offsetField != nil && refNumberField != nil, "number controls mounted")
    expect(offsetField!.isEnabled && offsetField!.isEditable && offsetField!.usesSingleLineMode, "offset is enabled single-line text field")
    expect(offsetField!.accessibilityLabel() == "Offset (mm)", "offset accessibility label")
    expect(offsetField!.accessibilityHelp() == "Number from -10.5 to 10.5.", "offset accessibility range help")
    expect(!refNumberField!.isEnabled && refNumberField!.stringValue == "0", "reference number is disabled at 0")

    // Simulate raw edits (including partial decimal and trailing zero) and verify disabled refusal.
    offsetField!.stringValue = "-1."
    offsetField!.controlTextDidChange(Notification(name: NSControl.textDidChangeNotification, object: offsetField!))
    offsetField!.stringValue = "2.50"
    offsetField!.controlTextDidChange(Notification(name: NSControl.textDidChangeNotification, object: offsetField!))
    refNumberField!.stringValue = "9"
    refNumberField!.controlTextDidChange(Notification(name: NSControl.textDidChangeNotification, object: refNumberField!))
    expect(numEdits.count == 2 && numEdits[0] == ("offset", "-1.") && numEdits[1] == ("offset", "2.50"), "number edits preserve raw text and ignore disabled field")

    numPane.showErrors(["offset": "Enter a number from -10.5 to 10.5."])
    expect(offsetField!.accessibilityHelp() == "Enter a number from -10.5 to 10.5.", "number validation error updates accessibility help")
    numPane.showErrors([:])
    expect(offsetField!.accessibilityHelp() == "Number from -10.5 to 10.5.", "clearing validation error restores range help")

    // 3. Slider: min/max/step snapping, clamping, disabled/busy gating, live sync.
    let gainRange = MacSliderRange(min: -12, max: 12, step: 3)
    expect(macSnapSliderValue(-12.0, range: gainRange) == -12, "snap min")
    expect(macSnapSliderValue(-999.0, range: gainRange) == -12, "clamp below min")
    expect(macSnapSliderValue(999.0, range: gainRange) == 12, "clamp above max")
    expect(macSnapSliderValue(-1.6, range: gainRange) == -3, "snap toward -3")
    expect(macSnapSliderValue(-1.4, range: gainRange) == 0, "snap toward 0")
    expect(macFormatSliderValue(macSnapSliderValue(-0.0, range: gainRange)) == "0", "canonical zero never -0")
    expect(macSnapSliderValue(4.5, range: gainRange) == 6, "snap 4.5 to 6")
    expect(macSnapSliderValue(.nan, range: gainRange) == -12, "nan falls back to min")
    let offsetRange = MacSliderRange(min: 1, max: 10, step: 3)
    expect(macSnapSliderValue(2.4, range: offsetRange) == 1 && macSnapSliderValue(2.6, range: offsetRange) == 4 && macSnapSliderValue(9.0, range: offsetRange) == 10, "non-zero min step snapping")
    expect(macIsValidSliderValue("-3", range: gainRange) && !macIsValidSliderValue("2", range: gainRange) && !macIsValidSliderValue("3.0", range: gainRange) && !macIsValidSliderValue("", range: gainRange), "slider canonical validation")

    // Invalid restored draft slider value falls back to field default.
    let badSliderEditor = try JSONDecoder().decode(MacEditor.self, from: Data(#"{"baseline":{"gain":"0"},"values":{"gain":"2","reference":"3"},"dirty":true,"pending":false,"unknown":false,"restored":true,"draftStored":true,"canLeave":false}"#.utf8))
    let sliderInitial = macInitialValues(sliderScreen.form!, editor: badSliderEditor)
    expect(sliderInitial["gain"] == "0" && sliderInitial["reference"] == "0", "invalid or disabled draft slider values fall back to defaults")

    let sliderPane = MacPaneController(column: .detail)
    sliderPane.view.frame = NSRect(x: 0, y: 0, width: 520, height: 420)
    var sliderEdits: [(String, String)] = []
    sliderPane.onFieldChange = { sliderEdits.append(($0, $1)) }
    sliderPane.show(MacSession(instance: sliderReply.instance!, screen: sliderScreen, editor: sliderReply.editor))
    let gainCtrl = sliderPane.formView?.control(for: "gain") as? MacSliderField
    let refSliderCtrl = sliderPane.formView?.control(for: "reference") as? MacSliderField
    expect(gainCtrl != nil && refSliderCtrl != nil, "slider controls mounted")
    expect(gainCtrl!.slider.minValue == -12 && gainCtrl!.slider.maxValue == 12 && gainCtrl!.currentValue == 0 && gainCtrl!.readout.stringValue == "0", "gain slider initialized")
    expect(gainCtrl!.slider.accessibilityLabel() == "Gain (dB)" && (gainCtrl!.slider.accessibilityValue() as? NSNumber) == 0, "gain slider accessibility")
    expect(!refSliderCtrl!.slider.isEnabled, "reference slider is disabled")

    // Disabled slider ignores user changes.
    refSliderCtrl!.applyUserValue(9)
    expect(refSliderCtrl!.currentValue == 0 && sliderEdits.isEmpty, "disabled slider ignores interaction")

    // Enabled slider snaps, clamps, updates readout & accessibility, and fires live edits.
    gainCtrl!.applyUserValue(4.2)
    expect(gainCtrl!.currentValue == 3 && gainCtrl!.readout.stringValue == "3" && (gainCtrl!.slider.accessibilityValue() as? NSNumber) == 3, "slider snaps 4.2 to 3")
    expect(sliderEdits.last?.0 == "gain" && sliderEdits.last?.1 == "3", "slider emitted 3")
    gainCtrl!.applyUserValue(-100)
    expect(gainCtrl!.currentValue == -12 && gainCtrl!.readout.stringValue == "-12" && sliderEdits.last?.1 == "-12", "slider clamps below min")
    expect(gainCtrl!.slider.accessibilityPerformIncrement(), "accessibility increment")
    expect(gainCtrl!.currentValue == -9 && sliderEdits.last?.1 == "-9", "increment steps by +3")
    expect(gainCtrl!.slider.accessibilityPerformDecrement(), "accessibility decrement")
    expect(gainCtrl!.currentValue == -12 && sliderEdits.last?.1 == "-12", "decrement steps by -3")
    expect(gainCtrl!.slider.jump(to: 12) && gainCtrl!.currentValue == 12 && sliderEdits.last?.1 == "12", "End jump reaches max")

    // Busy gating disables enabled slider while keeping disabled slider disabled after busy ends.
    let editsBeforeBusy = sliderEdits.count
    sliderPane.setBusy(true)
    expect(!gainCtrl!.slider.isEnabled && !refSliderCtrl!.slider.isEnabled, "busy disables slider")
    gainCtrl!.applyUserValue(0)
    expect(!gainCtrl!.slider.accessibilityPerformDecrement(), "busy blocks accessibility step")
    expect(gainCtrl!.currentValue == 12 && sliderEdits.count == editsBeforeBusy, "busy prevents slider mutations")
    sliderPane.setBusy(false)
    expect(gainCtrl!.slider.isEnabled && !refSliderCtrl!.slider.isEnabled, "clearing busy re-enables enabled slider only")

    // 5. Progress indicator: determinate (0%, partial, 100%, clamped) vs indeterminate, in-place refresh, cleanup on unmount.
    let progPane = MacPaneController(column: .detail)
    progPane.view.frame = NSRect(x: 0, y: 0, width: 520, height: 320)
    progPane.show(MacSession(instance: "p0", screen: progress0Reply.screen!, editor: nil))
    let progView = progPane.progressView
    expect(!progView.isHidden && !progView.indicator.isIndeterminate && !progView.isAnimating, "determinate progress visible and not animating")
    expect(progView.indicator.minValue == 0 && progView.indicator.maxValue == 4 && progView.indicator.doubleValue == 0, "0/4 range")
    expect(progView.titleLabel.stringValue == "Files copied" && progView.statusLabel.stringValue == "0 of 4 (0%)", "0% label and status")
    expect(progView.indicator.accessibilityLabel() == "Files copied" && (progView.indicator.accessibilityValue() as? NSNumber) == 0, "0% accessibility")

    // In-place updates through 50% and 100%.
    progPane.show(MacSession(instance: "p2", screen: progress2Reply.screen!, editor: nil))
    expect(progPane.progressView === progView && progView.indicator.doubleValue == 2 && progView.statusLabel.stringValue == "2 of 4 (50%)", "in-place 50% update")
    progPane.show(MacSession(instance: "p4", screen: progress4Reply.screen!, editor: nil))
    expect(progPane.progressView === progView && progView.indicator.doubleValue == 4 && progView.statusLabel.stringValue == "4 of 4 (100%)", "in-place 100% update")

    // Clamped out-of-range values.
    progPane.updateProgress(MacProgress(label: "Clamped low", value: -5, max: 4))
    expect(progView.indicator.doubleValue == 0 && progView.statusLabel.stringValue == "0 of 4 (0%)", "negative value clamped to 0")
    progPane.updateProgress(MacProgress(label: "Clamped high", value: 12, max: 4))
    expect(progView.indicator.doubleValue == 4 && progView.statusLabel.stringValue == "4 of 4 (100%)", "overflow value clamped to max")

    // Indeterminate (max <= 0 and explicit indeterminate flag), switching back, and cleanup on unmount.
    progPane.updateProgress(MacProgress(label: "Connecting", value: 0, max: 0))
    expect(progView.indicator.isIndeterminate && progView.isAnimating && progView.statusLabel.stringValue == "In progress" && progView.indicator.accessibilityLabel() == "Connecting", "max <= 0 indeterminate starts animation")
    progPane.updateProgress(MacProgress(label: "Files copied", value: 1, max: 4))
    expect(!progView.indicator.isIndeterminate && !progView.isAnimating && progView.indicator.doubleValue == 1, "switching to determinate stops animation")
    progPane.updateProgress(MacProgress(label: "Syncing", value: 0, max: 10, indeterminate: true))
    expect(progView.indicator.isIndeterminate && progView.isAnimating, "explicit indeterminate starts animation")
    progPane.placeholder("Cleared")
    expect(progView.isHidden && !progView.isAnimating, "placeholder stops animation and hides progress")

    let standaloneWindow = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 320, height: 120),
                                    styleMask: [.titled], backing: .buffered, defer: false)
    let standaloneProgress = MacProgressView()
    standaloneWindow.contentView?.addSubview(standaloneProgress)
    standaloneProgress.update(MacProgress(label: "Uploading", value: 0, max: 0))
    expect(standaloneProgress.isAnimating, "mounted indeterminate progress animates")
    standaloneProgress.removeFromSuperview()
    expect(!standaloneProgress.isAnimating, "unmounting progress stops animation cleanly")
    standaloneWindow.close()
}

func formControlViews(_ view: NSView) -> [NSView] {
    [view] + view.subviews.flatMap(formControlViews)
}

func secureFormInput(_ form: MacFormView, key: String) -> NSSecureTextField {
    let control = form.control(for: key)!
    return formControlViews(control).compactMap { $0 as? NSSecureTextField }.first!
}

func editFormInput(_ field: NSTextField, to value: String, in window: NSWindow) {
    expect(window.makeFirstResponder(field), "focus form field for editing")
    let editor = field.currentEditor() as! NSTextView
    editor.string = value
    editor.didChangeText()
    expect(field.stringValue.utf8.elementsEqual(value.utf8), "field contains the edited UTF-8 bytes")
}

func checkSecureFieldEditor() throws {
    let app = NSApplication.shared
    let fixture = #"{"version":1,"instance":"secure","screen":{"route":"/secure","title":"Secure","form":{"fields":[{"key":"secret","label":"Passphrase","kind":"secure-text","value":""},{"key":"locked","label":"Locked","kind":"secure-text","value":"","disabled":true},{"key":"readonly","label":"Read only","kind":"secure-text","value":"","readOnly":true},{"key":"note","label":"Note","kind":"text","value":"Initial"}]}}}"#
    let screen = try decodeReply(fixture).screen!
    let session = MacSession(instance: "secure", screen: screen, editor: nil)
    let forgedEditor = try JSONDecoder().decode(MacEditor.self, from: Data(#"{"baseline":{"note":"Initial"},"values":{"secret":"leaked-draft","note":"Restored note"},"dirty":true,"pending":false,"unknown":false,"restored":true,"draftStored":true,"canLeave":false}"#.utf8))
    let recovered = macInitialValues(screen.form!, editor: forgedEditor)
    expect(recovered["secret"] == nil && recovered["note"] == "Restored note", "only ordinary text is recovered from a draft")

    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 540, height: 420),
                          styleMask: [.titled, .closable], backing: .buffered, defer: false)
    let pane = MacPaneController(column: .detail)
    window.contentViewController = pane
    pane.onFieldChange = { session.setSecureValue($0, $1) }
    pane.show(session)
    pane.view.layoutSubtreeIfNeeded()

    let control = pane.formView!.control(for: "secret")!
    let locked = secureFormInput(pane.formView!, key: "locked")
    let readOnly = secureFormInput(pane.formView!, key: "readonly")
    expect(!locked.isEnabled && !locked.isEditable && !locked.isSelectable, "disabled secure field is non-interactive")
    expect(readOnly.isEnabled && !readOnly.isEditable && readOnly.isSelectable, "read-only secure field can take focus without editing")

    let masked = secureFormInput(pane.formView!, key: "secret")
    let secret = "sample-passphrase-99"
    masked.stringValue = secret
    expect(window.makeFirstResponder(masked), "focus the secure input")
    let maskedEditor = masked.currentEditor() as! NSTextView
    maskedEditor.selectAll(nil)
    maskedEditor.didChangeText()
    expect(session.snapshotSecureValues().first?.value == secret, "the AppKit editor forwards secure edits")
    expect(!maskedEditor.isAutomaticQuoteSubstitutionEnabled &&
           !maskedEditor.isAutomaticDashSubstitutionEnabled &&
           !maskedEditor.isContinuousSpellCheckingEnabled, "secure editor disables smart quotes, dashes and spelling")

    // Exercise any visible reveal control and inspect the input that is actually active.
    let buttons = formControlViews(control).compactMap { $0 as? NSButton }.filter { !$0.isHiddenOrHasHiddenAncestor }
    for button in buttons { app.sendAction(button.action!, to: button.target, from: button) }
    let active = formControlViews(control).compactMap { $0 as? NSTextField }.first { !$0.isHiddenOrHasHiddenAncestor }!
    expect(window.makeFirstResponder(active), "focus the visible input")
    let editor = active.currentEditor() as! NSTextView
    editor.selectAll(nil)
    pane.showErrors(["secret": "Type the passphrase again."])
    expect(active.accessibilityLabel() == "Passphrase", "secure input accessibility label")
    expect(active.accessibilityHelp() == "Type the passphrase again.", "secure input accessibility validation help")
    let accessibilityText = [active.accessibilityValue(), editor.accessibilityValue(), editor.accessibilitySelectedText()]
    let leaksSecret = accessibilityText.compactMap { $0 as? String }.contains { $0.contains(secret) }
    let copy = NSMenuItem(title: "Copy", action: #selector(NSText.copy(_:)), keyEquivalent: "")
    let cut = NSMenuItem(title: "Cut", action: #selector(NSText.cut(_:)), keyEquivalent: "")
    let enablesCopy = editor.validateMenuItem(copy)
    let enablesCut = editor.validateMenuItem(cut)
    let pasteboard = NSPasteboard.withUniqueName()
    defer { pasteboard.releaseGlobally() }
    let exportsSelection = editor.writeSelection(to: pasteboard, types: [.string])
    let failures = [
        leaksSecret ? "accessibility exposes the active password" : nil,
        enablesCopy ? "active field editor enables Copy" : nil,
        enablesCut ? "active field editor enables Cut" : nil,
        exportsSelection || pasteboard.string(forType: .string) != nil ? "active field editor exports its selection" : nil,
        !(active is NSSecureTextField) || !buttons.isEmpty ? "form offers a plaintext input" : nil,
    ].compactMap { $0 }
    expect(failures.isEmpty, failures.joined(separator: ", "))

    let note = pane.formView!.control(for: "note") as! NSTextField
    expect(window.makeFirstResponder(note) && active.currentEditor() == nil, "focus moves to an ordinary field in the same window")
    expect(!(active.accessibilityValue() as? String ?? "").contains(secret), "secure input stays masked after blur")
    pane.placeholder("Left")
    expect(active.stringValue.isEmpty, "leaving the screen clears the secure control")
    window.orderOut(nil)
}

func checkSecureNavigation() throws {
    _ = NSApplication.shared
    let log = FileWireLog()
    let releaseAction = DispatchSemaphore(value: 0)
    let releaseDestination = DispatchSemaphore(value: 0)
    let root = #"{"version":1,"instance":"root","screen":{"route":"/","title":"Root","actions":[{"id":"open-form","label":"Open Form","primary":true}],"text":"Open the form."}}"#
    let form = #"{"version":1,"instance":"form","screen":{"route":"/form","title":"Form","actions":[{"id":"submit","label":"Submit","primary":true}],"form":{"fields":[{"key":"secret","label":"Passphrase","kind":"secure-text","value":""},{"key":"note","label":"Note","kind":"text","value":""}]}}}"#
    let destination = #"{"version":1,"instance":"next","screen":{"route":"/next","title":"Next","text":"Pushed screen."}}"#
    let renderer = GofastrMacRenderer(backend: GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        switch (input["kind"] as? String, input["route"] as? String, input["instance"] as? String) {
        case ("hello", _, _): return #"{"version":1,"connection":"secure-navigation"}"#
        case ("open", "/", _): return root
        case ("open", "/form", _), ("render-media", _, "form"): return form
        case ("open", "/next", _):
            if releaseDestination.wait(timeout: .now() + 5) == .timedOut { throw CocoaError(.coderReadCorrupt) }
            return destination
        case ("action", _, "form"):
            if log.matching("action").filter({ $0["instance"] as? String == "form" }).count == 1,
               releaseAction.wait(timeout: .now() + 5) == .timedOut {
                throw CocoaError(.coderReadCorrupt)
            }
            return #"{"version":1,"response":{"version":1}}"#
        case ("complete", _, "root"):
            return #"{"version":1,"response":{"version":1,"navigation":{"kind":"push","route":"/form"}}}"#
        case ("complete", _, "form"):
            let submissions = log.matching("action").filter { $0["instance"] as? String == "form" }
            if submissions.count == 1 {
                return #"{"version":1,"response":{"version":1,"navigation":{"kind":"push","route":"/next"}}}"#
            }
            return #"{"version":1,"response":{"version":1}}"#
        default: return #"{"version":1}"#
        }
    }))
    renderer.start(directory: FileManager.default.temporaryDirectory.path, title: "Secure Navigation")
    let window = NSApp.windows.first { $0.delegate === renderer }!
    defer { window.orderOut(nil); renderer.stop() }
    let detail = Mirror(reflecting: renderer).children.first { $0.label == "detail" }!.value as! MacPaneController
    func toolbarItem(_ id: String) -> NSToolbarItem? {
        window.toolbar!.items.first { $0.itemIdentifier.rawValue == id }
    }
    func click(_ item: NSToolbarItem) {
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "send toolbar action")
    }

    awaitUI("root opened") { toolbarItem("gofastr.content.open-form") != nil }
    click(toolbarItem("gofastr.content.open-form")!)
    awaitUI("secure form opened") { toolbarItem("gofastr.detail.submit") != nil }
    let original = detail.formView!
    let secret = secureFormInput(original, key: "secret")
    editFormInput(original.control(for: "note") as! NSTextField, to: "ordinary draft", in: window)
    editFormInput(secret, to: "caf\u{e9}", in: window)
    editFormInput(secret, to: "cafe\u{301}", in: window)
    click(toolbarItem("gofastr.detail.submit")!)
    awaitUI("first secure action reached backend") { log.matching("action").count == 2 }
    editFormInput(secret, to: "newer unsent edit", in: window)
    releaseAction.signal()

    awaitUI("accepted action opened the destination") { log.matching("open").contains { $0["route"] as? String == "/next" } }
    expect(secret.stringValue == "newer unsent edit", "accepting a submission leaves the newer edit in the mounted field")
    releaseDestination.signal()
    awaitUI("the destination unmounted the form") { detail.formView == nil }
    expect(secret.stringValue.isEmpty, "removed secure control is empty")
    renderer.goBack(nil)
    awaitUI("Back remounted the original form") { detail.formView != nil && toolbarItem("gofastr.detail.submit") != nil }
    let restored = detail.formView!
    expect(restored !== original, "Back uses new form controls")
    let restoredSecret = secureFormInput(restored, key: "secret")
    expect(restoredSecret.stringValue.isEmpty, "Back shows a blank secure field")
    expect((restored.control(for: "note") as! NSTextField).stringValue == "ordinary draft", "Back restores the ordinary edit")
    click(toolbarItem("gofastr.detail.submit")!)
    awaitUI("second secure action settled") { log.matching("complete").count == 3 }
    let completions = log.matching("complete").filter { $0["instance"] as? String == "form" }
    expect(completions.allSatisfy { ($0["values"] as? [String: String])?["secret"] == nil },
           "completion payloads omit secure input")
    let actions = log.matching("action").filter { $0["instance"] as? String == "form" }
    print(String(decoding: try JSONSerialization.data(withJSONObject: actions), as: UTF8.self))
}

func checkFormControlsRendererWiring(in dir: URL, fixturesPath: String) throws {
    let fixtures = try loadFormFixtures(at: fixturesPath)
    let log = FileWireLog()
    var helloCaps: [String: String] = [:]
    var currentRoute = "/gallery/secure-text"
    var progressValue = 0
    var actionCount = 0

    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { currentRoute }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        let kind = input["kind"] as! String
        func reply(_ fields: [String: Any]) throws -> String {
            String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
        }
        switch kind {
        case "hello":
            let hello = input["hello"] as! [String: Any]
            helloCaps = hello["capabilities"] as! [String: String]
            return try reply(["connection": "conn-fc"])
        case "open":
            let route = input["route"] as! String
            switch route {
            case "/gallery/secure-text":
                return fixtures["secure"]!
            case "/gallery/number":
                return fixtures["number"]!
            case "/gallery/slider":
                return fixtures["slider"]!
            case "/gallery/progress":
                let progJSON = #"{"version":1,"instance":"prog-\#(progressValue)","screen":{"route":"/gallery/progress","title":"Progress indicator","prompt":"Advance through a simulated file copy.","progress":{"label":"Files copied","value":\#(progressValue),"max":4},"actions":[{"id":"advance","label":"Advance","primary":true}]}}"#
                return progJSON
            default:
                return try reply(["error": ["code": "not_found", "message": "unknown route"]])
            }
        case "checkpoint":
            let values = input["values"] as? [String: String] ?? [:]
            return try reply(["revision": input["revision"] ?? 0,
                              "editor": ["baseline": ["note": ""], "values": values, "dirty": true, "pending": false,
                                         "unknown": false, "restored": false, "draftStored": true, "canLeave": false]])
        case "action":
            actionCount += 1
            let action = input["action"] as! String
            let values = input["values"] as? [String: String] ?? [:]
            if action == "submit" {
                if values["sample"] != "blue kite" {
                    return try reply(["error": ["code": "validation", "message": "Check the sample text.", "fields": ["sample": "Type blue kite."]]])
                }
                return try reply(["response": ["version": 1, "announcement": "Sample received."]])
            }
            if action == "advance" {
                progressValue += 1
                return try reply(["response": ["version": 1]])
            }
            return try reply(["response": ["version": 1, "announcement": "Saved."]])
        case "complete":
            let values = input["values"] as? [String: String] ?? [:]
            return try reply(["response": ["version": 1, "announcement": "Done."],
                              "editor": ["baseline": values, "values": values, "dirty": false, "pending": false,
                                         "unknown": false, "restored": false, "draftStored": false, "canLeave": true]])
        case "close":
            return try reply([:])
        default:
            return try reply([:])
        }
    })

    // Drive secure-text volatile contract end-to-end through GofastrMacRenderer.
    let renderer = GofastrMacRenderer(backend: backend)
    renderer.start(directory: dir.path, title: "Form Controls")
    let window = NSApp.windows.first { $0.delegate === renderer }!
    defer { window.orderOut(nil); renderer.stop() }
    awaitUI("hello and secure-text open") { !log.matching("open").isEmpty && !(Mirror(reflecting: renderer).children.first { $0.label == "busy" }!.value as! Bool) }
    expect(helloCaps["number-field/v1"] == "available" && helloCaps["secure-text-field/v1"] == "available" &&
           helloCaps["slider/v1"] == "available" && helloCaps["progress/v1"] == "available",
           "AppKit hello advertises number-field, secure-text-field, slider and progress")

    let contentPane = Mirror(reflecting: renderer).children.first { $0.label == "content" }!.value as! MacPaneController
    let sampleCtrl = secureFormInput(contentPane.formView!, key: "sample")
    let noteCtrl = contentPane.formView!.control(for: "note") as! NSTextField

    // Edit both secure field and ordinary note field.
    editFormInput(sampleCtrl, to: "wrong secret", in: window)
    editFormInput(noteCtrl, to: "ordinary draft", in: window)

    // Wait for checkpoint (250ms debounce) and verify secure text NEVER enters checkpoints!
    awaitUI("checkpoint sent for ordinary field") { !log.matching("checkpoint").isEmpty }
    let checkpoints = log.matching("checkpoint")
    for cp in checkpoints {
        let values = cp["values"] as? [String: String] ?? [:]
        expect(values["sample"] == nil, "checkpoint never carries secure-text value")
        expect(values["note"] == "ordinary draft", "checkpoint carries ordinary note value")
    }

    // Submit with wrong secret -> action receives it, validation error keeps text for correction.
    let submitItem = window.toolbar!.items.first { $0.itemIdentifier.rawValue == "gofastr.content.submit" }!
    _ = (submitItem.target as AnyObject).perform(submitItem.action!, with: submitItem)
    awaitUI("rejected submit completed") { actionCount == 1 && (Mirror(reflecting: renderer).children.first { $0.label == "busy" }!.value as! Bool) == false }
    expect(sampleCtrl.stringValue == "wrong secret", "validation error keeps secure input for correction")
    expect(sampleCtrl.accessibilityHelp() == "Type blue kite.", "validation error shown on secure field")

    // A successful submit sends the corrected secret and clears the input.
    editFormInput(sampleCtrl, to: "blue kite", in: window)
    _ = (submitItem.target as AnyObject).perform(submitItem.action!, with: submitItem)
    awaitUI("accepted submit settled") { !log.matching("complete").isEmpty && (Mirror(reflecting: renderer).children.first { $0.label == "busy" }!.value as! Bool) == false }

    let actions = log.matching("action")
    expect(actions.count == 2 && (actions[1]["values"] as? [String: String])?["sample"] == "blue kite", "accepted action received secure text")
    let completes = log.matching("complete")
    for comp in completes {
        let values = comp["values"] as? [String: String] ?? [:]
        expect(values["sample"] == nil, "complete command never carries secure text")
    }
    expect(sampleCtrl.stringValue.isEmpty, "accepted action clears the secure field")

    // Drive number field submission and validation through GofastrMacRenderer.
    let numberLog = FileWireLog()
    var numberActions = 0
    let numberRenderer = GofastrMacRenderer(backend: GofastrMacBackend(start: { _ in }, stop: {}, root: { "/gallery/number" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        numberLog.record(input)
        let kind = input["kind"] as! String
        func reply(_ fields: [String: Any]) throws -> String {
            String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
        }
        switch kind {
        case "hello": return try reply(["connection": "conn-num"])
        case "open": return fixtures["number"]!
        case "action":
            numberActions += 1
            let values = input["values"] as? [String: String] ?? [:]
            if values["offset"] == "99" {
                return try reply(["error": ["code": "validation", "message": "Check the submitted controls and records.", "fields": ["offset": "Enter a number from -10.5 to 10.5."]]])
            }
            return try reply(["response": ["version": 1, "announcement": "Offset saved."]])
        case "complete":
            let values = input["values"] as? [String: String] ?? [:]
            return try reply(["response": ["version": 1, "announcement": "Offset saved."],
                              "editor": ["baseline": values, "values": values, "dirty": false, "pending": false,
                                         "unknown": false, "restored": false, "draftStored": false, "canLeave": true]])
        default: return try reply([:])
        }
    }))
    numberRenderer.start(directory: dir.path, title: "Number")
    let numberWindow = NSApp.windows.first { $0.delegate === numberRenderer }!
    defer { numberWindow.orderOut(nil); numberRenderer.stop() }
    awaitUI("number opened") { !numberLog.matching("open").isEmpty && !(Mirror(reflecting: numberRenderer).children.first { $0.label == "busy" }!.value as! Bool) }
    let numberContent = Mirror(reflecting: numberRenderer).children.first { $0.label == "content" }!.value as! MacPaneController
    let offsetCtrl = numberContent.formView?.control(for: "offset") as? MacNumberField
    expect(offsetCtrl != nil, "renderer mounted gallery number form")
    offsetCtrl!.stringValue = "99"
    offsetCtrl!.controlTextDidChange(Notification(name: NSControl.textDidChangeNotification, object: offsetCtrl!))
    let numSaveItem = numberWindow.toolbar!.items.first { $0.itemIdentifier.rawValue == "gofastr.content.save" }!
    _ = (numSaveItem.target as AnyObject).perform(numSaveItem.action!, with: numSaveItem)
    awaitUI("invalid number rejected") { numberActions == 1 && !(Mirror(reflecting: numberRenderer).children.first { $0.label == "busy" }!.value as! Bool) }
    expect(offsetCtrl!.accessibilityHelp() == "Enter a number from -10.5 to 10.5.", "number validation error surfaced")
    offsetCtrl!.stringValue = "-3.50"
    offsetCtrl!.controlTextDidChange(Notification(name: NSControl.textDidChangeNotification, object: offsetCtrl!))
    _ = (numSaveItem.target as AnyObject).perform(numSaveItem.action!, with: numSaveItem)
    awaitUI("valid number settled") { !numberLog.matching("complete").isEmpty && !(Mirror(reflecting: numberRenderer).children.first { $0.label == "busy" }!.value as! Bool) }
    let numSubmitted = numberLog.matching("action")[1]["values"] as? [String: String] ?? [:]
    expect(numSubmitted["offset"] == "-3.50" && numSubmitted["reference"] == "0", "number action submitted exact string and disabled baseline")

    // Drive slider live submission through GofastrMacRenderer.
    currentRoute = "/gallery/slider"
    actionCount = 0
    let sliderLog = FileWireLog()
    let sliderBackend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/gallery/slider" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        sliderLog.record(input)
        let kind = input["kind"] as! String
        func reply(_ fields: [String: Any]) throws -> String {
            String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
        }
        switch kind {
        case "hello": return try reply(["connection": "conn-sl"])
        case "open": return fixtures["slider"]!
        case "action":
            actionCount += 1
            return try reply(["response": ["version": 1, "announcement": "Gain saved."]])
        case "complete":
            let values = input["values"] as? [String: String] ?? [:]
            return try reply(["response": ["version": 1, "announcement": "Gain saved."],
                              "editor": ["baseline": values, "values": values, "dirty": false, "pending": false,
                                         "unknown": false, "restored": false, "draftStored": false, "canLeave": true]])
        default: return try reply([:])
        }
    })
    let sliderRenderer = GofastrMacRenderer(backend: sliderBackend)
    sliderRenderer.start(directory: dir.path, title: "Slider")
    let sliderWindow = NSApp.windows.first { $0.delegate === sliderRenderer }!
    defer { sliderWindow.orderOut(nil); sliderRenderer.stop() }
    awaitUI("slider opened") { !sliderLog.matching("open").isEmpty && !(Mirror(reflecting: sliderRenderer).children.first { $0.label == "busy" }!.value as! Bool) }
    let sliderContent = Mirror(reflecting: sliderRenderer).children.first { $0.label == "content" }!.value as! MacPaneController
    let gainSlider = sliderContent.formView?.control(for: "gain") as? MacSliderField
    expect(gainSlider != nil, "renderer mounted gallery slider form")
    gainSlider!.applyUserValue(5.8) // snaps to 6
    let saveItem = sliderWindow.toolbar!.items.first { $0.itemIdentifier.rawValue == "gofastr.content.save" }!
    _ = (saveItem.target as AnyObject).perform(saveItem.action!, with: saveItem)
    awaitUI("slider save settled") { !sliderLog.matching("complete").isEmpty && !(Mirror(reflecting: sliderRenderer).children.first { $0.label == "busy" }!.value as! Bool) }
    let sliderAction = sliderLog.matching("action").first!
    let submittedSliderValues = sliderAction["values"] as? [String: String] ?? [:]
    expect(submittedSliderValues["gain"] == "6" && submittedSliderValues["reference"] == "0", "slider action submitted snapped canonical values")

    // Drive progress live reload through GofastrMacRenderer.
    let progressLog = FileWireLog()
    progressValue = 0
    let progressRenderer = GofastrMacRenderer(backend: GofastrMacBackend(start: { _ in }, stop: {}, root: { "/gallery/progress" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        progressLog.record(input)
        let kind = input["kind"] as! String
        func reply(_ fields: [String: Any]) throws -> String {
            String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
        }
        switch kind {
        case "hello": return try reply(["connection": "conn-pg"])
        case "open":
            return #"{"version":1,"instance":"prog-\#(progressValue)","screen":{"route":"/gallery/progress","title":"Progress indicator","progress":{"label":"Files copied","value":\#(progressValue),"max":4},"actions":[{"id":"advance","label":"Advance","primary":true}]}}"#
        case "action":
            progressValue += 1
            return try reply(["response": ["version": 1]])
        case "complete":
            return try reply(["response": ["version": 1]])
        default: return try reply([:])
        }
    }))
    progressRenderer.start(directory: dir.path, title: "Progress")
    let progWindow = NSApp.windows.first { $0.delegate === progressRenderer }!
    defer { progWindow.orderOut(nil); progressRenderer.stop() }
    awaitUI("progress opened") { !progressLog.matching("open").isEmpty && !(Mirror(reflecting: progressRenderer).children.first { $0.label == "busy" }!.value as! Bool) }
    let progContent = Mirror(reflecting: progressRenderer).children.first { $0.label == "content" }!.value as! MacPaneController
    expect(progContent.progressView.statusLabel.stringValue == "0 of 4 (0%)", "initial progress rendered in window")
    let advItem = progWindow.toolbar!.items.first { $0.itemIdentifier.rawValue == "gofastr.content.advance" }!
    _ = (advItem.target as AnyObject).perform(advItem.action!, with: advItem)
    awaitUI("progress reloaded to 1/4") { progContent.progressView.statusLabel.stringValue == "1 of 4 (25%)" }
    expect(progContent.progressView.indicator.doubleValue == 1, "progress bar updated in place to 1/4")
}
`
