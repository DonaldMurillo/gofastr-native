package iosfilebind

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantUnavailable(t *testing.T, err error, label string) {
	t.Helper()
	if !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("%s err = %v, want %v", label, err, filebridge.ErrUnavailable)
	}
}

func assertScratchEmpty(t *testing.T, dir string) {
	t.Helper()
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("scratch directory retained files: %v, %v", entries, err)
	}
}

func importFile(t *testing.T, id, dir, name, data string) {
	t.Helper()
	must(t, BeginImport(id, dir, name, "text/plain"))
	if data != "" {
		must(t, WriteImport(id, []byte(data)))
	}
	must(t, FinishImport(id))
}

func TestSingleStreamLifecycle(t *testing.T) {
	id, dir := t.Name()+"/import", t.TempDir()
	task := filebridge.ClaimImport(id, 16, func(string, string) error { return nil })
	defer Release(id)

	must(t, Check(id))
	importFile(t, id, dir, "note.txt", "hello")
	handle := task.TakeImport()
	if handle == nil {
		t.Fatal("single import handle was not published")
	}
	defer handle.Close()
	if handle.Info().Name != "note.txt" || handle.Info().Size != 5 {
		t.Fatalf("unexpected handle info: %+v", handle.Info())
	}

	exportID := t.Name() + "/export"
	exportTask := filebridge.ClaimExport(exportID, func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("exported-bytes")), nil
	})
	defer Release(exportID)
	var out strings.Builder
	for {
		chunk, err := ReadExport(exportID)
		must(t, err)
		if len(chunk) == 0 {
			break
		}
		out.Write(chunk)
	}
	if out.String() != "exported-bytes" || !exportTask.ExportReady() {
		t.Fatalf("export = %q, ready = %v", out.String(), exportTask.ExportReady())
	}
}

func TestFinishMultiImportLifecycle(t *testing.T) {
	wantUnavailable(t, FinishMultiImport(""), "empty id")
	wantUnavailable(t, FinishMultiImport("unclaimed-ios-multi-id"), "unclaimed id")

	id, dir := t.Name()+"/happy", t.TempDir()
	task := filebridge.ClaimMultiImport(id, 3, 8, 12, func(string, string) error { return nil })
	defer Release(id)
	wantUnavailable(t, FinishMultiImport(id), "empty batch")

	must(t, BeginImport(id, dir, "second.txt", "text/plain"))
	must(t, WriteImport(id, []byte("hello")))
	wantUnavailable(t, FinishMultiImport(id), "open file")
	must(t, FinishImport(id))
	importFile(t, id, dir, "empty.txt", "")
	importFile(t, id, dir, "first.txt", "world")
	must(t, FinishMultiImport(id))
	wantUnavailable(t, FinishMultiImport(id), "second FinishMultiImport")

	handles := task.BorrowMultiImport()
	if len(handles) != 3 || !task.SettleMultiImport(id) {
		t.Fatalf("borrowed %d handles / settle failed", len(handles))
	}
	defer func() {
		for _, h := range handles {
			h.Close()
		}
	}()
	for i, w := range []struct{ name, data string }{{"second.txt", "hello"}, {"empty.txt", ""}, {"first.txt", "world"}} {
		if got := handles[i].Info().Name; got != w.name {
			t.Fatalf("handle[%d].Name = %q, want %q", i, got, w.name)
		}
		r, err := handles[i].Open()
		must(t, err)
		got, err := io.ReadAll(r)
		r.Close()
		must(t, err)
		if string(got) != w.data {
			t.Fatalf("handle[%d] data = %q, want %q", i, got, w.data)
		}
	}

	for _, tc := range []struct {
		suffix, data string
		cancel       bool
	}{{"/cancelled", "abc", true}, {"/revoked", "", false}} {
		cid := t.Name() + tc.suffix
		ctask := filebridge.ClaimMultiImport(cid, 2, 8, 12, func(string, string) error { return nil })
		importFile(t, cid, dir, "one.txt", tc.data)
		if tc.cancel {
			Cancel(cid)
		} else {
			Release(cid)
		}
		wantUnavailable(t, FinishMultiImport(cid), tc.suffix)
		if got := ctask.BorrowMultiImport(); got != nil {
			t.Fatalf("%s borrowed handles: %v", tc.suffix, got)
		}
		if tc.cancel {
			Release(cid)
		}
	}
}

func TestFinishMultiImportRejectsUnfinishedFileAndCleansScratch(t *testing.T) {
	dir := t.TempDir()
	pick := files.MultiPick{Title: "Choose files", Extensions: []string{".txt"}, MaxFiles: 3, MaxBytes: 8, MaxTotalBytes: 16}
	var calls int
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Files", Text: "Files", Actions: []nativeui.Action{{ID: "multi", Label: "Import"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"multi": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Files: &nativeui.FileRequest{ID: "multi", MultiPick: &pick}}, nil
		}},
		Files: map[string]nativeui.FileRespond{"multi": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
			calls++
			return nativeui.Result{Announcement: "Imported"}, nil
		}},
	})
	must(t, err)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	must(t, err)
	hello := rt.Handle(t.Context(), nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "hello",
		Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "uikit",
			Capabilities: map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityFiles: nativeui.SupportAvailable},
			Operations:   map[nativeui.Capability][]string{nativeui.CapabilityFiles: {nativeui.FileStreamOperation, nativeui.FileMultiImportOperation}},
		},
	})
	if hello.Error != nil {
		t.Fatalf("hello failed: %+v", hello.Error)
	}
	opened := rt.Handle(t.Context(), nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: "/"})
	if opened.Error != nil {
		t.Fatalf("open failed: %+v", opened.Error)
	}
	if r := rt.Handle(t.Context(), nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "act-1", Action: "multi"}); r.Error != nil {
		t.Fatalf("action failed: %+v", r.Error)
	}
	issued := rt.Handle(t.Context(), nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: "act-1"})
	if issued.Error != nil || issued.FileID == "" {
		t.Fatalf("complete did not issue fileId: %+v", issued)
	}
	id := issued.FileID
	defer Release(id)

	importFile(t, id, dir, "first.txt", "ok")
	must(t, BeginImport(id, dir, "open.txt", "text/plain"))
	must(t, WriteImport(id, []byte("part")))
	wantUnavailable(t, FinishMultiImport(id), "FinishMultiImport while file open")

	settled := rt.Handle(t.Context(), nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "file-result", Connection: hello.Connection, Instance: opened.Instance,
		RequestID: "res-1", FileID: id, FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted},
	})
	if settled.Error == nil || settled.Error.Code != "validation" || calls != 0 {
		t.Fatalf("unfinished settlement = %+v, calls = %d", settled, calls)
	}
	Release(id)
	if Check(id) == nil {
		t.Fatal("transfer survived Release")
	}
	assertScratchEmpty(t, dir)
}

func TestMultiImportRejectsLimitsAndCounts(t *testing.T) {
	cases := []struct {
		name               string
		maxFiles           int
		maxBytes, maxTotal int64
		run                func(t *testing.T, id, dir string)
	}{
		{"per-file byte limit", 2, 4, 8, func(t *testing.T, id, dir string) {
			must(t, BeginImport(id, dir, "big.txt", "text/plain"))
			if WriteImport(id, []byte("12345")) == nil {
				t.Fatal("WriteImport accepted chunk exceeding per-file limit")
			}
		}},
		{"combined byte limit", 3, 5, 6, func(t *testing.T, id, dir string) {
			importFile(t, id, dir, "a.txt", "1234")
			must(t, BeginImport(id, dir, "b.txt", "text/plain"))
			if WriteImport(id, []byte("567")) == nil {
				t.Fatal("WriteImport accepted bytes exceeding combined limit")
			}
		}},
		{"file count limit", 1, 8, 16, func(t *testing.T, id, dir string) {
			importFile(t, id, dir, "one.txt", "")
			if BeginImport(id, dir, "two.txt", "text/plain") == nil {
				t.Fatal("BeginImport accepted file beyond MaxFiles")
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, id := t.TempDir(), t.Name()
			task := filebridge.ClaimMultiImport(id, tc.maxFiles, tc.maxBytes, tc.maxTotal, func(string, string) error { return nil })
			defer Release(id)
			tc.run(t, id, dir)
			wantUnavailable(t, FinishMultiImport(id), tc.name)
			if task.BorrowMultiImport() != nil {
				t.Fatal("failed transfer yielded handles")
			}
			Release(id)
			assertScratchEmpty(t, dir)
		})
	}
}
