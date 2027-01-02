package cell

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strconv"
)

type imageTransmission struct{ version, used uint64 }

// CellPixels returns configured cell pixels, or the portable 10 by 20 default.
func (o Options) CellPixels() (int, int) {
	if o.CellWidth <= 0 || o.CellHeight <= 0 {
		return 10, 20
	}
	return o.CellWidth, o.CellHeight
}

func sameImages(before, after []ImagePlacement) bool {
	if len(before) != len(after) {
		return false
	}
	for index := range before {
		if before[index] != after[index] {
			return false
		}
	}
	return true
}

func hasPlacement(placements []ImagePlacement, wanted ImagePlacement) bool {
	for _, placement := range placements {
		if placement == wanted {
			return true
		}
	}
	return false
}

func (r *Renderer) kitty(control string) {
	r.out = append(r.out, "\x1b_G"...)
	r.out = append(r.out, control...)
	r.out = append(r.out, "\x1b\\"...)
}

func (r *Renderer) deleteKitty(placement ImagePlacement) {
	r.kitty("a=d,d=i,q=2,i=" + strconv.FormatUint(uint64(placement.Image.ID), 10) + ",p=" + strconv.FormatUint(uint64(placement.ID), 10))
}

func (r *Renderer) prepareImages(back *Buffer) {
	r.imageFrame++
	changedProtocol := r.imageProtocol != r.options.Images
	r.rasterChanged = r.imageFull || changedProtocol || !sameImages(r.placements, back.images)
	if r.imageProtocol == ImageKitty {
		for _, placement := range r.placements {
			if r.imageFull || changedProtocol || !hasPlacement(back.images, placement) {
				r.deleteKitty(placement)
			}
		}
	}
	if r.imageProtocol != ImageKitty && r.imageProtocol != ImageNone && r.rasterChanged && !r.imageFull {
		for _, placement := range r.placements {
			r.eraseImage(placement.Rect)
		}
	}
	if !r.imageFull && r.options.Images != ImageNone {
		for _, placement := range back.images {
			if !hasPlacement(r.placements, placement) {
				r.eraseImage(placement.Rect)
			}
		}
	}
	if r.imageFull || changedProtocol {
		for id := range r.transmitted {
			r.kitty("a=d,d=I,q=2,i=" + strconv.FormatUint(uint64(id), 10))
			delete(r.transmitted, id)
		}
	}
}

func (r *Renderer) eraseImage(rect image.Rectangle) {
	r.setPen(Style{})
	for row := max(rect.Min.Y, 0); row < min(rect.Max.Y, r.front.height); row++ {
		r.moveTo(rect.Min.X, row, nil, nil)
		r.out = append(r.out, "\x1b["...)
		r.out = strconv.AppendInt(r.out, int64(rect.Dx()), 10)
		r.out = append(r.out, 'X')
		for col := rect.Min.X; col < rect.Max.X; col++ {
			r.front.cells[row*r.front.width+col] = Cell{}
		}
	}
}

func (r *Renderer) renderImages(back *Buffer) {
	for _, placement := range back.images {
		switch r.options.Images {
		case ImageKitty:
			if r.transmitted == nil {
				r.transmitted = make(map[uint32]imageTransmission)
			}
			cached, exists := r.transmitted[placement.Image.ID]
			if !exists || cached.version != placement.Version {
				r.transmitKitty(placement.Image)
			}
			r.transmitted[placement.Image.ID] = imageTransmission{placement.Version, r.imageFrame}
			if r.imageFull || r.imageProtocol != ImageKitty || !hasPlacement(r.placements, placement) {
				r.moveTo(placement.Rect.Min.X, placement.Rect.Min.Y, nil, nil)
				r.out = append(r.out, "\x1b_Ga=p,q=2,C=1,z=1"...)
				r.number(",i=", int(placement.Image.ID))
				r.number(",p=", int(placement.ID))
				bounds := placement.Image.Pixels.Bounds()
				r.number(",x=", placement.Crop.Min.X-bounds.Min.X)
				r.number(",y=", placement.Crop.Min.Y-bounds.Min.Y)
				r.number(",w=", placement.Crop.Dx())
				r.number(",h=", placement.Crop.Dy())
				r.number(",c=", placement.Rect.Dx())
				r.number(",r=", placement.Rect.Dy())
				r.out = append(r.out, "\x1b\\"...)
			}
		case ImageSixel, ImageITerm:
			if r.rasterChanged {
				r.inlineImage(placement)
			}
		}
	}
	for id, cached := range r.transmitted {
		if r.imageFrame-cached.used >= 3 {
			r.kitty("a=d,d=I,q=2,i=" + strconv.FormatUint(uint64(id), 10))
			delete(r.transmitted, id)
		}
	}
	clear(r.placements)
	r.placements = append(r.placements[:0], back.images...)
	r.imageFull = false
	r.imageProtocol = r.options.Images
}

func (r *Renderer) number(prefix string, number int) {
	r.out = append(r.out, prefix...)
	r.out = strconv.AppendInt(r.out, int64(number), 10)
}

func imagePNG(pixels image.Image) []byte {
	var encoded bytes.Buffer
	_ = png.Encode(&encoded, pixels)
	return encoded.Bytes()
}

func (r *Renderer) transmitKitty(img *Image) {
	encoded := base64.StdEncoding.EncodeToString(imagePNG(img.Pixels))
	for offset := 0; offset < len(encoded); offset += 4096 {
		end := min(offset+4096, len(encoded))
		r.out = append(r.out, "\x1b_G"...)
		if offset == 0 {
			r.out = append(r.out, "a=t,t=d,f=100,q=2"...)
			r.number(",i=", int(img.ID))
		}
		if offset == 0 {
			r.number(",m=", 0)
		} else {
			r.out = append(r.out, "q=2,"...)
			r.number("m=", 0)
		}
		if end < len(encoded) {
			r.out[len(r.out)-1] = '1'
		}
		r.out = append(r.out, ';')
		r.out = append(r.out, encoded[offset:end]...)
		r.out = append(r.out, "\x1b\\"...)
	}
}

func (r *Renderer) inlineImage(placement ImagePlacement) {
	cellWidth, cellHeight := r.options.CellPixels()
	pixels := placement.Image.Raster(placement.Crop, placement.Rect.Dx()*cellWidth, placement.Rect.Dy()*cellHeight)
	r.moveTo(placement.Rect.Min.X, placement.Rect.Min.Y, nil, nil)
	if r.options.Images == ImageITerm {
		r.out = append(r.out, "\x1b]1337;File=inline=1;preserveAspectRatio=0;doNotMoveCursor=1"...)
		r.number(";width=", placement.Rect.Dx())
		r.number(";height=", placement.Rect.Dy())
		r.out = append(r.out, ':')
		r.out = base64.StdEncoding.AppendEncode(r.out, imagePNG(pixels))
		r.out = append(r.out, '\a')
	} else {
		r.sixel(pixels)
	}
	r.cursorValid, r.last = false, ""
}

func (r *Renderer) quantizeSixel(pixels *image.NRGBA, w, h int) ([]int16, [216]bool) {
	total := w * h
	if cap(r.sixelQuant) < total {
		r.sixelQuant = make([]int16, total)
	}
	quant := r.sixelQuant[:total]
	var palette [216]bool
	pix := pixels.Pix
	stride := pixels.Stride
	for row := 0; row < h; row++ {
		pixOff := row * stride
		qOff := row * w
		for col := 0; col < w; col++ {
			if pix[pixOff+3] < 128 {
				quant[qOff+col] = -1
			} else {
				idx := int(pix[pixOff])*5/255*36 + int(pix[pixOff+1])*5/255*6 + int(pix[pixOff+2])*5/255
				quant[qOff+col] = int16(idx)
				palette[idx] = true
			}
			pixOff += 4
		}
	}
	return quant, palette
}

func (r *Renderer) writeSixelPalette(palette *[216]bool) {
	for index, used := range palette {
		if !used {
			continue
		}
		r.out = append(r.out, '#')
		r.out = append(r.out, decByte[index]...)
		r.out = append(r.out, ";2;"...)
		r.out = append(r.out, decByte[index/36*20]...)
		r.out = append(r.out, ';')
		r.out = append(r.out, decByte[index/6%6*20]...)
		r.out = append(r.out, ';')
		r.out = append(r.out, decByte[index%6*20]...)
	}
}

func collectSixelBandColors(quant []int16, w, band, rows int, colors *[216]uint8, lastCol *[216]int) int {
	for i := range lastCol {
		lastCol[i] = -1
	}
	nColors := 0
	for bit := 0; bit < rows; bit++ {
		qRow := quant[(band+bit)*w : (band+bit+1)*w]
		for col, idx := range qRow {
			if idx < 0 {
				continue
			}
			if lastCol[idx] < 0 {
				colors[nColors] = uint8(idx)
				nColors++
			}
			if col > lastCol[idx] {
				lastCol[idx] = col
			}
		}
	}
	return nColors
}

func (r *Renderer) flushSixelRun(ch byte, runLen int) {
	if runLen == 0 {
		return
	}
	if runLen >= 4 {
		r.out = append(r.out, '!')
		r.out = appendDec(r.out, runLen)
		r.out = append(r.out, ch)
		return
	}
	for k := 0; k < runLen; k++ {
		r.out = append(r.out, ch)
	}
}

func (r *Renderer) writeSixelBandColor(quant []int16, w, band, rows, idx, lastCol int) {
	r.out = append(r.out, '#')
	r.out = append(r.out, decByte[idx]...)
	var runChar byte
	runLen := 0
	target := int16(idx)
	for col := 0; col <= lastCol; col++ {
		bits := byte(0)
		for bit := 0; bit < rows; bit++ {
			if quant[(band+bit)*w+col] == target {
				bits |= 1 << bit
			}
		}
		ch := '?' + bits
		if ch == runChar {
			runLen++
			continue
		}
		r.flushSixelRun(runChar, runLen)
		runChar = ch
		runLen = 1
	}
	r.flushSixelRun(runChar, runLen)
	r.out = append(r.out, '$')
}

func (r *Renderer) sixel(pixels *image.NRGBA) {
	bounds := pixels.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	r.out = append(r.out, "\x1bP0;1;0q\"1;1"...)
	r.number(";", w)
	r.number(";", h)
	if w <= 0 || h <= 0 {
		r.out = append(r.out, "\x1b\\"...)
		return
	}
	quant, palette := r.quantizeSixel(pixels, w, h)
	r.writeSixelPalette(&palette)
	var bandColors [216]uint8
	var bandLastCol [216]int
	for band := 0; band < h; band += 6 {
		rows := min(6, h-band)
		nColors := collectSixelBandColors(quant, w, band, rows, &bandColors, &bandLastCol)
		for ci := 0; ci < nColors; ci++ {
			idx := int(bandColors[ci])
			r.writeSixelBandColor(quant, w, band, rows, idx, bandLastCol[idx])
		}
		if band+6 < h {
			r.out = append(r.out, '-')
		}
	}
	r.out = append(r.out, "\x1b\\"...)
}
