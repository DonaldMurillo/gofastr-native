package windows

import (
	"image"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

var getActiveWindow = user32.NewProc("GetActiveWindow")

func (w *window) syncFileDrops() {
	accept := w.files != nil && dropPaneIndex(w.frame) >= 0
	if accept != w.acceptingDrops {
		winhost.AcceptShellDrops(w.hwnd, accept)
		w.acceptingDrops = accept
	}
}

func (w *window) canReceiveDrop() bool {
	if windowsByHandle[w.hwnd] != w || w.closing || w.reconciling || w.menuTracking || w.menuPrompt || w.sheet != nil ||
		!isVisible(w.hwnd) || !isWindowEnabled(w.hwnd) {
		return false
	}
	if w.owner != nil {
		return !w.owner.closing && w.owner.sheet == w
	}
	minimized, _, _ := isIconic.Call(w.hwnd)
	return minimized == 0
}

func (w *window) dropPane() *pane {
	if w == nil || !w.acceptingDrops || !w.canReceiveDrop() {
		return nil
	}
	if i := dropPaneIndex(w.frame); i >= 0 && w.panes[i].shown {
		return w.panes[i]
	}
	return nil
}

func (w *window) receiveFileDrop(drop winhost.ShellDrop) {
	defer drop.Close()
	p := w.dropPane()
	if p == nil || drop == 0 {
		return
	}
	var bounds image.Rectangle
	if w.owner != nil {
		bounds = dropBounds(clientRect(w.hwnd))
	}
	at, client := drop.ClientPoint()
	if !dropPointInPane(at, client, w.owner != nil, dropBounds(p.bounds), bounds) {
		return
	}
	path := drop.SinglePath()
	if path == "" {
		return
	}
	target := *p.view.FileDrop
	w.files.post(func() { w.importDroppedFile(target, path) })
}

func dropBounds(bounds rect) image.Rectangle {
	return image.Rectangle{Min: image.Pt(int(bounds.Left), int(bounds.Top)), Max: image.Pt(int(bounds.Right), int(bounds.Bottom))}
}

func (w *window) importDroppedFile(target nativeframe.FileDropTarget, path string) {
	p := w.dropPane()
	if p == nil || !matchesDropTarget(p.view, target) {
		return
	}
	// Read controls that can change without sending an edit notification.
	// Only refresh the revision of the pane that received the drop.
	key := p.view.Key
	w.readPaneFields(p, true)
	p = w.dropPane()
	if p == nil || p.view.Key != key {
		return
	}
	w.controller.DropFile(*p.view.FileDrop, func(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
		if !w.canReceiveDrop() {
			answer(nativeui.FileResult{Status: nativeui.EffectCancelled})
			return
		}
		focus := focused()
		w.files.streamFile(w.hwnd, id, path, request, func(result nativeui.FileResult) {
			// The copy dialog can return focus to the top-level window.
			// Restore the editor only while this owner is still active.
			active, _, _ := getActiveWindow.Call()
			if active == w.hwnd && w.canReceiveDrop() && isVisible(focus) && isWindowEnabled(focus) {
				if child, _, _ := isChild.Call(w.hwnd, focus); child != 0 {
					setFocus.Call(focus)
				}
			}
			answer(result)
		})
	})
}
