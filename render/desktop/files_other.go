//go:build !windows

package desktop

func platformFileDialog() fileDialog { return nil }

func platformFileDropsAvailable() bool { return false }
