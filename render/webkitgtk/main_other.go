//go:build !linux

package webkitgtk

import (
	"errors"
	"fmt"
	"os"
)

// Main reports that the host needs Linux and returns 1.
func Main(app App) int {
	fmt.Fprintln(os.Stderr, Run(app))
	return 1
}

// Run returns an error: the host shows pages with WebKitGTK on Linux.
func Run(App) error {
	return errors.New("render/webkitgtk runs only on Linux")
}
