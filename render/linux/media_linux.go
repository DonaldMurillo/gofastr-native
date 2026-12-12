package linux

import (
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type mediaWidgets struct {
	scroller uintptr
	buttons  map[uintptr]string
	signals  []signalBinding
	idle     uint32
	pending  []mediaPicture
}

type mediaPicture struct {
	box, picture, button uintptr
	image                nativeui.Image
	detail               bool
}

// The controller reuses immutable media snapshots across edits and busy
// frames. Replace just the panel on a new snapshot, even if the item IDs
// match, since their destinations or bytes may have changed.
func (w *window) updateMedia(p *pane, previous content) {
	groups := p.shown.Media
	if len(groups) == 0 {
		p.removeMedia()
		return
	}
	if len(previous.Media) > 0 && &previous.Media[0] == &groups[0] && p.media != nil {
		if previous.Busy != p.shown.Busy {
			for button := range p.media.buttons {
				gtkWidgetSetSensitive(button, !p.shown.Busy)
			}
		}
		return
	}
	p.removeMedia()
	m := &mediaWidgets{scroller: gtkScrolledWindowNew(), buttons: make(map[uintptr]string)}
	p.media = m
	box := gtkBoxNew(orientationVertical, 8)
	margins(box, 4, 4)
	gtkScrolledWindowSetPolicy(m.scroller, policyNever, policyAutomatic)
	gtkScrolledWindowSetChild(m.scroller, box)
	gtkWidgetSetVexpand(m.scroller, true)
	gtkAccessibleUpdateProperty(m.scroller, accessibleLabel, "Attachments and previews", -1)
	gtkBoxAppend(p.box, m.scroller)

	appendItem := func(child uintptr, key, name string, linked bool) uintptr {
		var button uintptr
		if linked {
			button = gtkButtonNew()
			gtkButtonSetChild(button, child)
			gtkAccessibleUpdateProperty(button, accessibleLabel, name, -1)
			gtkWidgetSetSensitive(button, !p.shown.Busy)
			m.buttons[button] = key
			id := w.connect(button, "clicked", onCollection, collectionData(p, collectionMediaOpen))
			m.signals = append(m.signals, signalBinding{button, id})
			child = button
		}
		gtkBoxAppend(box, child)
		return button
	}
	file := func(f nativeframe.MediaFileView) {
		row := gtkBoxNew(orientationHorizontal, 12)
		gtkBoxAppend(row, gtkImageNewFromIconName(Icons[f.Icon]))
		labels := gtkBoxNew(orientationVertical, 2)
		gtkWidgetSetHexpand(labels, true)
		gtkBoxAppend(labels, mediaLabel(f.Name))
		detail := mediaLabel(f.Detail)
		gtkWidgetAddCSSClass(detail, "dim-label")
		gtkBoxAppend(labels, detail)
		gtkBoxAppend(row, labels)
		appendItem(row, f.Key, f.Name+", "+f.Detail, f.Linked)
	}
	for _, group := range groups {
		preview := group.Preview
		if preview != nil {
			file(preview.File)
			if preview.Caption != "" {
				gtkBoxAppend(box, mediaLabel(preview.Caption))
			}
		}
		for i, img := range group.Images {
			holder := gtkBoxNew(orientationVertical, 4)
			picture := gtkPictureNew()
			gtkPictureSetAlternativeText(picture, img.Picture.Alt)
			gtkWidgetSetHalign(picture, alignCenter)
			gtkBoxAppend(holder, picture)
			button := appendItem(holder, img.Key, img.Picture.Alt, img.Linked)
			m.pending = append(m.pending, mediaPicture{
				box: holder, picture: picture, button: button,
				image: img.Picture, detail: preview != nil && i == 0,
			})
		}
		for _, f := range group.Files {
			file(f)
		}
		if preview == nil {
			continue
		}
		if preview.Notice != "" {
			gtkBoxAppend(box, mediaLabel(preview.Notice))
		}
		if preview.Text != "" {
			title := mediaLabel(preview.Title)
			gtkWidgetAddCSSClass(title, "heading")
			gtkBoxAppend(box, title)
			body := mediaLabel(preview.Text)
			gtkLabelSetSelectable(body, true)
			gtkBoxAppend(box, body)
		}
	}
	if len(m.pending) != 0 {
		m.idle = gIdleAdd(onMediaImage, w.id<<1|uintptr(p.index))
	}
}

func mediaLabel(text string) uintptr {
	l := wrapped(text)
	gtkLabelSetWrapMode(l, pangoWrapWordChar)
	return l
}

// Decode one bounded JPEG between GTK events. GBytes copies the pixels
// before the call returns. The picture owns the texture after assignment.
func loadMediaImage(index uintptr) uintptr {
	w := windows[index>>1]
	if w == nil {
		return sourceRemove
	}
	p := w.pane(index & 1)
	if p == nil || p.media == nil || len(p.media.pending) == 0 {
		return sourceRemove
	}
	m := p.media
	item := m.pending[0]
	m.pending = m.pending[1:]
	if pixels := mediaPixels(item.image, item.detail); pixels != nil {
		const rgbaPremultiplied = 2 // GDK_MEMORY_R8G8B8A8_PREMULTIPLIED
		size := pixels.Bounds().Size()
		data := gBytesNew(&pixels.Pix[0], uintptr(len(pixels.Pix)))
		texture := gdkMemoryTextureNew(int32(size.X), int32(size.Y), rgbaPremultiplied, data, uintptr(pixels.Stride))
		gBytesUnref(data)
		gtkPictureSetPaintable(item.picture, texture)
		gObjectUnref(texture)
	} else {
		fallback := item.image.Alt + " (preview unavailable)"
		gtkWidgetSetVisible(item.picture, false)
		gtkBoxAppend(item.box, mediaLabel(fallback))
		if item.button != 0 {
			gtkAccessibleUpdateProperty(item.button, accessibleLabel, fallback, -1)
		}
	}
	if len(m.pending) > 0 {
		return sourceContinue
	}
	m.idle, m.pending = 0, nil
	return sourceRemove
}

// After GtkWindow destruction the children may already be gone. Cancel
// the idle source without dereferencing any borrowed widget handles.
func (p *pane) retireMedia() {
	if p != nil && p.media != nil {
		if p.media.idle != 0 {
			gSourceRemove(p.media.idle)
		}
		p.media = nil
	}
}

func (p *pane) removeMedia() {
	if m := p.media; m != nil {
		p.retireMedia()
		disconnectSignals(&m.signals)
		gtkBoxRemove(p.box, m.scroller)
	}
}
