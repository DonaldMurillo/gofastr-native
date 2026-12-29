//go:build !(darwin || linux || freebsd || netbsd || openbsd || dragonfly || windows)

package cachelock

import "context"

// Acquire is a no-op on platforms without a file lock implementation.
func Acquire(context.Context, string) (func(), error) {
	return func() {}, nil
}
