package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"io"
	"path/filepath"

	"golang.org/x/image/draw"
)

const adaptiveLauncher = `<?xml version="1.0" encoding="utf-8"?>
<adaptive-icon xmlns:android="http://schemas.android.com/apk/res/android">
    <background android:drawable="@android:color/white"/>
    <foreground android:drawable="@drawable/gofastr_launcher_foreground"/>
</adaptive-icon>
`

func readAndroidIcon(path string) (string, image.Image, error) {
	resolved, f, err := openIconFile(path)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 16<<20))
	if err != nil {
		return "", nil, err
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", nil, fmt.Errorf("--icon: %w", err)
	}
	if cfg.Width != cfg.Height || cfg.Width < 512 || cfg.Width > 4096 {
		return "", nil, fmt.Errorf("--icon: Android requires a square PNG between 512 and 4096 pixels wide")
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return "", nil, fmt.Errorf("--icon: %w", err)
	}
	return resolved, src, nil
}

func writeAndroidIcons(path, root string) error {
	_, src, err := readAndroidIcon(path)
	if err != nil {
		return err
	}
	for _, d := range []struct {
		name string
		px   int
	}{{"mdpi", 48}, {"hdpi", 72}, {"xhdpi", 96}, {"xxhdpi", 144}, {"xxxhdpi", 192}} {
		if err := writeLauncherPNG(src, filepath.Join(root, "mipmap-"+d.name, "gofastr_launcher.png"), d.px, d.px); err != nil {
			return err
		}
		// A 46 dp square fits in the 66 dp safe circle of the 108 dp adaptive layer.
		if err := writeLauncherPNG(src, filepath.Join(root, "drawable-"+d.name+"-v26", "gofastr_launcher_foreground.png"), 108*d.px/48, 46*d.px/48); err != nil {
			return err
		}
	}
	return writeSource(filepath.Join(root, "mipmap-anydpi-v26", "gofastr_launcher.xml"), []byte(adaptiveLauncher))
}

func writeLauncherPNG(src image.Image, path string, size, art int) error {
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	inset := (size - art) / 2
	draw.CatmullRom.Scale(dst, image.Rect(inset, inset, inset+art, inset+art), src, src.Bounds(), draw.Src, nil)
	var b bytes.Buffer
	if err := png.Encode(&b, dst); err != nil {
		return err
	}
	return writeSource(path, b.Bytes())
}

func compileLauncherIcons(r *runner, sdk androidSDK, path, dir string) ([]string, error) {
	if path == "" {
		return nil, nil
	}
	root := filepath.Join(dir, "launcher", "res")
	if err := r.do("generate Android launcher icons", func() error { return writeAndroidIcons(path, root) }); err != nil {
		return nil, err
	}
	compiled := filepath.Join(dir, "launcher-resources.zip")
	if err := r.run("compile Android launcher icons", sdk.tool("aapt2"), "compile", "--dir", root, "-o", compiled); err != nil {
		return nil, err
	}
	return []string{compiled}, nil
}
