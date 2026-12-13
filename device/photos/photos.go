// Package photos defines bounded, metadata-free photo acquisition and library save requests.
package photos

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/device/files"
)

// Source identifies a user-initiated photo acquisition service, not a permission.
type Source string

const (
	Library Source = "library"
	Camera  Source = "camera"
)

const (
	// PickLibrary is the photos/v1 operation that selects one photo from the library.
	PickLibrary = string(Library)
	// Save is the photos/v1 operation that writes one bounded image to the OS photo library.
	Save = "save"
	// PickMedia is the photos/v1 operation that selects bounded photos and/or videos as streamed private snapshots.
	PickMedia = "pick-media"
)

const MaxDimension = 2048

// Request asks a renderer for one normalized JPEG, never an original asset URL.
type Request struct {
	Title        string `json:"title"`
	Source       Source `json:"source"`
	MaxBytes     int    `json:"maxBytes"`
	MaxDimension int    `json:"maxDimension"`
}

// Validate checks the compiled photo service and transfer/decode limits.
func (request Request) Validate() error {
	if request.Source != Library && request.Source != Camera {
		return errors.New("photos: choose the library or camera source")
	}
	if request.Title == "" || len(request.Title) > 200 || request.MaxBytes < 1 || request.MaxBytes > files.MaxBytes || request.MaxDimension < 1 || request.MaxDimension > MaxDimension {
		return errors.New("photos: invalid title or image limits")
	}
	return nil
}

// Accept verifies JPEG bytes and bounded decoded dimensions, not just a label.
func (request Request) Accept(document files.Document) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if err := document.Validate(); err != nil {
		return err
	}
	extension := strings.ToLower(filepath.Ext(document.Name))
	if document.MediaType != "image/jpeg" || (extension != ".jpg" && extension != ".jpeg") || len(document.Data) > request.MaxBytes {
		return errors.New("photos: a bounded JPEG photo is required")
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(document.Data))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > request.MaxDimension || config.Height > request.MaxDimension {
		return errors.New("photos: invalid JPEG or photo dimensions exceed the request")
	}
	if _, err := jpeg.Decode(bytes.NewReader(document.Data)); err != nil {
		return errors.New("photos: the photo content is not a complete JPEG")
	}
	return nil
}

// SaveRequest writes one bounded, app-owned JPEG or PNG image into the device
// photo library. It accepts encoded image bytes directly, never a filesystem path.
type SaveRequest struct {
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
	Data      []byte `json:"data"`
}

// SaveResult reports whether the OS media store accepted the saved image.
// It never exposes filesystem paths or gallery URIs to application code.
type SaveResult struct {
	Saved bool `json:"saved"`
}

// Validate checks the filename, media type, byte limit, dimensions, and full image decode.
func (request SaveRequest) Validate() error {
	if err := validateSaveName(request.Name); err != nil {
		return err
	}
	if len(request.Data) == 0 || len(request.Data) > files.MaxBytes {
		return errors.New("photos: a bounded JPEG or PNG image of at most 1 MiB is required")
	}
	if err := (files.Document{Name: request.Name, MediaType: request.MediaType, Data: request.Data}).Validate(); err != nil {
		return err
	}
	ext := strings.ToLower(filepath.Ext(request.Name))
	stem := strings.TrimSuffix(request.Name, filepath.Ext(request.Name))
	if stem == "" || strings.HasPrefix(stem, ".") {
		return errors.New("photos: a plain image filename is required")
	}
	var (
		config  image.Config
		decoded image.Image
		err     error
	)
	switch request.MediaType {
	case "image/jpeg":
		if ext != ".jpg" && ext != ".jpeg" {
			return errors.New("photos: JPEG filename must end with .jpg or .jpeg")
		}
		config, err = jpeg.DecodeConfig(bytes.NewReader(request.Data))
		if err != nil || config.Width < 1 || config.Height < 1 || config.Width > MaxDimension || config.Height > MaxDimension {
			return errors.New("photos: invalid JPEG or image dimensions exceed 2048 pixels")
		}
		decoded, err = jpeg.Decode(bytes.NewReader(request.Data))
		if err != nil || decoded.Bounds().Size() != image.Pt(config.Width, config.Height) {
			return errors.New("photos: the photo content is not a complete JPEG")
		}
	case "image/png":
		if ext != ".png" {
			return errors.New("photos: PNG filename must end with .png")
		}
		config, err = png.DecodeConfig(bytes.NewReader(request.Data))
		if err != nil || config.Width < 1 || config.Height < 1 || config.Width > MaxDimension || config.Height > MaxDimension {
			return errors.New("photos: invalid PNG or image dimensions exceed 2048 pixels")
		}
		decoded, err = png.Decode(bytes.NewReader(request.Data))
		if err != nil || decoded.Bounds().Size() != image.Pt(config.Width, config.Height) {
			return errors.New("photos: the photo content is not a complete PNG")
		}
	default:
		return errors.New("photos: a bounded JPEG or PNG image is required")
	}
	return nil
}

// Validate checks that a completed save result confirms the OS accepted the item.
func (result SaveResult) Validate() error {
	if !result.Saved {
		return errors.New("photos: a completed photo save must confirm the image was saved")
	}
	return nil
}

// Accept validates the save request and its completed OS outcome.
func (request SaveRequest) Accept(result SaveResult) error {
	if err := request.Validate(); err != nil {
		return err
	}
	return result.Validate()
}

func validateSaveName(name string) error {
	if name == "" || len(name) > 200 || !utf8.ValidString(name) || strings.TrimSpace(name) != name ||
		name == "." || name == ".." || strings.Contains(name, "..") ||
		strings.ContainsAny(name, `/\:`+"\x00") || strings.ContainsFunc(name, unicode.IsControl) {
		return errors.New("photos: a plain image filename is required")
	}
	return nil
}
