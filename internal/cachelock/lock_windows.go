//go:build windows

package cachelock

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const (
	lockfileFailImmediately = 0x00000001
	lockfileExclusiveLock   = 0x00000002
	errLockViolation        = syscall.Errno(33)
)

var (
	kernel32DLL  = syscall.NewLazyDLL("kernel32.dll")
	procLockFile = kernel32DLL.NewProc("LockFileEx")
	procUnlock   = kernel32DLL.NewProc("UnlockFileEx")
)

// Acquire holds the cache entry until the returned release function is called.
func Acquire(ctx context.Context, path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	handle := syscall.Handle(f.Fd())
	var ol syscall.Overlapped
	for {
		r1, _, callErr := procLockFile.Call(
			uintptr(handle),
			uintptr(lockfileExclusiveLock|lockfileFailImmediately),
			0,
			1,
			0,
			uintptr(unsafe.Pointer(&ol)),
		)
		if r1 != 0 {
			return func() {
				var uol syscall.Overlapped
				_, _, _ = procUnlock.Call(
					uintptr(handle),
					0,
					1,
					0,
					uintptr(unsafe.Pointer(&uol)),
				)
				_ = f.Close()
			}, nil
		}
		if !errors.Is(callErr, errLockViolation) {
			_ = f.Close()
			return nil, callErr
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}
