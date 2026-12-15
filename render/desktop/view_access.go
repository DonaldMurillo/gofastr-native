package desktop

import (
	"image"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// viewAccSeparator joins a view host's key and a node's key into the key
// of the node's accessible element, which actions name.
const viewAccSeparator = "::"

// accElements describes a view's nodes for assistive technology: its
// buttons, switches and gesture targets, named by their accessibility
// label or their text, and its other text and labelled nodes. Text inside
// a target is part of the target's name. Boxes are in window pixels for a
// host at origin; focused reports whether the host has the window's focus.
func (h *viewHost) accElements(hostKey string, origin image.Point, focused bool) []accElement {
	if len(h.order) == 0 {
		return nil
	}
	visuals := h.visualsAt(h.now())
	var out []accElement
	inTarget := func(it *viewItem) bool {
		for p := it.parent; p != nil; p = p.parent {
			if h.targetable(p) {
				return true
			}
		}
		return false
	}
	for _, it := range h.order {
		vis := visuals[it.index]
		if vis.alpha <= 0.01 || vis.clip.empty() {
			continue
		}
		v := it.view
		if h.concealed(it) {
			continue
		}
		box := vis.m.bounds(it.frame.W, it.frame.H).intersect(vis.clip)
		if box.empty() {
			continue
		}
		element := accElement{Enabled: !v.Disabled, Parent: -1, Help: v.AccessibilityHint,
			Box: viewPixels(origin, box)}
		name := strings.TrimSpace(v.AccessibilityLabel)
		switch {
		case viewIsControl(v):
			element.Key = hostKey + viewAccSeparator + it.key
			element.Name = firstNonEmpty(name, strings.TrimSpace(v.Label))
			element.Focusable = h.targetable(it)
			element.Focused = focused && h.focus == it.key
			switch v.Kind {
			case nativeui.ViewTextInput:
				element.Role = accInputRole
				if v.Multiline {
					element.Role = accAreaRole
				}
				element.Value = v.Value
				if state := h.states[it.key]; state != nil && state.edit != nil {
					element.Value = state.edit.value
				}
				if v.Secure {
					element.Password, element.Value = true, ""
				}
				if element.Name == "" {
					element.Name = v.Placeholder
				}
			case nativeui.ViewSlider:
				value := h.sliderValue(it)
				element.Role, element.Min, element.Max, element.Step = accSliderRole, v.Min, v.Max, v.Step
				element.RangeValue, element.Value = value, viewFormatNumber(value)
			case nativeui.ViewPicker:
				element.Role = accComboRole
				if i := viewPickerIndex(v, h.pickerSelected(it)); i >= 0 {
					element.Value = v.Options[i].Label
				}
				element.Expanded = h.menu == it.key
			}
		case h.targetable(it):
			element.Key = hostKey + viewAccSeparator + it.key
			element.Role = accButtonRole
			if v.Kind == nativeui.ViewSwitch {
				element.Role, element.Checked = accToggleRole, v.Checked
			}
			element.Name = firstNonEmpty(name, viewTextOf(v))
			element.Focusable = true
			element.Focused = focused && h.focus == it.key
		case inTarget(it):
			continue
		case v.Kind == nativeui.ViewText:
			element.Role, element.Name = accTextRole, firstNonEmpty(name, v.Text)
		case v.Kind == nativeui.ViewBadge:
			element.Role, element.Name = accTextRole, firstNonEmpty(name, v.Label)
		case v.Kind == nativeui.ViewButton:
			element.Role, element.Name = accButtonRole, firstNonEmpty(name, v.Label)
			element.Key = hostKey + viewAccSeparator + it.key
			element.Enabled = false
		case name != "":
			element.Role, element.Name = accTextRole, name
			if v.Kind == nativeui.ViewVector || v.Kind == nativeui.ViewImage {
				element.Role = accImageRole
			}
		default:
			continue
		}
		if element.Name == "" {
			continue
		}
		out = append(out, element)
	}
	return out
}

// viewTextOf is the text a node shows, with its descendants', for the name
// of a target without an accessibility label.
func viewTextOf(v *nativeui.View) string {
	var parts []string
	var walk func(v *nativeui.View)
	walk = func(v *nativeui.View) {
		switch {
		case v.AccessibilityLabel != "":
			parts = append(parts, v.AccessibilityLabel)
			return
		case v.Kind == nativeui.ViewText && strings.TrimSpace(v.Text) != "":
			parts = append(parts, v.Text)
		case (v.Kind == nativeui.ViewButton || v.Kind == nativeui.ViewBadge || v.Kind == nativeui.ViewSwitch) && v.Label != "":
			parts = append(parts, v.Label)
		}
		for i := range v.Children {
			walk(&v.Children[i])
		}
	}
	walk(v)
	return strings.Join(parts, ", ")
}
