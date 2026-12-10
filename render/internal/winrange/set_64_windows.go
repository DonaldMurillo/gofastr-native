//go:build amd64 || arm64

package winrange

import (
	"math"
	"syscall"
)

// NewCallback reads integer argument registers. SetValue's COM signature
// passes its double in a floating-point register, so an assembly entry
// moves those bits to the integer register before calling the Go callback.
func setEntry() uintptr

var setCallback = syscall.NewCallback(func(self *Provider, bits uintptr) uintptr {
	return self.Set(math.Float64frombits(uint64(bits)))
})
