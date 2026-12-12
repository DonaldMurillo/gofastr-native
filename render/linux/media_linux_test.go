package linux

import (
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/ebitengine/purego"
)

func TestGTKAttachmentPreviews(t *testing.T) {
	if os.Getenv("GOFASTR_GTK_TEST") != "1" {
		t.Skip("requires an isolated display with GOFASTR_GTK_TEST=1")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := loadGTK(); err != nil {
		t.Fatal(err)
	}
	handlersOnce.Do(makeHandlers)
	lib, err := purego.Dlopen(gtkLibrary, purego.RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	var register func(app, cancellable, failure uintptr) bool
	var iterate func(context uintptr, block bool) bool
	var emit func(widget uintptr, name string)
	var paintable func(uintptr) uintptr
	var findSource func(context uintptr, id uint32) uintptr
	var width func(texture uintptr) int32
	var text, alt func(widget uintptr) string
	var selectable, sensitive func(widget uintptr) bool
	purego.RegisterLibFunc(&register, lib, "g_application_register")
	purego.RegisterLibFunc(&iterate, lib, "g_main_context_iteration")
	purego.RegisterLibFunc(&emit, lib, "g_signal_emit_by_name")
	purego.RegisterLibFunc(&paintable, lib, "gtk_picture_get_paintable")
	purego.RegisterLibFunc(&width, lib, "gdk_texture_get_width")
	purego.RegisterLibFunc(&alt, lib, "gtk_picture_get_alternative_text")
	purego.RegisterLibFunc(&text, lib, "gtk_label_get_text")
	purego.RegisterLibFunc(&selectable, lib, "gtk_label_get_selectable")
	purego.RegisterLibFunc(&sensitive, lib, "gtk_widget_get_sensitive")
	purego.RegisterLibFunc(&findSource, lib, "g_main_context_find_source_by_id")
	app, _ := mediaTestApp(t)
	w := &window{app: app, dir: t.TempDir(), wantTab: -1, gapp: gtkApplicationNew(nil, 0),
		timers: map[uintptr]uint32{}, afterRuns: map[uintptr]func(){}, dialogs: map[uintptr]func(int){}}
	defer gObjectUnref(w.gapp)
	connect(w.gapp, "activate", onActivate, 0)
	if !register(w.gapp, 0, 0) {
		t.Fatal("could not register GTK application")
	}
	w.controller = nativeframe.NewController(renderer, app, gtkCollectionSurface{window: w, t: t}, func(work func() func()) { work()() })
	current = w
	defer func() {
		w.teardownPane(w.main)
		gtkWindowDestroy(w.win)
		gObjectUnref(w.main.box)
		current = nil
		gApplicationRun(w.gapp, 0, 0)
		if err := w.controller.Shutdown(); err != nil {
			t.Error(err)
		}
	}()
	w.activate()
	checkImage := func(m *mediaWidgets, want int32) {
		t.Helper()
		if m == nil || len(m.pending) != 1 || m.idle == 0 {
			t.Fatal("missing scheduled picture")
		}
		picture := m.pending[0].picture
		for deadline := time.Now().Add(3 * time.Second); m.idle != 0 && time.Now().Before(deadline); {
			iterate(0, false)
		}
		if texture := paintable(picture); texture == 0 || width(texture) != want || alt(picture) != "Red sky" {
			t.Fatalf("missing %d-pixel picture or alternative text", want)
		}
	}
	button := func(p *pane, key string) uintptr {
		t.Helper()
		for widget, target := range p.media.buttons {
			if target == key {
				return widget
			}
		}
		t.Fatalf("missing button for %s", key)
		return 0
	}
	p := w.main
	checkImage(p.media, 128)
	file := button(p, "component/files/file/agenda")
	gObjectRef(file)
	defer gObjectUnref(file)
	field := p.form.fields[0].control
	gtkEditableSetText(field, "Unsaved")
	if file != button(p, "component/files/file/agenda") || !gtkWidgetGrabFocus(file) {
		t.Fatal("typing replaced the attachment button or it cannot take focus")
	}
	w.dialogs[1] = func(int) {}
	emit(file, "clicked")
	delete(w.dialogs, 1)
	if w.sheet != nil {
		t.Fatal("opened an attachment behind a dialog")
	}
	emit(file, "clicked")
	if w.sheet == nil || sensitive(file) || w.sheet.pane.shown.Route != "/agenda" {
		t.Fatal("attachment did not open a modal sheet")
	}
	sheet := w.sheet.pane
	checkImage(sheet.media, 640)
	// The last child of the panel is the plain, selectable source.
	body := gtkWidgetGetFirstChild(gtkWidgetGetFirstChild(sheet.media.scroller))
	body = gtkWidgetGetFirstChild(body)
	for gtkWidgetGetNextSibling(body) != 0 {
		body = gtkWidgetGetNextSibling(body)
	}
	if text(body) != previewText || !selectable(body) {
		t.Fatal("preview text changed or cannot be selected")
	}
	emit(file, "clicked")
	if w.controller.Depth() != 2 {
		t.Fatal("the covered editor accepted a click")
	}
	emit(button(sheet, "component/detail/image/sun"), "clicked")
	if w.sheet.pane != sheet || sheet.shown.Route != "/photo" || len(sheet.media.buttons) != 0 {
		t.Fatal("image did not push a read-only preview in the same sheet")
	}
	checkImage(sheet.media, 640)
	w.controller.Back()
	if sheet.shown.Route != "/agenda" || sheet.media.idle == 0 {
		t.Fatal("expected a new pending preview after Back")
	}
	idle := sheet.media.idle
	w.controller.Action(sheet.shown.Level, "remove")
	if w.sheet != nil || sheet.media != nil || findSource(0, idle) != 0 || p.media != nil || p.form.fields[0].control != field || gtkEditableGetText(field) != "Unsaved" {
		t.Fatal("removal did not retire the media and preserve the editor")
	}
	emit(file, "clicked")
	if w.sheet != nil {
		t.Fatal("removed button opened a sheet")
	}

	// A JPEG header can be intact even when the image data is truncated.
	// The failed item must leave the next decode scheduled.
	bad := mediaPhoto(t)
	bad.Data = bad.Data[:len(bad.Data)-100]
	next := p.shown
	next.Media = []nativeframe.MediaView{{Images: []nativeframe.MediaImageView{{Picture: bad}, {Picture: mediaPhoto(t)}}}}
	w.drawPane(p, next, w.win, 0)
	first := p.media.pending[0].picture
	for deadline := time.Now().Add(3 * time.Second); len(p.media.pending) == 2 && time.Now().Before(deadline); {
		iterate(0, false)
	}
	if gtkWidgetGetVisible(first) || paintable(first) != 0 || text(gtkWidgetGetNextSibling(first)) != "Red sky (preview unavailable)" {
		t.Fatal("truncated JPEG did not fall back to its alternative text")
	}
	checkImage(p.media, 128)
}
