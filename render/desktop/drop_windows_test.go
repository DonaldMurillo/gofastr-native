package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"golang.org/x/sys/windows"
)

func TestWindowsFileDrop(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// Deliver real WM_DROPFILES messages to a hidden window. No shell
	// window, pointer movement, or foreground activation is needed.
	hwnd, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(wide("STATIC"))), 0, 0,
		0, 0, 0, 0, ^uintptr(2), 0, 0, 0) // HWND_MESSAGE
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer destroyWindow.Call(hwnd)
	var host fileDropHost
	wakes := 0
	host.attach(hwnd, func() { wakes++ })
	if host.hwnd != hwnd {
		t.Fatal("drop subclass did not attach")
	}
	defer host.close()

	dir, source := t.TempDir(), filepath.Join(t.TempDir(), "private-drop-source")
	if err := os.Mkdir(source, 0o700); err != nil {
		t.Fatal(err)
	}
	payload := strings.Repeat("file", files.MaxBytes/4+1)
	digest := sha256.Sum256([]byte(payload))
	large := filepath.Join(source, "Résumé.txt")
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	oversized := filepath.Join(source, "large.txt")
	wrongType := filepath.Join(source, "wrong.bin")
	write(large, payload)
	write(oversized, payload+"!")
	write(wrongType, "0000")

	var admissions []nativeui.Command
	var results []nativeui.Command
	var imported []string
	reject, invalid, cancel := false, false, false
	actions := map[string]nativeui.Handle{
		"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			if reject {
				return nativeui.Result{}, &nativeui.ActionError{Code: "forbidden", Message: "Import refused."}
			}
			if invalid {
				return nativeui.Result{Announcement: "Should not apply"}, nil
			}
			return nativeui.Result{Files: &nativeui.FileRequest{ID: "import", StreamPick: &files.StreamPick{
				Title: "Open", MaxBytes: int64(len(payload)), Extensions: []string{".txt"},
			}}}, nil
		},
		"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
		},
	}
	respond := map[string]nativeui.FileRespond{"import": func(_ context.Context, req nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
		if result.File != nil || result.Handle == nil {
			t.Fatal("continuation did not receive a stream handle")
		}
		defer result.Handle.Close()
		in, err := result.Handle.Open()
		if err != nil {
			return nativeui.Result{}, err
		}
		defer in.Close()
		hash := sha256.New()
		size, err := io.Copy(hash, in)
		if err != nil || size != int64(len(payload)) || result.Handle.Info().Name != filepath.Base(large) || !bytes.Equal(hash.Sum(nil), digest[:]) {
			t.Fatalf("stream length %d, metadata %+v, error %v", size, result.Handle.Info(), err)
		}
		imported = append(imported, req.Values["body"])
		return nativeui.Result{Announcement: "Imported"}, nil
	}}
	form := func(path string) nativeui.Route {
		return nativeui.Route{Path: path, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Files", FileDropAction: "import",
				Actions: []nativeui.Action{{ID: "import", Label: "Open", Primary: true}, {ID: "sheet", Label: "Sheet", Icon: nativeui.IconFile}},
				Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Kind: "multiline", Label: "Body"}},
					Draft: &nativeui.Draft{Key: path[1:]}}}, nil
		}, Actions: actions, Files: respond}
	}
	app, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Root", FileDropAction: "import", Actions: []nativeui.Action{{ID: "import", Label: "Open"}},
			List: &nativeui.List{Rows: []nativeui.Row{{ID: "row", Title: "Detail", Destination: "/detail"}}}}, nil
	}, Actions: actions, Files: respond}, form("/detail"), form("/sheet"))
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: drafts})
	if err != nil {
		t.Fatal(err)
	}
	binding := nativeframe.App{Name: "Files", ID: "dev.example.drop", Root: app.Root,
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(wire string) (string, error) {
			if strings.Contains(wire, filepath.Base(large)) || strings.Contains(wire, filepath.Base(source)) {
				t.Fatal("selected path or name crossed the command boundary")
			}
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(wire), &cmd); err != nil {
				t.Fatal(err)
			}
			switch cmd.Kind {
			case "action":
				if cmd.Action == "import" {
					admissions = append(admissions, cmd)
				}
			case "file-result":
				results = append(results, cmd)
			}
			return rt.CommandJSON(context.Background(), wire)
		}}
	h := &screensHarness{t: t}
	run := func(work func() func()) {
		done := work()
		if cancel && h.w.presenting != nil {
			cancel = false
			h.w.presenting.answer("cancel", nil)
		}
		done()
	}
	chooserCalls := 0
	h.w = newScreens(binding, dir, run, func(time.Duration, func()) func() bool { return func() bool { return true } },
		func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			chooserCalls++
			return "", nativeui.EffectCancelled
		}, nil)
	h.refresh()
	h.w.controller.OpenRow(0, 0)
	h.refresh()
	if len(h.s.fileDrops) != 2 {
		t.Fatalf("split has %d drop targets", len(h.s.fileDrops))
	}
	oldLeft := h.s.fileDrops[0].drop
	detail, _ := h.w.controller.State(1)
	const scale = dpiScale(1.25)
	publish := func() { host.publish(h.s.fileDrops, scale) }
	deliver := func() {
		t.Helper()
		event := host.take()
		if event.drop == nil {
			t.Fatal("native drop was not delivered")
		}
		event.drop(event.path)
		h.refresh()
	}
	drop := func(target int, paths ...string) {
		t.Helper()
		publish()
		box := h.s.fileDrops[target].box
		pt := scale.pixel(float64(box.Min.X+1), float64(box.Min.Y+1))
		sendDropFiles(t, hwnd, pt.X, pt.Y, false, paths...)
		deliver()
	}
	if !h.s.request("pane1-field-body") {
		t.Fatal("could not focus the detail editor")
	}
	h.typeInto("pane1-field-body", "draft")
	drop(1, large)
	if len(admissions) != 1 || !admissions[0].FileDrop || admissions[0].Instance != detail.Instance ||
		admissions[0].Revision != 1 || !slices.Equal(imported, []string{"draft"}) || chooserCalls != 0 {
		t.Fatalf("detail drop: admissions %v, imports %v, chooser calls %d", admissions, imported, chooserCalls)
	}
	if after, _ := h.w.controller.State(1); after.Instance != detail.Instance || !after.Dirty ||
		!maps.Equal(after.Values, map[string]string{"body": "draft"}) || h.s.focus != "pane1-field-body" {
		t.Fatalf("detail drop changed editor or focus: %+v, %q", after, h.s.focus)
	}
	publish()
	pt := scale.rect(h.s.fileDrops[1].box).Min
	sendDropFiles(t, hwnd, pt.X, pt.Y, false, large)
	sendDropFiles(t, hwnd, pt.X, pt.Y, false, oversized)
	h.typeInto("pane1-field-body", "edited after drop")
	deliver()
	oldLeft(large)
	if len(admissions) != 1 {
		t.Fatal("a drop for an older revision or a replaced instance was admitted")
	}
	left, _ := h.w.controller.State(0)
	drop(0, large)
	if len(admissions) != 2 || admissions[1].Instance != left.Instance {
		t.Fatal("drop in the left pane was routed to the focused pane")
	}

	underSheet := h.s.fileDrops[1].drop
	h.w.controller.Action(1, "sheet")
	h.refresh()
	if len(h.s.fileDrops) != 1 {
		t.Fatalf("modal sheet left %d active drop targets", len(h.s.fileDrops))
	}
	underSheet(large)
	if len(admissions) != 2 {
		t.Fatal("drop behind the modal sheet was admitted")
	}
	publish()
	sendDropFiles(t, hwnd, 1, 1, false, large)
	pt = scale.rect(h.s.fileDrops[0].box).Min
	sendDropFiles(t, hwnd, pt.X, pt.Y, true, large)
	if host.take().drop != nil {
		t.Fatal("drop outside the sheet or client area reached a target")
	}
	sheet, _ := h.w.controller.State(2)
	drop(0, large)
	if len(admissions) != 3 || admissions[2].Instance != sheet.Instance {
		t.Fatal("sheet drop was routed to an underlying pane")
	}

	for _, paths := range [][]string{{large, oversized}, {source}, {oversized}, {wrongType}, {"relative.txt"}, {"\\\\.\\NUL"}} {
		drop(0, paths...)
		if results[len(results)-1].FileResult.Status != nativeui.EffectFailed {
			t.Fatalf("invalid drop returned %+v", results[len(results)-1].FileResult)
		}
	}
	cancel = true
	drop(0, large)
	if results[len(results)-1].FileResult.Status != nativeui.EffectCancelled || len(imported) != 3 {
		t.Fatal("cancelled drop ran its continuation")
	}
	before := len(results)
	reject = true
	drop(0, large)
	reject, invalid = false, true
	drop(0, large)
	invalid = false
	if len(results) != before || chooserCalls != 0 || h.w.controller.Busy() {
		t.Fatal("a rejected or incompatible action started a file task")
	}
	h.w.controller.Action(2, "import")
	if chooserCalls != 1 || admissions[len(admissions)-1].FileDrop ||
		results[len(results)-1].FileResult.Status != nativeui.EffectCancelled {
		t.Fatal("the ordinary Open action did not use the picker")
	}
	for _, cmd := range results {
		if cmd.FileResult.File != nil || filebridge.Check(cmd.FileID) == nil {
			t.Fatal("a stream returned file data or retained its transfer after settlement")
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("imports left scratch files: %v, %v", entries, err)
	}
	if wakes != len(admissions) {
		t.Fatalf("got %d native wakes for %d admissions including picker and stale drop", wakes, len(admissions))
	}
}

func sendDropFiles(t *testing.T, hwnd uintptr, x, y int, nonClient bool, paths ...string) {
	t.Helper()
	const headerBytes = 20 // DROPFILES: offset, POINT, fNC, fWide
	data := []uint16{headerBytes, 0, uint16(x), uint16(x >> 16), uint16(y), uint16(y >> 16), uint16(flag(nonClient)), 0, 1, 0}
	for _, path := range paths {
		wide, err := windows.UTF16FromString(path)
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, wide...)
	}
	data = append(data, 0)
	size := uintptr(len(data)) * 2
	handle, _, err := kernel32.NewProc("GlobalAlloc").Call(2, size) // GMEM_MOVEABLE
	if handle == 0 {
		t.Fatal(err)
	}
	free := kernel32.NewProc("GlobalFree")
	address, _, err := kernel32.NewProc("GlobalLock").Call(handle)
	if address == 0 {
		free.Call(handle)
		t.Fatal(err)
	}
	var written uintptr
	writeErr := windows.WriteProcessMemory(windows.CurrentProcess(), address, (*byte)(unsafe.Pointer(&data[0])), size, &written)
	kernel32.NewProc("GlobalUnlock").Call(handle)
	if writeErr != nil {
		free.Call(handle)
		t.Fatal(writeErr)
	}
	sendMessage.Call(hwnd, wmDropFiles, handle, 0)
	if remaining, _, _ := kernel32.NewProc("GlobalSize").Call(handle); remaining != 0 {
		free.Call(handle)
		t.Fatal("Windows drop handle was not released")
	}
}
