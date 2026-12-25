//go:build !(darwin || linux || freebsd || netbsd || openbsd || dragonfly || windows)

package javacheck

import "context"

func lockFile(context.Context, string) (func(), error) {
	return func() {}, nil
}
