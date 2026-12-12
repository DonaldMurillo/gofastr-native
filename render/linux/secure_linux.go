package linux

import (
	"slices"
	"strings"
	"unsafe"

	"github.com/ebitengine/purego"
)

// The GTK entry buffer limits text to 65535 bytes including its terminator.
// One ASCII mask byte represents one rune of the form value.
const maxSecureRunes = 65534

var onSecureInsert, onSecureDelete, onSecureDraw uintptr

func makeSecureHandlers() {
	onSecureInsert = purego.NewCallback(func(editor uintptr, text *byte, size int32, pos *int32, id uintptr) {
		var f *fieldWidget
		if w := signalWindow(editor); w != nil {
			f = w.fieldByID(id)
		}
		if f != nil && f.writingMask {
			return
		}
		// Legacy AT-SPI reads GtkEditable directly and listens to its
		// insert-text signal. Stop the original emission before GTK's
		// default handler and the accessibility handlers see it.
		gSignalStopEmission(editor, "insert-text")
		if f == nil || f.spec.Disabled || f.spec.ReadOnly || size <= 0 {
			return
		}
		inserted := []rune(string(unsafe.Slice(text, size)))
		defer clear(inserted)
		inserted = inserted[:min(len(inserted), maxSecureRunes-len(f.secureValue))]
		if len(inserted) == 0 {
			return
		}
		index := clampSecurePosition(*pos, len(f.secureValue))
		f.secureValue = slices.Insert(f.secureValue, index, inserted...)
		*pos = int32(index)
		f.writingMask = true
		gtkEditableInsertText(editor, strings.Repeat("*", len(inserted)), int32(len(inserted)), pos)
		f.writingMask = false
	})
	onSecureDelete = purego.NewCallback(func(editor uintptr, start, end int32, id uintptr) {
		var f *fieldWidget
		if w := signalWindow(editor); w != nil {
			f = w.fieldByID(id)
		}
		if f != nil && f.writingMask {
			return
		}
		if f == nil || f.spec.Disabled || f.spec.ReadOnly || start < 0 || end < -1 {
			gSignalStopEmission(editor, "delete-text")
			return
		}
		last := clampSecurePosition(end, len(f.secureValue))
		if int(start) >= last {
			gSignalStopEmission(editor, "delete-text")
			return
		}
		f.secureValue = slices.Delete(f.secureValue, int(start), last)
	})
	onSecureDraw = purego.NewCallback(func(area, cairo uintptr, width, height int32, id uintptr) {
		w := signalWindow(area)
		if w == nil {
			return
		}
		f := w.fieldByID(id)
		if f == nil || !f.secure.visible() {
			return
		}
		// Draw glyphs without putting the value in an accessible widget or
		// a selectable buffer. The password entry stays masked throughout.
		layout := gtkWidgetCreatePangoLayout(f.secureEditor, string(f.secureValue))
		defer gObjectUnref(layout)
		pangoLayoutSetWidth(layout, width*1024) // PANGO_SCALE
		pangoLayoutSetEllipsize(layout, ellipsizeEnd)
		var textHeight int32
		pangoLayoutGetPixelSize(layout, nil, &textHeight)
		var color [4]float32
		gtkWidgetGetColor(f.secureEditor, &color)
		cairoSetSourceRGBA(cairo, float64(color[0]), float64(color[1]), float64(color[2]), float64(color[3]))
		cairoMoveTo(cairo, 0, float64(height-textHeight)/2)
		pangoCairoShowLayout(cairo, layout)
	})
}

func clampSecurePosition(pos int32, length int) int {
	if pos < 0 {
		return length
	}
	return min(int(pos), length)
}

func (f *fieldWidget) writeSecureValue(value string) {
	clear(f.secureValue)
	runes := []rune(value)
	f.secureValue = runes[:min(len(runes), maxSecureRunes)]
	clear(runes[len(f.secureValue):])
	mask := strings.Repeat("*", len(f.secureValue))
	if gtkEditableGetText(f.control) != mask {
		f.writingMask = true
		gtkEditableSetText(f.control, mask)
		f.writingMask = false
	}
}

func (w *window) buildSecureField(f *fieldWidget) {
	f.secure = newSecureFieldState(f.spec)
	f.control = gtkPasswordEntryNew()
	f.secureEditor = gtkEditableGetDelegate(f.control)
	w.connect(f.secureEditor, "preedit-changed", onPreeditChanged, 0)
	gtkWidgetSetHexpand(f.control, true)
	gtkTextSetInputHints(f.secureEditor, inputHintPrivate|inputHintNoSpellcheck|inputHintNoEmoji)
	gtkTextSetActivatesDefault(f.secureEditor, f.pane.index == paneSheet)
	if f.spec.Placeholder != "" {
		gtkTextSetPlaceholderText(f.secureEditor, f.spec.Placeholder)
		gtkAccessibleUpdateProperty(f.control, accessiblePlaceholder, f.spec.Placeholder, -1)
	}
	if f.spec.ReadOnly {
		gtkEditableSetEditable(f.control, false)
	}
	w.connect(f.secureEditor, "insert-text", onSecureInsert, f.id)
	w.connect(f.secureEditor, "delete-text", onSecureDelete, f.id)
	w.connect(f.secureEditor, "notify::has-focus", onFieldNotify, f.id<<fieldEventBits|fieldFocus)
	w.connect(f.control, "changed", onField, f.id<<fieldEventBits|fieldChanged)

	entry := gtkOverlayNew()
	gtkOverlaySetChild(entry, f.control)
	f.securePreview = gtkDrawingAreaNew()
	gtkWidgetSetCanTarget(f.securePreview, false)
	gtkWidgetSetMarginStart(f.securePreview, 9)
	gtkWidgetSetMarginEnd(f.securePreview, 9)
	gObjectSetData(f.securePreview, windowKey, w.id)
	gtkDrawingAreaSetDrawFunc(f.securePreview, onSecureDraw, f.id, 0)
	gtkOverlayAddOverlay(entry, f.securePreview)
	gtkWidgetSetHexpand(entry, true)

	f.reveal = gtkToggleButtonNew()
	gtkWidgetSetValign(f.reveal, alignCenter)
	gtkWidgetSetSensitive(f.reveal, f.secure.canToggle())
	w.applySecureVisibility(f)
	w.connect(f.reveal, "toggled", onField, f.id<<fieldEventBits|fieldReveal)
	f.outer = gtkBoxNew(orientationHorizontal, 6)
	gtkBoxAppend(f.outer, entry)
	gtkBoxAppend(f.outer, f.reveal)
}
