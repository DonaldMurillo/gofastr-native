package linux

import (
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ebitengine/purego"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

func TestGTKWindowCloseAfterURLResultWithInvalidDraft(t *testing.T) {
	var calls []framefixture.ServiceCall
	test := newGTKWindowTest(t, gtkServiceApp(t, &calls))
	w := test.main
	backend := newFakeServiceBackend()
	w.services.backend = backend
	w.activate()
	test.wait("service editor", w.controller.Started)
	backend.activeOwner = w.win
	w.controller.Action(0, "open")
	test.wait("URL launch", func() bool { return backend.launchDone != nil })
	url := w.main.form.fields[1]
	gtkEditableSetText(url.control, "")
	backend.launchDone(uriLaunchInput{ok: true})
	test.wait("required URL error", func() bool { return url.shownError != "" })
	if !w.controller.Busy() || len(w.services.pending) != 0 || len(calls) != 0 {
		t.Fatal("expected a completed launch with its result held for validation")
	}

	w.requestClose()
	test.answer(w, "Keep Editing")
	state, ok := w.controller.State(0)
	if w.controller.Busy() || w.checkingClose || w.closing || !ok || !state.Dirty || state.Values["url"] != "" {
		t.Fatalf("Keep Editing lost the draft or left close blocked: %+v", state)
	}
	if len(calls) != 1 || calls[0].Outcome.Status != nativeui.EffectCompleted || calls[0].Request.Values["url"] != "https://example.org/docs" {
		t.Fatalf("expected one successful handoff with the original URL, got %+v", calls)
	}
	w.requestClose()
	test.answer(w, "Discard Changes")
	test.wait("window close", func() bool { return windows[w.id] == nil })
	if len(calls) != 1 || backend.launchStarts != 1 || backend.launchCancelCnt != 0 {
		t.Fatal("closing repeated or cancelled the completed handoff")
	}
}

func TestGTKBoundedClipboardDisplayType(t *testing.T) {
	previous := gTypeNameFromInstance
	t.Cleanup(func() { gTypeNameFromInstance = previous })
	for _, backend := range []string{"GdkX11Display", "GdkWaylandDisplay", "GdkBroadwayDisplay"} {
		gTypeNameFromInstance = func(uintptr) string { return backend }
		if isBoundedClipboardDisplay(1) != (backend == "GdkWaylandDisplay") || isBoundedClipboardDisplay(0) {
			t.Fatalf("incorrect clipboard operation support on %s", backend)
		}
	}
}

func TestClipboardReadBoundsWithGIOStream(t *testing.T) {
	lib, err := purego.Dlopen("libgio-2.0.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skipf("GIO unavailable: %v", err)
	}
	var unixInputStream func(fd int32, closeFD bool) uintptr
	var iterate func(ctx uintptr, mayBlock bool) bool
	var timeoutAdd func(interval uint32, callback, value uintptr) uint32
	for _, symbol := range []struct {
		fn   any
		name string
	}{
		{&unixInputStream, "g_unix_input_stream_new"},
		{&iterate, "g_main_context_iteration"},
		{&timeoutAdd, "g_timeout_add"},
		{&gSourceRemove, "g_source_remove"},
		{&gCancellableNew, "g_cancellable_new"},
		{&gCancellableCancel, "g_cancellable_cancel"},
		{&gObjectUnref, "g_object_unref"},
		{&gInputStreamReadBytesAsync, "g_input_stream_read_bytes_async"},
		{&gInputStreamReadBytesFinish, "g_input_stream_read_bytes_finish"},
		{&gBytesGetData, "g_bytes_get_data"},
		{&gBytesUnref, "g_bytes_unref"},
		{&gErrorFree, "g_error_free"},
		{&gErrorMatches, "g_error_matches"},
		{&gIOErrorQuark, "g_io_error_quark"},
	} {
		if err := bind(lib, symbol.fn, symbol.name); err != nil {
			t.Fatal(err)
		}
	}
	handlersOnce.Do(makeHandlers)
	var source uintptr
	var deliverStream func()
	oldDisplay, oldClipboard := gtkWidgetGetDisplay, gdkDisplayGetClipboard
	oldTypeName := gTypeNameFromInstance
	oldRead, oldFinish, oldTimeout := gdkClipboardReadAsync, gdkClipboardReadFinish, gTimeoutAdd
	readBytes := gInputStreamReadBytesAsync
	finishBytes := gInputStreamReadBytesFinish
	cancelRead := gCancellableCancel
	startedReads, finishedReads := 0, 0
	var received uintptr
	cancellations := 0
	gInputStreamReadBytesAsync = func(stream, count uintptr, priority int32, cancellable, callback, data uintptr) {
		startedReads++
		readBytes(stream, count, priority, cancellable, callback, data)
	}
	gInputStreamReadBytesFinish = func(stream, result uintptr, failure *uintptr) uintptr {
		finishedReads++
		bytes := finishBytes(stream, result, failure)
		if bytes != 0 {
			var size uintptr
			gBytesGetData(bytes, &size)
			received += size
		}
		return bytes
	}
	gCancellableCancel = func(cancellable uintptr) {
		cancellations++
		cancelRead(cancellable)
	}
	defer func() {
		gtkWidgetGetDisplay, gdkDisplayGetClipboard = oldDisplay, oldClipboard
		gTypeNameFromInstance = oldTypeName
		gdkClipboardReadAsync, gdkClipboardReadFinish, gTimeoutAdd = oldRead, oldFinish, oldTimeout
		gInputStreamReadBytesAsync = readBytes
		gInputStreamReadBytesFinish = finishBytes
		gCancellableCancel = cancelRead
	}()
	gtkWidgetGetDisplay = func(uintptr) uintptr { return 1 }
	gTypeNameFromInstance = func(uintptr) string { return "GdkWaylandDisplay" }
	gdkDisplayGetClipboard = func(uintptr) uintptr { return 1 }
	gdkClipboardReadAsync = func(clipboard, _ uintptr, _ int32, _, _, id uintptr) {
		deliverStream = func() { handleClipboardReadCallback(clipboard, source, id) }
	}
	gdkClipboardReadFinish = func(_, stream uintptr, _, _ *uintptr) uintptr { return stream }
	current := &window{win: 1, clipboardReads: make(map[uintptr]*gtkClipboardReadOp),
		timers: make(map[uintptr]uint32), afterRuns: make(map[uintptr]func())}
	current.register(t)

	for _, tc := range []struct {
		name        string
		text        string
		keepOpen    bool
		shortenTime bool
		delayStream bool
		cancelOwner bool
		wantBytes   uintptr
		status      nativeui.EffectStatus
		message     string
	}{
		{name: "at limit", text: strings.Repeat("é", sharing.MaxTextBytes/2), wantBytes: sharing.MaxTextBytes, status: nativeui.EffectCompleted},
		{name: "over limit", text: strings.Repeat("a", sharing.MaxTextBytes+2), keepOpen: true, wantBytes: sharing.MaxTextBytes + 1, status: nativeui.EffectFailed, message: "Clipboard text exceeds 64 KiB."},
		{name: "stalled", keepOpen: true, shortenTime: true, status: nativeui.EffectFailed, message: errClipboardReadFailed.Error()},
		{name: "stream arrives after deadline", keepOpen: true, shortenTime: true, delayStream: true, status: nativeui.EffectFailed, message: errClipboardReadFailed.Error()},
		{name: "owner closed", keepOpen: true, cancelOwner: true, status: nativeui.EffectCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			defer writer.Close()
			if tc.text != "" {
				written := make(chan struct{})
				defer func() {
					writer.Close()
					<-written
				}()
				go func() {
					defer close(written)
					_, _ = io.WriteString(writer, tc.text)
					if !tc.keepOpen {
						writer.Close()
					}
				}()
			}
			gTimeoutAdd = func(interval uint32, callback, value uintptr) uint32 {
				if interval != uint32(clipboardReadTimeout.Milliseconds()) {
					t.Fatalf("clipboard deadline = %d ms, want %d ms", interval, clipboardReadTimeout.Milliseconds())
				}
				if tc.shortenTime {
					interval = 25
				}
				return timeoutAdd(interval, callback, value)
			}
			source = unixInputStream(int32(reader.Fd()), false)
			startedReads, finishedReads, received, cancellations = 0, 0, 0, 0
			manager := newServiceManager(&gtkServiceBackend{w: current})
			defer manager.shutdown()
			var outcomes []nativeui.ServiceResult
			manager.readClipboard(t.Context(), func(outcome nativeui.ServiceResult) {
				outcomes = append(outcomes, outcome)
			})
			if !tc.delayStream {
				deliverStream()
			}
			if tc.cancelOwner {
				manager.cancelOwner(1)
			}
			deadline := time.Now().Add(2 * time.Second)
			for len(outcomes) == 0 && time.Now().Before(deadline) {
				if !iterate(0, false) {
					time.Sleep(time.Millisecond)
				}
			}
			if len(outcomes) != 1 {
				t.Fatalf("native clipboard settled %d times", len(outcomes))
			}
			got := outcomes[0]
			if got.Status != tc.status || tc.message != "" && got.Message != tc.message {
				t.Fatalf("unexpected native clipboard outcome: %s %s", got.Status, got.Message)
			}
			if tc.status == nativeui.EffectCompleted && (got.Clipboard == nil || got.Clipboard.Text != tc.text) {
				t.Fatal("native clipboard stream changed the text")
			}
			if tc.status != nativeui.EffectCompleted && got.Clipboard != nil {
				t.Fatal("unsuccessful native clipboard read exposed a partial result")
			}
			if len(current.clipboardReads) != 0 || len(current.timers) != 0 || len(manager.pending) != 0 {
				t.Fatal("native clipboard settlement retained the operation or its deadline")
			}
			if tc.delayStream {
				deliverStream()
				if startedReads != 0 {
					t.Fatal("reading started after the clipboard deadline")
				}
			}
			for !tc.delayStream && finishedReads == 0 && time.Now().Before(deadline) {
				if !iterate(0, false) {
					time.Sleep(time.Millisecond)
				}
			}
			if !tc.delayStream && finishedReads == 0 {
				t.Fatal("native clipboard input stream did not finish")
			}
			if received != tc.wantBytes {
				t.Fatalf("native clipboard read %d bytes, want %d", received, tc.wantBytes)
			}
			wantCancellations := 1
			if tc.status == nativeui.EffectCompleted {
				wantCancellations = 0
			}
			if cancellations != wantCancellations {
				t.Fatalf("native clipboard cancelled %d times after %s, want %d", cancellations, got.Status, wantCancellations)
			}
			if len(outcomes) != 1 {
				t.Fatal("late native clipboard completion settled twice")
			}
		})
	}
}

func TestGTKWindowCloseSettlesRetainedURLResult(t *testing.T) {
	var calls []framefixture.ServiceCall
	c, surface, backend := startGTKServiceEditors(t, func(work func() func()) { work()() }, &calls)
	w := &window{controller: c, services: surface.manager}
	c.Action(0, "open")
	c.Edit(0, "url", "")
	backend.launchDone(uriLaunchInput{ok: true})
	if !c.Busy() || len(calls) != 0 {
		t.Fatalf("URL result was not retained: busy=%v, calls=%d", c.Busy(), len(calls))
	}

	for attempt := 1; attempt <= 2; attempt++ {
		w.requestClose()
		if c.Busy() || w.closing || w.checkingClose || surface.asked != attempt || len(calls) != 1 {
			t.Fatalf("close %d: busy=%v, closing=%v, checking=%v, prompts=%d, calls=%d",
				attempt, c.Busy(), w.closing, w.checkingClose, surface.asked, len(calls))
		}
	}
	if backend.launchStarts != 1 || backend.launchCancelCnt != 0 {
		t.Fatalf("close re-ran the URL handoff: launches=%d, cancelled=%d", backend.launchStarts, backend.launchCancelCnt)
	}
}
