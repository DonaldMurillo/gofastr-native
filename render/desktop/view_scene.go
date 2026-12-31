package desktop

import (
	"image"
	"math"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// placeView lays a view host node's tree out in its box and places the
// component nodes mounted in its slots where the slots are, clipped to
// the scroll areas around them.
func (s *scene) placeView(item placedNode) {
	content, _ := item.node.value.(viewContent)
	if item.state.view == nil {
		item.state.view = newViewHost(s.viewClock, s.viewText)
	}
	host := item.state.view
	if s.viewText != nil {
		host.text = s.viewText
	}
	box := item.box
	slotSizes := map[string]float64{}
	for id, index := range content.slots {
		if index >= 0 && index < len(item.node.children) {
			slotSizes[id] = float64(scrollHeightAt(item.node.children[index], box.Dx()))
		}
	}
	host.setSafeAreaTop(s.safeAreaTop)
	host.update(content, viewSize{float64(box.Dx()), float64(box.Dy())}, slotSizes)
	host.moved = false
	s.items = append(s.items, item)
	if !host.hasSlots() {
		return
	}
	frames := host.slotFrames(host.now())
	for id, index := range content.slots {
		frame, ok := frames[id]
		if !ok || index < 0 || index >= len(item.node.children) {
			continue
		}
		rect, clip := viewPixels(box.Min, frame.box), viewPixels(box.Min, frame.clip).Intersect(box)
		if clip.Empty() {
			continue
		}
		scroll, scrollClip, opacity := s.inScroll, s.scrollClip, s.inOpacity
		if s.inScroll == "" {
			s.inScroll = item.node.key
		} else {
			clip = clip.Intersect(s.scrollClip)
		}
		if clip.Empty() {
			s.inScroll, s.scrollClip, s.inOpacity = scroll, scrollClip, opacity
			continue
		}
		slotAlpha := frame.alpha
		if opacity > 0 {
			slotAlpha *= opacity
		}
		if slotAlpha <= 0.003 {
			s.inScroll, s.scrollClip, s.inOpacity = scroll, scrollClip, opacity
			continue
		}
		s.scrollClip = clip
		if slotAlpha < 0.999 {
			s.inOpacity = slotAlpha
		} else {
			s.inOpacity = 0
		}
		s.place(item.node.children[index], rect)
		s.inScroll, s.scrollClip, s.inOpacity = scroll, scrollClip, opacity
	}
}

// viewPixels is r, in a host's logical pixels, in the window's whole
// logical pixels with the host at origin.
func viewPixels(origin image.Point, r viewRect) image.Rectangle {
	return image.Rect(
		origin.X+int(math.Floor(r.X)), origin.Y+int(math.Floor(r.Y)),
		origin.X+int(math.Ceil(r.X+r.W)), origin.Y+int(math.Ceil(r.Y+r.H)),
	)
}

// viewLocal is window point p in a host's logical pixels, at the center
// of the logical pixel.
func viewLocal(box image.Rectangle, p image.Point) viewPoint {
	return viewPoint{float64(p.X-box.Min.X) + 0.5, float64(p.Y-box.Min.Y) + 0.5}
}

// viewSlotNode lays the nodes of one mounted component out as a column.
func viewSlotNode(nodes []Node) Node {
	if len(nodes) == 1 {
		return nodes[0]
	}
	return VStack(8, nodes...)
}

// viewSlotIDs lists the component IDs the view's slots name, in tree
// order.
func viewSlotIDs(root *nativeui.View) []string {
	var ids []string
	var walk func(v *nativeui.View)
	walk = func(v *nativeui.View) {
		if v.Kind == nativeui.ViewSlot && v.ComponentID != "" {
			ids = append(ids, v.ComponentID)
		}
		for i := range v.Children {
			walk(&v.Children[i])
		}
	}
	if root != nil {
		walk(root)
	}
	return ids
}
