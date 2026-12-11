package transfers_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/transfers"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
)

const (
	validID  = "xfer-0123456789abcdef0123456789abcdef"
	validID2 = "xfer-fedcba9876543210fedcba9876543210"
	validSHA = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	otherSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func TestDefinitionContractAndLint(t *testing.T) {
	def := transfers.Definition()
	extensiontest.Check(t, def)

	problems := extensionlint.Static(def.Manifest, def.Assets)
	if errs := extensionlint.Errors(problems); len(errs) != 0 {
		t.Fatalf("unexpected static lint errors: %v", errs)
	}
	if def.Manifest.Name != transfers.Name || def.Manifest.Kind != extension.ServiceKind || def.Manifest.APIVersion() != 2 {
		t.Fatalf("unexpected manifest metadata: %+v", def.Manifest)
	}
	if def.Manifest.Android == nil || def.Manifest.Android.Factory != "GofastrTransfers" {
		t.Fatalf("unexpected android manifest: %+v", def.Manifest.Android)
	}
}

func TestRequestValidationSecurityAndBounds(t *testing.T) {
	baseEnqueue := func() transfers.Request {
		return transfers.Request{
			Operation:      transfers.Enqueue,
			Direction:      transfers.Download,
			URL:            "https://files.example.com/archive/report.bin",
			LocalPath:      "reports/2026/report.bin",
			MaxBytes:       4 << 20,
			ExpectedSHA256: validSHA,
			Headers:        map[string]string{"Authorization": "Bearer opaque-token", "X-Client": "gofastr"},
			AllowMetered:   false,
		}
	}

	if _, err := transfers.Service(baseEnqueue()); err != nil {
		t.Fatalf("valid enqueue rejected: %v", err)
	}

	invalidCases := []struct {
		name   string
		mutate func(*transfers.Request)
	}{
		{"unsupported operation", func(r *transfers.Request) { r.Operation = "delete" }},
		{"enqueue with transferId", func(r *transfers.Request) { r.TransferID = validID }},
		{"invalid direction", func(r *transfers.Request) { r.Direction = "sync" }},
		{"http url rejected", func(r *transfers.Request) { r.URL = "http://files.example.com/a.bin" }},
		{"file url rejected", func(r *transfers.Request) { r.URL = "file:///etc/passwd" }},
		{"userinfo url rejected", func(r *transfers.Request) { r.URL = "https://user:pass@files.example.com/a.bin" }},
		{"at-sign host rejected", func(r *transfers.Request) { r.URL = "https://user@files.example.com/a.bin" }},
		{"backslash url rejected", func(r *transfers.Request) { r.URL = `https://files.example.com/a\b` }},
		{"control char url rejected", func(r *transfers.Request) { r.URL = "https://files.example.com/a\r\nb" }},
		{"space url rejected", func(r *transfers.Request) { r.URL = "https://files.example.com/a b" }},
		{"oversized url rejected", func(r *transfers.Request) {
			r.URL = "https://files.example.com/" + strings.Repeat("a", transfers.MaxURLLength)
		}},
		{"empty host url rejected", func(r *transfers.Request) { r.URL = "https:///path" }},
		{"absolute localPath rejected", func(r *transfers.Request) { r.LocalPath = "/data/user/0/app/a.bin" }},
		{"parent traversal rejected", func(r *transfers.Request) { r.LocalPath = "../escape.bin" }},
		{"nested traversal rejected", func(r *transfers.Request) { r.LocalPath = "reports/../../escape.bin" }},
		{"dot segment rejected", func(r *transfers.Request) { r.LocalPath = "reports/./a.bin" }},
		{"backslash localPath rejected", func(r *transfers.Request) { r.LocalPath = `reports\a.bin` }},
		{"drive letter localPath rejected", func(r *transfers.Request) { r.LocalPath = "C:report.bin" }},
		{"control char localPath rejected", func(r *transfers.Request) { r.LocalPath = "reports/a\nb.bin" }},
		{"trailing slash localPath rejected", func(r *transfers.Request) { r.LocalPath = "reports/" }},
		{"double slash localPath rejected", func(r *transfers.Request) { r.LocalPath = "reports//a.bin" }},
		{"oversized localPath rejected", func(r *transfers.Request) { r.LocalPath = strings.Repeat("a", transfers.MaxLocalPathLength+1) }},
		{"maxBytes zero rejected", func(r *transfers.Request) { r.MaxBytes = 0 }},
		{"maxBytes negative rejected", func(r *transfers.Request) { r.MaxBytes = -5 }},
		{"maxBytes over 64MiB rejected", func(r *transfers.Request) { r.MaxBytes = transfers.MaxBytes + 1 }},
		{"uppercase sha256 rejected", func(r *transfers.Request) { r.ExpectedSHA256 = strings.ToUpper(validSHA) }},
		{"short sha256 rejected", func(r *transfers.Request) { r.ExpectedSHA256 = "abcd" }},
		{"non-hex sha256 rejected", func(r *transfers.Request) { r.ExpectedSHA256 = strings.Repeat("z", 64) }},
		{"forbidden Host header", func(r *transfers.Request) { r.Headers = map[string]string{"Host": "evil.example.com"} }},
		{"forbidden Content-Length header", func(r *transfers.Request) { r.Headers = map[string]string{"Content-Length": "10"} }},
		{"forbidden Transfer-Encoding header", func(r *transfers.Request) { r.Headers = map[string]string{"Transfer-Encoding": "chunked"} }},
		{"forbidden Connection header", func(r *transfers.Request) { r.Headers = map[string]string{"Connection": "close"} }},
		{"forbidden Cookie header", func(r *transfers.Request) { r.Headers = map[string]string{"Cookie": "a=b"} }},
		{"forbidden Range header", func(r *transfers.Request) { r.Headers = map[string]string{"Range": "bytes=0-10"} }},
		{"CRLF in header value", func(r *transfers.Request) { r.Headers = map[string]string{"X-Test": "ok\r\nEvil: 1"} }},
		{"LF in header name", func(r *transfers.Request) { r.Headers = map[string]string{"X-Test\n": "ok"} }},
		{"case-insensitive duplicate header", func(r *transfers.Request) { r.Headers = map[string]string{"X-Token": "a", "x-token": "b"} }},
		{"too many headers", func(r *transfers.Request) {
			r.Headers = map[string]string{}
			for i := 0; i < transfers.MaxHeaders+1; i++ {
				r.Headers["X-H-"+string(rune('a'+i))] = "v"
			}
		}},
		{"empty header value", func(r *transfers.Request) { r.Headers = map[string]string{"X-Test": ""} }},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			req := baseEnqueue()
			tc.mutate(&req)
			if _, err := transfers.Service(req); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestOperationSpecificRequestValidation(t *testing.T) {
	validReqs := []transfers.Request{
		{Operation: transfers.Status},
		{Operation: transfers.Status, TransferID: validID},
		{Operation: transfers.Pause, TransferID: validID},
		{Operation: transfers.Resume, TransferID: validID},
		{Operation: transfers.Cancel, TransferID: validID},
		{Operation: transfers.Cleanup},
	}
	for _, req := range validReqs {
		if _, err := transfers.Service(req); err != nil {
			t.Fatalf("valid %s request rejected: %v", req.Operation, err)
		}
	}

	invalidReqs := []struct {
		name string
		req  transfers.Request
	}{
		{"status bad id", transfers.Request{Operation: transfers.Status, TransferID: "not-a-valid-id"}},
		{"status with url", transfers.Request{Operation: transfers.Status, URL: "https://files.example.com/a"}},
		{"pause missing id", transfers.Request{Operation: transfers.Pause}},
		{"pause with maxBytes", transfers.Request{Operation: transfers.Pause, TransferID: validID, MaxBytes: 10}},
		{"resume missing id", transfers.Request{Operation: transfers.Resume}},
		{"resume with allowMetered", transfers.Request{Operation: transfers.Resume, TransferID: validID, AllowMetered: true}},
		{"cancel missing id", transfers.Request{Operation: transfers.Cancel}},
		{"cancel with localPath", transfers.Request{Operation: transfers.Cancel, TransferID: validID, LocalPath: "a.bin"}},
		{"cleanup with transferId", transfers.Request{Operation: transfers.Cleanup, TransferID: validID}},
		{"cleanup with headers", transfers.Request{Operation: transfers.Cleanup, Headers: map[string]string{"X-A": "1"}}},
	}
	for _, tc := range invalidReqs {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := transfers.Service(tc.req); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestRegistryAndResultAcceptance(t *testing.T) {
	registry, err := extension.New(transfers.Definition())
	if err != nil {
		t.Fatal(err)
	}

	// Reject unknown fields and trailing JSON in payloads.
	for _, badPayload := range []string{
		`{"operation":"cleanup","extra":true}`,
		`{"operation":"cleanup"} {}`,
		`[]`,
	} {
		if err := registry.ValidateService(extension.ServiceOperation{Name: transfers.Name, Payload: badPayload}); err == nil {
			t.Fatalf("accepted invalid payload: %s", badPayload)
		}
	}

	enqueueReq := transfers.Request{
		Operation:      transfers.Enqueue,
		Direction:      transfers.Download,
		URL:            "https://files.example.com/a.bin",
		LocalPath:      "downloads/a.bin",
		MaxBytes:       1024,
		ExpectedSHA256: validSHA,
	}
	enqueueOp, err := transfers.Service(enqueueReq)
	if err != nil {
		t.Fatal(err)
	}

	validEnqueueRes := mustJSON(t, transfers.Result{
		Operation: transfers.Enqueue,
		Transfer: &transfers.Transfer{
			ID:               validID,
			Direction:        transfers.Download,
			LocalPath:        "downloads/a.bin",
			State:            transfers.StateQueued,
			BytesTransferred: 0,
			TotalBytes:       1024,
			Resumable:        true,
		},
	})
	if err := registry.AcceptService(*enqueueOp, validEnqueueRes); err != nil {
		t.Fatalf("valid enqueue result rejected: %v", err)
	}

	// Reject tampered/invalid results.
	badEnqueueResults := []string{
		`{"operation":"enqueue","transfer":{"id":"` + validID + `","direction":"download","localPath":"downloads/a.bin","state":"queued","bytesTransferred":0,"totalBytes":1024,"resumable":true},"unknown":1}`,
		mustJSON(t, transfers.Result{
			Operation: transfers.Enqueue,
			Transfer: &transfers.Transfer{
				ID: validID, Direction: transfers.Download, LocalPath: "/data/user/0/app/a.bin",
				State: transfers.StateQueued, BytesTransferred: 0, TotalBytes: 1024, Resumable: true,
			},
		}),
		mustJSON(t, transfers.Result{
			Operation: transfers.Enqueue,
			Transfer: &transfers.Transfer{
				ID: validID, Direction: transfers.Download, LocalPath: "downloads/a.bin",
				State: transfers.StateCompleted, BytesTransferred: 1024, TotalBytes: 1024, Resumable: false,
				SHA256: otherSHA,
			},
		}),
		mustJSON(t, transfers.Result{
			Operation: transfers.Enqueue,
			Transfer: &transfers.Transfer{
				ID: validID, Direction: transfers.Download, LocalPath: "downloads/a.bin",
				State: transfers.StateFailed, BytesTransferred: 0, TotalBytes: 0, Resumable: false,
				Error: "failed to write /data/user/0/com.example/files/a.bin",
			},
		}),
		mustJSON(t, transfers.Result{
			Operation: transfers.Enqueue,
			Transfer: &transfers.Transfer{
				ID: validID, Direction: transfers.Download, LocalPath: "downloads/a.bin",
				State: transfers.StateQueued, BytesTransferred: 2048, TotalBytes: 2048, Resumable: true,
			},
		}),
		mustJSON(t, transfers.Result{
			Operation: transfers.Enqueue,
			Transfer: &transfers.Transfer{
				ID: validID, Direction: transfers.Download, LocalPath: "downloads/a.bin",
				State: transfers.StateCompleted, BytesTransferred: 512, TotalBytes: 512, Resumable: true,
			},
		}),
	}
	for i, bad := range badEnqueueResults {
		if err := registry.AcceptService(*enqueueOp, bad); err == nil {
			t.Fatalf("case %d: accepted invalid enqueue result: %s", i, bad)
		}
	}

	// List status rejects > MaxActiveTransfers and duplicate IDs.
	listOp, _ := transfers.Service(transfers.Request{Operation: transfers.Status})
	var tooMany []transfers.Transfer
	for i := 0; i < transfers.MaxActiveTransfers+1; i++ {
		id := "xfer-0000000000000000000000000000000" + string(rune('0'+i))
		tooMany = append(tooMany, transfers.Transfer{
			ID: id, Direction: transfers.Download, LocalPath: "a.bin", State: transfers.StatePaused, Resumable: true,
		})
	}
	if err := registry.AcceptService(*listOp, mustJSON(t, transfers.Result{Operation: transfers.Status, Transfers: tooMany})); err == nil {
		t.Fatal("accepted status list exceeding MaxActiveTransfers")
	}
	dup := []transfers.Transfer{
		{ID: validID, Direction: transfers.Download, LocalPath: "a.bin", State: transfers.StatePaused, Resumable: true},
		{ID: validID, Direction: transfers.Download, LocalPath: "b.bin", State: transfers.StatePaused, Resumable: true},
	}
	if err := registry.AcceptService(*listOp, mustJSON(t, transfers.Result{Operation: transfers.Status, Transfers: dup})); err == nil {
		t.Fatal("accepted duplicate transfer ids in status list")
	}
}

func TestNativeUIEndToEndAdmissionAndSettlement(t *testing.T) {
	var lastResult transfers.Result
	var lastStatus nativeui.EffectStatus

	route := nativeui.Route{
		Path: "/transfers",
		Screen: func(ctx context.Context, req nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Transfers",
				Text:  "Resumable background transfers",
				Actions: []nativeui.Action{
					{ID: "enqueue", Label: "Enqueue"},
					{ID: "status", Label: "Status"},
					{ID: "pause", Label: "Pause"},
					{ID: "resume", Label: "Resume"},
					{ID: "cancel", Label: "Cancel"},
					{ID: "cleanup", Label: "Cleanup"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"enqueue": func(ctx context.Context, req nativeui.Request) (nativeui.Result, error) {
				op, err := transfers.Service(transfers.Request{
					Operation:      transfers.Enqueue,
					Direction:      transfers.Download,
					URL:            "https://files.example.com/pkg.bin",
					LocalPath:      "downloads/pkg.bin",
					MaxBytes:       4096,
					ExpectedSHA256: validSHA,
				})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "xfer", Extension: op}}, nil
			},
			"status": func(ctx context.Context, req nativeui.Request) (nativeui.Result, error) {
				op, err := transfers.Service(transfers.Request{Operation: transfers.Status, TransferID: validID})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "xfer", Extension: op}}, nil
			},
			"pause": func(ctx context.Context, req nativeui.Request) (nativeui.Result, error) {
				op, err := transfers.Service(transfers.Request{Operation: transfers.Pause, TransferID: validID})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "xfer", Extension: op}}, nil
			},
			"resume": func(ctx context.Context, req nativeui.Request) (nativeui.Result, error) {
				op, err := transfers.Service(transfers.Request{Operation: transfers.Resume, TransferID: validID})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "xfer", Extension: op}}, nil
			},
			"cancel": func(ctx context.Context, req nativeui.Request) (nativeui.Result, error) {
				op, err := transfers.Service(transfers.Request{Operation: transfers.Cancel, TransferID: validID})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "xfer", Extension: op}}, nil
			},
			"cleanup": func(ctx context.Context, req nativeui.Request) (nativeui.Result, error) {
				op, err := transfers.Service(transfers.Request{Operation: transfers.Cleanup})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "xfer", Extension: op}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"xfer": func(ctx context.Context, req nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
				lastStatus = res.Status
				if res.Status == nativeui.EffectCompleted {
					decoded, err := transfers.DecodeResult(res.Extension)
					if err != nil {
						return nativeui.Result{}, err
					}
					lastResult = decoded
				}
				return nativeui.Result{Announcement: "Updated"}, nil
			},
		},
	}

	app, err := nativeui.NewWithExtensions("/transfers", []extension.Definition{transfers.Definition()}, route)
	if err != nil {
		t.Fatal(err)
	}

	session := nativeuitest.Open(t, app, "/transfers", "android", transfers.Name)

	// 1. Enqueue
	issued := session.Action("enqueue", nil)
	if issued.Error != nil || issued.Response == nil || issued.Response.Service == nil || issued.Response.Service.Extension == nil {
		t.Fatalf("enqueue did not issue extension service request: %+v", issued)
	}
	done := session.ServiceResult(issued, nativeui.ServiceResult{
		Status: nativeui.EffectCompleted,
		Extension: mustJSON(t, transfers.Result{
			Operation: transfers.Enqueue,
			Transfer: &transfers.Transfer{
				ID: validID, Direction: transfers.Download, LocalPath: "downloads/pkg.bin",
				State: transfers.StateQueued, BytesTransferred: 0, TotalBytes: 4096, Resumable: true,
			},
		}),
	})
	if done.Error != nil || lastStatus != nativeui.EffectCompleted || lastResult.Transfer == nil || lastResult.Transfer.ID != validID {
		t.Fatalf("enqueue settlement failed: %+v", done)
	}

	// 2. Status
	issued = session.Action("status", nil)
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status: nativeui.EffectCompleted,
		Extension: mustJSON(t, transfers.Result{
			Operation: transfers.Status,
			Transfer: &transfers.Transfer{
				ID: validID, Direction: transfers.Download, LocalPath: "downloads/pkg.bin",
				State: transfers.StateRunning, BytesTransferred: 2048, TotalBytes: 4096, Resumable: true,
			},
		}),
	})
	if done.Error != nil || lastResult.Transfer.BytesTransferred != 2048 {
		t.Fatalf("status settlement failed: %+v", done)
	}

	// 3. Pause
	issued = session.Action("pause", nil)
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status: nativeui.EffectCompleted,
		Extension: mustJSON(t, transfers.Result{
			Operation: transfers.Pause,
			Transfer: &transfers.Transfer{
				ID: validID, Direction: transfers.Download, LocalPath: "downloads/pkg.bin",
				State: transfers.StatePaused, BytesTransferred: 2048, TotalBytes: 4096, Resumable: true,
			},
		}),
	})
	if done.Error != nil || lastResult.Transfer.State != transfers.StatePaused {
		t.Fatalf("pause settlement failed: %+v", done)
	}

	// 4. Resume
	issued = session.Action("resume", nil)
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status: nativeui.EffectCompleted,
		Extension: mustJSON(t, transfers.Result{
			Operation: transfers.Resume,
			Transfer: &transfers.Transfer{
				ID: validID, Direction: transfers.Download, LocalPath: "downloads/pkg.bin",
				State: transfers.StateCompleted, BytesTransferred: 4096, TotalBytes: 4096, Resumable: false, SHA256: validSHA,
			},
		}),
	})
	if done.Error != nil || lastResult.Transfer.State != transfers.StateCompleted {
		t.Fatalf("resume settlement failed: %+v", done)
	}

	// 5. Cancel (also verify tampered cancel with resumable=true is rejected by runtime)
	issued = session.Action("cancel", nil)
	rejected := session.ServiceResult(issued, nativeui.ServiceResult{
		Status: nativeui.EffectCompleted,
		Extension: mustJSON(t, transfers.Result{
			Operation: transfers.Cancel,
			Transfer: &transfers.Transfer{
				ID: validID, Direction: transfers.Download, LocalPath: "downloads/pkg.bin",
				State: transfers.StateCancelled, BytesTransferred: 0, TotalBytes: 4096, Resumable: true,
			},
		}),
	})
	if rejected.Error == nil || rejected.Error.Code != "validation" {
		t.Fatalf("expected validation error for resumable cancelled result, got %+v", rejected)
	}
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status: nativeui.EffectCompleted,
		Extension: mustJSON(t, transfers.Result{
			Operation: transfers.Cancel,
			Transfer: &transfers.Transfer{
				ID: validID, Direction: transfers.Download, LocalPath: "downloads/pkg.bin",
				State: transfers.StateCancelled, BytesTransferred: 0, TotalBytes: 4096, Resumable: false,
			},
		}),
	})
	if done.Error != nil || lastResult.Transfer.State != transfers.StateCancelled {
		t.Fatalf("cancel settlement failed: %+v", done)
	}

	// 6. Cleanup
	issued = session.Action("cleanup", nil)
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status: nativeui.EffectCompleted,
		Extension: mustJSON(t, transfers.Result{
			Operation:        transfers.Cleanup,
			RemovedEntries:   2,
			RemovedPartFiles: 1,
		}),
	})
	if done.Error != nil || lastResult.RemovedEntries != 2 || lastResult.RemovedPartFiles != 1 {
		t.Fatalf("cleanup settlement failed: %+v", done)
	}

	// Verify mismatched transferId is rejected by AcceptService through nativeui runtime.
	issued = session.Action("status", nil)
	mismatch := session.ServiceResult(issued, nativeui.ServiceResult{
		Status: nativeui.EffectCompleted,
		Extension: mustJSON(t, transfers.Result{
			Operation: transfers.Status,
			Transfer: &transfers.Transfer{
				ID: validID2, Direction: transfers.Download, LocalPath: "downloads/pkg.bin",
				State: transfers.StatePaused, BytesTransferred: 0, TotalBytes: 4096, Resumable: true,
			},
		}),
	})
	if mismatch.Error == nil || mismatch.Error.Code != "validation" {
		t.Fatalf("expected validation error for mismatched transferId, got %+v", mismatch)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
