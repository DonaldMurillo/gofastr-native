package desktop

import (
	"fmt"
	"math"
	"runtime"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// view starts the app on the first call, runs posted work and describes
// the window.
func (w *screens) view() View {
	if !w.started && !w.secondary {
		w.started = true
		w.controller.Start(w.dir)
	}
	w.drain()
	return w.build()
}

// resized takes the window's new width and the focused control's key. It
// reports whether the layout changes, so the window builds the view again.
func (w *screens) resized(width int, focus string) bool {
	w.width = width
	if w.wideAt() == w.wide {
		return false
	}
	w.relaid, w.focused = true, focus
	return true
}

// viewportChanged takes the window's logical size, display scale and
// overlaid title-bar insets and passes them to the controller, which
// reports them to the runtime once the size holds still.
func (w *screens) viewportChanged(width, height int, scale float64, titlebar nativeui.TitlebarInsets) {
	if w.titlebar != titlebar {
		w.titlebar = titlebar
		select {
		case w.updates <- struct{}{}:
		default:
		}
	}
	w.controller.SetViewport(nativeui.Viewport{Width: float64(width), Height: float64(height), Scale: scale, DeviceClass: nativeui.DeviceClassDesktop, Titlebar: titlebar})
}

// visibilityChanged updates foreground visibility when the GPU window is
// minimized, hidden, or restored, and reports whether the view changed.
func (w *screens) visibilityChanged(visible bool) bool {
	wasSpeaking := w.controller.SpeakingText()
	w.controller.SetWindowVisible(visible)
	return wasSpeaking && !w.controller.SpeakingText()
}

func (w *screens) wideAt() bool { return w.width == 0 || w.width >= splitWidth }

func (w *screens) build() View {
	w.wide = w.wideAt()
	frame := w.controller.Frame(w.wide)
	if w.pdf != nil && !winhost.OwnsPDF(frame, w.pdf.pane, w.pdf.document) {
		w.clearPDF()
	}
	w.forgetTyped(frame)
	content := w.frameNode(frame)
	if sheet := frame.Sheet; sheet != nil {
		content = DialogLayer("sheet", w.sheetDialog(*sheet), content)
		content.dropFile = w.dropFile(sheet.Pane)
	}
	if p := w.presenting; p != nil {
		content = DialogLayer("present", w.presentDialog(p), content)
	}
	if w.controller.RecognizingText() {
		content = DialogLayer("ocr", Dialog{Title: "Recognizing text", Cancel: "Cancel", OnCancel: w.controller.CancelTextRecognition}, content)
	}
	if w.controller.SpeakingText() {
		content = DialogLayer("speech", Dialog{Title: "Speaking", Cancel: "Cancel", OnCancel: w.controller.CancelSpeech}, content)
	}
	if a := w.asking; a != nil {
		content = DialogLayer("ask", w.askDialog(a), content)
	}
	if len(w.alerts) > 0 {
		dismiss := func() {
			if len(w.alerts) > 0 {
				w.alerts = w.alerts[1:]
			}
		}
		content = DialogLayer("alert", Dialog{Title: w.app.Name, Content: VStack(4, textLines(w.alerts[0])...), Confirm: "OK", OnConfirm: dismiss, OnCancel: dismiss}, content)
	}
	title := frame.Title
	if title == "" {
		title = w.app.Name
	}
	focus := w.focusRequest(frame)
	if w.relaid {
		w.relaid = false
		if focus == "" {
			focus = w.refocus(frame, content)
		}
	}
	var tray screenNotificationArea
	if !w.secondary {
		tray = w.screenNotificationArea(frame)
	}
	return View{
		Title: title, Content: content, Focus: focus, Close: w.close, FullBleed: frameFullBleed(frame), resize: w.resized, viewport: w.viewportChanged, visibility: w.visibilityChanged, fileDrops: w.fileDrops,
		appMenu: w.screenAppMenu(frame), notificationArea: tray,
		teardown: func() error {
			if w.services.CancelPending != nil {
				w.services.CancelPending()
			}
			return w.controller.FinalizeKeepAwake()
		},
		shortcut: func(focus, dialog string, letter byte, shift bool) bool {
			return w.pressScreenShortcut(frame, focus, dialog, letter, shift)
		},
	}
}

func frameFullBleed(frame nativeframe.Frame) bool {
	if len(frame.Panes) == 0 {
		return false
	}
	p := frame.Panes[0]
	return p.Theme != nil && p.Theme.FullBleed
}

// refocus is where the focus goes when a resize changes the layout and
// takes away the focused control. In one screen at a time that is the
// shown screen's Back, which returns to the list the focus was in. Side
// by side, it is the list the item was picked from, since the detail
// shows no Back. A control that is still shown, such as a field being
// typed in, keeps the focus.
func (w *screens) refocus(frame nativeframe.Frame, content Node) string {
	if w.focused == "" || hasKey(content, w.focused) || len(frame.Panes) == 0 {
		return ""
	}
	var keys []string
	if w.wide {
		p := frame.Panes[0]
		key := paneKey(p)
		keys = append(keys, key+"-rows")
		if p.Table != nil {
			keys = append(keys, screenTableKey(p))
		}
		if p.List != nil {
			if p.List.Grid != nil {
				keys = append(keys, gridFocusKey(p))
			}
			chosen := 0
			if len(p.List.Chosen) > 0 {
				chosen = p.List.Chosen[0]
			}
			keys = append(keys, fmt.Sprintf("%s-pick-%d", key, chosen), key+"-search")
		}
	} else {
		keys = append(keys, paneKey(frame.Panes[len(frame.Panes)-1])+"-back")
	}
	for _, key := range keys {
		if hasKey(content, key) {
			return key
		}
	}
	return ""
}

// hasKey reports whether node or a node inside it has key.
func hasKey(node Node, key string) bool {
	if node.key == key {
		return true
	}
	for _, child := range node.children {
		if hasKey(child, key) {
			return true
		}
	}
	return false
}

// close lets the window close once every open form may be left: the
// person keeps or discards unsaved changes first, or keeps editing and
// the window stays open. A second request while the question is open
// waits for its answer.
func (w *screens) close(proceed func()) {
	if w.asking != nil || w.checkingClose {
		return
	}
	w.checkingClose = true
	w.controller.CloseWithCancel(func() {
		w.checkingClose = false
		proceed()
	}, func() {
		w.checkingClose = false
	})
}

// focusRequest is, once, the key of a newly shown form's empty title, so
// typing a new note starts in its title as it does in the Win32 window.
// Opening a saved note leaves the focus where it was, such as on the list
// the note was picked from.
func (w *screens) focusRequest(frame nativeframe.Frame) string {
	var p nativeframe.PaneView
	shown := &w.shown
	switch {
	case frame.Sheet != nil:
		p = frame.Sheet.Pane
		shown = &w.shownSheet
	case len(frame.Panes) > 0:
		w.shownSheet = ""
		p = frame.Panes[len(frame.Panes)-1]
	default:
		w.shown = ""
		return ""
	}
	key := p.Key
	if p.List != nil && p.List.Grid != nil {
		key = gridPrefix(p)
	}
	if key == *shown {
		return ""
	}
	*shown = key
	if p.List != nil && p.List.Grid != nil {
		return gridFocusKey(p)
	}
	if p.Form == nil {
		return ""
	}
	for _, field := range p.Form.Fields {
		if field.Title && field.Value == "" && !field.Disabled && field.Kind != "multiline" {
			return formFieldKey(p, field)
		}
	}
	return ""
}

// forgetTyped drops typed search text once its list shows results for it,
// or once the list is no longer on screen.
func (w *screens) forgetTyped(frame nativeframe.Frame) {
	shown := map[string]string{}
	panes := slices.Clone(frame.Panes)
	if frame.Sheet != nil {
		panes = append(panes, frame.Sheet.Pane)
	}
	for _, pane := range panes {
		if pane.List != nil && pane.List.Search != nil {
			shown[pane.List.Search.Route] = pane.List.Search.Value
		}
	}
	for route, text := range w.typed {
		if value, ok := shown[route]; !ok || value == text {
			delete(w.typed, route)
		}
	}
}

func (w *screens) frameNode(frame nativeframe.Frame) Node {
	leadingTop := len(frame.Tabs) == 0
	var body Node
	switch {
	case len(frame.Panes) >= 2:
		body = Split("panes", 36, w.paneNodeInWindow(frame.Panes[0], true, leadingTop), w.paneNodeInWindow(frame.Panes[1], false, false))
	case len(frame.Panes) == 1 && frame.Placeholder != "":
		placeholder := VStack(0, append(append([]Node{{}}, textLines(frame.Placeholder)...), Node{})...).Padding(24)
		body = Split("panes", 36, w.paneNodeInWindow(frame.Panes[0], true, leadingTop), Panel(placeholder))
	case len(frame.Panes) == 1:
		body = w.paneNodeInWindow(frame.Panes[0], false, leadingTop)
	}
	main := VStack(0, body, Status(frame.Status))
	content := main
	if len(frame.Tabs) > 0 {
		labels := make([]string, len(frame.Tabs))
		for i, tab := range frame.Tabs {
			labels[i] = tab.Label
		}
		leadingInset := 0
		if frameFullBleed(frame) && w.titlebar.Leading > 0 {
			leadingInset = int(math.Ceil(w.titlebar.Leading))
		}
		content = TabStrip("tabs", Tabs{Labels: labels, Selected: max(0, frame.ActiveTab), Change: w.controller.OpenTab, LeadingInset: leadingInset}, main)
	}
	if bar, ok := w.inlineAppMenuBar(w.screenAppMenu(frame)); ok {
		return VStack(0, bar, content)
	}
	return content
}

func (w *screens) showsInlineAppMenu() bool {
	if w.inlineAppMenu != nil {
		return *w.inlineAppMenu
	}
	return runtime.GOOS == "linux"
}

func (w *screens) inlineAppMenuBar(menu screenAppMenu) (Node, bool) {
	if !w.showsInlineAppMenu() || len(menu.pane.AppMenu) == 0 {
		return Node{}, false
	}
	enabled := menu.state.Allowed()
	paneKey := menu.pane.Key
	level := menu.pane.Level
	buttons := make([]Node, 0, len(menu.pane.AppMenu)+1)
	for i, group := range menu.pane.AppMenu {
		items := make([]MenuItem, 0, len(group.Entries))
		for _, entry := range group.Entries {
			actionID := entry.ActionID
			items = append(items, MenuItem{
				Label:    entry.Label,
				Disabled: !enabled,
				Action: func() {
					w.invokeInlineAppMenu(paneKey, level, actionID)
				},
			})
		}
		buttons = append(buttons, MenuButton(fmt.Sprintf("appmenu-%d", i), Menu{
			Label: group.Label,
			Items: items,
		}).Width(buttonWidth(group.Label)+18))
	}
	buttons = append(buttons, Node{})
	return HStack(4, buttons...).Height(34).Padding(2), true
}

func (w *screens) invokeInlineAppMenu(paneKey string, level int, actionID string) {
	frame := w.controller.Frame(w.wide)
	cur := w.screenAppMenu(frame)
	if !cur.state.Allowed() || cur.action == nil || cur.pane.Key != paneKey || cur.pane.Level != level || !appMenuHasAction(cur.pane.AppMenu, actionID) {
		return
	}
	cur.action(level, actionID)
}

// paneNode draws one screen of the window: a toolbar with Back, the
// heading and the actions, then the screen's content. In the narrow list
// pane of a split the actions go on a row of their own under the heading.
func (w *screens) paneNode(p nativeframe.PaneView, narrow bool) Node {
	return w.paneNodeInWindow(p, narrow, false)
}

func (w *screens) paneNodeInWindow(p nativeframe.PaneView, narrow, leadingTop bool) Node {
	key := paneKey(p)
	fullBleed := p.Theme != nil && p.Theme.FullBleed
	bar := []Node{}
	if fullBleed && leadingTop && w.titlebar.Leading > 0 {
		bar = append(bar, Node{}.Width(int(math.Ceil(w.titlebar.Leading))))
	}
	if p.CanGoBack {
		bar = append(bar, PushButton(key+"-back", Button{Label: "Back", Icon: IconBack, Press: w.controller.Back}).Width(iconButtonWidth))
	}
	bar = append(bar, Heading(p.Heading))
	rows := []Node{}
	if actions := w.actionNodes(p); narrow && len(actions) > 0 {
		rows = append(rows, HStack(8, bar...).Height(44), HStack(8, append(actions, Node{})...).Height(34))
	} else {
		rows = append(rows, HStack(8, append(bar, actions...)...).Height(44))
	}
	body := w.bodyNodes(p, false, narrow)
	if scrolls(p) {
		// The toolbar stays put while a form or a list of check boxes
		// scrolls under it.
		scrollKey := key + "-scroll:" + bodyKey(p)
		if p.List != nil && p.List.Grid != nil {
			scrollKey = gridPrefix(p) + "scroll"
		}
		body = []Node{Scroll(scrollKey, VStack(8, body...))}
	}
	pane := VStack(8, append(rows, body...)...).Padding(12)
	if fullBleed {
		// A full-bleed screen fills the pane edge to edge, with a toolbar
		// only when it has Back or actions to offer.
		if !p.CanGoBack && len(w.actionNodes(p)) == 0 {
			rows = nil
		}
		pane = VStack(0, append(rows, body...)...)
	}
	pane.dropFile = w.dropFile(p)
	return pane
}

// viewNode shows a screen's composable view. Its actions and button
// destinations go to the controller for the screen's level; components
// with a shared media renderer are mounted in the slots that name them.
func (w *screens) viewNode(p nativeframe.PaneView, sheet bool) Node {
	level := p.Level
	content := viewContent{root: p.View, theme: p.Theme, label: p.Heading,
		dispatch: func(action string, values map[string]string) { w.controller.ViewAction(level, action, values) },
		navigate: func(destination string) { w.controller.ViewNavigate(level, destination) },
	}
	groups := map[string]nativeframe.MediaView{}
	for _, group := range p.Media {
		groups[group.Key] = group
	}
	var slots []Node
	for _, id := range viewSlotIDs(p.View) {
		group, ok := groups["component/"+id]
		if _, mounted := content.slots[id]; !ok || mounted {
			continue
		}
		if nodes := w.mediaGroupNodes(p, group); len(nodes) > 0 {
			if content.slots == nil {
				content.slots = map[string]int{}
			}
			content.slots[id] = len(slots)
			slots = append(slots, viewSlotNode(nodes))
		}
	}
	node := viewHostNode(paneKey(p)+"-view:"+p.Key, content, slots...)
	if sheet {
		// A dialog sizes to its content; the view scrolls inside this.
		node = node.Height(360)
	}
	return node
}

func (w *screens) dropFile(pane nativeframe.PaneView) func(string) {
	if pane.FileDrop == nil {
		return nil
	}
	target := *pane.FileDrop
	return func(path string) {
		if w.presenting != nil || w.asking != nil || len(w.alerts) != 0 {
			return
		}
		w.controller.DropFile(target, func(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
			w.fileTransfer = id
			if path == "" || request.StreamPick == nil {
				answer(nativeui.FileResult{Status: nativeui.EffectFailed})
				return
			}
			w.streamSelectedFile(id, path, request, answer)
		})
	}
}

// scrolls reports whether a screen's content goes in a scroll area: a
// form, media without a list, or a list drawn as check boxes.
// A list with single selection is a table, which scrolls its own rows.
func scrolls(p nativeframe.PaneView) bool {
	return p.Form != nil || (p.List != nil && (p.List.Multiple || p.List.Grid != nil || p.List.Key != "")) || (p.List == nil && p.Table == nil && len(p.Media) > 0)
}

func bodyKey(p nativeframe.PaneView) string {
	if p.List != nil && p.List.Key != "" {
		return p.List.Key
	}
	return p.Key
}
