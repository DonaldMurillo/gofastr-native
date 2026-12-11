//go:build !windows

package winhost

import "os"

func isReparsePoint(info os.FileInfo) bool {
	return info != nil && info.Mode()&os.ModeSymlink != 0
}
