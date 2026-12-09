//go:build !windows && !darwin && !linux

package desktop

import (
	"context"
	"errors"
)

func run(context.Context, func() View, <-chan struct{}) error {
	return errors.New("the desktop renderer currently requires Windows, macOS or Linux")
}

func runNative(ctx context.Context, view func() View, updates <-chan struct{}) error {
	return run(ctx, view, updates)
}
