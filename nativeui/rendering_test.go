package nativeui_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/arkit"
	"github.com/DonaldMurillo/gofastr-native/extension/media"
	"github.com/DonaldMurillo/gofastr-native/extension/photos"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func textComponentDefinition() extension.Definition {
	manifest := extension.Manifest{Name: "example.text/v1", API: extension.APIVersion, Kind: extension.ComponentKind, Capabilities: []string{"example.text/v1"}, IOS: extension.IOS{Factory: "ExampleText", Sources: []string{"Text.swift"}}, WebView: extension.WebView{Script: "text.js"}}
	content, _ := json.Marshal(manifest)
	return extension.Definition{Manifest: manifest, Assets: fstest.MapFS{extension.ManifestName: {Data: content}, "Text.swift": {Data: []byte("import UIKit")}, "text.js": {Data: []byte("void 0;")}}, ValidateComponent: func(component extension.Component) error {
		var payload struct {
			Text string `json:"text"`
		}
		return extension.DecodeComponent(component.Payload, &payload)
	}}
}

func renderingComponentApp(t *testing.T, components []extension.Component) *nativeui.App {
	t.Helper()
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{textComponentDefinition()}, nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Custom Go screen", Components: components}, nil
	}}, nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Detail", Text: "Authorized"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func TestRenderingComponentProtocolRequiresActualAdapter(t *testing.T) {
	component := extension.Component{ID: "body", Name: "example.text/v1", Payload: `{"text":"Go-authored content"}`, Destinations: map[string]string{"detail": "/detail"}}
	for _, support := range []nativeui.Support{"", nativeui.SupportUnavailable, nativeui.SupportFallback, nativeui.SupportAvailable} {
		t.Run(string(support), func(t *testing.T) {
			runtime, err := nativeui.NewRuntime(renderingComponentApp(t, []extension.Component{component}), nativeui.RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			capabilities := map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable}
			if support != "" {
				capabilities["example.text/v1"] = support
			}
			hello := runtime.Handle(context.Background(), nativeui.Command{Version: 1, Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "webview", Capabilities: capabilities}})
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			reply := runtime.Handle(context.Background(), nativeui.Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/"})
			if support != nativeui.SupportAvailable {
				if reply.Error == nil || reply.Error.Code != "unsupported" {
					t.Fatalf("missing adapter admitted: %+v", reply)
				}
			} else if reply.Error != nil || reply.Screen == nil || len(reply.Screen.Components) != 1 {
				t.Fatalf("compiled component failed: %+v", reply)
			}
		})
	}
}

func TestHelloNegotiatesOnlyNamedComponentAdapters(t *testing.T) {
	photo := photos.Definition()
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{media.Definition(), arkit.Definition(), photo},
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Adapters", Text: "Available components"}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "gpu", Components: []string{media.Name, photo.Manifest.Name},
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
		}}
	command := nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "hello", Hello: &hello}
	reply := runtime.Handle(t.Context(), command)
	if reply.Error != nil || reply.Contract == nil {
		t.Fatalf("hello failed: %+v", reply)
	}
	caps := reply.Contract.Capabilities
	if caps[nativeui.Capability(media.Name)] != nativeui.SupportAvailable ||
		caps[nativeui.Capability(arkit.Name)] == nativeui.SupportAvailable ||
		caps[nativeui.Capability(photo.Manifest.Name)] == nativeui.SupportAvailable {
		t.Fatalf("unexpected adapter capabilities: %v", caps)
	}
	if _, changed := hello.Capabilities[nativeui.Capability(media.Name)]; changed {
		t.Fatal("negotiation mutated the renderer's capabilities")
	}
	// The renderer may name at most 128 adapter entries.
	hello.Components = slices.Repeat([]string{media.Name}, 129)
	if reply := runtime.Handle(t.Context(), command); reply.Error == nil || reply.Error.Code != "protocol" || reply.Contract != nil {
		t.Fatalf("oversized component advertisement was accepted: %+v", reply)
	}
}

func TestRenderingComponentDestinationsAndIdentityAreValidated(t *testing.T) {
	valid := extension.Component{ID: "body", Name: "example.text/v1", Payload: `{"text":"Body"}`}
	for _, components := range [][]extension.Component{
		{valid, valid},
		{{ID: "body", Name: valid.Name, Payload: valid.Payload, Destinations: map[string]string{"detail": "https://external.example/"}}},
		{{ID: "body", Name: valid.Name, Payload: valid.Payload, Destinations: map[string]string{"detail": "/unknown"}}},
		{{ID: "body", Name: "missing/v1", Payload: valid.Payload}},
		{{ID: "body", Name: valid.Name, Payload: `{"text":"` + strings.Repeat("x", extension.MaxComponentPayload) + `"}`}},
	} {
		if _, err := renderingComponentApp(t, components).Render(context.Background(), "/", nil); err == nil {
			t.Fatal("invalid component screen rendered")
		}
	}
}

func TestRenderingComponentCountAndCombinedPayloadAreBounded(t *testing.T) {
	var components []extension.Component
	for index := range 17 {
		components = append(components, extension.Component{ID: fmt.Sprintf("item-%d", index), Name: "example.text/v1", Payload: `{"text":"Small"}`})
	}
	if _, err := renderingComponentApp(t, components[:16]).Render(context.Background(), "/", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := renderingComponentApp(t, components).Render(context.Background(), "/", nil); err == nil {
		t.Fatal("component count was not bounded")
	}
	for index := range 2 {
		components[index].Payload = `{"text":"` + strings.Repeat("x", extension.MaxComponentPayload/2) + `"}`
	}
	if _, err := renderingComponentApp(t, components[:2]).Render(context.Background(), "/", nil); err == nil {
		t.Fatal("combined presentation payload was not bounded")
	}
}

func TestRenderingRequirementsDoNotMutateApplicationDefinitions(t *testing.T) {
	requirements := []nativeui.Requirement{{Capability: "example.text/v1", AllowFallback: true}}
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{textComponentDefinition()}, nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Text", Components: []extension.Component{{ID: "body", Name: "example.text/v1", Payload: `{"text":"Read only"}`}}, Requires: requirements}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	screen, err := app.Render(context.Background(), "/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !requirements[0].AllowFallback || screen.Requires[0].AllowFallback {
		t.Fatal("requirements either mutated application memory or admitted a silent fallback")
	}
}

func TestRenderingComponentActionsValidateAndDispatch(t *testing.T) {
	dispatched := 0
	component := extension.Component{
		ID:           "stage",
		Name:         "example.text/v1",
		Payload:      `{"text":"Active call"}`,
		Destinations: map[string]string{"details": "/detail"},
		Actions:      map[string]string{"leave": "leave_call", "end": "end_call", "open_sheet": "open_detail_sheet"},
	}
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{textComponentDefinition()},
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Stage", Components: []extension.Component{component}}, nil
			},
			Actions: map[string]nativeui.Handle{
				"leave_call": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					dispatched++
					return nativeui.Result{
						Announcement: "Left call.",
						Haptic:       "success",
						Navigation:   &nativeui.Navigation{Kind: "pop", Route: "/detail"},
					}, nil
				},
				"end_call": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					dispatched++
					return nativeui.Result{
						Announcement: "Call ended.",
						Navigation:   &nativeui.Navigation{Kind: "dismiss", Route: "/detail"},
					}, nil
				},
				"open_detail_sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					dispatched++
					return nativeui.Result{
						Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/detail"},
					}, nil
				},
				"unused_route_action": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{}, nil
				},
			},
		},
		nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Detail", Text: "Authorized"}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}

	// Direct App.Dispatch admits component-referenced route actions and rejects unreferenced ones.
	resp, err := app.Dispatch(context.Background(), "/", "leave_call", nil)
	if err != nil {
		t.Fatalf("Dispatch component action: %v", err)
	}
	if resp.Navigation == nil || resp.Navigation.Kind != "pop" || resp.Haptic != "success" || resp.Announcement != "Left call." {
		t.Fatalf("unexpected leave_call response: %+v", resp)
	}
	if _, err := app.Dispatch(context.Background(), "/", "unused_route_action", nil); err == nil {
		t.Fatal("unreferenced route action was admitted without screen or component binding")
	}

	// Full Runtime protocol round-trip: hello -> open -> action -> complete.
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := runtime.Handle(context.Background(), nativeui.Command{
		Version: nativeui.ProtocolVersion,
		Kind:    "hello",
		Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "uikit",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable,
				nativeui.CapabilityEditor:     nativeui.SupportAvailable,
				nativeui.CapabilitySheets:     nativeui.SupportAvailable,
				nativeui.CapabilityHaptics:    nativeui.SupportAvailable,
				"example.text/v1":             nativeui.SupportAvailable,
			},
		},
	})
	if hello.Error != nil {
		t.Fatal(hello.Error)
	}
	opened := runtime.Handle(context.Background(), nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: "/",
	})
	if opened.Error != nil || opened.Screen == nil || len(opened.Screen.Components) != 1 || opened.Screen.Components[0].Actions["leave"] != "leave_call" {
		t.Fatalf("open failed or dropped actions: %+v", opened)
	}
	for _, tc := range []struct {
		reqID, action, navKind string
	}{
		{"req-end", "end_call", "dismiss"},
		{"req-sheet", "open_detail_sheet", "sheet"},
	} {
		act := runtime.Handle(context.Background(), nativeui.Command{
			Version: nativeui.ProtocolVersion, Kind: "action", Connection: hello.Connection,
			Instance: opened.Instance, RequestID: tc.reqID, Action: tc.action,
		})
		if act.Error != nil {
			t.Fatalf("action %s failed: %+v", tc.action, act)
		}
		done := runtime.Handle(context.Background(), nativeui.Command{
			Version: nativeui.ProtocolVersion, Kind: "complete", Connection: hello.Connection,
			Instance: opened.Instance, RequestID: tc.reqID,
		})
		if done.Error != nil || done.Response == nil || done.Response.Navigation == nil || done.Response.Navigation.Kind != tc.navKind {
			t.Fatalf("complete %s failed: %+v", tc.action, done)
		}
	}
	if dispatched != 3 {
		t.Fatalf("dispatched = %d, want 3", dispatched)
	}
}

func TestRenderingComponentActionValidationRules(t *testing.T) {
	noop := func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
	cases := []struct {
		name   string
		screen nativeui.Screen
	}{
		{
			name: "undeclared route action",
			screen: nativeui.Screen{
				Title: "Invalid",
				Components: []extension.Component{{
					ID: "c", Name: "example.text/v1", Payload: `{"text":"x"}`,
					Actions: map[string]string{"leave": "missing_action"},
				}},
			},
		},
		{
			name: "overlap between destinations and actions",
			screen: nativeui.Screen{
				Title: "Overlap",
				Components: []extension.Component{{
					ID: "c", Name: "example.text/v1", Payload: `{"text":"x"}`,
					Destinations: map[string]string{"leave": "/detail"},
					Actions:      map[string]string{"leave": "ok"},
				}},
			},
		},
		{
			name: "collides with list reorder action",
			screen: nativeui.Screen{
				Title: "Reorder",
				List: &nativeui.List{
					ReorderAction: "reorder",
					Rows:          []nativeui.Row{{ID: "r1", Title: "Row 1"}},
				},
				Components: []extension.Component{{
					ID: "c", Name: "example.text/v1", Payload: `{"text":"x"}`,
					Actions: map[string]string{"tap": "reorder"},
				}},
			},
		},
		{
			name: "collides with file drop action",
			screen: nativeui.Screen{
				Title:          "Drop",
				Text:           "Body",
				FileDropAction: "drop_file",
				Actions:        []nativeui.Action{{ID: "drop_file", Label: "Drop"}},
				Components: []extension.Component{{
					ID: "c", Name: "example.text/v1", Payload: `{"text":"x"}`,
					Actions: map[string]string{"tap": "drop_file"},
				}},
			},
		},
		{
			name: "window action has no route handler",
			screen: nativeui.Screen{
				Title:   "Window",
				Text:    "Body",
				Actions: []nativeui.Action{{ID: "open_win", Label: "Window", WindowRoute: "/detail"}},
				Components: []extension.Component{{
					ID: "c", Name: "example.text/v1", Payload: `{"text":"x"}`,
					Actions: map[string]string{"tap": "open_win"},
				}},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, err := nativeui.NewWithExtensions("/", []extension.Definition{textComponentDefinition()},
				nativeui.Route{
					Path: "/",
					Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
						return tc.screen, nil
					},
					Actions: map[string]nativeui.Handle{
						"ok":        noop,
						"reorder":   noop,
						"drop_file": noop,
					},
				},
				nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Detail", Text: "Detail"}, nil
				}},
			)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.Render(context.Background(), "/", nil); err == nil {
				t.Fatalf("expected render failure for %s", tc.name)
			}
		})
	}
}

func TestRenderingComponentActionsInsideViewSlots(t *testing.T) {
	makeApp := func(view nativeui.View) *nativeui.App {
		t.Helper()
		app, err := nativeui.NewWithExtensions("/", []extension.Definition{textComponentDefinition()},
			nativeui.Route{
				Path: "/",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					v := view
					return nativeui.Screen{
						Title: "Slotted",
						View:  &v,
						Components: []extension.Component{{
							ID:      "stage",
							Name:    "example.text/v1",
							Payload: `{"text":"Slotted component"}`,
							Actions: map[string]string{"leave": "leave_call"},
						}},
					}, nil
				},
				Actions: map[string]nativeui.Handle{
					"leave_call": func(context.Context, nativeui.Request) (nativeui.Result, error) {
						return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "pop"}}, nil
					},
				},
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return app
	}

	// Enabled slot admits action.
	if resp, err := makeApp(nativeui.VStack(0, nativeui.SlotNode("stage"))).Dispatch(context.Background(), "/", "leave_call", nil); err != nil || resp.Navigation == nil || resp.Navigation.Kind != "pop" {
		t.Fatalf("enabled slot component action failed: resp=%+v err=%v", resp, err)
	}
	// Disabled slot rejects action.
	disabledSlot := nativeui.SlotNode("stage")
	disabledSlot.Disabled = true
	if _, err := makeApp(nativeui.VStack(0, disabledSlot)).Dispatch(context.Background(), "/", "leave_call", nil); err == nil {
		t.Fatal("disabled slot component action was admitted")
	}
	// Closed non-bound overlay rejects action; open overlay admits it.
	closedOverlay := nativeui.View{Kind: nativeui.ViewOverlay, Open: false, Children: []nativeui.View{nativeui.SlotNode("stage")}}
	if _, err := makeApp(nativeui.VStack(0, closedOverlay)).Dispatch(context.Background(), "/", "leave_call", nil); err == nil {
		t.Fatal("closed overlay slot component action was admitted")
	}
	openOverlay := nativeui.View{Kind: nativeui.ViewOverlay, Open: true, Children: []nativeui.View{nativeui.SlotNode("stage")}}
	if resp, err := makeApp(nativeui.VStack(0, openOverlay)).Dispatch(context.Background(), "/", "leave_call", nil); err != nil || resp.Navigation == nil || resp.Navigation.Kind != "pop" {
		t.Fatalf("open overlay slot component action failed: resp=%+v err=%v", resp, err)
	}
}
