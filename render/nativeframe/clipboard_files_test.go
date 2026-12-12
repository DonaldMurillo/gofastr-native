package nativeframe

import (
	"reflect"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestClipboardFileRouting(t *testing.T) {
	services := DesktopServices{
		ReadClipboard:      func() nativeui.ServiceResult { t.Fatal("unexpected text read"); return nativeui.ServiceResult{} },
		WriteClipboard:     func(string) bool { t.Fatal("unexpected text write"); return false },
		ReadClipboardImage: func() nativeui.ServiceResult { t.Fatal("unexpected image read"); return nativeui.ServiceResult{} },
		WriteClipboardImage: func(sharing.ClipboardImage) nativeui.ServiceResult {
			t.Fatal("unexpected image write")
			return nativeui.ServiceResult{}
		},
	}
	docs := []files.Document{{Name: "note.txt", MediaType: "text/plain", Data: []byte("draft")}}
	read := sharing.Clipboard{Operation: sharing.ClipboardReadFiles}
	write := sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: docs}
	check := func(req sharing.Clipboard, want nativeui.EffectStatus, content *sharing.ClipboardResult) {
		t.Helper()
		var results []nativeui.ServiceResult
		services.perform(nativeui.ServiceRequest{ID: "clipboard", Clipboard: &req}, func(result nativeui.ServiceResult) {
			results = append(results, result)
		})
		if len(results) != 1 || results[0].Status != want || !reflect.DeepEqual(results[0].Clipboard, content) {
			t.Fatalf("wrong %s result: %+v", req.Operation, results)
		}
	}
	check(read, nativeui.EffectUnsupported, nil)
	check(write, nativeui.EffectUnsupported, nil)
	content := &sharing.ClipboardResult{Files: docs}
	outcome := nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: content}
	reads, writes := 0, 0
	services.ReadClipboardFiles = func() nativeui.ServiceResult { reads++; return outcome }
	var hello nativeui.Hello
	services.advertise(&hello)
	if reads != 0 || !slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage, sharing.ClipboardReadFiles}) {
		t.Fatal("discovery read clipboard data or advertised unavailable operations")
	}
	check(read, nativeui.EffectCompleted, content)
	check(write, nativeui.EffectUnsupported, nil)
	outcome.Status = nativeui.EffectDenied
	check(read, nativeui.EffectDenied, nil)
	outcome = nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "wrong type"}}
	check(read, nativeui.EffectFailed, nil)
	services.WriteClipboardFiles = func(got []files.Document) nativeui.ServiceResult {
		writes++
		if !reflect.DeepEqual(got, docs) {
			t.Fatal("write changed documents")
		}
		return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: content}
	}
	hello = nativeui.Hello{}
	services.advertise(&hello)
	if !slices.Contains(hello.Operations[nativeui.CapabilityClipboard], sharing.ClipboardWriteFiles) {
		t.Fatal("missing write-files")
	}
	check(write, nativeui.EffectCompleted, nil)
	check(sharing.Clipboard{Operation: sharing.ClipboardWriteFiles}, nativeui.EffectFailed, nil)
	if reads != 3 || writes != 1 {
		t.Fatalf("reads %d, writes %d", reads, writes)
	}
}
