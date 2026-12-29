// Package appdata locates the per-user storage shared by terminal and desktop apps.
package appdata

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/DonaldMurillo/gofastr-native/render/internal/xdg"
)

// Dir validates the app ID and creates its data directory if missing.
func Dir(renderer, id string) (string, error) {
	if id == "" || id != filepath.Base(id) || id == "." || id == ".." {
		return "", fmt.Errorf("%s: app ID %q is not a directory name", renderer, id)
	}
	if runtime.GOOS == "linux" {
		dir, err := xdg.DataDir(id)
		if err != nil {
			return "", fmt.Errorf("%s: %w", renderer, err)
		}
		return dir, nil
	}
	base := os.Getenv("LOCALAPPDATA")
	if runtime.GOOS != "windows" || base == "" {
		var err error
		if base, err = os.UserConfigDir(); err != nil {
			return "", err
		}
	}
	dir := filepath.Join(base, id)
	return dir, os.MkdirAll(dir, 0o700)
}
