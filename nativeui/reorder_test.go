package nativeui_test

import (
	"context"
	"fmt"
	"maps"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func reorderScreen() nativeui.Screen {
	return nativeui.Screen{Title: "Steps", List: &nativeui.List{ReorderAction: "move", Rows: []nativeui.Row{
		{ID: "a", Title: "First", Destination: "/steps"},
		{ID: "b", Title: "Second", Destination: "/steps"},
		{ID: "c", Title: "Third", Destination: "/steps"},
		{ID: "d", Title: "Disabled", Disabled: true},
	}}}
}

func reorderApp(t *testing.T, render nativeui.Render, move nativeui.Handle) *nativeui.App {
	t.Helper()
	app, err := nativeui.New("/steps", nativeui.Route{Path: "/steps", Screen: render, Actions: map[string]nativeui.Handle{"move": move}})
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func TestListReorderDefinition(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*nativeui.Screen)
	}{
		{"missing row ID", func(s *nativeui.Screen) { s.List.Rows[0].ID = "" }},
		{"duplicate row ID", func(s *nativeui.Screen) { s.List.Rows[0].ID = s.List.Rows[1].ID }},
		{"unregistered action", func(s *nativeui.Screen) { s.List.ReorderAction = "unknown" }},
		{"screen action alias", func(s *nativeui.Screen) { s.Actions = []nativeui.Action{{ID: "move", Label: "Move"}} }},
		{"row action alias", func(s *nativeui.Screen) {
			s.List.Rows[0].TrailingActions = []nativeui.RowAction{{ID: "move", Label: "Move"}}
		}},
		{"ordered subset", func(s *nativeui.Screen) { s.List.Paging = &nativeui.Paging{Key: "page", Label: "More"} }},
		{"sections", func(s *nativeui.Screen) {
			s.List.Sections = []nativeui.ListSection{{ID: "all", Header: "All steps", Rows: s.List.Rows}}
			s.List.Rows = nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := reorderApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				screen := reorderScreen()
				tc.edit(&screen)
				return screen, nil
			}, func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil })
			if _, err := app.Render(t.Context(), "/steps", nil); err == nil {
				t.Fatal("invalid reorder definition rendered")
			}
		})
	}
}

func TestRuntimeListReorderChecksDisplayedAndCurrentOrder(t *testing.T) {
	screen := reorderScreen()
	var received []map[string]string
	app := reorderApp(t, func(ctx context.Context, request nativeui.Request) (nativeui.Screen, error) {
		return screen, nil
	}, func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
		received = append(received, maps.Clone(req.Values))
		return nativeui.Result{Announcement: "Moved"}, nil
	})
	if _, err := app.Render(t.Context(), "/steps", map[string]string{"moveAfter": "b"}); err == nil {
		t.Fatal("render accepted a move target as a screen value")
	}
	r, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	open := func(support nativeui.Support) nativeui.Command {
		t.Helper()
		hello := r.Handle(t.Context(), nativeui.Command{Kind: "hello", Version: 1, Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "win32", Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
				nativeui.CapabilityListReorder: support,
			},
		}})
		opened := r.Handle(t.Context(), nativeui.Command{Kind: "open", Version: 1, Connection: hello.Connection, Route: "/steps"})
		if hello.Error != nil || opened.Error != nil {
			t.Fatalf("hello %v, open %v", hello.Error, opened.Error)
		}
		return nativeui.Command{Kind: "action", Version: 1, Connection: hello.Connection, Instance: opened.Instance, Action: "move"}
	}
	valid := map[string]string{"row": "b", "moveBefore": "a"}
	unsupported := open(nativeui.SupportUnavailable)
	unsupported.RequestID, unsupported.Values = "unsupported", valid
	if reply := r.Handle(t.Context(), unsupported); reply.Error == nil || reply.Error.Code != "unsupported" {
		t.Fatalf("unavailable move dispatched: %+v", reply)
	}
	command := open(nativeui.SupportAvailable)
	for i, inputs := range []map[string]string{
		nil,
		{"row": "a", "moveBefore": "b"},
		{"row": "c", "moveAfter": "d"},
		{"row": "d", "moveBefore": "c"},
		{"row": "missing", "moveAfter": "a"},
		{"row": "b", "moveBefore": "c"},
		{"row": "b", "moveBefore": "a", "moveAfter": "c"},
		// Move down must name the row below, not any row.
		{"row": "a", "moveAfter": "c"},
		// An empty neighbor matches the missing neighbor at either end.
		{"row": "a", "moveBefore": ""},
		{"row": "c", "moveAfter": ""},
	} {
		command.RequestID, command.Values = fmt.Sprint(i), inputs
		if reply := r.Handle(t.Context(), command); reply.Error == nil || reply.Error.Code != "conflict" || len(received) != 0 {
			t.Fatalf("invalid move %v: %+v, called %v", inputs, reply.Error, received)
		}
	}

	// A move that matches the displayed rows becomes stale in Go.
	screen = reorderScreen()
	screen.List.Rows[0], screen.List.Rows[2] = screen.List.Rows[2], screen.List.Rows[0]
	command.RequestID, command.Values = "stale", valid
	if reply := r.Handle(t.Context(), command); reply.Error == nil || reply.Error.Code != "conflict" || len(received) != 0 {
		t.Fatalf("stale neighbor: %+v, called %v", reply.Error, received)
	}
	screen = reorderScreen()
	screen.List.Rows = append(screen.List.Rows[:1], screen.List.Rows[2:]...)
	command.RequestID = "removed"
	if reply := r.Handle(t.Context(), command); reply.Error == nil || reply.Error.Code != "conflict" || len(received) != 0 {
		t.Fatalf("removed row: %+v, called %v", reply.Error, received)
	}
	// A previously authorized ID cannot become a different kind of action.
	screen = reorderScreen()
	screen.List.Rows[0], screen.List.Rows[2] = screen.List.Rows[2], screen.List.Rows[0]
	screen.List.ReorderAction = ""
	screen.List.Rows[1].LeadingActions = []nativeui.RowAction{{ID: "move", Label: "Another action"}}
	command.RequestID = "revoked"
	if reply := r.Handle(t.Context(), command); reply.Error == nil || reply.Error.Code != "forbidden" || len(received) != 0 {
		t.Fatalf("revoked move: %+v, called %v", reply.Error, received)
	}
	screen = reorderScreen()
	command.RequestID = "valid"
	for range 2 {
		if reply := r.Handle(t.Context(), command); reply.Error != nil {
			t.Fatal(reply.Error)
		}
	}
	command.Kind = "complete"
	if reply := r.Handle(t.Context(), command); reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "Moved" {
		t.Fatalf("move did not complete: %+v", reply)
	}
	if len(received) != 1 || !maps.Equal(received[0], valid) {
		t.Fatalf("handler received %v", received)
	}
}

func TestListReorderHandlerMayOnlyAnnounce(t *testing.T) {
	valid := map[string]string{"row": "b", "moveBefore": "a"}
	for _, tc := range []struct {
		name   string
		result nativeui.Result
		ok     bool
	}{
		{"announcement", nativeui.Result{Announcement: "Moved Second up"}, true},
		{"nothing", nativeui.Result{}, true},
		{"navigation", nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/steps"}}, false},
		{"saved", nativeui.Result{Saved: &nativeui.SavedState{Route: "/steps"}}, false},
		{"share", nativeui.Result{Share: "Second", Announcement: "Moved"}, false},
		{"haptic", nativeui.Result{Haptic: "success"}, false},
		{"clear draft", nativeui.Result{ClearDraft: true, Announcement: "Moved"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := reorderApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return reorderScreen(), nil
			}, func(context.Context, nativeui.Request) (nativeui.Result, error) { return tc.result, nil })
			response, err := app.Dispatch(t.Context(), "/steps", "move", valid)
			if tc.ok && (err != nil || response.Announcement != tc.result.Announcement) {
				t.Fatalf("announcement-only move: %+v, %v", response, err)
			}
			if !tc.ok && err == nil {
				t.Fatalf("a reorder handler returned %+v without an error", tc.result)
			}
		})
	}
}
