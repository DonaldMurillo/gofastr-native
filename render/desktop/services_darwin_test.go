package desktop

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/ebitengine/purego/objc"
)

func TestDarwinServiceWiring(t *testing.T) {
	info, err := os.Stat(macOpenPath)
	if err != nil {
		t.Fatalf("%s missing on macOS: %v", macOpenPath, err)
	}
	if info.IsDir() || info.Mode()&0o111 == 0 {
		t.Fatalf("%s is not executable: mode=%v", macOpenPath, info.Mode())
	}

	services := platformServices(nil)
	if services.ReadClipboardAsync == nil || services.WriteClipboardAsync == nil || services.OpenURLAsync == nil {
		t.Fatal("darwin platformServices must wire async clipboard read/write and open-url")
	}
	if services.ReadClipboard != nil || services.WriteClipboard != nil ||
		services.ReadClipboardImage != nil || services.WriteClipboardImage != nil ||
		services.OpenURL != nil || services.ShareText != nil || services.ShareFiles != nil ||
		services.PrintPDF != nil || services.RecognizeText != nil {
		t.Fatal("darwin platformServices advertised unexpected synchronous or unimplemented services")
	}

	f := framefixture.NewServices(t)
	var hello *nativeui.Hello
	app := nativeframe.App{
		Name: "Editor", ID: "dev.example.editor",
		Start: f.Start, Stop: f.Stop, Root: f.Root,
		Command: func(payload string) (string, error) {
			var command nativeui.Command
			if err := json.Unmarshal([]byte(payload), &command); err != nil {
				t.Fatal(err)
			}
			if command.Kind == "hello" {
				hello = command.Hello
			}
			return f.Command(payload)
		},
	}
	w := newScreens(app, t.TempDir(), func(work func() func()) { work()() }, nil, nil, nil)
	w.services = platformServices(w.post)
	w.view()
	defer w.controller.Shutdown()

	if hello == nil || hello.Renderer != ScreensRenderer {
		t.Fatalf("unexpected hello: %+v", hello)
	}
	if hello.Capabilities[nativeui.CapabilityClipboard] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardRead, sharing.ClipboardWrite}) {
		t.Fatalf("unexpected clipboard advertisement on darwin gpu: caps=%v ops=%v", hello.Capabilities, hello.Operations)
	}
	if hello.Capabilities[nativeui.CapabilityOpenURL] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityOpenURL], []string{links.OpenOperation}) {
		t.Fatalf("unexpected open-url advertisement on darwin gpu: caps=%v ops=%v", hello.Capabilities, hello.Operations)
	}
	for _, unexpected := range []nativeui.Capability{nativeui.CapabilitySharing, nativeui.CapabilityPrint, nativeui.CapabilityOCR} {
		if hello.Capabilities[unexpected] == nativeui.SupportAvailable {
			t.Fatalf("darwin gpu unexpectedly advertised %s", unexpected)
		}
	}
}

func TestDarwinClipboardSkipsPromisedDataBeforeNativeFetch(t *testing.T) {
	api := darwinPasteboardAPI{
		count: func(_ uintptr, count *int) int32 {
			*count = 1
			return 0
		},
		item: func(_ uintptr, _ int, item *uintptr) int32 {
			*item = 1
			return 0
		},
		flags: func(_, _ uintptr, _ objc.ID, flags *uint32) int32 {
			*flags = pasteboardPromised
			return 0
		},
		copyData: func(_, _ uintptr, _ objc.ID, _ *objc.ID) int32 {
			t.Error("read entered the native data fetch for an unfulfilled promise")
			return -1
		},
	}
	if data, err := readDarwinPasteboardText(t.Context(), api, 1, 1); len(data) != 0 || err == nil {
		t.Fatalf("read returned %d bytes and error %v for promised data", len(data), err)
	}
}

func TestDarwinMacServiceClipboardNeverInfersPasteboardType(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(selNewAutoreleasePool)
	defer pool.Send(selDrainPool)

	board := objc.ID(objc.GetClass("NSPasteboard")).Send(objc.RegisterName("pasteboardWithUniqueName"))
	if board == 0 {
		t.Fatal("could not create a private pasteboard")
	}
	defer board.Send(objc.RegisterName("releaseGlobally"))
	name, ok := axGoString(board.Send(objc.RegisterName("name")))
	if !ok || name == "" {
		t.Fatal("could not name the private pasteboard")
	}
	pasteboard := darwinPasteboard(name)
	services := (macServiceHost{
		isForeground: func() bool { return true },
		readText:     pasteboard.readText, writeText: pasteboard.writeText,
	}).services()
	ctx := context.Background()
	read := func() nativeui.ServiceResult {
		return awaitMacService(t, func(answer func(nativeui.ServiceResult)) {
			services.ReadClipboardAsync(ctx, answer)
		})
	}
	write := func(text string) nativeui.ServiceResult {
		return awaitMacService(t, func(answer func(nativeui.ServiceResult)) {
			services.WriteClipboardAsync(ctx, text, answer)
		})
	}

	const rtf = "{\\rtf1 plain text with an RTF header}"
	const eps = "%!PS-Adobe-3.0 EPSF-3.0\nplain text with an EPS header"
	for _, rich := range []struct{ kind, text string }{
		{"public.rtf", rtf},
		{"com.adobe.encapsulated-postscript", eps},
	} {
		board.Send(objc.RegisterName("clearContents"))
		if !objc.Send[bool](board, objc.RegisterName("setString:forType:"), axString(rich.text), axString(rich.kind)) {
			t.Fatalf("could not seed %q on the private pasteboard", rich.kind)
		}
		if got := read(); got.Status != nativeui.EffectFailed || got.Clipboard != nil {
			t.Fatalf("%q clipboard returned %s with clipboard payload %t", rich.kind, got.Status, got.Clipboard != nil)
		}
	}

	for _, text := range []string{rtf, eps, "\ufeff雪 🖇\nplain text"} {
		if got := write(text); got.Status != nativeui.EffectCompleted || got.Clipboard != nil {
			t.Fatalf("plain-text write: %+v", got)
		}
		item := board.Send(objc.RegisterName("pasteboardItems")).Send(selObjectAtIndex, 0)
		for _, richType := range []string{"public.rtf", "com.adobe.encapsulated-postscript"} {
			if item.Send(objc.RegisterName("dataForType:"), axString(richType)) != 0 {
				t.Fatalf("pasteboard item published %q", richType)
			}
		}
		if got := read(); got.Status != nativeui.EffectCompleted || got.Clipboard == nil || got.Clipboard.Text != text {
			t.Fatalf("plain-text read after writing %q: %+v", text, got)
		}
	}

	if got := write(""); got.Status != nativeui.EffectCompleted {
		t.Fatalf("clear did not complete: %s", got.Status)
	}
	items := board.Send(objc.RegisterName("pasteboardItems"))
	if count := objc.Send[uint](items, selCount); count != 0 {
		t.Fatalf("clear left %d pasteboard items", count)
	}
	if got := read(); got.Status != nativeui.EffectFailed || got.Clipboard != nil {
		t.Fatalf("clear left readable clipboard text: status=%s, payload=%t", got.Status, got.Clipboard != nil)
	}

	externalText := strings.Repeat("é", sharing.MaxTextBytes/2)
	for _, text := range []string{externalText, externalText + "a"} {
		board.Send(objc.RegisterName("clearContents"))
		if !objc.Send[bool](board, objc.RegisterName("setString:forType:"), axString(text), axString("public.utf8-plain-text")) {
			t.Fatal("could not seed plain text on the private pasteboard")
		}
		got := read()
		if len(text) == sharing.MaxTextBytes {
			if got.Status != nativeui.EffectCompleted || got.Clipboard == nil || got.Clipboard.Text != text {
				t.Fatalf("read at the byte limit: status=%s, payload=%t", got.Status, got.Clipboard != nil)
			}
		} else if got.Status != nativeui.EffectFailed || got.Clipboard != nil {
			t.Fatalf("read above the byte limit: status=%s, payload=%t", got.Status, got.Clipboard != nil)
		}
	}
}
