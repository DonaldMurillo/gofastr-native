package desktop

import (
	"context"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/hostfiles"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type bookmarkHandlers struct {
	canAdd func(dataDir string) bool
	create func(ctx context.Context, dataDir, path string, pick files.PickBookmark) nativeui.FileResult
	list   func(ctx context.Context, dataDir string) nativeui.FileResult
	reopen func(ctx context.Context, id, dataDir, scratchDir string, reopen files.ReopenBookmark) nativeui.FileResult
	forget func(ctx context.Context, dataDir string, forget files.ForgetBookmark) nativeui.FileResult
}

// Paths selected in either dialog stay in the host.
type fileDialogs struct {
	choose         func(nativeui.FileRequest) (string, nativeui.EffectStatus)
	chooseStream   func(string, nativeui.FileRequest) (string, nativeui.EffectStatus)
	chooseMultiple func(string, nativeui.FileRequest) ([]string, nativeui.EffectStatus)
	transferFolder func(string, string, string, files.FolderPick) nativeui.EffectStatus
	bookmarks      *bookmarkHandlers
	async          bool
	close          func()
}

func buildWindowsFileDialogs(chooserAvailable, subclassAvailable bool,
	choose func(nativeui.FileRequest) (string, nativeui.EffectStatus),
	chooseMultiple func(string, nativeui.FileRequest) ([]string, nativeui.EffectStatus),
) fileDialogs {
	if !chooserAvailable {
		return fileDialogs{}
	}
	dialogs := fileDialogs{choose: choose, transferFolder: winhost.TransferFolderImport}
	if subclassAvailable {
		dialogs.chooseMultiple = chooseMultiple
	}
	if winhost.BookmarksAvailable() {
		dialogs.bookmarks = &bookmarkHandlers{
			canAdd: winhost.CanAddBookmark,
			create: winhost.CreateBookmark,
			list:   winhost.ListBookmarks,
			reopen: winhost.ReopenBookmark,
			forget: winhost.ForgetBookmark,
		}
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

// File implements nativeframe.FileSurface. On Windows the chooser runs on the
// window thread; on Linux it runs off the UI thread over the desktop portal.
// Disk I/O always runs off the UI thread.
func (w *screens) File(request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	finish := func(path string, status nativeui.EffectStatus) {
		if status == nativeui.EffectCompleted && w.isClosed() {
			status = nativeui.EffectCancelled
		}
		if status != nativeui.EffectCompleted {
			answer(nativeui.FileResult{Status: status})
			return
		}
		w.fileWorkers.Add(1)
		w.run(func() func() {
			defer w.fileWorkers.Done()
			outcome := hostfiles.TransferDocument(path, request)
			return func() { answer(outcome) }
		})
	}
	if !w.fileDialogs.async {
		path, status := w.fileDialogs.choose(request)
		finish(path, status)
		return
	}
	w.fileWorkers.Add(1)
	go func() {
		defer w.fileWorkers.Done()
		path, status := w.fileDialogs.choose(request)
		w.postWork(screensWork{
			done:   func() { finish(path, status) },
			cancel: func() { finish("", nativeui.EffectCancelled) },
		})
	}()
}

// StreamFile opens the chooser and copies the selected file, files, or folder on a worker.
func (w *screens) StreamFile(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	// Supersede the previous asynchronous transfer before launching a new
	// chooser. Worker scheduling must not decide which ticket is current.
	if w.fileDialogs.async && w.fileTransfer != "" && w.fileTransfer != id {
		filebridge.Release(w.fileTransfer)
	}
	w.fileTransfer = id
	if isBookmarkRequest(request) {
		w.streamBookmark(id, request, answer)
		return
	}
	if request.FolderPick != nil && (w.fileDialogs.transferFolder == nil || w.fileDialogs.choose == nil) {
		filebridge.Release(id)
		answer(nativeui.FileResult{Status: nativeui.EffectUnsupported})
		return
	}
	if request.MultiPick != nil {
		w.streamMultipleFiles(id, request, answer)
		return
	}
	choose := func() (string, nativeui.EffectStatus) {
		if w.fileDialogs.chooseStream != nil {
			return w.fileDialogs.chooseStream(id, request)
		}
		return w.fileDialogs.choose(request)
	}
	finish := func(path string, status nativeui.EffectStatus) {
		if status == nativeui.EffectCompleted && (w.isClosed() || filebridge.Check(id) != nil) {
			status = nativeui.EffectCancelled
		}
		if status != nativeui.EffectCompleted {
			filebridge.Release(id)
			answer(nativeui.FileResult{Status: status})
			return
		}
		if request.FolderPick != nil {
			pick := *request.FolderPick
			w.streamCopy(id, "Importing folder", true, func() nativeui.EffectStatus {
				return w.fileDialogs.transferFolder(id, path, w.dir, pick)
			}, func(result nativeui.FileResult) {
				if result.Status != nativeui.EffectCompleted {
					filebridge.Release(id)
				}
				answer(result)
			})
			return
		}
		w.streamSelectedFile(id, path, request, answer)
	}
	if filebridge.Check(id) != nil {
		finish("", nativeui.EffectCancelled)
		return
	}
	if !w.fileDialogs.async {
		path, status := choose()
		finish(path, status)
		return
	}
	w.fileWorkers.Add(1)
	go func() {
		defer w.fileWorkers.Done()
		path, status := choose()
		w.postWork(screensWork{
			done:   func() { finish(path, status) },
			cancel: func() { finish("", nativeui.EffectCancelled) },
		})
	}()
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
	handle := func(paths []string, status nativeui.EffectStatus) {
		if w.isClosed() || filebridge.Check(id) != nil {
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
	if !w.fileDialogs.async {
		paths, status := w.fileDialogs.chooseMultiple(id, request)
		handle(paths, status)
		return
	}
	w.fileWorkers.Add(1)
	go func() {
		defer w.fileWorkers.Done()
		paths, status := w.fileDialogs.chooseMultiple(id, request)
		w.postWork(screensWork{
			done:   func() { handle(paths, status) },
			cancel: func() { handle(nil, nativeui.EffectCancelled) },
		})
	}()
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

func isBookmarkRequest(request nativeui.FileRequest) bool {
	return request.PickBookmark != nil || request.ReopenBookmark != nil || request.ForgetBookmark != nil || request.ListBookmarks != nil
}

func (w *screens) streamBookmark(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	handlers := w.fileDialogs.bookmarks
	if handlers == nil {
		if request.ReopenBookmark != nil {
			filebridge.Release(id)
		}
		answer(nativeui.FileResult{Status: nativeui.EffectUnsupported})
		return
	}
	if w.isClosed() {
		if request.ReopenBookmark != nil {
			filebridge.Release(id)
		}
		answer(nativeui.FileResult{Status: nativeui.EffectCancelled})
		return
	}
	ctx := w.fileContext()
	dataDir := w.dir

	switch {
	case request.PickBookmark != nil:
		pick := *request.PickBookmark
		if w.fileDialogs.choose == nil || pick.Validate() != nil || !handlers.canAdd(dataDir) {
			answer(nativeui.FileResult{Status: nativeui.EffectFailed})
			return
		}
		finishPick := func(path string, status nativeui.EffectStatus) {
			if status == nativeui.EffectCompleted && w.isClosed() {
				status = nativeui.EffectCancelled
			}
			if status != nativeui.EffectCompleted {
				answer(nativeui.FileResult{Status: status})
				return
			}
			var mu sync.Mutex
			var createdID string
			var settled bool
			rollback := func() {
				mu.Lock()
				id := createdID
				if settled || id == "" {
					mu.Unlock()
					return
				}
				settled = true
				mu.Unlock()
				_ = handlers.forget(context.Background(), dataDir, files.ForgetBookmark{BookmarkID: id})
			}
			w.runFileWork(func() screensWork {
				result := handlers.create(ctx, dataDir, path, pick)
				if result.Status == nativeui.EffectCompleted && result.Bookmark != nil {
					mu.Lock()
					createdID = result.Bookmark.ID
					mu.Unlock()
				}
				if ctx.Err() != nil || w.isClosed() {
					rollback()
					result = nativeui.FileResult{Status: nativeui.EffectCancelled}
				}
				return screensWork{
					done: func() {
						if w.isClosed() {
							rollback()
							answer(nativeui.FileResult{Status: nativeui.EffectCancelled})
							return
						}
						mu.Lock()
						settled = true
						mu.Unlock()
						answer(result)
					},
					cancel: func() {
						rollback()
						answer(nativeui.FileResult{Status: nativeui.EffectCancelled})
					},
				}
			}, rollback)
		}
		if !w.fileDialogs.async {
			path, status := w.fileDialogs.choose(request)
			finishPick(path, status)
			return
		}
		w.fileWorkers.Add(1)
		go func() {
			defer w.fileWorkers.Done()
			path, status := w.fileDialogs.choose(request)
			w.postWork(screensWork{
				done:   func() { finishPick(path, status) },
				cancel: func() { finishPick("", nativeui.EffectCancelled) },
			})
		}()
	case request.ListBookmarks != nil:
		w.fileWorkers.Add(1)
		w.run(func() func() {
			defer w.fileWorkers.Done()
			result := handlers.list(ctx, dataDir)
			return func() {
				if w.isClosed() {
					result = nativeui.FileResult{Status: nativeui.EffectCancelled}
				}
				answer(result)
			}
		})
	case request.ForgetBookmark != nil:
		forget := *request.ForgetBookmark
		w.fileWorkers.Add(1)
		w.run(func() func() {
			defer w.fileWorkers.Done()
			result := handlers.forget(ctx, dataDir, forget)
			return func() {
				if w.isClosed() {
					result = nativeui.FileResult{Status: nativeui.EffectCancelled}
				}
				answer(result)
			}
		})
	case request.ReopenBookmark != nil:
		reopen := *request.ReopenBookmark
		if filebridge.Check(id) != nil {
			filebridge.Release(id)
			answer(nativeui.FileResult{Status: nativeui.EffectCancelled})
			return
		}
		w.Present(nativeframe.PresentView{
			Title: "Opening bookmarked file", Default: -1, Cancellable: true, Cancel: "cancel",
			Buttons: []nativeframe.ChoiceView{{ID: "cancel", Label: "Cancel"}},
		}, func(string, []string) { filebridge.Cancel(id) })
		dialog := w.presenting
		w.fileWorkers.Add(1)
		w.run(func() func() {
			defer w.fileWorkers.Done()
			result := handlers.reopen(ctx, id, dataDir, dataDir, reopen)
			return func() {
				if w.presenting == dialog {
					w.presenting = nil
				}
				if w.isClosed() || filebridge.Check(id) != nil {
					result = nativeui.FileResult{Status: nativeui.EffectCancelled}
				}
				if result.Status != nativeui.EffectCompleted {
					filebridge.Release(id)
				}
				answer(result)
			}
		})
	default:
		answer(nativeui.FileResult{Status: nativeui.EffectUnsupported})
	}
}
