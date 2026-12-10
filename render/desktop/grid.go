package desktop

import (
	"fmt"
	"image"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type screenGrid struct {
	list  *nativeframe.ListView
	focus func(string)
}

type placedGridTile struct {
	grid    screenGrid
	index   int
	columns int
	open    bool
}

func gridPrefix(p nativeframe.PaneView) string {
	return fmt.Sprintf("%s-grid-%d-", paneKey(p), p.List.Grid.Key)
}

func gridFocusKey(p nativeframe.PaneView) string {
	if i := p.List.GridFocusIndex(); i >= 0 {
		return gridPrefix(p) + "tile-" + p.List.Rows[i].ID
	}
	return ""
}

func (w *screens) gridNodes(p nativeframe.PaneView) Node {
	list := p.List
	key, level, prefix := list.Grid.Key, p.Level, gridPrefix(p)
	grid := screenGrid{list: list, focus: func(id string) { w.controller.FocusGridItem(level, key, id) }}
	node := Node{kind: gridNode, value: grid, children: make([]Node, 0, len(list.Rows))}
	for i, row := range list.Rows {
		open := func() { w.controller.OpenGridItem(level, key, row.ID) }
		name, tileKey := row.GridName(), prefix+"tile-"+row.ID
		var tile Node
		if list.Multiple {
			tile = Checkbox(tileKey, Toggle{Label: name, Checked: slices.Contains(list.Chosen, i), Disabled: !row.Selectable,
				Change: func(bool) { w.controller.ToggleGridItem(level, key, row.ID) }})
			if row.Enabled {
				button := PushButton(prefix+"open-"+row.ID, Button{Label: "Open " + name, Press: open})
				tile = VStack(2, tile.Height(nativeframe.GridHeight-32), button.Height(30))
			}
		} else {
			tile = PushButton(tileKey, Button{Label: name, Press: open, Disabled: !row.Enabled})
		}
		node.children = append(node.children, tile)
	}
	return node
}

func gridExtent(node Node, width int) int {
	list := node.value.(screenGrid).list
	columns := nativeframe.GridColumns(width, list.Grid.Columns)
	return nativeframe.GridExtent(len(list.Rows), columns, nativeframe.GridHeight, nativeframe.GridGap)
}

func (s *scene) placeGrid(node Node, box image.Rectangle) {
	grid := node.value.(screenGrid)
	columns := nativeframe.GridColumns(box.Dx(), grid.list.Grid.Columns)
	height, gap := nativeframe.GridHeight, nativeframe.GridGap
	for i, child := range node.children {
		x, width := nativeframe.GridSlot(box.Dx(), columns, i%columns, gap)
		at := box.Min.Add(image.Pt(x, i/columns*(height+gap)))
		start := len(s.items)
		s.place(child, image.Rectangle{Min: at, Max: at.Add(image.Pt(width, height))})
		for j := start; j < len(s.items); j++ {
			s.items[j].grid = &placedGridTile{grid: grid, index: i, columns: columns, open: j > start}
		}
	}
}

func (item placedNode) rememberGridFocus() {
	if tile := item.grid; tile != nil {
		tile.grid.focus(tile.grid.list.Rows[tile.index].ID)
	}
}

func (item placedNode) gridHelp() string {
	if tile := item.grid; tile != nil && tile.index == tile.grid.list.Selected && (!tile.grid.list.Multiple || tile.open) {
		return "Open in the detail pane."
	}
	return ""
}
