package hostfiles

import (
	"os"

	"golang.org/x/sys/unix"
)

func openPickedFile(path string) (*os.File, error) {
	// A FIFO with no writer blocks a normal open before the caller can stat it.
	return os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
}
