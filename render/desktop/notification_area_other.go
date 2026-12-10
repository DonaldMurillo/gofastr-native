//go:build linux || darwin

package desktop

type gpuNotificationArea struct{}

func (*gpuWindow) notificationAreaSync()        {}
func (*gpuWindow) notificationAreaUpdate() bool { return false }
func (*gpuWindow) notificationAreaClose()       {}
