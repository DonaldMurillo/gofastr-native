package windows

import (
	"os"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

var (
	findWindowEx             = user32.NewProc("FindWindowExW")
	getWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
)

// inDialog waits for this process's dialog window and calls act with it,
// so a test can answer a real modal dialog.
func inDialog(act func(dialog uintptr)) {
	go func() {
		for range 400 {
			time.Sleep(25 * time.Millisecond)
			for d := uintptr(0); ; {
				d, _, _ = findWindowEx.Call(0, d, uintptr(unsafe.Pointer(wide("#32770"))), 0)
				if d == 0 {
					break
				}
				var pid uint32
				getWindowThreadProcessID.Call(d, uintptr(unsafe.Pointer(&pid)))
				if int(pid) == os.Getpid() {
					act(d)
					return
				}
			}
		}
	}()
}

// A refused answer comes back with a warning footer; the task dialog
// shows it, and the chosen radio button is the answer.
func TestTaskDialogAnswers(t *testing.T) {
	_, w, _ := setup(t)
	view := nativeframe.PresentView{Title: "Install", Message: "Choose a device.", Warning: "Choose a device first.",
		Buttons: []nativeframe.ChoiceView{{ID: "install", Label: "Install"}, {ID: "", Label: "Cancel"}}, Default: 0, Cancellable: true,
		Options: []nativeframe.SelectionView{{ID: "a", Label: "Phone"}, {ID: "b", Label: "Tablet"}, {ID: "c", Label: "Watch · Offline", Disabled: true}}}
	inDialog(func(d uintptr) {
		postMessage.Call(d, 0x0400+110, uintptr(idOption+1), 0) // TDM_CLICK_RADIO_BUTTON
		postMessage.Call(d, 0x0400+102, uintptr(idChoice), 0)   // TDM_CLICK_BUTTON
	})
	var choice string
	var selected []string
	w.Present(view, func(c string, s []string) { choice, selected = c, s })
	if choice != "install" || !slices.Equal(selected, []string{"b"}) {
		t.Fatalf("answer %q %v", choice, selected)
	}
}

// Several options show as check boxes; the checked ones are the answer.
func TestCheckDialogAnswers(t *testing.T) {
	_, w, _ := setup(t)
	view := nativeframe.PresentView{Title: "Colors", Warning: "Pick at most two.", Multiple: true, Picked: []string{"red"},
		Buttons: []nativeframe.ChoiceView{{ID: "ok", Label: "Choose"}, {ID: "", Label: "Cancel"}}, Default: 0, Cancellable: true,
		Options: []nativeframe.SelectionView{{ID: "red", Label: "Red"}, {ID: "green", Label: "Green"}, {ID: "gray", Label: "Gray", Disabled: true}}}
	inDialog(func(d uintptr) {
		green, _, _ := getDlgItem.Call(d, uintptr(idOption+1))
		send(green, bmSetCheckDialog, 1, 0)
		postMessage.Call(d, wmCommand, uintptr(idChoice), 0)
	})
	var choice string
	var selected []string
	w.Present(view, func(c string, s []string) { choice, selected = c, s })
	if choice != "ok" || !slices.Equal(selected, []string{"red", "green"}) {
		t.Fatalf("answer %q %v", choice, selected)
	}

	// Escape cancels with the cancel choice.
	inDialog(func(d uintptr) { postMessage.Call(d, wmCommand, 2, 0) }) // IDCANCEL
	w.Present(view, func(c string, s []string) { choice = c })
	if choice != "" {
		t.Fatalf("cancel answered %q", choice)
	}
}
