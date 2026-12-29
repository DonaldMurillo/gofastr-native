package nativeui

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

func stageScanPDF(t *testing.T, transfer, dir string, data []byte, finish bool) {
	t.Helper()
	if err := filebridge.BeginImport(transfer, dir, "scan.pdf", "application/pdf"); err != nil {
		t.Fatal(err)
	}
	if len(data) > 0 {
		if err := filebridge.WriteImport(transfer, data); err != nil {
			t.Fatal(err)
		}
	}
	if finish {
		if err := filebridge.FinishImport(transfer); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDocumentScanAdmission(t *testing.T) {
	scan := &files.DocumentScan{MaxPages: 2, MaxBytes: 128}
	req := FileRequest{ID: "scan", DocumentScan: scan}
	if _, reply := openStreamFixture(t, false, req, nil); reply.Error == nil || reply.Error.Code != "unsupported" || reply.FileID != "" {
		t.Fatalf("stream-only renderer admitted document scanning: %+v", reply)
	}
	if _, err := Negotiate(*multiFileHello("android", FileDocumentScanOperation)); err == nil {
		t.Fatal("document scanning negotiated without streams")
	}
	unavail := *multiFileHello("android", FileStreamOperation, FileDocumentScanOperation)
	unavail.Capabilities[CapabilityFiles] = SupportUnavailable
	if _, err := Negotiate(unavail); err == nil {
		t.Fatal("document scanning negotiated with files unavailable")
	}
	if c, err := Negotiate(*multiFileHello("android", FileStreamOperation, FileDocumentScanOperation)); err != nil || c.OperationSupport(CapabilityFiles, FileDocumentScanOperation) != SupportAvailable {
		t.Fatalf("valid document scan negotiation failed: %+v, %v", c, err)
	}
	for _, invalid := range []FileRequest{
		{DocumentScan: scan, StreamPick: &files.StreamPick{Title: "Open file", MaxBytes: 128}},
		{DocumentScan: scan, Pick: &files.Pick{Title: "Open file", MaxBytes: 128}},
		{DocumentScan: scan, MultiPick: &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 128, MaxTotalBytes: 256}},
		{DocumentScan: &files.DocumentScan{MaxPages: 0, MaxBytes: 128}},
		{DocumentScan: &files.DocumentScan{MaxPages: -1, MaxBytes: 128}},
		{DocumentScan: &files.DocumentScan{MaxPages: files.MaxScanPages + 1, MaxBytes: 128}},
		{DocumentScan: &files.DocumentScan{MaxPages: 2}},
		{DocumentScan: &files.DocumentScan{MaxPages: 2, MaxBytes: -1}},
		{DocumentScan: &files.DocumentScan{MaxPages: 2, MaxBytes: files.MaxScanBytes + 1}},
	} {
		if _, reply := openStreamFixture(t, false, invalid, nil, FileDocumentScanOperation); reply.Error == nil || reply.FileID != "" {
			t.Fatalf("invalid scan reached the renderer: %+v", reply)
		}
	}
	app := &App{}
	route := Route{Files: map[string]FileRespond{"scan": func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil }}}
	for _, bad := range []struct {
		r        Route
		res      Result
		explicit bool
	}{
		{route, Result{Files: &req}, false},
		{route, Result{Files: &req, Saved: &SavedState{Route: "/"}}, true},
		{route, Result{Files: &req, ClearDraft: true}, true},
		{route, Result{Files: &req, Navigation: &Navigation{Kind: "pop"}}, true},
		{route, Result{Files: &req, Share: "text"}, true},
		{Route{}, Result{Files: &req}, true},
	} {
		if _, err := app.commandResult(t.Context(), bad.r, bad.res, nil, bad.explicit); err == nil {
			t.Fatalf("invalid scan result accepted: %+v", bad.res)
		}
	}
}

func TestDocumentScanSettlement(t *testing.T) {
	const pdf = "%PDF-1.4\n1 0 obj\n<<>>\nendobj\n%%EOF\n"
	wantAnnouncement := map[EffectStatus]string{
		EffectCompleted: "Scan received", EffectCancelled: "Scan cancelled", EffectDenied: "Camera access was denied",
		EffectUnsupported: "No camera app is available for scanning", EffectFailed: "Could not create the scanned PDF",
	}
	for _, status := range []EffectStatus{EffectCompleted, EffectCancelled, EffectDenied, EffectUnsupported, EffectFailed} {
		t.Run(string(status), func(t *testing.T) {
			dir, calls := t.TempDir(), 0
			f, issued := openStreamFixture(t, false, FileRequest{DocumentScan: &files.DocumentScan{MaxPages: 2, MaxBytes: 128}}, func(_ context.Context, _ Request, result FileResult) (Result, error) {
				calls++
				if result.Status != EffectCompleted || result.Handle == nil || result.File != nil || result.Handles != nil {
					t.Fatalf("incorrect scan outcome: %+v", result)
				}
				defer result.Handle.Close()
				if info := result.Handle.Info(); info.Name != "scan.pdf" || info.MediaType != "application/pdf" || info.Size != int64(len(pdf)) {
					t.Fatalf("incorrect scan metadata: %+v", info)
				}
				reader, err := result.Handle.Open()
				if err != nil {
					t.Fatal(err)
				}
				defer reader.Close()
				if data, err := io.ReadAll(reader); err != nil || string(data) != pdf {
					t.Fatalf("read scanned snapshot: %q, %v", data, err)
				}
				return Result{Announcement: "Scan received"}, nil
			}, FileDocumentScanOperation)
			if issued.Error != nil || f.transfer == "" {
				t.Fatalf("scan was not issued: %+v", issued)
			}
			if filebridge.BeginImport(f.transfer, dir, "other.pdf", "application/pdf") == nil || filebridge.BeginImport(f.transfer, dir, "scan.pdf", "image/jpeg") == nil {
				t.Fatal("non-canonical scan filename or media type accepted")
			}
			finished := f.result("finished", FileResult{Status: EffectCompleted})
			assertAudioErrCode(t, f.send(finished), "validation", "empty transfer")
			stageScanPDF(t, f.transfer, dir, []byte(pdf), status == EffectCompleted)
			settled := f.result("settled", FileResult{Status: status})
			for range 2 {
				if r := f.send(settled); r.Error != nil || r.Response == nil || r.Response.Announcement != wantAnnouncement[status] {
					t.Fatalf("scan settlement = %+v, want %q", r, wantAnnouncement[status])
				}
			}
			assertAudioErrCode(t, f.send(finished), "invalid_request", "late callback")
			if calls > 1 || (calls == 1) != (status == EffectCompleted) {
				t.Fatalf("continuation ran %d times for %s", calls, status)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 || !errors.Is(filebridge.Check(f.transfer), filebridge.ErrUnavailable) {
				t.Fatalf("private transfer survived settlement: %v, %v", entries, err)
			}
		})
	}
}

func TestDocumentScanRejectsInvalidPDFPayloadAndEnforcesLimit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload []byte
	}{{"empty", nil}, {"not pdf", []byte("plain text, not a pdf")}, {"short header", []byte("%PDF")}} {
		t.Run(tc.name, func(t *testing.T) {
			dir, calls := t.TempDir(), 0
			f, issued := openStreamFixture(t, false, FileRequest{DocumentScan: &files.DocumentScan{MaxPages: 2, MaxBytes: 128}}, func(_ context.Context, _ Request, r FileResult) (Result, error) {
				calls++
				if r.Handle != nil {
					r.Handle.Close()
				}
				return Result{}, nil
			}, FileDocumentScanOperation)
			if issued.Error != nil || f.transfer == "" {
				t.Fatalf("scan was not issued: %+v", issued)
			}
			stageScanPDF(t, f.transfer, dir, tc.payload, true)
			assertAudioErrCode(t, f.send(f.result("bad", FileResult{Status: EffectCompleted})), "validation", "invalid PDF")
			if calls != 0 {
				t.Fatalf("continuation ran %d times for invalid PDF", calls)
			}
			if r := f.send(f.result("failed", FileResult{Status: EffectFailed})); r.Error != nil || r.Response == nil || r.Response.Announcement != "Could not create the scanned PDF" {
				t.Fatalf("failed fallback settlement: %+v", r)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 || !errors.Is(filebridge.Check(f.transfer), filebridge.ErrUnavailable) {
				t.Fatalf("private transfer survived failure: %v, %v", entries, err)
			}
		})
	}

	t.Run("byte limit", func(t *testing.T) {
		dir := t.TempDir()
		f, issued := openStreamFixture(t, false, FileRequest{DocumentScan: &files.DocumentScan{MaxPages: 2, MaxBytes: 16}}, nil, FileDocumentScanOperation)
		if issued.Error != nil || f.transfer == "" {
			t.Fatalf("scan was not issued: %+v", issued)
		}
		if err := filebridge.BeginImport(f.transfer, dir, "scan.pdf", "application/pdf"); err != nil {
			t.Fatal(err)
		}
		if filebridge.WriteImport(f.transfer, []byte("%PDF-1.4\n0123456789abcdef")) == nil || filebridge.FinishImport(f.transfer) == nil {
			t.Fatal("oversized PDF write or FinishImport succeeded")
		}
		if r := f.send(f.result("failed", FileResult{Status: EffectFailed})); r.Error != nil {
			t.Fatalf("failed settlement: %+v", r)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("scratch file survived oversized write: %v, %v", entries, err)
		}
	})

	t.Run("continuation failure closes handle", func(t *testing.T) {
		dir := t.TempDir()
		var leaked *files.Handle
		f, issued := openStreamFixture(t, false, FileRequest{DocumentScan: &files.DocumentScan{MaxPages: 2, MaxBytes: 128}}, func(_ context.Context, _ Request, r FileResult) (Result, error) {
			leaked = r.Handle
			return Result{}, &ActionError{Code: "validation", Message: "Rejected in app"}
		}, FileDocumentScanOperation)
		if issued.Error != nil || f.transfer == "" {
			t.Fatalf("scan was not issued: %+v", issued)
		}
		stageScanPDF(t, f.transfer, dir, []byte("%PDF-1.4\n%%EOF\n"), true)
		assertAudioErrCode(t, f.send(f.result("settled", FileResult{Status: EffectCompleted})), "validation", "rejected continuation")
		if leaked == nil {
			t.Fatal("handle was not passed to continuation")
		}
		if _, err := leaked.Open(); !errors.Is(err, files.ErrRevoked) {
			t.Fatalf("failed continuation handle was not revoked: %v", err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("scratch file survived continuation failure: %v, %v", entries, err)
		}
	})

	t.Run("protected screen lock revokes transfer", func(t *testing.T) {
		dir, calls := t.TempDir(), 0
		f, issued := openStreamFixture(t, true, FileRequest{DocumentScan: &files.DocumentScan{MaxPages: 2, MaxBytes: 128}}, func(_ context.Context, _ Request, r FileResult) (Result, error) {
			calls++
			if r.Handle != nil {
				r.Handle.Close()
			}
			return Result{}, nil
		}, FileDocumentScanOperation)
		if issued.Error != nil || f.transfer == "" {
			t.Fatalf("scan was not issued: %+v", issued)
		}
		stageScanPDF(t, f.transfer, dir, []byte("%PDF-1.4\n%%EOF\n"), true)
		if locked := f.send(Command{Kind: "lock", Connection: f.connection}); locked.Error != nil {
			t.Fatalf("lock failed: %+v", locked)
		}
		if r := f.send(f.result("after-lock", FileResult{Status: EffectCompleted})); r.Error == nil || calls != 0 {
			t.Fatalf("locked session accepted scan result: %+v (calls=%d)", r, calls)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 || !errors.Is(filebridge.Check(f.transfer), filebridge.ErrUnavailable) {
			t.Fatalf("transfer survived privacy lock: %v, %v", entries, err)
		}
	})
}
