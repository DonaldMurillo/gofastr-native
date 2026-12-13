package nativeui

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/device/securestore"
)

func TestLockFencesActiveProtectedServiceAndScrubsCachedContent(t *testing.T) {
	checkProtectedServiceLock(t, false, false)
}

func TestLockDuringProtectedServiceAdmission(t *testing.T) {
	t.Run("authorized", func(t *testing.T) { checkProtectedServiceLock(t, true, false) })
	t.Run("denied", func(t *testing.T) { checkProtectedServiceLock(t, true, true) })
}

func checkProtectedServiceLock(t *testing.T, duringAdmission, deny bool) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	var admitting atomic.Bool
	var locked atomic.Int32
	app, err := New("/locked", Route{Path: "/locked", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Locked", Text: "Authenticate"}, nil
	}},
		Route{Path: "/private", Screen: func(context.Context, Request) (Screen, error) {
			if admitting.Load() {
				close(entered)
				<-release
				if deny {
					return Screen{}, unavailableAction("read")
				}
			}
			return Screen{Title: "Protected", Protection: &ScreenProtection{LockRoute: "/locked"}, Form: &Form{Fields: []Field{{Key: "body", Label: "Note", Kind: "multiline", Value: "private fixture text"}}}, Actions: []Action{{ID: "read", Label: "Read"}}}, nil
		}, Actions: map[string]Handle{
			"read": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "read", Commit: true, SecureStorage: &securestore.Request{Operation: securestore.Get, Key: "note", Protection: securestore.Biometric, Reason: "Open note"}}}, nil
			},
		}, Services: map[string]ServiceRespond{"read": func(context.Context, Request, ServiceResult) (Result, error) {
			close(entered)
			<-release
			return Result{Announcement: "private returned fixture text"}, nil
		}}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{OnLock: func() { locked.Add(1) }})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	hello := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityPrivacy: SupportAvailable, CapabilitySecureStorage: SupportAvailable}}})
	opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/private"})
	other := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityPrivacy: SupportAvailable}}})
	otherOpened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: other.Connection, Route: "/private"})
	if otherOpened.Error != nil {
		t.Fatal(otherOpened.Error)
	}
	base := Command{Connection: hello.Connection, Instance: opened.Instance, Action: "read", RequestID: "read"}
	base.Kind = "action"
	if reply := serviceCommand(t, ctx, runtime, base); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	base.Kind, base.Version = "complete", ProtocolVersion
	if duringAdmission {
		admitting.Store(true)
	} else {
		shown := serviceCommand(t, ctx, runtime, base)
		if shown.Error != nil || shown.ServiceID == "" {
			t.Fatal("protected service was not admitted")
		}
		base = Command{Version: 1, Kind: "service-result", Connection: hello.Connection, Instance: opened.Instance, RequestID: "received", ServiceID: shown.ServiceID, ServiceResult: &ServiceResult{Status: EffectCompleted, SecureStorage: &securestore.Result{Found: true, Value: []byte("read bytes")}}}
	}
	session := runtime.sessions[opened.Instance]
	result := make(chan Reply, 1)
	go func() { result <- runtime.Handle(ctx, base) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("service did not start")
	}
	if reply := serviceCommand(t, ctx, runtime, Command{Kind: "lock", Connection: hello.Connection}); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	close(release)
	var reply Reply
	select {
	case reply = <-result:
	case <-time.After(5 * time.Second):
		t.Fatal("revoked service did not settle")
	}
	encoded, _ := json.Marshal(reply)
	if reply.Error == nil || reply.Error.Code != "expired" || reply.Editor != nil || reply.Response != nil || reply.ServiceID != "" || strings.Contains(string(encoded), "private") {
		t.Errorf("locked service returned error %v, editor present = %t, response present = %t", reply.Error, reply.Editor != nil, reply.Response != nil)
	}
	if session.active || !session.closed || session.editor != nil || session.screen.Form != nil || session.service != nil || len(session.actions) != 0 || locked.Load() != 1 {
		t.Fatal("protected runtime retained live content after lock")
	}
	if reply := serviceCommand(t, ctx, runtime, Command{Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: base.RequestID}); reply.Error == nil {
		t.Fatal("locked service replay remained readable")
	}
	if reply := serviceCommand(t, ctx, runtime, Command{Kind: "checkpoint", Connection: other.Connection, Instance: otherOpened.Instance}); reply.Error == nil {
		t.Fatal("application-wide lock retained another connection's protected editor")
	}
}

func TestProtectedFormRejectsDurableDrafts(t *testing.T) {
	app, err := New("/locked", Route{Path: "/locked", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Locked", Text: "Locked"}, nil }}, Route{Path: "/private", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Private", Protection: &ScreenProtection{LockRoute: "/locked"}, Form: &Form{Fields: []Field{{Key: "body", Label: "Note", Kind: "multiline"}}, Draft: &Draft{Key: "plaintext"}}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Render(context.Background(), "/private", nil); err == nil {
		t.Fatal("protected form could write plaintext drafts")
	}
}

func TestLockFencesProtectedScreenStillOpening(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	app, err := New("/locked", Route{Path: "/locked", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Locked", Text: "Authenticate"}, nil
	}}, Route{Path: "/private", Screen: func(context.Context, Request) (Screen, error) {
		close(entered)
		<-release
		return Screen{Title: "Private", Text: "private opening fixture", Protection: &ScreenProtection{LockRoute: "/locked"}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := serviceCommand(t, context.Background(), runtime, Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[Capability]Support{CapabilityPrivacy: SupportAvailable, CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable}}})
	if hello.Error != nil {
		t.Fatal(hello.Error)
	}
	result := make(chan Reply, 1)
	go func() {
		result <- runtime.Handle(context.Background(), Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/private"})
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("screen did not start opening")
	}
	if reply := serviceCommand(t, context.Background(), runtime, Command{Kind: "lock", Connection: hello.Connection}); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	close(release)
	select {
	case reply := <-result:
		if reply.Error == nil || reply.Screen != nil || reply.Instance != "" {
			t.Fatal("locked in-flight open returned private content")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("opening screen did not settle")
	}
}

func TestRevokedExportRejectsNumericDrafts(t *testing.T) {
	export := revokedExport{fileID: "file"}
	command := Command{Kind: "file-result", FileID: "file", RequestID: "result",
		FileResult: &FileResult{Status: EffectCompleted}, DraftNumbers: map[string]string{"amount": "1,2"}}
	if reply := export.settle(command, Reply{}); reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("revoked export accepted editor data: %+v", reply)
	}
	command.DraftNumbers = nil
	command.FileResult.Media = &photos.MediaPickResult{Items: []photos.MediaItem{
		{Kind: photos.MediaPhoto, Name: "a.jpg", MediaType: "image/jpeg", Size: 10},
	}}
	if reply := export.settle(command, Reply{}); reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("revoked export accepted media payload: %+v", reply)
	}
	command.FileResult.Media = nil
	if reply := export.settle(command, Reply{}); reply.Error != nil {
		t.Fatal(reply.Error)
	}
}

func TestRevokedExportReserveReclaimsSettledReceiptFirst(t *testing.T) {
	now := time.Unix(0, 0)
	runtime := &Runtime{
		options:        RuntimeOptions{Now: func() time.Time { return now }},
		revokedExports: make(map[string]*revokedExport),
	}
	retain := func(instance string) {
		now = now.Add(time.Millisecond)
		runtime.retainRevokedExport(&runtimeSession{instance: instance, connection: "renderer"}, &runtimeFiles{id: instance})
	}
	report := func(instance string) Reply {
		return runtime.settleRevokedExport(Command{Kind: "file-result", Connection: "renderer", Instance: instance,
			FileID: instance, RequestID: "result", FileResult: &FileResult{Status: EffectCompleted}}, Reply{}, "Expired")
	}

	for i := range maxRevokedExports {
		retain(strconv.Itoa(i))
	}
	settled := strconv.Itoa(maxRevokedExports - 1)
	if reply := report(settled); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	if reply := runtime.settleRevokedExport(Command{Kind: "complete", Connection: "renderer", Instance: settled,
		RequestID: "result"}, Reply{}, "Expired"); reply.Error != nil {
		t.Fatal(reply.Error)
	}

	retain("new")
	if got := len(runtime.revokedExports); got != maxRevokedExports {
		t.Fatalf("retained %d receipts, want %d", got, maxRevokedExports)
	}
	if reply := report("0"); reply.Error != nil {
		t.Fatalf("a settled receipt displaced the oldest pending result: %v", reply.Error)
	}
	if reply := report(settled); reply.Error == nil || reply.Error.Code != "expired" {
		t.Fatalf("settled receipt was not reclaimed: %+v", reply)
	}
	if reply := report("new"); reply.Error != nil {
		t.Fatalf("new result could not settle: %v", reply.Error)
	}
}
