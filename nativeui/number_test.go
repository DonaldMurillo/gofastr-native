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
		got, present, err := r.Parse(tc.text)
		if err != nil || present != (tc.text != "") || got != tc.want {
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
		values := map[string]string{"scale": "-10.5"}
		values[input.key] = input.text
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
			t.Fatalf("save changed the raw values: input %q, %v, %v, %v", value, submitted, reply.Saved, err)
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
				screen := numberForm()
				tc.edit(&screen.Form.Fields[0])
				return screen, nil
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
		screen := numberForm()
		screen.Requires = []nativeui.Requirement{{Capability: nativeui.CapabilityNumberField, AllowFallback: true}}
		return screen, nil
	}, func(context.Context, nativeui.Request) (nativeui.Result, error) {
		calls++
		return nativeui.Result{Saved: &nativeui.SavedState{Route: "/items"}}, nil
	}, nil)
	store, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: store})
	if err != nil {
		t.Fatal(err)
	}
	send := func(cmd nativeui.Command) nativeui.Reply {
		cmd.Version = nativeui.ProtocolVersion
		return runtime.Handle(t.Context(), cmd)
	}
	open := func(renderer string, support nativeui.Support) nativeui.Reply {
		t.Helper()
		caps := map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
			nativeui.CapabilityDrafts:     nativeui.SupportAvailable,
		}
		if support != "" {
			caps[nativeui.CapabilityNumberField] = support
		}
		hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: caps}})
		if hello.Error != nil {
			t.Fatal(hello.Error)
		}
		reply := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/items"})
		reply.Connection = hello.Connection
		return reply
	}
	for _, support := range []nativeui.Support{"", nativeui.SupportFallback} {
		if reply := open("webview", support); reply.Error == nil || reply.Error.Code != "unsupported" || reply.Instance != "" {
			t.Fatalf("unsupported renderer mounted numeric form: %+v", reply)
		}
	}
	first := open("win32", nativeui.SupportAvailable)
	if first.Error != nil || first.Editor == nil {
		t.Fatalf("open: %+v", first)
	}
	command := nativeui.Command{Kind: "action", Connection: first.Connection, Instance: first.Instance,
		Action: "save", RequestID: "partial", Revision: 1, Values: map[string]string{"offset": "-1.", "scale": "0"}}
	rejected := send(command)
	if rejected.Error == nil || rejected.Error.Fields["offset"] == "" || calls != 0 ||
		rejected.Editor.Values["offset"] != "-1." || !rejected.Editor.DraftStored {
		t.Fatalf("invalid submit did not keep correction text: %+v", rejected)
	}
	command.Kind, command.Revision, command.Values = "checkpoint", 2, map[string]string{"fixed": "1"}
	if reply := send(command); reply.Error == nil || reply.Error.Fields["fixed"] == "" || reply.Editor.Values["fixed"] != "0" {
		t.Fatalf("disabled field changed: %+v", reply)
	}
	command.Kind, command.Values = "close", nil
	if reply := send(command); reply.Error != nil {
		t.Fatalf("close: %+v", reply)
	}
	command.Kind, command.Values = "checkpoint", map[string]string{"offset": "0"}
	if reply := send(command); reply.Error == nil || reply.Error.Code != "expired" {
		t.Fatalf("closed editor accepted a change: %+v", reply)
	}
	restored := open("gpu", nativeui.SupportAvailable)
	if restored.Error != nil || restored.Editor == nil || !restored.Editor.Restored ||
		!maps.Equal(restored.Editor.Values, map[string]string{"offset": "-1.", "scale": "0", "fixed": "0", "notes": "Baseline"}) {
		t.Fatalf("restore changed the draft: %+v", restored)
	}
	command = nativeui.Command{Kind: "action", Connection: restored.Connection, Instance: restored.Instance,
		Action: "save", RequestID: "complete", Revision: 1, Values: map[string]string{"offset": "-1.50"}}
	if reply := send(command); reply.Error != nil || calls != 1 {
		t.Fatalf("save after correction: %+v", reply)
	}
	command.Kind, command.Values = "complete", nil
	if reply := send(command); reply.Error != nil || reply.Editor == nil || reply.Editor.Dirty ||
		!maps.Equal(reply.Editor.Values, map[string]string{"offset": "-1.50", "scale": "0", "fixed": "0", "notes": "Baseline"}) {
		t.Fatalf("settled values: %+v", reply)
	}
}

func TestUIKitNumberPreviewSettlesWithRawDraft(t *testing.T) {
	var received string
	app, err := nativeui.New("/amount", nativeui.Route{Path: "/amount",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			screen := numberForm()
			screen.Actions = []nativeui.Action{{ID: "preview", Label: "Preview"}}
			return screen, nil
		},
		Actions: map[string]nativeui.Handle{"preview": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			received = request.Values["offset"]
			return nativeui.Result{Announcement: "Preview ready"}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	store, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: store})
	if err != nil {
		t.Fatal(err)
	}
	send := func(cmd nativeui.Command) nativeui.Reply {
		t.Helper()
		cmd.Version = nativeui.ProtocolVersion
		reply := runtime.Handle(t.Context(), cmd)
		if reply.Error != nil {
			t.Fatalf("%s: %v", cmd.Kind, reply.Error)
		}
		return reply
	}
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityDrafts: nativeui.SupportAvailable, nativeui.CapabilityNumberField: nativeui.SupportAvailable,
		}}})
	open := nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/amount"}
	editor := send(open)
	raw := map[string]string{"offset": "1,5", "scale": "0"}
	command := nativeui.Command{Kind: "checkpoint", Connection: hello.Connection, Instance: editor.Instance, Revision: 1, Values: raw}
	if snap := send(command).Editor; snap == nil || !snap.DraftStored || snap.Values["offset"] != "1,5" {
		t.Fatalf("checkpoint did not preserve raw text: %+v", snap)
	}
	command.Kind, command.Action, command.RequestID = "action", "preview", "preview"
	command.Values = map[string]string{"offset": "1.5", "scale": "0"}
	send(command)
	if received != "1.5" {
		t.Fatalf("handler received %q", received)
	}
	command.Kind, command.Values = "complete", raw
	if settled := send(command).Editor; settled == nil || !settled.Dirty || settled.Values["offset"] != "1,5" {
		t.Fatalf("non-committing preview rewrote the draft: %+v", settled)
	}
	command.Kind, command.Values = "close", nil
	send(command)
	if reopened := send(open).Editor; reopened == nil || !reopened.Restored || reopened.Values["offset"] != "1,5" {
		t.Fatalf("reopening did not restore entered text: %+v", reopened)
	}
}

func TestUIKitForegroundReplayPreservesRawNumericDraft(t *testing.T) {
	const task = "task"
	for _, scenario := range []struct {
		kind    string
		effect  nativeui.Result
		outcome func(nativeui.Reply, *nativeui.Command)
	}{
		{
			kind: "respond",
			effect: nativeui.Result{Presentation: &nativeui.Presentation{ID: task, Kind: nativeui.PresentationAlert,
				Title: "Continue", Choices: []nativeui.PresentationChoice{{ID: "ok", Label: "OK"}}}},
			outcome: func(reply nativeui.Reply, command *nativeui.Command) {
				command.PresentationID, command.Choice = reply.PresentationID, "ok"
			},
		},
		{
			kind:   "file-result",
			effect: nativeui.Result{Files: &nativeui.FileRequest{ID: task, Pick: &files.Pick{Title: "Pick", MaxBytes: 64}}},
			outcome: func(reply nativeui.Reply, command *nativeui.Command) {
				command.FileID = reply.FileID
				command.FileResult = &nativeui.FileResult{Status: nativeui.EffectCompleted,
					File: &files.Document{Name: "notes.txt", MediaType: "text/plain", Data: []byte("notes")}}
			},
		},
		{
			kind:   "service-result",
			effect: nativeui.Result{Service: &nativeui.ServiceRequest{ID: task, Clipboard: &sharing.Clipboard{Text: "Copy"}}},
			outcome: func(reply nativeui.Reply, command *nativeui.Command) {
				command.ServiceID = reply.ServiceID
				command.ServiceResult = &nativeui.ServiceResult{Status: nativeui.EffectCompleted}
			},
		},
	} {
		t.Run(scenario.kind, func(t *testing.T) {
			var calls int
			continued := func(request nativeui.Request) (nativeui.Result, error) {
				calls++
				if got := request.Values["offset"]; got != "1.5" {
					t.Errorf("continuation received %q, want normalized input", got)
				}
				return nativeui.Result{Announcement: "Finished"}, nil
			}
			app, err := nativeui.New("/amount", nativeui.Route{Path: "/amount",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					screen := numberForm()
					screen.Actions = []nativeui.Action{{ID: task, Label: "Start"}}
					return screen, nil
				},
				Actions: map[string]nativeui.Handle{task: func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return scenario.effect, nil
				}},
				Presentations: map[string]nativeui.Respond{task: func(_ context.Context, request nativeui.Request, _ nativeui.PresentationResult) (nativeui.Result, error) {
					return continued(request)
				}},
				Files: map[string]nativeui.FileRespond{task: func(_ context.Context, request nativeui.Request, _ nativeui.FileResult) (nativeui.Result, error) {
					return continued(request)
				}},
				Services: map[string]nativeui.ServiceRespond{task: func(_ context.Context, request nativeui.Request, _ nativeui.ServiceResult) (nativeui.Result, error) {
					return continued(request)
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			store, err := behavior.NewFileDraftStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: store})
			if err != nil {
				t.Fatal(err)
			}
			send := func(command nativeui.Command) nativeui.Reply {
				t.Helper()
				command.Version = nativeui.ProtocolVersion
				reply := runtime.Handle(t.Context(), command)
				if reply.Error != nil {
					t.Fatalf("%s: %v", command.Kind, reply.Error)
				}
				return reply
			}
			hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "uikit",
				Capabilities: map[nativeui.Capability]nativeui.Support{
					nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
					nativeui.CapabilityDrafts: nativeui.SupportAvailable, nativeui.CapabilityNumberField: nativeui.SupportAvailable,
					nativeui.CapabilityPresentation: nativeui.SupportAvailable, nativeui.CapabilityFiles: nativeui.SupportAvailable,
					nativeui.CapabilityClipboard: nativeui.SupportAvailable,
				}}})
			open := nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/amount"}
			opened := send(open)
			command := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance,
				RequestID: "start", Action: task, Revision: 1, Values: map[string]string{"offset": "1.5", "scale": "0"},
				DraftNumbers: map[string]string{"offset": "1,5"}}
			send(command)
			command.Kind = "complete"
			shown := send(command)
			command.Kind, command.RequestID = scenario.kind, "outcome"
			scenario.outcome(shown, &command)
			send(command)
			if replay := send(command); replay.Response == nil || replay.Response.Announcement != "Finished" || calls != 1 {
				t.Fatalf("exact replay did not return the cached result: %+v, calls = %d", replay, calls)
			}
			for _, draft := range []map[string]string{{"offset": "01,5"}, nil} {
				changed := command
				changed.Version, changed.DraftNumbers = nativeui.ProtocolVersion, draft
				if reply := runtime.Handle(t.Context(), changed); reply.Error == nil || reply.Error.Code != "conflict" {
					t.Errorf("replay with draft %v did not conflict: %+v", draft, reply)
				}
			}
			completion := command
			completion.Kind, completion.Values, completion.DraftNumbers = "complete", nil, nil
			if reply := send(completion); reply.Editor == nil || reply.Editor.Values["offset"] != "1,5" || calls != 1 {
				t.Fatalf("a replay changed the active draft: %+v, calls = %d", reply, calls)
			}

			// An exact replay must preserve a later checkpoint at the same revision.
			checkpoint := completion
			checkpoint.Kind, checkpoint.Values = "checkpoint", map[string]string{"offset": "1,50"}
			send(checkpoint)
			send(command)
			if reply := send(completion); reply.Editor == nil || reply.Editor.Values["offset"] != "1,50" || calls != 1 {
				t.Fatalf("an exact replay replaced the checkpoint: %+v, calls = %d", reply, calls)
			}
			completion.Kind = "close"
			send(completion)
			if restored := send(open).Editor; restored == nil || !restored.Restored || restored.Values["offset"] != "1,50" {
				t.Fatalf("a replay changed the stored draft: %+v", restored)
			}
		})
	}
}
