package tui

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/DonaldMurillo/gofastr-native/tui/cell"
	"github.com/DonaldMurillo/gofastr-native/tui/input"
	"github.com/DonaldMurillo/gofastr-native/tui/layout"
	"github.com/DonaldMurillo/gofastr-native/tui/view"
	"github.com/DonaldMurillo/gofastr-native/tui/widget"
)

// Element builds the declarative tui/view element tree for the current frame
// and any active sheet, presentation, leave prompt, or alert modal.
func (s *Session) Element() view.Element {
	frame := s.Frame()
	s.forgetTypedSearch(frame)

	base := s.buildBase(frame)
	layers := []view.Element{widget.Fill(base).WithKey("base")}

	if frame.Sheet != nil {
		layers = append(layers, s.buildSheetModal(*frame.Sheet, frame.Busy).WithKey("sheet-modal"))
	}
	if s.presenting != nil {
		layers = append(layers, s.buildPresentModal(s.presenting).WithKey("present-modal"))
	}
	if s.asking != nil {
		layers = append(layers, s.buildAskModal(s.asking).WithKey("ask-modal"))
	}
	if len(s.alerts) > 0 {
		layers = append(layers, s.buildAlertModal(s.alerts[0]).WithKey("alert-modal"))
	}
	return widget.Layers(layers...)
}

func (s *Session) buildBase(frame nativeframe.Frame) view.Element {
	var rows []view.Element

	// Tab bar when tabs are declared.
	if len(frame.Tabs) > 0 {
		titles := make([]string, len(frame.Tabs))
		for i, tab := range frame.Tabs {
			titles[i] = tab.Label
		}
		var onChange func(int)
		if !frame.Busy && frame.Sheet == nil && !s.hasOverlay() {
			onChange = func(i int) {
				if s.controller.Busy() {
					return
				}
				s.controller.OpenTab(i)
			}
		}
		rows = append(rows, widget.Fixed(1, view.E(widget.TabBar{
			Titles:   titles,
			Active:   frame.ActiveTab,
			OnChange: onChange,
		}).WithKey("tabs")))
	}

	// Main pane(s): master-detail when wide, single pane when narrow.
	var body view.Element
	switch {
	case len(frame.Panes) >= 2:
		left := s.buildPane(frame.Panes[0], frame.Busy, false, "")
		right := s.buildPane(frame.Panes[1], frame.Busy, true, "")
		body = view.E(widget.Split{Dir: widget.Horizontal, First: left, Second: right, Percent: 40, Min: 24}).WithKey("split")
	case len(frame.Panes) == 1 && frame.Placeholder != "":
		left := s.buildPane(frame.Panes[0], frame.Busy, true, "")
		placeholder := widget.Panel("", widget.Center(widget.Styled(frame.Placeholder, widget.Theme.Muted))).WithKey("placeholder")
		body = view.E(widget.Split{Dir: widget.Horizontal, First: left, Second: placeholder, Percent: 40, Min: 24}).WithKey("split-placeholder")
	case len(frame.Panes) == 1:
		body = s.buildPane(frame.Panes[0], frame.Busy, true, "")
	default:
		body = widget.Panel(frame.Title, widget.Label("")).WithKey("empty-pane")
	}
	rows = append(rows, widget.Grow(1, body))

	// Announcement & status bar at the bottom.
	rows = append(rows, widget.Fixed(1, s.buildStatusBar(frame).WithKey("status-bar")))
	return widget.Column(rows...)
}

func (s *Session) buildStatusBar(frame nativeframe.Frame) view.Element {
	var spans []widget.Span
	if frame.Busy {
		spans = append(spans, widget.Span{Text: "[busy] ", Style: widget.Theme.NoticeWarning})
	}
	if frame.Status != "" {
		spans = append(spans, widget.Span{Text: frame.Status, Style: widget.Theme.NoticeInfo})
	} else {
		spans = append(spans, widget.Span{Text: "Tab:focus  Enter:open  Esc:back  q:quit", Style: widget.Theme.Muted})
	}
	return widget.Line(spans...)
}

func (s *Session) buildPane(pane nativeframe.PaneView, busy, autoFocus bool, dismissLabel string) view.Element {
	title := pane.Heading
	if title == "" {
		title = s.app.Name
	}

	var parts []view.Element

	// Header action bar (Dismiss / Back / Primary / Commands / More).
	if bar := s.buildActionBar(pane, busy, dismissLabel); bar.Widget != nil {
		parts = append(parts, widget.Fixed(1, bar))
	}

	if pane.Prompt != "" {
		parts = append(parts, widget.Styled(pane.Prompt, widget.Theme.Muted).WithKey("prompt"))
	}

	if pane.Progress != nil {
		parts = append(parts, s.buildProgress(pane))
	}

	// Screen content.
	var content view.Element
	switch {
	case pane.Form != nil:
		content = s.buildForm(pane, busy, autoFocus)
	case pane.List != nil:
		content = s.buildList(pane, busy, autoFocus)
	case pane.Table != nil:
		content = s.buildTable(pane, busy, autoFocus)
	case pane.RichText != nil:
		content = s.buildRichText(pane.RichText)
	case pane.Text != "":
		content = widget.Scrolling(widget.Paragraph(pane.Text)).WithKey("text-" + pane.Key)
	default:
		content = widget.Label("").WithKey("blank-" + pane.Key)
	}
	parts = append(parts, widget.Grow(1, content))

	paneKey := fmt.Sprintf("pane-%d-%s", pane.Level, pane.Route)
	if pane.Form != nil {
		paneKey = "form-" + pane.Form.Key
	} else if pane.List == nil && pane.Table == nil {
		paneKey = "pane-" + pane.Key
	}

	return widget.Panel(title, widget.Column(parts...)).WithKey(paneKey)
}

func (s *Session) buildActionBar(pane nativeframe.PaneView, busy bool, dismissLabel string) view.Element {
	var buttons []view.Element
	level := pane.Level

	if dismissLabel != "" {
		buttons = append(buttons, view.E(widget.Button{
			Label:    dismissLabel,
			Disabled: busy,
			OnClick: func() {
				if s.controller.Busy() {
					return
				}
				s.controller.CloseSheet()
			},
		}).WithKey("dismiss"))
	}

	if pane.CanGoBack {
		buttons = append(buttons, view.E(widget.Button{
			Label:    "Back",
			Disabled: busy,
			OnClick: func() {
				if s.controller.Busy() {
					return
				}
				s.controller.Back()
			},
		}).WithKey("back"))
	}

	addAction := func(a nativeframe.ActionView) {
		variant := widget.ButtonDefault
		if a.Primary {
			variant = widget.ButtonPrimary
		}
		actionID := a.ID
		label := a.Label
		if label == "" {
			label = a.ID
		}
		buttons = append(buttons, view.E(widget.Button{
			Label:    label,
			Variant:  variant,
			Disabled: busy,
			OnClick: func() {
				if s.controller.Busy() {
					return
				}
				s.controller.Action(level, actionID)
			},
		}).WithKey("act-"+actionID))
	}

	if pane.Primary != nil {
		addAction(*pane.Primary)
	}
	for _, cmd := range pane.Commands {
		addAction(cmd)
	}
	for _, more := range pane.More {
		addAction(more)
	}

	if len(buttons) == 0 {
		return view.Empty
	}
	return view.E(widget.Flex{Dir: widget.Horizontal, Gap: 1, Align: layout.Start}, buttons...).WithKey("action-bar")
}

// --- Lists ---

type listDisplayItem struct {
	header   string // non-empty for section header
	rowIndex int    // index into ListView.Rows, or -1 for header
}

func buildDisplayItems(list *nativeframe.ListView) []listDisplayItem {
	if len(list.Sections) == 0 {
		items := make([]listDisplayItem, len(list.Rows))
		for i := range list.Rows {
			items[i] = listDisplayItem{rowIndex: i}
		}
		return items
	}
	var items []listDisplayItem
	for _, sec := range list.Sections {
		if sec.Header != "" {
			items = append(items, listDisplayItem{header: sec.Header, rowIndex: -1})
		}
		for i := sec.Start; i < sec.End && i < len(list.Rows); i++ {
			items = append(items, listDisplayItem{rowIndex: i})
		}
	}
	return items
}

func (s *Session) buildList(pane nativeframe.PaneView, busy, autoFocus bool) view.Element {
	list := pane.List
	level := pane.Level
	var parts []view.Element

	if list.Header != "" {
		parts = append(parts, widget.Styled(list.Header, widget.Theme.Header).WithKey("list-header"))
	}

	// Search bar.
	if list.Search != nil {
		route := list.Search.Route
		searchVal := list.Search.Value
		if typed, ok := s.typedSearch[route]; ok {
			searchVal = typed
		}
		searchInput := view.E(widget.Input{
			Value:       searchVal,
			Placeholder: list.Search.Placeholder,
			OnChange: func(text string) {
				if s.controller.Busy() {
					return
				}
				s.typedSearch[route] = text
				s.controller.Search(level, text)
			},
			OnSubmit: func(text string) {
				if s.controller.Busy() {
					return
				}
				s.typedSearch[route] = text
				s.controller.Query(level, list.Search.Key, text)
			},
		}).WithKey("search-" + route)
		searchRow := widget.OnKey(func(k input.Key) bool {
			if k.Code == input.KeyEscape && k.Mods == 0 && searchVal != "" {
				s.typedSearch[route] = ""
				s.controller.Query(level, list.Search.Key, "")
				return true
			}
			return false
		}, widget.Row(widget.Label("Search: "), widget.Grow(1, searchInput)))
		parts = append(parts, widget.Fixed(1, searchRow.WithKey("search-row-"+route)))
	}

	// Filters bar.
	if len(list.Filters) > 0 {
		var filters []view.Element
		for _, f := range list.Filters {
			field := f
			switch field.Kind {
			case "toggle":
				checked := field.Value == "true"
				filters = append(filters, view.E(toggleControl{
					label:    field.Label,
					checked:  checked,
					disabled: busy || field.Disabled,
					onToggle: func(next bool) {
						if s.controller.Busy() {
							return
						}
						val := "false"
						if next {
							val = "true"
						}
						s.controller.Query(level, field.Key, val)
					},
				}).WithKey("filter-"+field.Key))
			case "select", nativeui.FieldCombobox:
				filters = append(filters, view.E(choiceControl{
					label:    field.Label,
					value:    field.Value,
					options:  field.Options,
					disabled: busy || field.Disabled,
					onChange: func(val string) {
						if s.controller.Busy() {
							return
						}
						s.controller.Query(level, field.Key, val)
					},
				}).WithKey("filter-"+field.Key))
			}
		}
		if len(filters) > 0 {
			parts = append(parts, widget.Fixed(1, view.E(widget.Flex{Dir: widget.Horizontal, Gap: 2}, filters...).WithKey("filters")))
		}
	}

	// List rows or empty state.
	items := buildDisplayItems(list)
	cursorKey := s.listCursorKey(pane)
	if list.Reorder && list.Selected >= 0 {
		// A completed move or refresh may put the selected ID at a new index.
		delete(s.selectedRow, cursorKey)
	}
	selected := s.resolveListCursor(cursorKey, items, list.Selected)

	if len(list.Rows) == 0 {
		parts = append(parts, widget.Grow(1, widget.Styled(list.Empty, widget.Theme.Muted).WithKey("list-empty")))
	} else {
		listWidget := view.E(widget.List{
			Count:       len(items),
			Selected:    selected,
			AutoFocused: autoFocus,
			Key: func(i int) string {
				if i < 0 || i >= len(items) {
					return strconv.Itoa(i)
				}
				it := items[i]
				if it.rowIndex < 0 {
					return "hdr-" + it.header
				}
				if id := list.Rows[it.rowIndex].ID; id != "" {
					return "row-" + id
				}
				return fmt.Sprintf("row-%d", it.rowIndex)
			},
			Row: func(i int, isSelected bool) view.Element {
				it := items[i]
				if it.rowIndex < 0 {
					return widget.Styled("── "+it.header+" ──", widget.Theme.Header)
				}
				row := list.Rows[it.rowIndex]
				return listRowLabel(list, it.rowIndex, row)
			},
			OnSelect: func(next int) {
				if next < 0 || next >= len(items) {
					return
				}
				// Skip section headers when stepping with Up/Down.
				if items[next].rowIndex < 0 {
					dir := 1
					if next < selected {
						dir = -1
					}
					for idx := next + dir; idx >= 0 && idx < len(items); idx += dir {
						if items[idx].rowIndex >= 0 {
							next = idx
							break
						}
					}
				}
				if next >= 0 && next < len(items) && items[next].rowIndex >= 0 {
					if list.Reorder && !s.controller.PickReorderRow(level, pane.Key, list.Rows[items[next].rowIndex].ID) {
						return
					}
					s.selectedRow[cursorKey] = next
				}
			},
			OnActivate: func(i int) {
				if s.controller.Busy() || i < 0 || i >= len(items) {
					return
				}
				it := items[i]
				if it.rowIndex < 0 {
					return
				}
				row := list.Rows[it.rowIndex]
				if !row.Enabled {
					return // disabled row refusal
				}
				s.selectedRow[cursorKey] = i
				s.controller.OpenRow(level, it.rowIndex)
			},
		}).WithKey("list-rows-" + pane.Route)

		if list.Reorder {
			listWidget = s.reorderKeys(listWidget, list, items, selected)
		}
		// Space toggles multi-selection when list.Multiple is enabled.
		if list.Multiple {
			listWidget = widget.OnKey(func(k input.Key) bool {
				if k.Code != input.KeyRune || k.Rune != ' ' || k.Mods != 0 {
					return false
				}
				if s.controller.Busy() || selected < 0 || selected >= len(items) {
					return true
				}
				it := items[selected]
				if it.rowIndex < 0 || !list.Rows[it.rowIndex].Selectable {
					return true
				}
				chosen := slices.Clone(list.Chosen)
				if at := slices.Index(chosen, it.rowIndex); at >= 0 {
					chosen = slices.Delete(chosen, at, at+1)
				} else {
					chosen = append(chosen, it.rowIndex)
				}
				s.controller.Select(level, chosen)
				return true
			}, listWidget)
		}
		parts = append(parts, widget.Grow(1, listWidget))

		// Sectioned list row actions for the currently highlighted row.
		if selected >= 0 && selected < len(items) && items[selected].rowIndex >= 0 && len(list.RowActions) > 0 {
			row := list.Rows[items[selected].rowIndex]
			if actions := list.RowActions[row.ID]; len(actions) > 0 {
				var rowBtns []view.Element
				rowBtns = append(rowBtns, widget.Styled("Row:", widget.Theme.Muted))
				for _, ra := range actions {
					actionID, rowID := ra.ID, row.ID
					variant := widget.ButtonDefault
					if ra.Role == "destructive" {
						variant = widget.ButtonDanger
					}
					rowBtns = append(rowBtns, view.E(widget.Button{
						Label:    ra.Label,
						Variant:  variant,
						Disabled: busy,
						OnClick: func() {
							if s.controller.Busy() {
								return
							}
							s.controller.RowAction(level, rowID, actionID)
						},
					}).WithKey("rowact-"+rowID+"-"+actionID))
				}
				parts = append(parts, widget.Fixed(1, view.E(widget.Flex{Dir: widget.Horizontal, Gap: 1}, rowBtns...).WithKey("row-actions")))
			}
		}
	}

	if list.Reorder {
		parts = append(parts, widget.Fixed(1, widget.Styled("Alt+Up / Alt+Down  Move row", widget.Theme.Muted).WithKey("list-reorder")))
	}
	if list.More != "" {
		parts = append(parts, widget.Fixed(1, view.E(widget.Button{
			Label:    list.More,
			Disabled: busy || list.Loading,
			OnClick: func() {
				if s.controller.Busy() {
					return
				}
				s.controller.LoadMore(level)
			},
		}).WithKey("load-more")))
	}

	if list.Footer != "" {
		parts = append(parts, widget.Styled(list.Footer, widget.Theme.Muted).WithKey("list-footer"))
	}

	return widget.Column(parts...)
}

func listRowLabel(list *nativeframe.ListView, index int, row nativeframe.RowView) view.Element {
	_, movable := list.RowMoves[row.ID]
	disabled := !row.Enabled && !row.Selectable && !movable
	var prefix string
	if list.Multiple {
		if slices.Contains(list.Chosen, index) {
			prefix = "[x] "
		} else {
			prefix = "[ ] "
		}
	}
	titleStyle := widget.Theme.Text
	if disabled {
		titleStyle = widget.Theme.Muted
	}
	spans := []widget.Span{{Text: prefix + row.Title, Style: titleStyle}}
	if row.Detail != "" {
		spans = append(spans, widget.Span{Text: "  " + row.Detail, Style: widget.Theme.Muted})
	}
	if disabled {
		spans = append(spans, widget.Span{Text: "  [disabled]", Style: widget.Theme.Muted})
	}
	return widget.Line(spans...)
}

func (s *Session) reorderKeys(rows view.Element, list *nativeframe.ListView, items []listDisplayItem, selected int) view.Element {
	if selected < 0 || selected >= len(items) || items[selected].rowIndex < 0 {
		return rows
	}
	moves := list.RowMoves[list.Rows[items[selected].rowIndex].ID]
	return widget.OnKey(func(k input.Key) bool {
		if k.Mods != input.ModAlt || (k.Code != input.KeyUp && k.Code != input.KeyDown) {
			return false
		}
		target := moves.Up
		if k.Code == input.KeyDown {
			target = moves.Down
		}
		if target != nil && !s.controller.Busy() {
			s.controller.MoveAnyRow(*target)
		}
		return true
	}, rows)
}

func (s *Session) resolveListCursor(cursorKey string, items []listDisplayItem, fallbackRow int) int {
	if len(items) == 0 {
		return -1
	}
	if cur, ok := s.selectedRow[cursorKey]; ok && cur >= 0 && cur < len(items) && items[cur].rowIndex >= 0 {
		return cur
	}
	if fallbackRow >= 0 {
		for i, it := range items {
			if it.rowIndex == fallbackRow {
				s.selectedRow[cursorKey] = i
				return i
			}
		}
	}
	for i, it := range items {
		if it.rowIndex >= 0 {
			s.selectedRow[cursorKey] = i
			return i
		}
	}
	return -1
}

// --- Tables ---

func (s *Session) buildTable(pane nativeframe.PaneView, busy, autoFocus bool) view.Element {
	table := pane.Table
	level, paneKey := pane.Level, pane.Key
	if len(table.Rows) == 0 {
		return widget.Styled(table.Empty, widget.Theme.Muted).WithKey("table-empty")
	}

	cols := make([]widget.TableColumn, len(table.Columns))
	sortBy := -1
	for i, col := range table.Columns {
		align := layout.Start
		if col.Sort == nativeui.TableSortInteger {
			align = layout.End
		}
		cols[i] = widget.TableColumn{Title: col.Label, Align: align}
		if table.Order.Column == col.ID {
			sortBy = i
		}
	}

	cursorKey := s.tableCursorKey(pane)
	selected := table.Selected
	if cur, ok := s.selectedRow[cursorKey]; ok && cur >= 0 && cur < len(table.Rows) {
		selected = cur
	}
	if selected < 0 {
		selected = 0
	}
	s.selectedRow[cursorKey] = selected

	return view.E(widget.Table{
		Columns:     cols,
		Count:       len(table.Rows),
		Selected:    selected,
		SortBy:      sortBy,
		SortDesc:    table.Order.Descending,
		AutoFocused: autoFocus,
		Key:         func(row int) string { return table.Rows[row].ID },
		Cell: func(row, col int) widget.Span {
			r := table.Rows[row]
			style := widget.Theme.Text
			if r.Disabled {
				style = widget.Theme.Muted
			}
			text := ""
			if col >= 0 && col < len(r.Cells) {
				text = r.Cells[col]
			}
			return widget.Span{Text: text, Style: style}
		},
		OnSort: func(col int) {
			if s.controller.Busy() || col < 0 || col >= len(table.Columns) {
				return
			}
			s.controller.SortTable(level, paneKey, table.Columns[col].ID)
		},
		OnSelect: func(row int) {
			if row < 0 || row >= len(table.Rows) {
				return
			}
			s.selectedRow[cursorKey] = row
			if !table.Rows[row].Disabled {
				s.controller.SelectTableRow(level, paneKey, table.Rows[row].ID)
			}
		},
		OnActivate: func(row int) {
			if s.controller.Busy() || row < 0 || row >= len(table.Rows) {
				return
			}
			r := table.Rows[row]
			if r.Disabled || r.Destination == "" {
				return
			}
			s.selectedRow[cursorKey] = row
			s.controller.OpenTableRow(level, paneKey, r.ID)
		},
	}).WithKey("table-" + pane.Route)
}

// --- Forms ---

func (s *Session) buildForm(pane nativeframe.PaneView, busy, autoFocus bool) view.Element {
	form := pane.Form
	level := pane.Level
	defaultAction := pane.Default()

	// Pick initial auto-focus field: first empty enabled text field, else first
	// enabled multiline field, else first enabled field.
	autoKey := ""
	if autoFocus {
		for _, f := range form.Fields {
			if !f.Disabled && !f.ReadOnly && f.Value == "" && (f.Kind == "text" || f.Kind == "number" || f.Kind == nativeui.FieldSecureText) {
				autoKey = f.Key
				break
			}
		}
		if autoKey == "" {
			for _, f := range form.Fields {
				if !f.Disabled && !f.ReadOnly && f.Kind == "multiline" {
					autoKey = f.Key
					break
				}
			}
		}
		if autoKey == "" {
			for _, f := range form.Fields {
				if !f.Disabled && !f.ReadOnly {
					autoKey = f.Key
					break
				}
			}
		}
	}

	var mainFields []nativeframe.FieldView
	var detailFields []nativeframe.FieldView
	detailHasError := false
	for _, f := range form.Fields {
		if form.Document && f.Detail {
			detailFields = append(detailFields, f)
			if f.Error != "" {
				detailHasError = true
			}
		} else {
			mainFields = append(mainFields, f)
		}
	}

	var items []view.Element
	appendField := func(f nativeframe.FieldView) {
		field := f
		label := field.Label
		if field.Required {
			label += " *"
		}
		labelStyle := widget.Theme.Header
		if field.Disabled {
			labelStyle = widget.Theme.Muted
		}
		if field.Error != "" {
			labelStyle = widget.Theme.NoticeError
		}
		if label != "" && field.Kind != "toggle" {
			items = append(items, widget.Styled(label, labelStyle).WithKey("lbl-"+field.Key))
		}
		items = append(items, s.buildFieldControl(level, pane.Key, field, busy, field.Key == autoKey, defaultAction))
		if field.Error != "" {
			items = append(items, widget.Styled("! "+field.Error, widget.Theme.NoticeError).WithKey("err-"+field.Key))
		}
	}

	for _, f := range mainFields {
		appendField(f)
	}

	if len(detailFields) > 0 {
		open := s.detailsOpen[form.Key] || detailHasError
		marker := "▸ "
		if open {
			marker = "▾ "
		}
		detailsTitle := form.DetailsTitle
		if detailsTitle == "" {
			detailsTitle = "Details"
		}
		items = append(items, view.E(widget.Button{
			Label:    marker + detailsTitle,
			Disabled: busy,
			OnClick: func() {
				s.detailsOpen[form.Key] = !open
			},
		}).WithKey("details-toggle-"+form.Key))
		if open {
			for _, f := range detailFields {
				appendField(f)
			}
		}
	}

	if form.Status != "" {
		st := widget.Theme.NoticeInfo
		if strings.Contains(strings.ToLower(form.Status), "unsaved") || strings.Contains(strings.ToLower(form.Status), "draft") {
			st = widget.Theme.NoticeWarning
		}
		items = append(items, widget.Styled(form.Status, st).WithKey("form-status"))
	}

	return widget.Scrolling(view.E(widget.Flex{Dir: widget.Vertical, Gap: 1, Align: layout.Stretch}, items...)).WithKey("form-scroll-" + form.Key)
}

func (s *Session) buildFieldControl(level int, paneKey string, field nativeframe.FieldView, busy, autoFocus bool, defaultAction string) view.Element {
	key := "fld-" + paneKey + "-" + field.Key
	readOnly := field.Disabled || field.ReadOnly || busy

	switch field.Kind {
	case "toggle":
		return view.E(toggleControl{
			label:       field.Label,
			checked:     field.Value == "true",
			disabled:    readOnly,
			autoFocused: autoFocus && !readOnly,
			onToggle: func(next bool) {
				if s.controller.Busy() {
					return
				}
				val := "false"
				if next {
					val = "true"
				}
				s.controller.Edit(level, field.Key, val)
			},
		}).WithKey(key)

	case "select", nativeui.FieldCombobox:
		return view.E(choiceControl{
			value:       field.Value,
			options:     field.Options,
			disabled:    readOnly,
			autoFocused: autoFocus && !readOnly,
			onChange: func(val string) {
				if s.controller.Busy() {
					return
				}
				s.controller.Edit(level, field.Key, val)
			},
		}).WithKey(key)

	case "slider":
		return view.E(sliderControl{
			value:       field.Value,
			spec:        field.Slider,
			disabled:    readOnly,
			autoFocused: autoFocus && !readOnly,
			onChange: func(val string) {
				if s.controller.Busy() {
					return
				}
				s.controller.Edit(level, field.Key, val)
			},
		}).WithKey(key)

	case "multiline":
		if field.Disabled {
			text := field.Value
			if text == "" {
				text = field.Placeholder
			}
			return widget.Styled(text, widget.Theme.Muted).WithKey(key)
		}
		var onChange func(string)
		if !readOnly {
			onChange = func(v string) {
				s.controller.Edit(level, field.Key, v)
			}
		}
		ta := view.E(widget.TextArea{
			Value:       field.Value,
			Placeholder: field.Placeholder,
			OnChange:    onChange,
			AutoFocused: autoFocus && !readOnly,
		}).WithKey(key + "-ta")
		return widget.Fixed(5, view.E(widget.Box{Border: widget.BorderSingle}, ta)).WithKey(key)

	case nativeui.FieldSecureText:
		if field.Disabled {
			masked := strings.Repeat("•", len([]rune(field.Value)))
			if masked == "" {
				masked = field.Placeholder
			}
			return widget.Styled(masked, widget.Theme.Muted).WithKey(key)
		}
		var onChange func(string)
		if !readOnly {
			onChange = func(v string) {
				s.controller.Edit(level, field.Key, v)
			}
		}
		var onSubmit func(string)
		if !readOnly && defaultAction != "" {
			onSubmit = func(string) {
				if !s.controller.Busy() {
					s.controller.Action(level, defaultAction)
				}
			}
		}
		return view.E(widget.Input{
			Value:       field.Value,
			Placeholder: field.Placeholder,
			Mask:        '•',
			OnChange:    onChange,
			OnSubmit:    onSubmit,
			AutoFocused: autoFocus && !readOnly,
		}).WithKey(key)

	default: // text, date, time, number
		if field.Disabled {
			text := field.Value
			if text == "" {
				text = field.Placeholder
			}
			return widget.Styled(text, widget.Theme.Muted).WithKey(key)
		}
		placeholder := field.Placeholder
		if placeholder == "" {
			switch field.Kind {
			case "date":
				placeholder = "YYYY-MM-DD"
			case "time":
				placeholder = "HH:MM"
			}
		}
		var onChange func(string)
		if !readOnly {
			onChange = func(v string) {
				s.controller.Edit(level, field.Key, v)
			}
		}
		var onSubmit func(string)
		if !readOnly && defaultAction != "" {
			onSubmit = func(string) {
				if !s.controller.Busy() {
					s.controller.Action(level, defaultAction)
				}
			}
		}
		return view.E(widget.Input{
			Value:       field.Value,
			Placeholder: placeholder,
			OnChange:    onChange,
			OnSubmit:    onSubmit,
			AutoFocused: autoFocus && !readOnly,
		}).WithKey(key)
	}
}

// --- Progress & RichText ---

func (s *Session) buildProgress(pane nativeframe.PaneView) view.Element {
	p := pane.Progress
	var lines []view.Element
	if p.Label != "" {
		lines = append(lines, widget.Styled(p.Label, widget.Theme.Header))
	}
	lines = append(lines, view.E(progressBar{progress: *p}))
	return view.E(widget.Flex{Dir: widget.Vertical, Gap: 0, Align: layout.Stretch}, lines...).WithKey("progress-" + pane.Key)
}

func (s *Session) buildRichText(rt nativeui.RichText) view.Element {
	spans := make([]widget.Span, 0, len(rt))
	for _, span := range rt {
		st := widget.Theme.Text
		if span.Bold {
			st.Attrs |= cell.Bold
		}
		spans = append(spans, widget.Span{Text: span.Text, Style: st})
	}
	return widget.Scrolling(view.E(widget.Text{Spans: spans, Wrap: true})).WithKey("richtext")
}

// --- Modals (Sheet, Presentation, LeavePrompt, Alert) ---

func (s *Session) buildSheetModal(sheet nativeframe.SheetView, busy bool) view.Element {
	w := min(max(s.width-4, 30), 76)
	h := min(max(s.height-4, 12), 26)
	pane := s.buildPane(sheet.Pane, busy, true, sheet.Dismiss)
	if sheet.Pane.CanGoBack && !busy {
		pane = widget.OnKey(func(k input.Key) bool {
			if k.Code == input.KeyLeft && k.Mods == input.ModAlt && !s.controller.Busy() {
				s.controller.Back()
				return true
			}
			return false
		}, pane)
	}
	box := view.E(widget.SurfaceBox{Box: widget.Box{Style: widget.Theme.Text}}, pane)
	var onClose func()
	if !busy {
		onClose = func() {
			if !s.controller.Busy() {
				s.controller.CloseSheet()
			}
		}
	}
	return view.E(widget.Modal{OnClose: onClose}, widget.Limit(w, h, box))
}

func (s *Session) buildPresentModal(p *presentState) view.Element {
	var body []view.Element
	if p.view.Message != "" {
		body = append(body, widget.Paragraph(p.view.Message))
	}
	if p.view.Warning != "" {
		body = append(body, widget.Styled("! "+p.view.Warning, widget.Theme.NoticeError))
	}
	// When a presentation has no safe default button and no selection options,
	// take initial focus on a non-activating prompt anchor so Enter cannot
	// accidentally trigger a destructive choice before explicit navigation.
	if p.view.Default < 0 && len(p.view.Options) == 0 {
		body = append(body, view.E(safeFocusAnchor{text: "Use Tab to choose an action."}).WithKey("safe-anchor"))
	}

	// Selection options (single or multiple).
	firstOptionAuto := p.view.Default < 0
	for i, opt := range p.view.Options {
		option := opt
		checked := slices.Contains(p.picked, option.ID)
		auto := firstOptionAuto && !option.Disabled
		if auto {
			firstOptionAuto = false
		}
		body = append(body, view.E(optionRow{
			label:       option.Label,
			multiple:    p.view.Multiple,
			checked:     checked,
			disabled:    option.Disabled,
			autoFocused: auto,
			onToggle: func() {
				if option.Disabled {
					return
				}
				if p.view.Multiple {
					if at := slices.Index(p.picked, option.ID); at >= 0 {
						p.picked = slices.Delete(p.picked, at, at+1)
					} else {
						p.picked = append(p.picked, option.ID)
					}
				} else {
					p.picked = []string{option.ID}
				}
			},
		}).WithKey(fmt.Sprintf("opt-%d-%s", i, option.ID)))
	}

	// Choice buttons. Destructive buttons are never auto-focused.
	buttons := make([]view.Element, len(p.view.Buttons))
	for i, btn := range p.view.Buttons {
		choice := btn
		variant := widget.ButtonDefault
		if choice.Destructive {
			variant = widget.ButtonDanger
		} else if i == p.view.Default {
			variant = widget.ButtonPrimary
		}
		buttons[i] = view.E(widget.Button{
			Label:       choice.Label,
			Variant:     variant,
			Disabled:    choice.Disabled,
			AutoFocused: i == p.view.Default && !choice.Disabled && !choice.Destructive,
			OnClick: func() {
				if choice.Disabled || s.presenting != p {
					return
				}
				picked := slices.Clone(p.picked)
				s.presenting = nil
				p.answer(choice.ID, picked)
			},
		}).WithKey(fmt.Sprintf("choice-%d-%s", i, choice.ID))
	}

	body = append(body, widget.Label(""))
	body = append(body, view.E(buttonRow{Flex: widget.Flex{Dir: widget.Horizontal, Gap: 1, Align: layout.Start, Justify: layout.End}}, buttons...))

	title := p.view.Title
	if title == "" {
		title = s.app.Name
	}
	width := min(max(s.width-6, 34), 64)
	box := view.E(widget.SurfaceBox{Box: widget.Box{
		Border:  widget.BorderRounded,
		Title:   title,
		Padding: layout.Symmetric(0, 1),
		Style:   widget.Theme.Text,
	}}, view.E(widget.Flex{Dir: widget.Vertical, Gap: 0, Align: layout.Stretch}, body...))

	var onClose func()
	if p.view.Cancellable {
		onClose = func() {
			if s.presenting != p {
				return
			}
			picked := slices.Clone(p.picked)
			s.presenting = nil
			p.answer(p.view.Cancel, picked)
		}
	}
	return view.E(widget.Modal{OnClose: onClose}, widget.Limit(width, 0, box))
}

func (s *Session) buildAskModal(a *askState) view.Element {
	answer := func(choice string) {
		if s.asking != a {
			return
		}
		s.asking = nil
		a.answer(choice)
	}

	var buttons []view.Element
	buttons = append(buttons, view.E(widget.Button{
		Label:       a.prompt.KeepEditing,
		Variant:     widget.ButtonPrimary,
		AutoFocused: true,
		OnClick:     func() { answer("") },
	}).WithKey("ask-keep-editing"))

	if a.prompt.KeepDraft != "" {
		buttons = append(buttons, view.E(widget.Button{
			Label:   a.prompt.KeepDraft,
			Variant: widget.ButtonDefault,
			OnClick: func() { answer("keep") },
		}).WithKey("ask-keep-draft"))
	}

	buttons = append(buttons, view.E(widget.Button{
		Label:   a.prompt.Discard,
		Variant: widget.ButtonDanger,
		OnClick: func() { answer("discard") },
	}).WithKey("ask-discard"))

	width := min(max(s.width-6, 36), 64)
	content := view.E(widget.Flex{Dir: widget.Vertical, Gap: 1, Align: layout.Stretch},
		widget.Paragraph(a.prompt.Message),
		view.E(buttonRow{Flex: widget.Flex{Dir: widget.Horizontal, Gap: 1, Align: layout.Start, Justify: layout.End}}, buttons...),
	)
	box := view.E(widget.SurfaceBox{Box: widget.Box{
		Border:  widget.BorderRounded,
		Title:   a.prompt.Title,
		Padding: layout.Symmetric(0, 1),
		Style:   widget.Theme.Text,
	}}, content)
	return view.E(widget.Modal{OnClose: func() { answer("") }}, widget.Limit(width, 0, box))
}

func (s *Session) buildAlertModal(message string) view.Element {
	dismiss := func() {
		if len(s.alerts) > 0 {
			s.alerts = s.alerts[1:]
		}
	}
	return widget.Dialog{
		Title:   s.app.Name,
		Text:    message,
		OnClose: dismiss,
		Width:   min(max(s.width-6, 32), 60),
		Buttons: []widget.DialogButton{{Label: "OK", Variant: widget.ButtonPrimary, OnClick: dismiss, Default: true}},
	}.Element()
}

// --- Custom interactive terminal form & dialog controls ---

type buttonRow struct{ widget.Flex }

func (buttonRow) Handle(n *view.Node, e view.Event) bool {
	k, ok := e.(view.KeyEvent)
	if !ok || k.Mods != 0 || (k.Code != input.KeyLeft && k.Code != input.KeyRight) || n.Len() == 0 {
		return false
	}
	delta := 1
	if k.Code == input.KeyLeft {
		delta = -1
	}
	for i := 0; i < n.Len(); i++ {
		if n.Child(i).Focused() {
			for step := 1; step <= n.Len(); step++ {
				next := (i + delta*step + n.Len()*step) % n.Len()
				child := n.Child(next)
				if f, ok := child.Widget().(view.Focusable); ok && f.Focusable() {
					child.Focus()
					return true
				}
			}
			return true
		}
	}
	return false
}

type toggleControl struct {
	label       string
	checked     bool
	disabled    bool
	autoFocused bool
	onToggle    func(bool)
}

func (t toggleControl) Focusable() bool { return !t.disabled }
func (t toggleControl) AutoFocus() bool { return t.autoFocused }

func (t toggleControl) text() string {
	mark := "[ ]"
	if t.checked {
		mark = "[x]"
	}
	if t.label == "" {
		return mark
	}
	return mark + " " + t.label
}

func (t toggleControl) Layout(n *view.Node, c layout.Constraints) layout.Size {
	return layout.Size{W: min(n.Tree().Method.Width(t.text()), c.MaxW), H: 1}
}

func (t toggleControl) Draw(n *view.Node, c *view.Canvas) {
	style := widget.Theme.Text
	switch {
	case t.disabled:
		style = widget.Theme.Muted
	case n.Focused():
		style = widget.Theme.Selected
	}
	c.TextLimit(0, 0, c.Size().W, t.text(), style)
}

func (t toggleControl) Handle(n *view.Node, e view.Event) bool {
	if t.disabled || t.onToggle == nil {
		return false
	}
	switch ev := e.(type) {
	case view.KeyEvent:
		if ev.Mods == 0 && (ev.Code == input.KeyEnter || (ev.Code == input.KeyRune && ev.Rune == ' ')) {
			t.onToggle(!t.checked)
			return true
		}
	case *view.PointerEvent:
		if ev.Kind == view.Press && ev.Button == input.ButtonLeft {
			t.onToggle(!t.checked)
			return true
		}
	}
	return false
}

type choiceControl struct {
	label       string
	value       string
	options     []nativeframe.OptionView
	disabled    bool
	autoFocused bool
	onChange    func(string)
}

func (ch choiceControl) Focusable() bool { return !ch.disabled }
func (ch choiceControl) AutoFocus() bool { return ch.autoFocused }

func (ch choiceControl) text() string {
	current := ch.value
	for _, opt := range ch.options {
		if opt.Value == ch.value {
			current = opt.Label
			break
		}
	}
	display := "< " + current + " >"
	if ch.label != "" {
		return ch.label + ": " + display
	}
	return display
}

func (ch choiceControl) Layout(n *view.Node, c layout.Constraints) layout.Size {
	return layout.Size{W: min(n.Tree().Method.Width(ch.text()), c.MaxW), H: 1}
}

func (ch choiceControl) Draw(n *view.Node, c *view.Canvas) {
	style := widget.Theme.Text
	switch {
	case ch.disabled:
		style = widget.Theme.Muted
	case n.Focused():
		style = widget.Theme.Selected
	}
	c.TextLimit(0, 0, c.Size().W, ch.text(), style)
}

func (ch choiceControl) step(delta int) {
	if ch.onChange == nil || len(ch.options) == 0 {
		return
	}
	var enabled []nativeframe.OptionView
	for _, opt := range ch.options {
		if !opt.Disabled {
			enabled = append(enabled, opt)
		}
	}
	if len(enabled) == 0 {
		return
	}
	at := slices.IndexFunc(enabled, func(o nativeframe.OptionView) bool { return o.Value == ch.value })
	if at < 0 {
		ch.onChange(enabled[0].Value)
		return
	}
	next := (at + delta + len(enabled)) % len(enabled)
	if enabled[next].Value != ch.value {
		ch.onChange(enabled[next].Value)
	}
}

func (ch choiceControl) Handle(_ *view.Node, e view.Event) bool {
	if ch.disabled {
		return false
	}
	switch ev := e.(type) {
	case view.KeyEvent:
		if ev.Mods != 0 {
			return false
		}
		switch {
		case ev.Code == input.KeyLeft, ev.Code == input.KeyUp:
			ch.step(-1)
			return true
		case ev.Code == input.KeyRight, ev.Code == input.KeyDown, ev.Code == input.KeyEnter,
			ev.Code == input.KeyRune && ev.Rune == ' ':
			ch.step(1)
			return true
		}
	case *view.PointerEvent:
		if ev.Kind == view.Press && ev.Button == input.ButtonLeft {
			ch.step(1)
			return true
		}
	}
	return false
}

type sliderControl struct {
	value       string
	spec        nativeui.SliderRange
	disabled    bool
	autoFocused bool
	onChange    func(string)
}

func (sl sliderControl) Focusable() bool { return !sl.disabled }
func (sl sliderControl) AutoFocus() bool { return sl.autoFocused }

func (sl sliderControl) current() int {
	minVal := int(sl.spec.Min)
	maxVal := int(sl.spec.Max)
	if v, err := sl.spec.Parse(sl.value); err == nil {
		return v
	}
	v, err := strconv.Atoi(sl.value)
	if err != nil {
		return minVal
	}
	if v < minVal {
		return minVal
	}
	if maxVal > minVal && v > maxVal {
		return maxVal
	}
	return v
}

func (sl sliderControl) text() string {
	v := sl.current()
	const barWidth = 12
	ratio := 0.0
	if span := sl.spec.Max - sl.spec.Min; span > 0 {
		ratio = (float64(v) - sl.spec.Min) / span
	}
	pos := int(math.Round(ratio * float64(barWidth-1)))
	pos = min(max(pos, 0), barWidth-1)
	var b strings.Builder
	b.WriteByte('[')
	for i := 0; i < barWidth; i++ {
		switch {
		case i < pos:
			b.WriteByte('=')
		case i == pos:
			b.WriteRune('●')
		default:
			b.WriteByte('-')
		}
	}
	b.WriteString("] ")
	b.WriteString(strconv.Itoa(v))
	return b.String()
}

func (sl sliderControl) Layout(n *view.Node, c layout.Constraints) layout.Size {
	return layout.Size{W: min(n.Tree().Method.Width(sl.text()), c.MaxW), H: 1}
}

func (sl sliderControl) Draw(n *view.Node, c *view.Canvas) {
	style := widget.Theme.Text
	switch {
	case sl.disabled:
		style = widget.Theme.Muted
	case n.Focused():
		style = widget.Theme.Selected
	}
	c.TextLimit(0, 0, c.Size().W, sl.text(), style)
}

func (sl sliderControl) set(next int) {
	if sl.onChange == nil {
		return
	}
	minVal := int(sl.spec.Min)
	maxVal := int(sl.spec.Max)
	if next < minVal {
		next = minVal
	}
	if maxVal > minVal && next > maxVal {
		next = maxVal
	}
	formatted := strconv.Itoa(next)
	if formatted != sl.value {
		sl.onChange(formatted)
	}
}

func (sl sliderControl) Handle(_ *view.Node, e view.Event) bool {
	if sl.disabled {
		return false
	}
	k, ok := e.(view.KeyEvent)
	if !ok || k.Mods != 0 {
		return false
	}
	step := sl.spec.Step
	if step <= 0 {
		step = 1
	}
	switch {
	case k.Code == input.KeyLeft, k.Code == input.KeyRune && k.Rune == 'h':
		sl.set(sl.current() - step)
		return true
	case k.Code == input.KeyRight, k.Code == input.KeyRune && k.Rune == 'l':
		sl.set(sl.current() + step)
		return true
	case k.Code == input.KeyHome:
		sl.set(int(sl.spec.Min))
		return true
	case k.Code == input.KeyEnd:
		sl.set(int(sl.spec.Max))
		return true
	}
	return false
}

type optionRow struct {
	label       string
	multiple    bool
	checked     bool
	disabled    bool
	autoFocused bool
	onToggle    func()
}

func (o optionRow) Focusable() bool { return !o.disabled }
func (o optionRow) AutoFocus() bool { return o.autoFocused }

func (o optionRow) text() string {
	var mark string
	switch {
	case o.multiple && o.checked:
		mark = "[x] "
	case o.multiple:
		mark = "[ ] "
	case o.checked:
		mark = "(•) "
	default:
		mark = "( ) "
	}
	return mark + o.label
}

func (o optionRow) Layout(n *view.Node, c layout.Constraints) layout.Size {
	return layout.Size{W: min(n.Tree().Method.Width(o.text()), c.MaxW), H: 1}
}

func (o optionRow) Draw(n *view.Node, c *view.Canvas) {
	style := widget.Theme.Text
	switch {
	case o.disabled:
		style = widget.Theme.Muted
	case n.Focused():
		style = widget.Theme.Selected
	}
	c.TextLimit(0, 0, c.Size().W, o.text(), style)
}

func (o optionRow) Handle(_ *view.Node, e view.Event) bool {
	if o.disabled || o.onToggle == nil {
		return false
	}
	switch ev := e.(type) {
	case view.KeyEvent:
		if ev.Mods == 0 && (ev.Code == input.KeyEnter || (ev.Code == input.KeyRune && ev.Rune == ' ')) {
			o.onToggle()
			return true
		}
	case *view.PointerEvent:
		if ev.Kind == view.Press && ev.Button == input.ButtonLeft {
			o.onToggle()
			return true
		}
	}
	return false
}

type progressBar struct {
	progress nativeui.Progress
}

func (progressBar) Layout(_ *view.Node, c layout.Constraints) layout.Size {
	return layout.Size{W: c.MaxW, H: 1}
}

func (p progressBar) Draw(_ *view.Node, c *view.Canvas) {
	const barWidth = 20
	ratio := 0.0
	if p.progress.Max > 0 {
		ratio = float64(p.progress.Value) / float64(p.progress.Max)
	}
	ratio = min(max(ratio, 0), 1)
	filled := int(math.Round(ratio * barWidth))
	pct := int(math.Round(ratio * 100))
	line := "[" + strings.Repeat("█", filled) + strings.Repeat("░", barWidth-filled) + fmt.Sprintf("] %d%% (%d/%d)", pct, p.progress.Value, p.progress.Max)
	c.TextLimit(0, 0, c.Size().W, line, widget.Theme.Accent)
}

// safeFocusAnchor takes initial focus inside a modal that has no safe default
// button so pressing Enter does not activate a destructive choice.
type safeFocusAnchor struct {
	text string
}

func (safeFocusAnchor) Focusable() bool { return true }
func (safeFocusAnchor) AutoFocus() bool { return true }

func (a safeFocusAnchor) Layout(n *view.Node, c layout.Constraints) layout.Size {
	return layout.Size{W: min(n.Tree().Method.Width(a.text), c.MaxW), H: 1}
}

func (a safeFocusAnchor) Draw(n *view.Node, c *view.Canvas) {
	style := widget.Theme.Muted
	if n.Focused() {
		style = widget.Theme.NoticeWarning
	}
	c.TextLimit(0, 0, c.Size().W, a.text, style)
}
