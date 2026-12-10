package windows

import (
	"image"
	"image/draw"
	"unsafe"
)

var stretchDIBits = gdi32.NewProc("StretchDIBits")

type bitmapInfoHeader struct {
	size                             uint32
	width, height                    int32
	planes, bits                     uint16
	compression, imageSize           uint32
	xPixelsPerMeter, yPixelsPerMeter int32
	colorsUsed, colorsImportant      uint32
}

func (w *window) paintMedia(hwnd uintptr, msg uint32, dc uintptr, item *mediaControl) {
	var paint paintStruct
	if msg == wmPaint {
		dc, _, _ = beginPaint.Call(hwnd, uintptr(unsafe.Pointer(&paint)))
		defer endPaint.Call(hwnd, uintptr(unsafe.Pointer(&paint)))
	}
	area := clientRect(hwnd)
	if item != nil {
		w.drawMediaCard(dc, area, item, false, false)
		return
	}
	w.fill(dc, area, w.colors.layer)
	if focused() == hwnd {
		w.ring(dc, area, w.px(4))
	}
}

func (w *window) drawMediaCard(dc uintptr, area rect, item *mediaControl, pressed, hot bool) {
	if item == nil || area.width() == 0 || area.height() == 0 {
		return
	}
	w.fill(dc, area, w.colors.layer)
	fill, border := w.colors.layer, w.colors.stroke
	switch {
	case pressed:
		fill = w.colors.pressed
	case hot:
		fill = w.colors.hover
	}
	if item.spec.linked {
		border = w.colors.secondary
	}
	w.roundRect(dc, area, fill, border, w.px(4))
	content := inset(area, w.px(10), w.px(4))
	const line = dtVCenter | dtSingleLine | dtEndEllipsis
	if item.spec.kind == mediaImage {
		caption := content
		caption.Top = caption.Bottom - int32(w.lineHeight(w.fonts.caption))
		w.text(dc, item.spec.title, caption, w.fonts.caption, w.colors.text, line)
		content.Bottom = caption.Top - int32(w.px(4))
		if !w.drawMediaImage(dc, content, item) {
			w.text(dc, "Image preview is unavailable.", content, w.fonts.body, w.colors.text, line|dtCenter)
		}
		return
	}
	if item.spec.glyph != 0 {
		glyph := content
		glyph.Right = glyph.Left + int32(w.px(28))
		w.text(dc, string(item.spec.glyph), glyph, w.fonts.iconSmall, w.colors.text, line|dtCenter)
		content.Left = glyph.Right + int32(w.px(6))
	}
	title, detail := content, content
	title.Bottom = title.Top + int32(content.height()/2)
	detail.Top = title.Bottom
	w.text(dc, item.spec.title, title, w.fonts.body, w.colors.text, line)
	w.text(dc, item.spec.detail, detail, w.fonts.caption, w.colors.secondary, line)
}

func (w *window) drawMediaImage(dc uintptr, area rect, item *mediaControl) bool {
	if area.width() <= 0 || area.height() <= 0 {
		return false
	}
	preview := item.spec.image.Picture
	if !item.decoded {
		item.decoded = true
		if src, err := preview.Decode(); err == nil {
			pixels := image.NewRGBA(image.Rect(0, 0, preview.Width, preview.Height))
			draw.Draw(pixels, pixels.Bounds(), src, src.Bounds().Min, draw.Src)
			// A 32-bit BI_RGB DIB stores its channels in BGR order.
			for i := 0; i < len(pixels.Pix); i += 4 {
				pixels.Pix[i], pixels.Pix[i+2] = pixels.Pix[i+2], pixels.Pix[i]
			}
			item.pixels = pixels.Pix
		}
	}
	if len(item.pixels) == 0 {
		return false
	}
	scale := min(float64(area.width())/float64(preview.Width), float64(area.height())/float64(preview.Height), 1)
	width, height := max(1, int(scale*float64(preview.Width))), max(1, int(scale*float64(preview.Height)))
	x := int(area.Left) + (area.width()-width)/2
	y := int(area.Top) + (area.height()-height)/2
	info := bitmapInfoHeader{width: int32(preview.Width), height: -int32(preview.Height), planes: 1, bits: 32}
	info.size = uint32(unsafe.Sizeof(info))
	result, _, _ := stretchDIBits.Call(dc, uintptr(x), uintptr(y), uintptr(width), uintptr(height),
		0, 0, uintptr(preview.Width), uintptr(preview.Height), uintptr(unsafe.Pointer(&item.pixels[0])),
		uintptr(unsafe.Pointer(&info)), 0, 0x00cc0020) // DIB_RGB_COLORS, SRCCOPY
	return int32(result) > 0
}
