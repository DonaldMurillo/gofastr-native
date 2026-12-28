//go:build linux || darwin

package files

import (
	"os"

	"golang.org/x/sys/unix"
)

const (
	canLock    = true
	removeOpen = true
)

// tryLock takes the lock of a running process on file, without waiting.
func tryLock(file *os.File) bool {
	return unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil
}

func freeSpace(dir string) (int64, bool) {
	var stat unix.Statfs_t
	if unix.Statfs(dir, &stat) != nil {
		return 0, false
	}
	free := uint64(stat.Bavail) * uint64(stat.Bsize)
	return int64(min(free, 1<<62)), true
}
