//go:build !windows

package windows

import (
	"errors"
	"fmt"
	"os"
)

// Main reports that the renderer needs Windows and returns 1.
func Main(app App) int {
	fmt.Fprintln(os.Stderr, Run(app))
	return 1
}

// Run returns an error: the renderer draws with Win32 controls.
func Run(App) error {
	return errors.New("render/windows runs only on Windows")
}
