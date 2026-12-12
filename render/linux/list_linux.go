package linux

import (
	"runtime"
	"slices"
	"strconv"
)

// A list, following the GNOME HIG: a GtkSearchEntry above it, then a bar
// of filters, the list's header, a GtkListView, a Load More button and
// the footer.
//
// The filters sit in a bar rather than a popover: lists have a few, and
// a bar keeps each one's value in view and one Tab away, where a popover
// hides what the list is filtered by behind a click. A select filter is
// a GtkDropDown named by its label, a toggle filter a GtkToggleButton.
//
// A list with multiple selection uses a GtkMultiSelection model, and
// each row has a check button. A click or the arrow keys select one row,
// Ctrl+click, Ctrl+Space or a row's check button add or remove one,
// Shift extends the selection, and Enter or a double-click opens a row.
// Other lists open a row on a single click.
//
// When the list is read again for a search, a filter or the next page,
// or after an action, the widgets stay: rows are spliced into the model,
// so a next page only adds rows, and the search entry keeps the focus
// and its caret.

// listWidgets are the widgets of a list on screen.
type listWidgets struct {
	search uintptr
	// typed is the text typed into search since a frame last showed it,
	// or nil. Until a frame shows it, frames do not write the entry.
	typed   *string
	filters []*filterWidget
	header  uintptr
	// model holds the row titles; selection is the GtkNoSelection or
	// GtkMultiSelection over it that view shows.
	model, selection, view, scroller uintptr
	empty, more, footer              uintptr
	// rows are the rows the model holds; item binding reads them.
	rows     []row
	multiple bool
	// checks maps a row's check button to its list item, and itemChecks
	// the item to the button. binding is set while the window sets a
	// check button, so its toggled signal changes nothing.
	checks, itemChecks map[uintptr]uintptr
	binding            bool
	// reporting is set while a selection change waits to be reported.
	reporting bool
	// loadingMore is set from Load More until the next page arrives.
	loadingMore bool
}

// filterWidget is one filter's control. options are what a select's
// drop-down lists, in order.
type filterWidget struct {
	spec    field
	control uintptr
	options []option
}

// Query handler data: the pane in the low bit, then the event, then the
// filter's index.
const (
	queryTyped = iota
	queryStop
	queryFilter
	queryMore
	queryEventShift = 1
	queryIndexShift = 4
)

func queryData(p *pane, event, index int) uintptr {
	return uintptr(p.index) | uintptr(event)<<queryEventShift | uintptr(index)<<queryIndexShift
}

// buildList adds c's list widgets to p's box and fills them.
func (w *window) buildList(p *pane, c content) {
	l := &listWidgets{multiple: c.Multiple, checks: map[uintptr]uintptr{}, itemChecks: map[uintptr]uintptr{}}
	p.list = l
	if c.Search != nil {
		l.search = gtkSearchEntryNew()
		watchEditablePreedit(l.search)
		gtkSearchEntrySetPlaceholderText(l.search, c.Search.Placeholder)
		gtkAccessibleUpdateProperty(l.search, accessibleLabel, c.Search.Placeholder, -1)
		gtkWidgetSetHexpand(l.search, true)
		// The controller waits for typing to pause before it searches, so
		// the entry reports every change rather than search-changed,
		// which would wait as well.
		connect(l.search, "changed", onQuery, queryData(p, queryTyped, 0))
		connect(l.search, "stop-search", onQuery, queryData(p, queryStop, 0))
		gtkBoxAppend(p.box, l.search)
	}
	if len(c.Filters) > 0 {
		bar := gtkBoxNew(orientationHorizontal, 18)
		for i, spec := range c.Filters {
			f := &filterWidget{spec: spec}
			if spec.Kind == "toggle" {
				f.control = gtkToggleButtonNewWithLabel(spec.Label)
				connect(f.control, "toggled", onQuery, queryData(p, queryFilter, i))
				gtkBoxAppend(bar, f.control)
			} else {
				group := gtkBoxNew(orientationHorizontal, 6)
				name := gtkLabelNew(spec.Label)
				f.options = spec.choices(spec.Value)
				labels := make([]string, len(f.options))
				for j, o := range f.options {
					labels[j] = o.Label
				}
				array, first := cStrings(labels)
				f.control = gtkDropDownNewFromStrings(first)
				runtime.KeepAlive(array)
				// The label names the drop-down (labelled-by).
				gtkLabelSetMnemonicWidget(name, f.control)
				connect(f.control, "notify::selected", onQueryNotify, queryData(p, queryFilter, i))
				gtkBoxAppend(group, name)
				gtkBoxAppend(group, f.control)
				gtkBoxAppend(bar, group)
			}
			l.filters = append(l.filters, f)
		}
		gtkBoxAppend(p.box, bar)
	}
	l.header = wrapped("")
	gtkWidgetAddCSSClass(l.header, "heading")
	gtkBoxAppend(p.box, l.header)

	l.model = gtkStringListNew(0)
	factory := gtkSignalListItemFactoryNew()
	data := uintptr(p.index)
	if c.Multiple {
		data |= itemChecks
		l.selection = gtkMultiSelectionNew(l.model)
		connect(l.selection, "selection-changed", onSelection, uintptr(p.index))
	} else {
		l.selection = gtkNoSelectionNew(l.model)
	}
	connect(factory, "setup", onItem, data)
	connect(factory, "bind", onItem, data|itemBind)
	l.view = gtkListViewNew(l.selection, factory)
	// A click opens a row, unless it selects one: in GTK a single-click
	// list also selects the row under the pointer.
	gtkListViewSetSingleClickActivate(l.view, !c.Multiple)
	if c.Multiple {
		gtkAccessibleUpdateFlag(l.view, accessibleMultiSelect, 1, -1)
	}
	connect(l.view, "activate", onRowOpened, uintptr(p.index))
	l.scroller = gtkScrolledWindowNew()
	gtkScrolledWindowSetPolicy(l.scroller, policyNever, policyAutomatic)
	gtkScrolledWindowSetChild(l.scroller, l.view)
	gtkWidgetSetVexpand(l.scroller, true)
	gtkWidgetAddCSSClass(l.scroller, "frame")
	gtkBoxAppend(p.box, l.scroller)

	l.empty = gtkLabelNew("")
	gtkLabelSetWrap(l.empty, true)
	gtkWidgetAddCSSClass(l.empty, "dim-label")
	gtkWidgetSetVexpand(l.empty, true)
	gtkWidgetSetValign(l.empty, alignCenter)
	gtkBoxAppend(p.box, l.empty)

	l.more = gtkButtonNewWithLabel("")
	gtkWidgetSetHalign(l.more, alignCenter)
	connect(l.more, "clicked", onQuery, queryData(p, queryMore, 0))
	gtkBoxAppend(p.box, l.more)

	l.footer = wrapped("")
	gtkWidgetAddCSSClass(l.footer, "dim-label")
	gtkBoxAppend(p.box, l.footer)
	w.updateList(p, c, 0)
}

// updateList shows c in p's list widgets. owner is the window holding
// them, or 0 while they are built.
func (w *window) updateList(p *pane, c content, owner uintptr) {
	l := p.list
	focus := uintptr(0)
	if owner != 0 {
		focus = gtkWindowGetFocus(owner)
	}
	setLine(l.header, c.Header)
	setLine(l.footer, c.Footer)
	gtkLabelSetText(l.empty, c.Empty)

	old := len(l.rows)
	at, removed, added := spliceRange(l.rows, c.Rows)
	// The items bind from rows, so they change first.
	l.rows = slices.Clone(c.Rows)
	if removed > 0 || len(added) > 0 {
		titles := make([]string, len(added))
		for i, r := range added {
			titles[i] = r.Title
		}
		array, first := cStrings(titles)
		was := w.reconciling
		w.reconciling = true
		gtkStringListSplice(l.model, uint32(at), uint32(removed), first)
		w.reconciling = was
		runtime.KeepAlive(array)
	}
	gtkWidgetSetVisible(l.scroller, len(c.Rows) > 0)
	gtkWidgetSetVisible(l.empty, len(c.Rows) == 0)
	if l.multiple {
		w.chooseRows(l, c.Chosen)
	}

	if c.More != "" {
		gtkButtonSetLabel(l.more, c.More)
	}
	gtkWidgetSetVisible(l.more, c.More != "")
	gtkWidgetSetSensitive(l.more, !c.Loading)
	// After Load More the focus goes to the first new row, unless the
	// person has moved it elsewhere meanwhile: the button was insensitive
	// while the page loaded, so GTK took the focus from it.
	if l.loadingMore && !c.Loading {
		l.loadingMore = false
		if len(c.Rows) > old && owner != 0 && (focus == 0 || !inside(focus, p.box) || inside(focus, l.more)) {
			gtkWidgetGrabFocus(l.view)
			gtkListViewScrollTo(l.view, uint32(old), listScrollFocus, 0)
			// Scrolling before the new rows are laid out can stop short of
			// the row, so scroll again once they are.
			w.afterPaint(l.view, func() {
				if p.list == l {
					gtkListViewScrollTo(l.view, uint32(old), listScrollNone, 0)
				}
			})
		}
	}

	if l.search != 0 && c.Search != nil {
		if l.typed != nil && *l.typed == c.Search.Value {
			l.typed = nil
		}
		// A frame writes the entry only when nothing typed is waiting and
		// the entry does not have the focus, so a reply never replaces
		// newer typing or moves the caret.
		if l.typed == nil && !inside(focus, l.search) && gtkEditableGetText(l.search) != c.Search.Value {
			was := w.reconciling
			w.reconciling = true
			gtkEditableSetText(l.search, c.Search.Value)
			w.reconciling = was
		}
	}
	for i, f := range l.filters {
		if i < len(c.Filters) {
			w.writeFilter(f, c.Filters[i].Value)
		}
	}
}

// setLine shows text in label, hiding it when empty.
func setLine(label uintptr, text string) {
	gtkLabelSetText(label, text)
	gtkWidgetSetVisible(label, text != "")
}

// writeFilter shows value in filter f.
func (w *window) writeFilter(f *filterWidget, value string) {
	was := w.reconciling
	w.reconciling = true
	defer func() { w.reconciling = was }()
	if f.spec.Kind == "toggle" {
		if on := value == "true"; gtkToggleButtonGetActive(f.control) != on {
			gtkToggleButtonSetActive(f.control, on)
		}
		return
	}
	w.setFilterOptions(f, value)
	position := uint32(invalidListPosition)
	if i := slices.IndexFunc(f.options, func(o option) bool { return o.Value == value }); i >= 0 {
		position = uint32(i)
	}
	if gtkDropDownGetSelected(f.control) != position {
		gtkDropDownSetSelected(f.control, position)
	}
}

// setFilterOptions lists the options a select filter offers while its
// value is value: a disabled option only while it is the value.
func (w *window) setFilterOptions(f *filterWidget, value string) {
	next := f.spec.choices(value)
	if slices.Equal(next, f.options) {
		return
	}
	labels := make([]string, len(next))
	for i, o := range next {
		labels[i] = o.Label
	}
	array, first := cStrings(labels)
	model := gtkStringListNew(first)
	runtime.KeepAlive(array)
	was := w.reconciling
	w.reconciling = true
	gtkDropDownSetModel(f.control, model)
	gObjectUnref(model)
	f.options = next
	if i := slices.IndexFunc(next, func(o option) bool { return o.Value == value }); i >= 0 {
		gtkDropDownSetSelected(f.control, uint32(i))
	}
	w.reconciling = was
}

// queryEvent follows the search entry, a filter or Load More.
func (w *window) queryEvent(data uintptr) {
	if w.reconciling {
		return
	}
	p := w.pane(data & 1)
	if p == nil {
		return
	}
	event, index := int(data>>queryEventShift&7), int(data>>queryIndexShift)
	if p.list == nil {
		if p.grid != nil {
			w.gridQueryEvent(p, event, index)
		}
		return
	}
	l, level := p.list, p.shown.Level
	switch event {
	case queryTyped:
		text := gtkEditableGetText(l.search)
		l.typed = &text
		w.controller.Search(level, text)
	case queryStop:
		// Escape clears the search; in an empty one it goes to the list's
		// first row, or closes the sheet the list is in.
		switch {
		case gtkEditableGetText(l.search) != "":
			gtkEditableSetText(l.search, "")
		case p.index == paneSheet:
			w.controller.CloseSheet()
		case len(l.rows) > 0:
			gtkListViewScrollTo(l.view, 0, listScrollFocus, 0)
			gtkWidgetGrabFocus(l.view)
		}
	case queryFilter:
		if index >= len(l.filters) {
			return
		}
		f := l.filters[index]
		var value string
		if f.spec.Kind == "toggle" {
			value = strconv.FormatBool(gtkToggleButtonGetActive(f.control))
		} else {
			i := gtkDropDownGetSelected(f.control)
			if i == invalidListPosition || int(i) >= len(f.options) {
				return
			}
			value = f.options[i].Value
			// A disabled option left behind is no longer listed.
			w.setFilterOptions(f, value)
		}
		w.controller.Query(level, f.spec.Key, value)
	case queryMore:
		l.loadingMore = true
		w.controller.LoadMore(level)
	}
}

// focusedQuery is the query widget of p holding focus: -1 for none, 0
// for the search entry, and 1 + i for filter i.
func focusedQuery(p *pane, focus uintptr) int {
	if focus == 0 {
		return -1
	}
	var search uintptr
	var filters []*filterWidget
	switch {
	case p.list != nil:
		search, filters = p.list.search, p.list.filters
	case p.grid != nil:
		search, filters = p.grid.search, p.grid.filters
	default:
		return -1
	}
	if inside(focus, search) {
		return 0
	}
	for i, f := range filters {
		if inside(focus, f.control) {
			return 1 + i
		}
	}
	return -1
}

// focusQuery gives the focus to a query widget focusedQuery named.
func focusQuery(p *pane, query int) bool {
	var search uintptr
	var filters []*filterWidget
	switch {
	case p.list != nil:
		search, filters = p.list.search, p.list.filters
	case p.grid != nil:
		search, filters = p.grid.search, p.grid.filters
	default:
		return false
	}
	switch {
	case query == 0 && search != 0:
		return gtkWidgetGrabFocus(search)
	case query >= 1 && query-1 < len(filters):
		return gtkWidgetGrabFocus(filters[query-1].control)
	}
	return false
}

// findIn focuses p's search entry, for Ctrl+F.
func findIn(p *pane) bool {
	if p == nil {
		return false
	}
	switch {
	case p.list != nil && p.list.search != 0:
		return gtkWidgetGrabFocus(p.list.search)
	case p.grid != nil && p.grid.search != 0:
		return gtkWidgetGrabFocus(p.grid.search)
	}
	return false
}

// item makes a row's widgets (setup) or fills them from the list's rows
// (bind). A row is a title line and a dimmed detail line, after a check
// button in a list with multiple selection.
func (w *window) item(item, data uintptr) {
	p := w.pane(data & 1)
	if p == nil || p.list == nil {
		return
	}
	l := p.list
	checks := data&itemChecks != 0
	if data&itemBind == 0 {
		text := gtkBoxNew(orientationVertical, 2)
		title := gtkLabelNew("")
		gtkLabelSetXalign(title, 0)
		gtkLabelSetEllipsize(title, ellipsizeEnd)
		detail := gtkLabelNew("")
		gtkLabelSetXalign(detail, 0)
		gtkLabelSetEllipsize(detail, ellipsizeEnd)
		gtkWidgetAddCSSClass(detail, "dim-label")
		gtkWidgetAddCSSClass(detail, "caption")
		gtkBoxAppend(text, title)
		gtkBoxAppend(text, detail)
		if !checks {
			margins(text, 6, 6)
			gtkListItemSetChild(item, text)
			return
		}
		// The check button shows and changes whether the row is
		// selected. Keyboard users select with the row's own keys, so it
		// takes no focus.
		check := gtkCheckButtonNew()
		gtkWidgetSetFocusable(check, false)
		gtkWidgetSetValign(check, alignCenter)
		connect(check, "toggled", onRowCheck, uintptr(p.index))
		connect(item, "notify::selected", onItemSelected, uintptr(p.index))
		l.checks[check], l.itemChecks[item] = item, check
		box := gtkBoxNew(orientationHorizontal, 12)
		margins(box, 6, 6)
		gtkWidgetSetHexpand(text, true)
		gtkBoxAppend(box, check)
		gtkBoxAppend(box, text)
		gtkListItemSetChild(item, box)
		return
	}
	index := int(gtkListItemGetPosition(item))
	if index >= len(l.rows) {
		return
	}
	r := l.rows[index]
	text := gtkListItemGetChild(item)
	var check uintptr
	if checks {
		check = gtkWidgetGetFirstChild(text)
		text = gtkWidgetGetNextSibling(check)
	}
	title := gtkWidgetGetFirstChild(text)
	detail := gtkWidgetGetNextSibling(title)
	gtkLabelSetText(title, r.Title)
	gtkLabelSetText(detail, r.Detail)
	gtkWidgetSetVisible(detail, r.Detail != "")
	gtkWidgetSetSensitive(text, r.Enabled || r.Selectable)
	gtkListItemSetActivatable(item, r.Enabled)
	if checks {
		gtkListItemSetSelectable(item, r.Selectable)
		gtkWidgetSetSensitive(check, r.Selectable)
		gtkAccessibleUpdateProperty(check, accessibleLabel, "Select "+r.Title, -1)
		l.binding = true
		gtkCheckButtonSetActive(check, gtkListItemGetSelected(item))
		l.binding = false
	}
}

// itemSelected shows a row's selection in its check button.
func (w *window) itemSelected(item, data uintptr) {
	p := w.pane(data)
	if p == nil || p.list == nil {
		return
	}
	l := p.list
	if check := l.itemChecks[item]; check != 0 {
		l.binding = true
		gtkCheckButtonSetActive(check, gtkListItemGetSelected(item))
		l.binding = false
	}
}

// rowChecked adds a row to the selection or takes it out when the
// person clicks its check button.
func (w *window) rowChecked(check, data uintptr) {
	p := w.pane(data)
	if p == nil || p.list == nil || p.list.binding || w.reconciling {
		return
	}
	l := p.list
	item, ok := l.checks[check]
	if !ok {
		return
	}
	position := gtkListItemGetPosition(item)
	if position == invalidListPosition || int(position) >= len(l.rows) {
		return
	}
	if gtkCheckButtonGetActive(check) {
		gtkSelectionModelSelectItem(l.selection, position, false)
	} else {
		gtkSelectionModelUnselectItem(l.selection, position)
	}
}

// selectionChanged reports a list's selected rows to the controller once
// the model has finished changing them: one click can change the
// selection more than once.
func (w *window) selectionChanged(data uintptr) {
	p := w.pane(data)
	if w.reconciling || p == nil || p.list == nil || p.list.reporting {
		return
	}
	l := p.list
	l.reporting = true
	post(func() {
		l.reporting = false
		if p.list != l || !l.multiple {
			return
		}
		var rows []int
		for i := range l.rows {
			if gtkSelectionModelIsSelected(l.selection, uint32(i)) {
				rows = append(rows, i)
			}
		}
		// The controller refuses more rows than the list allows; drawing
		// again puts back the selection it kept.
		if !w.controller.Select(p.shown.Level, rows) {
			w.Changed()
		}
	})
}

// chooseRows shows chosen as the list's selection.
func (w *window) chooseRows(l *listWidgets, chosen []int) {
	was := w.reconciling
	w.reconciling = true
	for i := range l.rows {
		want := slices.Contains(chosen, i)
		if gtkSelectionModelIsSelected(l.selection, uint32(i)) == want {
			continue
		}
		if want {
			gtkSelectionModelSelectItem(l.selection, uint32(i), false)
		} else {
			gtkSelectionModelUnselectItem(l.selection, uint32(i))
		}
	}
	w.reconciling = was
}
