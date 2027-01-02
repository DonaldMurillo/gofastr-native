package desktop

import (
	"image"
	"io/fs"
	"path/filepath"

	"github.com/hajimehoshi/ebiten/v2"
)

func matchFileDropArea(areas []fileDropArea, point image.Point) (fileDropArea, bool) {
	for _, area := range areas {
		if point.In(area.box) {
			return area, true
		}
	}
	return fileDropArea{}, false
}

// singleDroppedFilePath returns the absolute host path when dropped holds
// exactly one non-directory root entry exposing ebiten.AbsPather, or ""
// otherwise. Callers still pass "" to an admitted drop target so the runtime
// settles multi-file or folder drops as failed.
func singleDroppedFilePath(dropped fs.FS) string {
	if dropped == nil {
		return ""
	}
	entries, err := fs.ReadDir(dropped, ".")
	if err != nil || len(entries) != 1 || entries[0].IsDir() {
		return ""
	}
	pather, ok := entries[0].(ebiten.AbsPather)
	if !ok {
		return ""
	}
	path := pather.AbsPath()
	if path == "" || !filepath.IsAbs(path) {
		return ""
	}
	return path
}

func dispatchDroppedFiles(areas []fileDropArea, point image.Point, dropped fs.FS, blocked bool) bool {
	if dropped == nil || blocked || len(areas) == 0 {
		return false
	}
	area, ok := matchFileDropArea(areas, point)
	if !ok || area.drop == nil {
		return false
	}
	area.drop(singleDroppedFilePath(dropped))
	return true
}
