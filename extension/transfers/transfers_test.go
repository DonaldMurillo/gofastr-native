package transfers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/transfers"
	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

const (
	validID  = "xfer-0123456789abcdef0123456789abcdef"
	validID2 = "xfer-fedcba9876543210fedcba9876543210"
	validSHA = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	otherSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func TestDefinitionContractAndLint(t *testing.T) {
	def := transfers.Definition()
	extensiontest.Check(t, def)
	if errs := extensionlint.Errors(extensionlint.Static(def.Manifest, def.Assets)); len(errs) != 0 {
		t.Fatalf("unexpected static lint errors: %v", errs)
	}
	if def.Manifest.Name != transfers.Name || def.Manifest.Kind != extension.ServiceKind || def.Manifest.APIVersion() != 2 ||
		def.Manifest.Android == nil || def.Manifest.Android.Factory != "GofastrTransfers" {
		t.Fatalf("unexpected manifest metadata: %+v", def.Manifest)
	}
}

func TestRequestValidationSecurityAndBounds(t *testing.T) {
	baseEnqueue := func() transfers.Request {
		return transfers.Request{
			Operation: transfers.Enqueue, Direction: transfers.Download, URL: "https://files.example.com/archive/report.bin",
			LocalPath: "reports/2026/report.bin", MaxBytes: 4 << 20, ExpectedSHA256: validSHA,
			Headers: map[string]string{"Authorization": "Bearer opaque-token", "X-Client": "gofastr"},
		}
	}
	if _, err := transfers.Service(baseEnqueue()); err != nil {
		t.Fatalf("valid enqueue rejected: %v", err)
	}
	for _, tc := range []struct {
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
		{"forbidden Content-Range header", func(r *transfers.Request) { r.Headers = map[string]string{"Content-Range": "bytes 0-10/11"} }},
		{"forbidden If-Range header", func(r *transfers.Request) { r.Headers = map[string]string{"If-rAnGe": `"resource-tag"`} }},
		{"forbidden Keep-Alive header", func(r *transfers.Request) { r.Headers = map[string]string{"Keep-Alive": "timeout=5"} }},
		{"forbidden Proxy-Connection header", func(r *transfers.Request) { r.Headers = map[string]string{"Proxy-Connection": "keep-alive"} }},
		{"forbidden TE header", func(r *transfers.Request) { r.Headers = map[string]string{"TE": "trailers"} }},
		{"forbidden Trailer header", func(r *transfers.Request) { r.Headers = map[string]string{"Trailer": "Expires"} }},
		{"forbidden Upgrade header", func(r *transfers.Request) { r.Headers = map[string]string{"Upgrade": "h2c"} }},
		{"CRLF in header value", func(r *transfers.Request) { r.Headers = map[string]string{"X-Test": "ok\r\nEvil: 1"} }},
		{"DEL in header value", func(r *transfers.Request) { r.Headers = map[string]string{"X-Test": "ok\x7f"} }},
		{"whitespace-only header value", func(r *transfers.Request) { r.Headers = map[string]string{"X-Test": "   "} }},
		{"oversized header value", func(r *transfers.Request) {
			r.Headers = map[string]string{"X-Test": strings.Repeat("v", transfers.MaxHeaderValueLength+1)}
		}},
		{"LF in header name", func(r *transfers.Request) { r.Headers = map[string]string{"X-Test\n": "ok"} }},
		{"empty header name", func(r *transfers.Request) { r.Headers = map[string]string{"": "ok"} }},
		{"oversized header name", func(r *transfers.Request) {
			r.Headers = map[string]string{"X-" + strings.Repeat("a", transfers.MaxHeaderNameLength): "ok"}
		}},
		{"digit-leading header name", func(r *transfers.Request) { r.Headers = map[string]string{"1-Header": "ok"} }},
		{"case-insensitive duplicate header", func(r *transfers.Request) { r.Headers = map[string]string{"X-Token": "a", "x-token": "b"} }},
		{"too many headers", func(r *transfers.Request) {
			r.Headers = map[string]string{}
			for i := 0; i < transfers.MaxHeaders+1; i++ {
				r.Headers["X-H-"+string(rune('a'+i))] = "v"
			}
		}},
		{"empty header value", func(r *transfers.Request) { r.Headers = map[string]string{"X-Test": ""} }},
		{"empty url", func(r *transfers.Request) { r.URL = "" }},
		{"port zero rejected", func(r *transfers.Request) { r.URL = "https://files.example.com:0/a.bin" }},
		{"port 65536 rejected", func(r *transfers.Request) { r.URL = "https://files.example.com:65536/a.bin" }},
		{"non-numeric port rejected", func(r *transfers.Request) { r.URL = "https://files.example.com:abc/a.bin" }},
		{"empty localPath rejected", func(r *transfers.Request) { r.LocalPath = "" }},
		{"dot localPath rejected", func(r *transfers.Request) { r.LocalPath = "." }},
		{"leading space segment rejected", func(r *transfers.Request) { r.LocalPath = "reports/ a.bin" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := baseEnqueue()
			tc.mutate(&req)
			if _, err := transfers.Service(req); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
	withPort := baseEnqueue()
	withPort.URL = "https://files.example.com:8443/archive/report.bin"
	if _, err := transfers.Service(withPort); err != nil {
		t.Fatalf("valid explicit port rejected: %v", err)
	}
	secretReq := baseEnqueue()
	secretReq.URL = "https://host:abc/?token=SUPER_SECRET_TOKEN_999"
	if _, err := transfers.Service(secretReq); err == nil || strings.Contains(err.Error(), "SUPER_SECRET_TOKEN_999") {
		t.Fatalf("malformed URL error missing or leaked secret: %v", err)
	}
}

func TestOperationSpecificRequestValidation(t *testing.T) {
	for _, req := range []transfers.Request{
		{Operation: transfers.Status}, {Operation: transfers.Status, TransferID: validID},
		{Operation: transfers.Pause, TransferID: validID}, {Operation: transfers.Resume, TransferID: validID},
		{Operation: transfers.Cancel, TransferID: validID}, {Operation: transfers.Cleanup},
	} {
		if _, err := transfers.Service(req); err != nil {
			t.Fatalf("valid %s request rejected: %v", req.Operation, err)
		}
	}
	for _, tc := range []struct {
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := transfers.Service(tc.req); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestRegistryAndResultAcceptance(t *testing.T) {
	registry, err := extension.New(transfers.Definition())
	mustErr(t, err)
	for _, badPayload := range []string{`{"operation":"cleanup","extra":true}`, `{"operation":"cleanup"} {}`, `[]`} {
		if err := registry.ValidateService(extension.ServiceOperation{Name: transfers.Name, Payload: badPayload}); err == nil {
			t.Fatalf("accepted invalid payload: %s", badPayload)
		}
	}
	enqueueOp, err := transfers.Service(transfers.Request{
		Operation: transfers.Enqueue, Direction: transfers.Download, URL: "https://files.example.com/a.bin",
		LocalPath: "downloads/a.bin", MaxBytes: 1024, ExpectedSHA256: validSHA,
	})
	mustErr(t, err)
	tr := func(local string, state transfers.State, sha, errMsg string, got, total int64, resumable bool) string {
		return mustJSON(t, transfers.Result{Operation: transfers.Enqueue, Transfer: &transfers.Transfer{
			ID: validID, Direction: transfers.Download, LocalPath: local, State: state, BytesTransferred: got, TotalBytes: total, Resumable: resumable, SHA256: sha, Error: errMsg,
		}})
	}
	mustErrf(t, registry.AcceptService(*enqueueOp, tr("downloads/a.bin", transfers.StateQueued, "", "", 0, 1024, true)), "valid enqueue result rejected")
	for i, bad := range []string{
		`{"operation":"enqueue","transfer":{"id":"` + validID + `","direction":"download","localPath":"downloads/a.bin","state":"queued","bytesTransferred":0,"totalBytes":1024,"resumable":true},"unknown":1}`,
		tr("/data/user/0/app/a.bin", transfers.StateQueued, "", "", 0, 1024, true),
		tr("downloads/a.bin", transfers.StateCompleted, otherSHA, "", 1024, 1024, false),
		tr("downloads/a.bin", transfers.StateFailed, "", "failed to write /data/user/0/com.example/files/a.bin", 0, 0, false),
		tr("downloads/a.bin", transfers.StateQueued, "", "", 2048, 2048, true),
		tr("downloads/a.bin", transfers.StateCompleted, "", "", 512, 512, true),
	} {
		if err := registry.AcceptService(*enqueueOp, bad); err == nil {
			t.Fatalf("case %d: accepted invalid enqueue result: %s", i, bad)
		}
	}
	listOp, _ := transfers.Service(transfers.Request{Operation: transfers.Status})
	tooMany := make([]transfers.Transfer, transfers.MaxActiveTransfers+1)
	for i := range tooMany {
		tooMany[i] = transfers.Transfer{ID: "xfer-0000000000000000000000000000000" + string(rune('0'+i)), Direction: transfers.Download, LocalPath: "a.bin", State: transfers.StatePaused, Resumable: true}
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
	opHandle := func(req transfers.Request) nativeui.Handle {
		return func(context.Context, nativeui.Request) (nativeui.Result, error) {
			op, err := transfers.Service(req)
			if err != nil {
				return nativeui.Result{}, err
			}
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "xfer", Extension: op}}, nil
		}
	}
	route := nativeui.Route{
		Path: "/transfers",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Transfers", Text: "Resumable background transfers",
				Actions: []nativeui.Action{{ID: "enqueue", Label: "Enqueue"}, {ID: "status", Label: "Status"}, {ID: "pause", Label: "Pause"}, {ID: "resume", Label: "Resume"}, {ID: "cancel", Label: "Cancel"}, {ID: "cleanup", Label: "Cleanup"}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"enqueue": opHandle(transfers.Request{Operation: transfers.Enqueue, Direction: transfers.Download, URL: "https://files.example.com/pkg.bin", LocalPath: "downloads/pkg.bin", MaxBytes: 4096, ExpectedSHA256: validSHA}),
			"status":  opHandle(transfers.Request{Operation: transfers.Status, TransferID: validID}),
			"pause":   opHandle(transfers.Request{Operation: transfers.Pause, TransferID: validID}),
			"resume":  opHandle(transfers.Request{Operation: transfers.Resume, TransferID: validID}),
			"cancel":  opHandle(transfers.Request{Operation: transfers.Cancel, TransferID: validID}),
			"cleanup": opHandle(transfers.Request{Operation: transfers.Cleanup}),
		},
		Services: map[string]nativeui.ServiceRespond{
			"xfer": func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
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
	mustErr(t, err)
	session := nativeuitest.Open(t, app, "/transfers", "android", transfers.Name)
	settle := func(issued nativeui.Reply, res transfers.Result) nativeui.Reply {
		return session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: mustJSON(t, res)})
	}
	mkTr := func(id string, state transfers.State, got int64, res bool, sha string) *transfers.Transfer {
		return &transfers.Transfer{ID: id, Direction: transfers.Download, LocalPath: "downloads/pkg.bin", State: state, BytesTransferred: got, TotalBytes: 4096, Resumable: res, SHA256: sha}
	}
	issued := session.Action("enqueue", nil)
	mustErrIf(t, issued.Error != nil || issued.Response == nil || issued.Response.Service == nil || issued.Response.Service.Extension == nil,
		"enqueue did not issue extension service request: %+v", issued)
	if done := settle(issued, transfers.Result{Operation: transfers.Enqueue, Transfer: mkTr(validID, transfers.StateQueued, 0, true, "")}); done.Error != nil || lastStatus != nativeui.EffectCompleted || lastResult.Transfer == nil || lastResult.Transfer.ID != validID {
		t.Fatalf("enqueue settlement failed: %+v", done)
	}
	if done := settle(session.Action("status", nil), transfers.Result{Operation: transfers.Status, Transfer: mkTr(validID, transfers.StateRunning, 2048, true, "")}); done.Error != nil || lastResult.Transfer.BytesTransferred != 2048 {
		t.Fatalf("status settlement failed: %+v", done)
	}
	if done := settle(session.Action("pause", nil), transfers.Result{Operation: transfers.Pause, Transfer: mkTr(validID, transfers.StatePaused, 2048, true, "")}); done.Error != nil || lastResult.Transfer.State != transfers.StatePaused {
		t.Fatalf("pause settlement failed: %+v", done)
	}
	if done := settle(session.Action("resume", nil), transfers.Result{Operation: transfers.Resume, Transfer: mkTr(validID, transfers.StateCompleted, 4096, false, validSHA)}); done.Error != nil || lastResult.Transfer.State != transfers.StateCompleted {
		t.Fatalf("resume settlement failed: %+v", done)
	}
	issued = session.Action("cancel", nil)
	if rej := settle(issued, transfers.Result{Operation: transfers.Cancel, Transfer: mkTr(validID, transfers.StateCancelled, 0, true, "")}); rej.Error == nil || rej.Error.Code != "validation" {
		t.Fatalf("expected validation error for resumable cancelled result, got %+v", rej)
	}
	if done := settle(issued, transfers.Result{Operation: transfers.Cancel, Transfer: mkTr(validID, transfers.StateCancelled, 0, false, "")}); done.Error != nil || lastResult.Transfer.State != transfers.StateCancelled {
		t.Fatalf("cancel settlement failed: %+v", done)
	}
	if done := settle(session.Action("cleanup", nil), transfers.Result{Operation: transfers.Cleanup, RemovedEntries: 2, RemovedPartFiles: 1}); done.Error != nil || lastResult.RemovedEntries != 2 || lastResult.RemovedPartFiles != 1 {
		t.Fatalf("cleanup settlement failed: %+v", done)
	}
	if mismatch := settle(session.Action("status", nil), transfers.Result{Operation: transfers.Status, Transfer: mkTr(validID2, transfers.StatePaused, 0, true, "")}); mismatch.Error == nil || mismatch.Error.Code != "validation" {
		t.Fatalf("expected validation error for mismatched transferId, got %+v", mismatch)
	}
}

func TestAcceptAndTransferValidationExhaustive(t *testing.T) {
	validTr := func() transfers.Transfer {
		return transfers.Transfer{ID: validID, Direction: transfers.Download, LocalPath: "downloads/a.bin", State: transfers.StatePaused, BytesTransferred: 512, TotalBytes: 1024, Resumable: true}
	}
	modTr := func(fn func(*transfers.Transfer)) *transfers.Transfer { x := validTr(); fn(&x); return &x }
	def := transfers.Definition()
	cleanupOp, err := transfers.Service(transfers.Request{Operation: transfers.Cleanup})
	mustErr(t, err)
	wrongIdentity := extension.ServiceOperation{Name: "other.extension/v1", Payload: cleanupOp.Payload}
	mustErrIf(t, def.ValidateService(wrongIdentity) == nil || def.AcceptService(wrongIdentity, mustJSON(t, transfers.Result{Operation: transfers.Cleanup})) == nil,
		"accepted wrong extension identity")
	for _, tc := range []struct {
		name string
		req  transfers.Request
	}{
		{"status direction", transfers.Request{Operation: transfers.Status, Direction: transfers.Download}},
		{"status expectedSha256", transfers.Request{Operation: transfers.Status, ExpectedSHA256: validSHA}},
		{"pause localPath", transfers.Request{Operation: transfers.Pause, TransferID: validID, LocalPath: "a.bin"}},
		{"resume url", transfers.Request{Operation: transfers.Resume, TransferID: validID, URL: "https://files.example.com/a.bin"}},
		{"cancel headers", transfers.Request{Operation: transfers.Cancel, TransferID: validID, Headers: map[string]string{"X-A": "1"}}},
		{"cleanup allowMetered", transfers.Request{Operation: transfers.Cleanup, AllowMetered: true}},
		{"cleanup maxBytes", transfers.Request{Operation: transfers.Cleanup, MaxBytes: 128}},
	} {
		t.Run("rejectEnqueue/"+tc.name, func(t *testing.T) {
			if err := tc.req.Validate(); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
	if err := (transfers.Request{Operation: "bogus"}).Accept(transfers.Result{Operation: transfers.Cleanup}); err == nil {
		t.Fatal("Accept accepted invalid request")
	}
	for _, tc := range []struct {
		name string
		res  transfers.Result
	}{
		{"invalid result operation", transfers.Result{Operation: "unknown"}},
		{"negative removedEntries", transfers.Result{Operation: transfers.Cleanup, RemovedEntries: -1}},
		{"negative removedPartFiles", transfers.Result{Operation: transfers.Cleanup, RemovedPartFiles: -1}},
	} {
		t.Run("shape/"+tc.name, func(t *testing.T) {
			if _, err := transfers.DecodeResult(mustJSON(t, tc.res)); err == nil {
				t.Fatalf("DecodeResult accepted %s", tc.name)
			}
		})
	}
	enqueueReq := transfers.Request{Operation: transfers.Enqueue, Direction: transfers.Download, URL: "https://files.example.com/a.bin", LocalPath: "downloads/a.bin", MaxBytes: 1024, ExpectedSHA256: validSHA}
	statusOneReq, statusListReq := transfers.Request{Operation: transfers.Status, TransferID: validID}, transfers.Request{Operation: transfers.Status}
	pauseReq, resumeReq, cancelReq, cleanupReq := transfers.Request{Operation: transfers.Pause, TransferID: validID}, transfers.Request{Operation: transfers.Resume, TransferID: validID}, transfers.Request{Operation: transfers.Cancel, TransferID: validID}, transfers.Request{Operation: transfers.Cleanup}
	tr := validTr()
	for _, tc := range []struct {
		name string
		req  transfers.Request
		res  transfers.Result
	}{
		{"op mismatch enqueue vs status", enqueueReq, transfers.Result{Operation: transfers.Status, Transfer: &tr}},
		{"op mismatch pause vs resume", pauseReq, transfers.Result{Operation: transfers.Resume, Transfer: &tr}},
		{"op mismatch cleanup vs status", cleanupReq, transfers.Result{Operation: transfers.Status}},
		{"enqueue nil transfer", enqueueReq, transfers.Result{Operation: transfers.Enqueue}},
		{"enqueue with transfers slice", enqueueReq, transfers.Result{Operation: transfers.Enqueue, Transfer: &tr, Transfers: []transfers.Transfer{tr}}},
		{"enqueue with removedEntries", enqueueReq, transfers.Result{Operation: transfers.Enqueue, Transfer: &tr, RemovedEntries: 1}},
		{"enqueue with removedPartFiles", enqueueReq, transfers.Result{Operation: transfers.Enqueue, Transfer: &tr, RemovedPartFiles: 1}},
		{"enqueue direction mismatch", enqueueReq, transfers.Result{Operation: transfers.Enqueue, Transfer: modTr(func(x *transfers.Transfer) { x.Direction = transfers.Upload })}},
		{"enqueue localPath mismatch", enqueueReq, transfers.Result{Operation: transfers.Enqueue, Transfer: modTr(func(x *transfers.Transfer) { x.LocalPath = "other.bin" })}},
		{"enqueue bytesTransferred > req.MaxBytes", enqueueReq, transfers.Result{Operation: transfers.Enqueue, Transfer: modTr(func(x *transfers.Transfer) { x.BytesTransferred, x.TotalBytes = 1025, 0 })}},
		{"enqueue totalBytes > req.MaxBytes", enqueueReq, transfers.Result{Operation: transfers.Enqueue, Transfer: modTr(func(x *transfers.Transfer) { x.BytesTransferred, x.TotalBytes = 0, 1025 })}},
		{"status with removedEntries", statusOneReq, transfers.Result{Operation: transfers.Status, Transfer: &tr, RemovedEntries: 1}},
		{"status with removedPartFiles", statusOneReq, transfers.Result{Operation: transfers.Status, Transfer: &tr, RemovedPartFiles: 1}},
		{"status single nil transfer", statusOneReq, transfers.Result{Operation: transfers.Status}},
		{"status single with list", statusOneReq, transfers.Result{Operation: transfers.Status, Transfer: &tr, Transfers: []transfers.Transfer{tr}}},
		{"status single id mismatch", statusOneReq, transfers.Result{Operation: transfers.Status, Transfer: modTr(func(x *transfers.Transfer) { x.ID = validID2 })}},
		{"status list sets transfer", statusListReq, transfers.Result{Operation: transfers.Status, Transfer: &tr}},
		{"pause nil transfer", pauseReq, transfers.Result{Operation: transfers.Pause}},
		{"pause with list", pauseReq, transfers.Result{Operation: transfers.Pause, Transfer: &tr, Transfers: []transfers.Transfer{tr}}},
		{"pause with removedEntries", pauseReq, transfers.Result{Operation: transfers.Pause, Transfer: &tr, RemovedEntries: 1}},
		{"pause with removedPartFiles", pauseReq, transfers.Result{Operation: transfers.Pause, Transfer: &tr, RemovedPartFiles: 1}},
		{"pause id mismatch", pauseReq, transfers.Result{Operation: transfers.Pause, Transfer: modTr(func(x *transfers.Transfer) { x.ID = validID2 })}},
		{"pause still queued", pauseReq, transfers.Result{Operation: transfers.Pause, Transfer: modTr(func(x *transfers.Transfer) { x.State = transfers.StateQueued })}},
		{"pause still running", pauseReq, transfers.Result{Operation: transfers.Pause, Transfer: modTr(func(x *transfers.Transfer) { x.State = transfers.StateRunning })}},
		{"resume nil transfer", resumeReq, transfers.Result{Operation: transfers.Resume}},
		{"resume with list", resumeReq, transfers.Result{Operation: transfers.Resume, Transfer: &tr, Transfers: []transfers.Transfer{tr}}},
		{"resume with removedEntries", resumeReq, transfers.Result{Operation: transfers.Resume, Transfer: &tr, RemovedEntries: 1}},
		{"resume with removedPartFiles", resumeReq, transfers.Result{Operation: transfers.Resume, Transfer: &tr, RemovedPartFiles: 1}},
		{"resume id mismatch", resumeReq, transfers.Result{Operation: transfers.Resume, Transfer: modTr(func(x *transfers.Transfer) { x.ID = validID2 })}},
		{"resume cancelled state", resumeReq, transfers.Result{Operation: transfers.Resume, Transfer: modTr(func(x *transfers.Transfer) { x.State, x.Resumable = transfers.StateCancelled, false })}},
		{"cancel nil transfer", cancelReq, transfers.Result{Operation: transfers.Cancel}},
		{"cancel with list", cancelReq, transfers.Result{Operation: transfers.Cancel, Transfer: &tr, Transfers: []transfers.Transfer{tr}}},
		{"cancel with removedEntries", cancelReq, transfers.Result{Operation: transfers.Cancel, Transfer: &tr, RemovedEntries: 1}},
		{"cancel with removedPartFiles", cancelReq, transfers.Result{Operation: transfers.Cancel, Transfer: &tr, RemovedPartFiles: 1}},
		{"cancel id mismatch", cancelReq, transfers.Result{Operation: transfers.Cancel, Transfer: modTr(func(x *transfers.Transfer) { x.ID, x.State, x.Resumable = validID2, transfers.StateCancelled, false })}},
		{"cancel not cancelled state", cancelReq, transfers.Result{Operation: transfers.Cancel, Transfer: modTr(func(x *transfers.Transfer) { x.State, x.Resumable = transfers.StatePaused, false })}},
		{"cancel resumable true", cancelReq, transfers.Result{Operation: transfers.Cancel, Transfer: modTr(func(x *transfers.Transfer) { x.State, x.Resumable = transfers.StateCancelled, true })}},
		{"cleanup with transfer", cleanupReq, transfers.Result{Operation: transfers.Cleanup, Transfer: &tr}},
		{"cleanup with transfers slice", cleanupReq, transfers.Result{Operation: transfers.Cleanup, Transfers: []transfers.Transfer{tr}}},
		{"cleanup removedEntries > max", cleanupReq, transfers.Result{Operation: transfers.Cleanup, RemovedEntries: transfers.MaxActiveTransfers + 1}},
		{"cleanup removedPartFiles > max", cleanupReq, transfers.Result{Operation: transfers.Cleanup, RemovedPartFiles: transfers.MaxCleanedPartFiles + 1}},
	} {
		t.Run("accept/"+tc.name, func(t *testing.T) {
			if err := tc.req.Accept(tc.res); err == nil {
				t.Fatalf("Accept accepted invalid case %s", tc.name)
			}
		})
	}
	mustErrf(t, cleanupReq.Accept(transfers.Result{Operation: transfers.Cleanup, RemovedEntries: transfers.MaxActiveTransfers, RemovedPartFiles: transfers.MaxCleanedPartFiles}), "valid cleanup boundary rejected")
	mustErrf(t, statusListReq.Accept(transfers.Result{Operation: transfers.Status, Transfers: []transfers.Transfer{tr}}), "valid list status rejected")
	for _, tc := range []struct {
		name   string
		mutate func(*transfers.Transfer)
	}{
		{"invalid id", func(x *transfers.Transfer) { x.ID = "bad-id" }},
		{"invalid direction", func(x *transfers.Transfer) { x.Direction = "mirror" }},
		{"invalid localPath", func(x *transfers.Transfer) { x.LocalPath = "../escape.bin" }},
		{"invalid state", func(x *transfers.Transfer) { x.State = "stalled" }},
		{"negative bytesTransferred", func(x *transfers.Transfer) { x.BytesTransferred = -1 }},
		{"bytesTransferred > MaxBytes", func(x *transfers.Transfer) { x.BytesTransferred, x.TotalBytes = transfers.MaxBytes+1, 0 }},
		{"negative totalBytes", func(x *transfers.Transfer) { x.TotalBytes = -1 }},
		{"totalBytes > MaxBytes", func(x *transfers.Transfer) { x.TotalBytes = transfers.MaxBytes + 1 }},
		{"bytesTransferred > totalBytes", func(x *transfers.Transfer) { x.TotalBytes, x.BytesTransferred = 500, 501 }},
		{"failed resumable true", func(x *transfers.Transfer) { x.State, x.Resumable = transfers.StateFailed, true }},
		{"cancelled resumable true", func(x *transfers.Transfer) { x.State, x.Resumable = transfers.StateCancelled, true }},
		{"completed resumable true", func(x *transfers.Transfer) { x.State, x.Resumable = transfers.StateCompleted, true }},
		{"invalid sha256", func(x *transfers.Transfer) { x.SHA256 = "not-a-sha" }},
		{"error on non-failed state", func(x *transfers.Transfer) { x.State, x.Error = transfers.StatePaused, "transient" }},
		{"error too long", func(x *transfers.Transfer) {
			x.State, x.Resumable, x.Error = transfers.StateFailed, false, strings.Repeat("e", transfers.MaxErrorLength+1)
		}},
		{"error with control char", func(x *transfers.Transfer) {
			x.State, x.Resumable, x.Error = transfers.StateFailed, false, "line1\nline2"
		}},
		{"error with windows path", func(x *transfers.Transfer) {
			x.State, x.Resumable, x.Error = transfers.StateFailed, false, `cannot open C:\Users\you\file.bin`
		}},
		{"error with storage path", func(x *transfers.Transfer) {
			x.State, x.Resumable, x.Error = transfers.StateFailed, false, "failed at /storage/emulated/0/foo"
		}},
	} {
		t.Run("transfer/single/"+tc.name, func(t *testing.T) {
			if _, err := transfers.DecodeResult(mustJSON(t, transfers.Result{Operation: transfers.Status, Transfer: modTr(tc.mutate)})); err == nil {
				t.Fatalf("DecodeResult accepted invalid single transfer: %s", tc.name)
			}
		})
		t.Run("transfer/list/"+tc.name, func(t *testing.T) {
			if _, err := transfers.DecodeResult(mustJSON(t, transfers.Result{Operation: transfers.Status, Transfers: []transfers.Transfer{*modTr(tc.mutate)}})); err == nil {
				t.Fatalf("DecodeResult accepted invalid list element transfer: %s", tc.name)
			}
		})
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	mustErr(t, err)
	return string(b)
}

func TestAndroidTransferPolicyJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	classes := t.TempDir()
	workRoot := t.TempDir()
	compile := exec.Command(
		javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"TransferPolicy.java",
		filepath.Join("testdata", "TestFileMoves.java"),
		filepath.Join("testdata", "TransferPolicyTest.java"),
	)
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile TransferPolicy and JVM test: %v\n%s", err, output)
	}
	checkAndroid24FileAPIs(t, classes)
	run := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.TransferPolicyTest", workRoot)
	output, err := run.CombinedOutput()
	mustErrIf(t, err != nil, "run TransferPolicyTest: %v\n%s", err, output)
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidGofastrTransfersAdapterJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	work := t.TempDir()
	stubsDir := filepath.Join(work, "stubs")
	rendererDir := filepath.Join(work, "renderer")
	classes := filepath.Join(work, "classes")
	workRoot := t.TempDir()
	for _, dir := range []string{stubsDir, rendererDir, classes} {
		mustErr(t, os.MkdirAll(dir, 0o755))
	}
	var sources []string
	for rel, src := range androidAdapterStubs {
		dst := filepath.Join(stubsDir, filepath.FromSlash(rel))
		mustErr(t, os.MkdirAll(filepath.Dir(dst), 0o755))
		mustErr(t, os.WriteFile(dst, []byte(src), 0o600))
		sources = append(sources, dst)
	}
	for _, name := range []string{"ExtensionHost.java", "Extensions.java"} {
		content, err := renderandroid.Sources.ReadFile(name)
		mustErr(t, err)
		dst := filepath.Join(rendererDir, name)
		mustErr(t, os.WriteFile(dst, content, 0o600))
		sources = append(sources, dst)
	}
	sources = append(sources, "TransferPolicy.java", "GofastrTransfers.java", filepath.Join("testdata", "TestFileMoves.java"),
		filepath.Join("testdata", "GofastrTransfersAdapterTest.java"),
	)
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile unmodified GofastrTransfers + TransferPolicy against JVM stubs: %v\n%s", err, output)
	}
	checkAndroid24FileAPIs(t, classes)
	run := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.GofastrTransfersAdapterTest", workRoot)
	output, err := run.CombinedOutput()
	mustErrIf(t, err != nil, "run GofastrTransfersAdapterTest: %v\n%s", err, output)
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func checkAndroid24FileAPIs(t *testing.T, classes string) {
	t.Helper()
	pkg := filepath.Join(classes, "dev", "gofastr", "nativeui")
	entries, err := os.ReadDir(pkg)
	mustErr(t, err)
	for _, entry := range entries {
		name := entry.Name()
		if name != "TransferPolicy.class" && !strings.HasPrefix(name, "TransferPolicy$") && name != "GofastrTransfers.class" && !strings.HasPrefix(name, "GofastrTransfers$") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(pkg, name))
		mustErr(t, err)
		mustErrLogIf(t, bytes.Contains(data, []byte("java/nio/file/")), "%s references API 26 file APIs. The transfer extension supports API 24.", name)
	}
}

func TestAndroidTransfersCompileAgainstSDK(t *testing.T) {
	t.Parallel()
	pre := javacheck.RequireRenderer(t.Context(), t, 0)
	pre.CompileExtras(t.Context(), t, nil, "GofastrTransfers.java", "TransferPolicy.java")
	t.Logf("compiled against android-%d", pre.API)
}

var androidAdapterStubs = map[string]string{
	"android/system/ErrnoException.java": `package android.system;
public class ErrnoException extends Exception {
    public final int errno;
    public ErrnoException(String functionName, int errno) {
        super(functionName + ": " + errno);
        this.errno = errno;
    }
}`,
	"android/system/StructStat.java": `package android.system;
public class StructStat {
    public final int st_mode;
    public StructStat(int mode) { st_mode = mode; }
}`,
	"android/system/OsConstants.java": `package android.system;
public class OsConstants {
    public static final int ENOENT = 2;
    public static boolean S_ISLNK(int mode) { return mode == 0120000; }
}`,
	"android/system/Os.java": `package android.system;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.LinkOption;
import java.nio.file.Path;
import java.nio.file.Paths;
import dev.gofastr.nativeui.TestFileMoves;
public class Os {
    public static StructStat lstat(String path) throws ErrnoException {
        Path file = Paths.get(path);
        if (!Files.exists(file, LinkOption.NOFOLLOW_LINKS)) throw new ErrnoException("lstat", OsConstants.ENOENT);
        return new StructStat(Files.isSymbolicLink(file) ? 0120000 : 0);
    }

    public static void rename(String oldPath, String newPath) throws ErrnoException {
        try {
            TestFileMoves.replace(Paths.get(oldPath), Paths.get(newPath));
        } catch (IOException e) {
            throw new ErrnoException("rename", 5);
        }
    }
}`,
	"android/os/Bundle.java": `package android.os;
public class Bundle {}`,
	"android/content/Context.java": `package android.content;
import java.io.File;
public abstract class Context {
    public static final String CONNECTIVITY_SERVICE = "connectivity";
    public abstract File getFilesDir();
    public abstract Object getSystemService(String name);
    public abstract Context getApplicationContext();
}`,
	"android/content/Intent.java": `package android.content;
public class Intent {}`,
	"android/net/Uri.java": `package android.net;
public class Uri {}`,
	"android/net/Network.java": `package android.net;
public class Network {}`,
	"android/net/NetworkCapabilities.java": `package android.net;
public class NetworkCapabilities {
    public static final int NET_CAPABILITY_INTERNET = 12;
    public static final int NET_CAPABILITY_NOT_METERED = 11;
    private final boolean internet;
    private final boolean notMetered;
    public NetworkCapabilities(boolean internet, boolean notMetered) {
        this.internet = internet;
        this.notMetered = notMetered;
    }
    public boolean hasCapability(int capability) {
        if (capability == NET_CAPABILITY_INTERNET) return internet;
        if (capability == NET_CAPABILITY_NOT_METERED) return notMetered;
        return false;
    }
}`,
	"android/net/ConnectivityManager.java": `package android.net;
public class ConnectivityManager {
    private final Network active;
    private final NetworkCapabilities caps;
    public ConnectivityManager(Network active, NetworkCapabilities caps) {
        this.active = active;
        this.caps = caps;
    }
    public Network getActiveNetwork() { return active; }
    public NetworkCapabilities getNetworkCapabilities(Network network) {
        return network == active ? caps : null;
    }
}`,
	"android/view/View.java": `package android.view;
public class View {}`,
	"android/widget/TextView.java": `package android.widget;
import android.view.View;
public class TextView extends View {}`,
	"android/app/Application.java": `package android.app;
import android.os.Bundle;
import java.util.ArrayList;
import java.util.List;
public class Application {
    public interface ActivityLifecycleCallbacks {
        void onActivityCreated(Activity a, Bundle savedInstanceState);
        void onActivityStarted(Activity a);
        void onActivityResumed(Activity a);
        void onActivityPaused(Activity a);
        void onActivityStopped(Activity a);
        void onActivitySaveInstanceState(Activity a, Bundle outState);
        void onActivityDestroyed(Activity a);
    }
    private final List<ActivityLifecycleCallbacks> callbacks = new ArrayList<>();
    public synchronized void registerActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) {
        if (cb != null && !callbacks.contains(cb)) callbacks.add(cb);
    }
    public synchronized void unregisterActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) {
        callbacks.remove(cb);
    }
    public synchronized int registeredCallbackCount() {
        return callbacks.size();
    }
    public void dispatchActivityDestroyed(Activity a) {
        List<ActivityLifecycleCallbacks> copy;
        synchronized (this) { copy = new ArrayList<>(callbacks); }
        for (ActivityLifecycleCallbacks cb : copy) {
            cb.onActivityDestroyed(a);
        }
    }
}`,
	"android/app/Activity.java": `package android.app;
import android.content.Context;
import android.net.ConnectivityManager;
import java.io.File;
public class Activity extends Context {
    private final Application app;
    private final File filesDir;
    private final ConnectivityManager cm;
    private boolean finishing;
    public Activity(Application app, File filesDir, ConnectivityManager cm) {
        this.app = app;
        this.filesDir = filesDir;
        this.cm = cm;
    }
    public Application getApplication() { return app; }
    public boolean isFinishing() { return finishing; }
    public void setFinishing(boolean finishing) { this.finishing = finishing; }
    @Override public File getFilesDir() { return filesDir; }
    @Override public Object getSystemService(String name) {
        if (CONNECTIVITY_SERVICE.equals(name)) return cm;
        return null;
    }
    @Override public Context getApplicationContext() { return this; }
}`,
	"org/json/JSONException.java": `package org.json;
public class JSONException extends Exception {
    public JSONException(String message) { super(message); }
}`,
	"org/json/JSONArray.java": `package org.json;
import java.util.ArrayList;
import java.util.List;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public Object opt(int index) { return (index >= 0 && index < items.size()) ? items.get(index) : null; }
    public JSONObject optJSONObject(int index) {
        Object v = opt(index);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    @Override public String toString() { return items.toString(); }
}`,
	"org/json/JSONObject.java": `package org.json;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.Map;
public class JSONObject {
    private final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject put(String name, Object value) throws JSONException {
        if (name == null) throw new JSONException("null key");
        fields.put(name, value);
        return this;
    }
    public JSONObject put(String name, long value) throws JSONException {
        return put(name, Long.valueOf(value));
    }
    public JSONObject put(String name, int value) throws JSONException {
        return put(name, Integer.valueOf(value));
    }
    public JSONObject put(String name, boolean value) throws JSONException {
        return put(name, Boolean.valueOf(value));
    }
    public boolean has(String name) { return fields.containsKey(name); }
    public Object opt(String name) { return fields.get(name); }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    public String optString(String name, String fallback) {
        Object v = fields.get(name);
        if (v == null) return fallback;
        return v instanceof String ? (String) v : String.valueOf(v);
    }
    public long optLong(String name, long fallback) {
        Object v = fields.get(name);
        if (v instanceof Number) return ((Number) v).longValue();
        return fallback;
    }
    public boolean optBoolean(String name, boolean fallback) {
        Object v = fields.get(name);
        if (v instanceof Boolean) return ((Boolean) v).booleanValue();
        return fallback;
    }
    public JSONObject optJSONObject(String name) {
        Object v = fields.get(name);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public JSONArray optJSONArray(String name) {
        Object v = fields.get(name);
        return v instanceof JSONArray ? (JSONArray) v : null;
    }
    @Override public String toString() { return fields.toString(); }
}`,
}

func TestIOSManifestAndEmbeddedSource(t *testing.T) {
	t.Parallel()
	def := transfers.Definition()
	ios := def.Manifest.IOS
	if ios.Factory != "GofastrTransfers" || !slices.Equal(ios.Sources, []string{"GofastrTransfers.swift"}) || !slices.Equal(def.Manifest.Capabilities, []string{transfers.Name}) {
		t.Fatalf("unexpected iOS manifest: %+v", def.Manifest)
	}
	source, err := def.Assets.ReadFile(ios.Sources[0])
	mustErr(t, err)
	mustErrIf(t, !bytes.Contains(source, []byte(ios.Factory+": MobileServiceExtensionFactory")) || !bytes.Contains(source, []byte(`static let name = "`+transfers.Name+`"`)),
		"embedded service factory does not match the manifest")
}

func TestIOSTransfersCompileAgainstSDK(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("iOS compilation requires macOS and Xcode")
	}
	if _, err := swiftcheck.SDKPath("iphoneos"); err != nil {
		t.Skipf("no iOS SDK: %v", err)
	}
	dir := t.TempDir()
	var extras []string
	write := func(name string, src []byte) {
		path := filepath.Join(dir, name)
		mustErr(t, os.WriteFile(path, src, 0o600))
		extras = append(extras, path)
	}
	def := transfers.Definition()
	for _, name := range def.Manifest.IOS.Sources {
		source, err := def.Assets.ReadFile(name)
		mustErr(t, err)
		write(name, source)
	}
	write("Registration.swift", []byte("func registerTransfers() { MobileServiceExtensions.install(["+def.Manifest.IOS.Factory+".self]) }"))
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSDeviceSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	mustErrf(t, err, "compile transfer extension with UIKit host")
	if _, err := pre.CompileExtras(t.Context(), dir, true, nil, extras...); err != nil {
		t.Fatalf("compile transfer extension with UIKit host: %v", err)
	}
}

func TestIOSTransfersSwiftPolicy(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("executable Foundation checks require macOS")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("Swift toolchain unavailable")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "checks")
	if out, err := exec.Command("xcrun", "--sdk", "macosx", "swiftc", "-parse-as-library", "-o", binary,
		"GofastrTransfers.swift", filepath.Join("testdata", "TransfersChecks.swift")).CombinedOutput(); err != nil {
		t.Fatalf("compile Swift policy checks: %v\n%s", err, out)
	}
	if out, err := exec.Command(binary, dir).CombinedOutput(); err != nil {
		t.Fatalf("run Swift policy checks: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "status.json"))
	mustErr(t, err)
	result, err := transfers.DecodeResult(string(raw))
	mustErrf(t, err, "decode restored Swift status")
	mustErrf(t, (transfers.Request{Operation: transfers.Status}).Accept(result), "accept restored Swift status")
}
