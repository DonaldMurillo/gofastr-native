package nativeframe

import (
	"maps"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Composable views (view/v1) and incremental view refreshes
// (view-patch/v1). A pane carries the screen's view tree; the window lays
// it out, draws it and reports the actions and destinations its nodes ask
// for. After an action, and on a live update, a screen with a view asks
// the runtime for the changes since the revision on view (refresh-view)
// and applies the patch to the same session, so the pane keeps its key and
// the window keeps the state it holds by node: scroll offsets, gesture
// positions and animations that already ran. A refused or stale patch reads
// the screen again.

// ViewAction runs action, named by a node of the view on the screen at
// level, with the node's static values and any values the gesture adds,
// such as "checked" or "snapId". The runtime authorizes the action
// against the same view.
func (c *Controller) ViewAction(level int, action string, values map[string]string) {
	s := c.at(level)
	if s == nil || c.busy || c.asking || (c.sheetAt >= 0 && level < c.sheetAt) || c.renderer.blocked(s.screen) != "" {
		return
	}
	if s.screen.View == nil || action == "" || !viewDeclares(*s.screen.View, action) {
		return
	}
	c.runAction(s, action, maps.Clone(values), nil)
}

// ViewNavigate opens destination, a view button's destination on the
// screen at level, above that screen.
func (c *Controller) ViewNavigate(level int, destination string) {
	s := c.at(level)
	if s == nil || c.busy || c.asking || (c.sheetAt >= 0 && level < c.sheetAt) || c.renderer.blocked(s.screen) != "" {
		return
	}
	if s.screen.View == nil || destination == "" || !viewLeadsTo(*s.screen.View, destination) {
		return
	}
	c.apply(nativeui.Response{Result: nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: destination}}}, s)
}

// viewDeclares reports whether an enabled node of the view dispatches
// action, as the runtime checks before it runs one.
func viewDeclares(node nativeui.View, action string) bool {
	if !node.Disabled {
		if (node.Kind == nativeui.ViewButton || node.Kind == nativeui.ViewSwitch) && node.Action == action {
			return true
		}
		if g := node.Gestures; g != nil {
			if g.OnTap != nil && g.OnTap.Action == action ||
				g.OnHold != nil && g.OnHold.Action == action ||
				g.DropTarget != nil && g.DropTarget.Action == action ||
				g.Motion != nil && g.Motion.OnSnap != nil && g.Motion.OnSnap.Action == action {
				return true
			}
		}
	}
	for _, child := range node.Children {
		if viewDeclares(child, action) {
			return true
		}
	}
	return false
}

// viewLeadsTo reports whether an enabled button of the view opens
// destination.
func viewLeadsTo(node nativeui.View, destination string) bool {
	if node.Kind == nativeui.ViewButton && !node.Disabled && node.Destination == destination {
		return true
	}
	for _, child := range node.Children {
		if viewLeadsTo(child, destination) {
			return true
		}
	}
	return false
}

// viewPatchable reports whether s can refresh its view with a patch.
func (c *Controller) viewPatchable(s *session) bool {
	return c.renderer.Capabilities[nativeui.CapabilityViewPatch] == nativeui.SupportAvailable &&
		s.viewRevision != 0 && s.viewBase != nil && s.screen.View != nil && !s.isForm() && !s.closed
}

// refreshView asks the runtime what changed in the view of s since the
// revision on view and applies it to s in place. done reports false when
// the caller must read the screen again instead: the runtime refused, the
// reply does not follow the revision on view, or the patch does not apply.
func (c *Controller) refreshView(s *session, done func(ok bool)) {
	base := s.viewRevision
	command := nativeui.Command{Kind: "refresh-view", Instance: s.instance, Revision: s.revision, ViewRevision: base}
	c.command(command, func(reply nativeui.Reply, err error) {
		done(c.applyViewReply(s, base, reply, err))
	})
}

// applyViewReply applies a refresh-view or viewport reply for s, sent
// at view revision base, in place. It reports false when the caller must
// read the screen again instead.
func (c *Controller) applyViewReply(s *session, base uint64, reply nativeui.Reply, err error) bool {
	if s.closed {
		return true
	}
	if err != nil || reply.Error != nil || s.viewRevision != base {
		return false
	}
	switch {
	case !reply.Changed:
		if reply.ViewRevision != 0 && reply.ViewRevision != base {
			return false
		}
	case reply.ViewPatch != nil:
		if reply.ViewPatch.BaseRevision != base || reply.ViewRevision <= base {
			return false
		}
		next, err := nativeui.ApplyViewPatch(s.viewBase, reply.ViewPatch)
		if err != nil {
			return false
		}
		// The pane's View pointer changes, which tells the window to
		// lay the tree out again. The old tree is left as it was.
		s.viewBase, s.screen.View = next, next
		if reply.ComponentsUpdated {
			s.screen.Components = reply.Components
			s.media = c.renderer.mapMedia(s.screen)
		}
		s.viewRevision = reply.ViewRevision
	case reply.Screen != nil && reply.Screen.Form == nil && reply.Screen.Route == s.screen.Route && reply.ViewRevision != 0:
		s.screen = *reply.Screen
		s.media = c.renderer.mapMedia(s.screen)
		s.values = initialValues(s.screen, nil)
		s.viewBase, s.viewRevision = s.screen.View, reply.ViewRevision
		if s.viewBase == nil {
			s.viewRevision = 0
		}
	default:
		return false
	}
	if reply.DataVersion != "" {
		s.dataVersion = reply.DataVersion
	}
	return true
}
