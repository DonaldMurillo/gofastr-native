package winrange

import (
	"math"
	"syscall"
)

func setEntry() uintptr {
	return syscall.NewCallback(func(self *Provider, low, high uintptr) uintptr {
		return self.Set(math.Float64frombits(uint64(low) | uint64(high)<<32))
	})
}
