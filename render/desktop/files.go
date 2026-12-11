package desktop

import (
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/hostfiles"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// fileDialog returns a path selected by the person using the window.
// The path stays in the host.
type fileDialog func(nativeui.FileRequest) (string, nativeui.EffectStatus)

// File implements nativeframe.FileSurface. The chooser runs on the window
// thread and disk I/O runs off it.
func (w *screens) File(request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	path, status := w.fileDialog(request)
	if status != nativeui.EffectCompleted {
		answer(nativeui.FileResult{Status: status})
		return
	}
	w.run(func() func() {
		outcome := hostfiles.TransferDocument(path, request)
		return func() { answer(outcome) }
	})
}

// StreamFile uses the same chooser and copies the selected file or folder on a worker.
func (w *screens) StreamFile(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	w.fileTransfer = id
	if request.FolderPick != nil {
		w.streamSelectedFolder(id, request, answer)
		return
	}
	path, status := w.fileDialog(request)
	if status != nativeui.EffectCompleted {
		filebridge.Release(id)
		answer(nativeui.FileResult{Status: status})
		return
	}
	w.streamSelectedFile(id, path, request, answer)
}

func (w *screens) streamSelectedFolder(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	if w.fileDialog == nil {
		filebridge.Release(id)
		answer(nativeui.FileResult{Status: nativeui.EffectUnsupported})
		return
	}
	path, status := w.fileDialog(request)
	if filebridge.Check(id) != nil {
		filebridge.Release(id)
		answer(nativeui.FileResult{Status: nativeui.EffectCancelled})
		return
	}
	if status != nativeui.EffectCompleted {
		filebridge.Release(id)
		answer(nativeui.FileResult{Status: status})
		return
	}
	pick := *request.FolderPick
	w.Present(nativeframe.PresentView{Title: "Importing folder", Default: -1, Cancellable: true, Cancel: "cancel",
		Buttons: []nativeframe.ChoiceView{{ID: "cancel", Label: "Cancel"}}}, func(string, []string) { filebridge.Cancel(id) })
	dialog := w.presenting
	w.fileWorkers.Add(1)
	w.run(func() func() {
		defer w.fileWorkers.Done()
		status := winhost.TransferFolderImport(id, path, w.dir, pick)
		return func() {
			if w.presenting == dialog {
				w.presenting = nil
			}
			if status == nativeui.EffectCompleted && filebridge.Check(id) != nil {
				status = nativeui.EffectCancelled
			}
			if status != nativeui.EffectCompleted {
				filebridge.Release(id)
			}
			answer(nativeui.FileResult{Status: status})
		}
	})
}

func (w *screens) streamSelectedFile(id, path string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	title := "Exporting file"
	if request.StreamPick != nil {
		title = "Importing file"
	}
	w.Present(nativeframe.PresentView{Title: title, Default: -1, Cancellable: true, Cancel: "cancel",
		Buttons: []nativeframe.ChoiceView{{ID: "cancel", Label: "Cancel"}}}, func(string, []string) { filebridge.Cancel(id) })
	dialog := w.presenting
	w.fileWorkers.Add(1)
	w.run(func() func() {
		defer w.fileWorkers.Done()
		status := hostfiles.TransferStream(id, path, w.dir, request.StreamPick, nil)
		return func() {
			if w.presenting == dialog {
				w.presenting = nil
			}
			if request.StreamPick != nil && status == nativeui.EffectCompleted && filebridge.Check(id) != nil {
				status = nativeui.EffectCancelled
			}
			answer(nativeui.FileResult{Status: status})
		}
	})
}
