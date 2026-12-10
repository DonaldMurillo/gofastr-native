package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestActionShortcutDefinition(t *testing.T) {
	for _, tc := range []struct {
		name     string
		shortcut string
		wantErr  string
	}{
		{name: "omitted"},
		{name: "control", shortcut: "Ctrl+S"},
		{name: "control and shift", shortcut: "Ctrl+Shift+P"},
		{name: "duplicate", shortcut: "Ctrl+P", wantErr: "both use shortcut"},
		{name: "bare letter", shortcut: "S", wantErr: "unsupported shortcut"},
		{name: "lowercase", shortcut: "Ctrl+s", wantErr: "unsupported shortcut"},
		{name: "spacing", shortcut: "Ctrl+ S", wantErr: "unsupported shortcut"},
		{name: "key sequence", shortcut: "Ctrl+N Ctrl+P", wantErr: "unsupported shortcut"},
		{name: "AltGr", shortcut: "Ctrl+Alt+S", wantErr: "unsupported shortcut"},
		{name: "Windows", shortcut: "Win+S", wantErr: "unsupported shortcut"},
		{name: "navigation", shortcut: "Ctrl+Tab", wantErr: "unsupported shortcut"},
		{name: "select all", shortcut: "Ctrl+A", wantErr: "reserved"},
		{name: "copy", shortcut: "Ctrl+C", wantErr: "reserved"},
		{name: "edit control Backspace", shortcut: "Ctrl+H", wantErr: "reserved"},
		{name: "edit control line feed", shortcut: "Ctrl+J", wantErr: "reserved"},
		{name: "edit control Return", shortcut: "Ctrl+M", wantErr: "reserved"},
		{name: "paste", shortcut: "Ctrl+V", wantErr: "reserved"},
		{name: "cut", shortcut: "Ctrl+X", wantErr: "reserved"},
		{name: "redo with Y", shortcut: "Ctrl+Y", wantErr: "reserved"},
		{name: "redo", shortcut: "Ctrl+Shift+Z", wantErr: "reserved"},
		{name: "edit control Tab", shortcut: "Ctrl+I", wantErr: "reserved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := func(context.Context, Request) (Result, error) { return Result{}, nil }
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Shortcuts", Text: "A screen", Actions: []Action{
						{ID: "first", Label: "First", Shortcut: "Ctrl+P"},
						{ID: "second", Label: "Second", Shortcut: tc.shortcut},
					}}, nil
				},
				Actions: map[string]Handle{"first": handler, "second": handler},
			})
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := app.RenderJSON(context.Background(), "/", "{}")
			if tc.wantErr != "" {
				var definition *DefinitionError
				if !errors.As(err, &definition) || definition.Part != "actions" || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("wanted %q in an actions definition error, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var response Response
			if err := json.Unmarshal([]byte(encoded), &response); err != nil {
				t.Fatal(err)
			}
			if got := response.Screen.Actions[1].Shortcut; got != tc.shortcut {
				t.Fatalf("shortcut on the wire = %q, want %q", got, tc.shortcut)
			}
			if tc.shortcut == "" && strings.Count(encoded, `"shortcut":`) != 1 {
				t.Fatal("the wire included an unset shortcut")
			}
		})
	}
}
