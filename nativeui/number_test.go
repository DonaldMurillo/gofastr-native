package nativeui_test

import (
	"context"
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestNumberRangeParse(t *testing.T) {
	r := nativeui.NumberRange{Min: -10.5, Max: 5.25}
	for _, tc := range []struct {
		text string
		want float64
	}{{"", 0}, {"0", 0}, {"-0.0", 0}, {"-10.5", -10.5}, {"5.25", 5.25}, {"-01.50", -1.5}} {
		if got, present, err := r.Parse(tc.text); err != nil || present != (tc.text != "") || got != tc.want {
			t.Errorf("Parse(%q) = %v, %t, %v", tc.text, got, present, err)
		}
	}
	for _, value := range []string{"-10.51", "5.251", "-", "1.", ".5", "0,5", "+1", " 1", "1\n", "١", "1e0", "0x1p0", "1_0", "NaN", "+Inf", strings.Repeat("0", 513)} {
		if _, present, err := r.Parse(value); err == nil || present {
			t.Errorf("accepted %q", value)
		}
	}
	wide := nativeui.NumberRange{Min: -math.MaxFloat64, Max: math.MaxFloat64}
	for _, value := range []string{strings.Repeat("9", 310), "0." + strings.Repeat("0", 400) + "1"} {
		if _, _, err := wide.Parse(value); err == nil {
			t.Error("accepted overflow or underflow")
		}
	}
	if got, present, err := (nativeui.NumberRange{}).Parse("0"); err != nil || !present || got != 0 {
		t.Errorf("zero-only range rejected zero: %v, %t, %v", got, present, err)
	}
}

func numberForm() nativeui.Screen {
	r := &nativeui.NumberRange{Min: -10.5, Max: 5.25}
	return nativeui.Screen{Title: "Adjustments", Actions: []nativeui.Action{{ID: "save", Label: "Save", Commit: true}},
		Form: &nativeui.Form{Fields: []nativeui.Field{
			{Key: "offset", Label: "Offset", Kind: "number", Number: r},
			{Key: "scale", Label: "Scale", Kind: "number", Number: r, Required: true},
			{Key: "fixed", Label: "Reference", Kind: "number", Number: r, Disabled: true, Value: "0"},
			{Key: "notes", Label: "Notes", Kind: "text", Value: "Baseline"},
		}, Draft: &nativeui.Draft{Key: "adjustments"}}}
}

func newDraftRuntime(t *testing.T, app *nativeui.App) (*nativeui.Runtime, func(nativeui.Command) nativeui.Reply) {
	t.Helper()
	store, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: store})
	if err != nil {
		t.Fatal(err)
	}
	return rt, func(cmd nativeui.Command) nativeui.Reply {
		t.Helper()
		cmd.Version = nativeui.ProtocolVersion
		reply := rt.Handle(t.Context(), cmd)
		if reply.Error != nil {
			t.Fatalf("%s: %v", cmd.Kind, reply.Error)
		}
		return reply
	}
}

func TestNumberFieldDefinitionAndDispatch(t *testing.T) {
	render := func(context.Context, nativeui.Request) (nativeui.Screen, error) { return numberForm(), nil }
	var submitted map[string]string
	save := func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
		submitted = request.Values
		return nativeui.Result{Saved: &nativeui.SavedState{Route: "/items"}}, nil
	}
	app := componentApp(t, render, save, nil)
	encoded, err := app.RenderJSON(t.Context(), "/items", "{}")
	var response nativeui.Response
	if err != nil || json.Unmarshal([]byte(encoded), &response) != nil || response.Screen == nil {
		t.Fatalf("render: %v %s", err, encoded)
	}
	screen := response.Screen
	if !slices.Equal(screen.Requires, []nativeui.Requirement{{Capability: nativeui.CapabilityNumberField}}) ||
		screen.Form.Fields[0].Number == nil || *screen.Form.Fields[0].Number != (nativeui.NumberRange{Min: -10.5, Max: 5.25}) ||
		!maps.Equal(screen.Values, map[string]string{"offset": "", "scale": "", "fixed": "0", "notes": "Baseline"}) {
		t.Fatalf("numeric wire definition: %s", encoded)
	}
	for _, input := range []struct{ key, text string }{{"offset", "5.26"}, {"offset", "-"}, {"scale", ""}, {"fixed", "0.0"}} {
		values := map[string]string{"scale": "-10.5", input.key: input.text}
		_, err := app.Dispatch(t.Context(), "/items", "save", values)
		assertComponentFailure(t, err, input.key)
	}
	if submitted != nil {
		t.Fatal("invalid input reached the save handler")
	}
	for _, value := range []string{"", "0", "-01.50"} {
		reply, err := app.Dispatch(t.Context(), "/items", "save", map[string]string{"offset": value, "scale": "5.25", "extra": "kept"})
		want := map[string]string{"offset": value, "scale": "5.25", "fixed": "0", "notes": "Baseline"}
		if err != nil || submitted["extra"] != "kept" || reply.Saved == nil || !maps.Equal(reply.Saved.Values, want) {
			t.Fatalf("save changed raw values: input %q, %v, %v, %v", value, submitted, reply.Saved, err)
		}
	}
	for _, tc := range []struct {
		name string
		edit func(*nativeui.Field)
	}{
		{"missing bounds", func(f *nativeui.Field) { f.Number = nil }},
		{"infinite bounds", func(f *nativeui.Field) { f.Number.Max = math.Inf(1) }},
		{"NaN bounds", func(f *nativeui.Field) { f.Number.Min = math.NaN() }},
		{"inverted bounds", func(f *nativeui.Field) { f.Number = &nativeui.NumberRange{Min: 1, Max: -1} }},
		{"invalid default", func(f *nativeui.Field) { f.Value = "10" }},
		{"select options", func(f *nativeui.Field) { f.Options = []nativeui.Option{{Value: "zero", Label: "Zero"}} }},
		{"bounds on text", func(f *nativeui.Field) { f.Kind = "text" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				s := numberForm()
				tc.edit(&s.Form.Fields[0])
				return s, nil
			}, save, nil)
			if _, err := app.Render(t.Context(), "/items", nil); err == nil {
				t.Fatal("render accepted invalid field definition")
			}
		})
	}
	app = componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Numbers", List: &nativeui.List{Filters: numberForm().Form.Fields[:1]}}, nil
	}, save, nil)
	if _, err := app.Render(t.Context(), "/items", nil); err == nil {
		t.Fatal("render accepted a number as a collection filter")
	}
}

func TestNumberFieldRuntimeDraftAndNegotiation(t *testing.T) {
	var calls int
	app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		s := numberForm()
		s.Requires = []nativeui.Requirement{{Capability: nativeui.CapabilityNumberField, AllowFallback: true}}
		return s, nil
	}, func(context.Context, nativeui.Request) (nativeui.Result, error) {
		calls++
		return nativeui.Result{Saved: &nativeui.SavedState{Route: "/items"}}, nil
	}, nil)
	rt, _ := newDraftRuntime(t, app)
	send := func(cmd nativeui.Command) nativeui.Reply {
		cmd.Version = nativeui.ProtocolVersion
		return rt.Handle(t.Context(), cmd)
	}
	open := func(renderer string, support nativeui.Support) nativeui.Reply {
		t.Helper()
		caps := map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityDrafts: nativeui.SupportAvailable}
		if support != "" {
			caps[nativeui.CapabilityNumberField] = support
		}
		hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: caps}})
		if hello.Error != nil {
			t.Fatal(hello.Error)
		}
		r := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/items"})
		r.Connection = hello.Connection
		return r
	}
	for _, support := range []nativeui.Support{"", nativeui.SupportFallback} {
		if r := open("webview", support); r.Error == nil || r.Error.Code != "unsupported" || r.Instance != "" {
			t.Fatalf("unsupported renderer mounted numeric form: %+v", r)
		}
	}
	first := open("win32", nativeui.SupportAvailable)
	if first.Error != nil || first.Editor == nil {
		t.Fatalf("open: %+v", first)
	}
	cmd := nativeui.Command{Kind: "action", Connection: first.Connection, Instance: first.Instance, Action: "save", RequestID: "partial", Revision: 1, Values: map[string]string{"offset": "-1.", "scale": "0"}}
	if r := send(cmd); r.Error == nil || r.Error.Fields["offset"] == "" || calls != 0 || r.Editor.Values["offset"] != "-1." || !r.Editor.DraftStored {
		t.Fatalf("invalid submit did not keep correction text: %+v", r)
	}
	cmd.Kind, cmd.Revision, cmd.Values = "checkpoint", 2, map[string]string{"fixed": "1"}
	if r := send(cmd); r.Error == nil || r.Error.Fields["fixed"] == "" || r.Editor.Values["fixed"] != "0" {
		t.Fatalf("disabled field changed: %+v", r)
	}
	cmd.Kind, cmd.Values = "close", nil
	if r := send(cmd); r.Error != nil {
		t.Fatalf("close: %+v", r)
	}
	cmd.Kind, cmd.Values = "checkpoint", map[string]string{"offset": "0"}
	if r := send(cmd); r.Error == nil || r.Error.Code != "expired" {
		t.Fatalf("closed editor accepted a change: %+v", r)
	}
	restored := open("gpu", nativeui.SupportAvailable)
	if restored.Error != nil || restored.Editor == nil || !restored.Editor.Restored || !maps.Equal(restored.Editor.Values, map[string]string{"offset": "-1.", "scale": "0", "fixed": "0", "notes": "Baseline"}) {
		t.Fatalf("restore changed the draft: %+v", restored)
	}
	cmd = nativeui.Command{Kind: "action", Connection: restored.Connection, Instance: restored.Instance, Action: "save", RequestID: "complete", Revision: 1, Values: map[string]string{"offset": "-1.50"}}
	if r := send(cmd); r.Error != nil || calls != 1 {
		t.Fatalf("save after correction: %+v", r)
	}
	cmd.Kind, cmd.Values = "complete", nil
	if r := send(cmd); r.Error != nil || r.Editor == nil || r.Editor.Dirty || !maps.Equal(r.Editor.Values, map[string]string{"offset": "-1.50", "scale": "0", "fixed": "0", "notes": "Baseline"}) {
		t.Fatalf("settled values: %+v", r)
	}
}

func TestUIKitNumberPreviewSettlesWithRawDraft(t *testing.T) {
	var received string
	app, err := nativeui.New("/amount", nativeui.Route{
		Path: "/amount",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			s := numberForm()
			s.Actions = []nativeui.Action{{ID: "preview", Label: "Preview"}}
			return s, nil
		},
		Actions: map[string]nativeui.Handle{"preview": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
			received = req.Values["offset"]
			return nativeui.Result{Announcement: "Preview ready"}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, send := newDraftRuntime(t, app)
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityDrafts: nativeui.SupportAvailable, nativeui.CapabilityNumberField: nativeui.SupportAvailable,
	}}})
	open := nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/amount"}
	editor := send(open)
	raw := map[string]string{"offset": "1,5", "scale": "0"}
	cmd := nativeui.Command{Kind: "checkpoint", Connection: hello.Connection, Instance: editor.Instance, Revision: 1, Values: raw}
	if snap := send(cmd).Editor; snap == nil || !snap.DraftStored || snap.Values["offset"] != "1,5" {
		t.Fatalf("checkpoint did not preserve raw text: %+v", snap)
	}
	cmd.Kind, cmd.Action, cmd.RequestID, cmd.Values = "action", "preview", "preview", map[string]string{"offset": "1.5", "scale": "0"}
	send(cmd)
	if received != "1.5" {
		t.Fatalf("handler received %q", received)
	}
	cmd.Kind, cmd.Values = "complete", raw
	if settled := send(cmd).Editor; settled == nil || !settled.Dirty || settled.Values["offset"] != "1,5" {
		t.Fatalf("non-committing preview rewrote the draft: %+v", settled)
	}
	cmd.Kind, cmd.Values = "close", nil
	send(cmd)
	if reopened := send(open).Editor; reopened == nil || !reopened.Restored || reopened.Values["offset"] != "1,5" {
		t.Fatalf("reopening did not restore entered text: %+v", reopened)
	}
}

func TestUIKitForegroundReplayPreservesRawNumericDraft(t *testing.T) {
	const task = "task"
	for _, sc := range []struct {
		kind    string
		effect  nativeui.Result
		outcome func(nativeui.Reply, *nativeui.Command)
	}{
		{"respond", nativeui.Result{Presentation: &nativeui.Presentation{ID: task, Kind: nativeui.PresentationAlert, Title: "Continue", Choices: []nativeui.PresentationChoice{{ID: "ok", Label: "OK"}}}},
			func(r nativeui.Reply, c *nativeui.Command) { c.PresentationID, c.Choice = r.PresentationID, "ok" }},
		{"file-result", nativeui.Result{Files: &nativeui.FileRequest{ID: task, Pick: &files.Pick{Title: "Pick", MaxBytes: 64}}},
			func(r nativeui.Reply, c *nativeui.Command) {
				c.FileID, c.FileResult = r.FileID, &nativeui.FileResult{Status: nativeui.EffectCompleted, File: &files.Document{Name: "notes.txt", MediaType: "text/plain", Data: []byte("notes")}}
			}},
		{"service-result", nativeui.Result{Service: &nativeui.ServiceRequest{ID: task, Clipboard: &sharing.Clipboard{Text: "Copy"}}},
			func(r nativeui.Reply, c *nativeui.Command) {
				c.ServiceID, c.ServiceResult = r.ServiceID, &nativeui.ServiceResult{Status: nativeui.EffectCompleted}
			}},
	} {
		t.Run(sc.kind, func(t *testing.T) {
			var calls int
			continued := func(req nativeui.Request) (nativeui.Result, error) {
				calls++
				if got := req.Values["offset"]; got != "1.5" {
					t.Errorf("continuation received %q, want normalized input", got)
				}
				return nativeui.Result{Announcement: "Finished"}, nil
			}
			app, err := nativeui.New("/amount", nativeui.Route{
				Path: "/amount",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					s := numberForm()
					s.Actions = []nativeui.Action{{ID: task, Label: "Start"}}
					return s, nil
				},
				Actions: map[string]nativeui.Handle{task: func(context.Context, nativeui.Request) (nativeui.Result, error) { return sc.effect, nil }},
				Presentations: map[string]nativeui.Respond{task: func(_ context.Context, r nativeui.Request, _ nativeui.PresentationResult) (nativeui.Result, error) {
					return continued(r)
				}},
				Files: map[string]nativeui.FileRespond{task: func(_ context.Context, r nativeui.Request, _ nativeui.FileResult) (nativeui.Result, error) {
					return continued(r)
				}},
				Services: map[string]nativeui.ServiceRespond{task: func(_ context.Context, r nativeui.Request, _ nativeui.ServiceResult) (nativeui.Result, error) {
					return continued(r)
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			rt, send := newDraftRuntime(t, app)
			hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityDrafts: nativeui.SupportAvailable,
				nativeui.CapabilityNumberField: nativeui.SupportAvailable, nativeui.CapabilityPresentation: nativeui.SupportAvailable, nativeui.CapabilityFiles: nativeui.SupportAvailable, nativeui.CapabilityClipboard: nativeui.SupportAvailable,
			}}})
			open := nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/amount"}
			opened := send(open)
			cmd := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "start", Action: task, Revision: 1, Values: map[string]string{"offset": "1.5", "scale": "0"}, DraftNumbers: map[string]string{"offset": "1,5"}}
			send(cmd)
			cmd.Kind = "complete"
			shown := send(cmd)
			cmd.Kind, cmd.RequestID = sc.kind, "outcome"
			sc.outcome(shown, &cmd)
			send(cmd)
			if replay := send(cmd); replay.Response == nil || replay.Response.Announcement != "Finished" || calls != 1 {
				t.Fatalf("exact replay did not return cached result: %+v, calls = %d", replay, calls)
			}
			for _, draft := range []map[string]string{{"offset": "01,5"}, nil} {
				changed := cmd
				changed.Version, changed.DraftNumbers = nativeui.ProtocolVersion, draft
				if r := rt.Handle(t.Context(), changed); r.Error == nil || r.Error.Code != "conflict" {
					t.Errorf("replay with draft %v did not conflict: %+v", draft, r)
				}
			}
			comp := cmd
			comp.Kind, comp.Values, comp.DraftNumbers = "complete", nil, nil
			if r := send(comp); r.Editor == nil || r.Editor.Values["offset"] != "1,5" || calls != 1 {
				t.Fatalf("a replay changed the active draft: %+v, calls = %d", r, calls)
			}
			cp := comp
			cp.Kind, cp.Values = "checkpoint", map[string]string{"offset": "1,50"}
			send(cp)
			send(cmd)
			if r := send(comp); r.Editor == nil || r.Editor.Values["offset"] != "1,50" || calls != 1 {
				t.Fatalf("an exact replay replaced the checkpoint: %+v, calls = %d", r, calls)
			}
			comp.Kind = "close"
			send(comp)
			if restored := send(open).Editor; restored == nil || !restored.Restored || restored.Values["offset"] != "1,50" {
				t.Fatalf("a replay changed the stored draft: %+v", restored)
			}
		})
	}
}
