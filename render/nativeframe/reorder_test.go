package nativeframe

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

func TestControllerListReorderWaitsForPendingWork(t *testing.T) {
	var blocked bool
	moves := 0
	rows := []nativeui.Row{
		{ID: "a", Title: "Alpha", Destination: "/steps/a"},
		{ID: "b", Title: "Beta", Destination: "/steps/b"},
		{ID: "c", Title: "Gamma", Destination: "/steps/c"},
	}
	noop := func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
	app, err := nativeui.New("/steps", nativeui.Route{
		Path: "/steps",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			screen := nativeui.Screen{Title: "Steps", Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityListReorder}},
				Actions: []nativeui.Action{{ID: "refresh", Label: "Refresh"}, {ID: "ask", Label: "Ask"}, {ID: "about", Label: "About"}},
				List:    &nativeui.List{ReorderAction: "move", Rows: slices.Clone(rows)}}
			if blocked {
				// The runtime admits the fallback, but the renderer blocks the screen.
				screen.Requires = append(screen.Requires, nativeui.Requirement{Capability: nativeui.CapabilityCamera, AllowFallback: true})
			}
			return screen, nil
		},
		Actions: map[string]nativeui.Handle{
			"move": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				moves++
				return nativeui.Result{Announcement: "Moved"}, nil
			},
			"refresh": noop,
			"ask": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Presentation: &nativeui.Presentation{ID: "confirm", Kind: nativeui.PresentationConfirmation, Title: "Continue?",
					Choices: []nativeui.PresentationChoice{{ID: "yes", Label: "Continue"}, {ID: "cancel", Label: "Cancel", Role: "cancel"}}, Dismissible: true}}, nil
			},
			"about": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/about"}}, nil
			},
		},
		Presentations: map[string]nativeui.Respond{
			"confirm": func(context.Context, nativeui.Request, nativeui.PresentationResult) (nativeui.Result, error) {
				return nativeui.Result{}, nil
			},
		},
	}, nativeui.Route{
		Path: "/steps/{id}",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Step", Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityEditor}},
				Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "note", Label: "Notes", Kind: "multiline"}},
					Draft: &nativeui.Draft{Key: "steps-draft", Changed: "Draft saved.", Restored: "Draft restored.", BackLabel: "Back",
						Title: "Keep this draft?", Message: "Your notes are stored on this device.", KeepEditing: "Keep editing",
						KeepDraft: "Keep draft", Discard: "Discard"}}}, nil
		},
	}, nativeui.Route{
		Path: "/about",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "About", Text: "Steps run in order."}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityListReorder] = nativeui.SupportAvailable
	renderer.Capabilities[nativeui.CapabilityCamera] = nativeui.SupportFallback
	surface := &recorder{}
	q := &queue{}
	c := NewController(renderer, App{Name: "Steps", ID: "dev.example.steps", Root: app.Root,
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return runtime.CommandJSON(t.Context(), payload) },
	}, surface, q.run)
	c.Start(t.TempDir())
	q.drain(t)
	t.Cleanup(func() {
		q.drain(t) // Shutdown waits for queued calls.
		_ = c.Shutdown()
	})

	pane := c.Frame(true).Panes[0]
	if !c.PickReorderRow(pane.Level, pane.Key, "b") {
		t.Fatal("selecting Beta was refused")
	}
	if list := c.Frame(true).Panes[0].List; list.MoveUp == nil || list.MoveDown == nil {
		t.Fatalf("Beta offered no moves when idle: %+v", list)
	}
	// refused checks the list while something else is pending. The move
	// target comes from the session, so a frame that hides it still tests
	// the controller's own refusal.
	refused := func(state string, frameHidesMoves bool) {
		t.Helper()
		pane := c.Frame(true).Panes[0]
		if list := pane.List; frameHidesMoves && list != nil && (list.MoveUp != nil || list.MoveDown != nil) {
			t.Errorf("%s: the frame offered a move: %+v", state, list)
		}
		target := c.at(0).moveTarget(0, -1)
		if target == nil {
			t.Fatalf("%s: Beta lost its move target", state)
		}
		depth := c.Depth()
		if c.MoveRow(*target) {
			t.Fatalf("%s: a move was admitted", state)
		}
		if c.PickReorderRow(pane.Level, pane.Key, "c") {
			t.Errorf("%s: another row was selected", state)
		}
		c.OpenReorderRow(pane.Level, pane.Key, "b")
		if c.Depth() != depth || c.waiting != nil {
			t.Errorf("%s: the selected row opened or queued an open", state)
		}
	}

	c.Action(0, "refresh")
	refused("an action is running", true)
	q.drain(t)

	surface.choose = func(PresentView) (string, []string) {
		refused("a presentation is open", true)
		return "cancel", nil
	}
	c.Action(0, "ask")
	q.drain(t)
	surface.choose = nil
	if len(surface.presented) != 1 {
		t.Fatalf("expected one presentation, got %d (status %q, alerts %v, pane %+v)", len(surface.presented), c.Frame(true).Status, surface.alerts, c.Frame(true).Panes[0])
	}

	c.Action(0, "about")
	q.drain(t)
	if c.Frame(true).Sheet == nil {
		t.Fatal("expected the About sheet")
	}
	refused("a sheet is open", true)
	c.CloseSheet()
	q.drain(t)

	pane = c.Frame(true).Panes[0]
	c.OpenReorderRow(pane.Level, pane.Key, "b")
	q.drain(t)
	if c.Depth() != 2 {
		t.Fatal("Beta did not open")
	}
	c.Edit(1, "note", "Unsaved notes")
	surface.asking = func() { refused("a leave prompt is open", true) }
	c.Back()
	q.drain(t)
	surface.asking = nil
	if len(surface.prompts) != 1 || c.Depth() != 2 {
		t.Fatalf("expected the leave prompt to keep the detail: prompts %d, depth %d", len(surface.prompts), c.Depth())
	}

	if moves != 0 {
		t.Fatalf("%d moves reached Go while work was pending", moves)
	}
	pane = c.Frame(true).Panes[0]
	if pane.List.Selected != 1 || pane.List.MoveUp == nil || !c.MoveRow(*pane.List.MoveUp) {
		t.Fatalf("the idle list refused Beta's move: %+v", pane.List)
	}
	q.drain(t)
	if moves != 1 {
		t.Fatalf("the idle move reached Go %d times", moves)
	}

	// A reread can require a capability the renderer only offers as a
	// fallback. The screen is then blocked, and so are its moves. The
	// detail closes first, so the list is the top screen.
	surface.answer = "discard"
	c.Back()
	q.drain(t)
	if c.Depth() != 1 {
		t.Fatalf("discarding the draft left depth %d", c.Depth())
	}
	blocked = true
	c.Action(0, "refresh")
	q.drain(t)
	if c.renderer.blocked(c.at(0).screen) == "" {
		t.Fatal("the reread list is not blocked")
	}
	refused("the screen needs a capability the renderer lacks", true)
	if moves != 1 {
		t.Fatalf("a blocked list moved a row: %d moves", moves)
	}
}

func TestControllerListReorderKeepsSelectionAndDraft(t *testing.T) {
	app, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityListReorder] = nativeui.SupportAvailable
	surface := &recorder{}
	c := NewController(renderer, App{Name: "Gallery", Root: app.Root,
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return runtime.CommandJSON(t.Context(), payload) },
	}, surface, inline)
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	c.OpenTab(1)
	lists := c.Frame(true).Panes[0]
	c.OpenRow(lists.Level, slices.IndexFunc(lists.List.Rows, func(row RowView) bool { return row.ID == "reorder" }))

	pane := c.Frame(true).Panes[0]
	if !pane.List.Reorder || pane.List.MoveUp != nil || pane.List.MoveDown != nil {
		t.Fatalf("initial list: %+v", pane.List)
	}
	c.PickReorderRow(pane.Level, pane.Key, "pack")
	c.OpenReorderRow(pane.Level, pane.Key, "pack")
	detail := c.at(pane.Level + 1)
	c.Edit(pane.Level+1, "note", "Draft kept during moves")
	pane = c.Frame(true).Panes[0]
	if pane.List.MoveUp == nil {
		t.Fatal("move up is missing for Pack")
	}
	old := *pane.List.MoveUp
	c.Frame(false)
	if c.MoveRow(old) {
		t.Fatal("a list hidden behind its detail admitted a move")
	}
	c.Frame(true)
	if !c.MoveRow(old) {
		t.Fatal("displayed move refused")
	}
	frame := c.Frame(true)
	pane = frame.Panes[0]
	if list := pane.List; list.Selected != 0 || list.Rows[0].ID != "pack" || list.MoveUp != nil || list.MoveDown == nil {
		t.Fatalf("moved list: %+v", list)
	}
	// Screen readers hear the handler's announcement as the status.
	if frame.Status != "Moved Pack supplies." {
		t.Fatalf("move status %q, want the Gallery's announcement", frame.Status)
	}
	if c.at(pane.Level+1) != detail || detail.row != 0 || !detail.dirty() || detail.values["note"] != "Draft kept during moves" {
		t.Fatalf("detail was replaced or lost edits: %+v", detail)
	}
	if c.MoveRow(old) {
		t.Fatal("old frame's move survived the reload")
	}
	if c.PickReorderRow(pane.Level, lists.Key, "meet") {
		t.Fatal("old pane key selected another row")
	}
	if !c.MoveRow(*pane.List.MoveDown) {
		t.Fatal("move down was refused")
	}
	pane = c.Frame(true).Panes[0]
	if pane.List.Selected != 1 || pane.List.Rows[1].ID != "pack" || detail.row != 1 {
		t.Fatalf("move down lost identity: list %+v, detail row %d", pane.List, detail.row)
	}

	// A Go mutation swaps the visible neighbor after the list was opened.
	_, err = app.Dispatch(t.Context(), pane.Route, "move", map[string]string{"row": "meet", "moveBefore": "pack"})
	if err != nil {
		t.Fatal(err)
	}
	if !c.MoveRow(*pane.List.MoveUp) {
		t.Fatal("the displayed move never reached Go for reauthorization")
	}
	frame = c.Frame(true)
	pane = frame.Panes[0]
	if pane.List.Selected != 2 || pane.List.Rows[2].ID != "pack" || pane.List.MoveDown != nil || frame.Status == "" ||
		c.at(pane.Level+1) != detail || detail.values["note"] != "Draft kept during moves" || len(surface.alerts) != 0 {
		t.Fatalf("stale move did not refresh in place: list %+v, status %q, alerts %v", pane.List, frame.Status, surface.alerts)
	}
}

func TestHelloDowngradesLegacySectionedListAndReorder(t *testing.T) {
	cases := []struct {
		name     string
		rejected []nativeui.Capability
	}{
		{name: "rejects sectioned-list", rejected: []nativeui.Capability{nativeui.CapabilitySectionedList}},
		{name: "rejects list-reorder", rejected: []nativeui.Capability{nativeui.CapabilityListReorder}},
		{name: "rejects both", rejected: []nativeui.Capability{nativeui.CapabilitySectionedList, nativeui.CapabilityListReorder}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := framefixture.New(t)
			app := appOf(f)
			var attempts []map[nativeui.Capability]nativeui.Support
			app.Command = func(payload string) (string, error) {
				var command nativeui.Command
				if err := json.Unmarshal([]byte(payload), &command); err != nil {
					t.Fatal(err)
				}
				if command.Kind == "hello" && command.Hello != nil {
					attempts = append(attempts, maps.Clone(command.Hello.Capabilities))
					for _, cap := range tc.rejected {
						if _, ok := command.Hello.Capabilities[cap]; ok {
							reply := nativeui.Reply{
								Version: nativeui.ProtocolVersion,
								Error:   &nativeui.ActionError{Code: "protocol", Message: fmt.Sprintf("nativeui: invalid capability %q", cap)},
							}
							encoded, err := json.Marshal(reply)
							return string(encoded), err
						}
					}
				}
				return f.Command(payload)
			}
			callerCaps := maps.Clone(testRenderer.Capabilities)
			callerCaps[nativeui.CapabilitySectionedList] = nativeui.SupportAvailable
			callerCaps[nativeui.CapabilityListReorder] = nativeui.SupportAvailable
			r := testRenderer
			r.Capabilities = callerCaps

			surface := &recorder{}
			c := NewController(r, app, surface, inline)
			c.Start(t.TempDir())
			t.Cleanup(func() { _ = c.Shutdown() })
			if !c.Started() || len(surface.alerts) != 0 {
				t.Fatalf("start failed: started=%v alerts=%v", c.Started(), surface.alerts)
			}
			if len(attempts) != len(tc.rejected)+1 {
				t.Fatalf("hello attempts = %d, want %d", len(attempts), len(tc.rejected)+1)
			}
			finalCaps := attempts[len(attempts)-1]
			for _, cap := range tc.rejected {
				if _, ok := finalCaps[cap]; ok {
					t.Errorf("final hello still advertised %s: %v", cap, finalCaps)
				}
				if _, ok := c.renderer.Capabilities[cap]; ok {
					t.Errorf("controller renderer still advertises %s after downgrade", cap)
				}
			}
			// The caller's capability map must remain untouched.
			if callerCaps[nativeui.CapabilitySectionedList] != nativeui.SupportAvailable ||
				callerCaps[nativeui.CapabilityListReorder] != nativeui.SupportAvailable {
				t.Fatalf("caller capability map was mutated: %v", callerCaps)
			}
		})
	}
}

func TestControllerMoveAnyRow(t *testing.T) {
	app, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	r := testRenderer
	r.Capabilities = maps.Clone(r.Capabilities)
	r.Capabilities[nativeui.CapabilityListReorder] = nativeui.SupportAvailable
	surface := &recorder{}
	c := NewController(r, App{Name: "Gallery", Root: app.Root,
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return runtime.CommandJSON(t.Context(), payload) },
	}, surface, inline)
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	c.OpenTab(1)
	lists := c.Frame(false).Panes[0]
	c.OpenRow(lists.Level, slices.IndexFunc(lists.List.Rows, func(row RowView) bool { return row.ID == "reorder" }))

	pane := c.Frame(false).Panes[0]
	if pane.List == nil || !pane.List.Reorder {
		t.Fatalf("reorder list: %+v", pane.List)
	}
	if got := pane.List.RowMoves["plan"]; got.Up != nil || got.Down == nil || got.Down.Row() != "plan" || got.Down.Neighbor() != "pack" || got.Down.MoveKey() != "moveAfter" {
		t.Fatalf("plan moves: %+v", got)
	}
	if got := pane.List.RowMoves["pack"]; got.Up == nil || got.Up.Neighbor() != "plan" || got.Up.MoveKey() != "moveBefore" || got.Down == nil || got.Down.Neighbor() != "meet" || got.Down.MoveKey() != "moveAfter" {
		t.Fatalf("pack moves: %+v", got)
	}
	if got := pane.List.RowMoves["meet"]; got.Up == nil || got.Up.Neighbor() != "pack" || got.Down != nil {
		t.Fatalf("meet moves (adjacent to disabled row): %+v", got)
	}
	if _, ok := pane.List.RowMoves["archived"]; ok {
		t.Fatalf("disabled row should have no moves: %+v", pane.List.RowMoves["archived"])
	}
	// Move "pack" up directly without pre-selecting it.
	target := *pane.List.RowMoves["pack"].Up
	if !c.MoveAnyRow(target) {
		t.Fatal("MoveAnyRow refused valid target")
	}
	after := c.Frame(false)
	if after.Panes[0].List.Rows[0].ID != "pack" || after.Panes[0].List.Selected != 0 || after.Status != "Moved Pack supplies." {
		t.Fatalf("after MoveAnyRow: rows=%+v selected=%d status=%q", after.Panes[0].List.Rows, after.Panes[0].List.Selected, after.Status)
	}
	// Stale target from previous frame is refused.
	if c.MoveAnyRow(target) {
		t.Fatal("stale MoveAnyRow target was admitted")
	}
}
