package desktop

import (
	"slices"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func (w *screens) sectionNodes(p nativeframe.PaneView, sheet bool) []Node {
	list := p.List
	key := paneKey(p) + "-list:" + list.Key
	var nodes []Node
	for _, section := range list.Sections {
		header := Heading(section.Header).Height(30)
		header.key = key + "-section:" + section.ID
		nodes = append(nodes, header)
		for i := section.Start; i < section.End; i++ {
			row := list.Rows[i]
			rowKey := key + "-row:" + row.ID
			label := row.Title
			if row.Detail != "" {
				label += " · " + row.Detail
			}
			open := func() { w.controller.OpenRow(p.Level, i) }
			entry := PushButton(rowKey, Button{Label: label, Disabled: !row.Enabled, Press: open})
			if list.Multiple {
				entry = Checkbox(rowKey, Toggle{Label: label, Checked: slices.Contains(list.Chosen, i), Disabled: !row.Selectable,
					Change: func(on bool) { w.controller.Select(p.Level, toggled(list.Chosen, i, on)) }})
			}
			entry.listRow = true
			entry.listSelected = !list.Multiple && i == list.Selected
			controls := []Node{entry}
			if list.Multiple && row.Enabled && (sheet || !w.wide) {
				controls = append(controls, PushButton(rowKey+"/open", Button{Label: "Open", Press: open}).Width(buttonWidth("Open")))
			}
			if actions := list.RowActions[row.ID]; len(actions) != 0 {
				items := make([]MenuItem, 0, len(actions))
				for _, action := range actions {
					items = append(items, MenuItem{Label: action.Label, Action: func() { w.controller.RowAction(p.Level, row.ID, action.ID) }})
				}
				controls = append(controls, MenuButton(rowKey+"/actions", Menu{Label: "Actions for " + row.Title, Icon: IconMore, Items: items}).Width(iconButtonWidth))
			}
			nodes = append(nodes, HStack(8, controls...).Height(36))
		}
	}
	return nodes
}

// moveListRow focuses an enabled row within the same scroll area. Headings
// and auxiliary buttons retain their regular reading and tab order.
func (s *scene) moveListRow(from placedNode, ev keyEvents) {
	var first, last, previous, next string
	found := false
	for _, item := range s.items {
		if item.scroll != from.scroll || !item.node.listRow || !item.focusable() {
			continue
		}
		key := item.node.key
		if first == "" {
			first = key
		}
		last = key
		switch {
		case key == from.node.key:
			found = true
		case !found:
			previous = key
		case next == "":
			next = key
		}
	}
	var target string
	switch {
	case ev.home:
		target = first
	case ev.end:
		target = last
	case ev.up:
		target = previous
	case ev.down:
		target = next
	}
	if target != "" {
		s.request(target)
	}
}
