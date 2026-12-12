package linux

import (
	"runtime"
	"slices"
	"strconv"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// signalBinding records a GLib signal connection so teardown can disconnect
// handlers before widgets are removed.
type signalBinding struct {
	instance uintptr
	id       uint64
}

func disconnectSignals(bindings *[]signalBinding) {
	for _, b := range *bindings {
		if b.instance != 0 && b.id != 0 {
			gSignalHandlerDisconnect(b.instance, b.id)
		}
	}
	*bindings = nil
}

// Collection callback user data: pane index in the low bit, event kind above.
const (
	collectionTableSort = iota
	collectionTableSelect
	collectionTableOpen
	collectionGridToggle
	collectionGridOpen
	collectionMediaOpen
	collectionEventShift = 1
)

func collectionData(p *pane, event int) uintptr {
	return uintptr(p.index) | uintptr(event)<<collectionEventShift
}

// tableWidgets holds the GTK 4 widgets of a sortable table.
type tableWidgets struct {
	headerGrid    uintptr
	scroller      uintptr
	rowsBox       uintptr
	empty         uintptr
	headerWidgets []uintptr
	headerSignals []signalBinding
	rowSignals    []signalBinding
	sortButtons   map[uintptr]string
	selectButtons map[uintptr]string
	openButtons   map[uintptr]string
	rowWidgets    []uintptr
	rows          []tableRow
}

// gridWidgets holds the GTK 4 widgets of a collection grid, including any
// query controls shared with list screens.
type gridWidgets struct {
	search        uintptr
	typed         *string
	filters       []*filterWidget
	header        uintptr
	scroller      uintptr
	flow          uintptr
	empty         uintptr
	more          uintptr
	footer        uintptr
	loadingMore   bool
	querySignals  []signalBinding
	tileSignals   []signalBinding
	toggleButtons map[uintptr]int
	openButtons   map[uintptr]int
	tileWidgets   []uintptr
	key           int
	multiple      bool
	tiles         []gridTile
}

// richTextWidgets holds the GTK 4 widgets of a read-only rich-text view.
type richTextWidgets struct {
	label    uintptr
	scroller uintptr
}

// paneBlocked reports whether a modal presentation or sheet owns input over p.
func (w *window) paneBlocked(p *pane) bool {
	if p == nil {
		return true
	}
	return w.present != nil || (p.index == paneMain && w.sheet != nil)
}

// teardownPane disconnects collection signals, clears read-only rich text,
// and drops pane widget references before widgets are replaced or destroyed.
func (w *window) teardownPane(p *pane) {
	if p == nil {
		return
	}
	w.clearSecureFields(p)
	w.stopProgressPulse(p)
	w.teardownTable(p)
	w.teardownGrid(p)
	w.teardownRichText(p)
	p.removeMedia()
	p.list, p.form, p.progress = nil, nil, nil
}

// collectionEvent handles clicks and toggles from table and grid widgets.
func (w *window) collectionEvent(widget, data uintptr) {
	if w.reconciling {
		return
	}
	p := w.pane(data & 1)
	if p == nil {
		return
	}
	event := int(data >> collectionEventShift)
	busy, modal := w.shown.Busy, w.paneBlocked(p)
	switch event {
	case collectionMediaOpen:
		if w.win == 0 || w.closing || w.controller == nil || busy || modal || p.shown.Busy ||
			len(w.dialogs) != 0 || w.fileProgress != nil || p.media == nil {
			return
		}
		if key, ok := p.media.buttons[widget]; ok {
			w.remaskPane(p)
			w.controller.OpenMedia(p.shown.Level, p.shown.Key, key)
		}
	case collectionTableSort:
		if p.table == nil || !tableInteractionAllowed(busy, modal) {
			return
		}
		if colID, ok := p.table.sortButtons[widget]; ok {
			w.controller.SortTable(p.shown.Level, p.shown.Key, colID)
		}
	case collectionTableSelect:
		if p.table == nil {
			return
		}
		rowID, ok := p.table.selectButtons[widget]
		if !ok {
			return
		}
		target := ""
		if gtkToggleButtonGetActive(widget) {
			target = rowID
		}
		selected, allowed := tableSelectRow(p.shown.Table, target, busy, modal)
		if !allowed || !w.controller.SelectTableRow(p.shown.Level, p.shown.Key, selected) {
			w.Changed()
		}
	case collectionTableOpen:
		if p.table != nil {
			w.openTableRow(p, p.table.openButtons[widget])
		}
	case collectionGridToggle:
		g := p.grid
		if g == nil {
			return
		}
		index, ok := g.toggleButtons[widget]
		if !ok {
			return
		}
		tile := g.tiles[index]
		if !busy && !modal && tile.Selectable {
			w.controller.FocusGridItem(p.shown.Level, g.key, tile.ID)
			if w.controller.ToggleGridItem(p.shown.Level, g.key, tile.ID) {
				return
			}
		}
		// GTK already changed the toggle. Restore it from the current tile
		// if the controller's redraw kept the widget.
		if index, ok := g.toggleButtons[widget]; ok && p.grid == g {
			w.reconciling = true
			gtkToggleButtonSetActive(widget, g.tiles[index].Chosen)
			w.reconciling = false
		}
	case collectionGridOpen:
		if p.grid == nil || modal {
			return
		}
		index, ok := p.grid.openButtons[widget]
		if !ok {
			return
		}
		tile, valid := gridCanActivateTile(p.shown.Grid, index, false, modal)
		if !valid {
			return
		}
		w.controller.FocusGridItem(p.shown.Level, p.grid.key, tile.ID)
		w.controller.OpenGridItem(p.shown.Level, p.grid.key, tile.ID)
	}
}

func (w *window) openTableRow(p *pane, id string) bool {
	// Allow deferred activation while busy via nativeframe.Controller.
	if id == "" || !tableCanActivateRow(p.shown.Table, id, false, w.paneBlocked(p)) {
		return false
	}
	w.controller.OpenTableRow(p.shown.Level, p.shown.Key, id)
	return true
}

// buildTable adds tv's sortable header bar, scrollable row list, and empty
// state to p.box.
func (w *window) buildTable(p *pane, tv *tableView) {
	t := &tableWidgets{
		sortButtons:   map[uintptr]string{},
		selectButtons: map[uintptr]string{},
		openButtons:   map[uintptr]string{},
		headerWidgets: make([]uintptr, len(tv.Columns)),
	}
	p.table = t

	t.headerGrid = gtkGridNew()
	gtkGridSetColumnHomogeneous(t.headerGrid, true)
	gtkGridSetColumnSpacing(t.headerGrid, 8)
	for i, col := range tv.Columns {
		var widget uintptr
		if col.Sortable {
			widget = gtkButtonNewWithLabel(col.Label)
			gtkWidgetAddCSSClass(widget, "flat")
			gtkWidgetSetHexpand(widget, true)
			gtkAccessibleUpdateProperty(widget, accessibleLabel, col.Name, -1)
			id := w.connect(widget, "clicked", onCollection, collectionData(p, collectionTableSort))
			t.headerSignals = append(t.headerSignals, signalBinding{instance: widget, id: id})
			t.sortButtons[widget] = col.ID
		} else {
			widget = gtkLabelNew(col.Label)
			gtkLabelSetXalign(widget, 0)
			gtkLabelSetEllipsize(widget, ellipsizeEnd)
			gtkWidgetSetHexpand(widget, true)
			gtkWidgetAddCSSClass(widget, "heading")
		}
		t.headerWidgets[i] = widget
		gtkGridAttach(t.headerGrid, widget, int32(i), 0, 1, 1)
	}
	gtkBoxAppend(p.box, t.headerGrid)
	gtkBoxAppend(p.box, gtkSeparatorNew(orientationHorizontal))

	t.rowsBox = gtkBoxNew(orientationVertical, 4)
	margins(t.rowsBox, 4, 4)
	t.scroller = gtkScrolledWindowNew()
	gtkScrolledWindowSetPolicy(t.scroller, policyNever, policyAutomatic)
	gtkScrolledWindowSetChild(t.scroller, t.rowsBox)
	gtkWidgetSetVexpand(t.scroller, true)
	gtkWidgetAddCSSClass(t.scroller, "frame")
	gtkBoxAppend(p.box, t.scroller)

	t.empty = gtkLabelNew(tv.Empty)
	gtkLabelSetWrap(t.empty, true)
	gtkWidgetAddCSSClass(t.empty, "dim-label")
	gtkWidgetSetVexpand(t.empty, true)
	gtkWidgetSetValign(t.empty, alignCenter)
	gtkBoxAppend(p.box, t.empty)

	w.updateTable(p, tv, 0)
}

// updateTable updates p's sortable table headers, rows, selection, and empty
// state in place.
func (w *window) updateTable(p *pane, tv *tableView, owner uintptr) {
	t := p.table
	if t == nil || tv == nil {
		return
	}
	for i, col := range tv.Columns {
		if i >= len(t.headerWidgets) {
			break
		}
		widget := t.headerWidgets[i]
		if col.Sortable {
			gtkButtonSetLabel(widget, col.Label)
			gtkAccessibleUpdateProperty(widget, accessibleLabel, col.Name, -1)
		} else {
			gtkLabelSetText(widget, col.Label)
		}
	}
	gtkLabelSetText(t.empty, tv.Empty)
	gtkWidgetSetVisible(t.scroller, len(tv.Rows) > 0)
	gtkWidgetSetVisible(t.empty, len(tv.Rows) == 0)

	if slices.EqualFunc(t.rows, tv.Rows, sameTableRowView) {
		return
	}
	var focusedID string
	var focusedOpen bool
	if owner != 0 {
		focus := gtkWindowGetFocus(owner)
		focusedID, focusedOpen = t.openButtons[focus]
		if !focusedOpen {
			focusedID = t.selectButtons[focus]
		}
	}
	disconnectSignals(&t.rowSignals)
	removeChildren(t.rowsBox)
	clear(t.selectButtons)
	clear(t.openButtons)
	t.rowWidgets = t.rowWidgets[:0]
	t.rows = slices.Clone(tv.Rows)

	was := w.reconciling
	w.reconciling = true
	var restoreFocus uintptr
	for _, r := range tv.Rows {
		rowBox := gtkBoxNew(orientationHorizontal, 6)
		toggle := gtkToggleButtonNew()
		gtkWidgetAddCSSClass(toggle, "flat")
		gtkWidgetSetHexpand(toggle, true)
		gtkWidgetSetSensitive(toggle, r.Selectable)
		gtkToggleButtonSetActive(toggle, r.Selected)
		gtkAccessibleUpdateProperty(toggle, accessibleLabel, r.Summary, -1)

		cells := gtkGridNew()
		gtkGridSetColumnHomogeneous(cells, true)
		gtkGridSetColumnSpacing(cells, 8)
		for colIdx, text := range r.Cells {
			cell := gtkLabelNew(text)
			gtkLabelSetXalign(cell, 0)
			gtkLabelSetEllipsize(cell, ellipsizeEnd)
			gtkWidgetSetHexpand(cell, true)
			if r.Disabled {
				gtkWidgetAddCSSClass(cell, "dim-label")
			}
			gtkGridAttach(cells, cell, int32(colIdx), 0, 1, 1)
		}
		gtkButtonSetChild(toggle, cells)
		id := w.connect(toggle, "toggled", onCollection, collectionData(p, collectionTableSelect))
		t.rowSignals = append(t.rowSignals, signalBinding{instance: toggle, id: id})
		t.selectButtons[toggle] = r.ID
		t.rowWidgets = append(t.rowWidgets, toggle)
		gtkBoxAppend(rowBox, toggle)
		if r.ID == focusedID && r.Selectable {
			restoreFocus = toggle
		}

		if r.Enabled {
			if r.Selected {
				shortcuts := gtkShortcutControllerNew()
				gtkEventControllerSetPropagationPhase(shortcuts, phaseCapture)
				for _, key := range []string{"Return", "KP_Enter"} {
					trigger := gtkShortcutTriggerParseString(key)
					action := gtkCallbackActionNew(onTableOpen, uintptr(p.index), 0)
					gtkShortcutControllerAddShortcut(shortcuts, gtkShortcutNew(trigger, action))
				}
				gtkWidgetAddController(toggle, shortcuts)
			}
			open := gtkButtonNewWithLabel("Open")
			gtkWidgetSetValign(open, alignCenter)
			gtkAccessibleUpdateProperty(open, accessibleLabel, "Open "+r.Summary, -1)
			openID := w.connect(open, "clicked", onCollection, collectionData(p, collectionTableOpen))
			t.rowSignals = append(t.rowSignals, signalBinding{instance: open, id: openID})
			t.openButtons[open] = r.ID
			gtkBoxAppend(rowBox, open)
			if r.ID == focusedID && focusedOpen {
				restoreFocus = open
			}
		}
		gtkBoxAppend(t.rowsBox, rowBox)
	}
	w.reconciling = was
	if restoreFocus != 0 {
		gtkWidgetGrabFocus(restoreFocus)
	}
}

func sameTableRowView(a, b tableRow) bool {
	return a.ID == b.ID && a.Enabled == b.Enabled && a.Selectable == b.Selectable &&
		a.Disabled == b.Disabled && a.Selected == b.Selected && a.Summary == b.Summary &&
		slices.Equal(a.Cells, b.Cells)
}

func (w *window) teardownTable(p *pane) {
	if p.table == nil {
		return
	}
	disconnectSignals(&p.table.headerSignals)
	disconnectSignals(&p.table.rowSignals)
	clear(p.table.sortButtons)
	clear(p.table.selectButtons)
	clear(p.table.openButtons)
	p.table = nil
}

func (w *window) focusTable(p *pane) bool {
	if p == nil || p.table == nil {
		return false
	}
	if tv := p.shown.Table; tv != nil && tv.Selected >= 0 && tv.Selected < len(p.table.rowWidgets) && tv.Rows[tv.Selected].Selectable {
		return gtkWidgetGrabFocus(p.table.rowWidgets[tv.Selected])
	}
	for i, wgt := range p.table.rowWidgets {
		if i < len(p.table.rows) && p.table.rows[i].Selectable {
			return gtkWidgetGrabFocus(wgt)
		}
	}
	for _, wgt := range p.table.headerWidgets {
		if _, sortable := p.table.sortButtons[wgt]; sortable {
			return gtkWidgetGrabFocus(wgt)
		}
	}
	return false
}

// buildGrid adds a collection grid and its optional query controls to p.box.
func (w *window) buildGrid(p *pane, c content) {
	gv := c.Grid
	g := &gridWidgets{
		toggleButtons: map[uintptr]int{},
		openButtons:   map[uintptr]int{},
		key:           gv.Key,
		multiple:      gv.Multiple,
	}
	p.grid = g

	if c.Search != nil {
		g.search = gtkSearchEntryNew()
		watchEditablePreedit(g.search)
		gtkSearchEntrySetPlaceholderText(g.search, c.Search.Placeholder)
		gtkAccessibleUpdateProperty(g.search, accessibleLabel, c.Search.Placeholder, -1)
		gtkWidgetSetHexpand(g.search, true)
		g.querySignals = append(g.querySignals,
			signalBinding{instance: g.search, id: w.connect(g.search, "changed", onQuery, queryData(p, queryTyped, 0))},
			signalBinding{instance: g.search, id: w.connect(g.search, "stop-search", onQuery, queryData(p, queryStop, 0))},
		)
		gtkBoxAppend(p.box, g.search)
	}
	if len(c.Filters) > 0 {
		bar := gtkBoxNew(orientationHorizontal, 18)
		for i, spec := range c.Filters {
			f := &filterWidget{spec: spec}
			if spec.Kind == "toggle" {
				f.control = gtkToggleButtonNewWithLabel(spec.Label)
				id := w.connect(f.control, "toggled", onQuery, queryData(p, queryFilter, i))
				g.querySignals = append(g.querySignals, signalBinding{instance: f.control, id: id})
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
				gtkLabelSetMnemonicWidget(name, f.control)
				id := w.connect(f.control, "notify::selected", onQueryNotify, queryData(p, queryFilter, i))
				g.querySignals = append(g.querySignals, signalBinding{instance: f.control, id: id})
				gtkBoxAppend(group, name)
				gtkBoxAppend(group, f.control)
				gtkBoxAppend(bar, group)
			}
			g.filters = append(g.filters, f)
		}
		gtkBoxAppend(p.box, bar)
	}

	g.header = wrapped("")
	gtkWidgetAddCSSClass(g.header, "heading")
	gtkBoxAppend(p.box, g.header)

	g.flow = gtkFlowBoxNew()
	gtkFlowBoxSetHomogeneous(g.flow, true)
	gtkFlowBoxSetMinChildrenPerLine(g.flow, uint32(gv.MinColumns))
	gtkFlowBoxSetMaxChildrenPerLine(g.flow, uint32(gv.MaxColumns))
	gtkFlowBoxSetColumnSpacing(g.flow, uint32(nativeframe.GridGap))
	gtkFlowBoxSetRowSpacing(g.flow, uint32(nativeframe.GridGap))
	gtkFlowBoxSetSelectionMode(g.flow, selectionNone)
	gtkFlowBoxSetActivateOnSingleClick(g.flow, false)
	gtkWidgetSetValign(g.flow, alignStart)
	margins(g.flow, 4, 4)

	g.scroller = gtkScrolledWindowNew()
	gtkScrolledWindowSetPolicy(g.scroller, policyNever, policyAutomatic)
	gtkScrolledWindowSetChild(g.scroller, g.flow)
	gtkWidgetSetVexpand(g.scroller, true)
	gtkBoxAppend(p.box, g.scroller)

	g.empty = gtkLabelNew("")
	gtkLabelSetWrap(g.empty, true)
	gtkWidgetAddCSSClass(g.empty, "dim-label")
	gtkWidgetSetVexpand(g.empty, true)
	gtkWidgetSetValign(g.empty, alignCenter)
	gtkBoxAppend(p.box, g.empty)

	g.more = gtkButtonNewWithLabel("")
	gtkWidgetSetHalign(g.more, alignCenter)
	moreID := w.connect(g.more, "clicked", onQuery, queryData(p, queryMore, 0))
	g.querySignals = append(g.querySignals, signalBinding{instance: g.more, id: moreID})
	gtkBoxAppend(p.box, g.more)

	g.footer = wrapped("")
	gtkWidgetAddCSSClass(g.footer, "dim-label")
	gtkBoxAppend(p.box, g.footer)

	w.updateGrid(p, c, 0)
}

// gridTileFocus records the focused tile and control before its GTK widget is removed.
type gridTileFocus struct {
	id   string
	open bool
}

func (g *gridWidgets) focusedTile(widget uintptr) gridTileFocus {
	if g != nil {
		if index, ok := g.openButtons[widget]; ok {
			return gridTileFocus{id: g.tiles[index].ID, open: true}
		}
		if index, ok := g.toggleButtons[widget]; ok {
			return gridTileFocus{id: g.tiles[index].ID}
		}
	}
	return gridTileFocus{}
}

func (g *gridWidgets) restoreTileFocus(focus gridTileFocus) bool {
	if g == nil || focus.id == "" {
		return false
	}
	for index, tile := range g.tiles {
		if tile.ID != focus.id {
			continue
		}
		if focus.open {
			for button, i := range g.openButtons {
				if i == index && gtkWidgetGrabFocus(button) {
					return true
				}
			}
		}
		return gtkWidgetGrabFocus(g.tileWidgets[index])
	}
	return false
}

// updateGrid updates p's collection grid tiles and query controls in place.
func (w *window) updateGrid(p *pane, c content, owner uintptr) {
	g, gv := p.grid, c.Grid
	if g == nil || gv == nil {
		return
	}
	var searchFocused bool
	var tileFocus gridTileFocus
	if owner != 0 {
		// GTK owns the focus widget. Replacing the tiles can destroy it.
		focus := gtkWindowGetFocus(owner)
		searchFocused = inside(focus, g.search)
		tileFocus = g.focusedTile(focus)
	}
	setLine(g.header, c.Header)
	setLine(g.footer, c.Footer)
	gtkLabelSetText(g.empty, c.Empty)
	g.key, g.multiple = gv.Key, gv.Multiple

	gtkFlowBoxSetMinChildrenPerLine(g.flow, uint32(gv.MinColumns))
	gtkFlowBoxSetMaxChildrenPerLine(g.flow, uint32(gv.MaxColumns))

	tilesChanged := !slices.Equal(g.tiles, gv.Tiles)
	if tilesChanged {
		disconnectSignals(&g.tileSignals)
		removeFlowChildren(g.flow)
		clear(g.toggleButtons)
		clear(g.openButtons)
		g.tileWidgets = g.tileWidgets[:0]
		g.tiles = slices.Clone(gv.Tiles)

		was := w.reconciling
		w.reconciling = true
		for i, tile := range gv.Tiles {
			card := gtkBoxNew(orientationVertical, 4)
			margins(card, 4, 4)
			gtkWidgetAddCSSClass(card, "card")

			body := gtkBoxNew(orientationVertical, 2)
			margins(body, 8, 8)
			title := gtkLabelNew(tile.Title)
			gtkLabelSetXalign(title, 0)
			gtkLabelSetWrap(title, true)
			gtkWidgetAddCSSClass(title, "heading")
			gtkBoxAppend(body, title)
			if tile.Subtitle != "" {
				subtitle := gtkLabelNew(tile.Subtitle)
				gtkLabelSetXalign(subtitle, 0)
				gtkLabelSetWrap(subtitle, true)
				gtkWidgetAddCSSClass(subtitle, "dim-label")
				gtkBoxAppend(body, subtitle)
			}
			if tile.Badge != "" {
				badge := gtkLabelNew(tile.Badge)
				gtkLabelSetXalign(badge, 0)
				gtkWidgetAddCSSClass(badge, "caption")
				gtkWidgetAddCSSClass(badge, "dim-label")
				gtkBoxAppend(body, badge)
			}

			var mainBtn uintptr
			if gv.Multiple {
				mainBtn = gtkToggleButtonNew()
				gtkWidgetSetSensitive(mainBtn, tile.Selectable)
				gtkToggleButtonSetActive(mainBtn, tile.Chosen)
				gtkButtonSetChild(mainBtn, body)
				gtkAccessibleUpdateProperty(mainBtn, accessibleLabel, tile.Name, -1)
				id := w.connect(mainBtn, "toggled", onCollection, collectionData(p, collectionGridToggle))
				g.tileSignals = append(g.tileSignals, signalBinding{instance: mainBtn, id: id})
				g.toggleButtons[mainBtn] = i
			} else {
				mainBtn = gtkButtonNew()
				gtkWidgetSetSensitive(mainBtn, tile.Enabled)
				gtkButtonSetChild(mainBtn, body)
				gtkAccessibleUpdateProperty(mainBtn, accessibleLabel, tile.Name, -1)
				id := w.connect(mainBtn, "clicked", onCollection, collectionData(p, collectionGridOpen))
				g.tileSignals = append(g.tileSignals, signalBinding{instance: mainBtn, id: id})
				g.openButtons[mainBtn] = i
			}
			gtkWidgetSetHexpand(mainBtn, true)
			gtkWidgetSetVexpand(mainBtn, true)
			gtkBoxAppend(card, mainBtn)
			g.tileWidgets = append(g.tileWidgets, mainBtn)
			if gv.Multiple && tile.Enabled {
				open := gtkButtonNewWithLabel("Open")
				gtkAccessibleUpdateProperty(open, accessibleLabel, "Open "+tile.Name, -1)
				openID := w.connect(open, "clicked", onCollection, collectionData(p, collectionGridOpen))
				g.tileSignals = append(g.tileSignals, signalBinding{instance: open, id: openID})
				g.openButtons[open] = i
				gtkBoxAppend(card, open)
			}
			gtkFlowBoxAppend(g.flow, card)
		}
		w.reconciling = was
	}

	gtkWidgetSetVisible(g.scroller, len(gv.Tiles) > 0)
	gtkWidgetSetVisible(g.empty, len(gv.Tiles) == 0)

	if c.More != "" {
		gtkButtonSetLabel(g.more, c.More)
	}
	gtkWidgetSetVisible(g.more, c.More != "")
	gtkWidgetSetSensitive(g.more, !c.Loading)
	if g.loadingMore && !c.Loading {
		g.loadingMore = false
	}

	if g.search != 0 && c.Search != nil {
		if g.typed != nil && *g.typed == c.Search.Value {
			g.typed = nil
		}
		if g.typed == nil && !searchFocused && gtkEditableGetText(g.search) != c.Search.Value {
			was := w.reconciling
			w.reconciling = true
			gtkEditableSetText(g.search, c.Search.Value)
			w.reconciling = was
		}
	}
	for i, f := range g.filters {
		if i < len(c.Filters) {
			w.writeFilter(f, c.Filters[i].Value)
		}
	}
	if tilesChanged {
		g.restoreTileFocus(tileFocus)
	}
}

func (w *window) gridQueryEvent(p *pane, event, index int) {
	g := p.grid
	if g == nil {
		return
	}
	level := p.shown.Level
	switch event {
	case queryTyped:
		text := gtkEditableGetText(g.search)
		g.typed = &text
		w.controller.Search(level, text)
	case queryStop:
		switch {
		case gtkEditableGetText(g.search) != "":
			gtkEditableSetText(g.search, "")
		case p.index == paneSheet:
			w.controller.CloseSheet()
		default:
			w.focusGrid(p)
		}
	case queryFilter:
		if index >= len(g.filters) {
			return
		}
		f := g.filters[index]
		var value string
		if f.spec.Kind == "toggle" {
			value = strconv.FormatBool(gtkToggleButtonGetActive(f.control))
		} else {
			i := gtkDropDownGetSelected(f.control)
			if i == invalidListPosition || int(i) >= len(f.options) {
				return
			}
			value = f.options[i].Value
			w.setFilterOptions(f, value)
		}
		w.controller.Query(level, f.spec.Key, value)
	case queryMore:
		g.loadingMore = true
		w.controller.LoadMore(level)
	}
}

func (w *window) teardownGrid(p *pane) {
	if p.grid == nil {
		return
	}
	disconnectSignals(&p.grid.querySignals)
	disconnectSignals(&p.grid.tileSignals)
	if p.grid.flow != 0 {
		removeFlowChildren(p.grid.flow)
	}
	clear(p.grid.toggleButtons)
	clear(p.grid.openButtons)
	p.grid = nil
}

func (w *window) focusGrid(p *pane) bool {
	if p == nil || p.grid == nil || p.shown.Grid == nil {
		return false
	}
	if idx := gridFocusIndex(p.shown.Grid); idx >= 0 && idx < len(p.grid.tileWidgets) {
		return gtkWidgetGrabFocus(p.grid.tileWidgets[idx])
	}
	return false
}

func removeFlowChildren(flow uintptr) {
	for child := gtkWidgetGetFirstChild(flow); child != 0; child = gtkWidgetGetFirstChild(flow) {
		gtkFlowBoxRemove(flow, child)
	}
}

// buildRichText adds a read-only, selectable GtkLabel displaying escaped
// Pango markup to p.box.
func (w *window) buildRichText(p *pane, c content) {
	r := &richTextWidgets{label: gtkLabelNew("")}
	gtkLabelSetWrap(r.label, true)
	gtkLabelSetWrapMode(r.label, pangoWrapWordChar)
	gtkLabelSetXalign(r.label, 0)
	gtkLabelSetSelectable(r.label, true)
	gtkWidgetSetValign(r.label, alignStart)
	gtkWidgetSetHexpand(r.label, true)
	p.richText = r
	w.updateRichText(p, c.RichText)

	if !c.List && c.Table == nil && c.Form == nil {
		r.scroller = gtkScrolledWindowNew()
		gtkScrolledWindowSetPolicy(r.scroller, policyNever, policyAutomatic)
		gtkScrolledWindowSetChild(r.scroller, r.label)
		gtkWidgetSetVexpand(r.scroller, true)
		gtkBoxAppend(p.box, r.scroller)
	} else {
		gtkBoxAppend(p.box, r.label)
	}
}

// updateRichText updates or clears p's read-only rich-text label.
func (w *window) updateRichText(p *pane, rv *richTextView) {
	if p.richText == nil || p.richText.label == 0 {
		return
	}
	if rv == nil {
		gtkLabelSetMarkup(p.richText.label, "")
		gtkWidgetSetVisible(p.richText.label, false)
		return
	}
	gtkLabelSetMarkup(p.richText.label, rv.Markup)
	gtkWidgetSetVisible(p.richText.label, true)
}

func (w *window) teardownRichText(p *pane) {
	if p.richText == nil {
		return
	}
	if p.richText.label != 0 {
		gtkLabelSetMarkup(p.richText.label, "")
	}
	p.richText = nil
}
