//go:build !windows

package desktop

func platformFileDialog() fileDialog { return nil }
