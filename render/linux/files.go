package linux

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/hostfiles"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

var (
	_ nativeframe.FileSurface       = (*fileSurface)(nil)
	_ nativeframe.StreamFileSurface = (*fileSurface)(nil)
	_ nativeframe.FileCancelSurface = (*fileSurface)(nil)
)

// fileOwner identifies the top-level GTK window (main window or a specific
// modal sheet instance) that owns an in-flight file dialog or transfer.
type fileOwner struct {
	sheet bool
	id    uint64
}

type fileDialogKind int

const (
	fileDialogOpen fileDialogKind = iota
	fileDialogSave
)

// fileDialogSpec is the toolkit-neutral configuration for a native Open or
// Save dialog built from a nativeui.FileRequest.
type fileDialogSpec struct {
	Kind          fileDialogKind
	Title         string
	SuggestedName string
	Filter        *fileFilterSpec
	// AllowAll adds a secondary "All files" filter alongside Filter on Save
	// dialogs so the person can still choose another filename.
	AllowAll bool
}

// fileFilterSpec describes a GtkFileFilter built from FileRequest extensions.
type fileFilterSpec struct {
	Name     string
	Patterns []string
	Suffixes []string
}

// fileDialogHandle cancels an active native file chooser dialog.
type fileDialogHandle interface {
	Cancel()
}

// fileProgressHandle controls the modal progress dialog shown while a
// streamed transfer copies bytes on a worker.
type fileProgressHandle interface {
	Stopping()
	Close()
}

// fileHost supplies the UI-thread operations fileManager needs from the
// GTK window (or a test double on any operating system).
type fileHost struct {
	dir          string
	activeOwner  func() (fileOwner, bool)
	openDialog   func(owner fileOwner, spec fileDialogSpec, done func(path string, status nativeui.EffectStatus)) fileDialogHandle
	showProgress func(owner fileOwner, title string, onCancel func()) fileProgressHandle
	post         func(fn func())
	run          func(fn func())
}

// fileSurface wraps a nativeframe.Surface with file and stream-file adapters.
type fileSurface struct {
	nativeframe.Surface
	files *fileManager
}

func newFileSurface(base nativeframe.Surface, files *fileManager) *fileSurface {
	return &fileSurface{Surface: base, files: files}
}

func (s *fileSurface) File(request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	s.files.File(request, answer)
}

func (s *fileSurface) StreamFile(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	s.files.StreamFile(id, request, answer)
}

func (s *fileSurface) CancelFile() {
	s.files.cancelTask(s.files.active)
}

// fileManager coordinates foreground Open and Save dialogs, worker transfers,
// cancellation, owner-loss cleanup, and worker teardown on the UI thread.
type fileManager struct {
	host    fileHost
	active  *fileTask
	closed  atomic.Bool
	workers sync.WaitGroup
}

type filePhase int

const (
	filePhaseChoosing filePhase = iota
	filePhaseCopying
)

type copyState int

const (
	copyStateActive copyState = iota
	copyStateCancelled
	copyStateCommitting
	copyStateCommitted
)

type fileTask struct {
	id        string
	owner     fileOwner
	isStream  bool
	isImport  bool
	phase     filePhase
	ctx       context.Context
	cancel    context.CancelFunc
	dialog    fileDialogHandle
	progress  fileProgressHandle
	answer    func(nativeui.FileResult)
	ownerLost bool
	finished  bool

	stateMu   sync.Mutex
	copyState copyState
}

func newFileManager(host fileHost) *fileManager {
	if host.run == nil {
		host.run = func(fn func()) { go fn() }
	}
	if host.post == nil {
		host.post = func(fn func()) { fn() }
	}
	return &fileManager{host: host}
}

// File handles bounded Pick and Export requests (nativeframe.FileSurface).
func (m *fileManager) File(request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	m.start("", request, false, nil, answer)
}

// StreamFile handles streamed Open and Save requests (nativeframe.StreamFileSurface).
func (m *fileManager) StreamFile(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	m.start(id, request, true, nil, answer)
}

func (m *fileManager) start(id string, request nativeui.FileRequest, stream bool, drop *fileDrop, answer func(nativeui.FileResult)) {
	fail := func(status nativeui.EffectStatus) {
		if stream && id != "" {
			filebridge.Release(id)
		}
		if answer != nil {
			answer(nativeui.FileResult{Status: status})
		}
	}
	spec, progressTitle, status := buildFileDialogSpec(request, stream)
	if status != nativeui.EffectCompleted {
		fail(status)
		return
	}
	if m.closed.Load() || m.active != nil {
		fail(nativeui.EffectFailed)
		return
	}
	if drop != nil && (!stream || request.StreamPick == nil || drop.path == "") {
		fail(nativeui.EffectFailed)
		return
	}
	if (drop == nil && m.host.openDialog == nil) || m.host.activeOwner == nil {
		fail(nativeui.EffectUnsupported)
		return
	}
	owner, ok := m.host.activeOwner()
	if !ok || (drop != nil && drop.owner != owner) {
		fail(nativeui.EffectCancelled)
		return
	}
	if stream && (id == "" || filebridge.Check(id) != nil) {
		fail(nativeui.EffectCancelled)
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	task := &fileTask{
		id:       id,
		owner:    owner,
		isStream: stream,
		isImport: request.StreamPick != nil || request.Pick != nil,
		phase:    filePhaseChoosing,
		ctx:      ctx,
		cancel:   cancel,
		answer:   answer,
	}
	m.active = task
	if drop != nil {
		m.onDialogResult(task, request, progressTitle, drop.path, nativeui.EffectCompleted)
		return
	}

	handle := m.host.openDialog(owner, spec, func(path string, dialogStatus nativeui.EffectStatus) {
		m.onDialogResult(task, request, progressTitle, path, dialogStatus)
	})
	if m.active == task && !task.finished {
		task.dialog = handle
	} else if handle != nil {
		handle.Cancel()
	}
}

func (m *fileManager) onDialogResult(task *fileTask, request nativeui.FileRequest, progressTitle, path string, status nativeui.EffectStatus) {
	// Discard late or duplicate chooser callbacks once the task has moved on.
	if task.finished || m.active != task || task.phase != filePhaseChoosing {
		return
	}
	task.dialog = nil
	if m.closed.Load() || task.ownerLost || task.isCancelled() || task.ctx.Err() != nil || (task.isStream && filebridge.Check(task.id) != nil) {
		m.finishTask(task, nativeui.FileResult{Status: nativeui.EffectCancelled})
		return
	}
	if status != nativeui.EffectCompleted {
		m.finishTask(task, nativeui.FileResult{Status: status})
		return
	}
	if path == "" {
		m.finishTask(task, nativeui.FileResult{Status: nativeui.EffectFailed})
		return
	}
	// Re-check that the originating window is still active and visible before
	// starting disk I/O.
	if owner, ok := m.host.activeOwner(); !ok || owner != task.owner {
		task.ownerLost = true
		m.finishTask(task, nativeui.FileResult{Status: nativeui.EffectCancelled})
		return
	}

	task.phase = filePhaseCopying
	if task.isStream && m.host.showProgress != nil {
		task.progress = m.host.showProgress(task.owner, progressTitle, func() {
			m.cancelTask(task)
		})
	}

	m.workers.Add(1)
	m.host.run(func() {
		defer m.workers.Done()
		var outcome nativeui.FileResult
		if task.isStream {
			var commit func(func() error) error
			if request.StreamExport != nil {
				commit = task.commitRename
			}
			outcome = nativeui.FileResult{
				Status: hostfiles.TransferStream(task.id, path, m.host.dir, request.StreamPick, commit),
			}
		} else {
			outcome = hostfiles.TransferDocumentWithCommit(path, request, task.commitRename)
		}
		if m.closed.Load() {
			return
		}
		m.host.post(func() {
			m.onWorkerResult(task, outcome)
		})
	})
}

func (m *fileManager) onWorkerResult(task *fileTask, outcome nativeui.FileResult) {
	if task.finished || m.active != task {
		return
	}
	if task.isStream {
		status := (hostfiles.StreamCompletion{
			Committed:     task.isCommitted(),
			OwnerReleased: task.ownerLost,
			Cancelled:     task.isCancelled() || filebridge.Check(task.id) != nil,
		}).Status(outcome.Status)
		outcome = nativeui.FileResult{Status: status}
	} else if !task.isCommitted() && (task.ownerLost || task.isCancelled() || task.ctx.Err() != nil) {
		outcome = nativeui.FileResult{Status: nativeui.EffectCancelled}
	}
	m.finishTask(task, outcome)
}

func (m *fileManager) finishTask(task *fileTask, outcome nativeui.FileResult) {
	if task.finished {
		return
	}
	task.finished = true
	if m.active == task {
		m.active = nil
	}
	if task.dialog != nil {
		task.dialog.Cancel()
		task.dialog = nil
	}
	if task.progress != nil {
		task.progress.Close()
		task.progress = nil
	}
	task.cancel()
	if task.isStream && outcome.Status != nativeui.EffectCompleted {
		filebridge.Release(task.id)
	}
	if !m.closed.Load() && task.answer != nil {
		task.answer(outcome)
	}
}

// cancelTask stops an active transfer unless an export has already entered its
// final atomic rename.
func (m *fileManager) cancelTask(task *fileTask) {
	if task == nil || task.finished || m.active != task {
		return
	}
	if task.requestCancel() && task.progress != nil {
		task.progress.Stopping()
	}
	if task.phase == filePhaseChoosing {
		m.finishTask(task, nativeui.FileResult{Status: nativeui.EffectCancelled})
	}
}

// ownerLost cancels any in-flight file dialog or transfer owned by owner
// (for example when a modal sheet closes or its screen changes).
func (m *fileManager) ownerLost(owner fileOwner) {
	task := m.active
	if task == nil || task.finished || task.owner != owner {
		return
	}
	task.ownerLost = true
	task.requestCancel()
	if task.dialog != nil {
		task.dialog.Cancel()
		task.dialog = nil
	}
	if task.progress != nil {
		task.progress.Close()
		task.progress = nil
	}
	if task.phase == filePhaseChoosing {
		m.finishTask(task, nativeui.FileResult{Status: nativeui.EffectCancelled})
	}
}

// closeAll cancels any in-flight file dialog or transfer, releases its bridge
// ticket, suppresses late answers, and joins all worker goroutines. Idempotent.
func (m *fileManager) closeAll() {
	m.closed.Store(true)
	if task := m.active; task != nil {
		task.ownerLost = true
		task.requestCancel()
		if task.isStream {
			filebridge.Release(task.id)
		}
		m.finishTask(task, nativeui.FileResult{Status: nativeui.EffectCancelled})
	}
	m.workers.Wait()
}

// wait joins any running file worker goroutines.
func (m *fileManager) wait() {
	m.workers.Wait()
}

func (t *fileTask) requestCancel() bool {
	t.stateMu.Lock()
	stopped := false
	if t.copyState == copyStateActive {
		t.copyState = copyStateCancelled
		stopped = true
	}
	t.stateMu.Unlock()
	if stopped {
		t.cancel()
		if t.isStream {
			filebridge.Cancel(t.id)
		}
	}
	return stopped
}

func (t *fileTask) isCancelled() bool {
	t.stateMu.Lock()
	defer t.stateMu.Unlock()
	return t.copyState == copyStateCancelled
}

func (t *fileTask) isCommitted() bool {
	t.stateMu.Lock()
	defer t.stateMu.Unlock()
	return t.copyState == copyStateCommitted
}

// commitRename orders the final atomic rename of an export against Cancel and
// owner loss without blocking the UI thread on filesystem I/O.
func (t *fileTask) commitRename(rename func() error) error {
	t.stateMu.Lock()
	if t.copyState != copyStateActive || t.ctx.Err() != nil || (t.isStream && filebridge.Check(t.id) != nil) {
		t.stateMu.Unlock()
		return context.Canceled
	}
	t.copyState = copyStateCommitting
	t.stateMu.Unlock()

	err := rename()

	t.stateMu.Lock()
	if err == nil {
		t.copyState = copyStateCommitted
	}
	t.stateMu.Unlock()
	return err
}

// buildFileDialogSpec validates request and maps it to a toolkit-neutral
// dialog specification and progress title.
func buildFileDialogSpec(request nativeui.FileRequest, stream bool) (fileDialogSpec, string, nativeui.EffectStatus) {
	ops := 0
	for _, set := range []bool{
		request.Pick != nil,
		request.Export != nil,
		request.StreamPick != nil,
		request.StreamExport != nil,
		request.MultiPick != nil,
		request.DocumentScan != nil,
		request.Photo != nil,
		request.Extension != nil,
	} {
		if set {
			ops++
		}
	}
	if ops != 1 {
		return fileDialogSpec{}, "", nativeui.EffectFailed
	}
	if stream {
		switch {
		case request.StreamPick != nil:
			if request.StreamPick.Validate() != nil {
				return fileDialogSpec{}, "", nativeui.EffectFailed
			}
			return fileDialogSpec{
				Kind:   fileDialogOpen,
				Title:  request.StreamPick.Title,
				Filter: buildFileFilter(request.StreamPick.Extensions),
			}, "Importing file", nativeui.EffectCompleted
		case request.StreamExport != nil:
			// StreamExport.Open is omitted from the wire JSON; validate the
			// filename and media type through files.Document.
			if (files.Document{Name: request.StreamExport.Name, MediaType: request.StreamExport.MediaType}).Validate() != nil {
				return fileDialogSpec{}, "", nativeui.EffectFailed
			}
			return saveDialogSpec(request.StreamExport.Name), "Exporting file", nativeui.EffectCompleted
		case request.MultiPick != nil || request.DocumentScan != nil || request.Photo != nil || request.Extension != nil:
			return fileDialogSpec{}, "", nativeui.EffectUnsupported
		default:
			return fileDialogSpec{}, "", nativeui.EffectFailed
		}
	}

	switch {
	case request.Pick != nil:
		if request.Pick.Validate() != nil {
			return fileDialogSpec{}, "", nativeui.EffectFailed
		}
		return fileDialogSpec{
			Kind:   fileDialogOpen,
			Title:  request.Pick.Title,
			Filter: buildFileFilter(request.Pick.Extensions),
		}, "Importing file", nativeui.EffectCompleted
	case request.Export != nil:
		if request.Export.Validate() != nil {
			return fileDialogSpec{}, "", nativeui.EffectFailed
		}
		return saveDialogSpec(request.Export.Name), "Exporting file", nativeui.EffectCompleted
	case request.Photo != nil || request.Extension != nil || request.MultiPick != nil || request.DocumentScan != nil:
		return fileDialogSpec{}, "", nativeui.EffectUnsupported
	default:
		return fileDialogSpec{}, "", nativeui.EffectFailed
	}
}

func saveDialogSpec(suggestedName string) fileDialogSpec {
	spec := fileDialogSpec{
		Kind:          fileDialogSave,
		Title:         "Save file",
		SuggestedName: suggestedName,
	}
	if ext := filepath.Ext(suggestedName); validFilterExtension(ext) {
		spec.Filter = buildFileFilter([]string{ext})
		spec.AllowAll = true
	}
	return spec
}

// buildFileFilter turns validated dot-prefixed extensions (such as ".txt" or
// ".MD") into deduplicated lowercase GtkFileFilter suffixes and glob patterns.
func buildFileFilter(extensions []string) *fileFilterSpec {
	if len(extensions) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(extensions))
	var suffixes, patterns []string
	for _, ext := range extensions {
		if !validFilterExtension(ext) {
			continue
		}
		suffix := strings.ToLower(ext[1:])
		if seen[suffix] {
			continue
		}
		seen[suffix] = true
		suffixes = append(suffixes, suffix)
		patterns = append(patterns, "*."+suffix)
	}
	if len(patterns) == 0 {
		return nil
	}
	return &fileFilterSpec{
		Name:     strings.Join(patterns, ", "),
		Patterns: patterns,
		Suffixes: suffixes,
	}
}

func validFilterExtension(ext string) bool {
	if len(ext) < 2 || len(ext) > 16 || ext[0] != '.' {
		return false
	}
	for _, r := range ext[1:] {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`./\,; `, r) {
			return false
		}
	}
	return true
}
