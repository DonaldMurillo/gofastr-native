package desktop

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/hostfiles"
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

// StreamFile uses the same chooser and copies the selected file on a worker.
func (w *screens) StreamFile(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	w.fileTransfer = id
	path, status := w.fileDialog(request)
	if status != nativeui.EffectCompleted {
		answer(nativeui.FileResult{Status: status})
		return
	}
	w.streamSelectedFile(id, path, request, answer)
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
		status := transferStream(id, path, w.dir, request.StreamPick)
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

func transferStream(id, path, dir string, pick *files.StreamPick) nativeui.EffectStatus {
	if filebridge.Check(id) != nil {
		return nativeui.EffectCancelled
	}
	var err error
	if pick != nil {
		err = importStream(id, path, dir, pick.MaxBytes, os.Open)
	} else {
		err = hostfiles.WriteFile(path, func(file *os.File) error { return copyExport(id, file) },
			func() error { return filebridge.Check(id) })
	}
	switch {
	case err == nil:
		return nativeui.EffectCompleted
	case filebridge.Check(id) != nil:
		return nativeui.EffectCancelled
	case errors.Is(err, os.ErrPermission):
		return nativeui.EffectDenied
	default:
		return nativeui.EffectFailed
	}
}

// copyExport writes the source until it ends cleanly. A failed write
// stops the export, so a short file is never renamed into place.
func copyExport(id string, file io.Writer) error {
	buf := make([]byte, filebridge.ChunkSize)
	for {
		n, err := filebridge.ReadExport(id, buf)
		if err != nil || n == 0 {
			return err
		}
		if _, err := file.Write(buf[:n]); err != nil {
			return err
		}
	}
}

func importStream(id, path, dir string, maxBytes int64, open func(string) (*os.File, error)) error {
	// Check before opening so a directory or device is never used as a
	// stream. Check the open file again in case the path changed.
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return errors.New("invalid input file")
	}
	input, err := open(path)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err = input.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return errors.New("invalid input file")
	}
	if err := filebridge.BeginImport(id, dir, filepath.Base(path), hostfiles.MediaType(path)); err != nil {
		return err
	}
	buf := make([]byte, filebridge.ChunkSize)
	remaining := info.Size()
	for {
		if err := filebridge.Check(id); err != nil {
			return err
		}
		n, err := input.Read(buf)
		if n > 0 {
			remaining -= int64(n)
			if remaining < 0 {
				return errors.New("input file changed size")
			}
			if writeErr := filebridge.WriteImport(id, buf[:n]); writeErr != nil {
				return writeErr
			}
		}
		if err == io.EOF {
			if remaining != 0 {
				return errors.New("input file changed size")
			}
			if err := input.Close(); err != nil {
				return err
			}
			return filebridge.FinishImport(id)
		}
		if err != nil {
			return err
		}
	}
}
