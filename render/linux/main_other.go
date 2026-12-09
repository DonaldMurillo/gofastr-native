//go:build !linux

package linux

import (
	"errors"
	"fmt"
	"os"
)

// Main reports that the renderer needs Linux and returns 1.
func Main(app App) int {
	fmt.Fprintln(os.Stderr, Run(app))
	return 1
}

// Run returns an error: the renderer draws with GTK on Linux.
func Run(App) error {
	return errors.New("render/linux runs only on Linux")
}
