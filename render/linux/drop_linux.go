package linux

import (
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/ebitengine/purego"
)

const (
	gdkActionCopy = 1
	uriListMIME   = "text/uri-list"
)

type gSList struct {
	file uintptr
	next *gSList
}

var (
	onDropAccept, onFileDrop, onURIDrop uintptr
	onDropStream, onDropBytes           uintptr
	nextDropID                          atomic.Uintptr
)

func makeDropHandlers() {
	onDropAccept = purego.NewCallback(acceptFileDrop)
	onFileDrop = purego.NewCallback(receiveFileDrop)
	onURIDrop = purego.NewCallback(receiveURIDrop)
	onDropStream = purego.NewCallback(openDropStream)
	onDropBytes = purego.NewCallback(readDropBytes)
}

// GTK owns both controllers and their signals for the lifetime of the pane
// box. Use GtkDropTarget for native values and GtkDropTargetAsync for the
// wire format so the host can bound and cancel the read before GIO creates
// files, normalizes dot segments or discards the authority.
func (w *window) syncFileDrops() {
	if op := w.pendingDrop; op != nil {
		if target := dropTarget(w.frame, op.index == paneSheet); target == nil || *target != op.target {
			w.finishURIRead("")
		}
	}
	for _, p := range w.panes() {
		target := dropTarget(w.frame, p.index == paneSheet)
		if target == nil || (p.offered != nil && *target != *p.offered) {
			p.offered = nil
		}
		if target == nil || p.drop != 0 {
			continue
		}
		attach := func(controller, handler uintptr) {
			w.connect(controller, "accept", onDropAccept, uintptr(p.index))
			w.connect(controller, "drop", handler, uintptr(p.index))
			gtkWidgetAddController(p.box, controller)
		}
		p.drop = gtkDropTargetNew(gdkFileListGetType(), gdkActionCopy)
		attach(p.drop, onFileDrop)
		mime, first := cStrings([]string{uriListMIME})
		p.uriDrop = gtkDropTargetAsyncNew(gdkContentFormatsNew(first, 1), gdkActionCopy)
		runtime.KeepAlive(mime)
		attach(p.uriDrop, onURIDrop)
	}
}

func (w *window) dropPane(controller, index uintptr) (*pane, *nativeframe.FileDropTarget) {
	if w == nil || w.win == 0 || w.closing || w.reconciling || w.controller == nil || w.controller.Busy() ||
		w.pendingDrop != nil || w.files == nil || w.files.active != nil || w.files.closed.Load() || len(w.dialogs) != 0 || w.fileProgress != nil {
		return nil, nil
	}
	p := w.pane(index)
	if w.paneBlocked(p) || (p.drop != controller && p.uriDrop != controller) || !gtkWidgetGetMapped(p.box) || hasMappedPopover(w.top(), gtkPopoverGetType()) {
		return nil, nil
	}
	return p, dropTarget(w.frame, index == paneSheet)
}

// Check the source's actual types. The drop's formats also include types
// that GDK can synthesize by reading the entire URI stream.
func nativeFileList(drop uintptr) bool {
	drag := gdkDropGetDrag(drop)
	if drag == 0 {
		return false
	}
	formats := gdkContentProviderRefFormats(gdkDragGetContent(drag))
	defer gdkContentFormatsUnref(formats)
	return gdkContentFormatsContainGType(formats, gdkFileListGetType())
}

func acceptFileDrop(controller, drop, index uintptr) uintptr {
	p, target := signalWindow(controller).dropPane(controller, index)
	if target == nil || gdkDropGetActions(drop)&gdkActionCopy == 0 {
		return 0
	}
	if (controller == p.drop) != nativeFileList(drop) ||
		(controller == p.uriDrop && !gdkContentFormatsContainMimeType(gdkDropGetFormats(drop), uriListMIME)) {
		return 0
	}
	p.offered = target
	return 1
}

func (w *window) takeOffer(controller, index uintptr) *nativeframe.FileDropTarget {
	p, target := w.dropPane(controller, index)
	if target == nil || p.offered == nil || *target != *p.offered {
		return nil
	}
	p.offered = nil
	return target
}

func (w *window) deliverDrop(index uintptr, target nativeframe.FileDropTarget, path string) bool {
	owner, ok := w.activeFileOwner()
	if !ok || owner.sheet != (index == paneSheet) || path == "" {
		return false
	}
	w.remaskPane(w.pane(index))
	return w.files.dropFile(w.controller, target, fileDrop{owner: owner, path: path})
}

func receiveFileDrop(controller uintptr, value *gValue, x, y float64, index uintptr) uintptr {
	w := signalWindow(controller)
	target := w.takeOffer(controller, index)
	if target != nil && w.deliverDrop(index, *target, droppedPath(value)) {
		return 1
	}
	return 0
}

func droppedPath(value *gValue) string {
	if value == nil || value.gtype != gdkFileListGetType() {
		return ""
	}
	data := gValueGetBoxed(value)
	if data == nil {
		return ""
	}
	// The list nodes belong to the caller. The GFiles stay with the value.
	list := gdkFileListGetFiles(data)
	if list == nil {
		return ""
	}
	defer gSListFree(list)
	if list.next != nil || list.file == 0 || !gFileIsNative(list.file) {
		return ""
	}
	uri := gFileGetURI(list.file)
	if uri == nil {
		return ""
	}
	defer gFree(uri)
	for n := 0; n <= maxDropURIBytes; n++ {
		if *(*byte)(unsafe.Add(uri, n)) == 0 {
			return dropPath(string(unsafe.Slice((*byte)(uri), n)))
		}
	}
	return ""
}

// uriDrop holds a reference to the GdkDrop until exactly one finish. A
// late callback still consumes its result but cannot affect another window.
type uriDrop struct {
	id, controller, index, drop, cancellable uintptr
	target                                   nativeframe.FileDropTarget
	data                                     []byte
	stop                                     func()
}

func receiveURIDrop(controller, drop uintptr, x, y float64, index uintptr) uintptr {
	w := signalWindow(controller)
	target := w.takeOffer(controller, index)
	if target == nil {
		// This controller already accepted the drag. Finish it as rejected
		// so the source can end the drag even when the revision changed.
		gdkDropFinish(drop, 0)
		return 1
	}
	op := &uriDrop{
		id: nextDropID.Add(1), controller: controller, index: index, target: *target,
		drop: gObjectRef(drop), cancellable: gCancellableNew(),
	}
	w.pendingDrop = op
	op.stop = w.After(5*time.Second, func() { w.finishURIRead("") })
	mime, first := cStrings([]string{uriListMIME})
	gdkDropReadAsync(drop, first, 0, op.cancellable, onDropStream, op.id)
	runtime.KeepAlive(mime)
	return 1
}

func openDropStream(drop, result, id uintptr) {
	var mime uintptr
	stream := gdkDropReadFinish(drop, result, &mime, nil)
	if stream != 0 {
		defer gObjectUnref(stream)
	}
	w := findWindow(func(w *window) bool { return w.pendingDrop != nil && w.pendingDrop.id == id })
	if w == nil {
		return
	}
	if stream == 0 {
		w.finishURIRead("")
		return
	}
	w.pendingDrop.read(stream)
}

func (op *uriDrop) read(stream uintptr) {
	// Each async operation keeps the input stream alive through its callback.
	gInputStreamReadBytesAsync(stream, uintptr(maxDropURIBytes+1-len(op.data)), 0, op.cancellable, onDropBytes, op.id)
}

func readDropBytes(stream, result, id uintptr) {
	b := gInputStreamReadBytesFinish(stream, result, nil)
	if b != 0 {
		defer gBytesUnref(b)
	}
	w := findWindow(func(w *window) bool { return w.pendingDrop != nil && w.pendingDrop.id == id })
	if w == nil {
		return
	}
	if b == 0 {
		w.finishURIRead("")
		return
	}
	op := w.pendingDrop
	var n uintptr
	data := gBytesGetData(b, &n)
	switch {
	case n > uintptr(maxDropURIBytes-len(op.data)):
		w.finishURIRead("")
	case n == 0:
		w.finishURIRead(dropPath(string(op.data)))
	default:
		op.data = append(op.data, unsafe.Slice((*byte)(data), n)...)
		op.read(stream)
	}
}

func (w *window) finishURIRead(path string) {
	op := w.pendingDrop
	if op == nil {
		return
	}
	w.pendingDrop = nil
	op.stop()
	gCancellableCancel(op.cancellable)
	gObjectUnref(op.cancellable)
	var action uint32
	if path != "" {
		_, target := w.dropPane(op.controller, op.index)
		if target != nil && *target == op.target && w.deliverDrop(op.index, op.target, path) {
			action = gdkActionCopy
		}
	}
	gdkDropFinish(op.drop, action)
	gObjectUnref(op.drop)
}
