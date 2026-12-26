//gofastr:test-reads examples/notes/

package notesnative

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notes"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesapp"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesbackup"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesterminal"
	"github.com/DonaldMurillo/gofastr-native/mobilehost"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr/core/handler"
	"github.com/DonaldMurillo/gofastr/framework/localapp"
	"github.com/DonaldMurillo/gofastr/framework/owner"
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

func TestNativeCommandsPersistAcrossRestarts(t *testing.T) {
	defer func() { _ = Stop(); owner.SetExtractor(nil) }()
	if _, err := List(""); err == nil {
		t.Fatal("command ran before startup")
	}
	directory := filepath.Join(t.TempDir(), "first-launch", "app")
	mustErr(t, Start(directory))
	if err := Start(directory); err == nil {
		t.Fatal("duplicate startup accepted")
	}
	created, err := Save("", "A native idea", "Written without a WebView.")
	mustErr(t, err)
	if _, err := Save(created.ID, "  ", "Keep my draft"); err == nil || !strings.Contains(err.Error(), "title") {
		t.Fatalf("native validation: %v", err)
	}
	if _, err := Save(created.ID, "A native idea", "Edited with native controls."); err != nil {
		t.Fatal(err)
	}
	mustErr(t, Stop())
	mustErr(t, Start(directory))
	items, err := List("native")
	mustErrIf(t, err != nil || items.Count() != 1 || items.Item(0).Body != "Edited with native controls.", "persisted native search: %+v %v", items, err)
	mustErrIf(t, items.Item(-1) != nil || items.Item(1) != nil, "out-of-range native snapshot access")
	if _, err := Get("missing"); err == nil {
		t.Fatal("missing note was returned")
	}
	mustErr(t, Stop())
	mustErr(t, Start(t.TempDir()))
	if _, err := Get(created.ID); err == nil {
		t.Fatal("another installation can read the first one's data")
	}
}

func TestRendererCommandDraftRecoveryAndReceipts(t *testing.T) {
	defer func() { _ = Stop(); owner.SetExtractor(nil) }()
	directory := t.TempDir()
	mustErr(t, Start(directory))
	call := func(command nativeui.Command) nativeui.Reply {
		t.Helper()
		command.Version = nativeui.ProtocolVersion
		payload, err := json.Marshal(command)
		mustErr(t, err)
		encoded, err := Command(string(payload))
		mustErr(t, err)
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(encoded), &reply); err != nil || reply.Error != nil {
			t.Fatalf("command %s: %+v, %v", command.Kind, reply.Error, err)
		}
		return reply
	}
	hello := nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
		nativeui.CapabilityDrafts: nativeui.SupportAvailable, nativeui.CapabilitySharing: nativeui.SupportAvailable,
	}}}
	connection := call(hello).Connection
	opened := call(nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/new"})
	command := nativeui.Command{Kind: "checkpoint", Connection: connection, Instance: opened.Instance, Revision: 1, Values: map[string]string{"title": "Recovered Go draft", "body": "Survives process lifecycle"}}
	if reply := call(command); !reply.Editor.DraftStored {
		t.Fatal("checkpoint not durable")
	}
	mustErr(t, Stop())
	mustErr(t, Start(directory))
	connection = call(hello).Connection
	opened = call(nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/new"})
	if !opened.Editor.Restored || opened.Editor.Values["title"] != "Recovered Go draft" {
		t.Fatalf("draft did not survive restart: %+v", opened.Editor)
	}
	command.Connection, command.Instance, command.Kind, command.Action, command.RequestID = connection, opened.Instance, "action", "share", "share-recovered"
	call(command)
	command.Kind = "complete"
	completed := call(command)
	mustErrIf(t, completed.Response.Service == nil || completed.Response.Service.Share.Text != "Recovered Go draft\n\nSurvives process lifecycle" || completed.ServiceID == "",
		"share did not use the recovered editing buffer")
	command.Kind, command.RequestID = "service-result", "share-cancelled"
	command.ServiceID, command.ServiceResult = completed.ServiceID, &nativeui.ServiceResult{Status: nativeui.EffectCancelled}
	if receipt := call(command); !strings.Contains(receipt.Response.Announcement, "cancelled") {
		t.Fatal("share cancellation was not observed")
	}
}

func TestGoDefinedNativeScreenFlow(t *testing.T) {
	defer func() { _ = Stop(); owner.SetExtractor(nil) }()
	if _, err := Render(Root(), "{}"); err == nil {
		t.Fatal("screen rendered before startup")
	}
	mustErr(t, Start(t.TempDir()))
	decode := func(encoded string, err error) nativeui.Response {
		t.Helper()
		mustErr(t, err)
		var response nativeui.Response
		mustErr(t, json.Unmarshal([]byte(encoded), &response))
		return response
	}
	list := decode(Render(Root(), "{}"))
	if list.Screen.Title != "Notes" || list.Screen.List == nil || len(list.Screen.List.Rows) != 0 {
		t.Fatalf("initial screen: %+v", list.Screen)
	}
	editor := decode(Dispatch(Root(), "new", "{}"))
	mustErrIf(t, editor.Navigation.Kind != "push" || editor.Screen.Form.Fields[0].Key != "title" || editor.Screen.Route != "/notes/new", "new screen: %+v", editor)
	if _, err := Dispatch(editor.Screen.Route, "save", `{"title":" ","body":"Retain my text"}`); err == nil {
		t.Fatal("invalid title was saved")
	}
	saved := decode(Dispatch(editor.Screen.Route, "save", `{"title":"Defined in Go","body":"Rendered with real UIKit"}`))
	mustErrIf(t, saved.Navigation.Kind != "pop" || !saved.ClearDraft || saved.Announcement != "Note saved", "save effects: %+v", saved)
	list = decode(Render(Root(), `{"search":"Defined"}`))
	if len(list.Screen.List.Rows) != 1 {
		t.Fatalf("search: %+v", list.Screen.List)
	}
	row := list.Screen.List.Rows[0]
	editor = decode(Render(row.Destination, "{}"))
	mustErrIf(t, editor.Screen.Form.Fields[1].Value != "Rendered with real UIKit", "editor does not contain persisted content")
	shared := decode(Dispatch(row.Destination, "share", `{"title":"Unsaved title","body":"Unsaved body"}`))
	mustErrIf(t, shared.Service == nil || shared.Service.Share.Text != "Unsaved title\n\nUnsaved body" || shared.Navigation != nil || shared.ClearDraft,
		"share changed the draft: %+v", shared)
	decode(Dispatch(row.Destination, "save", `{"title":"Updated in Go","body":"Still native"}`))
	note, err := Get(row.ID)
	mustErrIf(t, err != nil || note.Title != "Updated in Go", "Go-defined action did not reach shared service: %+v %v", note, err)
	about := decode(Dispatch(Root(), "about", "{}"))
	mustErrIf(t, about.Navigation.Kind != "sheet" || about.Screen.Text == "", "about sheet: %+v", about)
	if closed := decode(Dispatch(about.Screen.Route, "close", "{}")); closed.Navigation.Kind != "dismiss" {
		t.Fatal("sheet did not dismiss")
	}
	if _, err := Render("/notes/missing", "{}"); err == nil {
		t.Fatal("missing note screen rendered")
	}
	if _, err := Dispatch(Root(), "delete-everything", "{}"); err == nil {
		t.Fatal("unknown native action accepted")
	}
}

func TestNotesApplicationHasNoPlatformScreenSource(t *testing.T) {
	err := filepath.WalkDir("..", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		for _, extension := range []string{".swift", ".swift.tmpl", ".java", ".java.tmpl", ".m"} {
			mustErrLogIf(t, !entry.IsDir() && strings.HasSuffix(name, extension), "application owns platform screen source: %s", name)
		}
		return nil
	})
	mustErr(t, err)
}

func TestNativeNotesOpenInWebAndTerminal(t *testing.T) {
	defer func() { _ = Stop(); owner.SetExtractor(nil) }()
	directory := t.TempDir()
	mustErr(t, Start(directory))
	created, err := Save("", "Native to web", "Shared behavior, independent screens.")
	mustErr(t, err)
	mustErr(t, Stop())
	app, host, err := notesapp.Build(directory, "")
	mustErr(t, err)
	mustErr(t, host.Start())
	t.Cleanup(func() { _ = host.Stop(context.Background()) })
	response, err := host.Do(context.Background(), &mobilehost.Request{Method: "GET", URL: mobilehost.DefaultOrigin + "/notes/" + created.ID})
	mustErrIf(t, err != nil || response.Status != 200 || !strings.Contains(string(response.Body), created.Body),
		"native note did not reach the web presentation: %+v %v", response, err)
	user, err := localapp.LoadOrMint(directory)
	mustErr(t, err)
	ctx := handler.SetUser(context.Background(), user)
	var output bytes.Buffer
	mustErr(t, notesterminal.Run(ctx, notesapp.Service(app), strings.NewReader("open "+created.ID+"\nquit\n"), &output))
	if !strings.Contains(output.String(), created.Body) {
		t.Fatalf("native note did not reach terminal: %s", output.String())
	}
}

func TestNativeStartupDoesNotDependOnWebPresentation(t *testing.T) {
	defer func() { _ = Stop(); owner.SetExtractor(nil) }()
	output, err := exec.Command("go", "list", "-deps", "github.com/DonaldMurillo/gofastr-native/examples/notes/notesnative").CombinedOutput()
	mustErrIf(t, err != nil, "native dependency boundary: %v\n%s", err, output)
	for _, dependency := range strings.Fields(string(output)) {
		for _, forbidden := range []string{
			"github.com/DonaldMurillo/gofastr-native/examples/notes/notesapp",
			"github.com/DonaldMurillo/gofastr-native/examples/notes/notesweb",
			"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui",
			"github.com/DonaldMurillo/gofastr-native/render/webview",
		} {
			mustErrLogIf(t, dependency == forbidden, "native bootstrap depends on a web presentation: %s", dependency)
		}
	}
	mustErr(t, Start(filepath.Join(t.TempDir(), "fresh", "native")))
	state.Lock()
	host := state.host
	state.Unlock()
	for _, route := range []string{"/", "/notes", "/notes/new", "/__gofastr-mobile/bridge.js"} {
		response, err := host.Do(context.Background(), &mobilehost.Request{URL: mobilehost.DefaultOrigin + route})
		mustErrIf(t, response != nil || !errors.Is(err, mobilehost.ErrServiceOnly), "native startup exposed HTTP route %s: %+v %v", route, response, err)
	}
	if _, err := Render(Root(), "{}"); err != nil {
		t.Fatalf("removing the web UI broke native screens: %v", err)
	}
}

func TestNativeRefusesForeignIdentityBeforeOpeningData(t *testing.T) {
	defer func() { _ = Stop(); owner.SetExtractor(nil) }()
	owner.SetExtractor(func(context.Context) (any, bool) { return "auth-owner", true })
	directory := filepath.Join(t.TempDir(), "not-created")
	if err := Start(directory); err == nil || !strings.Contains(err.Error(), "authenticator") {
		t.Fatalf("foreign authenticator = %v", err)
	}
	if _, err := os.Stat(directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused startup created installation data: %v", err)
	}
	if id, ok := owner.GetExtractor()(context.Background()); !ok || id != "auth-owner" {
		t.Fatal("native bootstrap replaced the authenticator")
	}
	if _, err := Save("", "Not started", "No"); err == nil {
		t.Fatal("failed startup admitted a command")
	}
	owner.SetExtractor(nil)
	mustErrf(t, Start(directory), "refused startup prevented a later valid startup")
}

func TestNativeMigrationFailureCanRestartWithoutReminting(t *testing.T) {
	defer func() { _ = Stop(); owner.SetExtractor(nil) }()
	directory := t.TempDir()
	data, err := localapp.Open(directory)
	mustErr(t, err)
	identity, secret := data.User.GetID(), data.Secret
	if _, err := data.DB.Exec("CREATE VIEW notes AS SELECT 'invalid' AS id"); err != nil {
		t.Fatal(err)
	}
	mustErr(t, data.Close())
	if err := Start(directory); err == nil || !strings.Contains(err.Error(), "migrate") {
		t.Fatalf("invalid persisted schema started: %v", err)
	}
	if _, err := List(""); err == nil {
		t.Fatal("failed startup published its service")
	}
	mustErrf(t, Stop(), "failed startup requires extra teardown")
	data, err = localapp.Open(directory)
	mustErr(t, err)
	mustErrIf(t, data.User.GetID() != identity || data.Secret != secret, "failed startup replaced installation identity")
	if _, err := data.DB.Exec("DROP VIEW notes"); err != nil {
		t.Fatal(err)
	}
	mustErr(t, data.Close())
	mustErrf(t, Start(directory), "corrected installation cannot restart")
	created, err := Save("", "After migration repair", "Lifecycle was not duplicated.")
	mustErrIf(t, err != nil || created.ID == "", "recovered native service: %+v %v", created, err)
	state.Lock()
	userID := state.user.GetID()
	state.Unlock()
	mustErrIf(t, userID != identity, "recovered startup reminted identity")
}

func TestStopDrainsCommandsWithoutHoldingLifecycleLock(t *testing.T) {
	defer func() { _ = Stop(); owner.SetExtractor(nil) }()
	directory := t.TempDir()
	mustErr(t, Start(directory))
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	nestedResult := make(chan error, 1)
	screens, err := nativeui.New("/wait", nativeui.Route{
		Path: "/wait",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Waiting", Text: "Wait for the lifecycle test.", Actions: []nativeui.Action{{ID: "wait", Label: "Wait"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"wait": func(ctx context.Context, _ nativeui.Request) (nativeui.Result, error) {
			if _, err := List(""); err != nil {
				return nativeui.Result{}, err
			}
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return nativeui.Result{}, ctx.Err()
			}
			_, err := List("")
			nestedResult <- err
			return nativeui.Result{}, nil
		}},
	})
	mustErr(t, err)
	state.Lock()
	state.screens = screens
	service := state.service
	ctx := handler.SetUser(context.Background(), state.user)
	state.Unlock()
	commandDone := make(chan error, 1)
	go func() { _, err := Dispatch("/wait", "wait", "{}"); commandDone <- err }()
	select {
	case <-entered:
	case err := <-commandDone:
		t.Fatalf("command failed before entering its handler: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("command could not call another native boundary without deadlocking")
	}
	stops := make(chan error, 2)
	for range 2 {
		go func() { stops <- Stop() }()
	}
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(5 * time.Second)
	for {
		state.Lock()
		stopping := state.stopping != nil
		state.Unlock()
		if stopping {
			break
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatal("Stop could not close command admission during an active command")
		}
	}
	if _, err := List(""); err == nil {
		t.Fatal("Stop admitted another list")
	}
	if _, err := Save("", "Too late", "No"); err == nil {
		t.Fatal("Stop admitted another save")
	}
	if _, err := Render("/wait", "{}"); err == nil {
		t.Fatal("Stop admitted another render")
	}
	if _, err := Dispatch("/wait", "wait", "{}"); err == nil {
		t.Fatal("Stop admitted another dispatch")
	}
	if err := Start(directory); err == nil {
		t.Fatal("startup overlapped a draining runtime")
	}
	if _, err := service.List(ctx, ""); err != nil {
		t.Fatalf("Stop closed the database under an admitted command: %v", err)
	}
	select {
	case err := <-stops:
		t.Fatalf("Stop returned before the command completed: %v", err)
	default:
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case err := <-nestedResult:
		if err == nil {
			t.Fatal("a callback bypassed closed admission")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stop held a business lock across the callback wait")
	}
	select {
	case err := <-commandDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("admitted command did not finish")
	}
	for range 2 {
		select {
		case err := <-stops:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("concurrent Stop did not observe completed shutdown")
		}
	}
	if _, err := service.List(ctx, ""); err == nil {
		t.Fatal("shutdown left the service's database open")
	}
	mustErrf(t, Start(directory), "runtime cannot restart after its operations drain")
}

func TestBindingRestartWithoutSaveCompletionRetainsUnknownAndNewestText(t *testing.T) {
	directory := startApp(t)
	note, err := Save("", "Saved baseline", "Saved body")
	mustErr(t, err)
	connection := servicesHello(t)
	route := fmt.Sprintf("/notes/%s", note.ID)
	opened := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: route})
	command := nativeui.Command{Kind: "action", Connection: connection, Instance: opened.Instance, RequestID: "interrupted-save", Action: "save", Revision: 1, Values: map[string]string{"title": "Committed title", "body": "Committed body"}}
	if reply := showcaseCommand(t, command); reply.Error != nil || reply.Editor == nil || !reply.Editor.Pending {
		t.Fatalf("save did not reach pending settlement: %+v", reply)
	}
	command.Kind, command.Revision, command.Values["body"] = "checkpoint", 2, "New typing after commit"
	if reply := showcaseCommand(t, command); reply.Error != nil || !reply.Editor.DraftStored {
		t.Fatalf("newer pending text was not durable: %+v", reply)
	}
	mustErr(t, Stop())
	mustErr(t, Start(directory))
	connection = servicesHello(t)
	recovered := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: route})
	mustErrIf(t, recovered.Error != nil || recovered.Response != nil || !recovered.Editor.Unknown || !recovered.Editor.Restored || recovered.Editor.CanLeave || recovered.Editor.Values["body"] != "New typing after commit" || recovered.Editor.Baseline["body"] != "Committed body",
		"binding restart lost uncertain save/newer edits: %+v", recovered)
	command.Connection, command.Instance, command.Revision = connection, recovered.Instance, 1
	for _, choice := range []string{"keep", "discard"} {
		command.Kind, command.Choice = "leave", choice
		if reply := showcaseCommand(t, command); reply.Editor == nil || reply.Editor.CanLeave || !reply.Editor.Unknown || reply.Editor.Values["body"] != "New typing after commit" {
			t.Fatalf("restart allowed unsafe %s: %+v", choice, reply)
		}
	}
	command.Kind, command.RequestID = "action", "retry-must-not-write"
	if reply := showcaseCommand(t, command); reply.Error == nil || reply.Response != nil {
		t.Fatalf("unknown restart admitted another save: %+v", reply)
	}
	saved, err := Get(note.ID)
	mustErrIf(t, err != nil || saved.Body != "Committed body", "blocked retry changed repository: %+v %v", saved, err)
	items, err := List("")
	mustErrIf(t, err != nil || items.Count() != 1, "restart replayed create: %+v %v", items, err)
}

func TestBindingFilesystemDraftFaultBlocksWriteAndKeep(t *testing.T) {
	directory := startApp(t)
	note, err := Save("", "Saved baseline", "Saved body")
	mustErr(t, err)
	connection := servicesHello(t)
	route := fmt.Sprintf("/notes/%s", note.ID)
	opened := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: route})
	drafts, backup := filepath.Join(directory, "mobile-drafts"), filepath.Join(directory, "drafts-backup")
	mustErr(t, os.Rename(drafts, backup))
	t.Cleanup(func() { _ = os.Remove(drafts); _ = os.Rename(backup, drafts) })
	mustErr(t, os.WriteFile(drafts, []byte("not a draft directory"), 0o600))
	command := nativeui.Command{Kind: "action", Connection: connection, Instance: opened.Instance, RequestID: "faulted-save", Action: "save", Revision: 1, Values: map[string]string{"title": "Must remain local", "body": "Must not be written"}}
	if reply := showcaseCommand(t, command); reply.Error == nil || reply.Error.Code != "draft" || reply.Response != nil || reply.Editor == nil || reply.Editor.DraftStored || reply.Editor.Values["body"] != command.Values["body"] {
		t.Fatalf("filesystem fault did not block write: %+v", reply)
	}
	command.Kind, command.Choice = "leave", "keep"
	if reply := showcaseCommand(t, command); reply.Error == nil || reply.Editor.CanLeave || reply.Editor.Values["body"] != command.Values["body"] {
		t.Fatalf("filesystem fault allowed leave or lost buffer: %+v", reply)
	}
	saved, err := Get(note.ID)
	mustErrIf(t, err != nil || saved.Title != "Saved baseline" || saved.Body != "Saved body", "uncheckpointed save reached repository: %+v %v", saved, err)
	mustErr(t, os.Remove(drafts))
	mustErr(t, os.Rename(backup, drafts))
	command.Kind = "action"
	if reply := showcaseCommand(t, command); reply.Error != nil {
		t.Fatalf("unexecuted save could not recover after storage repair: %+v", reply)
	}
	command.Kind = "complete"
	if reply := showcaseCommand(t, command); reply.Error != nil || !reply.Editor.CanLeave {
		t.Fatalf("repaired save could not settle: %+v", reply)
	}
}

func TestBackupReviewAndRestoreThroughSharedProtocol(t *testing.T) {
	startApp(t)
	connection := devicesHello(t)
	settings := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/settings"})
	found := false
	for _, row := range settings.Screen.List.Rows {
		found = found || row.Destination == "/settings/backup"
	}
	mustErrIf(t, !found, "backup settings missing")
	document, err := notesbackup.Encode(notesbackup.Bundle{Format: "gofastr-notes", Version: 1, Notes: []notesbackup.Record{{Note: notes.Note{ID: "foreign", Title: "Reviewed backup", Body: "Restored text", Details: notes.Details{Tag: "work"}}, Files: []files.Document{{Name: "brief.txt", MediaType: "text/plain", Data: []byte("exact")}}}}})
	mustErr(t, err)
	opened := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/settings/backup"})
	picked := filesAction(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "choose", Action: "restore"})
	result := filesActionResult(t, nativeui.Command{Kind: "file-result", Connection: connection, Instance: opened.Instance, RequestID: "picked", FileID: picked.FileID, FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted, File: &document}})
	items, _ := List("")
	mustErrIf(t, items.Count() != 0, "file picker restored without review")
	review := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: result.Response.Navigation.Route})
	mustErrIf(t, review.Error != nil || !strings.Contains(review.Screen.List.Header, "1 to restore"), "review: %+v", review)
	filesAction(t, nativeui.Command{Connection: connection, Instance: review.Instance, RequestID: "apply", Action: "apply"})
	items, _ = List("")
	mustErrIf(t, items.Count() != 1 || items.Item(0).Body != "Restored text", "reviewed restore failed")
	exported := filesAction(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "export", Action: "export"})
	mustErrIf(t, exported.Response.Files == nil || exported.Response.Files.Export == nil, "backup not exported through existing files adapter")
	bundle, err := notesbackup.Decode(exported.Response.Files.Export.Data)
	mustErrIf(t, err != nil || len(bundle.Notes) != 1 || len(bundle.Notes[0].Files) != 1, "backup export: %v", err)
}

func TestConflictingEditorKeepsDraftAndCanSaveTextCopy(t *testing.T) {
	startApp(t)
	note, err := Save("", "Original", "Original text")
	mustErr(t, err)
	connection := devicesHello(t)
	editor := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/" + note.ID})
	if _, err := Save(note.ID, "Other editor", "Newer saved text"); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{"title": "My draft", "body": "Keep unsaved text"}
	failed := showcaseCommand(t, nativeui.Command{Kind: "action", Connection: connection, Instance: editor.Instance, RequestID: "stale-save", Action: "save", Values: values, Revision: 1})
	failed = showcaseCommand(t, nativeui.Command{Kind: "complete", Connection: connection, Instance: editor.Instance, RequestID: "stale-save", Values: values, Revision: 1})
	mustErrIf(t, failed.Error == nil || failed.Error.Code != "conflict" || failed.Editor.Values["body"] != values["body"] || !failed.Editor.Dirty, "stale save: %+v", failed)
	current, _ := Get(note.ID)
	mustErrIf(t, current.Body != "Newer saved text", "stale save overwrote a newer note")
	copy := filesAction(t, nativeui.Command{Connection: connection, Instance: editor.Instance, RequestID: "copy", Action: "save-copy", Values: values, Revision: 1})
	mustErrIf(t, copy.Response.Saved.Route == "/notes/"+note.ID, "copy replaced the original")
	current, _ = Get(note.ID)
	mustErrIf(t, current.Body != "Newer saved text", "copy changed original")
}

func TestRestoredDraftRetainsOriginalConflictBaseline(t *testing.T) {
	t.Run("checkpoint", func(t *testing.T) { checkRestoredDraftConflictBaseline(t, false) })
	t.Run("cancelled quit", func(t *testing.T) { checkRestoredDraftConflictBaseline(t, true) })
}

func checkRestoredDraftConflictBaseline(t *testing.T, cancelQuit bool) {
	t.Helper()
	directory := startApp(t)
	note, err := Save("", "Original", "Original text")
	mustErr(t, err)
	connection := devicesHello(t)
	editor := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/" + note.ID})
	values := map[string]string{"title": "Older draft", "body": "Unsaved text"}
	checkpoint := showcaseCommand(t, nativeui.Command{Kind: "checkpoint", Connection: connection, Instance: editor.Instance, Values: values, Revision: 1})
	if checkpoint.Error != nil {
		t.Fatal(checkpoint.Error)
	}
	if _, err := Save(note.ID, "Newer save", "Do not replace"); err != nil {
		t.Fatal(err)
	}
	mustErr(t, Stop())
	mustErr(t, Start(directory))
	connection = devicesHello(t)
	editor = showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/" + note.ID})
	mustErrIf(t, !editor.Editor.Restored, "draft was not restored")
	if cancelQuit {
		leave := showcaseCommand(t, nativeui.Command{Kind: "leave", Choice: "discard-on-close", Connection: connection, Instance: editor.Instance, Values: values, Revision: 1})
		mustErrIf(t, leave.Error != nil || leave.Editor == nil || !leave.Editor.CanLeave, "quit discard did not clear the approved editor: %+v", leave)
	}
	checkpoint = showcaseCommand(t, nativeui.Command{Kind: "checkpoint", Connection: connection, Instance: editor.Instance, Values: values, Revision: 1})
	if checkpoint.Error != nil {
		t.Fatal(checkpoint.Error)
	}
	mustErr(t, Stop())
	mustErr(t, Start(directory))
	connection = devicesHello(t)
	editor = showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/" + note.ID})
	result := showcaseCommand(t, nativeui.Command{Kind: "action", Connection: connection, Instance: editor.Instance, RequestID: "restore-save", Action: "save", Values: values, Revision: 1})
	mustErrIf(t, result.Error == nil || result.Error.Code != "conflict", "restored stale draft overwrote current data: %+v", result)
	if current, err := Get(note.ID); err != nil || current.Body != "Do not replace" {
		t.Fatalf("conflict changed the newer note: %+v, %v", current, err)
	}
}

func TestOneNotesApplicationShowsEveryPresentation(t *testing.T) {
	mustErr(t, Start(t.TempDir()))
	t.Cleanup(func() {
		if err := Stop(); err != nil {
			t.Error(err)
		}
	})
	hello := showcaseCommand(t, nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityPresentation: nativeui.SupportAvailable,
	}}})
	if hello.Error != nil {
		t.Fatal(hello.Error)
	}
	for _, name := range []string{"alert", "confirmation", "menu", "dialog", "sheet", "selection", "multiple"} {
		t.Run(name, func(t *testing.T) {
			opened := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/behaviors/" + name})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			command := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "show-" + name, Action: "show"}
			if reply := showcaseCommand(t, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			shown := showcaseCommand(t, command)
			mustErrIf(t, shown.Error != nil || shown.PresentationID == "" || shown.Response.Presentation == nil, "not presented: %+v", shown)
			command.Kind, command.PresentationID, command.RequestID = "respond", shown.PresentationID, "respond-"+name
			command.Choice = "cancel"
			switch name {
			case "alert":
				command.Choice = "ok"
			case "dialog":
				command.Choice = "continue"
			case "menu":
				command.Choice = "confirm"
			case "selection":
				command.Choice, command.Selected = "apply", []string{"title"}
			case "multiple":
				command.Choice = "apply"
				if invalid := showcaseCommand(t, command); invalid.Error == nil || invalid.Error.Code != "validation" {
					t.Fatal("minimum selection was not enforced")
				}
				command.Selected = []string{"ideas", "shared"}
				if invalid := showcaseCommand(t, command); invalid.Error == nil || invalid.Error.Code != "validation" {
					t.Fatal("disabled selection was not rejected")
				}
				command.Selected = []string{"personal", "work", "ideas"}
			}
			if reply := showcaseCommand(t, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			completed := showcaseCommand(t, command)
			if completed.Error != nil {
				t.Fatal(completed.Error)
			}
			mustErrIf(t, name == "confirmation" && completed.Response.Announcement != "", "cancel approved reset")
			if name == "multiple" && completed.Response.Announcement != "Selected tags: ideas, work, personal" {
				t.Fatalf("selection: %+v", completed.Response)
			}
			mustErrIf(t, name == "selection" && (completed.Response.Navigation == nil || completed.Response.Navigation.Route != "/notes?order=title"),
				"single selection did not select Notes order")
			if name == "menu" {
				mustErrIf(t, completed.PresentationID == shown.PresentationID || completed.Response.Presentation == nil || completed.Response.Presentation.Kind != nativeui.PresentationConfirmation,
					"menu continuation did not open confirmation")
				command.Kind, command.PresentationID, command.RequestID, command.Choice = "respond", completed.PresentationID, "reset-after-menu", "reset"
				if reply := showcaseCommand(t, command); reply.Error != nil {
					t.Fatal(reply.Error)
				}
				command.Kind = "complete"
				if result := showcaseCommand(t, command); result.Error != nil || !strings.Contains(result.Response.Announcement, "confirmed") {
					t.Fatal("confirmation continuation did not run")
				}
			}
			if reply := showcaseCommand(t, nativeui.Command{Kind: "close", Connection: hello.Connection, Instance: opened.Instance}); reply.Error != nil {
				t.Fatal(reply.Error)
			}
		})
	}
}

func showcaseCommand(t *testing.T, command nativeui.Command) nativeui.Reply {
	t.Helper()
	command.Version = nativeui.ProtocolVersion
	payload, err := json.Marshal(command)
	mustErr(t, err)
	encoded, err := Command(string(payload))
	mustErr(t, err)
	var result nativeui.Reply
	mustErr(t, json.Unmarshal([]byte(encoded), &result))
	return result
}

var baseCapabilities = map[nativeui.Capability]nativeui.Support{
	nativeui.CapabilityNavigation:   nativeui.SupportAvailable,
	nativeui.CapabilityEditor:       nativeui.SupportAvailable,
	nativeui.CapabilityPresentation: nativeui.SupportAvailable,
	"gofastr.media/v1":              nativeui.SupportAvailable,
}

func startApp(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	mustErr(t, Start(directory))
	t.Cleanup(func() {
		if err := Stop(); err != nil {
			t.Error(err)
		}
	})
	return directory
}

func hello(t *testing.T, renderer string, extra map[nativeui.Capability]nativeui.Support) string {
	t.Helper()
	capabilities := make(map[nativeui.Capability]nativeui.Support, len(baseCapabilities)+len(extra))
	for capability, support := range baseCapabilities {
		capabilities[capability] = support
	}
	for capability, support := range extra {
		capabilities[capability] = support
	}
	reply := showcaseCommand(t, nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: capabilities}})
	if reply.Error != nil {
		t.Fatal(reply.Error)
	}
	return reply.Connection
}
