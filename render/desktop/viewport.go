//go:build windows || darwin || linux

package desktop

// reportViewport gives the view's viewport hook the window's logical size
// and display scale when either has changed since the last report.
func (w *gpuWindow) reportViewport() {
	size, scale := w.layoutSize, w.deviceScale
	if size.X <= 0 || size.Y <= 0 || w.current.viewport == nil || size == w.viewSize && scale == w.viewScale {
		return
	}
	w.viewSize, w.viewScale = size, scale
	w.current.viewport(size.X, size.Y, float64(scale))
}
