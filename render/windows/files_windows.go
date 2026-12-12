package windows

import (
	"context"
	"encoding/binary"
	"runtime"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/hostfiles"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"golang.org/x/sys/windows"
)

var (
	_ nativeframe.FileSurface       = (*fileWindow)(nil)
	_ nativeframe.StreamFileSurface = (*fileWindow)(nil)
)

var (
	isFileWindow         = user32.NewProc("IsWindow")
	getActiveFileWindow  = user32.NewProc("GetActiveWindow")
	removeStreamSubclass = comctl32.NewProc("RemoveWindowSubclass")
	streamsByOwner       = map[uintptr]*streamTask{} // window thread only
)

type fileWindow struct {
	*window
	dataDir string
}

// File opens the chooser on the window thread, then transfers the selected
// document on a worker. The controller receives the outcome on its thread.
func (w *window) File(request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	path, status := w.pickFile(w.dialogOwner(), request)
	if status != nativeui.EffectCompleted {
		answer(nativeui.FileResult{Status: status})
		return
	}
	w.runner(func() func() {
		result := hostfiles.TransferDocument(path, request)
		return func() { answer(result) }
	})
}

func (w *window) pickFile(owner uintptr, request nativeui.FileRequest) (string, nativeui.EffectStatus) {
	choose := w.chooseFile
	if choose == nil {
		choose = hostfiles.Choose
	}
	return choose(owner, request)
}

// StreamFile holds the controller's file slot across the chooser and the
// cancellable copy. Both dialogs belong to the window that initiated it.
func (w *fileWindow) StreamFile(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	w.streamFile(w.dialogOwner(), id, "", request, answer)
}

// streamFile copies a selection from Open, Save As or a shell drop. A
// non-empty path comes from a drop and bypasses the chooser.
func (w *fileWindow) streamFile(owner uintptr, id, path string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	if path != "" && request.StreamPick == nil {
		answer(nativeui.FileResult{Status: nativeui.EffectFailed})
		return
	}
	releaseStreamFile(owner)
	if ok, _, _ := setWindowSubclass.Call(owner, streamOwnerCallback, 0, 0); ok == 0 {
		filebridge.Release(id)
		answer(nativeui.FileResult{Status: nativeui.EffectFailed})
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	task := &streamTask{id: id, ctx: ctx, cancel: cancel, commit: make(chan func()), done: make(chan struct{})}
	streamsByOwner[owner] = task

	status := nativeui.EffectCompleted
	var copyFile func() nativeui.EffectStatus
	var focus uintptr
	title := "Exporting file"
	if pick := request.MultiPick; pick != nil {
		focus = focused()
		choose := w.chooseFiles
		if choose == nil {
			choose = hostfiles.ChooseMultiple
		}
		var paths []string
		paths, status = choose(owner, request)
		title = "Importing files"
		copyFile = func() nativeui.EffectStatus {
			return hostfiles.TransferMultiImport(id, paths, w.dataDir, *pick)
		}
	} else if pick := request.FolderPick; pick != nil {
		focus = focused()
		choose := w.chooseFolder
		if choose == nil {
			choose = winhost.ChooseFolder
		}
		var folderPath string
		folderPath, status = choose(owner, request)
		title = "Importing folder"
		copyFile = func() nativeui.EffectStatus {
			return winhost.TransferFolderImport(id, folderPath, w.dataDir, *pick)
		}
	} else {
		if path == "" {
			path, status = w.pickFile(owner, request)
		}
		if request.StreamPick != nil {
			title = "Importing file"
		}
		copyFile = func() nativeui.EffectStatus {
			return hostfiles.TransferStream(id, path, w.dataDir, request.StreamPick, task.replace)
		}
	}
	dialogInterrupted := false
	if status == nativeui.EffectCompleted && ctx.Err() == nil && filebridge.Check(id) == nil {
		task.start = func() {
			go func() {
				defer close(task.done)
				task.status = copyFile()
			}()
		}
		task.show(owner, w.app.Name, title)
		if !task.dismiss {
			// A dialog that closes after Cancel still reports cancellation.
			dialogInterrupted = ctx.Err() == nil
			task.stop()
		}
		if task.start == nil {
			<-task.done
			status = task.status
		}
	}
	ownerReleased := streamsByOwner[owner] != task
	status = (hostfiles.StreamCompletion{
		Committed: task.committed, OwnerReleased: ownerReleased,
		Interrupted: dialogInterrupted, Cancelled: filebridge.Check(id) != nil,
	}).Status(status)
	if !ownerReleased {
		if focus != 0 && owner == w.dialogOwner() && focused() != focus {
			active, _, _ := getActiveFileWindow.Call()
			child, _, _ := isChild.Call(owner, focus)
			if active == owner && (child != 0 || focus == owner) && isVisible(focus) && isWindowEnabled(focus) {
				setFocus.Call(focus)
			}
		}
		if status != nativeui.EffectCompleted {
			releaseStreamFile(owner)
		}
	}
	if live, _, _ := isFileWindow.Call(w.hwnd); live != 0 && !w.closing {
		answer(nativeui.FileResult{Status: status})
	}
}

// releaseStreamFile runs when the dialog owner goes away, even if the
// chooser is still pumping messages or the result has not been delivered.
func releaseStreamFile(owner uintptr) {
	if task := streamsByOwner[owner]; task != nil {
		delete(streamsByOwner, owner)
		removeStreamSubclass.Call(owner, streamOwnerCallback, 0)
		task.cancel()
		filebridge.Release(task.id)
	}
}

var streamOwnerCallback uintptr

func init() {
	streamOwnerCallback = windows.NewCallback(func(hwnd, msg, wparam, lparam, _, _ uintptr) uintptr {
		if msg == wmDestroy {
			releaseStreamFile(hwnd)
		}
		result, _, _ := defSubclassProc.Call(hwnd, msg, wparam, lparam)
		return result
	})
}

type streamTask struct {
	id     string
	ctx    context.Context
	cancel context.CancelFunc
	commit chan func()
	done   chan struct{}
	status nativeui.EffectStatus // read after done closes

	start     func() // cleared when the dialog starts the worker
	hwnd      uintptr
	committed bool // window thread only
	dismiss   bool
}

func (task *streamTask) stop() {
	task.cancel()
	filebridge.Cancel(task.id)
	if task.hwnd != 0 {
		send(task.hwnd, tdmEnableButton, idCancel, 0)
	}
}

// cancelClicked keeps the dialog open until the worker finishes. A click
// after the final rename cannot cancel the export.
func (task *streamTask) cancelClicked() bool {
	if task.dismiss {
		return false
	}
	if !task.committed {
		task.stop()
	}
	return true
}

// replace hands only the final rename back to the window thread, where it
// is ordered against Cancel and the destruction of the owner.
func (task *streamTask) replace(rename func() error) error {
	var err error
	replaced := make(chan struct{})
	select {
	case task.commit <- func() {
		err = task.ctx.Err()
		if err == nil {
			err = rename()
			task.committed = err == nil
		}
		close(replaced)
	}:
		<-replaced
		return err
	case <-task.ctx.Done():
		return task.ctx.Err()
	}
}

const (
	tdfShowMarquee   = 0x0400 // TDF_SHOW_MARQUEE_PROGRESS_BAR
	tdfCallbackTimer = 0x0800
	tdcbfCancel      = 0x0008
	tdnButtonClicked = 2
	tdnTimer         = 4
	tdmClickButton   = 0x0400 + 102
	tdmStartMarquee  = 0x0400 + 107 // TDM_SET_PROGRESS_BAR_MARQUEE
)

func (task *streamTask) show(owner uintptr, app, title string) {
	appText, titleText := wide(app), wide(title)
	var pin runtime.Pinner
	pin.Pin(task)
	defer pin.Unpin()

	var config packed
	config.u32(0) // cbSize, set below
	config.ptr(owner)
	config.ptr(0) // hInstance
	config.u32(tdfShowMarquee | tdfCallbackTimer | tdfRelative | tdfSizeToContent)
	config.u32(tdcbfCancel)
	config.ptr(uintptr(unsafe.Pointer(appText)))
	config.ptr(0) // main icon
	config.ptr(uintptr(unsafe.Pointer(titleText)))
	config.ptr(0) // content
	config.u32(0) // custom buttons
	config.ptr(0)
	config.u32(0)
	config.u32(0) // radio buttons
	config.ptr(0)
	config.u32(0)
	for range 6 { // verification, expanded text and footer
		config.ptr(0)
	}
	config.ptr(streamTaskCallback)
	config.ptr(uintptr(unsafe.Pointer(task)))
	config.u32(0) // cxWidth
	binary.LittleEndian.PutUint32(config.b, uint32(len(config.b)))
	taskDialogIndirect.Call(uintptr(unsafe.Pointer(&config.b[0])), 0, 0, 0)
	task.hwnd = 0
	runtime.KeepAlive(appText)
	runtime.KeepAlive(titleText)
}

var streamTaskCallback = windows.NewCallback(func(hwnd, msg, _, _, data uintptr) uintptr {
	task := *(**streamTask)(unsafe.Pointer(&data))
	switch msg {
	case tdnCreated:
		task.hwnd = hwnd
		send(hwnd, tdmStartMarquee, 1, 0)
		start := task.start
		task.start = nil
		start()
	case tdnTimer:
		select {
		case <-task.done:
			task.dismiss = true
			// A cancelled copy may have disabled the button while cleaning up.
			send(hwnd, tdmEnableButton, idCancel, 1)
			send(hwnd, tdmClickButton, idCancel, 0)
		case commit := <-task.commit:
			commit()
		default:
		}
	case tdnButtonClicked:
		if task.cancelClicked() {
			return 1 // S_FALSE keeps the dialog open until the worker cleans up.
		}
	}
	return 0
})
