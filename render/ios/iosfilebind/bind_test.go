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

func TestSingleStreamLifecycle(t *testing.T) {
	id := t.Name() + "/import"
	dir := t.TempDir()
	task := filebridge.ClaimImport(id, 16, func(string, string) error { return nil })
	defer Release(id)

	if err := Check(id); err != nil {
		t.Fatalf("Check(active): %v", err)
	}
	if err := BeginImport(id, dir, "note.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := WriteImport(id, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := FinishImport(id); err != nil {
		t.Fatal(err)
	}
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
		if err != nil {
			t.Fatalf("ReadExport: %v", err)
		}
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
	if err := FinishMultiImport(""); !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("empty id err = %v, want %v", err, filebridge.ErrUnavailable)
	}
	if err := FinishMultiImport("unclaimed-ios-multi-id"); !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("unclaimed id err = %v, want %v", err, filebridge.ErrUnavailable)
	}

	id := t.Name() + "/happy"
	dir := t.TempDir()
	task := filebridge.ClaimMultiImport(id, 3, 8, 12, func(string, string) error { return nil })
	defer Release(id)

	// Finishing before any file is imported must fail.
	if err := FinishMultiImport(id); !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("empty batch FinishMultiImport err = %v, want %v", err, filebridge.ErrUnavailable)
	}

	if err := BeginImport(id, dir, "second.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := WriteImport(id, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	// Finishing while a file is still open must fail.
	if err := FinishMultiImport(id); !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("open file FinishMultiImport err = %v, want %v", err, filebridge.ErrUnavailable)
	}
	if err := FinishImport(id); err != nil {
		t.Fatal(err)
	}

	// 0-byte file in the same batch.
	if err := BeginImport(id, dir, "empty.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := FinishImport(id); err != nil {
		t.Fatal(err)
	}

	if err := BeginImport(id, dir, "first.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := WriteImport(id, []byte("world")); err != nil {
		t.Fatal(err)
	}
	if err := FinishImport(id); err != nil {
		t.Fatal(err)
	}

	if err := FinishMultiImport(id); err != nil {
		t.Fatalf("FinishMultiImport: %v", err)
	}
	// Calling FinishMultiImport twice must fail.
	if err := FinishMultiImport(id); !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("second FinishMultiImport err = %v, want %v", err, filebridge.ErrUnavailable)
	}

	handles := task.BorrowMultiImport()
	if len(handles) != 3 {
		t.Fatalf("borrowed %d handles, want 3", len(handles))
	}
	if !task.SettleMultiImport(id) {
		t.Fatal("SettleMultiImport returned false")
	}
	defer func() {
		for _, h := range handles {
			h.Close()
		}
	}()

	want := []struct {
		name string
		data string
	}{
		{"second.txt", "hello"},
		{"empty.txt", ""},
		{"first.txt", "world"},
	}
	for i, w := range want {
		if got := handles[i].Info().Name; got != w.name {
			t.Fatalf("handle[%d].Name = %q, want %q", i, got, w.name)
		}
		r, err := handles[i].Open()
		if err != nil {
			t.Fatalf("handle[%d].Open: %v", i, err)
		}
		got, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatalf("handle[%d] read: %v", i, err)
		}
		if string(got) != w.data {
			t.Fatalf("handle[%d] data = %q, want %q", i, got, w.data)
		}
	}

	// Cancellation rejects FinishMultiImport and Release discards snapshots.
	cancelledID := t.Name() + "/cancelled"
	cancelledTask := filebridge.ClaimMultiImport(cancelledID, 2, 8, 12, func(string, string) error { return nil })
	if err := BeginImport(cancelledID, dir, "one.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := WriteImport(cancelledID, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	if err := FinishImport(cancelledID); err != nil {
		t.Fatal(err)
	}
	Cancel(cancelledID)
	if err := FinishMultiImport(cancelledID); !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("cancelled FinishMultiImport err = %v, want %v", err, filebridge.ErrUnavailable)
	}
	if got := cancelledTask.BorrowMultiImport(); got != nil {
		t.Fatalf("cancelled task borrowed handles: %v", got)
	}
	Release(cancelledID)

	// Revocation via Release after FinishImport rejects FinishMultiImport.
	revokedID := t.Name() + "/revoked"
	revokedTask := filebridge.ClaimMultiImport(revokedID, 2, 8, 12, func(string, string) error { return nil })
	if err := BeginImport(revokedID, dir, "one.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := FinishImport(revokedID); err != nil {
		t.Fatal(err)
	}
	Release(revokedID)
	if err := FinishMultiImport(revokedID); !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("revoked FinishMultiImport err = %v, want %v", err, filebridge.ErrUnavailable)
	}
	if got := revokedTask.BorrowMultiImport(); got != nil {
		t.Fatalf("revoked task borrowed handles: %v", got)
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
		Actions: map[string]nativeui.Handle{
			"multi": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "multi", MultiPick: &pick}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"multi": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
				calls++
				return nativeui.Result{Announcement: "Imported"}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := rt.Handle(t.Context(), nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "hello",
		Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "uikit",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable,
				nativeui.CapabilityEditor:     nativeui.SupportAvailable,
				nativeui.CapabilityFiles:      nativeui.SupportAvailable,
			},
			Operations: map[nativeui.Capability][]string{
				nativeui.CapabilityFiles: {nativeui.FileStreamOperation, nativeui.FileMultiImportOperation},
			},
		},
	})
	if hello.Error != nil {
		t.Fatalf("hello failed: %+v", hello.Error)
	}
	opened := rt.Handle(t.Context(), nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: "/",
	})
	if opened.Error != nil {
		t.Fatalf("open failed: %+v", opened.Error)
	}
	if reply := rt.Handle(t.Context(), nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "action", Connection: hello.Connection,
		Instance: opened.Instance, RequestID: "act-1", Action: "multi",
	}); reply.Error != nil {
		t.Fatalf("action failed: %+v", reply.Error)
	}
	issued := rt.Handle(t.Context(), nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "complete", Connection: hello.Connection,
		Instance: opened.Instance, RequestID: "act-1",
	})
	if issued.Error != nil || issued.FileID == "" {
		t.Fatalf("complete did not issue fileId: %+v", issued)
	}
	id := issued.FileID
	defer Release(id)

	// Finish one file, then leave a second file open without calling FinishImport.
	if err := BeginImport(id, dir, "first.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := WriteImport(id, []byte("ok")); err != nil {
		t.Fatal(err)
	}
	if err := FinishImport(id); err != nil {
		t.Fatal(err)
	}
	if err := BeginImport(id, dir, "open.txt", "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := WriteImport(id, []byte("part")); err != nil {
		t.Fatal(err)
	}
	if err := FinishMultiImport(id); !errors.Is(err, filebridge.ErrUnavailable) {
		t.Fatalf("FinishMultiImport while file open err = %v, want %v", err, filebridge.ErrUnavailable)
	}
	// Attempting settlement must fail with validation and invoke zero continuation calls.
	settled := rt.Handle(t.Context(), nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "file-result", Connection: hello.Connection,
		Instance: opened.Instance, RequestID: "res-1", FileID: id,
		FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted},
	})
	if settled.Error == nil || settled.Error.Code != "validation" {
		t.Fatalf("unfinished settlement = %+v, want validation error", settled)
	}
	if calls != 0 {
		t.Fatalf("continuation calls = %d, want 0", calls)
	}
	// Release cleans up the transfer and leaves no scratch files behind.
	Release(id)
	if Check(id) == nil {
		t.Fatal("transfer survived Release")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("scratch directory retained files: %v, %v", entries, err)
	}
}

func TestMultiImportRejectsLimitsAndCounts(t *testing.T) {
	t.Run("per-file byte limit", func(t *testing.T) {
		dir := t.TempDir()
		id := t.Name()
		task := filebridge.ClaimMultiImport(id, 2, 4, 8, func(string, string) error { return nil })
		defer Release(id)

		if err := BeginImport(id, dir, "big.txt", "text/plain"); err != nil {
			t.Fatal(err)
		}
		if err := WriteImport(id, []byte("12345")); err == nil {
			t.Fatal("WriteImport accepted chunk exceeding per-file limit")
		}
		if err := FinishMultiImport(id); !errors.Is(err, filebridge.ErrUnavailable) {
			t.Fatalf("FinishMultiImport after per-file limit err = %v, want %v", err, filebridge.ErrUnavailable)
		}
		if task.BorrowMultiImport() != nil {
			t.Fatal("failed transfer yielded handles")
		}
		Release(id)
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("scratch directory retained files: %v, %v", entries, err)
		}
	})

	t.Run("combined byte limit", func(t *testing.T) {
		dir := t.TempDir()
		id := t.Name()
		task := filebridge.ClaimMultiImport(id, 3, 5, 6, func(string, string) error { return nil })
		defer Release(id)

		if err := BeginImport(id, dir, "a.txt", "text/plain"); err != nil {
			t.Fatal(err)
		}
		if err := WriteImport(id, []byte("1234")); err != nil {
			t.Fatal(err)
		}
		if err := FinishImport(id); err != nil {
			t.Fatal(err)
		}
		if err := BeginImport(id, dir, "b.txt", "text/plain"); err != nil {
			t.Fatal(err)
		}
		if err := WriteImport(id, []byte("567")); err == nil {
			t.Fatal("WriteImport accepted bytes exceeding combined limit")
		}
		if err := FinishMultiImport(id); !errors.Is(err, filebridge.ErrUnavailable) {
			t.Fatalf("FinishMultiImport after combined limit err = %v, want %v", err, filebridge.ErrUnavailable)
		}
		if task.BorrowMultiImport() != nil {
			t.Fatal("failed transfer yielded handles")
		}
		Release(id)
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("scratch directory retained files: %v, %v", entries, err)
		}
	})

	t.Run("file count limit", func(t *testing.T) {
		dir := t.TempDir()
		id := t.Name()
		task := filebridge.ClaimMultiImport(id, 1, 8, 16, func(string, string) error { return nil })
		defer Release(id)

		if err := BeginImport(id, dir, "one.txt", "text/plain"); err != nil {
			t.Fatal(err)
		}
		if err := FinishImport(id); err != nil {
			t.Fatal(err)
		}
		if err := BeginImport(id, dir, "two.txt", "text/plain"); err == nil {
			t.Fatal("BeginImport accepted file beyond MaxFiles")
		}
		if err := FinishMultiImport(id); !errors.Is(err, filebridge.ErrUnavailable) {
			t.Fatalf("FinishMultiImport after over-count err = %v, want %v", err, filebridge.ErrUnavailable)
		}
		if task.BorrowMultiImport() != nil {
			t.Fatal("over-count transfer yielded handles")
		}
		Release(id)
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("scratch directory retained files: %v, %v", entries, err)
		}
	})
}
