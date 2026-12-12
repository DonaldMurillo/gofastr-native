package linux

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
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
// Sectioned lists use GtkListView headers outside the selection model.
// Reorderable lists place accessible Move up and Move down buttons on each row.
//
// When the list is read again for a search, a filter or the next page,
// or after an action, the widgets stay: items are spliced into the model,
// so a next page only adds items, and the search entry keeps the focus
// and its caret.

// listRowWidgets holds the recycled child widgets inside one GtkListItem.
type listRowWidgets struct {
	check    uintptr
	text     uintptr
	title    uintptr
	detail   uintptr
	actions  uintptr
	moveUp   uintptr
	moveDown uintptr
}

// listWidgets are the widgets of a list on screen.
type listWidgets struct {
	search uintptr
	// typed is the text typed into search since a frame last showed it,
	// or nil. Until a frame shows it, frames do not write the entry.
	typed   *string
	filters []*filterWidget
	header  uintptr
	// model holds one section key per row. The view draws headers separately.
	model, sectionModel, selection, view, scroller uintptr
	empty, more, footer                            uintptr
	// items are the model's rows in display order.
	items     []listItem
	rowCount  int
	multiple  bool
	sectioned bool
	// itemWidgets maps a GtkListItem to its child widgets. checks, moveUp
	// and moveDown map interactive controls back to their GtkListItem.
	// binding is set while the window sets a check button, so its toggled
	// signal changes nothing.
	itemWidgets map[uintptr]*listRowWidgets
	checks      map[uintptr]uintptr
	moveUp      map[uintptr]uintptr
	moveDown    map[uintptr]uintptr
	binding     bool
	// reporting is set while a selection change waits to be reported.
	reporting bool
	// loadingMore is set from Load More until the next page arrives.
	loadingMore bool
	// focusRowID tracks the row moved by Move up / Move down so keyboard
	// focus follows it when the refreshed list arrives.
	focusRowID string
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

	moveDirUp   = 0
	moveDirDown = 1
)

func queryData(p *pane, event, index int) uintptr {
	return uintptr(p.index) | uintptr(event)<<queryEventShift | uintptr(index)<<queryIndexShift
}

func moveData(p *pane, dir int) uintptr {
	return uintptr(p.index) | uintptr(dir)<<1
}

// buildList adds c's list widgets to p's box and fills them.
func (w *window) buildList(p *pane, c content) {
	l := &listWidgets{
		multiple:    c.Multiple,
		itemWidgets: map[uintptr]*listRowWidgets{},
		checks:      map[uintptr]uintptr{},
		moveUp:      map[uintptr]uintptr{},
		moveDown:    map[uintptr]uintptr{},
	}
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
		w.connect(l.search, "changed", onQuery, queryData(p, queryTyped, 0))
		w.connect(l.search, "stop-search", onQuery, queryData(p, queryStop, 0))
		gtkBoxAppend(p.box, l.search)
	}
	if len(c.Filters) > 0 {
		bar := gtkBoxNew(orientationHorizontal, 18)
		for i, spec := range c.Filters {
			f := &filterWidget{spec: spec}
			if spec.Kind == "toggle" {
				f.control = gtkToggleButtonNewWithLabel(spec.Label)
				w.connect(f.control, "toggled", onQuery, queryData(p, queryFilter, i))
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
				w.connect(f.control, "notify::selected", onQueryNotify, queryData(p, queryFilter, i))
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
	l.sectionModel = gtkSortListModelNew(l.model, 0)
	factory := gtkSignalListItemFactoryNew()
	data := uintptr(p.index)
	if c.Multiple {
		data |= itemChecks
		l.selection = gtkMultiSelectionNew(l.sectionModel)
		w.connect(l.selection, "selection-changed", onSelection, uintptr(p.index))
	} else {
		l.selection = gtkNoSelectionNew(l.sectionModel)
	}
	if c.Reorder {
		data |= itemReorder
	}
	w.connect(factory, "setup", onItem, data)
	w.connect(factory, "bind", onItem, data|itemBind)
	w.connect(factory, "teardown", onItem, data|itemTeardown)
	l.view = gtkListViewNew(l.selection, factory)
	// A click opens a row, unless it selects one: in GTK a single-click
	// list also selects the row under the pointer.
	gtkListViewSetSingleClickActivate(l.view, !c.Multiple)
	if c.Multiple {
		gtkAccessibleUpdateFlag(l.view, accessibleMultiSelect, 1, -1)
	}
	w.connect(l.view, "activate", onRowOpened, uintptr(p.index))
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
	w.connect(l.more, "clicked", onQuery, queryData(p, queryMore, 0))
	gtkBoxAppend(p.box, l.more)

	l.footer = wrapped("")
	gtkWidgetAddCSSClass(l.footer, "dim-label")
	gtkBoxAppend(p.box, l.footer)
	w.updateList(p, c, 0)
}

// setListHeaders installs a factory only when the list has sections. A flat
// list otherwise gets a header for its one implicit section.
func setListHeaders(l *listWidgets, sectioned bool) {
	if l.sectioned == sectioned {
		return
	}
	l.sectioned = sectioned
	if !sectioned {
		gtkListViewSetHeaderFactory(l.view, 0)
		gtkSortListModelSetSectionSorter(l.sectionModel, 0)
		return
	}
	// Sorting by section key preserves the source order within each section.
	sorter := gtkCustomSorterNew(compareListSections, 0, 0)
	gtkSortListModelSetSectionSorter(l.sectionModel, sorter)
	gObjectUnref(sorter)
	factory := gtkSignalListItemFactoryNew()
	connect(factory, "setup", onListHeader, 0)
	connect(factory, "bind", onListHeader, itemBind)
	gtkListViewSetHeaderFactory(l.view, factory)
	gObjectUnref(factory)
}

func listHeader(header, phase uintptr) {
	if phase == itemBind {
		key := gtkStringObjectGetString(gtkListHeaderGetItem(header))
		_, title, _ := strings.Cut(key, ":")
		gtkLabelSetText(gtkListHeaderGetChild(header), title)
		return
	}
	label := newHeadingLabel()
	gtkLabelSetXalign(label, 0)
	gtkLabelSetEllipsize(label, ellipsizeEnd)
	gtkWidgetAddCSSClass(label, "heading")
	margins(label, 8, 6)
	gtkListHeaderSetChild(header, label)
}

// updateList shows c in p's list widgets. owner is the window holding
// them, or 0 while they are built.
func (w *window) updateList(p *pane, c content, owner uintptr) {
	l := p.list
	var searchFocused, restoreMoreFocus, restoreMoveFocus bool
	if owner != 0 {
		// GTK can recycle the focused widget during the splice. Keep only
		// the facts about focus needed after it.
		focus := gtkWindowGetFocus(owner)
		searchFocused = inside(focus, l.search)
		if l.loadingMore && !c.Loading {
			restoreMoreFocus = focus == 0 || !inside(focus, p.box) || inside(focus, l.more)
		}
		if l.focusRowID != "" && !c.Busy {
			restoreMoveFocus = focusedQuery(p, focus) < 0 && (focus == 0 || !inside(focus, p.box) || inside(focus, l.view))
		}
	}
	setLine(l.header, c.Header)
	setLine(l.footer, c.Footer)
	gtkLabelSetText(l.empty, c.Empty)

	old := l.rowCount
	at, removed, added := spliceItems(l.items, c.Items)
	// The items bind from l.items, so they change before the model splice.
	l.items = cloneListItems(c.Items)
	l.rowCount = len(c.Rows)
	if sectioned := len(c.Sections) > 0; removed > 0 || len(added) > 0 || l.sectioned != sectioned {
		was := w.reconciling
		w.reconciling = true
		if removed > 0 || len(added) > 0 {
			keys := make([]string, len(added))
			if sectioned {
				for i, entry := range added {
					// Fixed-width keys sort in section display order, even when two
					// sections share a title. The header factory reads the suffix.
					keys[i] = fmt.Sprintf("%016x:%s", entry.Section, entry.Header)
				}
			}
			array, first := cStrings(keys)
			gtkStringListSplice(l.model, uint32(at), uint32(removed), first)
			runtime.KeepAlive(array)
		}
		setListHeaders(l, sectioned)
		w.reconciling = was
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
		if len(c.Rows) > old && restoreMoreFocus {
			if pos := itemPositionForRow(c.Items, old); pos >= 0 {
				gtkWidgetGrabFocus(l.view)
				gtkListViewScrollTo(l.view, uint32(pos), listScrollFocus, 0)
				// Scrolling before the new rows are laid out can stop short of
				// the row, so scroll again once they are.
				w.afterPaint(l.view, func() {
					if p.list == l {
						gtkListViewScrollTo(l.view, uint32(pos), listScrollNone, 0)
					}
				})
			}
		}
	}
	// After a row move completes, return focus to the moved row without
	// stealing focus from search or filter controls.
	if l.focusRowID != "" && !c.Busy {
		targetID := l.focusRowID
		l.focusRowID = ""
		if restoreMoveFocus {
			if pos := itemPositionForRowID(l.items, targetID); pos >= 0 {
				gtkWidgetGrabFocus(l.view)
				gtkListViewScrollTo(l.view, uint32(pos), listScrollFocus, 0)
				w.afterPaint(l.view, func() {
					if p.list == l {
						if pos := itemPositionForRowID(l.items, targetID); pos >= 0 {
							gtkListViewScrollTo(l.view, uint32(pos), listScrollNone, 0)
						}
					}
				})
			}
		}
	}

	if l.search != 0 && c.Search != nil {
		if l.typed != nil && *l.typed == c.Search.Value {
			l.typed = nil
		}
		// A frame writes the entry only when nothing typed is waiting and
		// the entry does not have the focus, so a reply never replaces
		// newer typing or moves the caret.
		if l.typed == nil && !searchFocused && gtkEditableGetText(l.search) != c.Search.Value {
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
		case len(l.items) > 0:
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

// item builds a list item's widgets (setup), fills them from l.items (bind),
// or removes its map entries when GTK recycles or destroys it (teardown).
// Each row has a title, detail, optional check button, optional row-actions
// menu, and optional Move up / Move down buttons.
func (w *window) item(item, data uintptr) {
	p := w.pane(data & 1)
	if p == nil || p.list == nil {
		return
	}
	l := p.list
	if data&itemTeardown != 0 {
		if rw, ok := l.itemWidgets[item]; ok {
			delete(l.itemWidgets, item)
			if rw.check != 0 {
				delete(l.checks, rw.check)
			}
			if rw.moveUp != 0 {
				delete(l.moveUp, rw.moveUp)
			}
			if rw.moveDown != 0 {
				delete(l.moveDown, rw.moveDown)
			}
		}
		return
	}
	checks := data&itemChecks != 0
	reorder := data&itemReorder != 0
	if data&itemBind == 0 {
		rowBox := gtkBoxNew(orientationHorizontal, 12)
		margins(rowBox, 6, 6)
		rw := &listRowWidgets{}
		if checks {
			// The check button shows and changes whether the row is
			// selected. Keyboard users select with the row's own keys, so it
			// takes no focus.
			check := gtkCheckButtonNew()
			gtkWidgetSetFocusable(check, false)
			gtkWidgetSetValign(check, alignCenter)
			w.connect(check, "toggled", onRowCheck, uintptr(p.index))
			w.connect(item, "notify::selected", onItemSelected, uintptr(p.index))
			l.checks[check] = item
			rw.check = check
			gtkBoxAppend(rowBox, check)
		}
		text := gtkBoxNew(orientationVertical, 2)
		gtkWidgetSetHexpand(text, true)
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
		rw.text, rw.title, rw.detail = text, title, detail
		gtkBoxAppend(rowBox, text)

		actions := gtkMenuButtonNew()
		gtkMenuButtonSetIconName(actions, IconMore)
		gtkWidgetAddCSSClass(actions, "flat")
		gtkWidgetSetValign(actions, alignCenter)
		gtkWidgetSetVisible(actions, false)
		rw.actions = actions
		gtkBoxAppend(rowBox, actions)

		if reorder {
			up := gtkButtonNewFromIconName(IconMoveUp)
			gtkWidgetAddCSSClass(up, "flat")
			gtkWidgetSetValign(up, alignCenter)
			w.connect(up, "clicked", onRowMove, moveData(p, moveDirUp))
			l.moveUp[up] = item
			rw.moveUp = up
			gtkBoxAppend(rowBox, up)

			down := gtkButtonNewFromIconName(IconMoveDown)
			gtkWidgetAddCSSClass(down, "flat")
			gtkWidgetSetValign(down, alignCenter)
			w.connect(down, "clicked", onRowMove, moveData(p, moveDirDown))
			l.moveDown[down] = item
			rw.moveDown = down
			gtkBoxAppend(rowBox, down)
		}
		l.itemWidgets[item] = rw
		gtkListItemSetChild(item, rowBox)
		return
	}
	rw := l.itemWidgets[item]
	if rw == nil {
		return
	}
	entry, ok := listItemAt(l.items, gtkListItemGetPosition(item))
	if !ok {
		return
	}
	gtkLabelSetText(rw.title, entry.Title)
	gtkLabelSetText(rw.detail, entry.Detail)
	gtkWidgetSetVisible(rw.detail, entry.Detail != "")
	gtkWidgetSetSensitive(rw.text, entry.interactive())
	gtkListItemSetActivatable(item, entry.Enabled)
	if rw.check != 0 {
		gtkListItemSetSelectable(item, entry.Selectable)
		gtkWidgetSetSensitive(rw.check, entry.Selectable)
		gtkAccessibleUpdateProperty(rw.check, accessibleLabel, "Select "+entry.Title, -1)
		l.binding = true
		gtkCheckButtonSetActive(rw.check, gtkListItemGetSelected(item))
		l.binding = false
	} else {
		gtkListItemSetSelectable(item, false)
	}
	if rw.actions != 0 {
		if len(entry.Actions) > 0 {
			model := gMenuNew()
			for _, a := range entry.Actions {
				menuItem := gMenuItemNew(a.Label, nil)
				gMenuItemSetActionValue(menuItem, "win.row-action", gVariantNewString(encodeRowActionTarget(entry.RowID, a.ID)))
				gMenuAppendItem(model, menuItem)
				gObjectUnref(menuItem)
			}
			gtkMenuButtonSetMenuModel(rw.actions, model)
			gObjectUnref(model)
			label(rw.actions, rowActionsLabel(entry.Title))
			gtkWidgetSetSensitive(rw.actions, entry.ActionsOK)
			gtkWidgetSetVisible(rw.actions, true)
		} else {
			gtkMenuButtonSetMenuModel(rw.actions, 0)
			gtkWidgetSetVisible(rw.actions, false)
		}
	}
	if rw.moveUp != 0 {
		label(rw.moveUp, moveUpLabel(entry.Title))
		gtkWidgetSetSensitive(rw.moveUp, entry.MoveUp != nil)
	}
	if rw.moveDown != 0 {
		label(rw.moveDown, moveDownLabel(entry.Title))
		gtkWidgetSetSensitive(rw.moveDown, entry.MoveDown != nil)
	}
}

// itemSelected shows a row's selection in its check button.
func (w *window) itemSelected(item, data uintptr) {
	p := w.pane(data)
	if p == nil || p.list == nil {
		return
	}
	l := p.list
	if rw := l.itemWidgets[item]; rw != nil && rw.check != 0 {
		l.binding = true
		gtkCheckButtonSetActive(rw.check, gtkListItemGetSelected(item))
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
	if !selectableItemPosition(l.items, position) {
		return
	}
	if gtkCheckButtonGetActive(check) {
		gtkSelectionModelSelectItem(l.selection, position, false)
	} else {
		gtkSelectionModelUnselectItem(l.selection, position)
	}
}

// rowMoved runs a row's Move up or Move down button through the controller.
func (w *window) rowMoved(button, data uintptr) {
	if w.reconciling {
		return
	}
	p := w.pane(data & 1)
	if p == nil || p.list == nil || p.shown.Busy || (w.sheet != nil && p.index != paneSheet) {
		return
	}
	l := p.list
	dir := int((data >> 1) & 1)
	var item uintptr
	var ok bool
	if dir == moveDirDown {
		item, ok = l.moveDown[button]
	} else {
		item, ok = l.moveUp[button]
	}
	if !ok {
		return
	}
	entry, ok := listItemAt(l.items, gtkListItemGetPosition(item))
	if !ok {
		return
	}
	move := entry.MoveUp
	if dir == moveDirDown {
		move = entry.MoveDown
	}
	if move == nil {
		return
	}
	l.focusRowID = entry.RowID
	if !w.controller.MoveAnyRow(move.Target) {
		l.focusRowID = ""
	}
}

// runRowAction dispatches a sectioned-list row action after verifying the
// row and action are still valid and not gated by a pending request or sheet.
func (w *window) runRowAction(p *pane, target string) {
	if w.reconciling || p == nil || p.list == nil || p.shown.Busy {
		return
	}
	rowID, actionID, ok := decodeRowActionTarget(target)
	if !ok || !canRunRowAction(p.list.items, rowID, actionID) {
		return
	}
	w.controller.RowAction(p.shown.Level, rowID, actionID)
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
		rows := selectedRowIndices(l.items, func(pos int) bool {
			return gtkSelectionModelIsSelected(l.selection, uint32(pos))
		})
		// The controller refuses more rows than the list allows; drawing
		// again puts back the selection it kept.
		if !w.controller.Select(p.shown.Level, rows) {
			w.Changed()
		}
	})
}

// chooseRows shows chosen (real row indices) as the list's selection,
// never selecting section headers.
func (w *window) chooseRows(l *listWidgets, chosen []int) {
	was := w.reconciling
	w.reconciling = true
	for pos, entry := range l.items {
		want := wantItemSelected(entry, chosen)
		if gtkSelectionModelIsSelected(l.selection, uint32(pos)) == want {
			continue
		}
		if want {
			gtkSelectionModelSelectItem(l.selection, uint32(pos), false)
		} else {
			gtkSelectionModelUnselectItem(l.selection, uint32(pos))
		}
	}
	w.reconciling = was
}
