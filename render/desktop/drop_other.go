//go:build darwin || linux

package desktop

type fileDropHost struct{}

func (w *gpuWindow) updateFileDrops()  {}
func (w *gpuWindow) publishFileDrops() {}
func (w *gpuWindow) closeFileDrops()   {}
