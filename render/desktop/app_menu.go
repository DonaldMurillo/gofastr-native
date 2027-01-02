package desktop

import (
	"slices"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type screenAppMenu struct {
	pane   nativeframe.PaneView
	state  winmenu.State
	action func(level int, id string)
}

func (w *screens) screenAppMenu(frame nativeframe.Frame) screenAppMenu {
	pane := winmenu.Pane(frame)
	if len(pane.AppMenu) == 0 {
		return screenAppMenu{}
	}
	return screenAppMenu{
		pane:   pane,
		state:  w.screenMenuState(frame),
		action: w.controller.Action,
	}
}

func (w *screens) screenMenuState(frame nativeframe.Frame) winmenu.State {
	return winmenu.State{
		HasController: true, Busy: frame.Busy, Sheet: frame.Sheet != nil,
		Prompt: w.asking != nil || w.presenting != nil || len(w.alerts) != 0,
	}
}

type appMenuSelection struct {
	paneKey  string
	actionID string
}

// appMenuBridgeState reconciles screen AppMenu declarations and queues native
// menu selections safely across threads while rejecting stale selections after
// pane transitions, sheets, prompts, or busy states.
type appMenuBridgeState struct {
	mu      sync.Mutex
	paneKey string
	groups  []nativeui.MenuGroup
	enabled bool
	pending appMenuSelection
}

func (s *appMenuBridgeState) syncPlan(view screenAppMenu) (rebuilt, enabledChanged bool, paneKey string, groups []nativeui.MenuGroup, enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	same := s.paneKey == view.pane.Key && appMenuGroupsEqual(s.groups, view.pane.AppMenu)
	nextEnabled := view.state.Allowed() && len(view.pane.AppMenu) > 0
	if same && s.enabled == nextEnabled {
		return false, false, s.paneKey, nil, s.enabled
	}
	s.paneKey = view.pane.Key
	s.groups = cloneMenuGroups(view.pane.AppMenu)
	s.enabled = nextEnabled
	if !same || !nextEnabled {
		s.pending = appMenuSelection{}
	}
	return !same, same, s.paneKey, cloneMenuGroups(s.groups), s.enabled
}

func (s *appMenuBridgeState) record(sel appMenuSelection) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.enabled || sel.paneKey == "" || sel.actionID == "" || sel.paneKey != s.paneKey || s.pending.actionID != "" {
		return false
	}
	if !appMenuHasAction(s.groups, sel.actionID) {
		return false
	}
	s.pending = sel
	return true
}

func (s *appMenuBridgeState) take(view screenAppMenu) string {
	s.mu.Lock()
	sel := s.pending
	s.pending = appMenuSelection{}
	s.mu.Unlock()
	if sel.actionID == "" || !view.state.Allowed() || view.action == nil || view.pane.Key != sel.paneKey {
		return ""
	}
	if !appMenuHasAction(view.pane.AppMenu, sel.actionID) {
		return ""
	}
	return sel.actionID
}

func (s *appMenuBridgeState) reset() {
	s.mu.Lock()
	s.paneKey = ""
	s.groups = nil
	s.enabled = false
	s.pending = appMenuSelection{}
	s.mu.Unlock()
}

func appMenuGroupsEqual(a, b []nativeui.MenuGroup) bool {
	return slices.EqualFunc(a, b, func(x, y nativeui.MenuGroup) bool {
		return x.Label == y.Label && slices.Equal(x.Entries, y.Entries)
	})
}

func cloneMenuGroups(groups []nativeui.MenuGroup) []nativeui.MenuGroup {
	if len(groups) == 0 {
		return nil
	}
	out := make([]nativeui.MenuGroup, len(groups))
	for i, group := range groups {
		out[i] = nativeui.MenuGroup{
			Label:   group.Label,
			Entries: slices.Clone(group.Entries),
		}
	}
	return out
}

func appMenuHasAction(groups []nativeui.MenuGroup, actionID string) bool {
	if actionID == "" {
		return false
	}
	for _, group := range groups {
		for _, entry := range group.Entries {
			if entry.ActionID == actionID {
				return true
			}
		}
	}
	return false
}
