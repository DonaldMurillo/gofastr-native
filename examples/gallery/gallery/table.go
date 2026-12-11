package gallery

import (
	"context"
	"strconv"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func tableRoute(demo *state, called func(string)) nativeui.Route {
	const route = "/gallery/table"
	return nativeui.Route{
		Path: route,
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			called(route + " screen")
			demo.mu.Lock()
			tape := strconv.Itoa(4 + demo.tableRefresh%11)
			demo.mu.Unlock()
			return nativeui.Screen{
				Title:   "Stock counts",
				Prompt:  "Sort by item or count. Select a row and press Enter to open its note.",
				Actions: []nativeui.Action{{ID: "refresh", Label: "Refresh counts", Icon: nativeui.IconRefresh}},
				Table: &nativeui.Table{
					Columns: []nativeui.TableColumn{
						{ID: "item", Label: "Item", Sort: nativeui.TableSortText},
						{ID: "count", Label: "Count", Sort: nativeui.TableSortInteger},
						{ID: "unit", Label: "Unit"},
					},
					Rows: []nativeui.TableRow{
						{ID: "boxes", Cells: []string{"Boxes", "10", "packs"}, Destination: route + "/boxes"},
						{ID: "labels", Cells: []string{"Labels", "2", "sheets"}, Destination: route + "/labels"},
						{ID: "tape", Cells: []string{"Tape", tape, "rolls"}, Destination: route + "/tape"},
					},
					Selection: &nativeui.Selection{Key: "item"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{"refresh": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			called(route + " refresh")
			demo.mu.Lock()
			demo.tableRefresh++
			demo.mu.Unlock()
			return nativeui.Result{}, nil
		}},
	}
}

func tableDetailRoute(called func(string)) nativeui.Route {
	const route = "/gallery/table/{id}"
	return nativeui.Route{Path: route, Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
		called(route + " screen")
		id := req.Params["id"]
		title := map[string]string{"boxes": "Boxes", "labels": "Labels", "tape": "Tape"}[id]
		if title == "" {
			return nativeui.Screen{}, &nativeui.ActionError{Code: "not_found", Message: "This item is unavailable."}
		}
		return nativeui.Screen{Title: title, Requires: editor(), Form: &nativeui.Form{
			Fields: []nativeui.Field{{Key: "note", Label: "Stock note", Kind: "multiline"}},
			Draft:  &nativeui.Draft{Key: "stock-note-" + id},
		}}, nil
	}}
}
