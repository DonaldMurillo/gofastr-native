package desktop

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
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

func TestBuildWindowsFileDialogsRequiresChooserAndSubclass(t *testing.T) {
	choose := func(nativeui.FileRequest) (string, nativeui.EffectStatus) { return "", nativeui.EffectCancelled }
	chooseMultiple := func(string, nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
		return nil, nativeui.EffectCancelled
	}
	for _, test := range []struct {
		name      string
		chooser   bool
		subclass  bool
		wantPick  bool
		wantMulti bool
	}{
		{"no chooser", false, true, false, false},
		{"no subclass", true, false, true, false},
		{"chooser and subclass", true, true, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := buildWindowsFileDialogs(test.chooser, test.subclass, choose, chooseMultiple)
			if (got.choose != nil) != test.wantPick || (got.chooseMultiple != nil) != test.wantMulti {
				t.Fatalf("got choose=%t chooseMultiple=%t, want %t %t",
					got.choose != nil, got.chooseMultiple != nil, test.wantPick, test.wantMulti)
			}
		})
	}
}

func TestMultiFileOwnerBookTracksAndRevokesTickets(t *testing.T) {
	var book multiFileOwnerBook
	pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
	first, second := t.Name()+"-first", t.Name()+"-second"
	for _, id := range []string{first, second} {
		filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
	}
	const owner uintptr = 0x1234
	attaches, opens := 0, 0
	attachOK := func(got uintptr) bool {
		attaches++
		if got != owner {
			t.Fatalf("attach received owner %#x", got)
		}
		return true
	}
	choose := func(got uintptr, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
		opens++
		if got != owner || request.MultiPick != pick {
			t.Fatalf("choose received owner %#x and %+v", got, request)
		}
		return []string{"ok.txt"}, nativeui.EffectCompleted
	}

	if _, status := book.choose(0, first, nativeui.FileRequest{MultiPick: pick}, attachOK, choose); status != nativeui.EffectFailed || attaches != 0 || opens != 0 {
		t.Fatalf("missing owner returned %q (attaches=%d opens=%d)", status, attaches, opens)
	}
	if _, status := book.choose(owner, first, nativeui.FileRequest{MultiPick: pick}, func(uintptr) bool { return false }, choose); status != nativeui.EffectFailed || opens != 0 {
		t.Fatalf("failed attach returned %q (opens=%d)", status, opens)
	}
	if _, tracked := book.ticket(owner); tracked {
		t.Fatal("failed attach tracked an owner ticket")
	}

	for _, step := range []struct {
		id                    string
		firstLive, secondLive bool
	}{
		{first, true, true},
		{first, true, true},
		{second, false, true},
	} {
		paths, status := book.choose(owner, step.id, nativeui.FileRequest{MultiPick: pick}, attachOK, choose)
		if status != nativeui.EffectCompleted || !slices.Equal(paths, []string{"ok.txt"}) {
			t.Fatalf("choose(%q) returned %v, %q", step.id, paths, status)
		}
		if tracked, ok := book.ticket(owner); !ok || tracked != step.id {
			t.Fatalf("owner tracks %q (%t), want %q", tracked, ok, step.id)
		}
		if live := filebridge.Check(first) == nil; live != step.firstLive {
			t.Fatalf("after %q first ticket live=%t, want %t", step.id, live, step.firstLive)
		}
		if live := filebridge.Check(second) == nil; live != step.secondLive {
			t.Fatalf("after %q second ticket live=%t, want %t", step.id, live, step.secondLive)
		}
	}

	book.destroy(owner + 1)
	if filebridge.Check(second) != nil {
		t.Fatal("destroying another window revoked the active ticket")
	}
	book.destroy(owner)
	if _, tracked := book.ticket(owner); tracked || filebridge.Check(second) == nil {
		t.Fatalf("destroying owner left tracked=%t secondLive=%t", tracked, filebridge.Check(second) == nil)
	}
}

func TestScreensMultiImportStreamFile(t *testing.T) {
	checkScratch := func(t *testing.T, dir string, want int) {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != want {
			t.Fatalf("scratch directory has %d entries, want %d: %v", len(entries), want, err)
		}
	}

	t.Run("copies ordered files", func(t *testing.T) {
		input, dir := t.TempDir(), t.TempDir()
		names, bodies := []string{"second.txt", "first.txt"}, []string{"two", "one"}
		paths := make([]string, len(names))
		for i, name := range names {
			paths[i] = filepath.Join(input, name)
			if err := os.WriteFile(paths[i], []byte(bodies[i]), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		dialogs := fileDialogs{chooseMultiple: func(string, nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
			return paths, nativeui.EffectCompleted
		}}
		w := newScreensWithFileDialogs(nativeframe.App{}, dir, func(work func() func()) { work()() }, nil, dialogs, nil)
		var statuses []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{MultiPick: pick}, func(result nativeui.FileResult) {
			statuses = append(statuses, result.Status)
		})
		if !slices.Equal(statuses, []nativeui.EffectStatus{nativeui.EffectCompleted}) || w.presenting != nil {
			t.Fatalf("got statuses %v, copy dialog %t", statuses, w.presenting != nil)
		}
		handles := transfer.BorrowMultiImport()
		if len(handles) != len(names) {
			t.Fatalf("borrowed %d handles, want %d", len(handles), len(names))
		}
		for i, handle := range handles {
			if err := os.Remove(paths[i]); err != nil {
				t.Fatal(err)
			}
			if info := handle.Info(); info.Name != names[i] || info.Size != int64(len(bodies[i])) {
				t.Fatalf("handle %d metadata: %+v", i, info)
			}
			reader, err := handle.Open()
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(reader)
			reader.Close()
			if err != nil || string(body) != bodies[i] {
				t.Fatalf("handle %d body %q, err %v", i, body, err)
			}
			handle.Close()
		}
		checkScratch(t, dir, 0)
	})

	t.Run("cleans scratch after a later file fails", func(t *testing.T) {
		input, dir := t.TempDir(), t.TempDir()
		first := filepath.Join(input, "first.txt")
		if err := os.WriteFile(first, []byte("one"), 0o600); err != nil {
			t.Fatal(err)
		}
		pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		dialogs := fileDialogs{chooseMultiple: func(string, nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
			return []string{first, filepath.Join(input, "missing.txt")}, nativeui.EffectCompleted
		}}
		w := newScreensWithFileDialogs(nativeframe.App{}, dir, func(work func() func()) { work()() }, nil, dialogs, nil)
		var statuses []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{MultiPick: pick}, func(result nativeui.FileResult) {
			statuses = append(statuses, result.Status)
		})
		if !slices.Equal(statuses, []nativeui.EffectStatus{nativeui.EffectFailed}) || w.presenting != nil {
			t.Fatalf("got statuses %v, copy dialog %t", statuses, w.presenting != nil)
		}
		if filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil {
			t.Fatal("failed multi-import left transfer live")
		}
		checkScratch(t, dir, 0)
	})

	t.Run("revoked while Open is showing", func(t *testing.T) {
		input, dir := t.TempDir(), t.TempDir()
		path := filepath.Join(input, "file.txt")
		if err := os.WriteFile(path, []byte("text"), 0o600); err != nil {
			t.Fatal(err)
		}
		pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		dialogs := fileDialogs{chooseMultiple: func(got string, _ nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
			filebridge.Release(got)
			return []string{path}, nativeui.EffectCompleted
		}}
		run := func(func() func()) { t.Fatal("revocation during Open started a copy") }
		w := newScreensWithFileDialogs(nativeframe.App{}, dir, run, nil, dialogs, nil)
		var statuses []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{MultiPick: pick}, func(result nativeui.FileResult) {
			statuses = append(statuses, result.Status)
		})
		if !slices.Equal(statuses, []nativeui.EffectStatus{nativeui.EffectCancelled}) || w.presenting != nil {
			t.Fatalf("got statuses %v, copy dialog %t", statuses, w.presenting != nil)
		}
		if filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil {
			t.Fatal("revocation during Open left transfer live")
		}
		checkScratch(t, dir, 0)
	})

	t.Run("revoked after copy before settlement", func(t *testing.T) {
		input, dir := t.TempDir(), t.TempDir()
		path := filepath.Join(input, "file.txt")
		if err := os.WriteFile(path, []byte("text"), 0o600); err != nil {
			t.Fatal(err)
		}
		pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		dialogs := fileDialogs{chooseMultiple: func(string, nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
			return []string{path}, nativeui.EffectCompleted
		}}
		run := func(work func() func()) {
			done := work()
			if filebridge.Check(id) != nil {
				t.Fatal("copy did not leave transfer live before revocation")
			}
			if runtime.GOOS == "windows" {
				checkScratch(t, dir, 1)
			}
			filebridge.Release(id)
			done()
		}
		w := newScreensWithFileDialogs(nativeframe.App{}, dir, run, nil, dialogs, nil)
		var statuses []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{MultiPick: pick}, func(result nativeui.FileResult) {
			statuses = append(statuses, result.Status)
		})
		if !slices.Equal(statuses, []nativeui.EffectStatus{nativeui.EffectCancelled}) || w.presenting != nil {
			t.Fatalf("got statuses %v, copy dialog %t", statuses, w.presenting != nil)
		}
		if filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil {
			t.Fatal("late revocation left transfer live")
		}
		checkScratch(t, dir, 0)
	})
}
