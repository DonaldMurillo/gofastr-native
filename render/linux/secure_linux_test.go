package linux

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/ebitengine/purego"
	"github.com/godbus/dbus/v5"
)

type gtkAccessibleRef struct {
	Bus  string
	Path dbus.ObjectPath
}

// Run on an isolated X11 display and session bus with GTK and AT-SPI:
// xvfb-run -a dbus-run-session -- env GOWORK=off GTK_A11Y=atspi GOFASTR_GTK_TEST=1 go test ./render/linux -run TestGTKSecureField
func TestGTKSecureField(t *testing.T) {
	if os.Getenv("GOFASTR_GTK_TEST") != "1" {
		t.Skip("requires an isolated GTK display and AT-SPI bus")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := loadGTK(); err != nil {
		t.Fatal(err)
	}
	lib, err := purego.Dlopen(gtkLibrary, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	var init func() bool
	var iterate func(uintptr, bool) bool
	var newWindow func() uintptr
	var delegate func(uintptr) uintptr
	var selectRegion func(uintptr, int32, int32)
	var insertText func(uintptr, string, int32, *int32)
	var deleteText func(uintptr, int32, int32)
	var activateAction func(uintptr, string, uintptr) bool
	var getClipboard func(uintptr) uintptr
	var setClipboard func(uintptr, string)
	var getClipboardContent func(uintptr) uintptr
	purego.RegisterLibFunc(&init, lib, "gtk_init_check")
	purego.RegisterLibFunc(&iterate, lib, "g_main_context_iteration")
	purego.RegisterLibFunc(&newWindow, lib, "gtk_window_new")
	purego.RegisterLibFunc(&delegate, lib, "gtk_editable_get_delegate")
	purego.RegisterLibFunc(&selectRegion, lib, "gtk_editable_select_region")
	purego.RegisterLibFunc(&insertText, lib, "gtk_editable_insert_text")
	purego.RegisterLibFunc(&deleteText, lib, "gtk_editable_delete_text")
	purego.RegisterLibFunc(&activateAction, lib, "gtk_widget_activate_action_variant")
	purego.RegisterLibFunc(&getClipboard, lib, "gtk_widget_get_clipboard")
	purego.RegisterLibFunc(&setClipboard, lib, "gdk_clipboard_set_text")
	purego.RegisterLibFunc(&getClipboardContent, lib, "gdk_clipboard_get_content")
	if !init() {
		t.Fatal("GTK could not open the test display")
	}
	handlersOnce.Do(makeHandlers)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	session, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var address string
	if err := session.Object("org.a11y.Bus", "/org/a11y/bus").CallWithContext(ctx, "org.a11y.Bus.GetAddress", 0).Store(&address); err != nil {
		t.Fatal(err)
	}
	bus, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	const accessible = "org.a11y.atspi.Accessible"
	const text = "org.a11y.atspi.Text"
	const textChanged = "org.a11y.atspi.Event.Object.TextChanged"
	events := make(chan *dbus.Signal, 32)
	bus.Signal(events)
	if err := bus.AddMatchSignal(dbus.WithMatchInterface("org.a11y.atspi.Event.Object"), dbus.WithMatchMember("TextChanged")); err != nil {
		t.Fatal(err)
	}
	registry := bus.Object("org.a11y.atspi.Registry", "/org/a11y/atspi/registry")
	if err := registry.CallWithContext(ctx, "org.a11y.atspi.Registry.RegisterEvent", 0, "object:text-changed").Err; err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = registry.Call("org.a11y.atspi.Registry.DeregisterEvent", 0, "object:text-changed").Err
	}()

	p := &pane{form: &formWidgets{}}
	w := &window{main: p, controller: &nativeframe.Controller{}, win: newWindow()}
	w.register(t)
	defer func() {
		w.clearSecureFields(p)
		gtkWindowDestroy(w.win)
		delete(windows, w.id)
	}()
	const fieldName = "Secure field fixture"
	f := w.newField(p, field{Key: "secret", Kind: nativeui.FieldSecureText, Label: fieldName, Full: true})
	p.form.fields = []*fieldWidget{f}
	gtkWindowSetChild(w.win, f.outer)
	gtkWindowPresent(w.win)
	editor := delegate(f.control)

	// Keep servicing GTK on its own thread while the AT-SPI peer makes calls.
	call := func(peer dbus.BusObject, method string, args ...any) *dbus.Call {
		done := make(chan *dbus.Call, 1)
		go func() { done <- peer.CallWithContext(ctx, method, 0, args...) }()
		for {
			select {
			case result := <-done:
				return result
			case <-ctx.Done():
				t.Fatalf("AT-SPI call %s timed out", method)
			default:
				iterate(0, false)
				time.Sleep(time.Millisecond)
			}
		}
	}
	var find func(gtkAccessibleRef) gtkAccessibleRef
	find = func(ref gtkAccessibleRef) gtkAccessibleRef {
		obj := bus.Object(ref.Bus, ref.Path)
		var name dbus.Variant
		if err := call(obj, "org.freedesktop.DBus.Properties.Get", accessible, "Name").Store(&name); err == nil && name.Value() == fieldName {
			return ref
		}
		var children []gtkAccessibleRef
		if err := call(obj, accessible+".GetChildren").Store(&children); err != nil {
			t.Fatal(err)
		}
		for _, child := range children {
			if got := find(child); got.Bus != "" {
				return got
			}
		}
		return gtkAccessibleRef{}
	}
	root := gtkAccessibleRef{"org.a11y.atspi.Registry", "/org/a11y/atspi/accessible/root"}
	var ref gtkAccessibleRef
	for ref.Bus == "" {
		ref = find(root)
	}
	peer := bus.Object(ref.Bus, ref.Path)

	assertPrivate := func(state, secret string) {
		t.Helper()
		length := utf8.RuneCountInString(secret)
		var contents string
		if err := call(peer, text+".GetText", int32(0), int32(length)).Store(&contents); err != nil {
			t.Fatal(err)
		}
		if strings.ContainsAny(contents, secret) || utf8.RuneCountInString(contents) != length {
			t.Errorf("%s AT-SPI text = %q", state, contents)
		}
		var first int32
		if err := call(peer, text+".GetCharacterAtOffset", int32(0)).Store(&first); err != nil {
			t.Fatal(err)
		}
		if strings.ContainsRune(secret, rune(first)) {
			t.Errorf("%s AT-SPI exposed the first character", state)
		}
		const passwordTextRole = 40 // ATSPI_ROLE_PASSWORD_TEXT
		var role uint32
		if err := call(peer, accessible+".GetRole").Store(&role); err != nil || role != passwordTextRole {
			t.Errorf("%s AT-SPI role = %d, want password text role %d, error = %v", state, role, passwordTextRole, err)
		}
		clipboard := getClipboard(f.control)
		setClipboard(clipboard, "clipboard fixture")
		before := getClipboardContent(clipboard)
		selectRegion(editor, 0, -1)
		for _, action := range []string{"clipboard.copy", "clipboard.cut"} {
			activateAction(editor, action, 0)
			if getClipboardContent(clipboard) != before || w.read(f) != secret {
				t.Errorf("%s %s changed the clipboard or field value", state, action)
			}
		}
	}

	const secret = "λ界9"
	var position int32
	insertText(editor, secret, -1, &position)
	if got := w.read(f); got != secret || position != 3 {
		t.Fatalf("insert read %q at %d, want %q at 3", got, position, secret)
	}
	assertPrivate("masked", secret)
	gtkToggleButtonSetActive(f.reveal, true)
	if !f.secure.visible() {
		t.Fatal("show toggle did not reveal the field")
	}
	assertPrivate("revealed", secret)
	deleteText(editor, 1, 2)
	if f.secure.visible() {
		t.Error("editing did not re-mask the field")
	}
	position = 1
	insertText(editor, "ç", -1, &position)
	if got := w.read(f); got != "λç9" || position != 2 {
		t.Errorf("replacement read %q at %d, want %q at 2", got, position, "λç9")
	}
	assertPrivate("edited", "λç9")

	seen := map[string]int{}
	for seen["insert"] < 2 || seen["delete"] < 1 {
		select {
		case event := <-events:
			if event.Path != ref.Path || event.Name != textChanged {
				continue
			}
			if strings.ContainsAny(fmt.Sprint(event.Body[3]), "λ界9ç") {
				t.Errorf("AT-SPI text event contained plaintext: %v", event.Body)
			}
			seen[event.Body[0].(string)]++
		case <-ctx.Done():
			t.Fatalf("AT-SPI text events received: %v", seen)
		}
	}
	if !w.focusForm(p, f.spec.Key) || w.focusedField(p, gtkWindowGetFocus(w.win)) != f.spec.Key {
		t.Error("password entry did not accept form focus")
	}
	gtkToggleButtonSetActive(f.reveal, true)
	w.reconciling = true
	w.write(f, "新版")
	w.reconciling = false
	if f.secure.visible() || w.read(f) != "新版" {
		t.Error("reset did not store the new value and re-mask the field")
	}
	assertPrivate("reset", "新版")
	gtkToggleButtonSetActive(f.reveal, true)
	w.clearSecureFields(p)
	if w.read(f) != "" || gtkEditableGetText(f.control) != "" || f.secure.visible() {
		t.Error("clearing the form left secure field data behind")
	}
}
