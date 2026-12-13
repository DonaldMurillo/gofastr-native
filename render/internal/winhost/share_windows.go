package winhost

import (
	"context"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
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
	wmTimer     = 0x0113
	wmNCDestroy = 0x0082
	sharePoll   = 100 * time.Millisecond
)

// A share belongs to one top-level HWND. Only the owner thread manages the
// subscription to its DataTransferManager, timer, and subclass. WinRT can
// invoke package delegates on another thread.
type windowShare struct {
	shareSettlement
	ctx       context.Context
	timer     uintptr
	answer    func(nativeui.EffectStatus)
	requested shareSubscription
	preparing *fileSharePreparation
	showing   bool
	ownerLost bool

	mu          sync.Mutex
	title, text string
	closed      bool
	canceled    shareSubscription
	completed   shareSubscription
	offer       *shareFileOffer
	offeredDir  *stagedShare
}

var (
	windowShares sync.Map
	shareTimerID atomic.Uint32
)

// showShare starts one share from a foreground action on the HWND's thread.
// It returns an immediate status on refusal, or answers later on that thread.
func showShare(owner uintptr, request sharing.Request, answer func(nativeui.EffectStatus)) nativeui.EffectStatus {
	foreground, _, _ := shareForeground.Call()
	thread, _, _ := shareWindowThread.Call(owner, 0)
	if owner == 0 || owner != foreground || uint32(thread) != windows.GetCurrentThreadId() {
		return nativeui.EffectFailed
	}
	hr, _, _ := roInitialize.Call(0) // RO_INIT_SINGLETHREADED
	if int32(hr) < 0 {
		return nativeui.EffectUnsupported
	}
	share := &windowShare{
		shareSettlement: shareSettlement{owner: owner, started: time.Now()},
		title:           request.Title, text: request.Text, answer: answer,
	}
	if _, busy := windowShares.LoadOrStore(owner, share); busy {
		roUninitialize.Call()
		return nativeui.EffectFailed
	}
	status := share.start(request)
	if status != "" {
		if !share.ownerLost {
			share.observe(status)
		}
		share.close()
	}
	return status
}

func (s *windowShare) start(request sharing.Request) nativeui.EffectStatus {
	if !s.watchOwner() {
		return nativeui.EffectFailed
	}
	// COM calls can dispatch messages while the owner is preparing a share.
	s.showing = true
	defer func() { s.showing = false }()
	if len(request.Files) == 0 {
		return s.show()
	}
	var status nativeui.EffectStatus
	s.preparing, status = prepareShareFiles(request.Files)
	if s.ownerLost {
		return nativeui.EffectFailed
	}
	return status
}

// showStagedShare hands already-staged files to the Windows Share UI on the
// owner HWND's thread. It always takes ownership of dir and cleans it up on
// any synchronous refusal or cancellation.
func showStagedShare(ctx context.Context, owner uintptr, title, text string, dir *stagedShare, paths []string, answer func(nativeui.EffectStatus)) nativeui.EffectStatus {
	if ctx != nil && ctx.Err() != nil {
		retireStagedShare(dir, false)
		return nativeui.EffectCancelled
	}
	foreground, _, _ := shareForeground.Call()
	thread, _, _ := shareWindowThread.Call(owner, 0)
	if owner == 0 || owner != foreground || uint32(thread) != windows.GetCurrentThreadId() {
		retireStagedShare(dir, false)
		return nativeui.EffectFailed
	}
	hr, _, _ := roInitialize.Call(0) // RO_INIT_SINGLETHREADED
	if int32(hr) < 0 {
		retireStagedShare(dir, false)
		return nativeui.EffectUnsupported
	}
	share := &windowShare{
		shareSettlement: shareSettlement{owner: owner, started: time.Now()},
		ctx:             ctx,
		title:           title, text: text, answer: answer,
	}
	if _, busy := windowShares.LoadOrStore(owner, share); busy {
		roUninitialize.Call()
		retireStagedShare(dir, false)
		return nativeui.EffectFailed
	}
	status := share.startStaged(dir, paths)
	if status != "" {
		if !share.ownerLost {
			share.observe(status)
		}
		share.close()
	}
	return status
}

func (s *windowShare) startStaged(dir *stagedShare, paths []string) nativeui.EffectStatus {
	if !s.watchOwner() {
		retireStagedShare(dir, false)
		return nativeui.EffectFailed
	}
	s.showing = true
	defer func() { s.showing = false }()
	if s.ctx != nil && s.ctx.Err() != nil {
		retireStagedShare(dir, false)
		return nativeui.EffectCancelled
	}
	var status nativeui.EffectStatus
	s.preparing, status = prepareStagedShareFiles(dir, paths)
	if s.ownerLost {
		return nativeui.EffectFailed
	}
	if s.ctx != nil && s.ctx.Err() != nil {
		return nativeui.EffectCancelled
	}
	return status
}

func (s *windowShare) show() nativeui.EffectStatus {
	interop := shareFactory(shareManagerClass, &iidShareInterop)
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
	foreground, _, _ := shareForeground.Call()
	if s.ownerLost || foreground != s.owner || (s.ctx != nil && s.ctx.Err() != nil) {
		return nativeui.EffectCancelled
	}
	s.mu.Lock()
	s.started = time.Now()
	s.mu.Unlock()
	hr = interop.call(interopShowForWindow, s.owner)
	if s.ownerLost {
		return nativeui.EffectFailed
	}
	if int32(hr) < 0 {
		return shareLaunchFailure(hr)
	}
	if s.ctx != nil && s.ctx.Err() != nil {
		return nativeui.EffectCancelled
	}
	return ""
}

func (s *windowShare) advanceFiles(now time.Time) {
	if s.ctx != nil && s.ctx.Err() != nil {
		s.observe(nativeui.EffectCancelled)
		s.finish(nativeui.EffectCancelled)
		return
	}
	s.showing = true
	offer, status := s.preparing.poll()
	if offer == nil && status == "" && now.Sub(s.started) >= shareDataDeadline {
		status = nativeui.EffectFailed
	}
	if offer != nil {
		s.preparing.close()
		s.preparing = nil
		s.mu.Lock()
		s.offer = offer
		s.mu.Unlock()
		if s.ctx != nil && s.ctx.Err() != nil {
			status = nativeui.EffectCancelled
		} else if !s.ownerLost {
			status = s.show()
		}
	}
	s.showing = false
	if s.ownerLost {
		endStatus := nativeui.EffectFailed
		if s.ctx != nil {
			endStatus = nativeui.EffectCancelled
		}
		s.observe(endStatus)
		s.finish(endStatus)
	} else if status != "" {
		s.observe(status)
		s.finish(status)
	}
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
				endStatus := nativeui.EffectFailed
				if s.ctx != nil {
					endStatus = nativeui.EffectCancelled
				}
				s.observe(endStatus)
				s.finish(endStatus)
			}
		case message == wmTimer && wparam == id:
			if !s.showing {
				if s.ctx != nil && s.ctx.Err() != nil {
					s.observe(nativeui.EffectCancelled)
					s.finish(nativeui.EffectCancelled)
					return 0
				}
				if s.preparing != nil {
					s.advanceFiles(time.Now())
					return 0
				}
				foreground, _, _ := shareForeground.Call()
				s.mu.Lock()
				status := s.poll(time.Now(), foreground)
				s.mu.Unlock()
				if status != "" {
					s.finish(status)
				}
			}
			return 0
		}
	}
	result, _, _ := shareDefaultSubclass.Call(hwnd, message, wparam, lparam)
	return result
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
	offer, offeredDir := s.offer, s.offeredDir
	keepOfferedFiles := s.keepOfferedFilesLocked()
	s.offer, s.offeredDir = nil, nil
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
	if s.preparing != nil {
		s.preparing.close()
		s.preparing = nil
	}
	if offer != nil {
		offer.items.release()
		retireStagedShare(offer.dir, false)
	}
	retireStagedShare(offeredDir, keepOfferedFiles)
	roUninitialize.Call()
	return true
}

func (s *windowShare) provide(args *shareCOM) {
	s.mu.Lock()
	title, text, offer := s.title, s.text, s.offer
	s.title, s.text = "", ""
	s.offer = nil
	s.mu.Unlock()
	if text == "" && offer == nil {
		return // One DataRequested callback can consume this action's payload.
	}
	if title == "" {
		title = "Shared text"
		if offer != nil {
			title = "Shared files"
		}
	}
	if offer != nil {
		defer func() {
			offer.items.release()
			retireStagedShare(offer.dir, false)
		}()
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
		s.failRequest(request, offer != nil)
		return
	}
	defer data.release()
	thread, _, _ := shareWindowThread.Call(s.owner, 0)
	if thread == 0 || (s.ctx != nil && s.ctx.Err() != nil) || !setSharePackage(data, title, text, offer) {
		if s.ctx != nil && s.ctx.Err() != nil {
			s.observe(nativeui.EffectCancelled)
		}
		s.failRequest(request, offer != nil)
		return
	}
	canceled := s.watch(data, &iidPackageCancel, packageAddShareCanceled, iidShareCanceled, nativeui.EffectCancelled)
	completed := s.watch(data, &iidPackageCompletion, packageAddShareCompleted, iidShareCompleted, nativeui.EffectCompleted)
	s.mu.Lock()
	if s.closed {
		keep := s.keepOfferedFilesLocked()
		s.mu.Unlock()
		canceled.close()
		completed.close()
		if offer != nil {
			retireStagedShare(offer.dir, keep)
			offer.dir = nil
		}
		return
	}
	s.canceled, s.completed = canceled, completed
	s.handedOff, s.hasCancelEvent = true, canceled.source != nil
	if offer != nil {
		s.offeredDir, offer.dir = offer.dir, nil
	}
	s.mu.Unlock()
}

func setSharePackage(data *shareCOM, title, text string, offer *shareFileOffer) bool {
	properties := data.read(packageGetProperties)
	if properties == nil {
		return false
	}
	defer properties.release()
	caption := newHString(title)
	defer windowsDeleteString.Call(caption)
	if caption == 0 || int32(properties.call(propertiesSetTitle, caption)) < 0 ||
		int32(data.call(packageSetOperation, dataPackageOperationCopy)) < 0 {
		return false
	}
	if text != "" {
		body := newHString(text)
		defer windowsDeleteString.Call(body)
		if body == 0 || int32(data.call(packageSetText, body)) < 0 {
			return false
		}
	}
	return offer == nil || int32(data.call(packageSetStorageItems, uintptr(unsafe.Pointer(offer.items)), 1)) >= 0
}

func (s *windowShare) failRequest(request *shareCOM, files bool) {
	display := "Could not prepare text for sharing."
	if files {
		display = "Could not prepare files for sharing."
	}
	if message := newHString(display); message != 0 {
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

func (s *windowShare) keepOfferedFilesLocked() bool {
	return (s.result == "" || s.result == nativeui.EffectCompleted) && (s.ctx == nil || s.ctx.Err() == nil)
}

func (s *windowShare) observe(status nativeui.EffectStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.shareSettlement.observe(status)
	}
}
