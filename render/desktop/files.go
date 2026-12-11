package desktop

import (
	"sync"

	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/hostfiles"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// Paths selected in either dialog stay in the host.
type fileDialogs struct {
	choose         func(nativeui.FileRequest) (string, nativeui.EffectStatus)
	chooseMultiple func(string, nativeui.FileRequest) ([]string, nativeui.EffectStatus)
}

func buildWindowsFileDialogs(chooserAvailable, subclassAvailable bool,
	choose func(nativeui.FileRequest) (string, nativeui.EffectStatus),
	chooseMultiple func(string, nativeui.FileRequest) ([]string, nativeui.EffectStatus),
) fileDialogs {
	if !chooserAvailable {
		return fileDialogs{}
	}
	dialogs := fileDialogs{choose: choose}
	if subclassAvailable {
		dialogs.chooseMultiple = chooseMultiple
	}
	return dialogs
}

// multiFileOwnerBook tracks at most one unsettled multi-file import ticket per
// native owner window so replacing or destroying the window revokes it.
type multiFileOwnerBook struct {
	owners sync.Map // uintptr -> string
}

func (b *multiFileOwnerBook) choose(owner uintptr, id string, request nativeui.FileRequest,
	attach func(uintptr) bool,
	choose func(uintptr, nativeui.FileRequest) ([]string, nativeui.EffectStatus),
) ([]string, nativeui.EffectStatus) {
	if owner == 0 {
		return nil, nativeui.EffectFailed
	}
	if attach == nil || !attach(owner) {
		return nil, nativeui.EffectFailed
	}
	if previous, replaced := b.owners.Swap(owner, id); replaced && previous != id {
		filebridge.Release(previous.(string))
	}
	return choose(owner, request)
}

func (b *multiFileOwnerBook) destroy(owner uintptr) {
	if id, found := b.owners.LoadAndDelete(owner); found {
		filebridge.Release(id.(string))
	}
}

func (b *multiFileOwnerBook) ticket(owner uintptr) (string, bool) {
	value, found := b.owners.Load(owner)
	if !found {
		return "", false
	}
	return value.(string), true
}

// File implements nativeframe.FileSurface. The chooser runs on the window
// thread and disk I/O runs off it.
func (w *screens) File(request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	path, status := w.fileDialogs.choose(request)
	if status != nativeui.EffectCompleted {
		answer(nativeui.FileResult{Status: status})
		return
	}
	w.run(func() func() {
		outcome := hostfiles.TransferDocument(path, request)
		return func() { answer(outcome) }
	})
}

// StreamFile opens the chooser and copies the selected file, files, or folder on a worker.
func (w *screens) StreamFile(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	w.fileTransfer = id
	if request.FolderPick != nil {
		w.streamSelectedFolder(id, request, answer)
		return
	}
	if request.MultiPick != nil {
		w.streamMultipleFiles(id, request, answer)
		return
	}
	path, status := w.fileDialogs.choose(request)
	if status != nativeui.EffectCompleted {
		filebridge.Release(id)
		answer(nativeui.FileResult{Status: status})
		return
	}
	w.streamSelectedFile(id, path, request, answer)
}

func (w *screens) streamSelectedFolder(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	finish := func(result nativeui.FileResult) {
		if result.Status != nativeui.EffectCompleted {
			filebridge.Release(id)
		}
		answer(result)
	}
	if w.fileDialogs.choose == nil {
		finish(nativeui.FileResult{Status: nativeui.EffectUnsupported})
		return
	}
	if filebridge.Check(id) != nil {
		finish(nativeui.FileResult{Status: nativeui.EffectCancelled})
		return
	}
	path, status := w.fileDialogs.choose(request)
	if filebridge.Check(id) != nil {
		status = nativeui.EffectCancelled
	}
	if status != nativeui.EffectCompleted {
		finish(nativeui.FileResult{Status: status})
		return
	}
	pick := *request.FolderPick
	w.streamCopy(id, "Importing folder", true, func() nativeui.EffectStatus {
		return winhost.TransferFolderImport(id, path, w.dir, pick)
	}, finish)
}

func (w *screens) streamMultipleFiles(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	finish := func(result nativeui.FileResult) {
		if result.Status != nativeui.EffectCompleted {
			filebridge.Release(id)
		}
		answer(result)
	}
	if w.fileDialogs.chooseMultiple == nil {
		finish(nativeui.FileResult{Status: nativeui.EffectUnsupported})
		return
	}
	if filebridge.Check(id) != nil {
		finish(nativeui.FileResult{Status: nativeui.EffectCancelled})
		return
	}
	paths, status := w.fileDialogs.chooseMultiple(id, request)
	if filebridge.Check(id) != nil {
		status = nativeui.EffectCancelled
	}
	if status != nativeui.EffectCompleted {
		finish(nativeui.FileResult{Status: status})
		return
	}
	w.streamCopy(id, "Importing files", true, func() nativeui.EffectStatus {
		return hostfiles.TransferMultiImport(id, paths, w.dir, *request.MultiPick)
	}, finish)
}

func (w *screens) streamSelectedFile(id, path string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	title := "Exporting file"
	if request.StreamPick != nil {
		title = "Importing file"
	}
	w.streamCopy(id, title, request.StreamPick != nil, func() nativeui.EffectStatus {
		return hostfiles.TransferStream(id, path, w.dir, request.StreamPick, nil)
	}, answer)
}

func (w *screens) streamCopy(id, title string, importing bool, copyFiles func() nativeui.EffectStatus, answer func(nativeui.FileResult)) {
	w.Present(nativeframe.PresentView{Title: title, Default: -1, Cancellable: true, Cancel: "cancel",
		Buttons: []nativeframe.ChoiceView{{ID: "cancel", Label: "Cancel"}}}, func(string, []string) { filebridge.Cancel(id) })
	dialog := w.presenting
	w.fileWorkers.Add(1)
	w.run(func() func() {
		defer w.fileWorkers.Done()
		status := copyFiles()
		return func() {
			if w.presenting == dialog {
				w.presenting = nil
			}
			if importing && status == nativeui.EffectCompleted && filebridge.Check(id) != nil {
				status = nativeui.EffectCancelled
			}
			answer(nativeui.FileResult{Status: status})
		}
	})
}
