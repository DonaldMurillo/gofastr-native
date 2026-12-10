package nativeui_test

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func sliderForm() nativeui.Screen {
	bounds := nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: -12, Max: 12}, Step: 3}
	fixedBounds := bounds
	return nativeui.Screen{Title: "Gain", Actions: []nativeui.Action{{ID: "save", Label: "Save", Commit: true}, {ID: "bulk", Label: "Preview"}},
		Form: &nativeui.Form{Fields: []nativeui.Field{
			{Key: "gain", Label: "Gain", Kind: "slider", Value: "0", Slider: &bounds},
			{Key: "fixed", Label: "Reference", Kind: "slider", Value: "0", Slider: &fixedBounds, Disabled: true},
		}, Draft: &nativeui.Draft{Key: "slider-draft"}}}
}

func TestSliderRangeAndDefinition(t *testing.T) {
	save := func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
	for _, tc := range []struct {
		bounds nativeui.SliderRange
		text   string
		want   int
	}{
		{*sliderForm().Form.Fields[0].Slider, "-12", -12},
		{*sliderForm().Form.Fields[0].Slider, "0", 0},
		{*sliderForm().Form.Fields[0].Slider, "12", 12},
		{nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: -32768, Max: 32767}, Step: 65535}, "-32768", -32768},
		{nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: -32768, Max: 32767}, Step: 65535}, "32767", 32767},
		{nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: 1, Max: 10}, Step: 3}, "4", 4},
	} {
		if got, err := tc.bounds.Parse(tc.text); err != nil || got != tc.want {
			t.Errorf("Parse(%q) = %d, %v. Want %d.", tc.text, got, err, tc.want)
		}
	}
	for _, tc := range []struct {
		name string
		edit func(*nativeui.Field)
	}{
		{"absent", func(f *nativeui.Field) { f.Slider = nil }},
		{"fractional bound", func(f *nativeui.Field) { f.Slider.Min = -12.5 }},
		{"infinity", func(f *nativeui.Field) { f.Slider.Max = math.Inf(1) }},
		{"NaN", func(f *nativeui.Field) { f.Slider.Max = math.NaN() }},
		{"equal bounds", func(f *nativeui.Field) { f.Slider.Min, f.Value = f.Slider.Max, "12" }},
		{"inverted bounds", func(f *nativeui.Field) { f.Slider.Min = 15 }},
		{"below minimum", func(f *nativeui.Field) { f.Slider.Min = -32769 }},
		{"above maximum", func(f *nativeui.Field) { f.Slider.Max = 32768 }},
		{"zero step", func(f *nativeui.Field) { f.Slider.Step = 0 }},
		{"negative step", func(f *nativeui.Field) { f.Slider.Step = -3 }},
		{"partial step", func(f *nativeui.Field) { f.Slider.Step, f.Value = 5, "-2" }},
		{"empty default", func(f *nativeui.Field) { f.Value, f.Disabled = "", true }},
		{"off-step default", func(f *nativeui.Field) { f.Value = "2" }},
		{"range on text", func(f *nativeui.Field) { f.Kind = "text" }},
		{"document title", func(f *nativeui.Field) { f.Style = "title" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				screen := sliderForm()
				tc.edit(&screen.Form.Fields[0])
				return screen, nil
			}, save, nil)
			if _, err := app.Render(t.Context(), "/items", nil); err == nil {
				t.Fatal("render accepted an invalid slider")
			}
		})
	}
	app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "List", List: &nativeui.List{Filters: sliderForm().Form.Fields[:1]}}, nil
	}, save, nil)
	if _, err := app.Render(t.Context(), "/items", nil); err == nil {
		t.Fatal("render accepted a slider filter")
	}
}

func TestSavedSliderValues(t *testing.T) {
	for _, tc := range []struct {
		name, field, value string
		valid              bool
	}{
		{"valid value", "gain", "3", true},
		{"off-step value", "gain", "2", false},
		{"out-of-range value", "gain", "15", false},
		{"changed disabled value", "fixed", "3", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return sliderForm(), nil
			}, func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Saved: &nativeui.SavedState{
					Route: "/items/1", Values: map[string]string{tc.field: tc.value},
				}}, nil
			}, nil)
			reply, err := app.Dispatch(t.Context(), "/items", "save", nil)
			if tc.valid {
				if err != nil || reply.Saved == nil || reply.Saved.Values[tc.field] != tc.value {
					t.Fatalf("valid slider save: %+v, %v", reply, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "invalid saved slider value for \""+tc.field+"\"") {
				t.Fatalf("saved slider %s=%q was not rejected: %+v, %v", tc.field, tc.value, reply, err)
			}
		})
	}
}

func TestSliderValidationAndCurrentDraft(t *testing.T) {
	var submitted []string
	step := 3
	app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		screen := sliderForm()
		screen.Form.Fields[0].Slider.Step = step
		screen.Requires = []nativeui.Requirement{{Capability: nativeui.CapabilitySlider, AllowFallback: true}}
		return screen, nil
	}, func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
		submitted = append(submitted, request.Values["gain"])
		return nativeui.Result{Saved: &nativeui.SavedState{Route: "/items"}}, nil
	}, nil)
	screen, err := app.Render(t.Context(), "/items", nil)
	if err != nil || !slices.Equal(screen.Requires, []nativeui.Requirement{{Capability: nativeui.CapabilitySlider}}) {
		t.Fatalf("slider requirements: %v, %v", screen.Requires, err)
	}
	wire, err := app.RenderJSON(t.Context(), "/items", "{}")
	if err != nil || !strings.Contains(wire, `"slider":{"min":-12,"max":12,"step":3}`) {
		t.Fatalf("slider wire definition: %s, %v", wire, err)
	}
	for _, value := range []string{"", "-15", "15", "2", "3.0", " 3", "+3", "-0", "03", "3e0"} {
		_, err := app.Dispatch(t.Context(), "/items", "bulk", map[string]string{"gain": value})
		assertComponentFailure(t, err, "gain")
	}
	_, err = app.Render(t.Context(), "/items", map[string]string{"gain": "1"})
	assertComponentFailure(t, err, "gain")
	_, err = app.Dispatch(t.Context(), "/items", "save", map[string]string{"fixed": "3"})
	assertComponentFailure(t, err, "fixed")

	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: drafts})
	if err != nil {
		t.Fatal(err)
	}
	send := func(command nativeui.Command) nativeui.Reply {
		command.Version = nativeui.ProtocolVersion
		return rt.Handle(t.Context(), command)
	}
	open := func(renderer string, support nativeui.Support) (string, nativeui.Reply) {
		t.Helper()
		caps := map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
			nativeui.CapabilityDrafts:     nativeui.SupportAvailable,
		}
		if support != "" {
			caps[nativeui.CapabilitySlider] = support
		}
		hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: caps}})
		if hello.Error != nil {
			t.Fatal(hello.Error)
		}
		return hello.Connection, send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/items"})
	}
	for _, support := range []nativeui.Support{"", nativeui.SupportFallback} {
		if _, refused := open("webview", support); refused.Error == nil || refused.Error.Code != "unsupported" || refused.Instance != "" {
			t.Fatalf("slider opened with %q support: %+v", support, refused)
		}
	}
	connection, opened := open("win32", nativeui.SupportAvailable)
	if opened.Error != nil || opened.Editor == nil {
		t.Fatalf("open: %+v", opened)
	}
	cmd := nativeui.Command{Kind: "checkpoint", Connection: connection, Instance: opened.Instance, Revision: 1, Values: map[string]string{"gain": "-9"}}
	if saved := send(cmd); saved.Error != nil || !saved.Editor.DraftStored || saved.Editor.Values["gain"] != "-9" {
		t.Fatalf("checkpoint: %+v", saved)
	}
	cmd.Revision, cmd.Values = 2, map[string]string{"gain": "2"}
	if refused := send(cmd); refused.Error == nil || refused.Error.Fields["gain"] == "" || refused.Editor.Values["gain"] != "-9" {
		t.Fatalf("off-step checkpoint changed the draft: %+v", refused)
	}
	cmd.Kind, cmd.Action, cmd.RequestID = "action", "save", "invalid"
	cmd.Values = map[string]string{"fixed": "12"}
	if refused := send(cmd); refused.Error == nil || refused.Error.Fields["fixed"] == "" || refused.Editor.Values["fixed"] != "0" {
		t.Fatalf("disabled action input changed the draft: %+v", refused)
	}
	cmd.Values, cmd.RequestID = map[string]string{"gain": ""}, "blank"
	if refused := send(cmd); refused.Error == nil || refused.Error.Fields["gain"] == "" || refused.Editor.Values["gain"] != "-9" || len(submitted) != 0 {
		t.Fatalf("invalid action input changed the draft: %+v, submitted %v", refused, submitted)
	}
	cmd.Kind, cmd.Values = "close", nil
	if closed := send(cmd); closed.Error != nil {
		t.Fatal(closed.Error)
	}
	connection, opened = open("gpu", nativeui.SupportAvailable)
	if opened.Error != nil || opened.Editor == nil || !opened.Editor.Restored || opened.Editor.Values["gain"] != "-9" {
		t.Fatalf("restored slider: %+v", opened)
	}
	cmd = nativeui.Command{Kind: "action", Action: "save", RequestID: "save", Instance: opened.Instance, Connection: connection}
	if reply := send(cmd); reply.Error != nil || !slices.Equal(submitted, []string{"-9"}) {
		t.Fatalf("save did not receive the current draft: %+v, submitted %v", reply, submitted)
	}
	cmd.Kind = "complete"
	if reply := send(cmd); reply.Error != nil || reply.Editor.Dirty || reply.Editor.Values["gain"] != "-9" {
		t.Fatalf("settled slider: %+v", reply)
	}
	cmd.Kind, cmd.Revision, cmd.Values = "checkpoint", 1, map[string]string{"gain": "9"}
	if reply := send(cmd); reply.Error != nil || !reply.Editor.DraftStored {
		t.Fatalf("new draft: %+v", reply)
	}
	cmd.Kind, cmd.Values = "close", nil
	if reply := send(cmd); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	step = 4
	connection, opened = open("win32", nativeui.SupportAvailable)
	if opened.Error != nil || opened.Editor == nil || !opened.Editor.Restored ||
		opened.Editor.Values["gain"] != "0" || opened.Editor.Baseline["gain"] != "0" || opened.Editor.Dirty {
		t.Fatalf("the new step left an unusable value or dirty draft: %+v", opened)
	}
	cmd = nativeui.Command{Kind: "checkpoint", Connection: connection, Instance: opened.Instance, Revision: 1}
	if reply := send(cmd); reply.Error != nil || reply.Editor == nil || reply.Editor.Dirty {
		t.Fatalf("checkpoint after restoring the sanitized slider: %+v", reply)
	}
	if draft, found, err := drafts.Load(t.Context(), "slider-draft"); err != nil || found {
		t.Fatalf("an invalid saved baseline kept the sanitized draft dirty: %+v, %v", draft, err)
	}
}
