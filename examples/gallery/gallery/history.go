package gallery

import (
	"context"
	"fmt"
	"strconv"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const (
	historyEntries = 120
	historyPage    = 20
)

// historyRoutes shows opening at an item and loading earlier content.
//
// The list opens at entry 100 of 120 and loads twenty earlier entries each
// time the reader nears the top. The thread is a Composer screen that opens
// at its newest message, loads older ones the same way, and keeps following
// new messages while the reader is at the end.
func historyRoutes(called func(string)) []nativeui.Route {
	const listPath, threadPath = "/lists/history", "/lists/thread"
	var mu sync.Mutex
	first, jumps := 81, 0
	threadFirst, threadLast, found := 41, 60, 0
	earlier := func(start *int, name string) nativeui.Handle {
		return func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			called(name)
			mu.Lock()
			defer mu.Unlock()
			*start = max(1, *start-historyPage)
			return nativeui.Result{}, nil
		}
	}
	// page names the entries that would load next; none are left at the first.
	page := func(start int) string {
		if start <= 1 {
			return ""
		}
		return "before-" + strconv.Itoa(start)
	}
	tk := nativeui.LightTokens()
	return []nativeui.Route{
		{Path: listPath, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			called(listPath + " screen")
			mu.Lock()
			defer mu.Unlock()
			rows := make([]nativeui.Row, 0, historyEntries-first+1)
			for number := first; number <= historyEntries; number++ {
				rows = append(rows, nativeui.Row{ID: fmt.Sprintf("entry-%d", number), Title: fmt.Sprintf("Entry %d", number),
					Subtitle: "Scroll up for earlier entries", Destination: "/lists/rows/" + strconv.Itoa((number-1)%browseRows+1)})
			}
			target := &nativeui.ScrollTo{ID: "entry-100", Position: nativeui.ScrollToCenter, Highlight: true}
			if jumps > 0 {
				target = &nativeui.ScrollTo{ID: "entry-110", Position: nativeui.ScrollToTop, Highlight: true, Token: strconv.Itoa(jumps)}
			}
			return nativeui.Screen{Title: "Open at an item", Prompt: "Opens at entry 100 and loads earlier entries near the top.",
				Actions:  []nativeui.Action{{ID: "jump", Label: "Go to entry 110"}},
				ScrollTo: target, LoadEarlier: &nativeui.LoadEarlier{Action: "earlier", Page: page(first)},
				List: &nativeui.List{Rows: rows}}, nil
		}, Actions: map[string]nativeui.Handle{
			"earlier": earlier(&first, listPath+" earlier"),
			"jump": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				called(listPath + " jump")
				mu.Lock()
				defer mu.Unlock()
				jumps++
				return nativeui.Result{}, nil
			},
		}},
		{Path: threadPath, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			called(threadPath + " screen")
			mu.Lock()
			defer mu.Unlock()
			bubbles := make([]nativeui.View, 0, threadLast-threadFirst+1)
			for number := threadFirst; number <= threadLast; number++ {
				bubbles = append(bubbles, tk.Card(tk.Body(fmt.Sprintf("Message %d", number)), tk.Caption("Scroll up for older messages")).
					Named(fmt.Sprintf("message-%d", number)))
			}
			root := nativeui.ScrollView("vertical", nativeui.VStack(tk.SpaceSM, bubbles...).Padding(tk.SpaceLG)).Named("thread-messages")
			screen := nativeui.Screen{Title: "Message thread", View: &root, Theme: tk.ScreenTheme(false),
				Requires:    []nativeui.Requirement{{Capability: nativeui.CapabilityView}},
				Actions:     []nativeui.Action{{ID: "find", Label: "Find message 45"}},
				Composer:    &nativeui.Composer{Action: "send", Placeholder: "Message", AutoScroll: true},
				LoadEarlier: &nativeui.LoadEarlier{Action: "earlier", Page: page(threadFirst)}}
			if found > 0 {
				screen.ScrollTo = &nativeui.ScrollTo{ID: "message-45", Position: nativeui.ScrollToCenter, Highlight: true, Token: strconv.Itoa(found)}
			}
			return screen, nil
		}, Actions: map[string]nativeui.Handle{
			"earlier": earlier(&threadFirst, threadPath+" earlier"),
			"send": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				called(threadPath + " send")
				mu.Lock()
				defer mu.Unlock()
				threadLast++
				return nativeui.Result{}, nil
			},
			"find": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				called(threadPath + " find")
				mu.Lock()
				defer mu.Unlock()
				found++
				return nativeui.Result{}, nil
			},
		}},
	}
}
