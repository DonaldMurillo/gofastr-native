package files

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

// Handle owns an imported snapshot. It can open independent readers until
// the owner closes it. Handles belong to the process that imported them.
type Handle = filebridge.Handle

// StreamInfo contains the selected filename, media type and observed byte count.
type StreamInfo = filebridge.Info

// ErrRevoked is returned when a closed handle or its reader is used.
var ErrRevoked = filebridge.ErrRevoked

// NewHandle makes a handle for a file the app already has on disk, such as
// one it received, so that it can be shared or exported without a second
// copy. The handle owns file and closes it. The app must not change or
// remove the file's bytes while the handle is open.
func NewHandle(file *os.File, name, mediaType string) (*Handle, error) {
	if err := validateMetadata(name, mediaType); err != nil {
		if file != nil {
			_ = file.Close()
		}
		return nil, err
	}
	return filebridge.NewHandle(file, name, mediaType)
}

// MaxStreamBytes is the default combined byte ceiling for bounded streamed file
// transfers such as streamed outgoing shares.
const MaxStreamBytes = 64 << 20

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

// MaxPickedFiles is the largest selection supported by MultiPick.
const MaxPickedFiles = 32

// MultiPick imports one or more files as a set of private snapshots.
// MaxBytes caps each snapshot and MaxTotalBytes caps their combined size.
// Extensions include their leading dot.
type MultiPick struct {
	Title         string   `json:"title"`
	Extensions    []string `json:"extensions,omitempty"`
	MaxFiles      int      `json:"maxFiles"`
	MaxBytes      int64    `json:"maxBytes"`
	MaxTotalBytes int64    `json:"maxTotalBytes"`
}

func (pick MultiPick) Validate() error {
	if pick.MaxFiles < 1 || pick.MaxFiles > MaxPickedFiles || pick.MaxBytes < 1 || pick.MaxTotalBytes < 1 {
		return errors.New("files: invalid multi-file picker limits")
	}
	return validatePicker(pick.Title, pick.Extensions)
}

// Accept checks each selected file's metadata against the request.
func (pick MultiPick) Accept(name, mediaType string) error {
	return (StreamPick{Extensions: pick.Extensions}).Accept(name, mediaType)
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
