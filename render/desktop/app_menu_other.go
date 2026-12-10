//go:build linux || darwin

package desktop

type gpuAppMenu struct{}

func (*gpuWindow) appMenuUpdate() {}
func (*gpuWindow) appMenuClose()  {}
