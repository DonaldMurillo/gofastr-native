package files

import (
	"context"
	"errors"
	"io"

	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

// Handle owns an imported snapshot. It can open independent readers until
// the owner closes it. Handles belong to the process that imported them.
type Handle = filebridge.Handle

// StreamInfo contains the selected filename, media type and observed byte count.
type StreamInfo = filebridge.Info

// ErrRevoked is returned when a closed handle or its reader is used.
var ErrRevoked = filebridge.ErrRevoked

// StreamPick describes a single import. MaxBytes is the application's positive
// disk budget for the snapshot. Extensions include their leading dot.
type StreamPick struct {
	Title      string   `json:"title"`
	Extensions []string `json:"extensions,omitempty"`
	MaxBytes   int64    `json:"maxBytes"`
}

func (pick StreamPick) Validate() error {
	if pick.MaxBytes < 1 {
		return errors.New("files: an import byte limit is required")
	}
	return validatePicker(pick.Title, pick.Extensions)
}

// Accept checks the selected metadata before the renderer reads the input.
func (pick StreamPick) Accept(name, mediaType string) error {
	if err := validateMetadata(name, mediaType); err != nil {
		return err
	}
	return acceptExtension(pick.Extensions, name)
}

// StreamExport asks the renderer to save one file. Open runs on a worker
// after the user chooses a destination. It must observe context cancellation.
// The returned reader's Close must be safe to call during Read and unblock
// a pending read. The renderer owns and closes that reader.
type StreamExport struct {
	Name      string                                       `json:"name"`
	MediaType string                                       `json:"mediaType"`
	Open      func(context.Context) (io.ReadCloser, error) `json:"-"`
}

func (export StreamExport) Validate() error {
	if export.Open == nil {
		return errors.New("files: an export source is required")
	}
	return validateMetadata(export.Name, export.MediaType)
}
