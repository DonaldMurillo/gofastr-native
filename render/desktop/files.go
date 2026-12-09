package desktop

import (
	"io"
	"mime"
	"os"
	"path/filepath"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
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
		outcome := transferFile(path, request)
		return func() { answer(outcome) }
	})
}

func transferFile(path string, request nativeui.FileRequest) nativeui.FileResult {
	if pick := request.Pick; pick != nil {
		if document := readPickedFile(path, *pick); document != nil {
			return nativeui.FileResult{Status: nativeui.EffectCompleted, File: document}
		}
	} else if document := request.Export; document != nil && document.Validate() == nil && saveFile(path, document.Data) == nil {
		return nativeui.FileResult{Status: nativeui.EffectCompleted}
	}
	return nativeui.FileResult{Status: nativeui.EffectFailed}
}

func readPickedFile(path string, pick files.Pick) *files.Document {
	if pick.Validate() != nil {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(pick.MaxBytes) {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(pick.MaxBytes)+1))
	if err != nil {
		return nil
	}
	mediaType := mime.TypeByExtension(filepath.Ext(path))
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	document := &files.Document{Name: filepath.Base(path), MediaType: mediaType, Data: data}
	if pick.Accept(*document) != nil {
		return nil
	}
	return document
}

// saveFile writes beside the selected destination before replacing it,
// so a failed write cannot truncate an existing file.
func saveFile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".gofastr-save-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}
