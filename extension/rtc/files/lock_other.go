//go:build !linux && !darwin && !windows

package files

import "os"

// Without file locks nobody can tell a killed process from a running one,
// so unfinished files of other processes are left alone.
const (
	canLock    = false
	removeOpen = true
)

func tryLock(*os.File) bool { return true }

func freeSpace(string) (int64, bool) { return 0, false }
