package sharing

import (
	"bytes"
	"errors"
	"image/png"
)

const (
	ClipboardPNGMediaType = "image/png"
	MaxImageBytes         = 1 << 20
	MaxImageDimension     = 2048
)

// ClipboardImage contains encoded image bytes. The wire encodes Data as base64.
type ClipboardImage struct {
	MediaType string `json:"mediaType"`
	Data      []byte `json:"data"`
}

// Validate requires a complete, bounded PNG with no bytes after its end.
func (image ClipboardImage) Validate() error {
	if image.MediaType != ClipboardPNGMediaType {
		return errors.New("sharing: clipboard images must use image/png")
	}
	parsed, err := ParseClipboardPNG(image.Data)
	if err != nil {
		return err
	}
	if len(parsed.Data) != len(image.Data) {
		return errors.New("sharing: clipboard image has bytes after the PNG end")
	}
	return nil
}

// ParseClipboardPNG validates an image at the start of bounded native clipboard
// storage. The returned slice ends at the PNG end, before any allocation padding.
func ParseClipboardPNG(data []byte) (ClipboardImage, error) {
	if len(data) == 0 || len(data) > MaxImageBytes {
		return ClipboardImage{}, errors.New("sharing: clipboard PNG must contain at most 1 MiB")
	}
	reader := bytes.NewReader(data)
	config, err := png.DecodeConfig(reader)
	if err != nil {
		return ClipboardImage{}, errors.New("sharing: invalid clipboard PNG")
	}
	if config.Width < 1 || config.Height < 1 || config.Width > MaxImageDimension || config.Height > MaxImageDimension {
		return ClipboardImage{}, errors.New("sharing: clipboard PNG dimensions must be at most 2048 pixels per side")
	}
	reader.Reset(data)
	if _, err := png.Decode(reader); err != nil {
		return ClipboardImage{}, errors.New("sharing: invalid clipboard PNG")
	}
	end := len(data) - reader.Len()
	return ClipboardImage{MediaType: ClipboardPNGMediaType, Data: data[:end:end]}, nil
}
