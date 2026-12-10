package hostfiles

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// TransferStream copies one file using the runtime's opaque transfer ID.
// For an export, commit can dispatch the final rename to the window thread.
func TransferStream(id, path, dir string, pick *files.StreamPick, commit func(func() error) error) nativeui.EffectStatus {
	if filebridge.Check(id) != nil {
		return nativeui.EffectCancelled
	}
	var err error
	if pick != nil {
		err = importStream(id, path, dir, pick.MaxBytes)
	} else {
		err = writeFile(path, func(file *os.File) error { return copyExport(id, file) }, func(rename func() error) error {
			replace := func() error {
				if err := filebridge.Check(id); err != nil {
					return err
				}
				return rename()
			}
			if commit != nil {
				return commit(replace)
			}
			return replace()
		})
	}
	switch {
	case err == nil:
		return nativeui.EffectCompleted
	case filebridge.Check(id) != nil:
		return nativeui.EffectCancelled
	case errors.Is(err, os.ErrPermission):
		return nativeui.EffectDenied
	default:
		return nativeui.EffectFailed
	}
}

// copyExport writes the source until it ends cleanly. A failed write
// stops the export, so a short file is never renamed into place.
func copyExport(id string, file io.Writer) error {
	buf := make([]byte, filebridge.ChunkSize)
	for {
		n, err := filebridge.ReadExport(id, buf)
		if err != nil || n == 0 {
			return err
		}
		if _, err := file.Write(buf[:n]); err != nil {
			return err
		}
	}
}

func importStream(id, path, dir string, maxBytes int64) error {
	input, err := os.Open(path)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return errors.New("invalid input file")
	}
	if err := filebridge.BeginImport(id, dir, filepath.Base(path), mediaType(path)); err != nil {
		return err
	}
	buf := make([]byte, filebridge.ChunkSize)
	remaining := info.Size()
	for {
		if err := filebridge.Check(id); err != nil {
			return err
		}
		n, err := input.Read(buf)
		if n > 0 {
			remaining -= int64(n)
			if writeErr := filebridge.WriteImport(id, buf[:n]); writeErr != nil {
				return writeErr
			}
		}
		if err == io.EOF {
			if remaining != 0 {
				return errors.New("input file changed size")
			}
			if err := input.Close(); err != nil {
				return err
			}
			return filebridge.FinishImport(id)
		}
		if err != nil {
			return err
		}
	}
}
