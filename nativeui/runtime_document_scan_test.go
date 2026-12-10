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
	for _, invalid := range []FileRequest{
		{DocumentScan: scan, StreamPick: &files.StreamPick{Title: "Open file", MaxBytes: 128}},
		{DocumentScan: &files.DocumentScan{MaxPages: 0, MaxBytes: 128}},
		{DocumentScan: &files.DocumentScan{MaxPages: files.MaxScanPages + 1, MaxBytes: 128}},
		{DocumentScan: &files.DocumentScan{MaxPages: 2}},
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
	if _, err := app.result(t.Context(), route, Result{Files: &request, ClearDraft: true}, nil, true); err == nil {
		t.Fatal("scan issued by an action that clears the draft")
	}
	if _, err := app.result(t.Context(), Route{}, Result{Files: &request}, nil, true); err == nil {
		t.Fatal("scan issued without a registered continuation")
	}
}

func TestDocumentScanSettlement(t *testing.T) {
	const pdf = "%PDF-1.4\n%%EOF\n"
	for _, status := range []EffectStatus{EffectCompleted, EffectCancelled, EffectUnsupported, EffectFailed} {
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
			if reply := f.send(settled); reply.Error != nil || reply.Response == nil || reply.Response.Announcement == "" {
				t.Fatalf("scan did not settle: %+v", reply)
			}
			if replay := f.send(settled); replay.Error != nil {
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
