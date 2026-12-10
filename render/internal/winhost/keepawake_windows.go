package winhost

var setThreadExecutionState = kernel32.NewProc("SetThreadExecutionState")

func setExecutionState(flags uint32) uint32 {
	if setThreadExecutionState.Find() != nil {
		return 0
	}
	prev, _, _ := setThreadExecutionState.Call(uintptr(flags))
	return uint32(prev)
}
