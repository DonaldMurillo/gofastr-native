//go:build !windows && !linux && !darwin

package desktop

import "context"

func platformFileDialogs(context.Context) fileDialogs { return fileDialogs{} }

func platformFileDropsAvailable() bool { return false }
