package nativeui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestProgressValidationAndAdmission(t *testing.T) {
	ctx := context.Background()
	progress := Progress{Label: "Items indexed", Max: 8}
	for name, invalid := range map[string]Progress{
		"blank label":       {Label: "   ", Max: 8},
		"control character": {Label: "Items\x00indexed", Max: 8},
		"long label":        {Label: strings.Repeat("a", 257), Max: 8},
		"zero maximum":      {Label: progress.Label},
		"below zero":        {Label: progress.Label, Value: -1, Max: 8},
		"above maximum":     {Label: progress.Label, Value: 9, Max: 8},
	} {
		t.Run(name, func(t *testing.T) {
			screen := Screen{Title: "Indexing", Progress: &invalid}
			if err := validateScreen(screen, nil); err == nil {
				t.Fatal("accepted invalid progress")
			}
		})
	}
	value := progress
	requirements := []Requirement{{Capability: CapabilityProgress, AllowFallback: true}}
	app, err := New("/", Route{Path: "/", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Indexing", Progress: &value, Requires: requirements}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	screen, err := app.Render(ctx, "/", nil)
	if err != nil || screen.Progress == nil || *screen.Progress != progress || len(screen.Requires) != 1 || screen.Requires[0].AllowFallback {
		t.Fatalf("screen = %+v, err = %v", screen, err)
	}
	value.Value = 8
	if screen.Progress.Value != 0 || !requirements[0].AllowFallback {
		t.Fatal("render mutated the author's requirements or shared its progress pointer")
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, support := range []Support{SupportUnavailable, SupportFallback, SupportAvailable} {
		hello := serviceCommand(t, ctx, rt, Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "win32", Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityProgress: support,
		}}})
		if hello.Error != nil {
			t.Fatal(hello.Error)
		}
		opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/", Values: map[string]string{"progress": "99"}})
		if support != SupportAvailable {
			if opened.Error == nil || opened.Error.Code != "unsupported" || opened.Instance != "" {
				t.Fatalf("open with %s = %+v", support, opened)
			}
			continue
		}
		if opened.Error != nil || opened.Screen == nil || opened.Screen.Progress == nil || *opened.Screen.Progress != value {
			t.Fatalf("open with progress = %+v", opened)
		}
		data, err := json.Marshal(Outline(app, *opened.Screen))
		if err != nil || !strings.Contains(string(data), `"content":"progress"`) || strings.Contains(string(data), value.Label) {
			t.Fatalf("outline = %s, err = %v", data, err)
		}
	}
}
