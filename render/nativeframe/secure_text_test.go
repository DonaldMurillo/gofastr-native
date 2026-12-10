package nativeframe

import (
	"context"
	"encoding/json"
	"maps"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestSecureTextControllerKeepsInputOnlyForExplicitActions(t *testing.T) {
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Secure fields", FileDropAction: "drop",
				Actions: []nativeui.Action{{ID: "use", Label: "Use"}, {ID: "drop", Label: "Import"}},
				Form: &nativeui.Form{Draft: &nativeui.Draft{Key: "secure-test"}, Fields: []nativeui.Field{
					{Key: "sample", Label: "Sample", Kind: nativeui.FieldSecureText},
					{Key: "fixed", Label: "Read-only", Kind: nativeui.FieldSecureText, ReadOnly: true},
					{Key: "note", Label: "Note", Kind: "text"},
				}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"use": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			"drop": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "drop",
					StreamPick: &files.StreamPick{Title: "Import", MaxBytes: 16}}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"drop": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
				return nativeui.Result{}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	binding := bindFileTestApp(t, app)
	handle := binding.App.Command
	var commands []nativeui.Command
	binding.App.Command = func(payload string) (string, error) {
		var command nativeui.Command
		if err := json.Unmarshal([]byte(payload), &command); err != nil {
			t.Fatal(err)
		}
		commands = append(commands, command)
		return handle(payload)
	}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilitySecureTextField] = nativeui.SupportAvailable
	renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	renderer.FileDrop = true
	c := NewController(renderer, binding.App, &streamRecorder{}, inline)
	c.Start(t.TempDir())
	s := c.at(0)
	if s == nil || !s.isForm() {
		t.Fatal("secure form did not open")
	}
	if _, exists := s.values["sample"]; exists {
		t.Fatal("the secure field was initialized in draft values")
	}
	assertField := func(want string) {
		t.Helper()
		form := c.Frame(true).Panes[0].Form
		if form == nil || form.Fields[0].Kind != nativeui.FieldSecureText || form.Fields[0].Value != want {
			t.Fatal("the secure field did not use its volatile input")
		}
	}
	c.Edit(0, "sample", "fixture input")
	c.Edit(0, "fixed", "read-only input")
	c.Edit(0, "note", "ordinary draft")
	assertField("fixture input")
	if _, exists := s.secure["fixed"]; exists {
		t.Fatal("a read-only secure field accepted an edit")
	}
	c.checkpoint(s)
	pane := c.Frame(true).Panes[0]
	if pane.FileDrop == nil {
		t.Fatal("the form has no file-drop target")
	}
	c.DropFile(*pane.FileDrop, func(_ string, _ nativeui.FileRequest, done func(nativeui.FileResult)) {
		done(nativeui.FileResult{Status: nativeui.EffectCancelled})
	})
	assertField("fixture input")
	c.Action(0, "use")
	assertField("")

	var checkpoint, drop, action bool
	for _, command := range commands {
		value, present := command.Values["sample"]
		switch {
		case command.Kind == "checkpoint":
			checkpoint = true
			if present || command.Values["note"] != "ordinary draft" {
				t.Error("checkpoint did not send only the ordinary draft")
			}
		case command.Kind == "action" && command.FileDrop:
			drop = true
			if present {
				t.Error("file drop sent secure input")
			}
		case command.Kind == "action" && command.Action == "use":
			action = true
			if !present || value != "fixture input" {
				t.Error("explicit action did not send the secure input")
			}
		default:
			if present {
				t.Errorf("%s sent secure input", command.Kind)
			}
		}
	}
	if !checkpoint || !drop || !action {
		t.Fatal("the fixture did not exercise checkpoint, drop and action")
	}
	c.Edit(0, "sample", "second input")
	c.closeSession(s)
	if len(s.secure) != 0 {
		t.Fatal("closing the session retained secure input")
	}
	c.Edit(0, "sample", "late input")
	if len(s.secure) != 0 {
		t.Fatal("a closed session accepted a late edit")
	}
}
