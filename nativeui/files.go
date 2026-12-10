package nativeui

import (
	"context"
	"errors"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/extension"
)

// FileStreamOperation is the files/v1 operation for single-file streams.
const FileStreamOperation = "stream"

// FileDropOperation is the files/v1 operation for dropping one file onto a pane.
const FileDropOperation = "drop"

// FileRequest asks a compiled renderer to acquire or export one file.
type FileRequest struct {
	ID           string                   `json:"id"`
	Pick         *files.Pick              `json:"pick,omitempty"`
	Photo        *photos.Request          `json:"photo,omitempty"`
	Extension    *extension.FileOperation `json:"extension,omitempty"`
	Export       *files.Document          `json:"export,omitempty"`
	StreamPick   *files.StreamPick        `json:"streamPick,omitempty"`
	StreamExport *files.StreamExport      `json:"streamExport,omitempty"`
	Commit       bool                     `json:"commit,omitempty"`
}

// FileResult reports an observed picker/export outcome, never an OS path.
type FileResult struct {
	Status EffectStatus    `json:"status"`
	File   *files.Document `json:"file,omitempty"`
	// Handle is populated in Go after a successful stream import. A
	// continuation that returns success owns it and must call Close.
	Handle *files.Handle `json:"-"`
}

// FileRespond handles a completed file/photo pick. Cancellation never invokes it.
type FileRespond func(context.Context, Request, FileResult) (Result, error)

func validateFiles(request FileRequest, continuations map[string]FileRespond, extensions *extension.Registry) error {
	operations := 0
	for _, present := range []bool{request.Pick != nil, request.Photo != nil, request.Export != nil, request.Extension != nil, request.StreamPick != nil, request.StreamExport != nil} {
		if present {
			operations++
		}
	}
	if request.ID == "" || len(request.ID) > 128 || operations != 1 {
		return errors.New("nativeui: exactly one file operation is required")
	}
	if request.acquires() {
		if continuations[request.ID] == nil {
			return errors.New("nativeui: file continuation is not registered")
		}
		if request.Photo != nil {
			return request.Photo.Validate()
		}
		if request.Extension != nil {
			_, err := extensions.Validate(*request.Extension)
			return err
		}
		if request.StreamPick != nil {
			return request.StreamPick.Validate()
		}
		return request.Pick.Validate()
	}
	if request.StreamExport != nil {
		return request.StreamExport.Validate()
	}
	return request.Export.Validate()
}

func (request FileRequest) acquires() bool {
	return request.Pick != nil || request.Photo != nil || request.Extension != nil || request.StreamPick != nil
}

func (request FileRequest) capability() Capability {
	if request.Photo != nil {
		if request.Photo.Source == photos.Camera {
			return CapabilityCamera
		}
		return CapabilityPhotos
	}
	return CapabilityFiles
}
