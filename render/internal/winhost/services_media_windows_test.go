//gofastr:test-reads examples/gallery/gallery/testdata/ocr.png

package winhost

import (
	"bytes"
	"context"
	"errors"
	"image/color"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/internal/fixtures"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

func TestWindowsOCR(t *testing.T) {
	if !OCRAvailable() {
		t.Skip("Windows OCR or an installed profile language is unavailable")
	}
	data, err := os.ReadFile("../../../examples/gallery/gallery/testdata/ocr.png")
	mustErr(t, err)
	source := ocr.Request{Operation: ocr.Recognize, Image: files.Document{Name: "sample.png", MediaType: "image/png", Data: data}}
	result, err := RecognizeText(t.Context(), source)
	mustErr(t, err)
	t.Logf("recognized %q", result.Text)
	mustErrIf(t, !strings.EqualFold(strings.TrimSpace(result.Text), "SAMPLE TEXT"), "unexpected sample text %q", result.Text)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if result, err := RecognizeText(ctx, source); !errors.Is(err, context.Canceled) || result.Text != "" {
		t.Fatalf("cancelled recognition returned %+v, %v", result, err)
	}
}

func TestWindowsPDFDecoder(t *testing.T) {
	doc := &files.Document{Name: "sample.pdf", MediaType: "application/pdf", Data: fixtures.TwoPagePDF(1536, 768)}
	// Exercise the installed PDF engine, including cold startup. The preview's
	// per-page deadline is independent of this multi-document test.
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	for index, want := range []color.RGBA{{R: 255, A: 255}, {B: 255, A: 255}} {
		bitmap, count, err := DecodePDF(ctx, doc, uint32(index))
		if errors.Is(err, ErrPDFUnavailable) {
			t.Skip(err)
		}
		mustErrIf(t, err != nil || count != 2, "page %d of %d: %v", index, count, err)
		if size := bitmap.Bounds().Size(); size.X < 1 || size.X > PDFMaxPixelEdge || size.X != 2*size.Y {
			t.Fatalf("page %d dimensions = %v", index, size)
		}
		size := bitmap.Bounds().Size()
		t.Logf("page %d decoded at %v", index+1, size)
		if got := color.RGBAModel.Convert(bitmap.At(size.X/2, size.Y/2)); got != want {
			t.Fatalf("page %d center = %v, want %v", index, got, want)
		}
	}
	if _, _, err := DecodePDF(ctx, doc, 2); err == nil {
		t.Error("accepted a nonexistent page")
	}
	for name, data := range map[string][]byte{
		"not PDF":   []byte("not a PDF"),
		"corrupt":   []byte("%PDF-1.4\ninvalid objects\n%%EOF\n"),
		"oversize":  append([]byte("%PDF-"), make([]byte, files.MaxBytes)...),
		"huge page": fixtures.TwoPagePDF(20000, 100),
	} {
		doc.Data = data
		if _, _, err := DecodePDF(ctx, doc, 0); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	if err := ctx.Err(); err != nil {
		t.Fatalf("decoder checks did not finish: %v", err)
	}
	doc.Data = fixtures.TwoPagePDF(300, 300)
	cancel()
	if _, _, err := DecodePDF(ctx, doc, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled decode = %v", err)
	}
}

func TestWindowsPrintDialogLayout(t *testing.T) {
	const count = 4
	if _, status := chooseWindowsPrinter(0, count); status != nativeui.EffectUnsupported {
		t.Errorf("chooser without a window reported %s", status)
	}
	wantSize := uintptr(84)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		wantSize = 136
	}
	if got := unsafe.Sizeof(printDialog{}); got != wantSize {
		t.Errorf("PRINTDLGEXW layout is %d bytes, want %d", got, wantSize)
	}
}

func TestWindowsPDFPrinterWithControlledChooser(t *testing.T) {
	if !PrintAvailable() {
		t.Skip("Windows PDF or print API unavailable")
	}
	valid := fixtures.TwoPagePDF(500, 250)
	for _, example := range []struct {
		name    string
		data    []byte
		choice  nativeui.EffectStatus
		spool   error
		outcome nativeui.EffectStatus
	}{
		{"wrong signature", []byte("not a PDF"), "", nil, nativeui.EffectFailed},
		{"unparseable PDF", []byte("%PDF-1.4\ninvalid objects\n%%EOF\n"), "", nil, nativeui.EffectFailed},
		{"oversized page", fixtures.TwoPagePDF(20000, 300), "", nil, nativeui.EffectFailed},
		{"cancel chooser", valid, nativeui.EffectCancelled, nil, nativeui.EffectCancelled},
		{"unavailable chooser", valid, nativeui.EffectUnsupported, nil, nativeui.EffectUnsupported},
		{"cancel submission", valid, nativeui.EffectCompleted, gdiPrintError(0, windows.ERROR_PRINT_CANCELLED), nativeui.EffectCancelled},
		{"submission failed", valid, nativeui.EffectCompleted, gdiPrintError(0, windows.ERROR_ACCESS_DENIED), nativeui.EffectFailed},
		{"submission confirmed", valid, nativeui.EffectCompleted, gdiPrintError(1, nil), nativeui.EffectCompleted},
	} {
		t.Run(example.name, func(t *testing.T) {
			var queue []func() func()
			var workers sync.WaitGroup
			run := func(work func() func()) { queue = append(queue, work) }
			chooseCalls, submitCalls := 0, 0
			printer := PDFPrinter(t.Context(), run, &workers, func(count uint32) (SubmitPDF, nativeui.EffectStatus) {
				chooseCalls++
				mustErrIf(t, count != 2 || example.choice == "", "unexpected chooser for %d pages", count)
				if example.choice != nativeui.EffectCompleted {
					return nil, example.choice
				}
				return func(_ context.Context, file *files.Document) error {
					submitCalls++
					mustErrLogIf(t, !bytes.Equal(file.Data, valid), "selected printer received different PDF bytes")
					return example.spool
				}, example.choice
			})
			request := nativeui.PrintRequest{PDF: files.Document{Name: "fixture.pdf", MediaType: "application/pdf", Data: example.data}}
			var status nativeui.EffectStatus
			printer(request, func(outcome nativeui.EffectStatus) {
				mustErrIf(t, status != "", "print settled twice")
				status = outcome
			})
			mustErrIf(t, len(queue) != 1 || chooseCalls != 0 || submitCalls != 0 || status != "", "chooser or submission ran before the PDF worker")
			prepared := queue[0]()
			mustErrIf(t, chooseCalls != 0 || status != "", "preparation worker opened the chooser or settled the task")
			prepared()
			mustErrIf(t, (chooseCalls == 1) != (example.choice != "") || submitCalls != 0, "selection did not follow PDF validation")
			if example.choice == nativeui.EffectCompleted {
				mustErrIf(t, len(queue) != 2 || status != "", "chooser confirmation was treated as a submission")
				queue[1]()()
			} else if len(queue) != 1 {
				t.Fatal("a submission ran without the Print choice")
			}
			mustErrIf(t, status != example.outcome || (submitCalls == 1) != (example.choice == nativeui.EffectCompleted),
				"got %s with %d submission calls, want %s", status, submitCalls, example.outcome)
		})
	}
}

func TestServicesRequireValidURLAndWindowOwner(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer setExecutionState(esContinuous)
	owners := 0
	var hwnd uintptr
	services := Services(func(run func(uintptr)) {
		owners++
		run(hwnd)
	}, func(run func()) { run() })
	mustErrIf(t, services.OpenURL("file:///example") || owners != 0, "the invalid URL reached the window thread")
	mustErrIf(t, services.OpenURL("https://example.org/") || services.WriteClipboard("text") || owners != 2, "unexpected result with no HWND, used the window thread %d times", owners)
	if read := services.ReadClipboard(); read.Status != nativeui.EffectUnsupported || read.Clipboard != nil || owners != 3 {
		t.Fatalf("unexpected read with no HWND: %+v, used the window thread %d times", read, owners)
	}
	mustErrIf(t, services.KeepAwake == nil || services.ReadDeviceInfo == nil || services.ReadDeviceBattery == nil || services.ReadDeviceLocale == nil,
		"missing keep-awake or device-info handlers in Services")
	mustErrIf(t, services.KeepAwake(true) || owners != 4, "KeepAwake(true) succeeded with no HWND, owners=%d", owners)
	hwnd = 1
	mustErrIf(t, !services.KeepAwake(true) || !services.KeepAwake(false) || owners != 6, "KeepAwake enable/release failed with live HWND, owners=%d", owners)
	for _, tc := range []struct {
		op   deviceinfo.Operation
		read func() nativeui.ServiceResult
	}{
		{deviceinfo.ReadInfo, services.ReadDeviceInfo},
		{deviceinfo.ReadBattery, services.ReadDeviceBattery},
		{deviceinfo.ReadLocale, services.ReadDeviceLocale},
	} {
		got := tc.read()
		if got.Status != nativeui.EffectCompleted || got.DeviceInfo == nil {
			t.Fatalf("%s snapshot failed: %+v", tc.op, got)
		}
		if err := (deviceinfo.Request{Operation: tc.op}).Accept(*got.DeviceInfo); err != nil {
			t.Fatalf("%s snapshot invalid: %v", tc.op, err)
		}
	}
}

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
	s := &fakeMediaControlsSession{hwnd: hwnd, onButton: onButton, onSeek: onSeek, backend: b}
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
	mc := NewMediaControls(MediaControlsOptions{WithOwner: func(fn func(uintptr)) { fn(hwnd) }, Backend: backend, NowNanos: func() int64 { return clockValue }})
	var got []mediacontrols.ControlEvent
	mc.Observe(func(ev mediacontrols.ControlEvent) { got = append(got, ev) })
	hwnd = 0
	if res := mc.Publish(mediacontrols.Request{
		Operation: mediacontrols.Publish, Title: "Track", State: mediacontrols.StatePaused,
	}, true); res.Status != nativeui.EffectUnsupported {
		t.Fatalf("missing HWND publish = %+v, want unsupported", res)
	}
	mustErrIf(t, len(backend.sessions) != 0, "backend bound on missing HWND")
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
	mustErrIf(t, res.Status != nativeui.EffectCompleted || res.MediaControlsID == "", "publish = %+v, want completed with MediaControlsID", res)
	pubID := res.MediaControlsID
	session := backend.sessions[0]
	session.onButton(mediacontrols.ActionPlay)
	session.onButton(mediacontrols.ActionStop)
	session.onButton(mediacontrols.ActionPrevious)
	session.onButton(mediacontrols.ActionPause)
	session.onButton(mediacontrols.ActionNext)
	session.onButton(mediacontrols.ActionNext)
	session.onSeek(-10_000)
	session.onSeek(15_000 * 10_000)
	session.onSeek(99_999 * 10_000)
	mustErrIf(t, len(got) != 5, "got %d events (%+v), want 5", len(got), got)
	mustErrIf(t, got[0].Command != mediacontrols.ActionPause || got[1].Command != mediacontrols.ActionNext ||
		got[2].Command != mediacontrols.ActionNext || got[3].Command != mediacontrols.ActionSeek || got[3].SeekPositionMillis != 15000 ||
		got[4].Command != mediacontrols.ActionSeek || got[4].SeekPositionMillis != 60000,
		"unexpected events: %+v", got)
	for i, ev := range got {
		mustErrf(t, playing.Accept(ev), "event %d rejected by Accept", i)
		mustErrIf(t, ev.TimestampNanos <= 0 || (i > 0 && ev.TimestampNanos <= got[i-1].TimestampNanos), "timestamps not strictly positive monotonic: %+v", got)
	}
	paused := playing
	paused.State = mediacontrols.StatePaused
	paused.PlaybackRate = 0
	paused.AllowedActions = []mediacontrols.Action{mediacontrols.ActionPlay}
	upd := mc.Update(pubID, paused)
	mustErrIf(t, upd.Status != nativeui.EffectCompleted || upd.MediaControlsID != "", "update = %+v, want completed without MediaControlsID", upd)
	if bad := mc.Update("wrong-id", paused); bad.Status != nativeui.EffectCancelled {
		t.Fatalf("wrong publication update = %+v, want cancelled", bad)
	}
	got = nil
	session.onButton(mediacontrols.ActionPause)
	session.onSeek(10_000 * 10_000)
	session.onButton(mediacontrols.ActionPlay)
	mustErrIf(t, len(got) != 1 || got[0].Command != mediacontrols.ActionPlay, "post-update events = %+v, want [play]", got)
	if clr := mc.Update(pubID, mediacontrols.Request{Operation: mediacontrols.Clear}); clr.Status != nativeui.EffectCompleted {
		t.Fatalf("update clear = %+v", clr)
	}
	mustErrIf(t, session.clears != 1, "clears = %d, want 1", session.clears)
	if after := mc.Update(pubID, paused); after.Status != nativeui.EffectCancelled {
		t.Fatalf("update after clear = %+v, want cancelled", after)
	}
	got = nil
	session.onButton(mediacontrols.ActionPlay)
	mustErrIf(t, len(got) != 0, "cleared session delivered event: %+v", got)
}

func TestMediaControlsUnsupportedFailureAndCloseCleanup(t *testing.T) {
	backend := &fakeMediaControlsBackend{bindStatus: nativeui.EffectUnsupported}
	mc := NewMediaControls(MediaControlsOptions{WithOwner: func(fn func(uintptr)) { fn(0x2001) }, Backend: backend})
	req := mediacontrols.Request{Operation: mediacontrols.Publish, Title: "Song", State: mediacontrols.StatePaused, AllowedActions: []mediacontrols.Action{mediacontrols.ActionPlay}}
	if res := mc.Publish(req, true); res.Status != nativeui.EffectUnsupported {
		t.Fatalf("unsupported bind = %+v", res)
	}
	backend.bindStatus = ""
	backend.applyStatus = nativeui.EffectFailed
	if res := mc.Publish(req, true); res.Status != nativeui.EffectFailed {
		t.Fatalf("failed apply = %+v", res)
	}
	mustErrIf(t, len(backend.sessions) != 1 || backend.sessions[0].clears != 1, "failed apply did not clear session: %+v", backend.sessions)
	backend.applyStatus = ""
	stopped := mediacontrols.Request{Operation: mediacontrols.Publish, Title: "Song", State: mediacontrols.StateStopped}
	if res := mc.Publish(stopped, true); res.Status != nativeui.EffectCompleted || res.MediaControlsID != "" {
		t.Fatalf("stopped publish = %+v, want completed without MediaControlsID", res)
	}
	// Close clears active session even if WithOwner now reports 0 (RunOnThread used).
	var hwnd uintptr = 0x2002
	closeBackend := &fakeMediaControlsBackend{}
	closable := NewMediaControls(MediaControlsOptions{WithOwner: func(fn func(uintptr)) { fn(hwnd) }, RunOnThread: func(fn func()) { fn() }, Backend: closeBackend})
	if res := closable.Publish(req, true); res.Status != nativeui.EffectCompleted {
		t.Fatalf("publish before close = %+v", res)
	}
	hwnd = 0
	closable.Close()
	closable.Close()
	mustErrIf(t, len(closeBackend.sessions) != 1 || closeBackend.sessions[0].clears != 1, "Close did not clear session once: %+v", closeBackend.sessions)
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
	mustErr(t, err)
	title, err := windows.UTF16PtrFromString("gofastr-smtc-smoke")
	mustErr(t, err)
	hwnd, _, callErr := createWindowEx.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)), 0, 0, 0, 1, 1, 0, 0, 0, 0)
	mustErrIf(t, hwnd == 0, "CreateWindowExW failed: %v", callErr)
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
	mc := NewMediaControls(MediaControlsOptions{WithOwner: func(fn func(uintptr)) { fn(hwnd) }, RunOnThread: func(fn func()) { fn() }})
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
		AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionStop, mediacontrols.ActionNext, mediacontrols.ActionPrevious, mediacontrols.ActionSeek},
	}
	res := mc.Publish(playing, true)
	mustErrIf(t, res.Status != nativeui.EffectCompleted || res.MediaControlsID == "", "real WinRT Publish = %+v", res)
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
	mustErrIf(t, mc.session != nil, "session was not released on Clear")
	if afterDelegates := countDelegates(); afterDelegates != beforeDelegates {
		t.Fatalf("leaked SMTC delegates: before=%d after=%d", beforeDelegates, afterDelegates)
	}
	mustErrIf(t, !slices.Equal(
		[]mediacontrols.Action{mediacontrols.ActionPlay, mediacontrols.ActionPause, mediacontrols.ActionStop, mediacontrols.ActionNext, mediacontrols.ActionPrevious},
		func() []mediacontrols.Action {
			var out []mediacontrols.Action
			for _, code := range []int32{smtcButtonPlay, smtcButtonPause, smtcButtonStop, smtcButtonNext, smtcButtonPrevious} {
				a, ok := smtcButtonToAction(code)
				mustErrIf(t, !ok, "missing mapping for button %d", code)
				out = append(out, a)
			}
			return out
		}(),
	),
		"button mappings mismatch")
	if _, ok := smtcButtonToAction(99); ok {
		t.Fatal("unexpected mapping for unknown button")
	}
	_ = syscall.Errno(0)
}

func TestWindowsDeviceInfoStructSizes(t *testing.T) {
	if got := unsafe.Sizeof(winSystemPowerStatus{}); got != 12 {
		t.Fatalf("sizeof(SYSTEM_POWER_STATUS) = %d, want 12", got)
	}
	if got := unsafe.Sizeof(dynamicTimeZoneInformation{}); got != 432 {
		t.Fatalf("sizeof(DYNAMIC_TIME_ZONE_INFORMATION) = %d, want 432", got)
	}
}

func TestWindowsDeviceInfoRealSnapshots(t *testing.T) {
	t.Run("info", func(t *testing.T) {
		outcome := readDeviceInfoSnapshot()
		mustErrIf(t, outcome.Status != nativeui.EffectCompleted || outcome.DeviceInfo == nil || outcome.DeviceInfo.Info == nil, "unexpected info outcome: %+v", outcome)
		if err := (deviceinfo.Request{Operation: deviceinfo.ReadInfo}).Accept(*outcome.DeviceInfo); err != nil {
			t.Fatalf("info snapshot failed contract validation: %v (%+v)", err, outcome.DeviceInfo.Info)
		}
		info := outcome.DeviceInfo.Info
		mustErrIf(t, info.Platform != "windows" || info.OSVersion == "" || info.APILevel != 0, "unexpected Windows info fields: %+v", info)
	})
	t.Run("battery", func(t *testing.T) {
		outcome := readDeviceBatterySnapshot()
		mustErrIf(t, outcome.Status != nativeui.EffectCompleted || outcome.DeviceInfo == nil || outcome.DeviceInfo.Battery == nil, "unexpected battery outcome: %+v", outcome)
		if err := (deviceinfo.Request{Operation: deviceinfo.ReadBattery}).Accept(*outcome.DeviceInfo); err != nil {
			t.Fatalf("battery snapshot failed contract validation: %v (%+v)", err, outcome.DeviceInfo.Battery)
		}
	})
	t.Run("locale", func(t *testing.T) {
		outcome := readDeviceLocaleSnapshot()
		mustErrIf(t, outcome.Status != nativeui.EffectCompleted || outcome.DeviceInfo == nil || outcome.DeviceInfo.Locale == nil, "unexpected locale outcome: %+v", outcome)
		if err := (deviceinfo.Request{Operation: deviceinfo.ReadLocale}).Accept(*outcome.DeviceInfo); err != nil {
			t.Fatalf("locale snapshot failed contract validation: %v (%+v)", err, outcome.DeviceInfo.Locale)
		}
		mustErrIf(t, outcome.DeviceInfo.Locale.LanguageTag == "", "empty language tag")
	})
	t.Run("ICU timezone mapping", func(t *testing.T) {
		if ucalGetTZIDForWinID.Find() != nil {
			t.Skip("icu.dll unavailable on this Windows build")
		}
		if got := mapWindowsTimeZoneICU("Eastern Standard Time", "US"); got != "America/New_York" {
			t.Fatalf("Eastern Standard Time (US) = %q, want America/New_York", got)
		}
		if got := mapWindowsTimeZoneICU("UTC", ""); got != "Etc/UTC" {
			t.Fatalf("UTC = %q, want Etc/UTC", got)
		}
	})
}

func TestSetExecutionStateRealAPI(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer setExecutionState(esContinuous)
	if prev := setExecutionState(keepAwakeFlags(true)); prev == 0 {
		t.Fatal("SetThreadExecutionState(enable) failed")
	}
	prev := setExecutionState(keepAwakeFlags(false))
	mustErrIf(t, prev == 0, "SetThreadExecutionState(release) failed")
	mustErrIf(t, prev&(esContinuous|esDisplayRequired|esSystemRequired) != esContinuous|esDisplayRequired|esSystemRequired,
		"previous state = 0x%x, expected continuous display+system flags", prev)
	after := setExecutionState(esContinuous)
	mustErrIf(t, after&(esDisplayRequired|esSystemRequired) != 0, "execution state remained set after release: 0x%x", after)
}

func TestReadNetworkStatusFromWindows(t *testing.T) {
	mustErrIf(t, !NetworkStatusAvailable(), "COM is unavailable on this Windows system")
	result, err := readNetworkStatus()
	mustErrf(t, err, "Network List Manager snapshot")
	mustErrf(t, (network.Request{Operation: network.Status}).Accept(result), "contract rejected %+v", result)
	t.Logf("snapshot: %+v", result)
	if route, err := defaultRouteInterface(); err != nil {
		t.Logf("no default route: %v", err)
	} else if result.Connected && result.Transport != networkTransport(route) {
		t.Errorf("transport %q, default route %+v", result.Transport, route)
	}
}

func TestServicesInstallNetworkStatus(t *testing.T) {
	owner := func(use func(uintptr)) { use(0) }
	mustErrIf(t, Services(owner, nil).NetworkStatus != nil, "network status was installed without a way to post answers")
	posted := make(chan func(), 1)
	services := Services(owner, func(apply func()) { posted <- apply })
	mustErrIf(t, services.NetworkStatus == nil, "network status was not installed")
	var got network.Result
	var gotErr error
	answered := false
	services.NetworkStatus(func(result network.Result, err error) { got, gotErr, answered = result, err, true })
	select {
	case apply := <-posted:
		apply()
	case <-time.After(2 * networkTimeout):
		t.Fatal("the snapshot never posted an answer")
	}
	mustErrIf(t, !answered || gotErr != nil, "answered %v, error %v", answered, gotErr)
	mustErrf(t, (network.Request{Operation: network.Status}).Accept(got), "contract rejected %+v", got)
}

func TestReadNetworkStatusOnSTAThread(t *testing.T) {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		switch err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err {
		case nil, syscall.Errno(windows.S_FALSE):
			defer windows.CoUninitialize()
		default:
			done <- err
			return
		}
		result, err := readNetworkStatus()
		if err != nil {
			done <- err
			return
		}
		done <- (network.Request{Operation: network.Status}).Accept(result)
	}()
	mustErrf(t, <-done, "STA thread snapshot failed")
}

func TestWindowsSpeechProbeAndCOMApartmentSafety(t *testing.T) {
	available := SpeechAvailable()
	t.Logf("SAPI5 SpeechAvailable = %t", available)
	for _, tc := range []struct {
		name  string
		flags uint32
	}{
		{"STA_RPC_E_CHANGED_MODE", windows.COINIT_APARTMENTTHREADED | windows.COINIT_DISABLE_OLE1DDE},
		{"MTA_S_FALSE", windows.COINIT_MULTITHREADED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			done := make(chan error, 1)
			go func() {
				runtime.LockOSThread()
				defer runtime.UnlockOSThread()
				err := windows.CoInitializeEx(0, tc.flags)
				if err != nil && err != syscall.Errno(windows.S_FALSE) {
					done <- err
					return
				}
				defer windows.CoUninitialize()
				if got := SpeechAvailable(); got != available {
					done <- errors.New("SpeechAvailable disagreed under existing COM apartment")
					return
				}
				if available {
					err = withSpeechCOM(func() error {
						engine, err := openSAPISpeechEngine()
						if err != nil {
							return err
						}
						defer engine.Close()
						voices, err := engine.Voices()
						if err != nil {
							return err
						}
						if len(voices) == 0 {
							return errors.New("SAPI5 reported available default voice but zero enumerated voices")
						}
						return nil
					})
					if err != nil {
						done <- err
						return
					}
				}
				done <- nil
			}()
			mustErr(t, <-done)
		})
	}
}

func TestWindowsSpeakTextCancelledAndUnsupported(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := SpeakText(ctx, speech.Request{Operation: speech.Speak, Text: "Hello"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled SpeakText = %v, want context.Canceled", err)
	}
	if err := SpeakText(context.Background(), speech.Request{Operation: speech.Recognize}); !errors.Is(err, ErrSpeechUnavailable) {
		t.Fatalf("Recognize SpeakText = %v, want ErrSpeechUnavailable", err)
	}
	if SpeechAvailable() {
		if err := SpeakText(context.Background(), speech.Request{Operation: speech.Speak, Text: "Hello", Language: "qaa"}); !errors.Is(err, ErrSpeechLanguageUnsupported) {
			t.Fatalf("unmatched language SpeakText = %v, want ErrSpeechLanguageUnsupported", err)
		}
	}
}
