//go:build !windows && !linux

package desktop

import "context"

func platformFileDialogs(context.Context) fileDialogs { return fileDialogs{} }

func platformFileDropsAvailable() bool { return false }
