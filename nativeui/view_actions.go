package nativeui

func viewReferencesAction(node View, action string) bool {
	if action == "" {
		return false
	}
	if node.Animation != nil && node.Animation.OnCompleteAction == action {
		return true
	}
	if viewControlAction(node, action) {
		return true
	}
	for _, child := range node.Children {
		if viewReferencesAction(child, action) {
			return true
		}
	}
	return false
}

func viewHasAction(node View, action string) bool {
	if node.Kind == ViewOverlay && !node.Open && (node.Bindings == nil || node.Bindings.OpenKey == "") {
		// A closed overlay shows nothing, so neither it nor its content acts.
		// One bound to local state may be open on the client.
		return false
	}
	if node.Animation != nil && node.Animation.OnCompleteAction == action {
		return true
	}
	if !node.Disabled && viewControlAction(node, action) {
		return true
	}
	for _, child := range node.Children {
		if viewHasAction(child, action) {
			return true
		}
	}
	return false
}

func viewControlAction(node View, action string) bool {
	switch node.Kind {
	case ViewButton, ViewSwitch, ViewSlider, ViewPicker:
		if node.Action == action {
			return true
		}
	case ViewTextInput:
		if node.Action == action || node.ChangeAction == action {
			return true
		}
	case ViewOverlay:
		if node.DismissAction == action {
			return true
		}
	}
	return viewGestureAction(node, action)
}

func viewGestureAction(node View, action string) bool {
	g := node.Gestures
	if g == nil {
		return false
	}
	if g.OnTap != nil && g.OnTap.Action == action {
		return true
	}
	if g.OnHold != nil && g.OnHold.Action == action {
		return true
	}
	if g.OnMultiTap != nil && g.OnMultiTap.Action == action {
		return true
	}
	if g.OnSwipe != nil && g.OnSwipe.Action == action {
		return true
	}
	if g.OnScrub != nil && (g.OnScrub.Action == action || (g.OnScrub.TapHoldAction != "" && g.OnScrub.TapHoldAction == action)) {
		return true
	}
	if g.OnDraw != nil && g.OnDraw.Action == action {
		return true
	}
	if g.DropTarget != nil && g.DropTarget.Action == action {
		return true
	}
	if g.Motion != nil && g.Motion.OnSnap != nil && g.Motion.OnSnap.Action == action {
		return true
	}
	return false
}

func viewDestinations(node View, out *[]string) {
	if node.Destination != "" {
		*out = append(*out, node.Destination)
	}
	for _, child := range node.Children {
		viewDestinations(child, out)
	}
}

func viewHasSlot(node View, componentID string) bool {
	if node.Kind == ViewSlot && node.ComponentID == componentID {
		return true
	}
	for _, child := range node.Children {
		if viewHasSlot(child, componentID) {
			return true
		}
	}
	return false
}

func viewHasActiveSlot(node View, componentID string) bool {
	if node.Kind == ViewOverlay && !node.Open && (node.Bindings == nil || node.Bindings.OpenKey == "") {
		return false
	}
	if !node.Disabled && node.Kind == ViewSlot && node.ComponentID == componentID {
		return true
	}
	for _, child := range node.Children {
		if viewHasActiveSlot(child, componentID) {
			return true
		}
	}
	return false
}

func componentHasAction(screen Screen, action string) bool {
	for _, component := range screen.Components {
		for _, id := range component.Actions {
			if id != action {
				continue
			}
			if screen.View != nil && viewHasSlot(*screen.View, component.ID) && !viewHasActiveSlot(*screen.View, component.ID) {
				continue
			}
			return true
		}
	}
	return false
}
