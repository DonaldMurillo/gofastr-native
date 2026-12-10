package windows

import (
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/hostfiles"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

var _ nativeframe.FileSurface = (*window)(nil)

// File opens the chooser on the window thread, then transfers the selected
// document on a worker. The controller receives the outcome on its thread.
func (w *window) File(request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	choose := w.chooseFile
	if choose == nil {
		choose = hostfiles.Choose
	}
	path, status := choose(w.dialogOwner(), request)
	if status != nativeui.EffectCompleted {
		answer(nativeui.FileResult{Status: status})
		return
	}
	w.runner(func() func() {
		result := hostfiles.TransferDocument(path, request)
		return func() { answer(result) }
	})
}
