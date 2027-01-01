package nativeuitest_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
)

func stepsDefinition() extension.Definition {
	manifest := extension.Manifest{Name: "example.steps/v1", API: extension.APIVersion, Kind: extension.ServiceKind, Capabilities: []string{"example.steps/v1"}, WebView: extension.WebView{Script: "steps.js"}}
	content, _ := json.Marshal(manifest)
	return extension.Definition{Manifest: manifest, Assets: fstest.MapFS{extension.ManifestName: {Data: content}, "steps.js": {Data: []byte("void 0;")}},
		ValidateService: func(extension.ServiceOperation) error { return nil },
		AcceptService: func(_ extension.ServiceOperation, result string) error {
			var reading struct {
				Steps int `json:"steps"`
			}
			if err := extension.DecodeResult(result, &reading); err != nil {
				return err
			}
			if reading.Steps < 0 {
				return errors.New("negative steps")
			}
			return nil
		},
	}
}

func TestSessionDrivesAServiceExtension(t *testing.T) {
	var got string
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{stepsDefinition()}, nativeui.Route{Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Steps", Text: "Count", Actions: []nativeui.Action{{ID: "count", Label: "Count"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"count": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "steps", Extension: &extension.ServiceOperation{Name: "example.steps/v1", Payload: `{}`}}}, nil
		}},
		Services: map[string]nativeui.ServiceRespond{"steps": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
			got = result.Extension
			return nativeui.Result{Announcement: "Counted"}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	session := nativeuitest.Open(t, app, "/", "android", "example.steps/v1")
	issued := session.Action("count", nil)
	if issued.Error != nil || issued.Response.Service.Extension.Name != "example.steps/v1" {
		t.Fatalf("%+v", issued)
	}
	if rejected := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"steps":-1}`}); rejected.Error == nil || rejected.Error.Code != "validation" {
		t.Fatalf("invalid result accepted: %+v", rejected)
	}
	done := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"steps":12}`})
	if done.Error != nil || done.Response.Announcement != "Counted" || got != `{"steps":12}` {
		t.Fatalf("%+v %q", done, got)
	}
}

func TestSessionSettlesFailedSaveBeforeRetry(t *testing.T) {
	calls := 0
	app, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Edit", Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "title", Kind: "text", Label: "Title"}}}, Actions: []nativeui.Action{{ID: "save", Label: "Save", Commit: true}}}, nil
	}, Actions: map[string]nativeui.Handle{"save": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
		calls++
		if calls == 1 {
			return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Choose a different title."}
		}
		return nativeui.Result{Saved: &nativeui.SavedState{Route: "/", Values: req.Values}, ClearDraft: true}, nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	session := nativeuitest.Open(t, app, "/", "android")
	if r := session.Action("save", map[string]string{"title": "duplicate"}); r.Error == nil || r.Error.Code != "validation" || r.Editor == nil || r.Editor.Pending {
		t.Fatalf("unsettled failure: %+v %+v", r.Error, r.Editor)
	}
	if r := session.Action("save", map[string]string{"title": "new"}); r.Error != nil || !r.Committed || calls != 2 {
		t.Fatalf("retry failed: %+v", r)
	}
}
