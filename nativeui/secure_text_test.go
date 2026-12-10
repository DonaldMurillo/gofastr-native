package nativeui_test

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const secureTextSample = "blue kite \U0001f3d5"

func secureTextForm() nativeui.Screen {
	return nativeui.Screen{Title: "Sample", Actions: []nativeui.Action{{ID: "save", Label: "Submit", Commit: true}},
		Requires: []nativeui.Requirement{{Capability: nativeui.CapabilitySecureTextField, AllowFallback: true}},
		Form: &nativeui.Form{Draft: &nativeui.Draft{Key: "sample-draft"}, Fields: []nativeui.Field{
			{Key: "sample", Label: "Sample", Kind: nativeui.FieldSecureText, Required: true},
			{Key: "disabled", Label: "Disabled", Kind: nativeui.FieldSecureText, Disabled: true},
			{Key: "fixed", Label: "Read-only", Kind: nativeui.FieldSecureText, ReadOnly: true},
			{Key: "note", Label: "Note", Kind: "text", Value: "Baseline"},
		}}}
}

func TestSecureTextDefinitionAndSubmission(t *testing.T) {
	render := func(context.Context, nativeui.Request) (nativeui.Screen, error) { return secureTextForm(), nil }
	var request nativeui.Request
	save := func(_ context.Context, submitted nativeui.Request) (nativeui.Result, error) {
		request = submitted
		return nativeui.Result{Saved: &nativeui.SavedState{Route: "/items", Values: submitted.Values}}, nil
	}
	app := componentApp(t, render, save, nil)
	screen, err := app.Render(t.Context(), "/items", nil)
	if err != nil || !slices.Equal(screen.Requires, []nativeui.Requirement{{Capability: nativeui.CapabilitySecureTextField}}) ||
		!maps.Equal(screen.Values, map[string]string{"note": "Baseline"}) {
		t.Fatalf("secure form definition: %v %+v", err, screen)
	}
	_, err = app.Render(t.Context(), "/items", map[string]string{"sample": secureTextSample})
	assertComponentFailure(t, err, "sample")
	for key, values := range map[string][]string{
		"sample": {"", " ", "blue\nkite", "blue\x00kite"}, "disabled": {secureTextSample}, "fixed": {secureTextSample},
	} {
		for _, value := range values {
			_, err := app.Dispatch(t.Context(), "/items", "save", map[string]string{"sample": "blue kite", key: value})
			assertComponentFailure(t, err, key)
		}
	}
	if request.Values != nil {
		t.Fatal("invalid input reached the action")
	}
	response, err := app.Dispatch(t.Context(), "/items", "save", map[string]string{"sample": " " + secureTextSample + " "})
	if err != nil || request.Values["sample"] != " "+secureTextSample+" " || !maps.Equal(request.Baseline, map[string]string{"note": "Baseline"}) ||
		response.Saved == nil || !maps.Equal(response.Saved.Values, map[string]string{"note": "Baseline"}) {
		t.Fatal("the action did not receive the exact input, or the baseline included a secure key")
	}
	for name, change := range map[string]func(*nativeui.Screen){
		"initial value": func(s *nativeui.Screen) { s.Form.Fields[0].Value = secureTextSample },
		"filter": func(s *nativeui.Screen) {
			s.List = &nativeui.List{Filters: s.Form.Fields[:1]}
			s.Form = nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				screen := secureTextForm()
				change(&screen)
				return screen, nil
			}, save, nil)
			if _, err := app.Render(t.Context(), "/items", nil); err == nil || strings.Contains(err.Error(), secureTextSample) {
				t.Fatal("the invalid secure field was admitted or disclosed")
			}
		})
	}
}

func TestSecureTextRuntimeKeepsOnlyOrdinaryDraftValues(t *testing.T) {
	var calls int
	app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) { return secureTextForm(), nil },
		func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			calls++
			if request.Values["sample"] != secureTextSample {
				t.Error("the action did not receive the secure input")
			}
			return nativeui.Result{Saved: &nativeui.SavedState{Route: "/items", Values: request.Values}}, nil
		}, nil)
	dir := t.TempDir()
	store, err := behavior.NewFileDraftStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	var events []nativeui.TraceEvent
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: store, Observer: func(event nativeui.TraceEvent) { events = append(events, event) }})
	if err != nil {
		t.Fatal(err)
	}
	assertOmitted := func(data any) {
		t.Helper()
		encoded, err := json.Marshal(data)
		if err != nil || strings.Contains(string(encoded), secureTextSample) {
			t.Fatal("a reply or diagnostic contained the secure input")
		}
	}
	open := func(support nativeui.Support) (string, nativeui.Reply) {
		caps := allCapabilities()
		caps[nativeui.CapabilitySecureTextField] = support
		connection := wireHello(t, rt, "win32", caps)
		return connection, wire(t, rt, nativeui.Command{Kind: "open", Connection: connection, Route: "/items"})
	}
	for _, support := range []nativeui.Support{nativeui.SupportUnavailable, nativeui.SupportFallback} {
		if _, reply := open(support); reply.Error == nil || reply.Error.Code != "unsupported" || reply.Screen != nil {
			t.Fatalf("secure form opened with %s: %+v", support, reply)
		}
	}
	connection, first := open(nativeui.SupportAvailable)
	if first.Error != nil || first.Editor == nil {
		t.Fatalf("open: %+v", first)
	}
	command := nativeui.Command{Connection: connection, Instance: first.Instance, Revision: 1,
		Kind: "checkpoint", Values: map[string]string{"note": "ordinary draft", "sample": secureTextSample}}
	assertDraft := func(pending bool) {
		t.Helper()
		snapshot, found, err := store.Load(t.Context(), "sample-draft")
		if err != nil || !found || snapshot.Pending != pending || !maps.Equal(snapshot.Current, map[string]string{"note": "ordinary draft"}) ||
			!maps.Equal(snapshot.Baseline, map[string]string{"note": "Baseline"}) ||
			(pending && (snapshot.Submitted == nil || !maps.Equal(snapshot.Submitted.Values, snapshot.Current))) {
			t.Fatal("draft did not contain just the ordinary field")
		}
		if err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if strings.Contains(string(data), secureTextSample) {
				t.Error("the secure input reached disk")
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	if reply := wire(t, rt, command); reply.Error != nil || !reply.Editor.DraftStored {
		t.Fatalf("checkpoint: %+v", reply)
	} else {
		assertOmitted(reply)
	}
	assertDraft(false)
	command.Kind = "close"
	wire(t, rt, command)
	connection, reopened := open(nativeui.SupportAvailable)
	if reopened.Error != nil || reopened.Editor == nil || !reopened.Editor.Restored ||
		!maps.Equal(reopened.Editor.Values, map[string]string{"note": "ordinary draft"}) {
		t.Fatal("opening the form did not restore just the ordinary field")
	}
	command = nativeui.Command{Kind: "action", Connection: connection, Instance: reopened.Instance,
		RequestID: "submit", Action: "save", Revision: 1}
	if reply := wire(t, rt, command); reply.Error == nil || reply.Error.Fields["sample"] == "" || calls != 0 {
		t.Fatal("an empty reopened field passed required validation")
	}
	command.Values = map[string]string{"sample": secureTextSample}
	for range 2 {
		reply := wire(t, rt, command)
		if reply.Error != nil || calls != 1 {
			t.Fatalf("action and duplicate submission: %v, calls %d", reply.Error, calls)
		}
		assertOmitted(reply)
	}
	assertDraft(true)
	command.Values = map[string]string{"sample": "other example"}
	if reply := wire(t, rt, command); reply.Error == nil || reply.Error.Code != "conflict" || calls != 1 {
		t.Fatal("a changed value reused a submission identity")
	}
	command.Kind, command.Values = "complete", map[string]string{"sample": secureTextSample}
	reply := wire(t, rt, command)
	if reply.Error != nil || reply.Editor.Dirty || reply.Response.Saved == nil || !maps.Equal(reply.Response.Saved.Values, map[string]string{"note": "ordinary draft"}) {
		t.Fatal("completed save did not settle the ordinary field alone")
	}
	assertOmitted(reply)
	assertOmitted(rt.Inspect())
	assertOmitted(events)
	if len(events) == 0 {
		t.Fatal("the trace observer did not run")
	}
}

func TestSecureTextIsOmittedFromPresentationResponse(t *testing.T) {
	var responded bool
	app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) { return secureTextForm(), nil },
		func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			if request.Values["sample"] != secureTextSample {
				t.Error("initial action did not receive the sample")
			}
			return nativeui.Result{Presentation: &nativeui.Presentation{ID: "confirm", Kind: nativeui.PresentationConfirmation, Title: "Confirm?",
				Choices: []nativeui.PresentationChoice{{ID: "yes", Label: "Yes"}, {ID: "cancel", Label: "Cancel", Role: "cancel"}}}}, nil
		}, func(_ context.Context, request nativeui.Request, _ nativeui.PresentationResult) (nativeui.Result, error) {
			responded = true
			if _, exists := request.Values["sample"]; exists || request.Values["note"] != "kept" {
				t.Error("the presentation response did not receive just the ordinary value")
			}
			return nativeui.Result{}, nil
		})
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	caps := allCapabilities()
	caps[nativeui.CapabilitySecureTextField] = nativeui.SupportAvailable
	connection := wireHello(t, rt, "win32", caps)
	opened := wire(t, rt, nativeui.Command{Kind: "open", Connection: connection, Route: "/items"})
	if opened.Error != nil {
		t.Fatal(opened.Error)
	}
	command := nativeui.Command{Kind: "action", Connection: connection, Instance: opened.Instance,
		Action: "save", RequestID: "start", Revision: 1, Values: map[string]string{"sample": secureTextSample}}
	if reply := wire(t, rt, command); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	command.Kind = "complete"
	presented := wire(t, rt, command)
	if presented.Error != nil || presented.PresentationID == "" {
		t.Fatalf("presentation was not admitted: %+v", presented)
	}
	command.Kind, command.RequestID, command.PresentationID, command.Choice = "respond", "response", presented.PresentationID, "yes"
	command.Values["note"] = "kept"
	if reply := wire(t, rt, command); reply.Error != nil || !responded {
		t.Fatalf("presentation response: %+v", reply)
	}
}
