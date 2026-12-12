package nativeui

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

// streamFixture opens one screen whose "go" action asks for request.
type streamFixture struct {
	t                              *testing.T
	runtime                        *Runtime
	connection, instance, transfer string
}

func newStreamFixture(t *testing.T, protected bool, request FileRequest, respond FileRespond) *streamFixture {
	t.Helper()
	f, issued := openStreamFixture(t, protected, request, respond)
	if issued.Error != nil || issued.FileID == "" {
		t.Fatalf("stream not issued: %+v", issued)
	}
	return f
}

// openStreamFixture runs the "go" action and returns the first reply that
// failed, or the completion that issued the stream.
func openStreamFixture(t *testing.T, protected bool, request FileRequest, respond FileRespond, operations ...string) (*streamFixture, Reply) {
	t.Helper()
	return openStreamFixtureFor(t, "android", protected, request, respond, operations...)
}

func openStreamFixtureFor(t *testing.T, renderer string, protected bool, request FileRequest, respond FileRespond, operations ...string) (*streamFixture, Reply) {
	t.Helper()
	request.ID = "go"
	screen := Screen{Title: "Files", Text: "Stream", Actions: []Action{{ID: "go", Label: "Go"}}}
	if protected {
		screen.Protection = &ScreenProtection{LockRoute: "/locked"}
	}
	if respond == nil {
		respond = func(context.Context, Request, FileResult) (Result, error) { return Result{}, nil }
	}
	app, err := New("/files",
		Route{Path: "/locked", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Locked", Text: "Locked"}, nil }},
		Route{Path: "/files", Screen: func(context.Context, Request) (Screen, error) { return screen, nil },
			Actions: map[string]Handle{"go": func(context.Context, Request) (Result, error) { return Result{Files: &request}, nil }},
			Files:   map[string]FileRespond{"go": respond}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f := &streamFixture{t: t, runtime: runtime}
	hello := f.send(Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: renderer,
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
			CapabilityFiles: SupportAvailable, CapabilityPrivacy: SupportAvailable},
		Operations: map[Capability][]string{CapabilityFiles: append([]string{FileStreamOperation}, operations...)}}})
	f.connection = hello.Connection
	opened := f.send(Command{Kind: "open", Connection: f.connection, Route: "/files"})
	f.instance = opened.Instance
	action := Command{Kind: "action", Connection: f.connection, Instance: f.instance, RequestID: "go", Action: "go"}
	if reply := f.send(action); reply.Error != nil {
		return f, reply
	}
	action.Kind = "complete"
	issued := f.send(action)
	f.transfer = issued.FileID
	if f.transfer != "" {
		t.Cleanup(func() { filebridge.Release(f.transfer) })
	}
	return f, issued
}

func (f *streamFixture) send(command Command) Reply {
	f.t.Helper()
	return presentationCommand(f.t, f.runtime, command)
}

func (f *streamFixture) result(requestID string, outcome FileResult) Command {
	return Command{Kind: "file-result", Connection: f.connection, Instance: f.instance, RequestID: requestID, FileID: f.transfer, FileResult: &outcome}
}

func (f *streamFixture) importData(data string) {
	f.t.Helper()
	if err := filebridge.BeginImport(f.transfer, f.t.TempDir(), "notes.txt", "text/plain"); err != nil {
		f.t.Fatal(err)
	}
	if err := filebridge.WriteImport(f.transfer, []byte(data)); err != nil {
		f.t.Fatal(err)
	}
	if err := filebridge.FinishImport(f.transfer); err != nil {
		f.t.Fatal(err)
	}
}

func (f *streamFixture) readExportToEOF() {
	f.t.Helper()
	buf := make([]byte, filebridge.ChunkSize)
	for {
		n, err := filebridge.ReadExport(f.transfer, buf)
		if err != nil {
			f.t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
}

func TestStreamExportSettlesOnlyAfterCleanEOF(t *testing.T) {
	f := newStreamFixture(t, false, FileRequest{StreamExport: &files.StreamExport{Name: "out.txt", MediaType: "text/plain",
		Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("saved")), nil }}}, nil)
	if reply := f.send(f.result("early", FileResult{Status: EffectCompleted})); reply.Error == nil || reply.Error.Code != "validation" {
		t.Fatalf("export completed before the source reached EOF: %+v", reply)
	}
	f.readExportToEOF()
	document := &files.Document{Name: "out.txt", MediaType: "text/plain", Data: []byte("other")}
	if reply := f.send(f.result("document", FileResult{Status: EffectCompleted, File: document})); reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("stream returned a document: %+v", reply)
	}
	// Handles are created in Go only. A renderer calling Handle directly
	// cannot hand one to the runtime either.
	forged := f.result("handle", FileResult{Status: EffectCompleted, Handle: &files.Handle{}})
	forged.Version = ProtocolVersion
	if reply := f.runtime.Handle(context.Background(), forged); reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("renderer supplied a handle: %+v", reply)
	}
	if reply := f.send(f.result("done", FileResult{Status: EffectCompleted})); reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "File saved" {
		t.Fatalf("clean export: %+v", reply)
	}
	if filebridge.Check(f.transfer) == nil {
		t.Fatal("adapter access survived settlement")
	}
}

func TestUIKitStreamExportSettlesWhenItsProtectedOwnerLocks(t *testing.T) {
	for _, scenario := range []struct {
		name, announcement        string
		status                    EffectStatus
		read, submitFirst         bool
		resumeLate, openAfterIdle bool
	}{
		{name: "published", announcement: "File saved", status: EffectCompleted, read: true},
		{name: "move failed", announcement: "File access failed", status: EffectFailed, read: true},
		{name: "resume existing connection", announcement: "File saved", status: EffectCompleted, read: true, resumeLate: true},
		{name: "open lock screen at session limit after resuming", announcement: "File saved", status: EffectCompleted, read: true, openAfterIdle: true},
		{name: "submitted before lock", announcement: "File saved", status: EffectCompleted, read: true, submitFirst: true},
		{name: "never read", status: EffectCompleted},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			f, issued := openStreamFixtureFor(t, "uikit", true, FileRequest{StreamExport: &files.StreamExport{
				Name: "out.txt", MediaType: "text/plain",
				Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("saved")), nil },
			}}, nil)
			if issued.Error != nil || issued.FileID == "" {
				t.Fatalf("stream not issued: %+v", issued)
			}
			if scenario.read {
				f.readExportToEOF()
			}
			checkpoint := Command{Kind: "checkpoint", Connection: f.connection, Instance: f.instance, Revision: 3}
			if reply := f.send(checkpoint); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			result := f.result("terminal", FileResult{Status: scenario.status})
			if scenario.submitFirst {
				submitted := result
				submitted.Revision = checkpoint.Revision
				if reply := f.send(submitted); reply.Error != nil {
					t.Fatal(reply.Error)
				}
			}
			if reply := f.send(Command{Kind: "lock", Connection: f.connection}); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			session := f.runtime.sessions[f.instance]
			if !session.closed || session.screen.Text != "" || session.files != nil || len(session.actions) != 0 ||
				filebridge.Check(f.transfer) == nil {
				t.Fatal("lock did not scrub the screen and revoke the transfer")
			}
			if reply := f.send(Command{Kind: "checkpoint", Connection: f.connection, Instance: f.instance}); reply.Error == nil || reply.Error.Code != "expired" {
				t.Fatalf("protected checkpoint survived lock: %+v", reply)
			}
			advancePastIdle := func() {
				later := f.runtime.options.Now().Add(f.runtime.options.IdleTimeout + time.Second)
				f.runtime.options.Now = func() time.Time { return later }
			}
			if scenario.openAfterIdle {
				advancePastIdle()
				f.runtime.options.MaxSessions = 1
				locked := f.send(Command{Kind: "open", Connection: f.connection, Route: "/locked"})
				if locked.Error != nil || locked.Screen == nil || locked.Screen.Route != "/locked" {
					t.Fatalf("detached export blocked the lock screen: %+v", locked)
				}
				if _, exists := f.runtime.sessions[f.instance]; exists {
					t.Fatal("the revoked screen still occupies a live session")
				}
				if reply := f.send(Command{Kind: "close", Connection: f.connection, Instance: locked.Instance}); reply.Error != nil {
					t.Fatal(reply.Error)
				}
			}
			// Opening another screen reaps closed instances. Its foreground
			// task must get a fresh ticket even while the old provider settles.
			next := f.send(Command{Kind: "open", Connection: f.connection, Route: "/files"})
			if next.Error != nil {
				t.Fatal(next.Error)
			}
			action := Command{Kind: "action", Connection: f.connection, Instance: next.Instance, RequestID: "next", Action: "go"}
			if reply := f.send(action); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			action.Kind = "complete"
			fresh := f.send(action)
			if fresh.Error != nil || fresh.FileID == "" || fresh.FileID == f.transfer {
				t.Fatalf("locked export retained the foreground slot: %+v", fresh)
			}
			t.Cleanup(func() { filebridge.Release(fresh.FileID) })

			if scenario.resumeLate {
				// A suspended connection that was never reaped can still
				// report the outcome when its worker resumes.
				advancePastIdle()
			}
			if !scenario.read {
				if reply := f.send(result); reply.Error == nil || reply.Error.Code != "expired" {
					t.Fatalf("unread export could settle after lock: %+v", reply)
				}
				return
			}
			forged := result
			forged.FileID = fresh.FileID
			if reply := f.send(forged); reply.Error == nil {
				t.Fatal("locked owner accepted a result for another ticket")
			}
			forged = result
			forged.Values = map[string]string{"body": "private"}
			if reply := f.send(forged); reply.Error == nil || reply.Response != nil {
				t.Fatalf("locked owner accepted editor values: %+v", reply)
			}
			forged = f.result("terminal", FileResult{Status: EffectCompleted, File: &files.Document{Name: "out.txt"}})
			if reply := f.send(forged); reply.Error == nil {
				t.Fatal("locked owner accepted file content")
			}
			for _, outcome := range []FileResult{
				{Status: EffectCompleted, Bookmark: &files.Bookmark{ID: "unexpected"}},
				{Status: EffectCompleted, Bookmarks: []files.Bookmark{{ID: "unexpected"}}},
				{Status: EffectCompleted, GrantStatus: files.BookmarkActive},
			} {
				if reply := f.send(f.result("terminal", outcome)); reply.Error == nil || reply.Error.Code != "invalid_request" {
					t.Fatalf("locked owner accepted bookmark metadata: %+v", reply)
				}
			}
			assertTerminal := func(reply Reply) {
				t.Helper()
				if reply.Error != nil || reply.Response == nil || reply.Response.Announcement != scenario.announcement ||
					reply.Screen != nil || reply.Editor != nil || len(reply.EffectIDs) != 0 {
					t.Fatalf("missing or unsafe terminal export result: %+v", reply)
				}
			}
			assertTerminal(f.send(result))
			conflict := result
			conflict.RequestID = "another-status"
			if reply := f.send(conflict); reply.Error == nil || reply.Error.Code != "conflict" {
				t.Fatalf("export accepted a second terminal write: %+v", reply)
			}
			result.Kind, result.FileID, result.FileResult = "complete", "", nil
			assertTerminal(f.send(result))
			if filebridge.Check(fresh.FileID) != nil {
				t.Fatal("late settlement released the new owner's ticket")
			}
		})
	}
}

func TestStreamExportRefusalAndCancellationDoNotOpenSource(t *testing.T) {
	for _, status := range []EffectStatus{EffectCancelled, EffectFailed} {
		t.Run(string(status), func(t *testing.T) {
			calls := 0
			f := newStreamFixture(t, false, FileRequest{StreamExport: &files.StreamExport{Name: "out.txt", MediaType: "text/plain",
				Open: func(context.Context) (io.ReadCloser, error) {
					calls++
					return io.NopCloser(strings.NewReader("saved")), nil
				}}}, nil)
			command := f.result("stopped", FileResult{Status: status})
			if reply := f.send(command); reply.Error != nil {
				t.Fatalf("unpresented export result: %+v", reply)
			}
			command.Kind, command.FileID, command.FileResult = "complete", "", nil
			if reply := f.send(command); reply.Error != nil {
				t.Fatalf("unpresented export completion: %+v", reply)
			}
			if calls != 0 || filebridge.Check(f.transfer) == nil {
				t.Fatalf("unpresented export left the source active, calls %d", calls)
			}
			command.Kind, command.Action, command.RequestID = "action", "go", "next"
			if reply := f.send(command); reply.Error != nil {
				t.Fatalf("next foreground action: %+v", reply)
			}
			command.Kind = "complete"
			issued := f.send(command)
			if issued.Error != nil || issued.FileID == "" {
				t.Fatalf("unpresented export retained the foreground slot: %+v", issued)
			}
			filebridge.Release(issued.FileID)
		})
	}
}

func TestStreamImportHandleClosedWhenContinuationFails(t *testing.T) {
	var imported *files.Handle
	f := newStreamFixture(t, false, FileRequest{StreamPick: &files.StreamPick{Title: "Pick", MaxBytes: 16}},
		func(_ context.Context, _ Request, result FileResult) (Result, error) {
			imported = result.Handle
			return Result{}, errors.New("storage unavailable")
		})
	f.importData("abc")
	if reply := f.send(f.result("done", FileResult{Status: EffectCompleted})); reply.Error == nil {
		t.Fatal("failed continuation was reported as success")
	}
	if imported == nil {
		t.Fatal("continuation did not run")
	}
	if _, err := imported.Open(); !errors.Is(err, files.ErrRevoked) {
		t.Fatalf("handle stayed open after the continuation failed: %v", err)
	}
}

func TestStreamImportHandleClosedWhenScreenLocks(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var imported *files.Handle
	f := newStreamFixture(t, true, FileRequest{StreamPick: &files.StreamPick{Title: "Pick", MaxBytes: 16}},
		func(_ context.Context, _ Request, result FileResult) (Result, error) {
			imported = result.Handle
			close(entered)
			<-release
			return Result{}, nil
		})
	f.importData("abc")
	done := make(chan Reply, 1)
	go func() { done <- f.send(f.result("done", FileResult{Status: EffectCompleted})) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("continuation did not start")
	}
	if reply := f.send(Command{Kind: "lock", Connection: f.connection}); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	close(release)
	select {
	case reply := <-done:
		if reply.Error == nil || reply.Error.Code != "expired" {
			t.Fatalf("locked import settled: %+v", reply)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("locked import did not settle")
	}
	if _, err := imported.Open(); !errors.Is(err, files.ErrRevoked) {
		t.Fatalf("handle stayed open after the screen locked: %v", err)
	}
}

func TestStreamImportAppliesApplicationPolicy(t *testing.T) {
	pick := &files.StreamPick{Title: "Pick", Extensions: []string{".txt"}, MaxBytes: 4}
	for _, test := range []struct {
		name, file, mediaType, data string
	}{
		{"refused extension", "notes.bin", "text/plain", "abc"},
		{"refused name", "..", "text/plain", "abc"},
		{"refused media type", "notes.txt", "text/plain\x00", "abc"},
		{"over limit", "notes.txt", "text/plain", "12345"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Release the transfer before TempDir removes its scratch file.
			dir := t.TempDir()
			f := newStreamFixture(t, false, FileRequest{StreamPick: pick}, nil)
			err := filebridge.BeginImport(f.transfer, dir, test.file, test.mediaType)
			if err == nil {
				err = filebridge.WriteImport(f.transfer, []byte(test.data))
			}
			if err == nil {
				t.Fatalf("%s was imported against the application's StreamPick", test.file)
			}
		})
	}
}

func TestInvalidStreamRequestIsRejected(t *testing.T) {
	open := func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("x")), nil }
	for name, request := range map[string]FileRequest{
		"pick without a limit":    {StreamPick: &files.StreamPick{Title: "Pick"}},
		"pick with an extension":  {StreamPick: &files.StreamPick{Title: "Pick", Extensions: []string{"txt"}, MaxBytes: 16}},
		"export without a source": {StreamExport: &files.StreamExport{Name: "out.txt", MediaType: "text/plain"}},
		"export with a bad name":  {StreamExport: &files.StreamExport{Name: "a/b.txt", MediaType: "text/plain", Open: open}},
	} {
		t.Run(name, func(t *testing.T) {
			_, reply := openStreamFixture(t, false, request, nil)
			if reply.Error == nil || reply.FileID != "" {
				t.Fatalf("invalid stream request reached the renderer: %+v", reply)
			}
		})
	}
}

func TestClosingScreenReleasesPendingStream(t *testing.T) {
	f := newStreamFixture(t, false, FileRequest{StreamPick: &files.StreamPick{Title: "Pick", MaxBytes: 16}}, nil)
	if filebridge.Check(f.transfer) != nil {
		t.Fatal("stream was not claimed")
	}
	if reply := f.send(Command{Kind: "close", Connection: f.connection, Instance: f.instance}); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	if filebridge.Check(f.transfer) == nil {
		t.Fatal("adapter access survived closing the screen")
	}
}
