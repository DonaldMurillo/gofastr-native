package windows

import (
	"fmt"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func menuTestGroups() []nativeui.MenuGroup {
	return []nativeui.MenuGroup{{Label: "File", Entries: []nativeui.MenuEntry{{ActionID: "save", Label: "Save"}}}}
}

func TestAppMenuDispatchGuards(t *testing.T) {
	for _, name := range []string{"ready", "out of range", "retired popup", "different pane", "changed menu", "disabled menu",
		"owned window", "no controller", "closing", "prompt", "sheet", "busy", "disabled window", "reconciling"} {
		t.Run(name, func(t *testing.T) {
			p := nativeframe.PaneView{Key: "editor", AppMenu: menuTestGroups()}
			m := appMenu{key: p.Key, groups: menuTestGroups(), enabled: true, popups: map[uintptr][]nativeui.MenuEntry{11: p.AppMenu[0].Entries}}
			state := menuState{hasController: true, windowEnabled: true}
			popup, position := uintptr(11), uintptr(0)
			want := ""
			switch name {
			case "ready":
				want = "save"
			case "out of range":
				position = 1
			case "retired popup":
				popup = 12
			case "different pane":
				p.Key = "other"
			case "changed menu":
				p.AppMenu[0].Label = "Other"
			case "disabled menu":
				m.enabled = false
			case "owned window":
				state.owned = true
			case "no controller":
				state.hasController = false
			case "closing":
				state.closing = true
			case "prompt":
				state.prompt = true
			case "sheet":
				state.sheet = true
			case "busy":
				state.busy = true
			case "disabled window":
				state.windowEnabled = false
			case "reconciling":
				state.reconciling = true
			}
			if id := m.action(p, popup, position, state); id != want {
				t.Fatalf("action = %q, want %q", id, want)
			}
		})
	}
}

func TestAppMenuTracksAndAttachesBeforeRetiringTheOldBar(t *testing.T) {
	for _, test := range []struct {
		name             string
		tracking, attach bool
		bar              uintptr
		calls            []string
	}{
		{"tracking", true, true, 1, []string{"end tracking"}},
		{"failed attachment", false, false, 1, []string{"create", "attach 2", "destroy 2"}},
		{"successful attachment", false, true, 2, []string{"create", "attach 2", "destroy 1", "enable", "redraw"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := appMenu{bar: 1, key: "old", groups: menuTestGroups(), enabled: true}
			p := nativeframe.PaneView{Key: "new", AppMenu: menuTestGroups()}
			var calls []string
			m.sync(p, true, test.tracking, menuDriver{
				endTracking: func() { calls = append(calls, "end tracking") },
				create: func(next *appMenu) bool {
					calls = append(calls, "create")
					next.bar = 2
					return true
				},
				attach: func(bar uintptr) bool {
					calls = append(calls, fmt.Sprintf("attach %d", bar))
					return test.attach
				},
				destroy: func(bar uintptr) { calls = append(calls, fmt.Sprintf("destroy %d", bar)) },
				enable: func(menu *appMenu, enabled bool) {
					calls = append(calls, "enable")
					menu.enabled = enabled
				},
				redraw: func() { calls = append(calls, "redraw") },
			})
			if !slices.Equal(calls, test.calls) || m.bar != test.bar || (m.key == p.Key) != (test.bar == 2) {
				t.Fatalf("steps = %v, menu = %+v, want %v and bar %d", calls, m, test.calls, test.bar)
			}
		})
	}
}
