// Package ocr describes local text recognition for one app-owned image.
package ocr

import (
	"bytes"
	jsonv2 "encoding/json/v2"
	"errors"
	"image"
	"image/jpeg"
	"image/png"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

const (
	Recognize    = "recognize"
	MaxBytes     = files.MaxBytes
	MaxDimension = 2048
	MaxTextBytes = 16 << 10
)

// ErrUnavailable reports that the local recognizer or its language is unavailable.
var ErrUnavailable = errors.New("ocr: local text recognition is unavailable")

// Request recognizes text in an image the app has already authorized. The
// image is passed in process to the renderer after admission.
type Request struct {
	Operation string         `json:"operation"`
	Image     files.Document `json:"-"`
}

// Result contains recognized UTF-8 text. Empty text is a successful result.
type Result struct {
	Text string `json:"text"`
}

// Validate checks the operation, image format and bounds before admission.
func (request Request) Validate() error {
	_, err := request.config()
	return err
}

func (request Request) config() (image.Config, error) {
	if request.Operation != Recognize {
		return image.Config{}, errors.New("ocr: unknown operation")
	}
	if err := request.Image.Validate(); err != nil {
		return image.Config{}, err
	}
	data := bytes.NewReader(request.Image.Data)
	var config image.Config
	var err error
	switch request.Image.MediaType {
	case "image/png":
		config, err = png.DecodeConfig(data)
	case "image/jpeg":
		config, err = jpeg.DecodeConfig(data)
	default:
		return image.Config{}, errors.New("ocr: a PNG or JPEG image is required")
	}
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > MaxDimension || config.Height > MaxDimension {
		return image.Config{}, errors.New("ocr: invalid image or dimensions outside 1 to 2048 pixels")
	}
	return config, nil
}

// Decode rechecks the bounds before allocating pixels and rejects corrupt images.
func (request Request) Decode() (image.Image, error) {
	config, err := request.config()
	if err != nil {
		return nil, err
	}
	data := bytes.NewReader(request.Image.Data)
	var decoded image.Image
	if request.Image.MediaType == "image/png" {
		decoded, err = png.Decode(data)
	} else {
		decoded, err = jpeg.Decode(data)
	}
	if err != nil || decoded.Bounds().Size() != image.Pt(config.Width, config.Height) {
		return nil, errors.New("ocr: could not decode the image")
	}
	return decoded, nil
}

// Validate requires at most 16 KiB of valid UTF-8 without NUL bytes.
func (result Result) Validate() error {
	if !uitext.NoNUL(result.Text, MaxTextBytes) {
		return errors.New("ocr: recognized text must be valid UTF-8 without NUL bytes and at most 16 KiB")
	}
	return nil
}

// UnmarshalJSON rejects malformed Unicode before the legacy decoder can replace it.
func (result *Result) UnmarshalJSON(data []byte) error {
	var wire struct {
		Text *string `json:"text"`
	}
	if err := jsonv2.Unmarshal(data, &wire, jsonv2.RejectUnknownMembers(true)); err != nil || wire.Text == nil {
		return errors.New("ocr: a result requires UTF-8 text")
	}
	result.Text = *wire.Text
	return result.Validate()
}
