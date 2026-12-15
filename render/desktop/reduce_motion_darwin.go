package desktop

import "github.com/ebitengine/purego/objc"

// platformReduceMotion reads System Settings' Reduce Motion.
func platformReduceMotion() bool {
	workspace := objc.ID(objc.GetClass("NSWorkspace")).Send(objc.RegisterName("sharedWorkspace"))
	if workspace == 0 {
		return false
	}
	return objc.Send[bool](workspace, objc.RegisterName("accessibilityDisplayShouldReduceMotion"))
}
