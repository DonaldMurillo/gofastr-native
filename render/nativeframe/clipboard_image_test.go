package nativeframe

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"reflect"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

func testClipboardPNG(t *testing.T) *sharing.ClipboardImage {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	return &sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: data.Bytes()}
}

func TestClipboardImageReadSettlesOnceWithCurrentDraft(t *testing.T) {
	checkClipboardReadSettlement(t, sharing.ClipboardReadImage, &sharing.ClipboardResult{Image: testClipboardPNG(t)})
}

func TestClipboardFileReadSettlesOnceWithCurrentDraft(t *testing.T) {
	docs := []files.Document{{Name: "note.txt", MediaType: "text/plain", Data: []byte("private")}}
	checkClipboardReadSettlement(t, sharing.ClipboardReadFiles, &sharing.ClipboardResult{Files: docs})
}

func checkClipboardReadSettlement(t *testing.T, operation string, content *sharing.ClipboardResult) {
	t.Helper()
	f := framefixture.NewServices(t)
	f.ReadOperation = operation
	const before, current = "admitted draft", "current draft"
	var controller *Controller
	var hello *nativeui.Hello
	reads, results := 0, 0
	app := App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root}
	app.Command = func(payload string) (string, error) {
		var command nativeui.Command
		if err := json.Unmarshal([]byte(payload), &command); err != nil {
			t.Fatal(err)
		}
		if command.Kind == "hello" {
			hello = command.Hello
		}
		reply, err := f.Command(payload)
		if command.Kind == "service-result" {
			results++
			if err == nil {
				return "", errors.New("lost service-result acknowledgement")
			}
		}
		return reply, err
	}
	read := func() nativeui.ServiceResult {
		reads++
		controller.Edit(0, "body", current)
		return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: content}
	}
	surface := &serviceSurface{}
	if operation == sharing.ClipboardReadFiles {
		surface.services.ReadClipboardFiles = read
	} else {
		surface.services.ReadClipboardImage = read
	}
	controller = NewController(testRenderer, app, surface, inline)
	controller.Start(t.TempDir())
	t.Cleanup(func() {
		if err := controller.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	if hello == nil || !slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{operation}) {
		t.Fatalf("unexpected clipboard operations: %+v", hello)
	}
	controller.Edit(0, "body", before)
	surface.fire()
	if reads != 0 {
		t.Fatal("editing read the clipboard")
	}
	controller.Action(0, "read")
	state, _ := controller.State(0)
	if reads != 1 || results != 1 || len(f.Calls) != 1 || controller.Busy() || !state.Dirty || state.Values["body"] != current {
		t.Fatalf("reads %d, result commands %d, continuations %d, editor %+v", reads, results, len(f.Calls), state)
	}
	call := f.Calls[0]
	if call.Request.Values["body"] != current || call.Request.ServiceValues["body"] != before || !reflect.DeepEqual(call.Outcome.Clipboard, content) {
		t.Fatalf("clipboard result or draft changed in transit: %+v", call)
	}
}

func TestClipboardImageWriteRoutesOnlyToImageHandler(t *testing.T) {
	content := testClipboardPNG(t)
	services := DesktopServices{WriteClipboard: func(string) bool {
		t.Error("image operation invoked the text writer")
		return false
	}}
	request := nativeui.ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: content}}
	results := 0
	services.perform(request, func(result nativeui.ServiceResult) {
		results++
		if result.Status != nativeui.EffectUnsupported {
			t.Fatalf("unavailable image write settled as %q", result.Status)
		}
	})
	writes := 0
	services.WriteClipboardImage = func(image sharing.ClipboardImage) nativeui.ServiceResult {
		writes++
		if !reflect.DeepEqual(image, *content) {
			t.Fatal("image bytes changed before Clipboard write")
		}
		return nativeui.ServiceResult{Status: nativeui.EffectCompleted}
	}
	services.perform(request, func(result nativeui.ServiceResult) {
		results++
		if result.Status != nativeui.EffectCompleted || result.Clipboard != nil {
			t.Fatalf("unexpected image write result: %+v", result)
		}
	})
	for _, invalid := range []*sharing.ClipboardImage{nil, {MediaType: sharing.ClipboardPNGMediaType, Data: []byte("invalid PNG")}} {
		request.Clipboard.Image = invalid
		services.perform(request, func(result nativeui.ServiceResult) {
			results++
			if result.Status != nativeui.EffectFailed {
				t.Fatalf("invalid image write settled as %q", result.Status)
			}
		})
	}
	if writes != 1 || results != 4 {
		t.Fatalf("writes %d, results %d", writes, results)
	}
}
