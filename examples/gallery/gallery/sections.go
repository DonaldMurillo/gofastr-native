package gallery

import (
	"context"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func sectionedRoute(called func(string)) nativeui.Route {
	const path = "/lists/sections"
	var mu sync.Mutex
	var reversed, filed bool
	return nativeui.Route{Path: path, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		called(path + " screen")
		mu.Lock()
		defer mu.Unlock()
		todo := nativeui.ListSection{ID: "todo", Header: "To do", Rows: []nativeui.Row{
			{ID: "agenda", Title: "Send agenda", Destination: "/lists/rows/2"},
		}}
		done := nativeui.ListSection{ID: "done", Header: "Done", Rows: []nativeui.Row{
			{ID: "venue", Title: "Book venue", Destination: "/lists/rows/3"},
		}}
		row := nativeui.Row{ID: "budget", Title: "Review budget", Destination: "/lists/rows/1"}
		if filed {
			done.Rows = append(done.Rows, row)
		} else {
			row.TrailingActions = []nativeui.RowAction{{ID: "done", Label: "Mark done"}}
			todo.Rows = append([]nativeui.Row{row}, todo.Rows...)
		}
		sections := []nativeui.ListSection{todo, done}
		if reversed {
			sections[0], sections[1] = sections[1], sections[0]
		}
		return nativeui.Screen{
			Title:   "Sectioned list",
			Prompt:  "Select up to two tasks. Reverse sections to see which tasks stay selected.",
			Actions: []nativeui.Action{{ID: "reverse", Label: "Reverse sections", Icon: nativeui.IconRefresh}},
			List:    &nativeui.List{Sections: sections, Selection: &nativeui.Selection{Key: "selected", Maximum: 2}},
		}, nil
	}, Actions: map[string]nativeui.Handle{
		"reverse": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			called(path + " reverse")
			mu.Lock()
			defer mu.Unlock()
			reversed = !reversed
			return nativeui.Result{}, nil
		},
		"done": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			called(path + " done")
			mu.Lock()
			defer mu.Unlock()
			filed = true
			return nativeui.Result{Announcement: "Review budget moved to Done."}, nil
		},
	}}
}
