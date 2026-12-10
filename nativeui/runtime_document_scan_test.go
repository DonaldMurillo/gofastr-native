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

func TestDocumentScanAdmission(t *testing.T) {
	scan := &files.DocumentScan{MaxPages: 2, MaxBytes: 128}
	request := FileRequest{ID: "scan", DocumentScan: scan}
	if _, reply := openStreamFixture(t, false, request, nil); reply.Error == nil || reply.Error.Code != "unsupported" || reply.FileID != "" {
		t.Fatalf("stream-only renderer admitted document scanning: %+v", reply)
	}
	if _, err := Negotiate(Hello{Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportAvailable},
		Operations:   map[Capability][]string{CapabilityFiles: {FileDocumentScanOperation}},
	}); err == nil {
		t.Fatal("document scanning negotiated without streams")
	}
	if _, err := Negotiate(Hello{Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportUnavailable},
		Operations:   map[Capability][]string{CapabilityFiles: {FileStreamOperation, FileDocumentScanOperation}},
	}); err == nil {
		t.Fatal("document scanning negotiated with files unavailable")
	}
	contract, err := Negotiate(Hello{Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportAvailable},
		Operations:   map[Capability][]string{CapabilityFiles: {FileStreamOperation, FileDocumentScanOperation}},
	})
	if err != nil || contract.OperationSupport(CapabilityFiles, FileDocumentScanOperation) != SupportAvailable {
		t.Fatalf("valid document scan negotiation failed: %+v, %v", contract, err)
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
	if _, err := app.result(t.Context(), route, Result{Files: &request}, nil, false); err == nil {
		t.Fatal("scan issued by a continuation instead of an explicit action")
	}
	if _, err := app.result(t.Context(), route, Result{Files: &request, Saved: &SavedState{Route: "/"}}, nil, true); err == nil {
		t.Fatal("scan issued by an action that saves the screen")
	}
	if _, err := app.result(t.Context(), route, Result{Files: &request, ClearDraft: true}, nil, true); err == nil {
		t.Fatal("scan issued by an action that clears the draft")
	}
	if _, err := app.result(t.Context(), route, Result{Files: &request, Navigation: &Navigation{Kind: "pop"}}, nil, true); err == nil {
		t.Fatal("scan issued alongside navigation")
	}
	if _, err := app.result(t.Context(), route, Result{Files: &request, Share: "text"}, nil, true); err == nil {
		t.Fatal("scan issued alongside share")
	}
	if _, err := app.result(t.Context(), Route{}, Result{Files: &request}, nil, true); err == nil {
		t.Fatal("scan issued without a registered continuation")
	}
}

func TestDocumentScanSettlement(t *testing.T) {
	const pdf = "%PDF-1.4\n1 0 obj\n<<>>\nendobj\n%%EOF\n"
	wantAnnouncement := map[EffectStatus]string{
		EffectCompleted:   "Scan received",
		EffectCancelled:   "Scan cancelled",
		EffectDenied:      "Camera access was denied",
		EffectUnsupported: "No camera app is available for scanning",
		EffectFailed:      "Could not create the scanned PDF",
	}
	for _, status := range []EffectStatus{EffectCompleted, EffectCancelled, EffectDenied, EffectUnsupported, EffectFailed} {
		t.Run(string(status), func(t *testing.T) {
			dir := t.TempDir()
			calls := 0
			request := FileRequest{DocumentScan: &files.DocumentScan{MaxPages: 2, MaxBytes: 128}}
			f, issued := openStreamFixture(t, false, request, func(_ context.Context, _ Request, result FileResult) (Result, error) {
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
			if err := filebridge.BeginImport(f.transfer, dir, "other.pdf", "application/pdf"); err == nil {
				t.Fatal("non-canonical scan filename accepted")
			}
			if err := filebridge.BeginImport(f.transfer, dir, "scan.pdf", "image/jpeg"); err == nil {
				t.Fatal("non-PDF media type accepted")
			}
			finished := f.result("finished", FileResult{Status: EffectCompleted})
			if reply := f.send(finished); reply.Error == nil || reply.Error.Code != "validation" {
				t.Fatalf("empty transfer settled as a completed scan: %+v", reply)
			}
			if err := filebridge.BeginImport(f.transfer, dir, "scan.pdf", "application/pdf"); err != nil {
				t.Fatal(err)
			}
			if err := filebridge.WriteImport(f.transfer, []byte(pdf)); err != nil {
				t.Fatal(err)
			}
			if status == EffectCompleted {
				if err := filebridge.FinishImport(f.transfer); err != nil {
					t.Fatal(err)
				}
			}
			settled := f.result("settled", FileResult{Status: status})
			if reply := f.send(settled); reply.Error != nil || reply.Response == nil || reply.Response.Announcement != wantAnnouncement[status] {
				t.Fatalf("scan settlement = %+v, want announcement %q", reply, wantAnnouncement[status])
			}
			if replay := f.send(settled); replay.Error != nil || replay.Response == nil || replay.Response.Announcement != wantAnnouncement[status] {
				t.Fatalf("replay did not return the settled outcome: %+v", replay)
			}
			if late := f.send(finished); late.Error == nil || late.Error.Code != "invalid_request" {
				t.Fatalf("scan accepted a late callback: %+v", late)
			}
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
	}{
		{"empty", nil},
		{"not pdf", []byte("plain text, not a pdf")},
		{"short header", []byte("%PDF")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			calls := 0
			f, issued := openStreamFixture(t, false, FileRequest{DocumentScan: &files.DocumentScan{MaxPages: 2, MaxBytes: 128}}, func(_ context.Context, _ Request, result FileResult) (Result, error) {
				calls++
				if result.Handle != nil {
					result.Handle.Close()
				}
				return Result{}, nil
			}, FileDocumentScanOperation)
			if issued.Error != nil || f.transfer == "" {
				t.Fatalf("scan was not issued: %+v", issued)
			}
			if err := filebridge.BeginImport(f.transfer, dir, "scan.pdf", "application/pdf"); err != nil {
				t.Fatal(err)
			}
			if len(tc.payload) > 0 {
				if err := filebridge.WriteImport(f.transfer, tc.payload); err != nil {
					t.Fatal(err)
				}
			}
			if err := filebridge.FinishImport(f.transfer); err != nil {
				t.Fatal(err)
			}
			if reply := f.send(f.result("bad", FileResult{Status: EffectCompleted})); reply.Error == nil || reply.Error.Code != "validation" {
				t.Fatalf("invalid PDF settled as completed: %+v", reply)
			}
			if calls != 0 {
				t.Fatalf("continuation ran %d times for invalid PDF", calls)
			}
			// Renderer settles the rejected upload as failed.
			if reply := f.send(f.result("failed", FileResult{Status: EffectFailed})); reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "Could not create the scanned PDF" {
				t.Fatalf("failed fallback settlement: %+v", reply)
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
		if err := filebridge.WriteImport(f.transfer, []byte("%PDF-1.4\n0123456789abcdef")); err == nil {
			t.Fatal("oversized PDF write succeeded past MaxBytes")
		}
		if err := filebridge.FinishImport(f.transfer); err == nil {
			t.Fatal("FinishImport succeeded after failed oversized write")
		}
		if reply := f.send(f.result("failed", FileResult{Status: EffectFailed})); reply.Error != nil {
			t.Fatalf("failed settlement: %+v", reply)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("scratch file survived oversized write: %v, %v", entries, err)
		}
	})

	t.Run("continuation failure closes handle", func(t *testing.T) {
		dir := t.TempDir()
		var leaked *files.Handle
		f, issued := openStreamFixture(t, false, FileRequest{DocumentScan: &files.DocumentScan{MaxPages: 2, MaxBytes: 128}}, func(_ context.Context, _ Request, result FileResult) (Result, error) {
			leaked = result.Handle
			return Result{}, &ActionError{Code: "validation", Message: "Rejected in app"}
		}, FileDocumentScanOperation)
		if issued.Error != nil || f.transfer == "" {
			t.Fatalf("scan was not issued: %+v", issued)
		}
		if err := filebridge.BeginImport(f.transfer, dir, "scan.pdf", "application/pdf"); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.WriteImport(f.transfer, []byte("%PDF-1.4\n%%EOF\n")); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.FinishImport(f.transfer); err != nil {
			t.Fatal(err)
		}
		if reply := f.send(f.result("settled", FileResult{Status: EffectCompleted})); reply.Error == nil || reply.Error.Code != "validation" {
			t.Fatalf("expected validation error: %+v", reply)
		}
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
		dir := t.TempDir()
		calls := 0
		f, issued := openStreamFixture(t, true, FileRequest{DocumentScan: &files.DocumentScan{MaxPages: 2, MaxBytes: 128}}, func(_ context.Context, _ Request, result FileResult) (Result, error) {
			calls++
			if result.Handle != nil {
				result.Handle.Close()
			}
			return Result{}, nil
		}, FileDocumentScanOperation)
		if issued.Error != nil || f.transfer == "" {
			t.Fatalf("scan was not issued: %+v", issued)
		}
		if err := filebridge.BeginImport(f.transfer, dir, "scan.pdf", "application/pdf"); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.WriteImport(f.transfer, []byte("%PDF-1.4\n%%EOF\n")); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.FinishImport(f.transfer); err != nil {
			t.Fatal(err)
		}
		if locked := f.send(Command{Kind: "lock", Connection: f.connection}); locked.Error != nil {
			t.Fatalf("lock failed: %+v", locked)
		}
		if reply := f.send(f.result("after-lock", FileResult{Status: EffectCompleted})); reply.Error == nil {
			t.Fatalf("locked session accepted scan result: %+v", reply)
		}
		if calls != 0 {
			t.Fatalf("continuation ran %d times after lock", calls)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 || !errors.Is(filebridge.Check(f.transfer), filebridge.ErrUnavailable) {
			t.Fatalf("transfer survived privacy lock: %v, %v", entries, err)
		}
	})
}
