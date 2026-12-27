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
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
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
	var req nativeui.Request
	save := func(_ context.Context, submitted nativeui.Request) (nativeui.Result, error) {
		req = submitted
		return nativeui.Result{Saved: &nativeui.SavedState{Route: "/items", Values: submitted.Values}}, nil
	}
	app := componentApp(t, render, save, nil)
	if screen, err := app.Render(t.Context(), "/items", nil); err != nil || !slices.Equal(screen.Requires, []nativeui.Requirement{{Capability: nativeui.CapabilitySecureTextField}}) || !maps.Equal(screen.Values, map[string]string{"note": "Baseline"}) {
		t.Fatalf("secure form definition: %v %+v", err, screen)
	}
	_, err := app.Render(t.Context(), "/items", map[string]string{"sample": secureTextSample})
	assertComponentFailure(t, err, "sample")
	for key, values := range map[string][]string{"sample": {"", " ", "blue\nkite", "blue\x00kite"}, "disabled": {secureTextSample}, "fixed": {secureTextSample}} {
		for _, v := range values {
			_, err := app.Dispatch(t.Context(), "/items", "save", map[string]string{"sample": "blue kite", key: v})
			assertComponentFailure(t, err, key)
		}
	}
	if req.Values != nil {
		t.Fatal("invalid input reached the action")
	}
	if resp, err := app.Dispatch(t.Context(), "/items", "save", map[string]string{"sample": " " + secureTextSample + " "}); err != nil || req.Values["sample"] != " "+secureTextSample+" " || !maps.Equal(req.Baseline, map[string]string{"note": "Baseline"}) || resp.Saved == nil || !maps.Equal(resp.Saved.Values, map[string]string{"note": "Baseline"}) {
		t.Fatal("the action did not receive the exact input, or the baseline included a secure key")
	}
	for name, change := range map[string]func(*nativeui.Screen){
		"initial value": func(s *nativeui.Screen) { s.Form.Fields[0].Value = secureTextSample },
		"filter":        func(s *nativeui.Screen) { s.List = &nativeui.List{Filters: s.Form.Fields[:1]}; s.Form = nil },
	} {
		t.Run(name, func(t *testing.T) {
			app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				s := secureTextForm()
				change(&s)
				return s, nil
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
		func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
			calls++
			if req.Values["sample"] != secureTextSample {
				t.Error("the action did not receive the secure input")
			}
			return nativeui.Result{Saved: &nativeui.SavedState{Route: "/items", Values: req.Values}}, nil
		}, nil)
	dir := t.TempDir()
	store, err := behavior.NewFileDraftStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	var events []nativeui.TraceEvent
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: store, Observer: func(e nativeui.TraceEvent) { events = append(events, e) }})
	if err != nil {
		t.Fatal(err)
	}
	assertOmitted := func(data any) {
		t.Helper()
		if encoded, err := json.Marshal(data); err != nil || strings.Contains(string(encoded), secureTextSample) {
			t.Fatal("a reply or diagnostic contained the secure input")
		}
	}
	open := func(support nativeui.Support) (string, nativeui.Reply) {
		caps := allCapabilities()
		caps[nativeui.CapabilitySecureTextField] = support
		conn := wireHello(t, rt, "win32", caps)
		return conn, wire(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/items"})
	}
	for _, support := range []nativeui.Support{nativeui.SupportUnavailable, nativeui.SupportFallback} {
		if _, r := open(support); r.Error == nil || r.Error.Code != "unsupported" || r.Screen != nil {
			t.Fatalf("secure form opened with %s: %+v", support, r)
		}
	}
	conn, first := open(nativeui.SupportAvailable)
	if first.Error != nil || first.Editor == nil {
		t.Fatalf("open: %+v", first)
	}
	cmd := nativeui.Command{Connection: conn, Instance: first.Instance, Revision: 1, Kind: "checkpoint", Values: map[string]string{"note": "ordinary draft", "sample": secureTextSample}}
	assertDraft := func(pending bool) {
		t.Helper()
		snap, found, err := store.Load(t.Context(), "sample-draft")
		if err != nil || !found || snap.Pending != pending || !maps.Equal(snap.Current, map[string]string{"note": "ordinary draft"}) || !maps.Equal(snap.Baseline, map[string]string{"note": "Baseline"}) || (pending && (snap.Submitted == nil || !maps.Equal(snap.Submitted.Values, snap.Current))) {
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
	if r := wire(t, rt, cmd); r.Error != nil || !r.Editor.DraftStored {
		t.Fatalf("checkpoint: %+v", r)
	} else {
		assertOmitted(r)
	}
	assertDraft(false)
	cmd.Kind = "close"
	wire(t, rt, cmd)
	conn, reopened := open(nativeui.SupportAvailable)
	if reopened.Error != nil || reopened.Editor == nil || !reopened.Editor.Restored || !maps.Equal(reopened.Editor.Values, map[string]string{"note": "ordinary draft"}) {
		t.Fatal("opening the form did not restore just the ordinary field")
	}
	cmd = nativeui.Command{Kind: "action", Connection: conn, Instance: reopened.Instance, RequestID: "submit", Action: "save", Revision: 1}
	if r := wire(t, rt, cmd); r.Error == nil || r.Error.Fields["sample"] == "" || calls != 0 {
		t.Fatal("an empty reopened field passed required validation")
	}
	cmd.Values = map[string]string{"sample": secureTextSample}
	for range 2 {
		r := wire(t, rt, cmd)
		if r.Error != nil || calls != 1 {
			t.Fatalf("action and duplicate submission: %v, calls %d", r.Error, calls)
		}
		assertOmitted(r)
	}
	assertDraft(true)
	cmd.Values = map[string]string{"sample": "other example"}
	if r := wire(t, rt, cmd); r.Error == nil || r.Error.Code != "conflict" || calls != 1 {
		t.Fatal("a changed value reused a submission identity")
	}
	cmd.Kind, cmd.Values = "complete", map[string]string{"sample": secureTextSample}
	r := wire(t, rt, cmd)
	if r.Error != nil || r.Editor.Dirty || r.Response.Saved == nil || !maps.Equal(r.Response.Saved.Values, map[string]string{"note": "ordinary draft"}) {
		t.Fatal("completed save did not settle the ordinary field alone")
	}
	assertOmitted(r)
	assertOmitted(rt.Inspect())
	assertOmitted(events)
	if len(events) == 0 {
		t.Fatal("the trace observer did not run")
	}
}

func TestSecureTextIsOmittedFromPresentationResponse(t *testing.T) {
	var responded bool
	app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) { return secureTextForm(), nil },
		func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
			if req.Values["sample"] != secureTextSample {
				t.Error("initial action did not receive the sample")
			}
			return nativeui.Result{Presentation: &nativeui.Presentation{ID: "confirm", Kind: nativeui.PresentationConfirmation, Title: "Confirm?", Choices: []nativeui.PresentationChoice{{ID: "yes", Label: "Yes"}, {ID: "cancel", Label: "Cancel", Role: "cancel"}}}}, nil
		}, func(_ context.Context, req nativeui.Request, _ nativeui.PresentationResult) (nativeui.Result, error) {
			responded = true
			if _, exists := req.Values["sample"]; exists || req.Values["note"] != "kept" {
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
	conn := wireHello(t, rt, "win32", caps)
	opened := wire(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/items"})
	if opened.Error != nil {
		t.Fatal(opened.Error)
	}
	cmd := nativeui.Command{Kind: "action", Connection: conn, Instance: opened.Instance, Action: "save", RequestID: "start", Revision: 1, Values: map[string]string{"sample": secureTextSample}}
	if r := wire(t, rt, cmd); r.Error != nil {
		t.Fatal(r.Error)
	}
	cmd.Kind = "complete"
	presented := wire(t, rt, cmd)
	if presented.Error != nil || presented.PresentationID == "" {
		t.Fatalf("presentation was not admitted: %+v", presented)
	}
	cmd.Kind, cmd.RequestID, cmd.PresentationID, cmd.Choice, cmd.Values["note"] = "respond", "response", presented.PresentationID, "yes", "kept"
	if r := wire(t, rt, cmd); r.Error != nil || !responded {
		t.Fatalf("presentation response: %+v", r)
	}
}

func TestSecureTextIsOmittedFromFileAndServiceContinuations(t *testing.T) {
	for _, kind := range []string{"file", "service", "drop"} {
		t.Run(kind, func(t *testing.T) {
			continued, drop := false, kind == "drop"
			assertValues := func(req nativeui.Request) {
				continued = true
				_, hasVal := req.Values["sample"]
				_, hasSvcVal := req.ServiceValues["sample"]
				if hasVal || hasSvcVal || req.Values["note"] != "updated note" {
					t.Error("continuation did not receive just the ordinary editor value")
				}
			}
			app, err := nativeui.New("/items", nativeui.Route{
				Path: "/items",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					s := secureTextForm()
					s.Actions[0].Commit = false
					if drop {
						s.FileDropAction = "save"
					}
					return s, nil
				},
				Actions: map[string]nativeui.Handle{"save": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
					input, exists := req.Values["sample"]
					if drop && exists || !drop && (!exists || input != secureTextSample) {
						t.Error("the initial action received the wrong secure input")
					}
					switch kind {
					case "file":
						return nativeui.Result{Files: &nativeui.FileRequest{ID: "work", Pick: &files.Pick{Title: "Open", MaxBytes: 16}}}, nil
					case "drop":
						return nativeui.Result{Files: &nativeui.FileRequest{ID: "work", StreamPick: &files.StreamPick{Title: "Open", MaxBytes: 16}}}, nil
					default:
						return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "work", Clipboard: &sharing.Clipboard{Text: "Copy"}}}, nil
					}
				}},
				Files: map[string]nativeui.FileRespond{"work": func(_ context.Context, r nativeui.Request, _ nativeui.FileResult) (nativeui.Result, error) {
					assertValues(r)
					return nativeui.Result{}, nil
				}},
				Services: map[string]nativeui.ServiceRespond{"work": func(_ context.Context, r nativeui.Request, _ nativeui.ServiceResult) (nativeui.Result, error) {
					assertValues(r)
					return nativeui.Result{}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			caps := allCapabilities()
			caps[nativeui.CapabilitySecureTextField] = nativeui.SupportAvailable
			hello := &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "win32", Capabilities: caps}
			if drop {
				hello.Operations = map[nativeui.Capability][]string{nativeui.CapabilityFiles: {nativeui.FileStreamOperation, nativeui.FileDropOperation}}
			}
			connected := wire(t, rt, nativeui.Command{Kind: "hello", Hello: hello})
			opened := wire(t, rt, nativeui.Command{Kind: "open", Connection: connected.Connection, Route: "/items"})
			if connected.Error != nil || opened.Error != nil {
				t.Fatalf("open: %v %v", connected.Error, opened.Error)
			}
			cmd := nativeui.Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, Action: "save", RequestID: "request", Revision: 1, FileDrop: drop, Values: map[string]string{"sample": secureTextSample}}
			if r := wire(t, rt, cmd); r.Error != nil {
				t.Fatal(r.Error)
			}
			cmd.Kind = "complete"
			admitted := wire(t, rt, cmd)
			if admitted.Error != nil {
				t.Fatal(admitted.Error)
			}
			cmd.RequestID, cmd.Values["note"] = "result", "updated note"
			if kind == "service" {
				if admitted.ServiceID == "" {
					t.Fatal("service effect was not admitted")
				}
				cmd.Kind, cmd.ServiceID, cmd.ServiceResult = "service-result", admitted.ServiceID, &nativeui.ServiceResult{Status: nativeui.EffectCompleted}
			} else {
				if admitted.FileID == "" {
					t.Fatal("file effect was not admitted")
				}
				cmd.Kind, cmd.FileID = "file-result", admitted.FileID
				cmd.FileResult = &nativeui.FileResult{Status: nativeui.EffectCompleted, File: &files.Document{Name: "note.txt", MediaType: "text/plain"}}
				if drop {
					cmd.FileResult = &nativeui.FileResult{Status: nativeui.EffectCancelled}
				}
			}
			if r := wire(t, rt, cmd); r.Error != nil || continued == drop {
				t.Fatalf("settlement: error=%v continuation=%t", r.Error, continued)
			}
		})
	}
}
