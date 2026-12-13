package winhost

import (
	"math"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"testing"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

type fakeMediaControlsBackend struct {
	mu          sync.Mutex
	bindStatus  nativeui.EffectStatus
	applyStatus nativeui.EffectStatus
	clearStatus nativeui.EffectStatus
	boundHWNDs  []uintptr
	sessions    []*fakeMediaControlsSession
}

type fakeMediaControlsSession struct {
	mu       sync.Mutex
	hwnd     uintptr
	applied  []mediacontrols.Request
	clears   int
	onButton func(mediacontrols.Action)
	onSeek   func(int64)
	backend  *fakeMediaControlsBackend
}

func (b *fakeMediaControlsBackend) Bind(hwnd uintptr, onButton func(mediacontrols.Action), onSeek func(int64)) (MediaControlsSession, nativeui.EffectStatus) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.boundHWNDs = append(b.boundHWNDs, hwnd)
	if b.bindStatus != "" {
		return nil, b.bindStatus
	}
	s := &fakeMediaControlsSession{
		hwnd:     hwnd,
		onButton: onButton,
		onSeek:   onSeek,
		backend:  b,
	}
	b.sessions = append(b.sessions, s)
	return s, ""
}

func (s *fakeMediaControlsSession) Apply(request mediacontrols.Request) nativeui.EffectStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applied = append(s.applied, request)
	s.backend.mu.Lock()
	status := s.backend.applyStatus
	s.backend.mu.Unlock()
	if status != "" {
		return status
	}
	return nativeui.EffectCompleted
}

func (s *fakeMediaControlsSession) Clear() nativeui.EffectStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clears++
	s.backend.mu.Lock()
	status := s.backend.clearStatus
	s.backend.mu.Unlock()
	if status != "" {
		return status
	}
	return nativeui.EffectCompleted
}

func TestMediaControlsPublishFilterClampAndUpdate(t *testing.T) {
	backend := &fakeMediaControlsBackend{}
	var hwnd uintptr = 0x1001
	clockValue := int64(0)
	mc := NewMediaControls(MediaControlsOptions{
		WithOwner: func(fn func(uintptr)) { fn(hwnd) },
		Backend:   backend,
		NowNanos:  func() int64 { return clockValue },
	})

	var got []mediacontrols.ControlEvent
	mc.Observe(func(ev mediacontrols.ControlEvent) {
		got = append(got, ev)
	})

	// Missing HWND returns unsupported without binding.
	hwnd = 0
	if res := mc.Publish(mediacontrols.Request{
		Operation: mediacontrols.Publish, Title: "Track", State: mediacontrols.StatePaused,
	}, true); res.Status != nativeui.EffectUnsupported {
		t.Fatalf("missing HWND publish = %+v, want unsupported", res)
	}
	if len(backend.sessions) != 0 {
		t.Fatal("backend bound on missing HWND")
	}

	// Valid publish returns publication ID and binds session.
	hwnd = 0x1001
	playing := mediacontrols.Request{
		Operation:      mediacontrols.Publish,
		Title:          "Track One",
		Artist:         "Artist",
		Album:          "Album",
		State:          mediacontrols.StatePlaying,
		PositionMillis: 1000,
		DurationMillis: 60000,
		PlaybackRate:   1.25,
		AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionNext, mediacontrols.ActionSeek},
	}
	res := mc.Publish(playing, true)
	if res.Status != nativeui.EffectCompleted || res.MediaControlsID == "" {
		t.Fatalf("publish = %+v, want completed with MediaControlsID", res)
	}
	pubID := res.MediaControlsID
	session := backend.sessions[0]

	// Allowed button fires; disallowed buttons are dropped.
	session.onButton(mediacontrols.ActionPlay)     // disallowed
	session.onButton(mediacontrols.ActionStop)     // disallowed
	session.onButton(mediacontrols.ActionPrevious) // disallowed
	session.onButton(mediacontrols.ActionPause)    // allowed
	session.onButton(mediacontrols.ActionNext)     // allowed (duplicate clock value -> strictly monotonic!)
	session.onButton(mediacontrols.ActionNext)     // allowed (consecutive identical command)

	// Seek validation: negative dropped, in-range preserved, beyond duration clamped.
	session.onSeek(-10_000)         // negative -> dropped
	session.onSeek(15_000 * 10_000) // 15000 ms -> preserved
	session.onSeek(99_999 * 10_000) // > 60000 ms -> clamped to 60000 ms

	if len(got) != 5 {
		t.Fatalf("got %d events (%+v), want 5", len(got), got)
	}
	if got[0].Command != mediacontrols.ActionPause ||
		got[1].Command != mediacontrols.ActionNext ||
		got[2].Command != mediacontrols.ActionNext ||
		got[3].Command != mediacontrols.ActionSeek || got[3].SeekPositionMillis != 15000 ||
		got[4].Command != mediacontrols.ActionSeek || got[4].SeekPositionMillis != 60000 {
		t.Fatalf("unexpected events: %+v", got)
	}
	for i, ev := range got {
		if err := playing.Accept(ev); err != nil {
			t.Fatalf("event %d rejected by Accept: %v", i, err)
		}
		if ev.TimestampNanos <= 0 || (i > 0 && ev.TimestampNanos <= got[i-1].TimestampNanos) {
			t.Fatalf("timestamps not strictly positive monotonic: %+v", got)
		}
	}

	// Live Update changes allowed actions and updates without returning MediaControlsID.
	paused := playing
	paused.State = mediacontrols.StatePaused
	paused.PlaybackRate = 0
	paused.AllowedActions = []mediacontrols.Action{mediacontrols.ActionPlay}
	upd := mc.Update(pubID, paused)
	if upd.Status != nativeui.EffectCompleted || upd.MediaControlsID != "" {
		t.Fatalf("update = %+v, want completed without MediaControlsID", upd)
	}
	// Wrong publication ID is cancelled.
	if bad := mc.Update("wrong-id", paused); bad.Status != nativeui.EffectCancelled {
		t.Fatalf("wrong publication update = %+v, want cancelled", bad)
	}
	// Pause and Seek are now disallowed; Play is allowed.
	got = nil
	session.onButton(mediacontrols.ActionPause)
	session.onSeek(10_000 * 10_000)
	session.onButton(mediacontrols.ActionPlay)
	if len(got) != 1 || got[0].Command != mediacontrols.ActionPlay {
		t.Fatalf("post-update events = %+v, want [play]", got)
	}

	// Clearing via Update clears the session and invalidates the publication ID.
	if clr := mc.Update(pubID, mediacontrols.Request{Operation: mediacontrols.Clear}); clr.Status != nativeui.EffectCompleted {
		t.Fatalf("update clear = %+v", clr)
	}
	if session.clears != 1 {
		t.Fatalf("clears = %d, want 1", session.clears)
	}
	if after := mc.Update(pubID, paused); after.Status != nativeui.EffectCancelled {
		t.Fatalf("update after clear = %+v, want cancelled", after)
	}
	// Late callback from cleared session is ignored.
	got = nil
	session.onButton(mediacontrols.ActionPlay)
	if len(got) != 0 {
		t.Fatalf("cleared session delivered event: %+v", got)
	}
}

func TestMediaControlsUnsupportedFailureAndCloseCleanup(t *testing.T) {
	backend := &fakeMediaControlsBackend{bindStatus: nativeui.EffectUnsupported}
	mc := NewMediaControls(MediaControlsOptions{
		WithOwner: func(fn func(uintptr)) { fn(0x2001) },
		Backend:   backend,
	})
	req := mediacontrols.Request{
		Operation: mediacontrols.Publish, Title: "Song", State: mediacontrols.StatePaused,
		AllowedActions: []mediacontrols.Action{mediacontrols.ActionPlay},
	}
	if res := mc.Publish(req, true); res.Status != nativeui.EffectUnsupported {
		t.Fatalf("unsupported bind = %+v", res)
	}

	// Apply failure clears and releases session.
	backend.bindStatus = ""
	backend.applyStatus = nativeui.EffectFailed
	if res := mc.Publish(req, true); res.Status != nativeui.EffectFailed {
		t.Fatalf("failed apply = %+v", res)
	}
	if len(backend.sessions) != 1 || backend.sessions[0].clears != 1 {
		t.Fatalf("failed apply did not clear session: %+v", backend.sessions)
	}

	// Publish with StateStopped does not expose MediaControlsID.
	backend.applyStatus = ""
	stopped := mediacontrols.Request{Operation: mediacontrols.Publish, Title: "Song", State: mediacontrols.StateStopped}
	if res := mc.Publish(stopped, true); res.Status != nativeui.EffectCompleted || res.MediaControlsID != "" {
		t.Fatalf("stopped publish = %+v, want completed without MediaControlsID", res)
	}

	// Close clears active session even if WithOwner now reports 0 (RunOnThread used).
	var hwnd uintptr = 0x2002
	closeBackend := &fakeMediaControlsBackend{}
	closable := NewMediaControls(MediaControlsOptions{
		WithOwner:   func(fn func(uintptr)) { fn(hwnd) },
		RunOnThread: func(fn func()) { fn() },
		Backend:     closeBackend,
	})
	if res := closable.Publish(req, true); res.Status != nativeui.EffectCompleted {
		t.Fatalf("publish before close = %+v", res)
	}
	hwnd = 0 // simulate window closing
	closable.Close()
	closable.Close() // idempotent
	if len(closeBackend.sessions) != 1 || closeBackend.sessions[0].clears != 1 {
		t.Fatalf("Close did not clear session once: %+v", closeBackend.sessions)
	}
	if res := closable.Publish(req, true); res.Status != nativeui.EffectCancelled {
		t.Fatalf("Publish after Close = %+v, want cancelled", res)
	}
}

func TestMediaControlsRealWinRTSmoke(t *testing.T) {
	if !MediaControlsAvailable() {
		t.Skip("Windows SMTC WinRT interop unavailable on this machine")
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	user32 := windows.NewLazySystemDLL("user32.dll")
	createWindowEx := user32.NewProc("CreateWindowExW")
	destroyWindow := user32.NewProc("DestroyWindow")

	className, err := windows.UTF16PtrFromString("STATIC")
	if err != nil {
		t.Fatal(err)
	}
	title, err := windows.UTF16PtrFromString("gofastr-smtc-smoke")
	if err != nil {
		t.Fatal(err)
	}
	hwnd, _, callErr := createWindowEx.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		0, // hidden top-level window
		0, 0, 1, 1,
		0, 0, 0, 0,
	)
	if hwnd == 0 {
		t.Fatalf("CreateWindowExW failed: %v", callErr)
	}
	defer destroyWindow.Call(hwnd)

	countDelegates := func() int {
		n := 0
		smtcDelegates.Range(func(_, _ any) bool {
			n++
			return true
		})
		return n
	}
	beforeDelegates := countDelegates()

	mc := NewMediaControls(MediaControlsOptions{
		WithOwner:   func(fn func(uintptr)) { fn(hwnd) },
		RunOnThread: func(fn func()) { fn() },
	})
	defer mc.Close()

	playing := mediacontrols.Request{
		Operation:      mediacontrols.Publish,
		Title:          "Smoke Track",
		Artist:         "Smoke Artist",
		Album:          "Smoke Album",
		State:          mediacontrols.StatePlaying,
		PositionMillis: 5000,
		DurationMillis: 120000,
		PlaybackRate:   1.5,
		AllowedActions: []mediacontrols.Action{
			mediacontrols.ActionPause,
			mediacontrols.ActionStop,
			mediacontrols.ActionNext,
			mediacontrols.ActionPrevious,
			mediacontrols.ActionSeek,
		},
	}
	res := mc.Publish(playing, true)
	if res.Status != nativeui.EffectCompleted || res.MediaControlsID == "" {
		t.Fatalf("real WinRT Publish = %+v", res)
	}

	// Verify real SMTC COM properties and ISystemMediaTransportControls2::put_PlaybackRate across the ABI.
	if session, ok := mc.session.(*winrtMediaControlsSession); ok && session.smtc != nil {
		var enabled byte
		if hr := session.smtc.call(smtcPutIsEnabled-1, uintptr(unsafe.Pointer(&enabled))); int32(hr) < 0 || enabled == 0 {
			t.Fatalf("get_IsEnabled hr=0x%x enabled=%d, want 1", hr, enabled)
		}
		var status int32
		if hr := session.smtc.call(smtcPutPlaybackStatus-1, uintptr(unsafe.Pointer(&status))); int32(hr) < 0 || status != mediaPlaybackStatusPlaying {
			t.Fatalf("get_PlaybackStatus hr=0x%x status=%d, want %d", hr, status, mediaPlaybackStatusPlaying)
		}
		var pauseEnabled, playEnabled byte
		if hr := session.smtc.call(smtcPutIsPauseEnabled-1, uintptr(unsafe.Pointer(&pauseEnabled))); int32(hr) < 0 || pauseEnabled == 0 {
			t.Fatalf("get_IsPauseEnabled hr=0x%x enabled=%d, want 1", hr, pauseEnabled)
		}
		if hr := session.smtc.call(smtcPutIsPlayEnabled-1, uintptr(unsafe.Pointer(&playEnabled))); int32(hr) < 0 || playEnabled != 0 {
			t.Fatalf("get_IsPlayEnabled hr=0x%x enabled=%d, want 0", hr, playEnabled)
		}
		if session.smtc2 != nil {
			var rate float64
			if hr := session.smtc2.call(smtc2GetPlaybackRate, uintptr(unsafe.Pointer(&rate))); int32(hr) < 0 || math.Abs(rate-1.5) > 0.001 {
				t.Fatalf("get_PlaybackRate hr=0x%x rate=%v, want 1.5", hr, rate)
			}
		}
	}

	// Update to paused, then buffering, then clear.
	paused := playing
	paused.State = mediacontrols.StatePaused
	paused.PlaybackRate = 0
	paused.AllowedActions = []mediacontrols.Action{mediacontrols.ActionPlay}
	if res := mc.Update(res.MediaControlsID, paused); res.Status != nativeui.EffectCompleted {
		t.Fatalf("real WinRT Update(paused) = %+v", res)
	}
	if res := mc.Clear(); res.Status != nativeui.EffectCompleted {
		t.Fatalf("real WinRT Clear = %+v", res)
	}
	if mc.session != nil {
		t.Fatal("session was not released on Clear")
	}
	// Verify all COM event handler delegates were cleanly released and unpinned.
	if afterDelegates := countDelegates(); afterDelegates != beforeDelegates {
		t.Fatalf("leaked SMTC delegates: before=%d after=%d", beforeDelegates, afterDelegates)
	}

	// Verify helper conversions.
	if !slices.Equal(
		[]mediacontrols.Action{mediacontrols.ActionPlay, mediacontrols.ActionPause, mediacontrols.ActionStop, mediacontrols.ActionNext, mediacontrols.ActionPrevious},
		func() []mediacontrols.Action {
			var out []mediacontrols.Action
			for _, code := range []int32{smtcButtonPlay, smtcButtonPause, smtcButtonStop, smtcButtonNext, smtcButtonPrevious} {
				a, ok := smtcButtonToAction(code)
				if !ok {
					t.Fatalf("missing mapping for button %d", code)
				}
				out = append(out, a)
			}
			return out
		}(),
	) {
		t.Fatal("button mappings mismatch")
	}
	if _, ok := smtcButtonToAction(99); ok {
		t.Fatal("unexpected mapping for unknown button")
	}
	_ = syscall.Errno(0)
}
