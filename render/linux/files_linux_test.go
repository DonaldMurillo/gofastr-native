package linux

import (
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/ebitengine/purego"
)

func TestGTKFileDialogCallbackAfterTeardown(t *testing.T) {
	for _, nextRun := range []bool{false, true} {
		name := "between runs"
		if nextRun {
			name = "during next run"
		}
		t.Run(name, func(t *testing.T) {
			type operation struct{ dialog, cancellable, callback, id uintptr }
			var save, open operation
			var finished []fileDialogKind
			var cancelled []uintptr
			unrefs := map[uintptr]int{}
			newDialog, newCancellable := gtkFileDialogNew, gCancellableNew
			setModal, setTitle, setName := gtkFileDialogSetModal, gtkFileDialogSetTitle, gtkFileDialogSetInitialName
			saveDialog, openDialog := gtkFileDialogSave, gtkFileDialogOpen
			saveFinish, openFinish := gtkFileDialogSaveFinish, gtkFileDialogOpenFinish
			cancel, unref, present := gCancellableCancel, gObjectUnref, gtkWindowPresent
			t.Cleanup(func() {
				gtkFileDialogNew, gCancellableNew = newDialog, newCancellable
				gtkFileDialogSetModal, gtkFileDialogSetTitle, gtkFileDialogSetInitialName = setModal, setTitle, setName
				gtkFileDialogSave, gtkFileDialogOpen = saveDialog, openDialog
				gtkFileDialogSaveFinish, gtkFileDialogOpenFinish = saveFinish, openFinish
				gCancellableCancel, gObjectUnref, gtkWindowPresent = cancel, unref, present
			})
			var object uintptr
			newObject := func() uintptr { object++; return object }
			gtkFileDialogNew, gCancellableNew = newObject, newObject
			gtkFileDialogSetModal = func(uintptr, bool) {}
			gtkFileDialogSetTitle = func(uintptr, string) {}
			gtkFileDialogSetInitialName = func(uintptr, string) {}
			gtkWindowPresent = func(uintptr) {}
			gtkFileDialogSave = func(dialog, _, cancellable, callback, id uintptr) {
				save = operation{dialog, cancellable, callback, id}
			}
			gtkFileDialogOpen = func(dialog, _, cancellable, callback, id uintptr) {
				open = operation{dialog, cancellable, callback, id}
			}
			gtkFileDialogSaveFinish = func(uintptr, uintptr, uintptr) uintptr {
				finished = append(finished, fileDialogSave)
				return 0
			}
			gtkFileDialogOpenFinish = func(uintptr, uintptr, uintptr) uintptr {
				finished = append(finished, fileDialogOpen)
				return 0
			}
			gCancellableCancel = func(cancellable uintptr) { cancelled = append(cancelled, cancellable) }
			gObjectUnref = func(object uintptr) { unrefs[object]++ }
			handlersOnce.Do(makeHandlers)

			old := &window{fileDialogs: map[uintptr]*gtkFileDialogPending{}}
			old.register(t)
			mgr := newFileManager(fileHost{
				activeOwner: func() (fileOwner, bool) { return fileOwner{id: 1}, true },
				openDialog: func(_ fileOwner, spec fileDialogSpec, done func(string, nativeui.EffectStatus)) fileDialogHandle {
					return old.openGTKFileDialog(100, spec, done)
				},
			})
			mgr.File(nativeui.FileRequest{Export: &files.Document{Name: "out", MediaType: "text/plain"}},
				func(nativeui.FileResult) { t.Error("torn-down file manager got an answer") })
			if save.callback == 0 {
				t.Fatal("save dialog did not open")
			}
			mgr.closeAll()
			delete(windows, old.id)
			if !slices.Equal(cancelled, []uintptr{save.cancellable}) || unrefs[save.dialog] != 1 ||
				unrefs[save.cancellable] != 1 || len(old.fileDialogs) != 0 {
				t.Errorf("teardown left native state: cancelled=%v unrefs=%v pending=%d", cancelled, unrefs, len(old.fileDialogs))
			}

			answers := 0
			var current *window
			if nextRun {
				current = &window{fileDialogs: map[uintptr]*gtkFileDialogPending{}}
				current.register(t)
				current.openGTKFileDialog(101, fileDialogSpec{Kind: fileDialogOpen}, func(string, nativeui.EffectStatus) { answers++ })
			}
			purego.SyscallN(save.callback, save.dialog, 0, save.id)
			if !slices.Equal(finished, []fileDialogKind{fileDialogSave}) || answers != 0 ||
				unrefs[save.dialog] != 1 || unrefs[save.cancellable] != 1 {
				t.Errorf("late save callback: finish=%v answers=%d unrefs=%v", finished, answers, unrefs)
			}
			if nextRun {
				if save.id == open.id || current.fileDialogs[open.id] == nil || unrefs[open.cancellable] != 0 {
					t.Errorf("late save callback consumed the next run's open dialog")
				}
				purego.SyscallN(open.callback, open.dialog, 0, open.id)
				if !slices.Equal(finished, []fileDialogKind{fileDialogSave, fileDialogOpen}) || answers != 1 ||
					len(current.fileDialogs) != 0 || unrefs[open.dialog] != 1 || unrefs[open.cancellable] != 1 {
					t.Errorf("current open callback: finish=%v answers=%d unrefs=%v pending=%d", finished, answers, unrefs, len(current.fileDialogs))
				}
			}
		})
	}
}
