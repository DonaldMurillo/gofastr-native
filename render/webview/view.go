package webview

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr/core/render"
)

func viewMarkup(screen nativeui.Screen) (render.HTML, map[string]bool) {
	if screen.View == nil {
		return "", nil
	}
	comps := make(map[string]extension.Component, len(screen.Components))
	for _, c := range screen.Components {
		comps[c.ID] = c
	}
	slotted := make(map[string]bool)
	attrs := map[string]string{
		"class":         "gfw-view-root",
		"data-gfw-view": "",
	}
	var rootStyles []string
	if t := screen.Theme; t != nil {
		if t.Appearance != "" {
			attrs["data-gfw-appearance"] = t.Appearance
		}
		if t.FullBleed {
			attrs["data-gfw-fullbleed"] = "true"
		}
		if t.Background != nil {
			if bg := cssFill(*t.Background); bg != "" {
				rootStyles = append(rootStyles, "background:"+bg)
			}
		}
		if t.AccentHex != "" {
			rootStyles = append(rootStyles, "--gfw-accent:"+t.AccentHex)
		}
	}
	if len(rootStyles) > 0 {
		attrs["data-gfw-vstyle"] = strings.Join(rootStyles, ";")
	}
	// The first paint shows each local-state value as Go declares it; the
	// runtime takes the values over once the screen opens.
	local := nativeui.NewLocalStore()
	local.Sync(screen.View)
	return render.Tag("div", attrs, renderViewNode(*local.Resolve(screen.View), comps, slotted)), slotted
}

func renderViewNode(node nativeui.View, comps map[string]extension.Component, slotted map[string]bool) render.HTML {
	classes := []string{"gfw-v", "gfw-v-" + string(node.Kind)}
	attrs := map[string]string{
		"data-gfw-vkind": string(node.Kind),
	}
	if node.ID != "" {
		attrs["data-gfw-vid"] = node.ID
	}
	if node.AccessibilityLabel != "" {
		attrs["aria-label"] = node.AccessibilityLabel
	}
	if node.AccessibilityID != "" {
		attrs["data-testid"] = node.AccessibilityID
	}
	sequence := node.Animation != nil && len(node.Animation.Sequence) > 0
	if node.Animation != nil && !sequence {
		classes = append(classes, "gfw-anim-"+node.Animation.Kind)
	}

	var styles []string
	if node.Animation != nil && !sequence {
		if node.Animation.DurationMs > 0 {
			styles = append(styles, fmt.Sprintf("animation-duration:%dms", node.Animation.DurationMs))
		}
		if node.Animation.DelayMs > 0 {
			styles = append(styles, fmt.Sprintf("animation-delay:%dms", node.Animation.DelayMs))
		}
	}
	switch node.Kind {
	case nativeui.ViewVStack:
		styles = append(styles, "display:flex", "flex-direction:column")
		if node.Spacing > 0 {
			styles = append(styles, fmt.Sprintf("gap:%.2fpx", node.Spacing))
		}
		if a := cssAlign(node.Align); a != "" {
			styles = append(styles, "align-items:"+a)
		}
		if j := cssJustify(node.Justify); j != "" {
			styles = append(styles, "justify-content:"+j)
		}
	case nativeui.ViewHStack:
		styles = append(styles, "display:flex", "flex-direction:row")
		if node.Spacing > 0 {
			styles = append(styles, fmt.Sprintf("gap:%.2fpx", node.Spacing))
		}
		if a := cssAlign(node.Align); a != "" {
			styles = append(styles, "align-items:"+a)
		}
		if j := cssJustify(node.Justify); j != "" {
			styles = append(styles, "justify-content:"+j)
		}
	case nativeui.ViewZStack:
		styles = append(styles, "display:grid")
		switch node.Align {
		case "center":
			styles = append(styles, "place-items:center")
		case "leading":
			styles = append(styles, "align-items:center", "justify-items:start")
		case "trailing":
			styles = append(styles, "align-items:center", "justify-items:end")
		case "top":
			styles = append(styles, "align-items:start", "justify-items:center")
		case "bottom":
			styles = append(styles, "align-items:end", "justify-items:center")
		case "top-leading":
			styles = append(styles, "align-items:start", "justify-items:start")
		case "top-trailing":
			styles = append(styles, "align-items:start", "justify-items:end")
		case "bottom-leading":
			styles = append(styles, "align-items:end", "justify-items:start")
		case "bottom-trailing":
			styles = append(styles, "align-items:end", "justify-items:end")
		}
	case nativeui.ViewScroll:
		if node.ID != "" {
			attrs["data-gfw-scroll-id"] = node.ID
		} else {
			attrs["data-gfw-scroll-id"] = ""
		}
		if node.Axis == "horizontal" {
			attrs["data-gfw-scroll-axis"] = "horizontal"
			styles = append(styles, "display:flex", "flex-direction:row", "overflow-x:auto")
		} else {
			styles = append(styles, "display:flex", "flex-direction:column", "overflow-y:auto")
		}
		if node.Spacing > 0 {
			styles = append(styles, fmt.Sprintf("gap:%.2fpx", node.Spacing))
		}
	case nativeui.ViewGrid:
		styles = append(styles, cssGrid(node)...)
	case nativeui.ViewImage:
		if node.PlaceholderHex != "" {
			styles = append(styles, "--gfw-image-placeholder:"+node.PlaceholderHex)
		}
		if node.TintHex != "" {
			styles = append(styles, "--gfw-image-tint:"+node.TintHex)
		}
	case nativeui.ViewSlider, nativeui.ViewPicker:
		if node.TintHex != "" {
			styles = append(styles, "accent-color:"+node.TintHex, "--gfw-control-tint:"+node.TintHex)
		}
	case nativeui.ViewOverlay:
		if node.BackdropHex != "" {
			styles = append(styles, "--gfw-overlay-backdrop:"+node.BackdropHex)
		}
	case nativeui.ViewDivider:
		t := node.Thickness
		if t <= 0 {
			t = 1
		}
		c := node.TintHex
		if c == "" {
			c = "rgba(255,255,255,0.16)"
		}
		styles = append(styles, fmt.Sprintf("--gfw-divider-thickness:%.2fpx", t), "background:"+c)
	}

	if node.Style != nil {
		applyViewStyleAttrs(*node.Style, attrs)
		styles = append(styles, cssViewStyle(*node.Style)...)
	}
	if node.Typography != nil {
		styles = append(styles, cssTextStyle(*node.Typography)...)
	}
	applyViewAccessibility(node, attrs)
	if node.Gestures != nil {
		if node.Gestures.OnTap != nil {
			attrs["data-gfw-view-action"] = node.Gestures.OnTap.Action
			if len(node.Gestures.OnTap.Values) > 0 {
				if raw, err := json.Marshal(node.Gestures.OnTap.Values); err == nil {
					attrs["data-gfw-view-values"] = string(raw)
				}
			}
			if node.Gestures.OnTap.GuardInset > 0 {
				attrs["data-gfw-guard-inset"] = fmt.Sprintf("%.2f", node.Gestures.OnTap.GuardInset)
			}
			if gi := node.Gestures.OnTap.GuardInsets; gi != nil {
				attrs["data-gfw-guard-insets"] = fmt.Sprintf("%.2f,%.2f,%.2f,%.2f", gi.Top, gi.Leading, gi.Bottom, gi.Trailing)
			}
			if node.Gestures.OnTap.FlashHex != "" {
				attrs["data-gfw-flash-hex"] = node.Gestures.OnTap.FlashHex
				styles = append(styles, "position:relative")
			}
			styles = append(styles, "cursor:pointer")
		}
		if node.Gestures.OnHold != nil {
			attrs["data-gfw-hold-action"] = node.Gestures.OnHold.Action
			if len(node.Gestures.OnHold.Values) > 0 {
				if raw, err := json.Marshal(node.Gestures.OnHold.Values); err == nil {
					attrs["data-gfw-hold-values"] = string(raw)
				}
			}
			delay := node.Gestures.OnHold.DelayMs
			if delay <= 0 {
				delay = 380
			}
			attrs["data-gfw-hold-delay"] = fmt.Sprintf("%d", delay)
			if node.Gestures.OnHold.RepeatMs > 0 {
				attrs["data-gfw-hold-repeat"] = fmt.Sprintf("%d", node.Gestures.OnHold.RepeatMs)
			}
			cancelPt := node.Gestures.OnHold.DragCancelPt
			if cancelPt <= 0 {
				cancelPt = 20
			}
			attrs["data-gfw-hold-cancel"] = fmt.Sprintf("%.2f", cancelPt)
			styles = append(styles, "cursor:pointer")
		}
		if node.Gestures.OnScrub != nil {
			if raw, err := json.Marshal(node.Gestures.OnScrub); err == nil {
				attrs["data-gfw-scrub"] = string(raw)
				styles = append(styles, "position:relative", "touch-action:none")
			}
		}
		if node.Gestures.Draggable != nil {
			attrs["data-gfw-draggable"] = node.Gestures.Draggable.Payload
			if node.Gestures.Draggable.SwirlMultiply {
				attrs["data-gfw-swirl-multiply"] = "true"
				maxSwirl := node.Gestures.Draggable.SwirlMax
				if maxSwirl <= 0 {
					maxSwirl = 20
				}
				attrs["data-gfw-swirl-max"] = fmt.Sprintf("%d", maxSwirl)
			}
			if node.Gestures.Draggable.MultiTouchRemove {
				attrs["data-gfw-multi-remove"] = "true"
			}
			if node.Gestures.Draggable.ExcludeTargetID != "" {
				attrs["data-gfw-exclude-target"] = node.Gestures.Draggable.ExcludeTargetID
			}
			if node.Gestures.Draggable.PreviewTintHex != "" {
				attrs["data-gfw-preview-tint"] = node.Gestures.Draggable.PreviewTintHex
			}
			if delay := node.Gestures.Draggable.HoldDelayMs; delay > 0 {
				attrs["data-gfw-drag-hold"] = fmt.Sprintf("%d", delay)
			}
			if node.Gestures.Draggable.SnapshotSource {
				attrs["data-gfw-drag-snapshot"] = "true"
			}
			if node.Gestures.Draggable.EdgeScroll {
				attrs["data-gfw-drag-edge-scroll"] = "true"
			}
			if node.Gestures.Draggable.MoveLabel != "" {
				attrs["data-gfw-move-label"] = node.Gestures.Draggable.MoveLabel
			}
			if node.Gestures.Draggable.CancelLabel != "" {
				attrs["data-gfw-cancel-label"] = node.Gestures.Draggable.CancelLabel
			}
			if node.Gestures.Draggable.MoveHint != "" {
				attrs["data-gfw-move-hint"] = node.Gestures.Draggable.MoveHint
			}
		}
		if node.Gestures.DropTarget != nil {
			attrs["data-gfw-droptarget"] = node.Gestures.DropTarget.Action
			if node.ID != "" {
				attrs["data-gfw-drop-id"] = node.ID
			}
			if len(node.Gestures.DropTarget.Values) > 0 {
				if raw, err := json.Marshal(node.Gestures.DropTarget.Values); err == nil {
					attrs["data-gfw-drop-values"] = string(raw)
				}
			}
			if node.Gestures.DropTarget.Banner != "" {
				attrs["data-gfw-drop-banner"] = node.Gestures.DropTarget.Banner
			}
			if node.Gestures.DropTarget.HighlightTintHex != "" {
				attrs["data-gfw-drop-tint"] = node.Gestures.DropTarget.HighlightTintHex
			}
			if positions := node.Gestures.DropTarget.Positions; positions != nil {
				if raw, err := json.Marshal(positions); err == nil {
					attrs["data-gfw-drop-positions"] = string(raw)
				}
			}
		}
		if node.Gestures.Motion != nil {
			if raw, err := json.Marshal(node.Gestures.Motion); err == nil {
				attrs["data-gfw-motion"] = string(raw)
			}
			switch node.Gestures.Motion.Axis {
			case "x":
				styles = append(styles, "touch-action:pan-y", "cursor:grab")
			case "y":
				styles = append(styles, "touch-action:pan-x", "cursor:grab")
			case "both":
				styles = append(styles, "touch-action:none", "cursor:grab")
			case "press":
				styles = append(styles, "cursor:pointer")
			}
		}
	}

	attrs["class"] = strings.Join(classes, " ")
	if len(styles) > 0 {
		attrs["data-gfw-vstyle"] = strings.Join(styles, ";")
	}

	switch node.Kind {
	case nativeui.ViewImage:
		return imageMarkup(node, attrs)
	case nativeui.ViewTextInput:
		return textInputMarkup(node, attrs)
	case nativeui.ViewSlider:
		return sliderMarkup(node, attrs)
	case nativeui.ViewPicker:
		return pickerMarkup(node, attrs)
	case nativeui.ViewOverlay:
		children := make([]render.HTML, 0, len(node.Children))
		for _, child := range node.Children {
			children = append(children, renderViewNode(child, comps, slotted))
		}
		return overlayMarkup(node, attrs, children)
	case nativeui.ViewText:
		return render.Tag("div", attrs, render.Text(node.Text))
	case nativeui.ViewBadge:
		return render.Tag("span", attrs, render.Text(node.Label))
	case nativeui.ViewDivider, nativeui.ViewSpacer:
		return render.Tag("div", attrs)
	case nativeui.ViewButton:
		if node.Destination != "" {
			attrs["href"] = node.Destination
			attrs["data-gfw-view-dest"] = node.Destination
			return render.Tag("a", attrs, render.Text(node.Label))
		}
		attrs["type"] = "button"
		if node.Action != "" {
			attrs["data-gfw-view-action"] = node.Action
			if len(node.Values) > 0 {
				if raw, err := json.Marshal(node.Values); err == nil {
					attrs["data-gfw-view-values"] = string(raw)
				}
			}
		}
		if node.Disabled {
			attrs["disabled"] = ""
		}
		return render.Tag("button", attrs, render.Text(node.Label))
	case nativeui.ViewSwitch:
		// The input carries the name, so the visible text is read once with the state.
		inputAttrs := map[string]string{"type": "checkbox", "role": "switch"}
		if name := strings.TrimSpace(node.AccessibilityLabel); name != "" {
			inputAttrs["aria-label"] = name
		} else if name := strings.TrimSpace(node.Label); name != "" {
			inputAttrs["aria-label"] = name
		}
		if node.AccessibilityHint != "" {
			inputAttrs["aria-description"] = node.AccessibilityHint
		}
		delete(attrs, "aria-label")
		if node.Checked {
			inputAttrs["checked"] = ""
		}
		if node.Disabled {
			inputAttrs["disabled"] = ""
		}
		if node.Action != "" {
			inputAttrs["data-gfw-view-switch"] = node.Action
			if len(node.Values) > 0 {
				if raw, err := json.Marshal(node.Values); err == nil {
					inputAttrs["data-gfw-view-values"] = string(raw)
				}
			}
		}
		return render.Tag("label", attrs, render.Tag("span", map[string]string{"aria-hidden": "true"}, render.Text(node.Label)), render.Tag("input", inputAttrs))
	case nativeui.ViewVector:
		tint := node.TintHex
		if tint == "" {
			tint = "#F8FAFC"
		}
		pathAttrs := map[string]string{"d": node.PathData}
		if node.Thickness > 0 {
			pathAttrs["fill"] = "none"
			pathAttrs["stroke"] = tint
			pathAttrs["stroke-width"] = fmt.Sprintf("%.2f", node.Thickness)
			pathAttrs["stroke-linecap"] = "round"
			pathAttrs["stroke-linejoin"] = "round"
		} else {
			pathAttrs["fill"] = tint
		}
		svgAttrs := map[string]string{
			"viewBox":     "0 0 24 24",
			"aria-hidden": "true",
			"style":       "width:100%;height:100%;display:block",
		}
		return render.Tag("div", attrs, render.Tag("svg", svgAttrs, render.Tag("path", pathAttrs)))
	case nativeui.ViewSlot:
		if comp, ok := comps[node.ComponentID]; ok {
			slotted[comp.ID] = true
			return render.Tag("div", attrs, render.Tag("div", map[string]string{
				"data-gfw-component":      comp.ID,
				"data-gfw-component-name": comp.Name,
			}, render.Text("Loading component…")))
		}
		return render.Tag("div", attrs)
	default:
		children := make([]render.HTML, 0, len(node.Children))
		for _, child := range node.Children {
			children = append(children, renderViewNode(child, comps, slotted))
		}
		return render.Tag("div", attrs, children...)
	}
}

// applyViewAccessibility sets a node's role and ARIA state.
//
// A tap or hold node with no nested controls and no other actions is one
// role="button". A node that also holds controls, or offers hold beside tap,
// drag and drop, or snap points, is a role="group" host: the runtime adds an
// actions bar of real buttons inside it, so no button nests inside a button
// and each nested control keeps its own focus stop.
func applyViewAccessibility(node nativeui.View, attrs map[string]string) {
	var g nativeui.ViewGestures
	if node.Gestures != nil {
		g = *node.Gestures
	}
	control := viewOwnsControl(node.Kind)
	primary := !control && (g.OnTap != nil || g.OnHold != nil)
	extra := !control && ((g.OnTap != nil && g.OnHold != nil) || g.OnScrub != nil || g.Draggable != nil || viewOffersSnaps(g.Motion))
	gestured := g.OnTap != nil || g.OnHold != nil || g.OnScrub != nil || g.Draggable != nil || g.Motion != nil || g.DropTarget != nil
	label := strings.TrimSpace(node.AccessibilityLabel)
	role := ""
	switch {
	case (primary || extra) && (extra || viewHasNestedControl(node)):
		role = "group"
		attrs["data-gfw-a11y-host"] = ""
	case primary:
		role = "button"
		attrs["tabindex"] = "0"
	case (node.Kind == nativeui.ViewVector || node.Kind == nativeui.ViewImage) && label != "":
		role = "img"
	}
	if role != "" {
		attrs["role"] = role
	}
	switch node.Kind {
	case nativeui.ViewVector, nativeui.ViewImage:
		if label == "" && !gestured {
			attrs["aria-hidden"] = "true"
		}
	case nativeui.ViewDivider, nativeui.ViewSpacer:
		if label == "" {
			attrs["aria-hidden"] = "true"
		}
	}
	if node.Disabled && !control && gestured {
		attrs["data-gfw-vdisabled"] = ""
		if role == "button" || role == "group" {
			attrs["aria-disabled"] = "true"
		}
	}
	if node.Checked && !control {
		switch role {
		case "button":
			attrs["aria-pressed"] = "true"
		case "group":
			attrs["data-gfw-vchecked"] = ""
		}
	}
	if node.AccessibilityHint != "" && node.Kind != nativeui.ViewSwitch && !control {
		if role == "group" {
			attrs["data-gfw-vhint"] = node.AccessibilityHint
		} else {
			attrs["aria-description"] = node.AccessibilityHint
		}
	}
}

// viewHasNestedControl reports whether a descendant is its own focus stop: a
// button, switch, slot, scroll region, or node with its own gestures.
func viewHasNestedControl(node nativeui.View) bool {
	for _, child := range node.Children {
		switch child.Kind {
		case nativeui.ViewButton, nativeui.ViewSwitch, nativeui.ViewSlot, nativeui.ViewScroll,
			nativeui.ViewTextInput, nativeui.ViewSlider, nativeui.ViewPicker, nativeui.ViewOverlay:
			return true
		}
		if g := child.Gestures; g != nil && (g.OnTap != nil || g.OnHold != nil || g.OnScrub != nil || g.Draggable != nil || g.Motion != nil) {
			return true
		}
		if viewHasNestedControl(child) {
			return true
		}
	}
	return false
}

func viewOffersSnaps(m *nativeui.ViewMotion) bool {
	return m != nil && m.Axis != "press" && len(m.SnapPoints) > 0
}

func cssViewStyle(s nativeui.ViewStyle) []string {
	var out []string
	if s.Background != nil {
		if bg := cssFill(*s.Background); bg != "" {
			out = append(out, "background:"+bg)
		}
	}
	if s.Blur != "" {
		out = append(out, "backdrop-filter:blur(16px)", "-webkit-backdrop-filter:blur(16px)")
	}
	if s.Border != nil {
		if s.Border.Radius > 0 {
			out = append(out, fmt.Sprintf("border-radius:%.2fpx", s.Border.Radius))
		}
		borderColor := s.Border.ColorHex
		if borderColor == "" && s.Border.Gradient != nil && len(s.Border.Gradient.Stops) > 0 {
			borderColor = s.Border.Gradient.Stops[0].ColorHex
		}
		if s.Border.Width > 0 && borderColor != "" {
			out = append(out, fmt.Sprintf("border:%.2fpx solid %s", s.Border.Width, borderColor))
		}
	}
	if s.Shadow != nil {
		out = append(out, fmt.Sprintf("box-shadow:%.1fpx %.1fpx %.1fpx %s", s.Shadow.DX, s.Shadow.DY, s.Shadow.Radius, s.Shadow.ColorHex))
	}
	if pad := cssViewPadding(s); len(pad) > 0 {
		out = append(out, pad...)
	}
	if s.Flex > 0 {
		out = append(out, fmt.Sprintf("flex:%.2f", s.Flex))
	}
	if s.Width > 0 {
		out = append(out, fmt.Sprintf("width:%.2fpx", s.Width))
	}
	if s.Height > 0 {
		out = append(out, fmt.Sprintf("height:%.2fpx", s.Height))
	}
	if s.MinWidth > 0 {
		out = append(out, fmt.Sprintf("min-width:%.2fpx", s.MinWidth))
	}
	if s.MinHeight > 0 {
		out = append(out, fmt.Sprintf("min-height:%.2fpx", s.MinHeight))
	}
	if s.MaxWidth > 0 {
		out = append(out, fmt.Sprintf("max-width:%.2fpx", s.MaxWidth))
	}
	if s.MaxHeight > 0 {
		out = append(out, fmt.Sprintf("max-height:%.2fpx", s.MaxHeight))
	}
	if s.Opacity != nil {
		out = append(out, fmt.Sprintf("opacity:%.3f", *s.Opacity))
	}
	var transforms []string
	if s.OffsetX != 0 || s.OffsetY != 0 {
		transforms = append(transforms, fmt.Sprintf("translate(%.2fpx,%.2fpx)", s.OffsetX, s.OffsetY))
	}
	if s.RotationDeg != 0 {
		transforms = append(transforms, fmt.Sprintf("rotate(%.2fdeg)", s.RotationDeg))
	}
	if s.Scale > 0 && s.Scale != 1 {
		transforms = append(transforms, fmt.Sprintf("scale(%.3f)", s.Scale))
	}
	if len(transforms) > 0 {
		out = append(out, "transform:"+strings.Join(transforms, " "))
	}
	if s.ClipToBounds {
		out = append(out, "overflow:hidden")
	}
	if s.AspectRatio > 0 {
		out = append(out, fmt.Sprintf("aspect-ratio:%.4f", s.AspectRatio))
	}
	if s.WidthFraction > 0 {
		out = append(out, fmt.Sprintf("width:%.3f%%", s.WidthFraction*100))
	}
	if s.HeightFraction > 0 {
		out = append(out, fmt.Sprintf("height:%.3f%%", s.HeightFraction*100))
	}
	switch s.ClipShape {
	case "circle":
		out = append(out, "border-radius:50%", "overflow:hidden")
	case "capsule":
		out = append(out, "border-radius:9999px", "overflow:hidden")
	case "rounded-rect":
		radius := 12.0
		if s.Border != nil && s.Border.Radius > 0 {
			radius = s.Border.Radius
		}
		out = append(out, fmt.Sprintf("border-radius:%.2fpx", radius), "overflow:hidden")
	}
	return out
}

func applyViewStyleAttrs(s nativeui.ViewStyle, attrs map[string]string) {
	if s.SafeArea {
		attrs["data-gfw-safe-area"] = "true"
	}
}

func cssViewPadding(s nativeui.ViewStyle) []string {
	if s.SafeArea {
		var top, trailing, bottom, leading float64
		if s.Padding != nil {
			top, trailing, bottom, leading = s.Padding.Top, s.Padding.Trailing, s.Padding.Bottom, s.Padding.Leading
		}
		return []string{
			fmt.Sprintf("padding-top:calc(%.2fpx + max(env(safe-area-inset-top, 0px), var(--gfw-titlebar-height, 0px)))", top),
			fmt.Sprintf("padding-right:calc(%.2fpx + env(safe-area-inset-right, 0px))", trailing),
			fmt.Sprintf("padding-bottom:calc(%.2fpx + env(safe-area-inset-bottom, 0px))", bottom),
			fmt.Sprintf("padding-left:calc(%.2fpx + env(safe-area-inset-left, 0px))", leading),
		}
	}
	if s.Padding != nil {
		return []string{fmt.Sprintf("padding:%.2fpx %.2fpx %.2fpx %.2fpx", s.Padding.Top, s.Padding.Trailing, s.Padding.Bottom, s.Padding.Leading)}
	}
	return nil
}

// viewOwnsControl reports whether a node kind is its own focusable control,
// which names itself and keeps its own state for assistive technology.
func viewOwnsControl(kind nativeui.ViewKind) bool {
	switch kind {
	case nativeui.ViewButton, nativeui.ViewSwitch, nativeui.ViewTextInput, nativeui.ViewSlider, nativeui.ViewPicker:
		return true
	}
	return false
}

func cssGrid(node nativeui.View) []string {
	out := []string{"display:grid"}
	if node.Columns > 0 {
		out = append(out, fmt.Sprintf("grid-template-columns:repeat(%d,minmax(0,1fr))", node.Columns))
	} else {
		out = append(out, fmt.Sprintf("grid-template-columns:repeat(auto-fill,minmax(min(%.2fpx,100%%),1fr))", node.MinItemWidth))
	}
	columnGap := node.ColumnSpacing
	if columnGap == 0 {
		columnGap = node.Spacing
	}
	if node.Spacing > 0 {
		out = append(out, fmt.Sprintf("row-gap:%.2fpx", node.Spacing))
	}
	if columnGap > 0 {
		out = append(out, fmt.Sprintf("column-gap:%.2fpx", columnGap))
	}
	return out
}

// viewImageURL is the URL an image node loads: its data or HTTPS source, or
// the bundled asset's path relative to the page.
func viewImageURL(source string) string {
	if name, ok := strings.CutPrefix(source, "asset:"); ok {
		return "assets/" + name
	}
	return source
}

func viewControlName(node nativeui.View) string {
	if name := strings.TrimSpace(node.AccessibilityLabel); name != "" {
		return name
	}
	return strings.TrimSpace(node.Label)
}

func viewValuesJSON(attrs map[string]string, key string, values map[string]string) {
	if len(values) == 0 {
		return
	}
	if raw, err := json.Marshal(values); err == nil {
		attrs[key] = string(raw)
	}
}

func imageMarkup(node nativeui.View, attrs map[string]string) render.HTML {
	fit := node.ContentMode
	if fit == "" {
		fit = "contain"
	}
	attrs["data-gfw-image-fit"] = fit
	if node.ImageSource == "" {
		attrs["data-gfw-image-state"] = "empty"
		return render.Tag("div", attrs)
	}
	attrs["data-gfw-image-state"] = "loading"
	if node.TintHex != "" {
		// A tinted image is a template: the picture masks a fill of the tint.
		attrs["data-gfw-image-mask"] = viewImageURL(node.ImageSource)
		return render.Tag("div", attrs, render.Tag("span", map[string]string{"class": "gfw-image-mask", "aria-hidden": "true"}))
	}
	img := map[string]string{"src": viewImageURL(node.ImageSource), "alt": "", "decoding": "async", "draggable": "false", "data-gfw-image": ""}
	if !strings.HasPrefix(node.ImageSource, "data:") {
		img["loading"] = "lazy"
		img["referrerpolicy"] = "no-referrer"
	}
	return render.Tag("div", attrs, render.VoidTag("img", img))
}

func textInputMarkup(node nativeui.View, attrs map[string]string) render.HTML {
	if name := viewControlName(node); name != "" {
		attrs["aria-label"] = name
	}
	if node.AccessibilityHint != "" {
		attrs["aria-description"] = node.AccessibilityHint
	}
	if node.Placeholder != "" {
		attrs["placeholder"] = node.Placeholder
	}
	if node.MaxLength > 0 {
		// Go counts MaxLength in runes and the maxlength attribute counts
		// UTF-16 units, so webview.js enforces it from this attribute.
		attrs["data-gfw-max-length"] = fmt.Sprintf("%d", node.MaxLength)
	}
	if node.Disabled {
		attrs["disabled"] = ""
	}
	attrs["data-gfw-view-input"] = node.Action
	if node.ChangeAction != "" {
		attrs["data-gfw-view-change"] = node.ChangeAction
	}
	viewValuesJSON(attrs, "data-gfw-view-values", node.Values)
	attrs["autocomplete"] = "off"
	switch node.Keyboard {
	case "number":
		attrs["inputmode"] = "numeric"
	case "decimal":
		attrs["inputmode"] = "decimal"
	case "email":
		attrs["inputmode"] = "email"
	case "phone":
		attrs["inputmode"] = "tel"
	case "url":
		attrs["inputmode"] = "url"
	case "search":
		attrs["inputmode"] = "search"
		attrs["enterkeyhint"] = "search"
	}
	if node.Multiline {
		attrs["rows"] = "3"
		return render.Tag("textarea", attrs, render.Text(node.Value))
	}
	attrs["type"] = "text"
	switch {
	case node.Secure:
		attrs["type"] = "password"
		attrs["autocomplete"] = "current-password"
	case node.Keyboard == "email":
		attrs["type"] = "email"
	case node.Keyboard == "phone":
		attrs["type"] = "tel"
	case node.Keyboard == "url":
		attrs["type"] = "url"
	case node.Keyboard == "search":
		attrs["type"] = "search"
	}
	if node.Value != "" {
		attrs["value"] = node.Value
	}
	return render.VoidTag("input", attrs)
}

func sliderMarkup(node nativeui.View, attrs map[string]string) render.HTML {
	if name := viewControlName(node); name != "" {
		attrs["aria-label"] = name
	}
	if node.AccessibilityHint != "" {
		attrs["aria-description"] = node.AccessibilityHint
	}
	attrs["type"] = "range"
	attrs["min"] = viewNumber(node.Min)
	attrs["max"] = viewNumber(node.Max)
	attrs["value"] = viewNumber(node.SliderValue)
	if node.Step > 0 {
		attrs["step"] = viewNumber(node.Step)
	} else {
		attrs["step"] = "any"
	}
	if node.Disabled {
		attrs["disabled"] = ""
	}
	attrs["data-gfw-view-slider"] = node.Action
	viewValuesJSON(attrs, "data-gfw-view-values", node.Values)
	return render.VoidTag("input", attrs)
}

// viewNumber formats a slider number the way every renderer sends it.
func viewNumber(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func pickerMarkup(node nativeui.View, attrs map[string]string) render.HTML {
	name := viewControlName(node)
	if node.PickerStyle == "menu" {
		if name != "" {
			attrs["aria-label"] = name
		}
		if node.AccessibilityHint != "" {
			attrs["aria-description"] = node.AccessibilityHint
		}
		if node.Disabled {
			attrs["disabled"] = ""
		}
		attrs["data-gfw-view-select"] = node.Action
		viewValuesJSON(attrs, "data-gfw-view-values", node.Values)
		options := make([]render.HTML, 0, len(node.Options)+1)
		if node.Selected == "" {
			options = append(options, render.Tag("option", map[string]string{"value": "", "selected": "", "disabled": ""}, render.Text("Choose…")))
		}
		for _, option := range node.Options {
			optionAttrs := map[string]string{"value": option.Value}
			if option.Value == node.Selected {
				optionAttrs["selected"] = ""
			}
			options = append(options, render.Tag("option", optionAttrs, render.Text(option.Label)))
		}
		return render.Tag("select", attrs, options...)
	}
	attrs["role"] = "radiogroup"
	if name != "" {
		attrs["aria-label"] = name
	}
	if node.AccessibilityHint != "" {
		attrs["aria-description"] = node.AccessibilityHint
	}
	if node.Disabled {
		attrs["aria-disabled"] = "true"
	}
	attrs["data-gfw-view-picker"] = node.Action
	viewValuesJSON(attrs, "data-gfw-view-values", node.Values)
	focusable := node.Selected
	if focusable == "" {
		focusable = node.Options[0].Value
	}
	buttons := make([]render.HTML, 0, len(node.Options))
	for _, option := range node.Options {
		b := map[string]string{"type": "button", "role": "radio", "class": "gfw-v-segment", "data-gfw-pick-value": option.Value,
			"aria-checked": "false", "tabindex": "-1"}
		if option.Value == node.Selected {
			b["aria-checked"] = "true"
		}
		if option.Value == focusable {
			b["tabindex"] = "0"
		}
		if node.Disabled {
			b["disabled"] = ""
		}
		buttons = append(buttons, render.Tag("button", b, render.Text(option.Label)))
	}
	return render.Tag("div", attrs, buttons...)
}

func overlayMarkup(node nativeui.View, attrs map[string]string, children []render.HTML) render.HTML {
	style := node.OverlayStyle
	if style == "" {
		style = "sheet"
	}
	panel := map[string]string{"class": "gfw-overlay-panel", "data-gfw-overlay-panel": "", "role": "dialog", "aria-modal": "true", "tabindex": "-1"}
	if name := viewControlName(node); name != "" {
		panel["aria-label"] = name
	}
	delete(attrs, "aria-label")
	if node.AccessibilityHint != "" {
		panel["aria-description"] = node.AccessibilityHint
	}
	delete(attrs, "aria-description")
	// The node's own style dresses the panel; the root keeps the backdrop.
	var rootStyles, panelStyles []string
	for _, decl := range strings.Split(attrs["data-gfw-vstyle"], ";") {
		switch {
		case decl == "":
		case strings.HasPrefix(decl, "--gfw-overlay-backdrop:"):
			rootStyles = append(rootStyles, decl)
		default:
			panelStyles = append(panelStyles, decl)
		}
	}
	delete(attrs, "data-gfw-vstyle")
	if len(rootStyles) > 0 {
		attrs["data-gfw-vstyle"] = strings.Join(rootStyles, ";")
	}
	if len(panelStyles) > 0 {
		panel["data-gfw-vstyle"] = strings.Join(panelStyles, ";")
	}
	attrs["data-gfw-overlay"] = style
	if node.Open {
		attrs["data-gfw-open"] = ""
	} else {
		attrs["inert"] = ""
		attrs["aria-hidden"] = "true"
	}
	if node.DismissAction != "" {
		attrs["data-gfw-overlay-dismiss"] = node.DismissAction
		viewValuesJSON(attrs, "data-gfw-overlay-values", node.Values)
	}
	scrim := render.Tag("div", map[string]string{"class": "gfw-overlay-scrim", "data-gfw-overlay-scrim": "", "aria-hidden": "true"})
	return render.Tag("div", attrs, scrim, render.Tag("div", panel, children...))
}

func cssTextStyle(t nativeui.TextStyle) []string {
	var out []string
	if t.Size > 0 {
		out = append(out, fmt.Sprintf("font-size:%.2fpx", t.Size))
	}
	switch t.Weight {
	case "light":
		out = append(out, "font-weight:300")
	case "regular":
		out = append(out, "font-weight:400")
	case "medium":
		out = append(out, "font-weight:500")
	case "semibold":
		out = append(out, "font-weight:600")
	case "bold":
		out = append(out, "font-weight:700")
	case "heavy":
		out = append(out, "font-weight:800")
	}
	if t.ColorHex != "" {
		out = append(out, "color:"+t.ColorHex)
	}
	switch t.Align {
	case "center":
		out = append(out, "text-align:center")
	case "trailing":
		out = append(out, "text-align:end")
	case "leading":
		out = append(out, "text-align:start")
	}
	if t.Tabular {
		out = append(out, "font-variant-numeric:tabular-nums")
	}
	if t.Monospace {
		out = append(out, "font-family:ui-monospace,SFMono-Regular,Menlo,monospace")
	}
	if t.Shadow != nil {
		col := cssColorWithOpacity(t.Shadow.ColorHex, t.Shadow.Opacity)
		out = append(out, fmt.Sprintf("text-shadow:%.1fpx %.1fpx %.1fpx %s", t.Shadow.DX, t.Shadow.DY, t.Shadow.Radius, col))
	}
	return out
}

func cssColorWithOpacity(hex string, opacity float64) string {
	if opacity <= 0 || opacity >= 1 || len(hex) != 7 || hex[0] != '#' {
		return hex
	}
	var r, g, b int
	if _, err := fmt.Sscanf(hex[1:], "%02x%02x%02x", &r, &g, &b); err != nil {
		return hex
	}
	return fmt.Sprintf("rgba(%d,%d,%d,%.3f)", r, g, b, opacity)
}

func cssFill(f nativeui.Fill) string {
	if f.SolidHex != "" {
		return f.SolidHex
	}
	if g := f.Gradient; g != nil && len(g.Stops) >= 2 {
		stops := make([]string, len(g.Stops))
		for i, st := range g.Stops {
			stops[i] = fmt.Sprintf("%s %.1f%%", st.ColorHex, st.Location*100)
		}
		if g.Kind == "radial" {
			return "radial-gradient(circle," + strings.Join(stops, ",") + ")"
		}
		return fmt.Sprintf("linear-gradient(%.1fdeg,%s)", g.AngleDeg, strings.Join(stops, ","))
	}
	return ""
}

func cssAlign(align string) string {
	switch align {
	case "leading":
		return "flex-start"
	case "center":
		return "center"
	case "trailing":
		return "flex-end"
	case "fill":
		return "stretch"
	default:
		return ""
	}
}

func cssJustify(justify string) string {
	switch justify {
	case "start":
		return "flex-start"
	case "center":
		return "center"
	case "end":
		return "flex-end"
	case "space-between":
		return "space-between"
	case "equal":
		return "space-evenly"
	default:
		return ""
	}
}
