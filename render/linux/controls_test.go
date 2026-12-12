package linux

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func startGallery(t *testing.T, wrap func(func(string) (string, error)) func(string) (string, error)) (*nativeframe.Controller, *recorder, string) {
	t.Helper()
	dir := t.TempDir()
	cmd := gallerynative.Command
	if wrap != nil {
		cmd = wrap(cmd)
	}
	app := nativeframe.App{
		Name:    "Gallery",
		ID:      "dev.example.gallery",
		Start:   gallerynative.Start,
		Stop:    gallerynative.Stop,
		Root:    gallerynative.Root,
		Command: cmd,
	}
	r := &recorder{}
	c := nativeframe.NewController(renderer, app, r, func(work func() func()) { work()() })
	c.Start(dir)
	t.Cleanup(func() { _ = c.Shutdown() })
	if !c.Started() || len(r.alerts) != 0 {
		t.Fatalf("gallery start failed: started=%v alerts=%v", c.Started(), r.alerts)
	}
	return c, r, dir
}

func openGalleryRow(t *testing.T, c *nativeframe.Controller, title string) view {
	t.Helper()
	root := mapFrame(c.Frame(false))
	if !root.Content.List {
		t.Fatalf("expected root list, got %+v", root.Content)
	}
	index := slices.IndexFunc(root.Content.Rows, func(r row) bool { return r.Title == title })
	if index < 0 {
		t.Fatalf("gallery row %q not found in %+v", title, titles(root.Content.Rows))
	}
	c.OpenRow(root.Content.Level, index)
	return mapFrame(c.Frame(false))
}

func TestNumberInputPurposeMapping(t *testing.T) {
	cases := []struct {
		name string
		r    *nativeui.NumberRange
		want int32
	}{
		{name: "nil range defaults to number", r: nil, want: inputPurposeNumber},
		{name: "signed integer", r: &nativeui.NumberRange{Min: -10, Max: 10}, want: inputPurposeNumber},
		{name: "signed decimal", r: &nativeui.NumberRange{Min: -10.5, Max: 10.5}, want: inputPurposeNumber},
		{name: "unsigned decimal max", r: &nativeui.NumberRange{Min: 0, Max: 1.5}, want: inputPurposeNumber},
		{name: "unsigned decimal min", r: &nativeui.NumberRange{Min: 0.25, Max: 10}, want: inputPurposeNumber},
		{name: "unsigned integral bounds", r: &nativeui.NumberRange{Min: 0, Max: 100}, want: inputPurposeNumber},
		{name: "positive integral bounds", r: &nativeui.NumberRange{Min: 1, Max: 999}, want: inputPurposeNumber},
		{name: "zero only", r: &nativeui.NumberRange{Min: 0, Max: 0}, want: inputPurposeDigits},
		{name: "inverted range falls back to number", r: &nativeui.NumberRange{Min: 5, Max: 1}, want: inputPurposeNumber},
		{name: "nan falls back to number", r: &nativeui.NumberRange{Min: math.NaN(), Max: 5}, want: inputPurposeNumber},
		{name: "inf falls back to number", r: &nativeui.NumberRange{Min: 0, Max: math.Inf(1)}, want: inputPurposeNumber},
	}
	for _, tc := range cases {
		if got := numberInputPurpose(tc.r); got != tc.want {
			t.Errorf("%s: numberInputPurpose(%+v) = %d, want %d", tc.name, tc.r, got, tc.want)
		}
	}
}

func TestNumberFieldAcceptsFractionWithinIntegralBounds(t *testing.T) {
	bounds := nativeui.NumberRange{Min: 0, Max: 1}
	if value, present, err := bounds.Parse("0.5"); err != nil || !present || value != 0.5 {
		t.Fatalf("Parse(0.5) = %v, %t, %v", value, present, err)
	}
	if got := numberInputPurpose(&bounds); got != inputPurposeNumber {
		t.Errorf("input purpose = %d, want decimal-capable purpose %d", got, inputPurposeNumber)
	}
}

func TestNumberFieldGalleryAndValidation(t *testing.T) {
	c, r, _ := startGallery(t, nil)
	v := openGalleryRow(t, c, "Number field")
	if v.Content.Route != "/gallery/number" || v.Content.Form == nil {
		t.Fatalf("number screen did not open: %+v", v.Content)
	}
	offset := fieldOf(v.Content.Form, "offset")
	ref := fieldOf(v.Content.Form, "reference")
	if offset.Kind != "number" || offset.Number == nil || numberInputPurpose(offset.Number) != inputPurposeNumber {
		t.Fatalf("offset field: %+v", offset)
	}
	if ref.Kind != "number" || !ref.Disabled || ref.Number == nil || numberInputPurpose(ref.Number) != inputPurposeDigits {
		t.Fatalf("reference field: %+v", ref)
	}
	if key := v.Content.Form.focusField(); key != "offset" {
		t.Errorf("initial focus = %q, want offset", key)
	}

	// Partial edit preserves shape and version, and checkpoints into draft.
	before := v.Content
	c.Edit(before.Level, "offset", "-1.")
	after := mapFrame(c.Frame(false)).Content
	if !sameShape(after, before) || after.Form.Version != before.Form.Version {
		t.Fatalf("typing changed shape or version: before=%+v after=%+v", before.Form, after.Form)
	}
	if got := valueOf(after.Form, "offset"); got != "-1." {
		t.Fatalf("offset value = %q, want -1.", got)
	}
	r.flush()

	// Invalid partial number fails validation with inline error and keeps draft text.
	c.Action(after.Level, "save")
	invalid := mapFrame(c.Frame(false)).Content
	if fl := fieldOf(invalid.Form, "offset"); fl.Error == "" || fl.Value != "-1." {
		t.Fatalf("expected inline validation error for partial number: %+v", fl)
	}
	if !sameShape(invalid, before) {
		t.Error("validation error changed form shape")
	}

	// Out-of-range number fails validation with inline range error.
	c.Edit(after.Level, "offset", "11")
	c.Action(after.Level, "save")
	outOfRange := mapFrame(c.Frame(false)).Content
	if fl := fieldOf(outOfRange.Form, "offset"); !strings.Contains(fl.Error, "-10.5") || !strings.Contains(fl.Error, "10.5") {
		t.Fatalf("expected range error, got %+v", fl)
	}

	// Disabled field ignores edits.
	c.Edit(after.Level, "reference", "5")
	if got := valueOf(mapFrame(c.Frame(false)).Content.Form, "reference"); got != "0" {
		t.Fatalf("disabled number field changed to %q", got)
	}

	// Valid signed decimal saves cleanly and persists on reopen.
	c.Edit(after.Level, "offset", "-2.5")
	c.Action(after.Level, "save")
	saved := mapFrame(c.Frame(false))
	if fl := fieldOf(saved.Content.Form, "offset"); fl.Error != "" || fl.Value != "-2.5" {
		t.Fatalf("after save: %+v", fl)
	}
	c.Back()
	reopened := openGalleryRow(t, c, "Number field")
	if got := valueOf(reopened.Content.Form, "offset"); got != "-2.5" {
		t.Fatalf("reopened offset = %q, want -2.5", got)
	}
}

func TestSecureFieldStateMachine(t *testing.T) {
	st := newSecureFieldState(field{Key: "token", Label: "API token", Kind: nativeui.FieldSecureText})
	if st.visible() || !st.canToggle() || st.toggleLabel() != "Show API token" || st.toggleIcon() != iconViewReveal {
		t.Fatalf("initial secure state: %+v label=%q icon=%q", st, st.toggleLabel(), st.toggleIcon())
	}
	if !st.toggle() || !st.visible() || st.toggleLabel() != "Hide API token" || st.toggleIcon() != iconViewConceal {
		t.Fatalf("after toggle on: %+v label=%q icon=%q", st, st.toggleLabel(), st.toggleIcon())
	}
	if st.toggle() || st.visible() {
		t.Fatalf("after toggle off: %+v", st)
	}

	for name, reset := range map[string]func(*secureFieldState) bool{
		"navigate":        (*secureFieldState).onNavigate,
		"window-hide":     (*secureFieldState).onWindowHide,
		"accepted-action": (*secureFieldState).onAcceptedAction,
		"reset":           (*secureFieldState).onReset,
	} {
		st.toggle()
		if !st.visible() {
			t.Fatalf("%s: failed to reveal", name)
		}
		if !reset(&st) || st.visible() {
			t.Errorf("%s: did not re-mask: %+v", name, st)
		}
		if reset(&st) {
			t.Errorf("%s: second call reported change while already masked", name)
		}
	}

	// Disabled and read-only secure fields cannot reveal.
	for _, spec := range []field{
		{Key: "d", Label: "Disabled", Kind: nativeui.FieldSecureText, Disabled: true},
		{Key: "r", Label: "Read-only", Kind: nativeui.FieldSecureText, ReadOnly: true},
	} {
		locked := newSecureFieldState(spec)
		if locked.canToggle() || locked.toggle() || locked.visible() {
			t.Errorf("locked field %q allowed reveal: %+v", spec.Key, locked)
		}
	}

	unnamed := newSecureFieldState(field{Key: "s", Kind: nativeui.FieldSecureText})
	if unnamed.toggleLabel() != "Show value" {
		t.Errorf("unnamed masked label = %q", unnamed.toggleLabel())
	}
	unnamed.toggle()
	if unnamed.toggleLabel() != "Hide value" {
		t.Errorf("unnamed revealed label = %q", unnamed.toggleLabel())
	}
}

func TestSecureTextFieldGalleryVolatileOnly(t *testing.T) {
	const secret = "blue kite"
	var commands []nativeui.Command
	c, r, dir := startGallery(t, func(next func(string) (string, error)) func(string) (string, error) {
		return func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				t.Fatalf("decode command: %v", err)
			}
			commands = append(commands, cmd)
			return next(payload)
		}
	})

	v := openGalleryRow(t, c, "Secure text field")
	if v.Content.Route != "/gallery/secure-text" || v.Content.Form == nil {
		t.Fatalf("secure-text screen did not open: %+v", v.Content)
	}
	if key := v.Content.Form.focusField(); key != "sample" {
		t.Errorf("initial focus = %q, want sample", key)
	}
	sample := fieldOf(v.Content.Form, "sample")
	if sample.Kind != nativeui.FieldSecureText || sample.Value != "" || !sample.Required {
		t.Fatalf("initial sample field: %+v", sample)
	}

	// Empty submit shows required inline error.
	c.Action(v.Content.Level, "submit")
	emptySubmit := mapFrame(c.Frame(false))
	if fl := fieldOf(emptySubmit.Content.Form, "sample"); fl.Error != "Required." {
		t.Fatalf("empty submit error = %+v", fl)
	}

	// Type secret and ordinary note, then checkpoint and leave keeping draft.
	before := emptySubmit.Content
	c.Edit(before.Level, "sample", secret)
	c.Edit(before.Level, "note", "draft note")
	edited := mapFrame(c.Frame(false)).Content
	if !sameShape(edited, before) || edited.Form.Version != before.Form.Version {
		t.Fatal("editing secure field changed form shape or version")
	}
	if valueOf(edited.Form, "sample") != secret {
		t.Fatal("frame did not reflect volatile secure value for active widget")
	}
	if state, ok := c.State(before.Level); !ok || state.Values["sample"] != "" {
		t.Fatalf("controller ScreenState exposed secure input in draft values: %+v", state)
	}
	r.flush() // checkpoint fires

	// Leave with keep draft; reopen must restore note only and leave secure field empty.
	r.keep = "keep"
	c.Back()
	if r.asked != 1 || c.Depth() != 1 {
		t.Fatalf("expected leave prompt and return to list: asked=%d depth=%d", r.asked, c.Depth())
	}

	// Scan entire data directory on disk: secret must NEVER appear in draft storage.
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if strings.Contains(string(data), secret) {
			t.Errorf("secret leaked into persisted file %s", filepath.Base(path))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	reopened := openGalleryRow(t, c, "Secure text field")
	if valueOf(reopened.Content.Form, "sample") != "" || valueOf(reopened.Content.Form, "note") != "draft note" {
		t.Fatalf("reopened values: sample=%q note=%q", valueOf(reopened.Content.Form, "sample"), valueOf(reopened.Content.Form, "note"))
	}

	// Explicit submit delivers secret, succeeds, bumps version, and clears the field.
	versionBefore := reopened.Content.Form.Version
	c.Edit(reopened.Content.Level, "sample", secret)
	c.Action(reopened.Content.Level, "submit")
	afterSubmit := mapFrame(c.Frame(false))
	if afterSubmit.Status != "Sample received." {
		t.Fatalf("status after submit = %q, want Sample received.", afterSubmit.Status)
	}
	if afterSubmit.Content.Form.Version == versionBefore || valueOf(afterSubmit.Content.Form, "sample") != "" {
		t.Fatalf("accepted action did not reset secure field: version %d->%d value=%q",
			versionBefore, afterSubmit.Content.Form.Version, valueOf(afterSubmit.Content.Form, "sample"))
	}

	// Verify protocol commands: secret only appeared in explicit action submit.
	var sawCheckpoint, sawSubmit bool
	for _, cmd := range commands {
		val, present := cmd.Values["sample"]
		switch {
		case cmd.Kind == "checkpoint":
			sawCheckpoint = true
			if present {
				t.Error("checkpoint transmitted secure text value")
			}
		case cmd.Kind == "action" && cmd.Action == "submit" && val == secret:
			sawSubmit = true
		case cmd.Kind == "action":
			// Initial empty submit has no secret.
		default:
			if present {
				t.Errorf("command %s transmitted secure text value", cmd.Kind)
			}
		}
	}
	if !sawCheckpoint || !sawSubmit {
		t.Fatalf("expected both checkpoint and explicit submit: checkpoint=%v submit=%v", sawCheckpoint, sawSubmit)
	}
}

func TestSliderSnappingFormattingAndGating(t *testing.T) {
	gain := sliderSpecFromRange(nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: -12, Max: 12}, Step: 3})
	if gain.digits() != 0 {
		t.Fatalf("integer slider digits = %d, want 0", gain.digits())
	}
	intCases := []struct {
		raw      float64
		wantVal  float64
		wantText string
	}{
		{-100, -12, "-12"},
		{-12, -12, "-12"},
		{-10.5, -9, "-9"}, // tie rounds toward Max
		{-5, -6, "-6"},
		{-1.5, 0, "0"}, // tie rounds toward Max, never "-0"
		{-0.0, 0, "0"},
		{1.5, 3, "3"},
		{8, 9, "9"},
		{12, 12, "12"},
		{999, 12, "12"},
		{math.NaN(), -12, "-12"},
	}
	for _, tc := range intCases {
		val, text := gain.snap(tc.raw)
		if val != tc.wantVal || text != tc.wantText {
			t.Errorf("gain.snap(%v) = (%v, %q), want (%v, %q)", tc.raw, val, text, tc.wantVal, tc.wantText)
		}
	}

	// Extreme int16 bounds.
	extreme := sliderSpecFromRange(nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: -32768, Max: 32767}, Step: 1})
	if val, text := extreme.snap(-40000); val != -32768 || text != "-32768" {
		t.Errorf("extreme min = (%v, %q)", val, text)
	}
	if val, text := extreme.snap(40000); val != 32767 || text != "32767" {
		t.Errorf("extreme max = (%v, %q)", val, text)
	}

	// Decimal step slider (portable snapping/formatting without float drift).
	dec := sliderSpec{Min: -1.0, Max: 1.0, Step: 0.25}
	if dec.digits() != 2 {
		t.Fatalf("decimal slider digits = %d, want 2", dec.digits())
	}
	decCases := []struct {
		raw      float64
		wantVal  float64
		wantText string
	}{
		{-2.0, -1.0, "-1.00"},
		{-0.125, 0.0, "0.00"}, // tie rounds toward Max without "-0.00"
		{0.3, 0.25, "0.25"},
		{0.375, 0.5, "0.50"},
		{1.5, 1.0, "1.00"},
	}
	for _, tc := range decCases {
		val, text := dec.snap(tc.raw)
		if val != tc.wantVal || text != tc.wantText {
			t.Errorf("dec.snap(%v) = (%v, %q), want (%v, %q)", tc.raw, val, text, tc.wantVal, tc.wantText)
		}
	}

	if val, text := gain.parseOrSnap("bad"); val != -12 || text != "-12" {
		t.Errorf("parseOrSnap invalid = (%v, %q)", val, text)
	}
	if val, text := gain.parseOrSnap("8"); val != 9 || text != "9" {
		t.Errorf("parseOrSnap off-step = (%v, %q)", val, text)
	}

	// Gating truth table: editable ONLY when not disabled, not busy, not modal.
	for _, disabled := range []bool{false, true} {
		for _, busy := range []bool{false, true} {
			for _, modal := range []bool{false, true} {
				want := !disabled && !busy && !modal
				if got := sliderCanEdit(disabled, busy, modal); got != want {
					t.Errorf("sliderCanEdit(%v,%v,%v) = %v, want %v", disabled, busy, modal, got, want)
				}
			}
		}
	}
}

func TestSliderGalleryAndDraft(t *testing.T) {
	c, r, _ := startGallery(t, nil)
	v := openGalleryRow(t, c, "Slider")
	if v.Content.Route != "/gallery/slider" || v.Content.Form == nil {
		t.Fatalf("slider screen did not open: %+v", v.Content)
	}
	gain := fieldOf(v.Content.Form, "gain")
	ref := fieldOf(v.Content.Form, "reference")
	if gain.Kind != "slider" || gain.Slider == nil || gain.Slider.Min != -12 || gain.Slider.Max != 12 || gain.Slider.Step != 3 || gain.Value != "0" {
		t.Fatalf("gain field: %+v", gain)
	}
	if ref.Kind != "slider" || !ref.Disabled || ref.Value != "0" {
		t.Fatalf("reference field: %+v", ref)
	}

	before := v.Content
	// Invalid off-step, non-canonical, and disabled edits are ignored.
	c.Edit(before.Level, "gain", "4")
	c.Edit(before.Level, "gain", "3.0")
	c.Edit(before.Level, "reference", "9")
	if got := mapFrame(c.Frame(false)).Content.Form; valueOf(got, "gain") != "0" || valueOf(got, "reference") != "0" {
		t.Fatalf("rejected slider edits mutated state: %+v", got)
	}

	// Valid snapped wire value updates live buffer, keeps shape/version, and restores from draft.
	_, snapped := gain.Slider.snap(8) // -> "9"
	c.Edit(before.Level, "gain", snapped)
	edited := mapFrame(c.Frame(false)).Content
	if !sameShape(edited, before) || edited.Form.Version != before.Form.Version || valueOf(edited.Form, "gain") != "9" {
		t.Fatalf("slider edit: %+v", edited.Form)
	}
	r.flush()
	r.keep = "keep"
	c.Back()
	reopened := openGalleryRow(t, c, "Slider")
	if valueOf(reopened.Content.Form, "gain") != "9" {
		t.Fatalf("restored slider draft = %q, want 9", valueOf(reopened.Content.Form, "gain"))
	}

	// Save canonical max value and verify persistence.
	c.Edit(reopened.Content.Level, "gain", "12")
	c.Action(reopened.Content.Level, "save")
	c.Back()
	final := openGalleryRow(t, c, "Slider")
	if valueOf(final.Content.Form, "gain") != "12" || valueOf(final.Content.Form, "reference") != "0" {
		t.Fatalf("persisted slider values: %+v", final.Content.Form.Fields)
	}
}

func TestProgressMappingClampingAndGallery(t *testing.T) {
	if got := mapProgress(nil); got != nil {
		t.Fatalf("mapProgress(nil) = %+v, want nil", got)
	}
	cases := []struct {
		name string
		in   nativeui.Progress
		want progressView
	}{
		{name: "zero", in: nativeui.Progress{Label: "Copying", Value: 0, Max: 4}, want: progressView{Label: "Copying", Fraction: 0}},
		{name: "half", in: nativeui.Progress{Label: "Copying", Value: 2, Max: 4}, want: progressView{Label: "Copying", Fraction: 0.5}},
		{name: "full", in: nativeui.Progress{Label: "Copying", Value: 4, Max: 4}, want: progressView{Label: "Copying", Fraction: 1}},
		{name: "clamp below zero", in: nativeui.Progress{Label: "Copying", Value: -3, Max: 4}, want: progressView{Label: "Copying", Fraction: 0}},
		{name: "clamp above max", in: nativeui.Progress{Label: "Copying", Value: 9, Max: 4}, want: progressView{Label: "Copying", Fraction: 1}},
		{name: "indeterminate zero max", in: nativeui.Progress{Label: "Working", Value: 0, Max: 0}, want: progressView{Label: "Working", Indeterminate: true}},
		{name: "indeterminate negative max", in: nativeui.Progress{Label: "Working", Value: 5, Max: -1}, want: progressView{Label: "Working", Indeterminate: true}},
	}
	for _, tc := range cases {
		got := mapProgress(&tc.in)
		if got == nil || *got != tc.want {
			t.Errorf("%s: mapProgress(%+v) = %+v, want %+v", tc.name, tc.in, got, tc.want)
		}
	}

	// Updating progress value/label/mode keeps shape; clearing/appearing changes shape.
	a := content{Key: "1", Route: "/p", Progress: &progressView{Label: "Step 1", Fraction: 0.25}}
	b := content{Key: "1", Route: "/p", Progress: &progressView{Label: "Step 2", Indeterminate: true}}
	cleared := content{Key: "1", Route: "/p", Progress: nil}
	if !sameShape(a, b) {
		t.Error("updating progress value/mode changed pane shape")
	}
	if sameShape(a, cleared) {
		t.Error("clearing progress kept pane shape")
	}

	// Gallery /gallery/progress end-to-end.
	c, _, _ := startGallery(t, nil)
	v := openGalleryRow(t, c, "Progress indicator")
	if v.Content.Route != "/gallery/progress" || v.Content.Progress == nil {
		t.Fatalf("progress screen did not open: %+v", v.Content)
	}
	initial := v.Content
	if initial.Progress.Label != "Files copied" || initial.Progress.Fraction != 0 || initial.Progress.Indeterminate {
		t.Fatalf("initial progress: %+v", initial.Progress)
	}
	for _, want := range []float64{0.25, 0.5, 0.75, 1.0, 0.0} {
		c.Action(initial.Level, "advance")
		next := mapFrame(c.Frame(false)).Content
		if next.Key != initial.Key || !sameShape(next, initial) {
			t.Fatalf("advancing progress rebuilt pane: %+v -> %+v", initial, next)
		}
		if next.Progress == nil || next.Progress.Fraction != want || next.Progress.Indeterminate {
			t.Fatalf("progress after advance = %+v, want fraction %v", next.Progress, want)
		}
	}
	c.Back()
	if back := mapFrame(c.Frame(false)).Content; back.Progress != nil {
		t.Fatalf("progress did not clear after leaving screen: %+v", back.Progress)
	}
}

func TestGTKLegacyHelloDowngrade(t *testing.T) {
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Legacy Home", Text: "Compatible"}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := maps.Clone(renderer.Capabilities)
	rejected := map[nativeui.Capability]bool{
		nativeui.CapabilityNumberField:     true,
		nativeui.CapabilitySecureTextField: true,
		nativeui.CapabilitySlider:          true,
		nativeui.CapabilityProgress:        true,
	}
	bound := nativeframe.App{
		Name:  "LegacyGTK",
		ID:    "dev.example.legacygtk",
		Start: func(string) error { return nil },
		Stop:  func() error { return nil },
		Root:  func() string { return "/" },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			if cmd.Kind == "hello" && cmd.Hello != nil {
				for capName := range rejected {
					if _, ok := cmd.Hello.Capabilities[capName]; ok {
						reply := nativeui.Reply{
							Version: nativeui.ProtocolVersion,
							Error:   &nativeui.ActionError{Code: "protocol", Message: fmt.Sprintf("nativeui: invalid capability %q", capName)},
						}
						encoded, _ := json.Marshal(reply)
						return string(encoded), nil
					}
				}
			}
			return rt.CommandJSON(context.Background(), payload)
		},
	}
	r := &recorder{}
	c := nativeframe.NewController(renderer, bound, r, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	if !c.Started() || len(r.alerts) != 0 {
		t.Fatalf("GTK legacy hello downgrade failed: started=%v alerts=%v", c.Started(), r.alerts)
	}
	if v := mapFrame(c.Frame(false)); v.Title != "Legacy Home" || v.Content.Text != "Compatible" {
		t.Fatalf("unexpected screen after downgrade: %+v", v)
	}
	if !maps.Equal(renderer.Capabilities, snapshot) {
		t.Fatal("package-level GTK renderer capabilities were mutated by downgrade")
	}
}

func TestCustomFormReadOnlyAndFocusGuards(t *testing.T) {
	app, err := nativeui.New("/",
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title:    "Custom Controls",
					Progress: &nativeui.Progress{Label: "Syncing", Value: 2, Max: 5},
					Actions:  []nativeui.Action{{ID: "apply", Label: "Apply", Primary: true}},
					Form: &nativeui.Form{Fields: []nativeui.Field{
						{Key: "ro_secret", Label: "Locked token", Kind: nativeui.FieldSecureText, ReadOnly: true},
						{Key: "dis_secret", Label: "Disabled token", Kind: nativeui.FieldSecureText, Disabled: true},
						{Key: "count", Label: "Count", Kind: "number", Value: "", Number: &nativeui.NumberRange{Min: 0, Max: 100}},
						{Key: "dis_num", Label: "Fixed count", Kind: "number", Value: "5", Disabled: true, Number: &nativeui.NumberRange{Min: 0, Max: 10}},
						{Key: "level", Label: "Level", Kind: "slider", Value: "10", Slider: &nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: 0, Max: 20}, Step: 5}},
					}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"apply": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Announcement: "Applied " + req.Values["count"] + "/" + req.Values["level"]}, nil
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	bound := nativeframe.App{
		Name:    "Custom",
		ID:      "dev.example.custom",
		Start:   func(string) error { return nil },
		Stop:    func() error { return nil },
		Root:    func() string { return "/" },
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	r := &recorder{}
	c := nativeframe.NewController(renderer, bound, r, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	if !c.Started() || len(r.alerts) != 0 {
		t.Fatalf("custom start failed: alerts=%v", r.alerts)
	}
	v := mapFrame(c.Frame(false))
	if v.Content.Progress == nil || v.Content.Progress.Label != "Syncing" || v.Content.Progress.Fraction != 0.4 {
		t.Fatalf("progress = %+v", v.Content.Progress)
	}
	// Focus skips read-only empty secure field to focus editable empty number field.
	if key := v.Content.Form.focusField(); key != "count" {
		t.Errorf("focus = %q, want count", key)
	}
	count := fieldOf(v.Content.Form, "count")
	if numberInputPurpose(count.Number) != inputPurposeNumber {
		t.Errorf("number field purpose with integral bounds = %d, want %d", numberInputPurpose(count.Number), inputPurposeNumber)
	}
	// Read-only and disabled fields ignore edits.
	c.Edit(0, "ro_secret", "nope")
	c.Edit(0, "dis_secret", "nope")
	c.Edit(0, "dis_num", "9")
	c.Edit(0, "count", "42")
	c.Edit(0, "level", "15")
	after := mapFrame(c.Frame(false)).Content.Form
	if valueOf(after, "ro_secret") != "" || valueOf(after, "dis_secret") != "" || valueOf(after, "dis_num") != "5" || valueOf(after, "count") != "42" || valueOf(after, "level") != "15" {
		t.Fatalf("after edits: %+v", after.Fields)
	}
	if !fieldOf(after, "ro_secret").ReadOnly || !fieldOf(after, "dis_secret").Disabled || !fieldOf(after, "dis_num").Disabled {
		t.Fatalf("expected read-only/disabled flags preserved: %+v", after.Fields)
	}
	c.Action(0, "apply")
	if got := mapFrame(c.Frame(false)).Status; got != "Applied 42/15" {
		t.Fatalf("action status = %q, want Applied 42/15", got)
	}
}
