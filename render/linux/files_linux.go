package linux

import (
	"sync/atomic"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// GTK can dispatch a callback after its window's application loop has stopped.
var nextFileDialog atomic.Uintptr

// gtkFileDialogPending tracks one in-flight GtkFileDialog async operation.
type gtkFileDialogPending struct {
	owner       *window
	id          uintptr
	cancellable uintptr
	parent      uintptr
	done        func(path string, status nativeui.EffectStatus)
	doneMulti   func(paths []string, status nativeui.EffectStatus)
}

func (p *gtkFileDialogPending) Cancel() {
	cancellable := p.cancellable
	if cancellable == 0 {
		return
	}
	delete(p.owner.fileDialogs, p.id)
	p.cancellable = 0
	gCancellableCancel(cancellable)
	gObjectUnref(cancellable)
}

// gtkNativeDialogPending tracks one in-flight GtkFileChooserNative fallback.
type gtkNativeDialogPending struct {
	owner     *window
	id        uintptr
	native    uintptr
	handlerID uint64
	parent    uintptr
	multiple  bool
	done      func(path string, status nativeui.EffectStatus)
	doneMulti func(paths []string, status nativeui.EffectStatus)
	cancelled bool
}

func (p *gtkNativeDialogPending) Cancel() {
	if p.cancelled {
		return
	}
	p.cancelled = true
	if w := p.owner; w != nil {
		delete(w.nativeDialogs, p.id)
	}
	if p.native != 0 {
		if p.handlerID != 0 {
			gSignalHandlerDisconnect(p.native, p.handlerID)
			p.handlerID = 0
		}
		gtkNativeDialogHide(p.native)
		gtkNativeDialogDestroy(p.native)
		gObjectUnref(p.native)
		p.native = 0
	}
}

// gtkFileProgress is the modal progress window shown during a streamed copy.
type gtkFileProgress struct {
	owner                            *window
	win, label, cancelButton, parent uintptr
	onCancel                         func()
	closed                           bool
}

func (p *gtkFileProgress) Stopping() {
	if p.closed {
		return
	}
	if p.cancelButton != 0 {
		gtkWidgetSetSensitive(p.cancelButton, false)
	}
	if p.label != 0 {
		gtkLabelSetText(p.label, "Cancelling…")
	}
}

func (p *gtkFileProgress) Close() {
	if p.closed {
		return
	}
	p.closed = true
	if w := p.owner; w != nil && w.fileProgress == p {
		w.fileProgress = nil
	}
	if p.win != 0 {
		gtkWindowDestroy(p.win)
		p.win = 0
	}
	if w := p.owner; w != nil && !w.closing && p.parent != 0 && w.top() == p.parent {
		gtkWindowPresent(p.parent)
	}
}

func (w *window) newGTKFileHost() fileHost {
	return fileHost{
		dir:             w.dir,
		activeOwner:     w.activeFileOwner,
		openDialog:      w.openFileDialog,
		openMultiDialog: w.openFileDialogMultiple,
		showProgress:    w.showFileProgress,
		post:            post,
	}
}

func (w *window) activeFileOwner() (fileOwner, bool) {
	if w.closing || w.win == 0 || w.present != nil || len(w.dialogs) != 0 {
		return fileOwner{}, false
	}
	if w.sheet != nil {
		if w.sheet.win == 0 || !gtkWidgetGetVisible(w.sheet.win) {
			return fileOwner{}, false
		}
		return fileOwner{sheet: true, id: w.sheet.id}, true
	}
	if !gtkWidgetGetVisible(w.win) {
		return fileOwner{}, false
	}
	return fileOwner{sheet: false, id: 1}, true
}

func (w *window) ownerWindow(owner fileOwner) uintptr {
	if w.closing {
		return 0
	}
	if owner.sheet {
		if w.sheet != nil && w.sheet.id == owner.id && w.sheet.win != 0 && gtkWidgetGetVisible(w.sheet.win) {
			return w.sheet.win
		}
		return 0
	}
	if owner.id == 1 && w.win != 0 && gtkWidgetGetVisible(w.win) {
		return w.win
	}
	return 0
}

func (w *window) openFileDialog(owner fileOwner, spec fileDialogSpec, done func(path string, status nativeui.EffectStatus)) fileDialogHandle {
	parent := w.ownerWindow(owner)
	if parent == 0 {
		post(func() { done("", nativeui.EffectCancelled) })
		return nil
	}
	if spec.Kind == fileDialogSelectFolder {
		if gtkFileDialogFolderAvailable {
			return w.openGTKFileDialog(parent, spec, done)
		}
		if gtkFileChooserAvailable {
			return w.openGTKFileChooserNative(parent, spec, done, nil)
		}
		post(func() { done("", nativeui.EffectUnsupported) })
		return nil
	}
	if gtkFileDialogAvailable {
		return w.openGTKFileDialog(parent, spec, done)
	}
	if gtkFileChooserAvailable {
		return w.openGTKFileChooserNative(parent, spec, done, nil)
	}
	post(func() { done("", nativeui.EffectUnsupported) })
	return nil
}

func (w *window) openFileDialogMultiple(owner fileOwner, spec fileDialogSpec, done func(paths []string, status nativeui.EffectStatus)) fileDialogHandle {
	parent := w.ownerWindow(owner)
	if parent == 0 {
		post(func() { done(nil, nativeui.EffectCancelled) })
		return nil
	}
	if gtkFileDialogMultiAvailable {
		return w.openGTKFileDialogMultiple(parent, spec, done)
	}
	if gtkFileChooserAvailable && gtkFileChooserGetFiles != nil {
		return w.openGTKFileChooserNative(parent, spec, nil, done)
	}
	post(func() { done(nil, nativeui.EffectUnsupported) })
	return nil
}

func configureGTKFileDialog(spec fileDialogSpec) uintptr {
	dialog := gtkFileDialogNew()
	gtkFileDialogSetModal(dialog, true)
	if spec.Title != "" {
		gtkFileDialogSetTitle(dialog, spec.Title)
	}
	if spec.Kind == fileDialogSave && spec.SuggestedName != "" {
		gtkFileDialogSetInitialName(dialog, spec.SuggestedName)
	}
	if spec.Filter != nil && spec.Kind != fileDialogSelectFolder {
		store := gListStoreNew(gtkFileFilterGetType())
		filter := makeGTKFileFilter(spec.Filter)
		gListStoreAppend(store, filter)
		if spec.AllowAll {
			all := makeGTKAllFilesFilter()
			gListStoreAppend(store, all)
			gObjectUnref(all)
		}
		gtkFileDialogSetFilters(dialog, store)
		gtkFileDialogSetDefaultFilter(dialog, filter)
		gObjectUnref(filter)
		gObjectUnref(store)
	}
	return dialog
}

func (w *window) openGTKFileDialog(parent uintptr, spec fileDialogSpec, done func(path string, status nativeui.EffectStatus)) fileDialogHandle {
	dialog := configureGTKFileDialog(spec)
	cancellable := gCancellableNew()
	id := nextFileDialog.Add(1)
	pending := &gtkFileDialogPending{
		owner:       w,
		id:          id,
		cancellable: cancellable,
		parent:      parent,
		done:        done,
	}
	w.fileDialogs[id] = pending
	switch spec.Kind {
	case fileDialogSave:
		gtkFileDialogSave(dialog, parent, cancellable, onFileSaved, id)
	case fileDialogSelectFolder:
		gtkFileDialogSelectFolder(dialog, parent, cancellable, onFolderSelected, id)
	default:
		gtkFileDialogOpen(dialog, parent, cancellable, onFileOpened, id)
	}
	// GTK's GTask holds its own references to the dialog and cancellable.
	gObjectUnref(dialog)
	return pending
}

func (w *window) openGTKFileDialogMultiple(parent uintptr, spec fileDialogSpec, done func(paths []string, status nativeui.EffectStatus)) fileDialogHandle {
	dialog := configureGTKFileDialog(spec)
	cancellable := gCancellableNew()
	id := nextFileDialog.Add(1)
	pending := &gtkFileDialogPending{
		owner:       w,
		id:          id,
		cancellable: cancellable,
		parent:      parent,
		doneMulti:   done,
	}
	w.fileDialogs[id] = pending
	gtkFileDialogOpenMultiple(dialog, parent, cancellable, onFilesOpened, id)
	gObjectUnref(dialog)
	return pending
}

func fileDialogErrorStatus(failure uintptr) nativeui.EffectStatus {
	if failure == 0 {
		return nativeui.EffectCancelled
	}
	defer gErrorFree(failure)
	ioDomain := gIOErrorQuark()
	if gErrorMatches(failure, ioDomain, gIOErrorCancelled) {
		return nativeui.EffectCancelled
	}
	if gtkDialogErrorQuark != nil {
		dialogDomain := gtkDialogErrorQuark()
		if gErrorMatches(failure, dialogDomain, gtkDialogErrorDismissed) ||
			gErrorMatches(failure, dialogDomain, gtkDialogErrorCancelled) {
			return nativeui.EffectCancelled
		}
	}
	return nativeui.EffectFailed
}

func extractGFilePaths(list uintptr) ([]string, nativeui.EffectStatus) {
	if list == 0 {
		return nil, nativeui.EffectFailed
	}
	defer gObjectUnref(list)
	n := gListModelGetNItems(list)
	if n == 0 || n > 1024 {
		return nil, nativeui.EffectFailed
	}
	paths := make([]string, 0, n)
	for i := range n {
		gFile := gListModelGetItem(list, i)
		if gFile == 0 {
			return nil, nativeui.EffectFailed
		}
		p := takeString(gFileGetPath(gFile))
		gObjectUnref(gFile)
		if p == "" {
			return nil, nativeui.EffectFailed
		}
		paths = append(paths, p)
	}
	return paths, nativeui.EffectCompleted
}

func finishGTKFileDialog(dialog, result, id uintptr, finish func(dialog, result, err uintptr) uintptr) {
	var failure uintptr
	gFile := finish(dialog, result, uintptr(unsafe.Pointer(&failure)))

	var path string
	status := nativeui.EffectCancelled
	if gFile != 0 {
		path = takeString(gFileGetPath(gFile))
		gObjectUnref(gFile)
		if path != "" {
			status = nativeui.EffectCompleted
		} else {
			status = nativeui.EffectFailed
		}
	} else if failure != 0 {
		status = fileDialogErrorStatus(failure)
	}
	w := findWindow(func(w *window) bool { return w.fileDialogs[id] != nil })
	if w == nil {
		return
	}
	pending := w.fileDialogs[id]
	if pending == nil {
		return
	}
	delete(w.fileDialogs, id)
	gObjectUnref(pending.cancellable)
	pending.cancellable = 0
	if !w.closing && pending.parent != 0 && w.top() == pending.parent {
		gtkWindowPresent(pending.parent)
	}
	if pending.done != nil {
		pending.done(path, status)
	}
}

func finishGTKFileDialogMultiple(dialog, result, id uintptr) {
	var failure uintptr
	list := gtkFileDialogOpenMultipleFinish(dialog, result, uintptr(unsafe.Pointer(&failure)))

	var paths []string
	status := nativeui.EffectCancelled
	if list != 0 {
		paths, status = extractGFilePaths(list)
	} else if failure != 0 {
		status = fileDialogErrorStatus(failure)
	}
	w := findWindow(func(w *window) bool { return w.fileDialogs[id] != nil })
	if w == nil {
		return
	}
	pending := w.fileDialogs[id]
	if pending == nil {
		return
	}
	delete(w.fileDialogs, id)
	gObjectUnref(pending.cancellable)
	pending.cancellable = 0
	if !w.closing && pending.parent != 0 && w.top() == pending.parent {
		gtkWindowPresent(pending.parent)
	}
	if pending.doneMulti != nil {
		pending.doneMulti(paths, status)
	}
}

func (w *window) openGTKFileChooserNative(
	parent uintptr,
	spec fileDialogSpec,
	done func(path string, status nativeui.EffectStatus),
	doneMulti func(paths []string, status nativeui.EffectStatus),
) fileDialogHandle {
	action := int32(gtkFileChooserOpen)
	switch spec.Kind {
	case fileDialogSave:
		action = gtkFileChooserSave
	case fileDialogSelectFolder:
		action = gtkFileChooserSelectFolder
	}
	native := gtkFileChooserNativeNew(spec.Title, parent, action, nil, nil)
	gtkNativeDialogSetModal(native, true)
	switch spec.Kind {
	case fileDialogOpen:
		gtkFileChooserSetMultiple(native, false)
	case fileDialogOpenMultiple:
		gtkFileChooserSetMultiple(native, true)
	case fileDialogSave:
		if spec.SuggestedName != "" {
			gtkFileChooserSetCurrentName(native, spec.SuggestedName)
		}
	}
	if spec.Filter != nil && spec.Kind != fileDialogSelectFolder {
		filter := makeGTKFileFilter(spec.Filter)
		gtkFileChooserAddFilter(native, filter)
		gtkFileChooserSetFilter(native, filter)
		gObjectUnref(filter)
		if spec.AllowAll {
			all := makeGTKAllFilesFilter()
			gtkFileChooserAddFilter(native, all)
			gObjectUnref(all)
		}
	}

	id := nextFileDialog.Add(1)
	pending := &gtkNativeDialogPending{
		owner:     w,
		id:        id,
		native:    native,
		parent:    parent,
		multiple:  spec.Kind == fileDialogOpenMultiple,
		done:      done,
		doneMulti: doneMulti,
	}
	w.nativeDialogs[id] = pending
	pending.handlerID = w.connect(native, "response", onFileResponse, id)
	gtkNativeDialogShow(native)
	return pending
}

func (w *window) finishGTKFileChooserNative(native uintptr, response int32, data uintptr) {
	pending := w.nativeDialogs[data]
	if pending == nil {
		return
	}
	delete(w.nativeDialogs, data)

	var path string
	var paths []string
	status := nativeui.EffectCancelled
	if response == gtkResponseAccept {
		if pending.multiple {
			if gtkFileChooserGetFiles != nil {
				paths, status = extractGFilePaths(gtkFileChooserGetFiles(native))
			} else {
				status = nativeui.EffectUnsupported
			}
		} else if gFile := gtkFileChooserGetFile(native); gFile != 0 {
			path = takeString(gFileGetPath(gFile))
			gObjectUnref(gFile)
			if path != "" {
				status = nativeui.EffectCompleted
			} else {
				status = nativeui.EffectFailed
			}
		} else {
			status = nativeui.EffectFailed
		}
	}
	gObjectUnref(native)
	pending.native = 0
	if !w.closing && pending.parent != 0 && w.top() == pending.parent {
		gtkWindowPresent(pending.parent)
	}
	if !pending.cancelled {
		if pending.multiple && pending.doneMulti != nil {
			pending.doneMulti(paths, status)
		} else if !pending.multiple && pending.done != nil {
			pending.done(path, status)
		}
	}
}

func makeGTKFileFilter(spec *fileFilterSpec) uintptr {
	filter := gtkFileFilterNew()
	if spec.Name != "" {
		gtkFileFilterSetName(filter, spec.Name)
	}
	if gtkFileFilterAddSuffix != nil {
		for _, suffix := range spec.Suffixes {
			gtkFileFilterAddSuffix(filter, suffix)
		}
	} else {
		for _, pattern := range spec.Patterns {
			gtkFileFilterAddPattern(filter, pattern)
		}
	}
	return filter
}

func makeGTKAllFilesFilter() uintptr {
	filter := gtkFileFilterNew()
	gtkFileFilterSetName(filter, "All files")
	gtkFileFilterAddPattern(filter, "*")
	return filter
}

func (w *window) showFileProgress(owner fileOwner, title string, onCancel func()) fileProgressHandle {
	parent := w.ownerWindow(owner)
	if parent == 0 {
		return nil
	}
	win := newDialogWindow("alert-dialog")
	if win == 0 {
		return nil
	}
	gtkWindowSetModal(win, true)
	gtkWindowSetTransientFor(win, parent)
	gtkWindowSetDestroyWithParent(win, true)
	gtkWindowSetResizable(win, false)
	gtkWindowSetDeletable(win, true)
	gtkAccessibleUpdateFlag(win, accessibleModal, 1, -1)
	gtkWindowSetDefaultSize(win, 360, -1)
	gtkWindowSetTitle(win, title)
	header := gtkHeaderBarNew()
	gtkHeaderBarSetShowTitleButtons(header, true)
	gtkWindowSetTitlebar(win, header)
	w.connect(win, "close-request", onDialogClose, closeFileProgress)
	escape := gtkShortcutControllerNew()
	addShortcut(escape, "Escape", shortcutFileCancel)
	gtkWidgetAddController(win, escape)

	row := gtkBoxNew(orientationHorizontal, 12)
	margins(row, 18, 18)
	spinner := gtkSpinnerNew()
	gtkSpinnerSetSpinning(spinner, true)
	gtkBoxAppend(row, spinner)
	text := gtkLabelNew(title)
	gtkLabelSetXalign(text, 0)
	gtkWidgetSetHexpand(text, true)
	gtkBoxAppend(row, text)
	cancelButton := gtkButtonNewWithLabel("Cancel")
	w.connect(cancelButton, "clicked", onClicked, clickFileCancel)
	gtkBoxAppend(row, cancelButton)
	gtkWindowSetChild(win, row)

	progress := &gtkFileProgress{
		owner:        w,
		win:          win,
		label:        text,
		cancelButton: cancelButton,
		parent:       parent,
		onCancel:     onCancel,
	}
	w.fileProgress = progress
	gtkWidgetGrabFocus(cancelButton)
	gtkWindowPresent(win)
	return progress
}
