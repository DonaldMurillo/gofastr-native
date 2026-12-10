package windows

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestWin32SecureTextField(t *testing.T) {
	usePrivateTestDesktop(t)
	const route, sample = "/gallery/secure-text", "blue kite"
	app := App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop, Root: gallerynative.Root}
	app.Command = func(encoded string) (string, error) {
		var cmd nativeui.Command
		if err := json.Unmarshal([]byte(encoded), &cmd); err != nil {
			return "", err
		}
		if _, exists := cmd.Values["sample"]; exists && cmd.Kind != "action" {
			t.Errorf("the secure field was sent with %s", cmd.Kind)
		}
		return gallerynative.Command(encoded)
	}
	w := openTestWindow(t, app)
	t.Cleanup(func() { _ = w.controller.Shutdown() })
	open := func() *pane {
		t.Helper()
		root := w.controller.Frame(true).Panes[0]
		index := slices.IndexFunc(root.List.Rows, func(row nativeframe.RowView) bool { return row.Title == "Secure text field" })
		if index < 0 {
			t.Fatal("the Gallery row is missing")
		}
		w.controller.OpenRow(0, index)
		pump(t, w)
		p := w.panes[len(w.frame.Panes)-1]
		if p.form == nil || p.view.Route != route {
			t.Fatal("the secure form did not open")
		}
		return p
	}
	const wmChar, wmCut, wmCopy, emGetPasswordChar = 0x0102, 0x0300, 0x0301, 0x00d2
	p := open()
	edit := control(t, p, "sample")
	style, _, _ := getWindowLong.Call(edit, gwlStyle)
	mask := send(edit, emGetPasswordChar, 0, 0)
	if style&esPassword == 0 || mask == 0 {
		t.Fatal("the native edit control has no password mask")
	}
	submit := func(p *pane) {
		t.Helper()
		send(w.hwnd, wmCommand, uintptr(p.primary.id), p.primary.hwnd)
		pump(t, w)
	}
	submit(p)
	if problem := p.form.fields[0].problem; !shown(problem) || windowText(problem) != "Required." {
		t.Fatal("an empty submit did not show a required-field error")
	}
	for _, char := range sample {
		send(edit, wmChar, uintptr(char), 1)
	}
	send(edit, 0x00b1, 0, ^uintptr(0)) // EM_SETSEL
	send(edit, wmCopy, 0, 0)
	send(edit, wmCut, 0, 0)
	send(edit, wmChar, 0x18, 1) // Ctrl+X
	send(edit, emSetPasswordChar, 0, 0)
	if send(edit, emGetPasswordChar, 0, 0) != mask || windowText(edit) != sample {
		t.Fatal("a cut or reveal command changed the secure edit")
	}
	checkControlUIA(t, w, edit, func(el *uiaObject) error {
		if err := el.check("Sample text (required)", uiaEdit, 1); err != nil {
			return err
		}
		// IUIAutomationElement::GetCurrentPropertyValue(30019, &variant).
		var password struct {
			kind  uint16
			_     [3]uint16
			value uint64
			_     uint64
		}
		if err := el.call(10, 30019, uintptr(unsafe.Pointer(&password))); err != nil || password.kind != 11 || uint16(password.value) == 0 {
			return fmt.Errorf("UI Automation did not mark the input as a password: %v", err)
		}
		if value, err := el.pattern(uiaValueID); err == nil {
			defer value.call(uiaRelease)
			if text, err := value.string(uiaValue); err == nil && text != "" {
				return fmt.Errorf("UI Automation exposed text for the native password edit")
			}
		}
		return nil
	})
	setText(control(t, p, "note"), "draft note")
	w.ask = func(nativeframe.LeavePrompt) string { return "keep" }
	w.act().Back()
	pump(t, w)
	if w.controller.Depth() != 1 {
		t.Fatal("keeping the note draft did not close the form")
	}
	if live, _, _ := user32.NewProc("IsWindow").Call(edit); live != 0 {
		t.Fatal("the old secure control is still alive")
	}
	p = open()
	edit = control(t, p, "sample")
	if windowText(edit) != "" || windowText(control(t, p, "note")) != "draft note" {
		t.Fatal("the note draft did not restore independently of the secure field")
	}
	setText(edit, sample)
	submit(p)
	if w.frame.Status != "Sample received." || windowText(edit) != "" {
		t.Fatal("the action did not receive and clear the sample")
	}
	for _, spec := range []nativeframe.FieldView{
		{Kind: nativeui.FieldSecureText, ReadOnly: true},
		{Kind: nativeui.FieldSecureText, ReadOnly: true, Disabled: true},
	} {
		control := w.fieldControl(&fieldControl{field: spec})
		if spec.Disabled {
			enableWindow.Call(control, 0)
		}
		style, _, _ := getWindowLong.Call(control, gwlStyle)
		send(control, wmChar, 'a', 1)
		if style&esReadOnly == 0 || isWindowEnabled(control) == spec.Disabled || windowText(control) != "" {
			t.Fatal("a disabled or read-only secure control accepted input")
		}
		destroyWindow.Call(control)
	}
}
