package desktop

import (
	"sync"
	"sync/atomic"

	"github.com/ebitengine/purego/objc"
)

var (
	occlusionOnce sync.Once
	occlusionWake atomic.Pointer[func()]
)

// watchOcclusion calls wake on the main thread each time one of the
// app's windows is covered or uncovered. Ebitengine does not present
// frames while the window is fully covered, and the window draws only
// when something changes, so without a frame on uncovering it would show
// what it drew before it was covered.
func watchOcclusion(wake func()) {
	occlusionWake.Store(&wake)
	occlusionOnce.Do(func() {
		changed := objc.RegisterName("gofastrOcclusionChanged:")
		class, err := objc.RegisterClass("GofastrOcclusionObserver", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{{
			Cmd: changed,
			Fn: func(objc.ID, objc.SEL, objc.ID) {
				if wake := occlusionWake.Load(); wake != nil {
					(*wake)()
				}
			},
		}})
		if err != nil {
			return
		}
		observer := objc.ID(class).Send(objc.RegisterName("new"))
		name := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("alloc")).
			Send(objc.RegisterName("initWithUTF8String:"), "NSWindowDidChangeOcclusionStateNotification")
		center := objc.ID(objc.GetClass("NSNotificationCenter")).Send(objc.RegisterName("defaultCenter"))
		center.Send(objc.RegisterName("addObserver:selector:name:object:"), observer, changed, name, objc.ID(0))
	})
}
