//go:build !unix

package linux

import (
	"errors"
	"os"
)

func verifyPrivateShareDir(info os.FileInfo) error {
	if info == nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("linux: share staging directory must be a real directory")
	}
	return nil
}
