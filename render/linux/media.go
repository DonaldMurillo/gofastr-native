package linux

import (
	"image"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/image/draw"
)

// mediaPixels validates the JPEG before allocating pixels. Keep small textures
// for attachment lists, reserving a larger picture for the detail preview.
func mediaPixels(picture nativeui.Image, detail bool) *image.RGBA {
	src, err := picture.Decode()
	if err != nil {
		return nil
	}
	limit := 128
	if detail {
		limit = 640
	}
	w, h := picture.Width, picture.Height
	if edge := max(w, h); edge > limit {
		w, h = max(1, w*limit/edge), max(1, h*limit/edge)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	return dst
}
