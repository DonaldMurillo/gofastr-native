//go:build darwin || linux

package desktop

import "github.com/hajimehoshi/ebiten/v2"

type fileDropHost struct{}

func (w *gpuWindow) updateFileDrops() {
	dropped := ebiten.DroppedFiles()
	if !w.current.fileDrops || dropped == nil {
		return
	}
	x, y := ebiten.CursorPositionF()
	point := w.deviceScale.logicalPoint(x, y)
	blocked := w.openChoice != "" || w.openMenu != ""
	if dispatchDroppedFiles(w.scene.fileDrops, point, dropped, blocked) {
		w.visualDirty = true
	}
}

func (w *gpuWindow) publishFileDrops() {}
func (w *gpuWindow) closeFileDrops()   {}
