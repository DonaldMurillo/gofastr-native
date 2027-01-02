//go:build !windows && !darwin

package desktop

type gpuAppMenu struct{}

func (*gpuWindow) appMenuUpdate() {}
func (*gpuWindow) appMenuClose()  {}
