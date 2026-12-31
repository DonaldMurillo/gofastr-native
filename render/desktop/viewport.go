//go:build windows || darwin || linux

package desktop

// reportViewport gives the view's viewport hook the window's logical size,
// display scale and overlaid title-bar insets when any has changed since
// the last report.
func (w *gpuWindow) reportViewport() {
	size, scale, titlebar := w.layoutSize, w.deviceScale, w.titlebar
	if size.X <= 0 || size.Y <= 0 || w.current.viewport == nil ||
		size == w.viewSize && scale == w.viewScale && titlebar == w.viewTitlebar {
		return
	}
	w.viewSize, w.viewScale, w.viewTitlebar = size, scale, titlebar
	w.current.viewport(size.X, size.Y, float64(scale), titlebar)
}
