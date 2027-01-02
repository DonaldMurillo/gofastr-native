//go:build darwin

package desktop

import (
	"fmt"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/ebitengine/purego/objc"
	"github.com/hajimehoshi/ebiten/v2"
)

const (
	nsRectEdgeMinY = uint(1)
	nsRectEdgeMaxY = uint(3)
)

var (
	selInitWithItems                   = objc.RegisterName("initWithItems:")
	selSetDelegate                     = objc.RegisterName("setDelegate:")
	selShowRelativeToRectOfViewEdge    = objc.RegisterName("showRelativeToRect:ofView:preferredEdge:")
	selClosePicker                     = objc.RegisterName("close")
	selFileURLWithPath                 = objc.RegisterName("fileURLWithPath:")
	selVisibleRect                     = objc.RegisterName("visibleRect")
	selIsHiddenOrHasHiddenAncestor     = objc.RegisterName("isHiddenOrHasHiddenAncestor")
	selSetSubject                      = objc.RegisterName("setSubject:")
	selAutorelease                     = objc.RegisterName("autorelease")
	selDomain                          = objc.RegisterName("domain")
	selCode                            = objc.RegisterName("code")
	selSharePickerDelegateForService   = objc.RegisterName("sharingServicePicker:delegateForSharingService:")
	selSharePickerDidChooseService     = objc.RegisterName("sharingServicePicker:didChooseSharingService:")
	selShareServiceWillShareItems      = objc.RegisterName("sharingService:willShareItems:")
	selShareServiceSourceWindow        = objc.RegisterName("sharingService:sourceWindowForShareItems:sharingContentScope:")
	selShareServiceDidShareItems       = objc.RegisterName("sharingService:didShareItems:")
	selShareServiceDidFailToShareItems = objc.RegisterName("sharingService:didFailToShareItems:error:")

	darwinShareTasks sync.Map // objc.ID (delegate) -> *darwinShareTask
)

type darwinShareTask struct {
	mu       sync.Mutex
	owner    objc.ID
	picker   objc.ID
	delegate objc.ID
	service  objc.ID
	title    string
	done     bool
	settle   func(nativeui.EffectStatus)
}

func (t *darwinShareTask) finishOnMainThread(status nativeui.EffectStatus, closePicker bool) {
	t.mu.Lock()
	if t.done {
		t.mu.Unlock()
		return
	}
	t.done = true
	picker := t.picker
	delegate := t.delegate
	service := t.service
	settle := t.settle
	t.picker = 0
	t.delegate = 0
	t.service = 0
	t.settle = nil
	t.mu.Unlock()

	if delegate != 0 {
		darwinShareTasks.Delete(delegate)
	}
	if picker != 0 {
		picker.Send(selSetDelegate, objc.ID(0))
		if closePicker && objc.Send[bool](picker, selRespondsToSelector, selClosePicker) {
			picker.Send(selClosePicker)
		}
		picker.Send(selAutorelease)
	}
	if service != 0 {
		service.Send(selSetDelegate, objc.ID(0))
	}
	if delegate != 0 {
		delegate.Send(selAutorelease)
	}
	if settle != nil {
		settle(status)
	}
}

var registerDarwinShareDelegateClass = sync.OnceValues(func() (objc.Class, error) {
	methods := []objc.MethodDef{
		{
			Cmd: selSharePickerDelegateForService,
			Fn: func(self objc.ID, _ objc.SEL, picker, service objc.ID) objc.ID {
				task := lookupDarwinShareTask(self)
				if task == nil {
					return 0
				}
				task.mu.Lock()
				defer task.mu.Unlock()
				if task.done || task.picker != picker || (task.service != 0 && task.service != service) {
					return 0
				}
				task.service = service
				return self
			},
		},
		{
			Cmd: selSharePickerDidChooseService,
			Fn: func(self objc.ID, _ objc.SEL, picker, service objc.ID) {
				task := lookupDarwinShareTask(self)
				if task == nil {
					return
				}
				task.mu.Lock()
				if task.done || task.picker != picker {
					task.mu.Unlock()
					return
				}
				if service != 0 && task.service == 0 {
					task.service = service
					task.mu.Unlock()
					return
				}
				shouldCancel := service == 0 && task.service == 0
				task.mu.Unlock()
				if shouldCancel {
					task.finishOnMainThread(nativeui.EffectCancelled, false)
				}
			},
		},
		{
			Cmd: selShareServiceWillShareItems,
			Fn: func(self objc.ID, _ objc.SEL, service, _ objc.ID) {
				task := lookupDarwinShareTask(self)
				if task == nil {
					return
				}
				task.mu.Lock()
				active := !task.done && task.service == service
				title := task.title
				task.mu.Unlock()
				if active && title != "" {
					service.Send(selSetSubject, axString(title))
				}
			},
		},
		{
			Cmd: selShareServiceSourceWindow,
			Fn: func(self objc.ID, _ objc.SEL, service, _ objc.ID, _ uintptr) objc.ID {
				task := lookupDarwinShareTask(self)
				if task == nil {
					return 0
				}
				task.mu.Lock()
				defer task.mu.Unlock()
				if task.done || task.service != service {
					return 0
				}
				return task.owner
			},
		},
		{
			Cmd: selShareServiceDidShareItems,
			Fn: func(self objc.ID, _ objc.SEL, service, _ objc.ID) {
				task := lookupDarwinShareTask(self)
				if task == nil {
					return
				}
				task.mu.Lock()
				match := !task.done && task.service == service
				task.mu.Unlock()
				if match {
					task.finishOnMainThread(nativeui.EffectCompleted, false)
				}
			},
		},
		{
			Cmd: selShareServiceDidFailToShareItems,
			Fn: func(self objc.ID, _ objc.SEL, service, _, errObj objc.ID) {
				task := lookupDarwinShareTask(self)
				if task == nil {
					return
				}
				task.mu.Lock()
				match := !task.done && task.service == service
				task.mu.Unlock()
				if !match {
					return
				}
				domain := ""
				code := 0
				if errObj != 0 {
					domain, _ = axGoString(errObj.Send(selDomain))
					code = objc.Send[int](errObj, selCode)
				}
				task.finishOnMainThread(interpretDarwinShareError(domain, code), false)
			},
		},
	}
	cls, err := objc.RegisterClass("GoFastrGPUShareDelegate", objc.GetClass("NSObject"), nil, nil, methods)
	if err != nil {
		return 0, fmt.Errorf("desktop: register macOS share delegate: %w", err)
	}
	return cls, nil
})

func lookupDarwinShareTask(delegate objc.ID) *darwinShareTask {
	value, ok := darwinShareTasks.Load(delegate)
	if !ok {
		return nil
	}
	return value.(*darwinShareTask)
}

func presentDarwinShare(req macShareRequest, settle func(nativeui.EffectStatus)) func() {
	var task *darwinShareTask
	var immediate nativeui.EffectStatus
	ebiten.RunOnMainThread(func() {
		pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(selNewAutoreleasePool)
		defer pool.Send(selDrainPool)
		task, immediate = presentDarwinShareOnMainThread(req, settle)
	})
	if task == nil {
		if immediate == "" {
			immediate = nativeui.EffectFailed
		}
		settle(immediate)
		return nil
	}
	return func() {
		ebiten.RunOnMainThread(func() {
			pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(selNewAutoreleasePool)
			defer pool.Send(selDrainPool)
			task.finishOnMainThread(nativeui.EffectCancelled, true)
		})
	}
}

func presentDarwinShareOnMainThread(req macShareRequest, settle func(nativeui.EffectStatus)) (*darwinShareTask, nativeui.EffectStatus) {
	if !darwinWindowForegroundOnMainThread() {
		return nil, nativeui.EffectDenied
	}
	win := axFindWindow()
	if win == 0 {
		return nil, nativeui.EffectCancelled
	}
	content := win.Send(selContentView)
	if content == 0 || objc.Send[bool](content, selIsHiddenOrHasHiddenAncestor) {
		return nil, nativeui.EffectCancelled
	}
	visible := objc.Send[cgRect](content, selVisibleRect)
	if visible.Size.W <= 0 || visible.Size.H <= 0 {
		return nil, nativeui.EffectCancelled
	}
	items := buildDarwinShareItems(req)
	if len(items) == 0 {
		return nil, nativeui.EffectFailed
	}
	delegateClass, err := registerDarwinShareDelegateClass()
	if err != nil || delegateClass == 0 {
		return nil, nativeui.EffectFailed
	}
	pickerClass := objc.GetClass("NSSharingServicePicker")
	if pickerClass == 0 {
		return nil, nativeui.EffectFailed
	}
	picker := objc.ID(pickerClass).Send(selAlloc).Send(selInitWithItems, axArray(items))
	if picker == 0 {
		return nil, nativeui.EffectFailed
	}
	delegate := objc.ID(delegateClass).Send(selAlloc).Send(selInit)
	if delegate == 0 {
		picker.Send(selRelease)
		return nil, nativeui.EffectFailed
	}
	task := &darwinShareTask{
		owner:    win,
		picker:   picker,
		delegate: delegate,
		title:    req.title,
		settle:   settle,
	}
	darwinShareTasks.Store(delegate, task)
	picker.Send(selSetDelegate, delegate)
	anchor, edge := darwinShareAnchor(visible, objc.Send[bool](content, selIsFlipped))
	picker.Send(selShowRelativeToRectOfViewEdge, anchor, content, edge)
	return task, ""
}

func buildDarwinShareItems(req macShareRequest) []objc.ID {
	items := make([]objc.ID, 0, len(req.filePaths)+1)
	if req.text != "" {
		items = append(items, axString(req.text))
	}
	urlClass := objc.GetClass("NSURL")
	for _, path := range req.filePaths {
		if urlClass == 0 || path == "" {
			continue
		}
		if u := objc.ID(urlClass).Send(selFileURLWithPath, axString(path)); u != 0 {
			items = append(items, u)
		}
	}
	return items
}

func darwinShareAnchor(visible cgRect, flipped bool) (cgRect, uint) {
	y := visible.Origin.Y + visible.Size.H
	edge := nsRectEdgeMinY
	if flipped {
		y = visible.Origin.Y
		edge = nsRectEdgeMaxY
	}
	return cgRect{
		Origin: cgPoint{X: visible.Origin.X + visible.Size.W/2, Y: y},
		Size:   cgSize{W: 1, H: 1},
	}, edge
}
