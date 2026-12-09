package linux

import (
	"reflect"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/ebitengine/purego"
)

// The window is a GtkApplicationWindow with a GtkHeaderBar: Back at the
// start, then a spinner while a request runs; the screen's actions at the
// end, icon buttons first, a text button for a primary action without an
// icon, and a More menu for the actions without icons. Under it a
// GtkStackSidebar lists the tabs beside a GtkStack, one page a tab. The
// screen's content box sits in the visible page and moves when the tab
// changes. A list is a GtkListView whose rows open on a single click or
// Enter.
//
// Every GTK call runs on the thread that called Run. Signal handlers are
// purego callbacks; purego can make only a fixed number of them, so each
// kind of handler is made once and finds the window through the package's
// one current window.

// current is the window the signal handlers act on. A process has one.
var current *window

type window struct {
	app        App
	dir        string
	controller *nativeframe.Controller

	gapp, win     uintptr
	back, spinner uintptr
	actions       uintptr // box at the end of the header bar
	sidebar, rule uintptr
	stack         uintptr
	content       uintptr // box moved between the stack's pages
	status        uintptr
	backAction    uintptr
	list          uintptr
	pages         map[string]uintptr
	shownTabs     []tab
	switching     bool
	// wantTab is the tab picked in the sidebar while its route opens, or
	// -1. The sidebar keeps showing it until the request ends.
	wantTab    int
	shown      view
	drawn      bool
	closing    bool
	timers     map[uintptr]uint32
	nextTimer  uintptr
	afterRuns  map[uintptr]func()
	dialogs    map[uintptr]func(int)
	nextDialog uintptr
	// form is the form on screen, or nil. reconciling is set while the
	// window writes values into it, so its signals report no edits.
	form        *formWidgets
	reconciling bool
	nextField   uintptr
}

// Signal and source handlers, made once.
var (
	handlersOnce sync.Once
	onActivate   uintptr // GApplication::activate
	onCloseAsked uintptr // GtkWindow::close-request
	onAction     uintptr // GSimpleAction::activate
	onTabChanged uintptr // notify::visible-child-name
	onRowOpened  uintptr // GtkListView::activate
	onItem       uintptr // GtkSignalListItemFactory::setup and ::bind
	onIdle       uintptr // g_idle_add
	onTimer      uintptr // g_timeout_add
	onAnswered   uintptr // GAsyncReadyCallback of gtk_alert_dialog_choose
	// onField handles a form widget's signals with two arguments:
	// GtkEditable::changed, GtkTextBuffer::changed, GtkCalendar::day-selected,
	// GtkSpinButton::value-changed, GtkButton::clicked and GtkWidget::show.
	onField uintptr
	// onFieldNotify handles notify::active and notify::selected.
	onFieldNotify uintptr
)

// Action handler data and list factory handler data.
const (
	actionBack = 1
	actionRun  = 2
	itemSetup  = 0
	itemBind   = 1
)

func makeHandlers() {
	onActivate = purego.NewCallback(func(app, data uintptr) {
		if w := current; w != nil {
			w.activate()
		}
	})
	onCloseAsked = purego.NewCallback(func(win, data uintptr) uintptr {
		if w := current; w != nil && !w.closing {
			w.controller.Close(func() {
				w.closing = true
				post(func() { gtkWindowDestroy(w.win) })
			})
			return 1
		}
		return 0
	})
	onAction = purego.NewCallback(func(action, parameter, data uintptr) {
		w := current
		if w == nil {
			return
		}
		switch data {
		case actionBack:
			w.goBack()
		case actionRun:
			if parameter != 0 {
				w.controller.Action(w.shown.Content.Level, gVariantGetString(parameter, 0))
			}
		}
	})
	onTabChanged = purego.NewCallback(func(stack, spec, data uintptr) {
		if w := current; w != nil {
			w.tabChanged()
		}
	})
	onRowOpened = purego.NewCallback(func(list, position, data uintptr) {
		if w := current; w != nil {
			index := int(uint32(position))
			if index < len(w.shown.Content.Rows) && w.shown.Content.Rows[index].Enabled {
				w.controller.OpenRow(w.shown.Content.Level, index)
			}
		}
	})
	onItem = purego.NewCallback(func(factory, item, data uintptr) {
		if w := current; w != nil {
			w.item(item, data == itemBind)
		}
	})
	onField = purego.NewCallback(func(instance, data uintptr) {
		if w := current; w != nil {
			w.fieldEvent(data)
		}
	})
	onFieldNotify = purego.NewCallback(func(instance, spec, data uintptr) {
		if w := current; w != nil {
			w.fieldEvent(data)
		}
	})
	onIdle = purego.NewCallback(func(data uintptr) uintptr {
		runPosted()
		return sourceRemove
	})
	onTimer = purego.NewCallback(func(data uintptr) uintptr {
		if w := current; w != nil {
			if run, ok := w.afterRuns[data]; ok {
				delete(w.afterRuns, data)
				delete(w.timers, data)
				run()
			}
		}
		return sourceRemove
	})
	onAnswered = purego.NewCallback(func(dialog, result, data uintptr) {
		var failure uintptr
		index := gtkAlertDialogChooseFinish(dialog, result, uintptr(unsafe.Pointer(&failure)))
		if failure != 0 {
			gErrorFree(failure)
			index = -1
		}
		gObjectUnref(dialog)
		if w := current; w != nil {
			if answer, ok := w.dialogs[data]; ok {
				delete(w.dialogs, data)
				answer(int(index))
			}
		}
	})
}

// Work finished on other goroutines comes back to the GTK thread through
// g_idle_add, which may be called from any thread.
var (
	postMu    sync.Mutex
	postQueue []func()
	postArmed bool
)

func post(run func()) {
	postMu.Lock()
	postQueue = append(postQueue, run)
	arm := !postArmed
	postArmed = true
	postMu.Unlock()
	if arm {
		gIdleAdd(onIdle, 0)
	}
}

func runPosted() {
	postMu.Lock()
	queue := postQueue
	postQueue, postArmed = nil, false
	postMu.Unlock()
	for _, run := range queue {
		run()
	}
}

// runner runs backend work on a goroutine and its result on the GTK
// thread.
func runner(work func() func()) {
	go func() {
		done := work()
		post(done)
	}()
}

// activate builds the window, or shows it again when the app is launched
// a second time.
func (w *window) activate() {
	if w.win != 0 {
		gtkWindowPresent(w.win)
		return
	}
	w.win = gtkApplicationWindowNew(w.gapp)
	gtkWindowSetTitle(w.win, w.app.Name)
	gtkWindowSetDefaultSize(w.win, 900, 640)
	connect(w.win, "close-request", onCloseAsked, 0)

	header := gtkHeaderBarNew()
	w.back = gtkButtonNewFromIconName(IconBack)
	label(w.back, "Back")
	gtkActionableSetActionName(w.back, "win.back")
	gtkHeaderBarPackStart(header, w.back)
	w.spinner = gtkSpinnerNew()
	gtkHeaderBarPackStart(header, w.spinner)
	w.actions = gtkBoxNew(orientationHorizontal, 6)
	gtkHeaderBarPackEnd(header, w.actions)
	gtkWindowSetTitlebar(w.win, header)

	w.backAction = gSimpleActionNew("back", 0)
	connect(w.backAction, "activate", onAction, actionBack)
	gActionMapAddAction(w.win, w.backAction)
	stringType := gVariantTypeNew("s")
	run := gSimpleActionNew("run", stringType)
	gVariantTypeFree(stringType)
	connect(run, "activate", onAction, actionRun)
	gActionMapAddAction(w.win, run)

	// Alt+Left goes back, as in other GNOME apps. The capture phase sees
	// it before a focused list or entry.
	shortcuts := gtkShortcutControllerNew()
	gtkEventControllerSetPropagationPhase(shortcuts, phaseCapture)
	gtkShortcutControllerAddShortcut(shortcuts, gtkShortcutNew(gtkShortcutTriggerParseString("<Alt>Left"), gtkNamedActionNew("win.back")))
	gtkWidgetAddController(w.win, shortcuts)

	body := gtkBoxNew(orientationHorizontal, 0)
	w.stack = gtkStackNew()
	gtkWidgetSetHexpand(w.stack, true)
	w.sidebar = gtkStackSidebarNew()
	gtkStackSidebarSetStack(w.sidebar, w.stack)
	gtkWidgetSetSizeRequest(w.sidebar, 200, -1)
	w.rule = gtkSeparatorNew(orientationVertical)
	gtkBoxAppend(body, w.sidebar)
	gtkBoxAppend(body, w.rule)
	gtkBoxAppend(body, w.stack)
	connect(w.stack, "notify::visible-child-name", onTabChanged, 0)

	outer := gtkBoxNew(orientationVertical, 0)
	gtkWidgetSetVexpand(body, true)
	gtkBoxAppend(outer, body)
	w.status = gtkLabelNew("")
	gtkLabelSetXalign(w.status, 0)
	gtkLabelSetWrap(w.status, true)
	gtkWidgetAddCSSClass(w.status, "dim-label")
	gtkWidgetAddCSSClass(w.status, "caption")
	margins(w.status, 6, 12)
	gtkBoxAppend(outer, w.status)
	gtkWindowSetChild(w.win, outer)

	w.content = gObjectRefSink(gtkBoxNew(orientationVertical, 12))
	w.pages = map[string]uintptr{}
	w.setTabs(nil, -1)

	w.Changed()
	gtkWindowPresent(w.win)
	w.controller.Start(w.dir)
}

// Changed draws the controller's current frame. It is the Surface method
// the controller calls after every change.
func (w *window) Changed() {
	if w.win == 0 {
		return
	}
	v := mapFrame(w.controller.Frame(false))
	gtkWindowSetTitle(w.win, v.Title)
	gtkWidgetSetVisible(w.back, v.Back)
	gSimpleActionSetEnabled(w.backAction, v.Back)
	gtkSpinnerSetSpinning(w.spinner, v.Busy)
	gtkWidgetSetVisible(w.spinner, v.Busy)
	gtkWidgetSetSensitive(w.sidebar, !v.TabsLocked)
	if !w.drawn || !reflect.DeepEqual(v.Buttons, w.shown.Buttons) || !reflect.DeepEqual(v.Menu, w.shown.Menu) {
		w.setActions(v.Buttons, v.Menu)
	}
	active := v.ActiveTab
	if w.wantTab >= 0 && v.Busy {
		active = w.wantTab
	} else {
		w.wantTab = -1
	}
	if !w.drawn || !reflect.DeepEqual(v.Tabs, w.shownTabs) {
		w.setTabs(v.Tabs, active)
	} else {
		w.showTab(active)
	}
	newScreen := !w.drawn || v.Content.Key != w.shown.Content.Key
	switch {
	case newScreen || !sameShape(v.Content, w.shown.Content):
		// Clear the focus first if it is in the old content, so GTK does
		// not pass it to the next focusable widget, such as a selectable
		// label, which would select all its text.
		focus := gtkWindowGetFocus(w.win)
		focusInside := focus != 0 && gtkWidgetIsAncestor(focus, w.content)
		field := w.focusedField()
		if focusInside {
			gtkWindowSetFocus(w.win, 0)
		}
		w.shown.Content = v.Content
		w.setContent(v.Content)
		// A new screen's list takes the focus on its first row, so the
		// arrow keys and Enter work at once. A new form focuses its first
		// empty text field; a form drawn again keeps the focused field. A
		// screen without either gives the focus to Back, when there is
		// one.
		switch {
		case w.form != nil && newScreen && w.focusForm(v.Content.Form.focusField()):
		case w.form != nil && focusInside && w.focusForm(field):
		case w.list != 0 && (newScreen || focusInside):
			gtkListViewScrollTo(w.list, 0, listScrollFocus, 0)
			gtkWidgetGrabFocus(w.list)
		case w.list == 0 && focusInside && v.Back:
			gtkWidgetGrabFocus(w.back)
		}
	case v.Content.Form != nil:
		// Only values, errors or the status changed: typing, a checkpoint
		// or a failed save. The widgets stay.
		w.updateForm(v.Content.Form)
	}
	gtkLabelSetText(w.status, v.Status)
	gtkWidgetSetVisible(w.status, v.Status != "")
	w.shown, w.drawn = v, true
}

// setActions fills the end of the header bar: buttons in screen order,
// then the More menu.
func (w *window) setActions(buttons, menu []button) {
	removeChildren(w.actions)
	for _, b := range buttons {
		var widget uintptr
		if b.Icon != "" {
			widget = gtkButtonNewFromIconName(b.Icon)
			label(widget, b.Label)
		} else {
			widget = gtkButtonNewWithLabel(b.Label)
		}
		if b.Suggested {
			gtkWidgetAddCSSClass(widget, "suggested-action")
		}
		gtkActionableSetActionName(widget, "win.run")
		gtkActionableSetActionTargetValue(widget, gVariantNewString(b.ID))
		gtkBoxAppend(w.actions, widget)
	}
	if len(menu) == 0 {
		return
	}
	model := gMenuNew()
	for _, item := range menu {
		entry := gMenuItemNew(item.Label, nil)
		gMenuItemSetActionValue(entry, "win.run", gVariantNewString(item.ID))
		gMenuAppendItem(model, entry)
		gObjectUnref(entry)
	}
	more := gtkMenuButtonNew()
	gtkMenuButtonSetIconName(more, IconMore)
	gtkMenuButtonSetMenuModel(more, model)
	gObjectUnref(model)
	label(more, "More")
	gtkBoxAppend(w.actions, more)
}

// noTab names the stack's one page when the screen has no tabs.
const noTab = "\x00screen"

// setTabs replaces the stack's pages, one a tab, and moves the content
// box into the active one.
func (w *window) setTabs(tabs []tab, active int) {
	w.switching = true
	defer func() { w.switching = false }()
	w.detachContent()
	for _, page := range w.pages {
		gtkStackRemove(w.stack, page)
	}
	w.pages = map[string]uintptr{}
	add := func(name, title string) {
		page := gtkBoxNew(orientationVertical, 0)
		gtkStackAddTitled(w.stack, page, name, title)
		w.pages[name] = page
	}
	if len(tabs) == 0 {
		add(noTab, "")
	}
	for _, t := range tabs {
		add(t.ID, t.Label)
	}
	w.shownTabs = tabs
	gtkWidgetSetVisible(w.sidebar, len(tabs) > 0)
	gtkWidgetSetVisible(w.rule, len(tabs) > 0)
	w.showTab(active)
}

// showTab shows tab index's page, or the first, with the content in it.
func (w *window) showTab(index int) {
	name := noTab
	switch {
	case index >= 0 && index < len(w.shownTabs):
		name = w.shownTabs[index].ID
	case len(w.shownTabs) > 0:
		name = w.shownTabs[0].ID
	}
	w.switching = true
	gtkStackSetVisibleChildName(w.stack, name)
	w.switching = false
	w.placeContent(name)
}

// placeContent moves the content box into page name.
func (w *window) placeContent(name string) {
	page := w.pages[name]
	if page == 0 || gtkWidgetGetFirstChild(page) == w.content {
		return
	}
	w.detachContent()
	gtkBoxAppend(page, w.content)
}

// detachContent takes the content box out of its page. The window holds
// its own reference to the box, so it lives on between pages.
func (w *window) detachContent() {
	for _, page := range w.pages {
		if gtkWidgetGetFirstChild(page) == w.content {
			gtkBoxRemove(page, w.content)
		}
	}
}

// tabChanged follows a click in the sidebar: the content moves to the
// new page at once and the controller opens the tab's route. If the
// controller does not change tabs, the next draw shows the old one again.
func (w *window) tabChanged() {
	if w.switching {
		return
	}
	name := gtkStackGetVisibleChildName(w.stack)
	for i, t := range w.shownTabs {
		if t.ID == name {
			w.placeContent(name)
			if i != w.shown.ActiveTab {
				w.wantTab = i
				w.controller.OpenTab(i)
				// A tab the controller does not open, or one waiting on a
				// question, shows the current tab again.
				if !w.controller.Busy() {
					post(w.Changed)
				}
			}
			return
		}
	}
}

// setContent rebuilds the content box for c.
func (w *window) setContent(c content) {
	removeChildren(w.content)
	w.list, w.form = 0, nil
	margins(w.content, 12, 12)
	if c.Notice != "" {
		notice := gtkLabelNew(c.Notice)
		gtkLabelSetWrap(notice, true)
		gtkLabelSetXalign(notice, 0)
		gtkWidgetAddCSSClass(notice, "dim-label")
		gtkBoxAppend(w.content, notice)
	}
	if c.Prompt != "" {
		gtkBoxAppend(w.content, wrapped(c.Prompt))
	}
	if c.List {
		if c.Header != "" {
			header := wrapped(c.Header)
			gtkWidgetAddCSSClass(header, "heading")
			gtkBoxAppend(w.content, header)
		}
		if len(c.Rows) == 0 {
			empty := gtkLabelNew(c.Empty)
			gtkLabelSetWrap(empty, true)
			gtkWidgetAddCSSClass(empty, "dim-label")
			gtkWidgetSetVexpand(empty, true)
			gtkWidgetSetValign(empty, alignCenter)
			gtkBoxAppend(w.content, empty)
		} else {
			w.list = w.newList(c.Rows)
			scroller := gtkScrolledWindowNew()
			gtkScrolledWindowSetPolicy(scroller, policyNever, policyAutomatic)
			gtkScrolledWindowSetChild(scroller, w.list)
			gtkWidgetSetVexpand(scroller, true)
			gtkWidgetAddCSSClass(scroller, "frame")
			gtkBoxAppend(w.content, scroller)
		}
		if c.Footer != "" {
			footer := wrapped(c.Footer)
			gtkWidgetAddCSSClass(footer, "dim-label")
			gtkBoxAppend(w.content, footer)
		}
	}
	if c.Text != "" {
		text := wrapped(c.Text)
		gtkLabelSetSelectable(text, true)
		gtkWidgetSetValign(text, alignStart)
		if !c.List && c.Form == nil {
			scroller := gtkScrolledWindowNew()
			gtkScrolledWindowSetPolicy(scroller, policyNever, policyAutomatic)
			gtkScrolledWindowSetChild(scroller, text)
			gtkWidgetSetVexpand(scroller, true)
			gtkBoxAppend(w.content, scroller)
		} else {
			gtkBoxAppend(w.content, text)
		}
	}
	if c.Form != nil {
		box := gtkBoxNew(orientationVertical, 12)
		w.buildForm(box, c.Form)
		scroller := gtkScrolledWindowNew()
		gtkScrolledWindowSetPolicy(scroller, policyNever, policyAutomatic)
		gtkScrolledWindowSetChild(scroller, box)
		gtkWidgetSetVexpand(scroller, true)
		gtkBoxAppend(w.content, scroller)
	}
}

// newList makes a GtkListView of rows: a title line and a dimmed detail
// line each.
func (w *window) newList(rows []row) uintptr {
	titles := gtkStringListNew(0)
	for _, r := range rows {
		gtkStringListAppend(titles, r.Title)
	}
	factory := gtkSignalListItemFactoryNew()
	connect(factory, "setup", onItem, itemSetup)
	connect(factory, "bind", onItem, itemBind)
	list := gtkListViewNew(gtkNoSelectionNew(titles), factory)
	gtkListViewSetSingleClickActivate(list, true)
	connect(list, "activate", onRowOpened, 0)
	return list
}

// item makes a row's widgets (setup) or fills them from the shown rows
// (bind).
func (w *window) item(item uintptr, bind bool) {
	if !bind {
		box := gtkBoxNew(orientationVertical, 2)
		margins(box, 6, 6)
		title := gtkLabelNew("")
		gtkLabelSetXalign(title, 0)
		gtkLabelSetEllipsize(title, ellipsizeEnd)
		detail := gtkLabelNew("")
		gtkLabelSetXalign(detail, 0)
		gtkLabelSetEllipsize(detail, ellipsizeEnd)
		gtkWidgetAddCSSClass(detail, "dim-label")
		gtkWidgetAddCSSClass(detail, "caption")
		gtkBoxAppend(box, title)
		gtkBoxAppend(box, detail)
		gtkListItemSetChild(item, box)
		return
	}
	index := int(gtkListItemGetPosition(item))
	rows := w.shown.Content.Rows
	if index >= len(rows) {
		return
	}
	r := rows[index]
	box := gtkListItemGetChild(item)
	title := gtkWidgetGetFirstChild(box)
	detail := gtkWidgetGetNextSibling(title)
	gtkLabelSetText(title, r.Title)
	gtkLabelSetText(detail, r.Detail)
	gtkWidgetSetVisible(detail, r.Detail != "")
	gtkWidgetSetSensitive(box, r.Enabled)
	gtkListItemSetActivatable(item, r.Enabled)
}

// goBack is the Back button and Alt+Left.
func (w *window) goBack() {
	if !w.shown.Back {
		return
	}
	if w.shown.BackCloses {
		w.controller.CloseSheet()
		return
	}
	w.controller.Back()
}

// Alert shows message in a dialog over the window.
func (w *window) Alert(message string) {
	w.choose(message, "", []string{"OK"}, 0, 0, nil)
}

// Ask shows the question asked before leaving unsaved changes.
func (w *window) Ask(prompt nativeframe.LeavePrompt, answer func(choice string)) {
	labels, choices := []string{prompt.KeepEditing}, []string{""}
	if prompt.KeepDraft != "" {
		labels, choices = append(labels, prompt.KeepDraft), append(choices, "keep")
	}
	labels, choices = append(labels, prompt.Discard), append(choices, "discard")
	w.choose(prompt.Title, prompt.Message, labels, 0, 0, func(index int) {
		if index < 0 || index >= len(choices) {
			index = 0
		}
		answer(choices[index])
	})
}

// Present shows a presentation's buttons in a dialog. The renderer does
// not offer presentations to the runtime yet, so a selection's options
// are not drawn.
func (w *window) Present(v nativeframe.PresentView, answer func(choice string, selected []string)) {
	var labels []string
	cancel := -1
	for i, b := range v.Buttons {
		labels = append(labels, b.Label)
		if b.ID == v.Cancel && v.Cancellable {
			cancel = i
		}
	}
	w.choose(v.Title, joinBlocks(v.Message, v.Warning), labels, cancel, v.Default, func(index int) {
		if index < 0 || index >= len(v.Buttons) {
			answer(v.Cancel, v.Picked)
			return
		}
		answer(v.Buttons[index].ID, v.Picked)
	})
}

// choose shows a modal GtkAlertDialog and calls answer with the chosen
// button's index, or -1 when it is dismissed.
func (w *window) choose(message, detail string, labels []string, cancel, preferred int, answer func(int)) {
	dialog := gtkAlertDialogNew(alertText(message))
	if detail != "" {
		gtkAlertDialogSetDetail(dialog, detail)
	}
	array, first := cStrings(labels)
	gtkAlertDialogSetButtons(dialog, first)
	runtime.KeepAlive(array)
	gtkAlertDialogSetCancelButton(dialog, int32(cancel))
	gtkAlertDialogSetDefaultButton(dialog, int32(preferred))
	w.nextDialog++
	if answer == nil {
		answer = func(int) {}
	}
	w.dialogs[w.nextDialog] = answer
	gtkAlertDialogChoose(dialog, w.win, 0, onAnswered, w.nextDialog)
}

// After runs run on the GTK thread after delay.
func (w *window) After(delay time.Duration, run func()) (cancel func()) {
	w.nextTimer++
	id := w.nextTimer
	w.afterRuns[id] = run
	w.timers[id] = gTimeoutAdd(uint32(max(0, delay.Milliseconds())), onTimer, id)
	return func() {
		if source, ok := w.timers[id]; ok {
			delete(w.timers, id)
			delete(w.afterRuns, id)
			gSourceRemove(source)
		}
	}
}

// label sets an icon button's tooltip and accessible name.
func label(widget uintptr, text string) {
	gtkWidgetSetTooltipText(widget, text)
	gtkAccessibleUpdateProperty(widget, accessibleLabel, text, -1)
}

func wrapped(text string) uintptr {
	l := gtkLabelNew(text)
	gtkLabelSetWrap(l, true)
	gtkLabelSetXalign(l, 0)
	return l
}

func margins(widget uintptr, vertical, horizontal int32) {
	gtkWidgetSetMarginTop(widget, vertical)
	gtkWidgetSetMarginBottom(widget, vertical)
	gtkWidgetSetMarginStart(widget, horizontal)
	gtkWidgetSetMarginEnd(widget, horizontal)
}

// removeChildren removes every child of a box.
func removeChildren(box uintptr) {
	for child := gtkWidgetGetFirstChild(box); child != 0; child = gtkWidgetGetFirstChild(box) {
		gtkBoxRemove(box, child)
	}
}
