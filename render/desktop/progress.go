//go:build windows || darwin || linux

package desktop

import (
	"image"
	"math"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func (w *gpuWindow) drawProgress(p gpuPainter, item placedNode) {
	progress := item.node.value.(nativeui.Progress)
	box := item.box
	trackTop := max(box.Min.Y, box.Max.Y-12)
	p.label(image.Rect(box.Min.X, box.Min.Y, box.Max.X, trackTop), progress.Label, w.paintTheme.body, textColor, 2)
	track := image.Rect(box.Min.X, trackTop, box.Max.X, box.Max.Y)
	p.fill(track, border)
	fill := track.Inset(1)
	fill.Max.X = fill.Min.X + int(math.Round(float64(fill.Dx())*float64(progress.Value)/float64(progress.Max)))
	p.fill(fill, accent)
}
