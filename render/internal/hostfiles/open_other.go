//go:build !linux

package hostfiles

import "os"

func openPickedFile(path string) (*os.File, error) {
	return os.Open(path)
}
