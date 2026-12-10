package gallery

import (
	"context"
	"slices"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func reorderRoutes(called func(string)) []nativeui.Route {
	var mu sync.Mutex
	list := nativeui.List{ReorderAction: "move", Rows: []nativeui.Row{
		{ID: "plan", Title: "Plan the route", Destination: "/lists/reorder/plan"},
		{ID: "pack", Title: "Pack supplies", Destination: "/lists/reorder/pack"},
		{ID: "meet", Title: "Arrange a meeting place", Destination: "/lists/reorder/meet"},
		{ID: "archived", Title: "Archived step", Disabled: true},
	}}
	index := func(id string) int {
		return slices.IndexFunc(list.Rows, func(row nativeui.Row) bool { return row.ID == id })
	}
	return []nativeui.Route{
		{Path: "/lists/reorder", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			called("/lists/reorder screen")
			mu.Lock()
			defer mu.Unlock()
			screenList := list
			screenList.Rows = slices.Clone(list.Rows)
			return nativeui.Screen{Title: "Reorder a list", Prompt: "On Windows, select a step and choose Move up or Move down. Open a step to write a draft.",
				Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityListReorder}}, List: &screenList}, nil
		}, Actions: map[string]nativeui.Handle{"move": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			called("/lists/reorder move")
			mu.Lock()
			defer mu.Unlock()
			id, neighbor, offset := request.Values["row"], request.Values["moveBefore"], -1
			if neighbor == "" {
				neighbor, offset = request.Values["moveAfter"], 1
			}
			if neighbor == "" || list.MoveNeighbor(id, offset) != neighbor {
				return nativeui.Result{}, &nativeui.ActionError{Code: "conflict", Message: "The order changed. Select a step and try again."}
			}
			from := index(id)
			to := from + offset
			list.Rows[from], list.Rows[to] = list.Rows[to], list.Rows[from]
			return nativeui.Result{Announcement: "Moved " + list.Rows[to].Title + "."}, nil
		}}},
		{Path: "/lists/reorder/{id}", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
			called("/lists/reorder/{id} screen")
			mu.Lock()
			defer mu.Unlock()
			id := request.Params["id"]
			i := index(id)
			if i < 0 || list.Rows[i].Disabled {
				return nativeui.Screen{}, &nativeui.ActionError{Code: "not_found", Message: "That step is unavailable."}
			}
			return nativeui.Screen{Title: list.Rows[i].Title, Requires: editor(),
				Form: &nativeui.Form{
					Fields: []nativeui.Field{{Key: "note", Label: "Step notes", Kind: "multiline"}},
					Draft: &nativeui.Draft{Key: "gallery-step-" + id, Changed: "Draft saved on this device.",
						Restored: "Restored your step draft.", BackLabel: "Back", Title: "Keep this draft?",
						Message: "Your step notes are stored on this device.", KeepEditing: "Keep editing",
						KeepDraft: "Keep draft", Discard: "Discard"},
				}}, nil
		}},
	}
}
