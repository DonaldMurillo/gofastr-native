package cell

import (
	"image"
	"math"
	"sync/atomic"
)

// ImageProtocol selects a terminal pixel protocol; ImageNone uses text cells.
type ImageProtocol uint8

const (
	ImageNone ImageProtocol = iota
	ImageKitty
	ImageSixel
	ImageITerm
)

func (p ImageProtocol) String() string {
	switch p {
	case ImageKitty:
		return "kitty"
	case ImageSixel:
		return "sixel"
	case ImageITerm:
		return "iTerm2"
	default:
		return "half-block"
	}
}

var imageIDs atomic.Uint32

// Image holds decoded pixels and a stable terminal ID. Keep Pixels immutable
// between SetPixels calls. Like Buffer, Image is owned by the app loop.
type Image struct {
	Pixels  image.Image
	ID      uint32
	Version uint64
}

// NewImage assigns decoded pixels a stable, process-local terminal ID.
func NewImage(pixels image.Image) *Image {
	return &Image{Pixels: pixels, ID: imageIDs.Add(1), Version: 1}
}

// SetPixels replaces the pixels and invalidates cached terminal data.
func (img *Image) SetPixels(pixels image.Image) {
	img.Pixels = pixels
	img.Version++
}

// ImagePlacement is a visible, non-overlapping rectangle in a frame. Rect is
// in screen cells; Crop uses the decoded image's pixel coordinates. Version
// snapshots Image.Version so changes remain detectable across frames.
type ImagePlacement struct {
	Image      *Image
	ID         uint32
	Version    uint64
	Rect, Crop image.Rectangle
}

// Images returns this frame's visible placements. The slice is read-only and
// remains valid only until the next buffer mutation.
func (b *Buffer) Images() []ImagePlacement { return b.images }

// ClipImage clips a cell rectangle and maps its edges into source pixels.
func ClipImage(rect, crop, clip image.Rectangle) (image.Rectangle, image.Rectangle) {
	visible := rect.Intersect(clip)
	if rect.Empty() || crop.Empty() || visible.Empty() {
		return image.Rectangle{}, image.Rectangle{}
	}
	return visible, image.Rect(
		crop.Min.X+(visible.Min.X-rect.Min.X)*crop.Dx()/rect.Dx(),
		crop.Min.Y+(visible.Min.Y-rect.Min.Y)*crop.Dy()/rect.Dy(),
		crop.Min.X+((visible.Max.X-rect.Min.X)*crop.Dx()+rect.Dx()-1)/rect.Dx(),
		crop.Min.Y+((visible.Max.Y-rect.Min.Y)*crop.Dy()+rect.Dy()-1)/rect.Dy())
}

// PlaceImage records an image and reserves its cells. A zero crop selects all
// pixels. Later text or images cut out the covered part of older placements.
func (b *Buffer) PlaceImage(img *Image, rect, crop image.Rectangle) {
	if img == nil || img.Pixels == nil {
		return
	}
	if crop.Empty() {
		crop = img.Pixels.Bounds()
	}
	crop = crop.Intersect(img.Pixels.Bounds())
	rect, crop = ClipImage(rect, crop, image.Rect(0, 0, b.width, b.height))
	if rect.Empty() || crop.Empty() {
		return
	}
	if img.ID == 0 {
		img.ID = imageIDs.Add(1)
	}
	b.Fill(rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy(), Style{})
	for row := rect.Min.Y; row < rect.Max.Y; row++ {
		for col := rect.Min.X; col < rect.Max.X; col++ {
			b.cells[row*b.width+col].Reserved = true
		}
	}
	b.nextImage++
	b.images = append(b.images, ImagePlacement{Image: img, ID: b.nextImage, Version: img.Version, Rect: rect, Crop: crop})
}

func (b *Buffer) cutImages(cut image.Rectangle) {
	for index := 0; index < len(b.images); {
		placement := b.images[index]
		overlap := placement.Rect.Intersect(cut)
		if overlap.Empty() {
			index++
			continue
		}
		copy(b.images[index:], b.images[index+1:])
		b.images[len(b.images)-1] = ImagePlacement{}
		b.images = b.images[:len(b.images)-1]
		pieces := [4]image.Rectangle{
			image.Rect(placement.Rect.Min.X, placement.Rect.Min.Y, placement.Rect.Max.X, overlap.Min.Y),
			image.Rect(placement.Rect.Min.X, overlap.Max.Y, placement.Rect.Max.X, placement.Rect.Max.Y),
			image.Rect(placement.Rect.Min.X, overlap.Min.Y, overlap.Min.X, overlap.Max.Y),
			image.Rect(overlap.Max.X, overlap.Min.Y, placement.Rect.Max.X, overlap.Max.Y),
		}
		for _, piece := range pieces {
			if piece.Empty() {
				continue
			}
			part := placement
			part.Rect, part.Crop = ClipImage(placement.Rect, placement.Crop, piece)
			b.nextImage++
			part.ID = b.nextImage
			b.images = append(b.images, part)
		}
	}
}

// Raster returns an area-averaged crop scaled to width by height pixels.
// Alpha is averaged premultiplied, then converted back to straight alpha.
type rasterXSpan struct {
	start, end  []int
	left, right []float64
}

func computeRasterXSpans(crop image.Rectangle, width int) rasterXSpan {
	scaleX := float64(crop.Dx()) / float64(width)
	span := rasterXSpan{
		start: make([]int, width),
		end:   make([]int, width),
		left:  make([]float64, width),
		right: make([]float64, width),
	}
	maxX := float64(crop.Max.X)
	for col := 0; col < width; col++ {
		l := float64(crop.Min.X) + float64(col)*scaleX
		r := min(maxX, float64(crop.Min.X)+float64(col+1)*scaleX)
		span.left[col], span.right[col] = l, r
		s := max(crop.Min.X, min(crop.Max.X, int(math.Floor(l))))
		e := max(s, min(crop.Max.X, int(math.Ceil(r))))
		span.start[col], span.end[col] = s, e
	}
	return span
}

func rasterHorizNRGBA(nrgba *image.NRGBA, crop image.Rectangle, span rasterXSpan, width int, horiz []float64) {
	minX := nrgba.Rect.Min.X
	for sy := 0; sy < crop.Dy(); sy++ {
		pixRow := nrgba.Pix[(crop.Min.Y+sy-nrgba.Rect.Min.Y)*nrgba.Stride:]
		rowBase := sy * width * 4
		for col := 0; col < width; col++ {
			l, r := span.left[col], span.right[col]
			var rr, gg, bb, aa float64
			for sx := span.start[col]; sx < span.end[col]; sx++ {
				w := min(r, float64(sx+1)) - max(l, float64(sx))
				off := (sx - minX) * 4
				a := uint32(pixRow[off+3])
				if a == 0 {
					continue
				}
				r16 := (uint32(pixRow[off]) * 0x101 * a) / 0xff
				g16 := (uint32(pixRow[off+1]) * 0x101 * a) / 0xff
				b16 := (uint32(pixRow[off+2]) * 0x101 * a) / 0xff
				a16 := a * 0x101
				rr += float64(r16) * w
				gg += float64(g16) * w
				bb += float64(b16) * w
				aa += float64(a16) * w
			}
			d := rowBase + col*4
			horiz[d], horiz[d+1], horiz[d+2], horiz[d+3] = rr, gg, bb, aa
		}
	}
}

func rasterHorizRGBA(rgba *image.RGBA, crop image.Rectangle, span rasterXSpan, width int, horiz []float64) {
	minX := rgba.Rect.Min.X
	for sy := 0; sy < crop.Dy(); sy++ {
		pixRow := rgba.Pix[(crop.Min.Y+sy-rgba.Rect.Min.Y)*rgba.Stride:]
		rowBase := sy * width * 4
		for col := 0; col < width; col++ {
			l, r := span.left[col], span.right[col]
			var rr, gg, bb, aa float64
			for sx := span.start[col]; sx < span.end[col]; sx++ {
				w := min(r, float64(sx+1)) - max(l, float64(sx))
				off := (sx - minX) * 4
				a := uint32(pixRow[off+3])
				if a == 0 {
					continue
				}
				rr += float64(uint32(pixRow[off])*0x101) * w
				gg += float64(uint32(pixRow[off+1])*0x101) * w
				bb += float64(uint32(pixRow[off+2])*0x101) * w
				aa += float64(a*0x101) * w
			}
			d := rowBase + col*4
			horiz[d], horiz[d+1], horiz[d+2], horiz[d+3] = rr, gg, bb, aa
		}
	}
}

func rasterHorizGeneric(src image.Image, crop image.Rectangle, span rasterXSpan, width int, horiz []float64) {
	for sy := 0; sy < crop.Dy(); sy++ {
		srcY := crop.Min.Y + sy
		rowBase := sy * width * 4
		for col := 0; col < width; col++ {
			l, r := span.left[col], span.right[col]
			var rr, gg, bb, aa float64
			for sx := span.start[col]; sx < span.end[col]; sx++ {
				w := min(r, float64(sx+1)) - max(l, float64(sx))
				pr, pg, pb, pa := src.At(sx, srcY).RGBA()
				rr += float64(pr) * w
				gg += float64(pg) * w
				bb += float64(pb) * w
				aa += float64(pa) * w
			}
			d := rowBase + col*4
			horiz[d], horiz[d+1], horiz[d+2], horiz[d+3] = rr, gg, bb, aa
		}
	}
}

func rasterVertical(horiz []float64, span rasterXSpan, srcH, width, height int, result *image.NRGBA) {
	scaleY := float64(srcH) / float64(height)
	maxY := float64(srcH)
	for row := 0; row < height; row++ {
		top := float64(row) * scaleY
		bottom := min(maxY, float64(row+1)*scaleY)
		yStart := max(0, min(srcH, int(math.Floor(top))))
		yEnd := max(yStart, min(srcH, int(math.Ceil(bottom))))
		dy := bottom - top
		dstRow := row * result.Stride
		for col := 0; col < width; col++ {
			var red, green, blue, alpha float64
			for sy := yStart; sy < yEnd; sy++ {
				wy := min(bottom, float64(sy+1)) - max(top, float64(sy))
				h := (sy*width + col) * 4
				red += horiz[h] * wy
				green += horiz[h+1] * wy
				blue += horiz[h+2] * wy
				alpha += horiz[h+3] * wy
			}
			if alpha > 0 {
				area := (span.right[col] - span.left[col]) * dy
				off := dstRow + col*4
				result.Pix[off] = uint8(math.Round(red / alpha * 255))
				result.Pix[off+1] = uint8(math.Round(green / alpha * 255))
				result.Pix[off+2] = uint8(math.Round(blue / alpha * 255))
				result.Pix[off+3] = uint8(math.Round(alpha / area / 257))
			}
		}
	}
}

func (img *Image) Raster(crop image.Rectangle, width, height int) *image.NRGBA {
	result := image.NewNRGBA(image.Rect(0, 0, max(width, 0), max(height, 0)))
	if img == nil || img.Pixels == nil || width <= 0 || height <= 0 {
		return result
	}
	crop = crop.Intersect(img.Pixels.Bounds())
	if crop.Empty() {
		return result
	}
	srcH := crop.Dy()
	horiz := make([]float64, srcH*width*4)
	span := computeRasterXSpans(crop, width)
	switch src := img.Pixels.(type) {
	case *image.NRGBA:
		rasterHorizNRGBA(src, crop, span, width, horiz)
	case *image.RGBA:
		rasterHorizRGBA(src, crop, span, width, horiz)
	default:
		rasterHorizGeneric(src, crop, span, width, horiz)
	}
	rasterVertical(horiz, span, srcH, width, height, result)
	return result
}
