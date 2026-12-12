// Package streambind is the binary binding used by the Android host.
package streambind

import (
	"errors"

	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

const ChunkSize = filebridge.ChunkSize

func BeginImport(id, directory, name, mediaType string) error {
	return filebridge.BeginImport(id, directory, name, mediaType)
}

func WriteImport(id string, data []byte, count int) error {
	if count < 1 || count > len(data) || len(data) > ChunkSize {
		return errors.New("files: invalid import buffer")
	}
	return filebridge.WriteImport(id, data[:count])
}

func FinishImport(id string) error      { return filebridge.FinishImport(id) }
func FinishMultiImport(id string) error { return filebridge.FinishMultiImport(id) }
func ReadExport(id string, data []byte) (int, error) {
	return filebridge.ReadExport(id, data)
}
func Cancel(id string)  { filebridge.Cancel(id) }
func Release(id string) { filebridge.Release(id) }
