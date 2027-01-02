package widget

import (
	"github.com/DonaldMurillo/gofastr-native/tui/cell"
	"github.com/DonaldMurillo/gofastr-native/tui/layout"
	"github.com/DonaldMurillo/gofastr-native/tui/view"
)

// Direction is a main axis.
type Direction uint8

const (
	Horizontal Direction = iota
	Vertical
)

// Flex lays children out in a row or column. Each child's main-axis size
// comes from wrapping it in Item (Grow, Fixed, ...); unwrapped children
// size to their content. On the cross axis children stretch unless Align
// says otherwise.
type Flex struct {
	Dir     Direction
	Gap     int
	Align   layout.Align // cross axis; Stretch by default
	Justify layout.Align // main axis, when children leave space: Start, Center or End
	Style   cell.Style   // background
}

// Row lays children out left to right.
func Row(children ...view.Element) view.Element {
	return view.E(Flex{Dir: Horizontal, Align: layout.Stretch}, children...)
}

// Column lays children out top to bottom.
func Column(children ...view.Element) view.Element {
	return view.E(Flex{Dir: Vertical, Align: layout.Stretch}, children...)
}

// Item sets how a flex child is sized along the main axis.
type Item struct {
	Sizing layout.Sizing
	Align  layout.Align // overrides the container's cross alignment when set
	align  bool
}

func (it Item) Layout(n *view.Node, c layout.Constraints) layout.Size {
	if n.Len() == 0 {
		return layout.Size{}
	}
	return n.LayoutChild(0, c)
}
func (Item) Draw(*view.Node, *view.Canvas) {}

// Grow makes e take a weighted share of the free space.
func Grow(weight int, e view.Element) view.Element {
	return view.E(Item{Sizing: layout.Grow(weight)}, e).WithKey(e.Key)
}

// Fixed gives e exactly n cells along the main axis.
func Fixed(n int, e view.Element) view.Element {
	return view.E(Item{Sizing: layout.Fixed(n)}, e).WithKey(e.Key)
}

// Percent gives e p percent of the main axis.
func Percent(p int, e view.Element) view.Element {
	return view.E(Item{Sizing: layout.Percent(p)}, e).WithKey(e.Key)
}

// Sized wraps e with any sizing.
func Sized(s layout.Sizing, e view.Element) view.Element {
	return view.E(Item{Sizing: s}, e).WithKey(e.Key)
}

// Aligned overrides the cross-axis alignment of one flex child.
func Aligned(a layout.Align, e view.Element) view.Element {
	return view.E(Item{Sizing: layout.Auto(), Align: a, align: true}, e).WithKey(e.Key)
}

// Spacer takes the free space in a row or column.
func Spacer() view.Element { return view.E(Item{Sizing: layout.Grow(1)}) }

func (f Flex) axis(s layout.Size) (main, cross int) {
	if f.Dir == Horizontal {
		return s.W, s.H
	}
	return s.H, s.W
}

func (f Flex) size(main, cross int) layout.Size {
	if f.Dir == Horizontal {
		return layout.Size{W: main, H: cross}
	}
	return layout.Size{W: cross, H: main}
}

func (f Flex) constraints(mainMin, mainMax, crossMin, crossMax int) layout.Constraints {
	if f.Dir == Horizontal {
		return layout.Constraints{MinW: mainMin, MaxW: mainMax, MinH: crossMin, MaxH: crossMax}
	}
	return layout.Constraints{MinW: crossMin, MaxW: crossMax, MinH: mainMin, MaxH: mainMax}
}

func (f Flex) collectItems(n *view.Node) ([]layout.Sizing, []layout.Align) {
	count := n.Len()
	items := make([]layout.Sizing, count)
	aligns := make([]layout.Align, count)
	for i := range items {
		items[i], aligns[i] = layout.Auto(), f.Align
		if it, ok := n.Child(i).Widget().(Item); ok {
			items[i] = it.Sizing
			if it.align {
				aligns[i] = it.Align
			}
		}
	}
	return items, aligns
}

// isLeaf reports whether n lays out no children of its own. Only a leaf can
// keep the layout it was measured with: a container shares out and aligns
// within the larger space it was measured in.
func isLeaf(n *view.Node) bool {
	for n.Len() == 1 {
		if _, ok := n.Widget().(Item); !ok {
			return false
		}
		n = n.Child(0)
	}
	return n.Len() == 0
}

func (f Flex) resolveCrossSizes(
	n *view.Node,
	sizes []int,
	aligns []layout.Align,
	pass1Measured []bool,
	pass1Main, pass1Cross []int,
	crossMin, crossMax int,
	fixedCross bool,
) ([]int, int) {
	crossSize := crossMin
	childCross := make([]int, len(sizes))
	for i, s := range sizes {
		cMin := 0
		if fixedCross && aligns[i] == layout.Stretch {
			cMin = crossMax
		}
		if pass1Measured[i] && pass1Main[i] == s && isLeaf(n.Child(i)) {
			childCross[i] = pass1Cross[i]
		} else {
			_, childCross[i] = f.axis(n.LayoutChild(i, f.constraints(s, s, cMin, crossMax)))
		}
		crossSize = max(crossSize, childCross[i])
	}
	if fixedCross {
		return childCross, crossMax
	}
	for i, s := range sizes {
		if aligns[i] == layout.Stretch && childCross[i] != crossSize {
			_, childCross[i] = f.axis(n.LayoutChild(i, f.constraints(s, s, crossSize, crossSize)))
		}
	}
	return childCross, crossSize
}

func (f Flex) Layout(n *view.Node, c layout.Constraints) layout.Size {
	mainMax, crossMax := f.axis(c.Max())
	_, crossMin := f.axis(layout.Size{W: c.MinW, H: c.MinH})
	fixedCross := crossMin == crossMax
	items, aligns := f.collectItems(n)
	count := len(items)
	pass1Measured := make([]bool, count)
	pass1Main := make([]int, count)
	pass1Cross := make([]int, count)
	sizes := layout.Distribute(mainMax, f.Gap, items, func(i, limit int) int {
		cMin := 0
		if fixedCross && aligns[i] == layout.Stretch {
			cMin = crossMax
		}
		m, cr := f.axis(n.LayoutChild(i, f.constraints(0, limit, cMin, crossMax)))
		pass1Measured[i] = true
		pass1Main[i] = m
		pass1Cross[i] = cr
		return m
	})
	used := 0
	for i, s := range sizes {
		used += s
		if i > 0 {
			used += f.Gap
		}
	}
	main := used
	if c.MinW == c.MaxW && f.Dir == Horizontal || c.MinH == c.MaxH && f.Dir == Vertical {
		main = mainMax
	}
	pos := f.Justify.Offset(main, used)
	// The flex is as thick as its thickest child, or all it may be when its
	// cross axis is fixed. Stretched children then fill that.
	childCross, crossSize := f.resolveCrossSizes(n, sizes, aligns, pass1Measured, pass1Main, pass1Cross, crossMin, crossMax, fixedCross)
	for i, s := range sizes {
		off := aligns[i].Offset(crossSize, childCross[i])
		if f.Dir == Horizontal {
			n.Place(i, layout.Point{X: pos, Y: off})
		} else {
			n.Place(i, layout.Point{X: off, Y: pos})
		}
		pos += s + f.Gap
	}
	return f.size(main, crossSize)
}

func (f Flex) Draw(_ *view.Node, c *view.Canvas) {
	if f.Style != (cell.Style{}) {
		c.Fill(layout.Rect{W: c.Size().W, H: c.Size().H}, f.Style)
	}
}
