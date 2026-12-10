package desktop

import (
	"encoding/json"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// Only Windows supplies a multi-file picker, and the window advertises
// multi-import only alongside the single-file chooser.
func TestScreensAdvertiseMultiImportOnlyWithBothPickers(t *testing.T) {
	choose := func(nativeui.FileRequest) (string, nativeui.EffectStatus) { return "", nativeui.EffectCancelled }
	chooseMultiple := func(string, nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
		return nil, nativeui.EffectCancelled
	}
	for _, test := range []struct {
		name    string
		dialogs fileDialogs
		files   bool
		multi   bool
	}{
		{"both pickers", fileDialogs{choose: choose, chooseMultiple: chooseMultiple}, true, runtime.GOOS == "windows"},
		{"single-file picker", fileDialogs{choose: choose}, true, false},
		{"multi-file picker without a chooser", fileDialogs{chooseMultiple: chooseMultiple}, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := framefixture.New(t)
			var hello *nativeui.Hello
			app := nativeframe.App{Name: "Fixture", ID: "dev.example.fixture", Start: f.Start, Stop: f.Stop, Root: f.Root,
				Command: func(payload string) (string, error) {
					var command nativeui.Command
					if err := json.Unmarshal([]byte(payload), &command); err != nil {
						t.Fatal(err)
					}
					if command.Kind == "hello" {
						hello = command.Hello
					}
					return f.Command(payload)
				}}
			inline := func(work func() func()) { work()() }
			noTimer := func(time.Duration, func()) func() bool { return func() bool { return true } }
			w := newScreensWithFileDialogs(app, t.TempDir(), inline, noTimer, test.dialogs, nil)
			t.Cleanup(func() { _ = w.controller.Shutdown() })
			w.view()
			if hello == nil {
				t.Fatal("no hello was sent")
			}
			operations := hello.Operations[nativeui.CapabilityFiles]
			if got := slices.Contains(operations, nativeui.FileStreamOperation); got != test.files {
				t.Fatalf("stream advertised %t, want %t: %v", got, test.files, operations)
			}
			if got := slices.Contains(operations, nativeui.FileMultiImportOperation); got != test.multi {
				t.Fatalf("multi-import advertised %t, want %t: %v", got, test.multi, operations)
			}
		})
	}
}

// A multi-file request that cannot open the picker, or whose picker does
// not complete, releases its transfer without starting a copy.
func TestScreensMultiImportSettlesWithoutCopying(t *testing.T) {
	pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
	for _, test := range []struct {
		name      string
		picker    bool
		cancelled bool
		status    nativeui.EffectStatus
		opens     int
		want      nativeui.EffectStatus
	}{
		{"no multi-file picker", false, false, "", 0, nativeui.EffectUnsupported},
		{"transfer already cancelled", true, true, nativeui.EffectCompleted, 0, nativeui.EffectCancelled},
		{"Open dismissed", true, false, nativeui.EffectCancelled, 1, nativeui.EffectCancelled},
		{"Open failed", true, false, nativeui.EffectFailed, 1, nativeui.EffectFailed},
	} {
		t.Run(test.name, func(t *testing.T) {
			id := t.Name()
			transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
			defer filebridge.Release(id)
			if test.cancelled {
				filebridge.Cancel(id)
			}
			opens := 0
			dialogs := fileDialogs{choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
				t.Fatal("multi-file import used the single-file picker")
				return "", nativeui.EffectFailed
			}}
			if test.picker {
				dialogs.chooseMultiple = func(got string, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
					opens++
					if got != id || request.MultiPick != pick {
						t.Fatalf("picker received %q and %+v", got, request)
					}
					return []string{"selected.txt"}, test.status
				}
			}
			run := func(func() func()) { t.Fatal("an unfinished pick started a copy") }
			w := newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), run, nil, dialogs, nil)
			var statuses []nativeui.EffectStatus
			w.StreamFile(id, nativeui.FileRequest{MultiPick: pick}, func(result nativeui.FileResult) {
				statuses = append(statuses, result.Status)
			})
			if opens != test.opens || !slices.Equal(statuses, []nativeui.EffectStatus{test.want}) || w.presenting != nil {
				t.Fatalf("picker opened %d times, results %v, copy dialog %t", opens, statuses, w.presenting != nil)
			}
			if filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil || w.fileTransfer != id {
				t.Fatal("the unfinished pick left its transfer live")
			}
		})
	}
}
