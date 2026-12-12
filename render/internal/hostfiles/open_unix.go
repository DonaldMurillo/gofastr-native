//go:build !windows

package hostfiles

import (
	"os"
	"syscall"
)

func openInputFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
