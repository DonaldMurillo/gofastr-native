//go:build unix

package linux

import (
	"errors"
	"os"
	"syscall"
)

func verifyPrivateShareDir(info os.FileInfo) error {
	if info == nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("linux: share staging directory must be a real directory")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return errors.New("linux: share staging directory must be private (0700)")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) {
		return errors.New("linux: share staging directory must be owned by the current user")
	}
	return nil
}
