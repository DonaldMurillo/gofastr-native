//go:build !windows

package desktop

func platformFileDialogs() fileDialogs { return fileDialogs{} }

func platformFileDropsAvailable() bool { return false }
