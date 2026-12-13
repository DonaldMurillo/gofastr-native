package winhost

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// MediaControlsSession represents one active OS SMTC binding for an HWND.
type MediaControlsSession interface {
	Apply(request mediacontrols.Request) nativeui.EffectStatus
	Clear() nativeui.EffectStatus
}

// MediaControlsBackend binds OS media controls to a top-level window HWND.
type MediaControlsBackend interface {
	Bind(hwnd uintptr, onButton func(mediacontrols.Action), onSeek func(ticks100ns int64)) (MediaControlsSession, nativeui.EffectStatus)
}

// MediaControlsOptions configures a window-owned MediaControls host.
type MediaControlsOptions struct {
	// WithOwner runs fn on the owning window's thread with the top-level HWND,
	// or 0 if the window is unavailable.
	WithOwner func(fn func(hwnd uintptr))
	// RunOnThread runs fn on the owning window's thread (including during close
	// or teardown when WithOwner may report 0). When nil, WithOwner is used.
	RunOnThread func(fn func())
	// Backend overrides the WinRT SMTC backend for deterministic tests.
	Backend MediaControlsBackend
	// NowNanos overrides the monotonic nanosecond timestamp clock for tests.
	NowNanos func() int64
}

var mediaClockStart = time.Now()

func monotonicMediaNanos() int64 {
	if ns := time.Since(mediaClockStart).Nanoseconds(); ns > 0 {
		return ns
	}
	return 1
}

// MediaControls owns one top-level window's Windows System Media Transport
// Controls session, validating published requests, filtering remote transport
// callbacks to AllowedActions, clamping seek targets, and releasing all COM
// handles on Clear or Close.
type MediaControls struct {
	withOwner   func(func(uintptr))
	runOnThread func(func())
	backend     MediaControlsBackend
	nowNanos    func() int64

	// opMu serializes OS session mutations on the window thread.
	opMu sync.Mutex
	// session and hwnd are owned under opMu.
	session MediaControlsSession
	hwnd    uintptr

	// mu protects callback-visible state; never held across COM calls or observer dispatch.
	mu                 sync.Mutex
	closed             bool
	active             bool
	bindID             string
	publicationID      string
	allowed            map[mediacontrols.Action]bool
	durationMillis     int64
	observer           func(mediacontrols.ControlEvent)
	lastTimestampNanos int64
}

// NewMediaControls creates a window-owned SMTC host.
func NewMediaControls(options MediaControlsOptions) *MediaControls {
	withOwner := options.WithOwner
	if withOwner == nil {
		withOwner = func(fn func(uintptr)) { fn(0) }
	}
	runOnThread := options.RunOnThread
	if runOnThread == nil {
		runOnThread = func(fn func()) { withOwner(func(uintptr) { fn() }) }
	}
	backend := options.Backend
	if backend == nil {
		backend = winrtMediaControlsBackend{}
	}
	nowNanos := options.NowNanos
	if nowNanos == nil {
		nowNanos = monotonicMediaNanos
	}
	return &MediaControls{
		withOwner:   withOwner,
		runOnThread: runOnThread,
		backend:     backend,
		nowNanos:    nowNanos,
	}
}

// Publish publishes or updates Now Playing metadata and playback state for the
// owning window. When reportPublication is true and state is not stopped, the
// completed outcome includes an opaque MediaControlsID for live updates.
func (m *MediaControls) Publish(request mediacontrols.Request, reportPublication bool) nativeui.ServiceResult {
	if err := request.Validate(); err != nil || request.Operation != mediacontrols.Publish {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The media controls request is invalid."}
	}
	var outcome nativeui.ServiceResult
	m.withOwner(func(hwnd uintptr) {
		outcome = m.publishOnThread(hwnd, request, reportPublication, "")
	})
	if outcome.Status == "" {
		return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "The app window is unavailable for media controls."}
	}
	return outcome
}

// Update applies a live update or clear to an active publication ID.
func (m *MediaControls) Update(publication string, request mediacontrols.Request) nativeui.ServiceResult {
	if err := request.Validate(); err != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The media controls request is invalid."}
	}
	if publication == "" {
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "This media controls publication has ended."}
	}
	var outcome nativeui.ServiceResult
	m.runOnThread(func() {
		m.opMu.Lock()
		defer m.opMu.Unlock()
		m.mu.Lock()
		valid := !m.closed && m.publicationID == publication
		hwnd := m.hwnd
		m.mu.Unlock()
		if !valid {
			outcome = nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "This media controls publication has ended."}
			return
		}
		if request.Operation == mediacontrols.Clear {
			outcome = m.clearLocked()
			return
		}
		outcome = m.publishLocked(hwnd, request, false, publication)
	})
	if outcome.Status == "" {
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "This media controls publication has ended."}
	}
	return outcome
}

// Clear clears active Now Playing metadata, disables transport controls, and
// releases the OS SMTC binding.
func (m *MediaControls) Clear() nativeui.ServiceResult {
	var outcome nativeui.ServiceResult
	m.runOnThread(func() {
		m.opMu.Lock()
		defer m.opMu.Unlock()
		outcome = m.clearLocked()
	})
	if outcome.Status == "" {
		return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Media controls cleared."}
	}
	return outcome
}

// Observe sets or clears the callback that receives validated remote transport
// commands from OS media controls. Passing nil stops forwarding.
func (m *MediaControls) Observe(handler func(mediacontrols.ControlEvent)) {
	m.mu.Lock()
	if m.closed {
		m.observer = nil
	} else {
		m.observer = handler
	}
	m.mu.Unlock()
}

// Close stops remote command forwarding, clears any active SMTC session, and
// releases all OS handles. It is safe to call more than once.
func (m *MediaControls) Close() {
	m.mu.Lock()
	m.closed = true
	m.observer = nil
	m.mu.Unlock()
	m.runOnThread(func() {
		m.opMu.Lock()
		defer m.opMu.Unlock()
		_ = m.clearLocked()
	})
}

func (m *MediaControls) publishOnThread(hwnd uintptr, request mediacontrols.Request, reportPublication bool, keepPublication string) nativeui.ServiceResult {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	return m.publishLocked(hwnd, request, reportPublication, keepPublication)
}

func (m *MediaControls) publishLocked(hwnd uintptr, request mediacontrols.Request, reportPublication bool, keepPublication string) nativeui.ServiceResult {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "The window is closing."}
	}
	if hwnd == 0 {
		return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "The app window is unavailable for media controls."}
	}

	// If the top-level window handle changed, release the old SMTC binding first.
	if m.session != nil && m.hwnd != hwnd {
		_ = m.clearLocked()
	}

	bindID := ""
	if m.session == nil {
		newBindID := newMediaControlsToken()
		session, status := m.backend.Bind(
			hwnd,
			func(action mediacontrols.Action) { m.emitButton(newBindID, action) },
			func(ticks int64) { m.emitSeek(newBindID, ticks) },
		)
		if status != "" || session == nil {
			if status == nativeui.EffectUnsupported {
				return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Windows media controls are unavailable in this environment."}
			}
			return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not initialize Windows media controls."}
		}
		m.session = session
		m.hwnd = hwnd
		bindID = newBindID
	} else {
		m.mu.Lock()
		bindID = m.bindID
		m.mu.Unlock()
	}

	if status := m.session.Apply(request); status != nativeui.EffectCompleted {
		_ = m.clearLocked()
		if status == nativeui.EffectUnsupported {
			return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Windows media controls are unavailable in this environment."}
		}
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not update Windows media controls."}
	}

	allowed := make(map[mediacontrols.Action]bool, len(request.AllowedActions))
	for _, action := range request.AllowedActions {
		allowed[action] = true
	}

	pubID := ""
	if request.State != mediacontrols.StateStopped {
		if keepPublication != "" {
			pubID = keepPublication
		} else if reportPublication {
			pubID = newMediaControlsToken()
		}
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = m.clearLocked()
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "The window is closing."}
	}
	m.active = true
	m.bindID = bindID
	m.publicationID = pubID
	m.allowed = allowed
	m.durationMillis = request.DurationMillis
	m.mu.Unlock()

	outcome := nativeui.ServiceResult{
		Status:  nativeui.EffectCompleted,
		Message: "Now Playing updated.",
	}
	if reportPublication && pubID != "" {
		outcome.MediaControlsID = pubID
	}
	return outcome
}

func (m *MediaControls) clearLocked() nativeui.ServiceResult {
	m.mu.Lock()
	m.active = false
	m.bindID = ""
	m.publicationID = ""
	m.allowed = nil
	m.durationMillis = 0
	m.mu.Unlock()

	session := m.session
	m.session = nil
	m.hwnd = 0
	if session != nil {
		status := session.Clear()
		if status != nativeui.EffectCompleted {
			return nativeui.ServiceResult{Status: status, Message: "Could not clear Windows media controls."}
		}
	}
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Media controls cleared."}
}

func (m *MediaControls) emitButton(bindID string, action mediacontrols.Action) {
	if !mediacontrols.ValidAction(action) || action == mediacontrols.ActionSeek {
		return
	}
	m.mu.Lock()
	if m.closed || !m.active || m.bindID != bindID || m.observer == nil || !m.allowed[action] {
		m.mu.Unlock()
		return
	}
	ts := m.nextTimestampLocked()
	observer := m.observer
	m.mu.Unlock()
	observer(mediacontrols.ControlEvent{
		Command:        action,
		TimestampNanos: ts,
	})
}

func (m *MediaControls) emitSeek(bindID string, ticks100ns int64) {
	if ticks100ns < 0 {
		return
	}
	posMillis := ticks100ns / ticksPerMillisecond
	m.mu.Lock()
	if m.closed || !m.active || m.bindID != bindID || m.observer == nil || !m.allowed[mediacontrols.ActionSeek] {
		m.mu.Unlock()
		return
	}
	if m.durationMillis > 0 && posMillis > m.durationMillis {
		posMillis = m.durationMillis
	}
	ts := m.nextTimestampLocked()
	observer := m.observer
	m.mu.Unlock()
	observer(mediacontrols.ControlEvent{
		Command:            mediacontrols.ActionSeek,
		SeekPositionMillis: posMillis,
		TimestampNanos:     ts,
	})
}

func (m *MediaControls) nextTimestampLocked() int64 {
	now := m.nowNanos()
	if now <= m.lastTimestampNanos {
		now = m.lastTimestampNanos + 1
	}
	if now <= 0 {
		now = 1
	}
	m.lastTimestampNanos = now
	return now
}

func newMediaControlsToken() string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}
