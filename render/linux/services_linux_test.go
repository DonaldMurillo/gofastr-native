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
)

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
	oldDisplay, oldClipboard := gtkWidgetGetDisplay, gdkDisplayGetClipboard
	oldRead, oldFinish, oldTimeout := gdkClipboardReadAsync, gdkClipboardReadFinish, gTimeoutAdd
	finishBytes := gInputStreamReadBytesFinish
	finishedReads := 0
	gInputStreamReadBytesFinish = func(stream, result uintptr, failure *uintptr) uintptr {
		finishedReads++
		return finishBytes(stream, result, failure)
	}
	defer func() {
		gtkWidgetGetDisplay, gdkDisplayGetClipboard = oldDisplay, oldClipboard
		gdkClipboardReadAsync, gdkClipboardReadFinish, gTimeoutAdd = oldRead, oldFinish, oldTimeout
		gInputStreamReadBytesFinish = finishBytes
	}()
	gtkWidgetGetDisplay = func(uintptr) uintptr { return 1 }
	gdkDisplayGetClipboard = func(uintptr) uintptr { return 1 }
	gdkClipboardReadAsync = func(clipboard, _ uintptr, _ int32, _, _, id uintptr) {
		handleClipboardReadCallback(clipboard, source, id)
	}
	gdkClipboardReadFinish = func(_, stream uintptr, _, _ *uintptr) uintptr { return stream }
	current = &window{win: 1, clipboardReads: make(map[uintptr]*gtkClipboardReadOp),
		timers: make(map[uintptr]uint32), afterRuns: make(map[uintptr]func())}
	defer func() { current = nil }()

	for _, tc := range []struct {
		name    string
		text    string
		stall   bool
		status  nativeui.EffectStatus
		message string
	}{
		{name: "at limit", text: strings.Repeat("é", sharing.MaxTextBytes/2), status: nativeui.EffectCompleted},
		{name: "over limit", text: strings.Repeat("a", sharing.MaxTextBytes+1), status: nativeui.EffectFailed, message: "Clipboard text exceeds 64 KiB."},
		{name: "stalled", stall: true, status: nativeui.EffectFailed, message: errClipboardReadFailed.Error()},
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
			if !tc.stall {
				go func() {
					defer writer.Close()
					_, _ = io.WriteString(writer, tc.text)
				}()
			}
			gTimeoutAdd = func(interval uint32, callback, value uintptr) uint32 {
				if tc.stall {
					interval = 25
				}
				return timeoutAdd(interval, callback, value)
			}
			source = unixInputStream(int32(reader.Fd()), false)
			finishedReads = 0
			backend := gtkServiceBackend{w: current}
			var outcomes []nativeui.ServiceResult
			cancel, err := backend.startClipboardRead(1, func(input clipboardReadInput) {
				outcomes = append(outcomes, clipboardReadOutcome(input))
			})
			if err != nil {
				t.Fatal(err)
			}
			defer cancel()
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
			if tc.status == nativeui.EffectFailed && got.Clipboard != nil {
				t.Fatal("failed native clipboard read exposed a partial result")
			}
			if len(current.clipboardReads) != 0 || len(current.timers) != 0 {
				t.Fatal("native clipboard settlement retained the operation or its deadline")
			}
			for tc.stall && finishedReads == 0 && time.Now().Before(deadline) {
				if !iterate(0, false) {
					time.Sleep(time.Millisecond)
				}
			}
			if finishedReads == 0 {
				t.Fatal("native clipboard input stream did not finish")
			}
			if len(outcomes) != 1 {
				t.Fatal("late native clipboard completion settled twice")
			}
		})
	}
}
