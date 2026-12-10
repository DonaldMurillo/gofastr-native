package winhost

import (
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

var (
	shareUser32          = windows.NewLazySystemDLL("user32.dll")
	shareForeground      = shareUser32.NewProc("GetForegroundWindow")
	shareWindowThread    = shareUser32.NewProc("GetWindowThreadProcessId")
	shareSetTimer        = shareUser32.NewProc("SetTimer")
	shareKillTimer       = shareUser32.NewProc("KillTimer")
	shareComctl          = windows.NewLazySystemDLL("comctl32.dll")
	shareSetSubclass     = shareComctl.NewProc("SetWindowSubclass")
	shareRemoveSubclass  = shareComctl.NewProc("RemoveWindowSubclass")
	shareDefaultSubclass = shareComctl.NewProc("DefSubclassProc")
)

const (
	wmTimer              = 0x0113
	wmNCDestroy          = 0x0082
	sharePoll            = 100 * time.Millisecond
	shareDataDeadline    = 5 * time.Second
	shareChooserDeadline = 30 * time.Second
	shareReturnGrace     = 500 * time.Millisecond
	shareFallbackTitle   = "Shared text"
	shareFailedDisplay   = "Could not prepare text for sharing."
)

// A share belongs to one top-level HWND. Only the owner thread manages the
// subscription to its DataTransferManager, timer, and subclass. WinRT can
// invoke package delegates on another thread.
type windowShare struct {
	owner, timer uintptr
	started      time.Time
	answer       func(nativeui.EffectStatus)
	requested    shareSubscription
	showing      bool
	ownerLost    bool

	mu          sync.Mutex
	title, text string
	closed      bool
	handedOff   bool
	result      nativeui.EffectStatus
	canceled    shareSubscription
	completed   shareSubscription

	leftOwner bool
	returned  time.Time
}

var (
	windowShares sync.Map
	shareTimerID atomic.Uint32
)

// showTextShare starts one share from a foreground action on the HWND's thread.
// It returns an immediate status on refusal, or answers later on that thread.
func showTextShare(owner uintptr, title, text string, answer func(nativeui.EffectStatus)) nativeui.EffectStatus {
	foreground, _, _ := shareForeground.Call()
	thread, _, _ := shareWindowThread.Call(owner, 0)
	if owner == 0 || owner != foreground || uint32(thread) != windows.GetCurrentThreadId() {
		return nativeui.EffectFailed
	}
	hr, _, _ := roInitialize.Call(0) // RO_INIT_SINGLETHREADED
	if int32(hr) < 0 {
		return nativeui.EffectUnsupported
	}
	share := &windowShare{owner: owner, title: title, text: text, started: time.Now(), answer: answer}
	if _, busy := windowShares.LoadOrStore(owner, share); busy {
		roUninitialize.Call()
		return nativeui.EffectFailed
	}
	if status := share.show(); status != "" {
		share.close()
		return status
	}
	return ""
}

func (s *windowShare) show() nativeui.EffectStatus {
	interop := shareFactory(&iidShareInterop)
	if interop == nil {
		return nativeui.EffectUnsupported
	}
	defer interop.release()
	manager, hr := interop.managerForWindow(s.owner)
	if int32(hr) < 0 {
		return shareLaunchFailure(hr)
	}
	if manager == nil {
		return nativeui.EffectUnsupported
	}
	defer manager.release()
	s.requested = manager.subscribe(shareAddDataRequested, iidDataRequested, s.provide)
	if s.requested.source == nil {
		return nativeui.EffectFailed
	}
	if !s.watchOwner() {
		return nativeui.EffectFailed
	}
	// COM may dispatch window messages during this call.
	s.showing = true
	hr = interop.call(interopShowForWindow, s.owner)
	s.showing = false
	if s.ownerLost {
		return nativeui.EffectFailed
	}
	if int32(hr) < 0 {
		return shareLaunchFailure(hr)
	}
	return ""
}

func (s *windowShare) watchOwner() bool {
	// The subclass owns teardown even when the host's window loop exits.
	id := uintptr(shareTimerID.Add(1) + 0x47000000)
	if ok, _, _ := shareSetSubclass.Call(s.owner, shareOwnerProc, id, 0); ok == 0 {
		return false
	}
	if ok, _, _ := shareSetTimer.Call(s.owner, id, uintptr(sharePoll/time.Millisecond), 0); ok == 0 {
		shareRemoveSubclass.Call(s.owner, shareOwnerProc, id)
		return false
	}
	s.timer = id
	return true
}

func shareLaunchFailure(hr uint32) nativeui.EffectStatus {
	switch hr {
	case 0x800704c7: // HRESULT_FROM_WIN32(ERROR_CANCELLED)
		return nativeui.EffectCancelled
	case 0x80004001, 0x80070032, 0x80040154: // E_NOTIMPL, ERROR_NOT_SUPPORTED, REGDB_E_CLASSNOTREG
		return nativeui.EffectUnsupported
	default:
		return nativeui.EffectFailed
	}
}

var shareOwnerProc uintptr

func init() {
	shareOwnerProc = syscall.NewCallback(shareWindowMessage)
}

func shareWindowMessage(hwnd, message, wparam, lparam, id, _ uintptr) uintptr {
	if value, ok := windowShares.Load(hwnd); ok {
		s := value.(*windowShare)
		switch {
		case message == wmNCDestroy:
			s.ownerLost = true
			if !s.showing {
				s.finish(nativeui.EffectFailed)
			}
		case message == wmTimer && wparam == id:
			if !s.showing {
				foreground, _, _ := shareForeground.Call()
				if status := s.poll(time.Now(), foreground); status != "" {
					s.finish(status)
				}
			}
			return 0
		}
	}
	result, _, _ := shareDefaultSubclass.Call(hwnd, message, wparam, lparam)
	return result
}

func (s *windowShare) poll(now time.Time, foreground uintptr) nativeui.EffectStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.result != "" {
		return s.result
	}
	if !s.handedOff {
		if now.Sub(s.started) >= shareDataDeadline {
			s.result = nativeui.EffectFailed
		}
		return s.result
	}
	// Some chooser actions have no ending event. Allow cancellation to arrive
	// when focus returns, and bound the wait when focus never returns.
	if foreground != s.owner {
		s.leftOwner = true
		s.returned = time.Time{}
	} else if s.leftOwner && s.returned.IsZero() {
		s.returned = now
	}
	if s.canceled.source == nil || now.Sub(s.started) >= shareChooserDeadline ||
		(!s.returned.IsZero() && now.Sub(s.returned) >= shareReturnGrace) {
		s.result = nativeui.EffectCompleted
	}
	return s.result
}

func (s *windowShare) finish(status nativeui.EffectStatus) {
	answer := s.answer
	if s.close() {
		answer(status)
	}
}

func (s *windowShare) close() bool {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false
	}
	s.closed = true
	s.title, s.text = "", ""
	s.answer = nil
	canceled, completed := s.canceled, s.completed
	s.canceled, s.completed = shareSubscription{}, shareSubscription{}
	s.mu.Unlock()
	windowShares.Delete(s.owner)
	if s.timer != 0 {
		shareKillTimer.Call(s.owner, s.timer)
		shareRemoveSubclass.Call(s.owner, shareOwnerProc, s.timer)
		s.timer = 0
	}
	s.requested.close()
	s.requested = shareSubscription{}
	canceled.close()
	completed.close()
	roUninitialize.Call()
	return true
}

func (s *windowShare) provide(args *shareCOM) {
	s.mu.Lock()
	title, text := s.title, s.text
	s.title, s.text = "", ""
	s.mu.Unlock()
	if text == "" {
		return // One DataRequested callback can consume this action's text.
	}
	if title == "" {
		title = shareFallbackTitle
	}
	if args == nil {
		s.observe(nativeui.EffectFailed)
		return
	}
	request := args.read(eventArgsGetRequest)
	if request == nil {
		s.observe(nativeui.EffectFailed)
		return
	}
	defer request.release()
	data := request.read(requestGetData)
	if data == nil {
		s.failRequest(request)
		return
	}
	defer data.release()
	thread, _, _ := shareWindowThread.Call(s.owner, 0)
	if thread == 0 || !setShareText(data, title, text) {
		s.failRequest(request)
		return
	}
	canceled := s.watch(data, &iidPackageCancel, packageAddShareCanceled, iidShareCanceled, nativeui.EffectCancelled)
	completed := s.watch(data, &iidPackageCompletion, packageAddShareCompleted, iidShareCompleted, nativeui.EffectCompleted)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		canceled.close()
		completed.close()
		return
	}
	s.canceled, s.completed, s.handedOff = canceled, completed, true
	s.mu.Unlock()
}

func setShareText(data *shareCOM, title, text string) bool {
	properties := data.read(packageGetProperties)
	if properties == nil {
		return false
	}
	defer properties.release()
	caption, body := newHString(title), newHString(text)
	defer windowsDeleteString.Call(caption)
	defer windowsDeleteString.Call(body)
	return caption != 0 && body != 0 &&
		int32(properties.call(propertiesSetTitle, caption)) >= 0 &&
		int32(data.call(packageSetOperation, dataPackageOperationCopy)) >= 0 &&
		int32(data.call(packageSetText, body)) >= 0
}

func (s *windowShare) failRequest(request *shareCOM) {
	if message := newHString(shareFailedDisplay); message != 0 {
		request.call(requestFailWithText, message)
		windowsDeleteString.Call(message)
	}
	s.observe(nativeui.EffectFailed)
}

func (s *windowShare) watch(data *shareCOM, iid *windows.GUID, slot int, handler windows.GUID, status nativeui.EffectStatus) shareSubscription {
	if events := data.query(iid); events != nil {
		defer events.release()
		return events.subscribe(slot, handler, func(*shareCOM) { s.observe(status) })
	}
	return shareSubscription{}
}

func (s *windowShare) observe(status nativeui.EffectStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed && s.result == "" {
		s.result = status
	}
}
