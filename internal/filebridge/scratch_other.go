//go:build !windows

package filebridge

import "os"

func scratchFile(dir string) (*os.File, error) {
	file, err := os.CreateTemp(dir, ".gofastr-import-*")
	if err != nil {
		return nil, err
	}
	// Android can unlink the name while the open descriptor owns the data.
	if err := os.Remove(file.Name()); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}
