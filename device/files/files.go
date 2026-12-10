// Package files supplies small documents, streamed files and private attachment storage.
package files

import (
	"bytes"
	"encoding/json"
	"errors"
	"mime"
	"path/filepath"
	"strings"
	"unicode"
)

const MaxBytes = 1 << 20

// Document is a small transfer value, never a filesystem path or remote URL.
type Document struct {
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
	Data      []byte `json:"data"`
}

// MarshalJSON keeps empty bytes a base64 string rather than a JSON null.
func (document Document) MarshalJSON() ([]byte, error) {
	type wireDocument Document
	if document.Data == nil {
		document.Data = []byte{}
	}
	return json.Marshal(wireDocument(document))
}

// Pick describes a single-file request. Extensions include their leading dot.
type Pick struct {
	Title      string   `json:"title"`
	Extensions []string `json:"extensions,omitempty"`
	MaxBytes   int      `json:"maxBytes"`
}

// File describes an app-private attachment. Handle is not an OS path.
type File struct {
	Handle    string `json:"handle"`
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
	Size      int    `json:"size"`
}

// Validate rejects unsafe labels and transfers outside the prototype limit.
func (document Document) Validate() error {
	if err := validateName(document.Name); err != nil {
		return err
	}
	if len(document.Data) > MaxBytes {
		return errors.New("files: documents must be 1 MiB or smaller")
	}
	return validateMediaType(document.MediaType)
}

// ValidatePDF checks the bounded transfer, media type and PDF signature.
// The platform still has to parse the document before using it.
func (document Document) ValidatePDF() error {
	if document.Validate() != nil || document.MediaType != "application/pdf" || !bytes.HasPrefix(document.Data, []byte("%PDF-")) {
		return errors.New("files: a valid bounded PDF document is required")
	}
	return nil
}

func validateMetadata(name, mediaType string) error {
	if err := validateName(name); err != nil {
		return err
	}
	return validateMediaType(mediaType)
}

func validateName(name string) error {
	if name == "" || len(name) > 200 || name == "." || name == ".." || strings.ContainsAny(name, `/\\`) || strings.ContainsFunc(name, unicode.IsControl) {
		return errors.New("files: a plain filename is required")
	}
	return nil
}

func validateMediaType(mediaType string) error {
	if len(mediaType) > 128 {
		return errors.New("files: invalid media type")
	}
	if kind, _, err := mime.ParseMediaType(mediaType); err != nil || !strings.Contains(kind, "/") {
		return errors.New("files: invalid media type")
	}
	return nil
}

// Validate checks bounded, extension-based picker policy.
func (pick Pick) Validate() error {
	if pick.MaxBytes < 1 || pick.MaxBytes > MaxBytes {
		return errors.New("files: invalid picker limits")
	}
	return validatePicker(pick.Title, pick.Extensions)
}

func validatePicker(title string, extensions []string) error {
	if title == "" || len(title) > 200 || len(extensions) > 16 {
		return errors.New("files: invalid picker limits")
	}
	for _, extension := range extensions {
		if len(extension) < 2 || len(extension) > 16 || extension[0] != '.' || strings.ContainsAny(extension[1:], `./\\,; `) || strings.ContainsFunc(extension, unicode.IsControl) {
			return errors.New("files: invalid picker extension")
		}
	}
	return nil
}

// Accept verifies returned bytes and filename; a picker filter is not validation.
func (pick Pick) Accept(document Document) error {
	if err := document.Validate(); err != nil {
		return err
	}
	if len(document.Data) > pick.MaxBytes {
		return errors.New("files: the selected file is too large")
	}
	return acceptExtension(pick.Extensions, document.Name)
}

func acceptExtension(extensions []string, name string) error {
	if len(extensions) == 0 {
		return nil
	}
	for _, extension := range extensions {
		if strings.EqualFold(filepath.Ext(name), extension) {
			return nil
		}
	}
	return errors.New("files: the selected file type is not allowed")
}
