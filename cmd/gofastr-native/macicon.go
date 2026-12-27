package main

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
)

func openIconFile(path string) (string, *os.File, error) {
	resolved, err := filepath.Abs(path)
	if err != nil {
		return "", nil, err
	}
	f, err := os.Open(resolved)
	if err != nil {
		return "", nil, fmt.Errorf("--icon: %w", err)
	}
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > 16<<20 {
		f.Close()
		return "", nil, fmt.Errorf("--icon must be a regular file under 16 MB")
	}
	return resolved, f, nil
}

// checkIcon checks that path is a square PNG at least 512 pixels wide and
// returns its absolute path.
func checkIcon(path string) (string, error) {
	resolved, f, err := openIconFile(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	config, err := png.DecodeConfig(f)
	if err != nil {
		return "", fmt.Errorf("--icon %s: not a PNG: %v", path, err)
	}
	if config.Width != config.Height || config.Width < 512 {
		return "", fmt.Errorf("--icon %s is %dx%d; want a square PNG at least 512 pixels wide", path, config.Width, config.Height)
	}
	return resolved, nil
}

// addMacIcon makes Contents/Resources/AppIcon.icns from the app's PNG
// icon, scaling it to each size macOS draws, when the app has one.
func addMacIcon(r *runner, a app, contents, work string) error {
	if a.Icon == "" {
		return nil
	}
	set, resources := filepath.Join(work, "AppIcon.iconset"), filepath.Join(contents, "Resources")
	if err := r.do("create "+set, func() error {
		if err := os.RemoveAll(set); err != nil {
			return err
		}
		if err := os.MkdirAll(set, 0o700); err != nil {
			return err
		}
		return os.MkdirAll(resources, 0o700)
	}); err != nil {
		return err
	}
	for _, size := range []int{16, 32, 128, 256, 512} {
		for _, scale := range []int{1, 2} {
			name := fmt.Sprintf("icon_%dx%d", size, size)
			if scale == 2 {
				name += "@2x"
			}
			px := strconv.Itoa(size * scale)
			if err := r.run("scale the icon to "+px+" pixels", "sips", "-z", px, px, a.Icon, "--out", filepath.Join(set, name+".png")); err != nil {
				return err
			}
		}
	}
	return r.run("make the app icon", "iconutil", "-c", "icns", set, "-o", filepath.Join(resources, "AppIcon.icns"))
}
