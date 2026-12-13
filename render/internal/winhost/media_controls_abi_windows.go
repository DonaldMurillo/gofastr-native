package winhost

import (
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

var (
	smtcActivateInstance = combase.NewProc("RoActivateInstance")
	oleaut32             = windows.NewLazySystemDLL("oleaut32.dll")
	dispCallFunc         = oleaut32.NewProc("DispCallFunc")
)

// Media controls use the WinRT interfaces in windows.media.h and
// ISystemMediaTransportControlsInterop in SystemMediaTransportControlsInterop.h.
var (
	iidSMTCInterop             = windows.GUID{Data1: 0xddb0472d, Data2: 0xc911, Data3: 0x4a1f, Data4: [8]byte{0x86, 0xd9, 0xdc, 0x3d, 0x71, 0xa9, 0x5f, 0x5a}}
	iidSMTC                    = windows.GUID{Data1: 0x99fa3ff4, Data2: 0x1742, Data3: 0x42a6, Data4: [8]byte{0x90, 0x2e, 0x08, 0x7d, 0x41, 0xf9, 0x65, 0xec}}
	iidSMTC2                   = windows.GUID{Data1: 0xea98d2f6, Data2: 0x7f3c, Data3: 0x4af2, Data4: [8]byte{0xa5, 0x86, 0x72, 0x88, 0x98, 0x08, 0xef, 0xb1}}
	iidMusicDisplayProperties2 = windows.GUID{Data1: 0x00368462, Data2: 0x97d3, Data3: 0x44b9, Data4: [8]byte{0xb0, 0x0f, 0x00, 0x8a, 0xfc, 0xef, 0xaf, 0x18}}
	iidSMTCTimelineProperties  = windows.GUID{Data1: 0x5125316a, Data2: 0xc3a2, Data3: 0x475b, Data4: [8]byte{0x85, 0x07, 0x93, 0x53, 0x4d, 0xc8, 0x8f, 0x15}}
	iidButtonPressedHandler    = windows.GUID{Data1: 0x0557e996, Data2: 0x7b23, Data3: 0x5bae, Data4: [8]byte{0xaa, 0x81, 0xea, 0x0d, 0x67, 0x11, 0x43, 0xa4}}
	iidSeekRequestedHandler    = windows.GUID{Data1: 0x44e34f15, Data2: 0xbdc0, Data3: 0x50a7, Data4: [8]byte{0xac, 0xe4, 0x39, 0xe9, 0x1f, 0xb7, 0x53, 0xf1}}
)

const (
	smtcClass         = "Windows.Media.SystemMediaTransportControls"
	smtcTimelineClass = "Windows.Media.SystemMediaTransportControlsTimelineProperties"

	// ISystemMediaTransportControlsInterop (inherits IInspectable: slots 0..5).
	smtcInteropGetForWindow = 6

	// ISystemMediaTransportControls (inherits IInspectable: slots 0..5).
	smtcPutPlaybackStatus       = 7
	smtcGetDisplayUpdater       = 8
	smtcPutIsEnabled            = 11
	smtcPutIsPlayEnabled        = 13
	smtcPutIsStopEnabled        = 15
	smtcPutIsPauseEnabled       = 17
	smtcPutIsRecordEnabled      = 19
	smtcPutIsFastForwardEnabled = 21
	smtcPutIsRewindEnabled      = 23
	smtcPutIsPreviousEnabled    = 25
	smtcPutIsNextEnabled        = 27
	smtcPutIsChannelUpEnabled   = 29
	smtcPutIsChannelDownEnabled = 31
	smtcAddButtonPressed        = 32

	// ISystemMediaTransportControls2 (inherits IInspectable: slots 0..5).
	smtc2GetPlaybackRate          = 10
	smtc2PutPlaybackRate          = 11
	smtc2UpdateTimelineProperties = 12
	smtc2AddPositionChangeRequest = 13

	// ISystemMediaTransportControlsDisplayUpdater (inherits IInspectable).
	updaterPutType            = 7
	updaterGetMusicProperties = 12
	updaterClearAll           = 16
	updaterUpdate             = 17

	// IMusicDisplayProperties (inherits IInspectable).
	musicPutTitle  = 7
	musicPutArtist = 11

	// IMusicDisplayProperties2 (inherits IInspectable).
	music2PutAlbumTitle = 7

	// ISystemMediaTransportControlsTimelineProperties (inherits IInspectable).
	timelinePutStartTime   = 7
	timelinePutEndTime     = 9
	timelinePutMinSeekTime = 11
	timelinePutMaxSeekTime = 13
	timelinePutPosition    = 15

	// Event args interfaces (inherit IInspectable).
	buttonArgsGetButton = 6
	seekArgsGetPosition = 6

	// Windows.Media.MediaPlaybackStatus enum.
	mediaPlaybackStatusClosed   = 0
	mediaPlaybackStatusChanging = 1
	mediaPlaybackStatusStopped  = 2
	mediaPlaybackStatusPlaying  = 3
	mediaPlaybackStatusPaused   = 4

	// Windows.Media.MediaPlaybackType enum.
	mediaPlaybackTypeMusic = 1

	// Windows.Media.SystemMediaTransportControlsButton enum.
	smtcButtonPlay     = 0
	smtcButtonPause    = 1
	smtcButtonStop     = 2
	smtcButtonNext     = 6
	smtcButtonPrevious = 7

	// HRESULT values mapped to EffectUnsupported.
	hrNotImpl      = 0x80004001 // E_NOTIMPL
	hrNoInterface  = 0x80004002 // E_NOINTERFACE
	hrClassNotReg  = 0x80040154 // REGDB_E_CLASSNOTREG
	hrNotSupported = 0x80070032 // HRESULT_FROM_WIN32(ERROR_NOT_SUPPORTED)
	hrChangedMode  = 0x80010106 // RPC_E_CHANGED_MODE
	hrOutOfMemory  = 0x8007000e // E_OUTOFMEMORY

	// DispCallFunc constants.
	ccStdcall = 4
	vtI4      = 3
	vtR8      = 5

	// WinRT TimeSpan ticks per millisecond (100ns per tick).
	ticksPerMillisecond = 10_000
	maxTimelineMillis   = math.MaxInt64 / ticksPerMillisecond
)

type smtcCOM struct {
	vtable *[36]uintptr
}

func (obj *smtcCOM) call(slot int, args ...uintptr) uint32 {
	hr, _, _ := syscall.SyscallN(obj.vtable[slot], append([]uintptr{uintptr(unsafe.Pointer(obj))}, args...)...)
	return uint32(hr)
}

func (obj *smtcCOM) callInt64(slot int, value int64) uint32 {
	if unsafe.Sizeof(uintptr(0)) == 4 {
		return obj.call(slot, uintptr(uint32(value)), uintptr(uint32(value>>32)))
	}
	return obj.call(slot, uintptr(value))
}

func (obj *smtcCOM) read(slot int) *smtcCOM {
	var out *smtcCOM
	hr, _, _ := syscall.SyscallN(obj.vtable[slot], uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return nil
	}
	return out
}

func (obj *smtcCOM) query(iid *windows.GUID) *smtcCOM {
	var out *smtcCOM
	hr, _, _ := syscall.SyscallN(obj.vtable[0], uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return nil
	}
	return out
}

func (obj *smtcCOM) release() {
	if obj != nil {
		obj.call(2)
	}
}

func (obj *smtcCOM) putHString(slot int, value string) uint32 {
	if value == "" {
		return obj.call(slot, 0)
	}
	h := newHString(value)
	if h == 0 {
		return hrOutOfMemory
	}
	defer windowsDeleteString.Call(h)
	return obj.call(slot, h)
}

func (obj *smtcCOM) getForWindow(hwnd uintptr) (*smtcCOM, uint32) {
	var out *smtcCOM
	hr, _, _ := syscall.SyscallN(obj.vtable[smtcInteropGetForWindow], uintptr(unsafe.Pointer(obj)), hwnd,
		uintptr(unsafe.Pointer(&iidSMTC)), uintptr(unsafe.Pointer(&out)))
	return out, uint32(hr)
}

func smtcFactory(class string, iid *windows.GUID) (*smtcCOM, uint32) {
	name := newHString(class)
	if name == 0 {
		return nil, hrOutOfMemory
	}
	defer windowsDeleteString.Call(name)
	var out *smtcCOM
	hr, _, _ := roGetFactory.Call(name, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return nil, uint32(hr)
	}
	return out, uint32(hr)
}

func smtcActivate(class string, iid *windows.GUID) (*smtcCOM, uint32) {
	if smtcActivateInstance.Find() != nil {
		return nil, hrNotImpl
	}
	name := newHString(class)
	if name == 0 {
		return nil, hrOutOfMemory
	}
	defer windowsDeleteString.Call(name)
	var raw *smtcCOM
	hr, _, _ := smtcActivateInstance.Call(name, uintptr(unsafe.Pointer(&raw)))
	if int32(hr) < 0 || raw == nil {
		return nil, uint32(hr)
	}
	defer raw.release()
	out := raw.query(iid)
	if out == nil {
		return nil, hrNoInterface
	}
	return out, 0
}

// variantArg matches the Windows VARIANT / VARIANTARG binary layout on both
// 32-bit (16 bytes) and 64-bit (24 bytes) Windows.
type variantArg struct {
	vt         uint16
	wReserved1 uint16
	wReserved2 uint16
	wReserved3 uint16
	val        [2]uintptr
}

// putPlaybackRate calls ISystemMediaTransportControls2::put_PlaybackRate(double)
// through oleaut32 DispCallFunc so the floating-point argument uses the exact
// platform ABI (XMM1 on amd64, D0 on arm64, stack on 386) with zero CGo.
func putPlaybackRate(smtc2 *smtcCOM, rate float64) uint32 {
	if smtc2 == nil || dispCallFunc.Find() != nil {
		return hrNotImpl
	}
	var arg variantArg
	arg.vt = vtR8
	*(*float64)(unsafe.Pointer(&arg.val[0])) = rate
	vt := [1]uint16{vtR8}
	args := [1]*variantArg{&arg}
	var res variantArg
	oVft := uintptr(smtc2PutPlaybackRate) * unsafe.Sizeof(uintptr(0))
	hr, _, _ := dispCallFunc.Call(
		uintptr(unsafe.Pointer(smtc2)),
		oVft,
		ccStdcall,
		vtI4,
		1,
		uintptr(unsafe.Pointer(&vt[0])),
		uintptr(unsafe.Pointer(&args[0])),
		uintptr(unsafe.Pointer(&res)),
	)
	if int32(hr) < 0 {
		return uint32(hr)
	}
	return uint32(*(*int32)(unsafe.Pointer(&res.val[0])))
}

// smtcDelegate implements a WinRT agile TypedEventHandler<Sender, Args>.
// The vtable is static; each instance pins itself until its final COM Release.
type smtcDelegate struct {
	vtable *[4]uintptr
	refs   atomic.Uint32
	pin    runtime.Pinner
	iid    windows.GUID
	invoke func(*smtcCOM)
}

var smtcDelegates sync.Map

func (d *smtcDelegate) addRef() uintptr { return uintptr(d.refs.Add(1)) }

func (d *smtcDelegate) release() uintptr {
	refs := d.refs.Add(^uint32(0))
	if refs == 0 {
		smtcDelegates.Delete(d)
		d.pin.Unpin()
	}
	return uintptr(refs)
}

var smtcDelegateVTable = [4]uintptr{
	syscall.NewCallback(func(d *smtcDelegate, iid *windows.GUID, out **smtcDelegate) uintptr {
		*out = nil
		if *iid != d.iid && *iid != iidUnknown && *iid != iidAgile {
			return hrNoInterface
		}
		d.addRef()
		*out = d
		return 0
	}),
	syscall.NewCallback((*smtcDelegate).addRef),
	syscall.NewCallback((*smtcDelegate).release),
	syscall.NewCallback(func(d *smtcDelegate, _ *smtcCOM, args *smtcCOM) uintptr {
		if d.invoke != nil {
			d.invoke(args)
		}
		return 0
	}),
}

type smtcSubscription struct {
	source     *smtcCOM
	removeSlot int
	token      uint64
}

func (obj *smtcCOM) subscribe(addSlot int, iid windows.GUID, invoke func(*smtcCOM)) smtcSubscription {
	d := &smtcDelegate{vtable: &smtcDelegateVTable, iid: iid, invoke: invoke}
	d.refs.Store(1)
	d.pin.Pin(d)
	smtcDelegates.Store(d, struct{}{})
	defer d.release()
	var token uint64
	hr, _, _ := syscall.SyscallN(obj.vtable[addSlot], uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(&token)))
	if int32(hr) < 0 {
		return smtcSubscription{}
	}
	obj.call(1) // AddRef source while subscription is active
	return smtcSubscription{source: obj, removeSlot: addSlot + 1, token: token}
}

func (sub smtcSubscription) close() {
	if sub.source == nil {
		return
	}
	sub.source.callInt64(sub.removeSlot, int64(sub.token))
	sub.source.release()
}

func withWinRT(fn func() nativeui.EffectStatus) nativeui.EffectStatus {
	for _, proc := range []*windows.LazyProc{roInitialize, roUninitialize, roGetFactory, windowsCreateString, windowsDeleteString} {
		if proc.Find() != nil {
			return nativeui.EffectUnsupported
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := roInitialize.Call(0) // RO_INIT_SINGLETHREADED
	if int32(hr) >= 0 {
		defer roUninitialize.Call()
	} else if uint32(hr) != hrChangedMode {
		return smtcFailureStatus(uint32(hr))
	}
	return fn()
}

func smtcFailureStatus(hr uint32) nativeui.EffectStatus {
	switch hr {
	case hrNotImpl, hrNoInterface, hrClassNotReg, hrNotSupported:
		return nativeui.EffectUnsupported
	default:
		return nativeui.EffectFailed
	}
}

// MediaControlsAvailable reports whether Windows System Media Transport Controls
// WinRT interop can be activated on this machine without binding any window.
func MediaControlsAvailable() bool {
	for _, proc := range []*windows.LazyProc{roInitialize, roUninitialize, roGetFactory, windowsCreateString, windowsDeleteString} {
		if proc.Find() != nil {
			return false
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := roInitialize.Call(0)
	if int32(hr) >= 0 {
		defer roUninitialize.Call()
	} else if uint32(hr) != hrChangedMode {
		return false
	}
	interop, _ := smtcFactory(smtcClass, &iidSMTCInterop)
	if interop == nil {
		return false
	}
	interop.release()
	return true
}

type winrtMediaControlsBackend struct{}

type winrtMediaControlsSession struct {
	smtc      *smtcCOM
	smtc2     *smtcCOM
	buttonSub smtcSubscription
	seekSub   smtcSubscription
}

func (winrtMediaControlsBackend) Bind(hwnd uintptr, onButton func(mediacontrols.Action), onSeek func(int64)) (MediaControlsSession, nativeui.EffectStatus) {
	var session *winrtMediaControlsSession
	status := withWinRT(func() nativeui.EffectStatus {
		interop, hr := smtcFactory(smtcClass, &iidSMTCInterop)
		if interop == nil {
			return smtcFailureStatus(hr)
		}
		defer interop.release()
		smtc, hr := interop.getForWindow(hwnd)
		if int32(hr) < 0 || smtc == nil {
			return smtcFailureStatus(hr)
		}
		smtc2 := smtc.query(&iidSMTC2)
		buttonSub := smtc.subscribe(smtcAddButtonPressed, iidButtonPressedHandler, func(args *smtcCOM) {
			if args == nil || onButton == nil {
				return
			}
			var button int32
			if int32(args.call(buttonArgsGetButton, uintptr(unsafe.Pointer(&button)))) < 0 {
				return
			}
			if action, ok := smtcButtonToAction(button); ok {
				onButton(action)
			}
		})
		if buttonSub.source == nil {
			smtc2.release()
			smtc.release()
			return nativeui.EffectFailed
		}
		var seekSub smtcSubscription
		if smtc2 != nil {
			seekSub = smtc2.subscribe(smtc2AddPositionChangeRequest, iidSeekRequestedHandler, func(args *smtcCOM) {
				if args == nil || onSeek == nil {
					return
				}
				var ticks int64
				if int32(args.call(seekArgsGetPosition, uintptr(unsafe.Pointer(&ticks)))) < 0 {
					return
				}
				onSeek(ticks)
			})
		}
		session = &winrtMediaControlsSession{
			smtc:      smtc,
			smtc2:     smtc2,
			buttonSub: buttonSub,
			seekSub:   seekSub,
		}
		return ""
	})
	if status != "" {
		return nil, status
	}
	return session, ""
}

func (s *winrtMediaControlsSession) Apply(request mediacontrols.Request) nativeui.EffectStatus {
	if s == nil || s.smtc == nil {
		return nativeui.EffectFailed
	}
	return withWinRT(func() nativeui.EffectStatus {
		if int32(s.smtc.call(smtcPutIsEnabled, 1)) < 0 {
			return nativeui.EffectFailed
		}
		statusValue, ok := playbackStateToSMTC(request.State)
		if !ok {
			return nativeui.EffectFailed
		}
		if int32(s.smtc.call(smtcPutPlaybackStatus, statusValue)) < 0 {
			return nativeui.EffectFailed
		}
		has := func(action mediacontrols.Action) uintptr {
			if slices.Contains(request.AllowedActions, action) {
				return 1
			}
			return 0
		}
		for _, toggle := range []struct {
			slot    int
			enabled uintptr
		}{
			{smtcPutIsPlayEnabled, has(mediacontrols.ActionPlay)},
			{smtcPutIsPauseEnabled, has(mediacontrols.ActionPause)},
			{smtcPutIsStopEnabled, has(mediacontrols.ActionStop)},
			{smtcPutIsNextEnabled, has(mediacontrols.ActionNext)},
			{smtcPutIsPreviousEnabled, has(mediacontrols.ActionPrevious)},
			{smtcPutIsRecordEnabled, 0},
			{smtcPutIsFastForwardEnabled, 0},
			{smtcPutIsRewindEnabled, 0},
			{smtcPutIsChannelUpEnabled, 0},
			{smtcPutIsChannelDownEnabled, 0},
		} {
			if int32(s.smtc.call(toggle.slot, toggle.enabled)) < 0 {
				return nativeui.EffectFailed
			}
		}

		updater := s.smtc.read(smtcGetDisplayUpdater)
		if updater == nil {
			return nativeui.EffectFailed
		}
		defer updater.release()
		if int32(updater.call(updaterPutType, mediaPlaybackTypeMusic)) < 0 {
			return nativeui.EffectFailed
		}
		music := updater.read(updaterGetMusicProperties)
		if music == nil {
			return nativeui.EffectFailed
		}
		defer music.release()
		if int32(music.putHString(musicPutTitle, request.Title)) < 0 {
			return nativeui.EffectFailed
		}
		if int32(music.putHString(musicPutArtist, request.Artist)) < 0 {
			return nativeui.EffectFailed
		}
		if music2 := music.query(&iidMusicDisplayProperties2); music2 != nil {
			defer music2.release()
			if int32(music2.putHString(music2PutAlbumTitle, request.Album)) < 0 {
				return nativeui.EffectFailed
			}
		}
		if int32(updater.call(updaterUpdate)) < 0 {
			return nativeui.EffectFailed
		}

		if s.smtc2 != nil {
			if timeline, hr := smtcActivate(smtcTimelineClass, &iidSMTCTimelineProperties); int32(hr) >= 0 && timeline != nil {
				defer timeline.release()
				endTicks := millisToTicks(request.DurationMillis)
				posTicks := millisToTicks(request.PositionMillis)
				maxSeekTicks := int64(0)
				if request.DurationMillis > 0 && slices.Contains(request.AllowedActions, mediacontrols.ActionSeek) {
					maxSeekTicks = endTicks
				}
				_ = timeline.callInt64(timelinePutStartTime, 0)
				_ = timeline.callInt64(timelinePutEndTime, endTicks)
				_ = timeline.callInt64(timelinePutMinSeekTime, 0)
				_ = timeline.callInt64(timelinePutMaxSeekTime, maxSeekTicks)
				_ = timeline.callInt64(timelinePutPosition, posTicks)
				_ = s.smtc2.call(smtc2UpdateTimelineProperties, uintptr(unsafe.Pointer(timeline)))
			}
			if request.PlaybackRate > 0 {
				_ = putPlaybackRate(s.smtc2, request.PlaybackRate)
			}
		}
		return nativeui.EffectCompleted
	})
}

func (s *winrtMediaControlsSession) Clear() nativeui.EffectStatus {
	if s == nil || s.smtc == nil {
		return nativeui.EffectCompleted
	}
	return withWinRT(func() nativeui.EffectStatus {
		s.buttonSub.close()
		s.buttonSub = smtcSubscription{}
		s.seekSub.close()
		s.seekSub = smtcSubscription{}

		if updater := s.smtc.read(smtcGetDisplayUpdater); updater != nil {
			_ = updater.call(updaterClearAll)
			_ = updater.call(updaterUpdate)
			updater.release()
		}
		for _, slot := range []int{
			smtcPutIsPlayEnabled,
			smtcPutIsPauseEnabled,
			smtcPutIsStopEnabled,
			smtcPutIsNextEnabled,
			smtcPutIsPreviousEnabled,
			smtcPutIsRecordEnabled,
			smtcPutIsFastForwardEnabled,
			smtcPutIsRewindEnabled,
			smtcPutIsChannelUpEnabled,
			smtcPutIsChannelDownEnabled,
		} {
			_ = s.smtc.call(slot, 0)
		}
		_ = s.smtc.call(smtcPutPlaybackStatus, mediaPlaybackStatusClosed)
		_ = s.smtc.call(smtcPutIsEnabled, 0)

		s.smtc2.release()
		s.smtc2 = nil
		s.smtc.release()
		s.smtc = nil
		return nativeui.EffectCompleted
	})
}

func playbackStateToSMTC(state mediacontrols.PlaybackState) (uintptr, bool) {
	switch state {
	case mediacontrols.StatePlaying:
		return mediaPlaybackStatusPlaying, true
	case mediacontrols.StatePaused:
		return mediaPlaybackStatusPaused, true
	case mediacontrols.StateBuffering:
		return mediaPlaybackStatusChanging, true
	case mediacontrols.StateStopped:
		return mediaPlaybackStatusStopped, true
	default:
		return 0, false
	}
}

func smtcButtonToAction(button int32) (mediacontrols.Action, bool) {
	switch button {
	case smtcButtonPlay:
		return mediacontrols.ActionPlay, true
	case smtcButtonPause:
		return mediacontrols.ActionPause, true
	case smtcButtonStop:
		return mediacontrols.ActionStop, true
	case smtcButtonNext:
		return mediacontrols.ActionNext, true
	case smtcButtonPrevious:
		return mediacontrols.ActionPrevious, true
	default:
		return "", false
	}
}

func millisToTicks(millis int64) int64 {
	if millis <= 0 {
		return 0
	}
	if millis > maxTimelineMillis {
		return math.MaxInt64
	}
	return millis * ticksPerMillisecond
}
