package windows

import (
	"image"
	"image/draw"
	"syscall"
	"unsafe"
)

var (
	createMemoryDC = gdi32.NewProc("CreateCompatibleDC")
	createDIB      = gdi32.NewProc("CreateDIBSection")
	deleteDC       = gdi32.NewProc("DeleteDC")
	stretchBlt     = gdi32.NewProc("StretchBlt")
)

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
	if !item.decoded {
		item.loadBitmap(dc)
	}
	if item.bitmap == 0 {
		return false
	}
	source, _, _ := createMemoryDC.Call(dc)
	if source == 0 {
		return false
	}
	defer deleteDC.Call(source)
	old, _, _ := selectObject.Call(source, item.bitmap)
	if old == 0 {
		return false
	}
	defer selectObject.Call(source, old)
	width, height := item.bitmapSize.X, item.bitmapSize.Y
	scale := min(float64(area.width())/float64(width), float64(area.height())/float64(height), 1)
	drawWidth, drawHeight := max(1, int(scale*float64(width))), max(1, int(scale*float64(height)))
	x := int(area.Left) + (area.width()-drawWidth)/2
	y := int(area.Top) + (area.height()-drawHeight)/2
	result, _, _ := stretchBlt.Call(dc, uintptr(x), uintptr(y), uintptr(drawWidth), uintptr(drawHeight),
		source, 0, 0, uintptr(width), uintptr(height), 0x00cc0020) // SRCCOPY
	return result != 0
}

func (item *mediaControl) loadBitmap(dc uintptr) {
	item.decoded = true
	var src image.Image
	if item.spec.page != nil {
		src = item.spec.page.bitmap
	} else {
		src, _ = item.spec.image.Picture.Decode()
	}
	if src == nil {
		return
	}
	size := src.Bounds().Size()
	info := bitmapInfoHeader{width: int32(size.X), height: -int32(size.Y), planes: 1, bits: 32}
	info.size = uint32(unsafe.Sizeof(info))
	var bits unsafe.Pointer
	bitmap, _, _ := syscall.SyscallN(createDIB.Addr(), dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bitmap == 0 {
		return
	}
	item.bitmap, item.bitmapSize = bitmap, size
	stride := 4 * size.X
	pixels := unsafe.Slice((*byte)(bits), stride*size.Y)
	dib := image.RGBA{Pix: pixels, Stride: stride, Rect: image.Rectangle{Max: size}}
	draw.Draw(&dib, dib.Bounds(), src, src.Bounds().Min, draw.Src)
	// A 32-bit BI_RGB DIB stores its channels in BGR order.
	for i := 0; i < len(pixels); i += 4 {
		pixels[i], pixels[i+2] = pixels[i+2], pixels[i]
	}
}

func (item *mediaControl) clearBitmap() {
	if item.bitmap != 0 {
		deleteObject.Call(item.bitmap)
		item.bitmap = 0
	}
	item.decoded = false
}
