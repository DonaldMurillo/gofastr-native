// Package macfilebind connects the generated AppKit host to admitted streams.
package macfilebind

import "github.com/DonaldMurillo/gofastr-native/internal/filebridge"

const ChunkSize = filebridge.ChunkSize

func BeginImport(id, directory, name, mediaType string) error {
	return filebridge.BeginImport(id, directory, name, mediaType)
}

func WriteImport(id string, data []byte) error { return filebridge.WriteImport(id, data) }
func FinishImport(id string) error             { return filebridge.FinishImport(id) }
func FinishMultiImport(id string) error        { return filebridge.FinishMultiImport(id) }

// ReadExport returns at most one chunk. Empty data marks a clean EOF.
func ReadExport(id string) ([]byte, error) {
	data := make([]byte, ChunkSize)
	n, err := filebridge.ReadExport(id, data)
	if err != nil {
		return nil, err
	}
	return data[:n], nil
}

func Check(id string) error { return filebridge.Check(id) }
func Cancel(id string)      { filebridge.Cancel(id) }
func Release(id string)     { filebridge.Release(id) }
