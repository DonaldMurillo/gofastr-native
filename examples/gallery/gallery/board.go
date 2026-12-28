package gallery

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strings"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

type boardCard struct{ ID, Title, Note string }

type boardColumn struct {
	ID, Title string
	Cards     []boardCard
}

// boardCardNode is the node ID of a card. The renderer names a drop's
// neighbors by node ID, so the handler turns them back into card IDs.
func boardCardNode(id string) string { return "card-" + id }

// boardMark is a small generated picture: three bars, like columns.
func boardMark() string {
	picture := image.NewRGBA(image.Rect(0, 0, 24, 24))
	for x := 0; x < 24; x++ {
		for y := 0; y < 24; y++ {
			if x%8 < 6 && y >= 4+x/8*4 && y < 20 {
				picture.Set(x, y, color.RGBA{R: 0x2F, G: 0x6F, B: 0xED, A: 0xFF})
			}
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, picture); err != nil {
		panic(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes())
}

func newBoard() []boardColumn {
	columns := []boardColumn{{ID: "todo", Title: "To do"}, {ID: "doing", Title: "Doing"}, {ID: "review", Title: "Review"}, {ID: "done", Title: "Done"}}
	for number := 1; number <= 30; number++ {
		columns[0].Cards = append(columns[0].Cards, boardCard{ID: fmt.Sprintf("t%02d", number), Title: fmt.Sprintf("Task %d", number), Note: "Hold to move"})
	}
	columns[1].Cards = []boardCard{{ID: "d01", Title: "Draft the plan", Note: "In progress"}, {ID: "d02", Title: "Call the venue", Note: "In progress"}, {ID: "d03", Title: "Order supplies", Note: "In progress"}}
	columns[3].Cards = []boardCard{{ID: "f01", Title: "Pick a date", Note: "Finished"}, {ID: "f02", Title: "Invite the team", Note: "Finished"}}
	return columns
}

// boardRoutes shows a card board: columns side by side, cards moved between
// and inside them by a held drag or by the Move card action. Go owns the
// order. A drop names the cards on either side and the handler fits the card
// between whichever of them it still has.
func boardRoutes(called func(string)) []nativeui.Route {
	const path = "/lists/board"
	var mu sync.Mutex
	columns := newBoard()
	failNext := false
	tk := nativeui.LightTokens()
	mark := boardMark()
	find := func(id string) (column, index int) {
		for column := range columns {
			if index := slices.IndexFunc(columns[column].Cards, func(card boardCard) bool { return card.ID == id }); index >= 0 {
				return column, index
			}
		}
		return -1, -1
	}
	card := func(item boardCard) nativeui.View {
		return tk.Card(tk.Body(item.Title), tk.Caption(item.Note)).
			Named(boardCardNode(item.ID)).
			A11yLabel(item.Title).
			OnTap("open", nativeui.TapParam("card", item.ID)).
			Draggable(item.ID, nativeui.DragHoldDelay(350), nativeui.DragSnapshotSource(), nativeui.DragEdgeScroll(),
				nativeui.DragPreview(item.Title, tk.Accent),
				nativeui.DragMoveLabels("Move card", "Put card back", "Card picked up. Go to another card and choose Drop before or Drop after, or choose a column."))
	}
	column := func(item boardColumn) nativeui.View {
		cards := nativeui.VStack(tk.SpaceSM, nativeui.MapViews(item.Cards, func(_ int, each boardCard) nativeui.View { return card(each) })...).
			Named("cards-"+item.ID).MinSize(0, 48)
		return nativeui.VStack(tk.SpaceSM, tk.Headline(fmt.Sprintf("%s (%d)", item.Title, len(item.Cards))), cards).
			Named("column-"+item.ID).
			A11yLabel(item.Title).
			Width(232).Padding(tk.SpaceSM).Bg(tk.SurfaceElevated).Radius(tk.RadiusLG).
			DropTarget("move", nativeui.DropParam("column", item.ID), nativeui.DropHighlight(tk.Accent),
				nativeui.DropAtPositions(nativeui.DropPositions{ContainerID: "cards-" + item.ID, IndicatorHex: tk.Accent,
					BeforeLabel: "Drop before this card", AfterLabel: "Drop after this card"}))
	}
	return []nativeui.Route{
		{Path: path, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			called(path + " screen")
			mu.Lock()
			defer mu.Unlock()
			root := nativeui.ScrollView("vertical", nativeui.VStack(tk.SpaceMD,
				nativeui.HStack(tk.SpaceMD,
					nativeui.ImageView(mark).Named("board-mark").Size(32, 32).PlaceholderColor(tk.Border),
					tk.Muted("Hold a card to lift it, then drag it to a place in any column. Tap a card to open it.").Flex(1)).AlignItems("center"),
				nativeui.Switch("Refuse the next move", failNext, "refuse-next"),
				nativeui.ScrollView("horizontal", nativeui.HStack(tk.SpaceMD,
					nativeui.MapViews(columns, func(_ int, each boardColumn) nativeui.View { return column(each) })...).AlignItems("top")).Named("board-columns"),
			).Padding(tk.SpaceLG)).Named("board-page")
			return nativeui.Screen{Title: "Card board", View: &root, Theme: tk.ScreenTheme(false),
				Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityView}}}, nil
		}, Actions: map[string]nativeui.Handle{
			"move": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				called(path + " move")
				mu.Lock()
				defer mu.Unlock()
				placement := nativeui.DropPlacementFrom(request.Values)
				from, index := find(placement.Payload)
				to := slices.IndexFunc(columns, func(each boardColumn) bool { return each.ID == request.Values["column"] })
				if from < 0 || to < 0 {
					return nativeui.Result{}, &nativeui.ActionError{Code: "conflict", Message: "That card or column is gone. The board is up to date."}
				}
				if failNext {
					failNext = false
					return nativeui.Result{}, &nativeui.ActionError{Code: "conflict", Message: "That move was refused. The card is back where it was."}
				}
				moved := columns[from].Cards[index]
				columns[from].Cards = slices.Delete(columns[from].Cards, index, index+1)
				ids := make([]string, len(columns[to].Cards))
				for i, each := range columns[to].Cards {
					ids[i] = boardCardNode(each.ID)
				}
				at := slices.Index(placement.Insert(ids, boardCardNode(moved.ID)), boardCardNode(moved.ID))
				columns[to].Cards = slices.Insert(columns[to].Cards, at, moved)
				return nativeui.Result{Announcement: fmt.Sprintf("Moved %s to %s, place %d.", moved.Title, columns[to].Title, at+1)}, nil
			},
			"open": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				called(path + " open")
				mu.Lock()
				defer mu.Unlock()
				if column, _ := find(request.Values["card"]); column < 0 {
					return nativeui.Result{}, &nativeui.ActionError{Code: "not_found", Message: "That card is gone."}
				}
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: path + "/cards/" + request.Values["card"]}}, nil
			},
			"refuse-next": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				called(path + " refuse-next")
				mu.Lock()
				defer mu.Unlock()
				failNext = !failNext
				return nativeui.Result{}, nil
			},
		}},
		{Path: path + "/cards/{id}", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
			called(path + "/cards/{id} screen")
			mu.Lock()
			defer mu.Unlock()
			column, index := find(request.Params["id"])
			if column < 0 {
				return nativeui.Screen{}, &nativeui.ActionError{Code: "not_found", Message: "That card is gone."}
			}
			return nativeui.Screen{Title: columns[column].Cards[index].Title,
				Text: strings.Join([]string{"Column: " + columns[column].Title, fmt.Sprintf("Place: %d of %d", index+1, len(columns[column].Cards))}, "\n")}, nil
		}},
	}
}
