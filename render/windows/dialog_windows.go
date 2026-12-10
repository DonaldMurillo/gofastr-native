package windows

import (
	"encoding/binary"
	"runtime"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

var taskDialogIndirect = comctl32.NewProc("TaskDialogIndirect")

// Task dialog button IDs. Keep Editing is IDCANCEL, so Esc and the close
// button keep editing.
const (
	idKeepEditing = 2 // IDCANCEL
	idKeepDraft   = 100
	idDiscard     = 101
)

// Ask shows the leave prompt as a task dialog over the window: Keep Draft
// (when the form has a draft), Discard, and Keep Editing, the order Windows
// apps use for Save, Don't Save and Cancel.
func (w *window) Ask(prompt nativeframe.LeavePrompt, answer func(choice string)) {
	w.menuPrompt = true
	w.invalidateNotificationMenu()
	w.syncAppMenu()
	defer func() {
		w.menuPrompt = false
		w.syncAppMenu()
	}()
	if w.ask != nil {
		answer(w.ask(prompt))
		return
	}
	type choice struct {
		id    int32
		label string
		value string
	}
	var choices []choice
	if prompt.KeepDraft != "" {
		choices = append(choices, choice{idKeepDraft, prompt.KeepDraft, "keep"})
	}
	choices = append(choices, choice{idDiscard, prompt.Discard, "discard"}, choice{idKeepEditing, prompt.KeepEditing, ""})
	defaultID := int32(idKeepEditing)
	if prompt.KeepDraft != "" {
		defaultID = idKeepDraft
	}

	var keep []*uint16 // strings the packed structures point to
	str := func(s string) uintptr {
		if s == "" {
			return 0
		}
		p := wide(s)
		keep = append(keep, p)
		return uintptr(unsafe.Pointer(p))
	}
	// TASKDIALOGCONFIG and TASKDIALOG_BUTTON are packed to 1 byte.
	var buttons packed
	for _, c := range choices {
		buttons.u32(uint32(c.id))
		buttons.ptr(str(c.label))
	}
	var config packed
	config.u32(0) // cbSize, set below
	config.ptr(w.dialogOwner())
	config.ptr(0)                            // hInstance
	config.u32(0x0008 | 0x1000 | 0x01000000) // ALLOW_DIALOG_CANCELLATION | POSITION_RELATIVE_TO_WINDOW | SIZE_TO_CONTENT
	config.u32(0)                            // common buttons
	config.ptr(str(w.app.Name))
	config.ptr(0) // main icon
	config.ptr(str(prompt.Title))
	config.ptr(str(prompt.Message))
	config.u32(uint32(len(choices)))
	config.ptr(uintptr(unsafe.Pointer(&buttons.b[0])))
	config.u32(uint32(defaultID))
	config.u32(0) // radio buttons
	config.ptr(0)
	config.u32(0)
	for range 8 { // verification, expanded texts, footer icon, footer, callback, callback data
		config.ptr(0)
	}
	config.u32(0) // cxWidth
	binary.LittleEndian.PutUint32(config.b, uint32(len(config.b)))

	var pressed int32
	result, _, _ := taskDialogIndirect.Call(uintptr(unsafe.Pointer(&config.b[0])), uintptr(unsafe.Pointer(&pressed)), 0, 0)
	runtime.KeepAlive(keep)
	runtime.KeepAlive(buttons.b)
	if result != 0 { // S_OK
		answer("")
		return
	}
	for _, c := range choices {
		if c.id == pressed {
			answer(c.value)
			return
		}
	}
	answer("")
}

// packed builds a C structure declared with #pragma pack(1).
type packed struct{ b []byte }

func (p *packed) u32(v uint32) { p.b = binary.LittleEndian.AppendUint32(p.b, v) }

func (p *packed) ptr(v uintptr) {
	if unsafe.Sizeof(v) == 8 {
		p.b = binary.LittleEndian.AppendUint64(p.b, uint64(v))
	} else {
		p.b = binary.LittleEndian.AppendUint32(p.b, uint32(v))
	}
}
