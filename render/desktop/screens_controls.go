package desktop

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// actionNodes are a pane's actions as buttons, with the actions that have
// no icon in a More menu. An action with an icon shows the icon, with its
// label as the button's accessible name and tooltip. The primary action
// comes last.
func (w *screens) actionNodes(p nativeframe.PaneView) []Node {
	key, level := paneKey(p), p.Level
	var nodes []Node
	act := func(id string) func() { return func() { w.controller.Action(level, id) } }
	for _, command := range p.Commands {
		button := Button{Label: command.Label, Press: act(command.ID)}
		width := buttonWidth(command.Label)
		if icon, ok := screenIcons[command.Icon]; ok {
			button.Icon, width = icon, iconButtonWidth
		}
		nodes = append(nodes, PushButton(key+"-do-"+command.ID, button).Width(width))
	}
	if len(p.More) > 0 {
		items := make([]MenuItem, len(p.More))
		for i, more := range p.More {
			items[i] = MenuItem{Label: more.Label, Action: act(more.ID)}
		}
		nodes = append(nodes, MenuButton(key+"-more", Menu{Label: "More", Icon: IconMore, Items: items}).Width(iconButtonWidth))
	}
	if p.Primary != nil {
		nodes = append(nodes, PushButton(key+"-do-"+p.Primary.ID, Button{Label: p.Primary.Label, Press: act(p.Primary.ID)}).Width(buttonWidth(p.Primary.Label)))
	}
	return nodes
}

// screenIcons are the window's icons for nativeui's semantic icons. They
// follow the symbols the other renderers use: SF Symbols on macOS, Segoe
// glyphs on Windows and freedesktop names in GTK.
var screenIcons = map[nativeui.Icon]Icon{
	nativeui.IconAdd:      IconAdd,
	nativeui.IconCompose:  IconCompose,
	nativeui.IconInfo:     IconInfo,
	nativeui.IconShare:    IconShare,
	nativeui.IconFile:     IconFile,
	nativeui.IconPhoto:    IconPhoto,
	nativeui.IconAudio:    IconAudio,
	nativeui.IconNotes:    IconNotes,
	nativeui.IconSettings: IconSettings,
	nativeui.IconRefresh:  IconRefresh,
	nativeui.IconDevice:   IconDevice,
	nativeui.IconBuild:    IconBuild,
}

// bodyNodes are a screen's content under its toolbar. In a sheet the
// flexible parts get a fixed height, since a dialog sizes to its content.
func (w *screens) bodyNodes(p nativeframe.PaneView, sheet, narrow bool) []Node {
	var nodes []Node
	nodes = append(nodes, textLines(p.Prompt)...)
	nodes = append(nodes, textLines(p.Notice)...)
	if progress := p.Progress; progress != nil {
		nodes = append(nodes, Node{kind: progressNode, key: paneKey(p) + "-progress:" + p.Key, value: *progress})
	}
	if p.Text != "" {
		text := Paragraph(p.Text)
		switch {
		case !sheet && p.List == nil && p.Form == nil:
			// Text alone fills the pane, and may run past it, as a
			// log does: a read-only area scrolls it and lets it be
			// selected and copied. The placeholder, never drawn under
			// text, names the area for assistive technology.
			text = TextArea(paneKey(p)+"-text", Field{Placeholder: p.Heading, Value: p.Text, ReadOnly: true})
		case sheet:
			text = text.Height(22 * paragraphLines(p.Text, 64))
		case p.List != nil || p.Form != nil:
			text = text.Height(min(140, 22*paragraphLines(p.Text, 90)))
		}
		nodes = append(nodes, text)
	}
	if p.RichText != nil {
		text := richTextArea(paneKey(p)+"-rich-text:"+p.Key, p.Heading, p.RichText)
		if sheet {
			text = text.Height(264)
		}
		nodes = append(nodes, text)
	}
	if p.View != nil {
		nodes = append(nodes, w.viewNode(p, sheet))
	}
	if p.List != nil {
		nodes = append(nodes, w.listNodes(p, sheet, narrow)...)
	}
	if p.Table != nil {
		nodes = append(nodes, w.tableNodes(p, sheet)...)
	}
	if p.Form != nil {
		nodes = append(nodes, w.formNodes(p, sheet)...)
	}
	if media := w.mediaNodes(p); len(media) != 0 {
		if !sheet && (p.Table != nil || p.List != nil && !p.List.Multiple && p.List.Grid == nil && p.List.Key == "") {
			// The table, the list's table and viewport, and the media cards
			// scroll independently.
			stack := VStack(8, media...)
			media = []Node{Scroll(paneKey(p)+"-media-scroll:"+p.Key, stack).Height(min(192, scrollHeight(stack)))}
		}
		nodes = append(nodes, media...)
	}
	// Without a table, a lone note field or a paragraph to fill the
	// height, an empty node takes the rest of it.
	fills := p.Table != nil || (p.List != nil && (p.List.Grid != nil || len(p.List.Rows) > 0 && !p.List.Multiple && p.List.Key == "")) ||
		(p.Form != nil && multilines(p.Form) == 1) || (p.Text != "" && p.List == nil && p.Form == nil) || p.RichText != nil || p.View != nil
	if !sheet && !fills {
		nodes = append(nodes, Node{})
	}
	return nodes
}

func (w *screens) listNodes(p nativeframe.PaneView, sheet, narrow bool) []Node {
	key, level, list := paneKey(p), p.Level, p.List
	var nodes []Node
	if search := list.Search; search != nil {
		route, value := search.Route, search.Value
		if typed, ok := w.typed[route]; ok {
			value = typed
		}
		nodes = append(nodes, TextInput(key+"-search", Field{Placeholder: search.Placeholder, Value: value, Change: func(text string) {
			w.typed[route] = text
			w.controller.Search(level, text)
		}}).Height(40))
	}
	// Filters sit side by side, or one a row in a narrow pane.
	switch filters := w.filterNodes(p); {
	case len(filters) == 0:
	case narrow:
		nodes = append(nodes, filters...)
	default:
		for i := range filters {
			if filters[i].width == 0 { // a select box; a check box fits its label
				filters[i] = filters[i].Width(180)
			}
		}
		nodes = append(nodes, HStack(8, append(filters, Node{})...).Height(34))
	}
	// A table names its list in its header; other lists show it as text.
	if len(list.Rows) == 0 || list.Multiple || list.Grid != nil || list.Key != "" {
		nodes = append(nodes, textLines(list.Header)...)
	}
	switch {
	case len(list.Rows) == 0:
		nodes = append(nodes, textLines(list.Empty)...)
	case list.Grid != nil:
		nodes = append(nodes, w.gridNodes(p))
	case list.Key != "":
		nodes = append(nodes, w.sectionNodes(p, sheet)...)
	case list.Multiple:
		// Check boxes: arrow keys in a table select a row, which here
		// would add it to the selection. Side by side, picking one row
		// opens it; one screen at a time, and in a sheet, picking keeps
		// the list, so each row that leads somewhere has an Open button.
		open := sheet || !w.wide
		for i, row := range list.Rows {
			label := row.Title
			if row.Detail != "" {
				label += " · " + row.Detail
			}
			index := i
			check := Checkbox(fmt.Sprintf("%s-pick-%d", key, i), Toggle{Label: label, Checked: slices.Contains(list.Chosen, i), Disabled: !row.Selectable,
				Change: func(on bool) { w.controller.Select(level, toggled(list.Chosen, index, on)) }})
			if open && row.Enabled {
				check = HStack(8, check, PushButton(fmt.Sprintf("%s-open-%d", key, i), Button{Label: "Open", Press: func() { w.controller.OpenRow(level, index) }}).Width(buttonWidth("Open"))).Height(34)
			}
			nodes = append(nodes, check)
		}
	default:
		// A list row: the title over its subtitle, the metadata at the
		// right, as the native renderers draw it.
		rows := list.Rows
		field := func(get func(nativeframe.RowView) string) func(int) string {
			return func(row int) string {
				if row < 0 || row >= len(rows) {
					return ""
				}
				return get(rows[row])
			}
		}
		table := VirtualTable(key+"-rows", Table{Key: p.Key, Columns: []Column{{Title: firstNonEmpty(list.Header, p.Heading)}},
			Count: len(rows), Selected: list.Selected,
			Cell:     func(row, _ int) string { return field(func(r nativeframe.RowView) string { return r.Title })(row) },
			Subtitle: field(func(r nativeframe.RowView) string { return r.Subtitle }),
			Trailing: field(func(r nativeframe.RowView) string { return r.Metadata }),
			Select:   func(row int) { w.controller.OpenRow(level, row) },
		})
		if list.Reorder {
			pick := table.value.(Table)
			pick.Select = func(row int) { w.controller.PickReorderRow(level, p.Key, rows[row].ID) }
			table.value = pick
			table.rowID = func(row int) string { return p.Route + "/" + rows[row].ID }
			table.activateRow = func(row int) { w.controller.OpenReorderRow(level, p.Key, rows[row].ID) }
		}
		if sheet {
			table = table.Height(240)
		}
		nodes = append(nodes, table)
		if list.Reorder {
			nodes = append(nodes, w.reorderButtons(p))
		}
	}
	nodes = append(nodes, textLines(list.Footer)...)
	if list.More != "" {
		nodes = append(nodes, PushButton(key+"-load-more", Button{Label: list.More, Disabled: list.Loading, Press: func() { w.controller.LoadMore(level) }}).Width(buttonWidth(list.More)))
	}
	return nodes
}

func (w *screens) reorderButtons(p nativeframe.PaneView) Node {
	key, list := paneKey(p), p.List
	var row nativeframe.RowView
	if list.Selected >= 0 {
		row = list.Rows[list.Selected]
	}
	open := PushButton(key+"-row-open:"+p.Key+":"+row.ID, Button{Label: "Open", Disabled: !row.Enabled,
		Press: func() { w.controller.OpenReorderRow(p.Level, p.Key, row.ID) }}).Width(buttonWidth("Open"))
	open.help = row.Title
	move := func(id, label string, target *nativeframe.RowMoveTarget) Node {
		button := Button{Label: label, Disabled: target == nil}
		if target != nil {
			id += ":" + p.Key + ":" + target.Key()
			button.Press = func() { w.controller.MoveRow(*target) }
		}
		node := PushButton(key+id, button).Width(buttonWidth(label))
		node.help = row.Title
		node.returnFocus = key + "-rows"
		return node
	}
	return HStack(8, open, move("-move-up", "Move up", list.MoveUp), move("-move-down", "Move down", list.MoveDown), Node{}).Height(34)
}

// filterNodes are a list's filters: a select box for a choice, a check
// box for a toggle.
func (w *screens) filterNodes(p nativeframe.PaneView) []Node {
	key, level := paneKey(p), p.Level
	var nodes []Node
	for _, filter := range p.List.Filters {
		filter := filter
		switch filter.Kind {
		case "toggle":
			nodes = append(nodes, Checkbox(key+"-filter-"+filter.Key, Toggle{Label: filter.Label, Checked: filter.Value == "true", Disabled: filter.Disabled,
				Change: func(on bool) { w.controller.Query(level, filter.Key, strconv.FormatBool(on)) }}).Width(buttonWidth(filter.Label)+24))
		default:
			nodes = append(nodes, w.choiceNode(key+"-filter-"+filter.Key, filter, func(value string) { w.controller.Query(level, filter.Key, value) }))
		}
	}
	return nodes
}

// choiceNode is a select box over a field's options. It lists a disabled
// option only while it is the field's value, so a form that opens on a
// retired choice shows it without offering it again. A disabled field's
// box takes no input.
func (w *screens) choiceNode(key string, field nativeframe.FieldView, change func(string)) Node {
	var options []nativeframe.OptionView
	for _, option := range field.Options {
		if !option.Disabled || option.Value == field.Value {
			options = append(options, option)
		}
	}
	labels := make([]string, len(options))
	selected := -1
	for i, option := range options {
		labels[i] = option.Label
		if option.Value == field.Value {
			selected = i
		}
	}
	choice := Choice{Options: labels, Selected: selected}
	if !field.Disabled {
		choice.Change = func(i int) {
			if i >= 0 && i < len(options) && !options[i].Disabled {
				change(options[i].Value)
			}
		}
	}
	return SelectBox(key, choice)
}

func (w *screens) formNodes(p nativeframe.PaneView, sheet bool) []Node {
	level, form := p.Level, p.Form
	submit := func() {
		if id := p.Default(); id != "" {
			w.controller.Action(level, id)
		}
	}
	var nodes []Node
	details := false
	for _, field := range form.Fields {
		field := field
		if field.Detail && !details && form.DetailsTitle != "" {
			details = true
			nodes = append(nodes, Heading(form.DetailsTitle).Height(32))
		}
		fieldKey := formFieldKey(p, field)
		edit := func(value string) { w.controller.Edit(level, field.Key, value) }
		label := field.Label
		if field.Required {
			label += " (required)"
		}
		switch field.Kind {
		case "multiline":
			area := TextArea(fieldKey, Field{Label: label, Value: field.Value, Placeholder: field.Placeholder, Error: field.Error, Disabled: field.Disabled, Change: edit, Submit: submit})
			if sheet || multilines(form) > 1 {
				area = area.Height(140)
			}
			nodes = append(nodes, area)
		case "toggle":
			nodes = append(nodes, Switch(fieldKey, Toggle{Label: label, Checked: field.Value == "true", Disabled: field.Disabled,
				Change: func(on bool) { edit(strconv.FormatBool(on)) }}))
			if field.Error != "" {
				nodes = append(nodes, Text(field.Error))
			}
		case "select", nativeui.FieldCombobox:
			nodes = append(nodes, Text(label), w.choiceNode(fieldKey, field, edit).Width(260))
			if field.Error != "" {
				nodes = append(nodes, Text(field.Error))
			}
		case "slider":
			value, _ := field.Slider.Parse(field.Value)
			slider := Slider(fieldKey, Range{Label: field.Label, Value: float64(value),
				Min: field.Slider.Min, Max: field.Slider.Max, Step: float64(field.Slider.Step), Disabled: field.Disabled,
				Change: func(value float64) { edit(strconv.Itoa(int(value))) }})
			slider.help = field.Error
			nodes = append(nodes, HStack(8, slider, Text(field.Value).Width(60)))
			if field.Error != "" {
				nodes = append(nodes, Text(field.Error))
			}
		default: // text, secure text, date, time and number
			placeholder := field.Placeholder
			if placeholder == "" && field.Kind == "date" {
				placeholder = "YYYY-MM-DD"
			}
			if placeholder == "" && field.Kind == "time" {
				placeholder = "HH:MM"
			}
			nodes = append(nodes, TextInput(fieldKey, Field{Label: label, Value: field.Value, Placeholder: placeholder,
				Error: field.Error, Disabled: field.Disabled, ReadOnly: field.ReadOnly, secure: field.Kind == nativeui.FieldSecureText, Change: edit, Submit: submit}))
		}
	}
	nodes = append(nodes, textLines(form.Status)...)
	return nodes
}
