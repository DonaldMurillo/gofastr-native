//go:build windows

package hostfiles

import "os"

func openInputFile(path string) (*os.File, error) {
	return os.Open(path)
}
