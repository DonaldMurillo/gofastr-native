package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/internal/hostfiles"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type fakePortalProbe struct {
	owned, closed                             bool
	ownedErr, activatableErr, versionErr      error
	activatable                               []string
	version                                   uint32
	ownedCalls, activatableCall, versionCalls int
}

func (f *fakePortalProbe) NameHasOwner(context.Context, string) (bool, error) {
	f.ownedCalls++
	return f.owned, f.ownedErr
}

func (f *fakePortalProbe) ListActivatableNames(context.Context) ([]string, error) {
	f.activatableCall++
	return f.activatable, f.activatableErr
}

func (f *fakePortalProbe) FileChooserVersion(context.Context) (uint32, error) {
	f.versionCalls++
	return f.version, f.versionErr
}

func (f *fakePortalProbe) Close() error { f.closed = true; return nil }

type fakePortalRequest struct {
	mu                                   sync.Mutex
	uniqueName, returnPath, expectedPath string
	subscribeErr, openErr, saveErr       error
	openTitle, openParent, saveTitle     string
	saveParent                           string
	openOpts                             portalOpenOptions
	saveOpts                             portalSaveOptions
	events, closedRequests               []string
	unsubscribed, closed                 bool
	responses                            chan portalResponse
	onOpen, onSave                       func(*fakePortalRequest, string)
	onClose                              func(string)
}

func newFakePortalRequest(uniqueName string) *fakePortalRequest {
	return &fakePortalRequest{uniqueName: uniqueName, responses: make(chan portalResponse, 8)}
}

func (f *fakePortalRequest) UniqueName() string { return f.uniqueName }

func (f *fakePortalRequest) SubscribeResponses(_ context.Context, expectedPath string) (<-chan portalResponse, func(), error) {
	f.mu.Lock()
	f.events, f.expectedPath = append(f.events, "subscribe"), expectedPath
	err := f.subscribeErr
	f.mu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	return f.responses, func() {
		f.mu.Lock()
		f.unsubscribed = true
		f.events = append(f.events, "unsubscribe")
		f.mu.Unlock()
	}, nil
}

func (f *fakePortalRequest) finishCall(expected, ret string, err error, hook func(*fakePortalRequest, string)) (string, error) {
	if ret == "" {
		ret = expected
	}
	if hook != nil {
		hook(f, expected)
	}
	if err != nil {
		return "", err
	}
	return ret, nil
}

func (f *fakePortalRequest) OpenFile(_ context.Context, parentWindow, title string, options portalOpenOptions) (string, error) {
	f.mu.Lock()
	f.events = append(f.events, "open")
	f.openParent, f.openTitle, f.openOpts = parentWindow, title, options
	expected, ret, err, hook := f.expectedPath, f.returnPath, f.openErr, f.onOpen
	f.mu.Unlock()
	return f.finishCall(expected, ret, err, hook)
}

func (f *fakePortalRequest) SaveFile(_ context.Context, parentWindow, title string, options portalSaveOptions) (string, error) {
	f.mu.Lock()
	f.events = append(f.events, "save")
	f.saveParent, f.saveTitle, f.saveOpts = parentWindow, title, options
	expected, ret, err, hook := f.expectedPath, f.returnPath, f.saveErr, f.onSave
	f.mu.Unlock()
	return f.finishCall(expected, ret, err, hook)
}

func (f *fakePortalRequest) CloseRequest(_ context.Context, requestPath string) error {
	f.mu.Lock()
	f.closedRequests = append(f.closedRequests, requestPath)
	f.events = append(f.events, "close-request")
	hook := f.onClose
	f.mu.Unlock()
	if hook != nil {
		hook(requestPath)
	}
	return nil
}

func (f *fakePortalRequest) Close() error {
	f.mu.Lock()
	f.closed = true
	f.events = append(f.events, "close")
	f.mu.Unlock()
	return nil
}

func staticPortalChooser(ctx context.Context, fake *fakePortalRequest, token string) *portalFileChooser {
	c := newPortalFileChooser(ctx, func(context.Context) (portalRequestClient, error) { return fake, nil })
	if token != "" {
		c.newToken = func() (string, error) { return token, nil }
	}
	return c
}

func awaitPortalChan[T any](t *testing.T, ch <-chan T, d time.Duration, msg string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(d):
		t.Fatal(msg)
		var zero T
		return zero
	}
}

func TestPortalAvailable(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	bg := context.Background()
	for _, tc := range []struct {
		name      string
		ctx       context.Context
		probe     *fakePortalProbe
		connectEr error
		want      uint32
		wantVer   int
		wantAct   int
	}{
		{"owned with FileChooser version 3", bg, &fakePortalProbe{owned: true, version: 3}, nil, 3, 1, 0},
		{"owned but missing FileChooser interface", bg, &fakePortalProbe{owned: true, versionErr: errors.New("unknown interface")}, nil, 0, 1, 0},
		{"owned with version zero", bg, &fakePortalProbe{owned: true, version: 0}, nil, 0, 1, 0},
		{"activatable with FileChooser version 1", bg, &fakePortalProbe{activatable: []string{"org.example.Other", portalBusName}, version: 1}, nil, 1, 1, 1},
		{"activatable frontend without FileChooser", bg, &fakePortalProbe{activatable: []string{portalBusName}, versionErr: errors.New("unknown interface")}, nil, 0, 1, 1},
		{"not owned and not activatable", bg, &fakePortalProbe{owned: false, activatable: []string{"org.example.Other"}}, nil, 0, 0, 1},
		{"session bus unavailable", bg, nil, errors.New("no DBUS_SESSION_BUS_ADDRESS"), 0, 0, 0},
		{"NameHasOwner error", bg, &fakePortalProbe{ownedErr: errors.New("bus closed")}, nil, 0, 0, 0},
		{"ListActivatableNames error", bg, &fakePortalProbe{activatableErr: errors.New("bus closed")}, nil, 0, 0, 1},
		{"canceled context skips bus", canceledCtx, &fakePortalProbe{owned: true, version: 3}, nil, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := portalFileChooserVersion(tc.ctx, func(context.Context) (portalProbeClient, error) {
				if tc.connectEr != nil {
					return nil, tc.connectEr
				}
				return tc.probe, nil
			})
			mustErrIf(t, got != tc.want, "portalFileChooserVersion = %d, want %d", got, tc.want)
			if tc.probe != nil && tc.ctx.Err() == nil && tc.connectEr == nil {
				mustErrIf(t, !tc.probe.closed, "probe connection was not closed")
				if tc.probe.versionCalls != tc.wantVer || tc.probe.activatableCall != tc.wantAct {
					t.Fatalf("versionCalls=%d (want %d), activatableCalls=%d (want %d)", tc.probe.versionCalls, tc.wantVer, tc.probe.activatableCall, tc.wantAct)
				}
			}
		})
	}
	empty := buildPortalFileDialogs(bg, 0, func(context.Context) (portalRequestClient, error) {
		t.Fatal("unavailable portal should not connect")
		return nil, nil
	})
	mustErrIf(t, empty.choose != nil || empty.chooseStream != nil || empty.chooseMultiple != nil, "unavailable portal produced non-empty dialogs: %+v", empty)
}

func TestPortalFileChooserVersionHello(t *testing.T) {
	for _, version := range []uint32{0, 1, 2, 3, 4} {
		probe := &fakePortalProbe{owned: true, version: version}
		got := portalFileChooserVersion(t.Context(), func(context.Context) (portalProbeClient, error) { return probe, nil })
		dialogs := buildPortalFileDialogs(t.Context(), got, func(context.Context) (portalRequestClient, error) {
			t.Error("version discovery opened a dialog")
			return nil, errors.New("unexpected dialog")
		})
		if dialogs.close != nil {
			t.Cleanup(dialogs.close)
		}
		f := framefixture.New(t)
		var hello *nativeui.Hello
		app := nativeframe.App{Name: "Fixture", ID: "dev.example.fixture", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &cmd))
			if cmd.Kind == "hello" {
				hello = cmd.Hello
			}
			return f.Command(payload)
		}}
		w := newScreensWithFileDialogs(app, t.TempDir(), func(work func() func()) { work()() }, nil, dialogs, nil)
		w.view()
		mustErrIf(t, hello == nil, "missing hello")
		ops := hello.Operations[nativeui.CapabilityFiles]
		mustErrLogIf(t, slices.Contains(ops, nativeui.FileFolderImportOperation) != (version >= 3) || slices.Contains(ops, nativeui.FileMultiImportOperation) != (version >= 1) ||
			slices.Contains(ops, nativeui.FileStreamOperation) != (version >= 1),
			"FileChooser v%d operations = %v", version, ops)
		mustErr(t, w.controller.Shutdown())
	}
}

func TestPortalSenderAndRequestPath(t *testing.T) {
	got, ok := portalRequestPath(":1.42", "gofastr_abc123")
	mustErrIf(t, !ok || got != "/org/freedesktop/portal/desktop/request/1_42/gofastr_abc123", "portalRequestPath = %q, %t", got, ok)
	for _, bad := range []struct{ sender, token string }{
		{"", "tok"}, {"1.42", "tok"}, {":", "tok"}, {":1.42", ""},
		{":1.42", "bad/token"}, {":1.42", "bad-token"}, {":1.42/extra", "tok"},
	} {
		if p, ok := portalRequestPath(bad.sender, bad.token); ok {
			t.Fatalf("portalRequestPath(%q, %q) unexpectedly succeeded: %q", bad.sender, bad.token, p)
		}
	}
	if token, err := newPortalHandleToken(); err != nil || !strings.HasPrefix(token, "gofastr_") || !isValidPortalToken(token) {
		t.Fatalf("newPortalHandleToken = %q, %v", token, err)
	}
}

func TestSanitizePortalFileNameAndFilters(t *testing.T) {
	for input, want := range map[string]string{
		"report.txt": "report.txt", "../etc/passwd": "passwd", `C:\dir\sub\notes.md`: "notes.md",
		"bad\x00name\n\t.txt": "badname.txt", ".": "", "..": "", "dir/": "", "   ": "", "/": "", "  hello world.pdf  ": "hello world.pdf",
	} {
		if got := sanitizePortalFileName(input); got != want {
			t.Errorf("sanitizePortalFileName(%q) = %q, want %q", input, got, want)
		}
	}
	filters := portalFiltersForExtensions([]string{".txt", ".md", ".TXT", "../bad"})
	wantRules := []portalFilterRule{
		{Type: portalFilterGlob, Pattern: "*.txt"}, {Type: portalFilterGlob, Pattern: "*.TXT"},
		{Type: portalFilterGlob, Pattern: "*.md"}, {Type: portalFilterGlob, Pattern: "*.MD"},
	}
	mustErrIf(t, len(filters) != 1 || filters[0].Name != "*.txt, *.md" || !slices.Equal(filters[0].Rules, wantRules), "unexpected extension filters: %+v", filters)
	if got := portalFiltersForExtensions(nil); got != nil {
		t.Fatalf("empty extensions produced filters: %+v", got)
	}
	saveFilters := portalFiltersForSave("note.md", "text/markdown; charset=utf-8")
	wantSaveRules := []portalFilterRule{{Type: portalFilterGlob, Pattern: "*.md"}, {Type: portalFilterGlob, Pattern: "*.MD"}, {Type: portalFilterMIME, Pattern: "text/markdown"}}
	mustErrIf(t, len(saveFilters) != 1 || saveFilters[0].Name != "*.md" || !slices.Equal(saveFilters[0].Rules, wantSaveRules), "unexpected save filters: %+v", saveFilters)
	if got := portalFiltersForSave("README", "application/octet-stream"); got != nil {
		t.Fatalf("generic save produced unexpected filter: %+v", got)
	}
	mimeOnly := portalFiltersForSave("README", "application/pdf")
	mustErrIf(t, len(mimeOnly) != 1 || mimeOnly[0].Name != "application/pdf" ||
		!slices.Equal(mimeOnly[0].Rules, []portalFilterRule{{Type: portalFilterMIME, Pattern: "application/pdf"}}),
		"MIME-only save filter = %+v", mimeOnly)
}

func TestDecodePortalFileURI(t *testing.T) {
	for raw, want := range map[string]string{
		"file:///home/user/doc.txt": "/home/user/doc.txt", "file:///tmp/hello%20world/%C3%A9.txt": "/tmp/hello world/é.txt",
		"file://localhost/tmp/note.md": "/tmp/note.md", "file://LOCALHOST/tmp/note.md": "/tmp/note.md",
		"file:///tmp/what%3F%23.txt": "/tmp/what?#.txt", "file:///tmp/literal%2520percent.txt": "/tmp/literal%20percent.txt",
	} {
		if got, err := decodePortalFileURI(raw); err != nil || got != want {
			t.Errorf("decodePortalFileURI(%q) = (%q, %v), want (%q, nil)", raw, got, err, want)
		}
	}
	invalid := []string{
		"", "http://example.com/file.txt", "https://example.com/file.txt", "content://provider/doc/1",
		"file:/tmp/a.txt", "file:relative.txt", "/tmp/plain-path.txt", "file://server/share/file.txt",
		"file://localho\u017ft/tmp/file.txt", "file://localho%C5%BFt/tmp/file.txt",
		"file:///tmp/../etc", "file:///tmp/%2e%2e/etc", "file:///tmp/./etc",
		"file:////host.example.com/share/report.txt", "file://localhost//host.example.com/share/report.txt",
		"file://127.0.0.1/tmp/file.txt", "file://user@localhost/tmp/file.txt", "file://localhost:8080/tmp/file.txt",
		"file:///tmp/file.txt?query=1", "file:///tmp/file.txt?", "file:///tmp/file.txt#fragment", "file:///tmp/file.txt#",
		"file:///tmp/raw space.txt", "file:///tmp/raw[brackets].txt", `file:///tmp/raw\backslash.txt`, "file:///tmp/raw\u00e9.txt",
		"file:///tmp/bad%00name.txt", "file:///tmp/bad\x00name.txt", "file:///tmp/bad%2Fname.txt", "file:///tmp/bad%2fname.txt",
		"file:///tmp/bad%ZZ.txt", "file:///tmp/bad%2", "file://", "file://localhost", "file:///", "file:///tmp/",
	}
	for _, raw := range invalid {
		if got, err := decodePortalFileURI(raw); err == nil {
			t.Errorf("decodePortalFileURI(%q) unexpectedly accepted as %q", raw, got)
		} else if strings.Contains(err.Error(), "file://") || strings.Contains(err.Error(), "/tmp/") {
			t.Errorf("decoder exposed a URI or path in %q", err)
		}
	}
}

func TestPortalOpenSaveMultiAndResponses(t *testing.T) {
	bg := context.Background()
	replyURIs := func(uris ...string) func(*fakePortalRequest, string) {
		return func(req *fakePortalRequest, expected string) {
			req.responses <- portalResponse{Path: expected, Code: portalResponseSuccess, URIs: uris, HasURIs: true}
		}
	}
	t.Run("OpenFile single pick subscribes before call and handles fast response", func(t *testing.T) {
		fake := newFakePortalRequest(":1.77")
		fake.onOpen = replyURIs("file:///tmp/hello%20world.txt")
		gotPath, status := staticPortalChooser(bg, fake, "tok_single").choose(nativeui.FileRequest{Pick: &files.Pick{Title: "Import note", Extensions: []string{".txt"}, MaxBytes: 1024}})
		mustErrIf(t, status != nativeui.EffectCompleted || gotPath != "/tmp/hello world.txt", "choose = (%q, %q)", gotPath, status)
		mustErrIf(t, fake.openParent != "" || fake.openTitle != "Import note" || !fake.openOpts.Modal || fake.openOpts.Multiple || fake.openOpts.HandleToken != "tok_single",
			"unexpected OpenFile args: parent=%q title=%q opts=%+v", fake.openParent, fake.openTitle, fake.openOpts)
		mustErrIf(t, fake.expectedPath != "/org/freedesktop/portal/desktop/request/1_77/tok_single" ||
			len(fake.events) < 4 || fake.events[0] != "subscribe" || fake.events[1] != "open" || !fake.unsubscribed || !fake.closed,
			"unexpected lifecycle path=%q events=%v unsub=%t closed=%t", fake.expectedPath, fake.events, fake.unsubscribed, fake.closed)
	})
	t.Run("OpenFile handles mismatched portal request path and ignores unrelated signal", func(t *testing.T) {
		fake := newFakePortalRequest(":1.88")
		fake.returnPath = "/org/freedesktop/portal/desktop/request/1_88/alt_handle"
		fake.onOpen = func(req *fakePortalRequest, _ string) {
			req.responses <- portalResponse{Path: "/org/freedesktop/portal/desktop/request/1_88/other", Code: portalResponseCancelled}
			req.responses <- portalResponse{Path: req.returnPath, Code: portalResponseSuccess, URIs: []string{"file://localhost/tmp/picked.md"}, HasURIs: true}
		}
		if gotPath, status := staticPortalChooser(bg, fake, "tok_mismatch").choose(nativeui.FileRequest{Pick: &files.Pick{Title: "Open", MaxBytes: 16}}); status != nativeui.EffectCompleted || gotPath != "/tmp/picked.md" {
			t.Fatalf("choose = (%q, %q)", gotPath, status)
		}
	})
	t.Run("SaveFile sanitizes current_name and passes MIME filter", func(t *testing.T) {
		fake := newFakePortalRequest(":1.19")
		fake.onSave = replyURIs("file:///tmp/out.txt")
		gotPath, status := staticPortalChooser(bg, fake, "tok_save").choose(nativeui.FileRequest{
			Export: &files.Document{Name: "../dir/out\x00.txt", MediaType: "text/plain; charset=utf-8", Data: []byte("hi")},
		})
		mustErrIf(t, status != nativeui.EffectCompleted || gotPath != "/tmp/out.txt", "save choose = (%q, %q)", gotPath, status)
		mustErrIf(t, fake.saveTitle != "Save file" || !fake.saveOpts.Modal || fake.saveOpts.CurrentName != "out.txt" || len(fake.saveOpts.Filters) != 1,
			"unexpected SaveFile args: title=%q opts=%+v", fake.saveTitle, fake.saveOpts)
	})
	t.Run("MultiPick sets multiple=true, preserves order, and enforces bounds", func(t *testing.T) {
		pick := &files.MultiPick{Title: "Import files", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}
		id := t.Name()
		filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		fake := newFakePortalRequest(":1.20")
		fake.onOpen = replyURIs("file:///tmp/b.txt", "file:///tmp/a.txt")
		paths, status := staticPortalChooser(bg, fake, "tok_multi").chooseMultiple(id, nativeui.FileRequest{MultiPick: pick})
		if status != nativeui.EffectCompleted || !slices.Equal(paths, []string{"/tmp/b.txt", "/tmp/a.txt"}) || !fake.openOpts.Multiple || !fake.openOpts.Modal {
			t.Fatalf("chooseMultiple = (%v, %q), opts=%+v", paths, status, fake.openOpts)
		}
		for _, bad := range [][]string{
			{"file:///tmp/1.txt", "file:///tmp/2.txt", "file:///tmp/3.txt"},
			{"file:///tmp/1.txt", "file://remote/share/2.txt"},
		} {
			f := newFakePortalRequest(":1.21")
			f.onOpen = replyURIs(bad...)
			if got, st := staticPortalChooser(bg, f, "").chooseMultiple(id, nativeui.FileRequest{MultiPick: pick}); st != nativeui.EffectFailed || got != nil {
				t.Fatalf("bad MultiPick %v = (%v, %q), want failed", bad, got, st)
			}
		}
	})
	t.Run("response codes and method errors", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			openErr error
			resp    *portalResponse
			want    nativeui.EffectStatus
		}{
			{"user cancelled (1)", nil, &portalResponse{Code: portalResponseCancelled}, nativeui.EffectCancelled},
			{"portal ended (2)", nil, &portalResponse{Code: portalResponseOther}, nativeui.EffectFailed},
			{"missing uris key", nil, &portalResponse{Code: portalResponseSuccess, HasURIs: false}, nativeui.EffectFailed},
			{"empty uris", nil, &portalResponse{Code: portalResponseSuccess, URIs: []string{}, HasURIs: true}, nativeui.EffectFailed},
			{"multiple uris on single pick", nil, &portalResponse{Code: portalResponseSuccess, URIs: []string{"file:///tmp/a", "file:///tmp/b"}, HasURIs: true}, nativeui.EffectFailed},
			{"invalid uri on single pick", nil, &portalResponse{Code: portalResponseSuccess, URIs: []string{"http://example.com/a"}, HasURIs: true}, nativeui.EffectFailed},
			{"OpenFile D-Bus error", errors.New("portal failed"), nil, nativeui.EffectFailed},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fake := newFakePortalRequest(":1.33")
				fake.openErr = tc.openErr
				if tc.resp != nil {
					resp := *tc.resp
					fake.onOpen = func(req *fakePortalRequest, expected string) { resp.Path = expected; req.responses <- resp }
				}
				_, status := staticPortalChooser(bg, fake, "").choose(nativeui.FileRequest{Pick: &files.Pick{Title: "Open", MaxBytes: 16}})
				if status != tc.want || !fake.unsubscribed || !fake.closed {
					t.Fatalf("status=%q (want %q) unsub=%t closed=%t", status, tc.want, fake.unsubscribed, fake.closed)
				}
			})
		}
	})
}

func TestPortalFolderDialog(t *testing.T) {
	pick := &files.FolderPick{Title: "Choose a folder", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 6}
	for _, tc := range []struct {
		name    string
		version uint32
		uris    []string
		want    nativeui.EffectStatus
	}{
		{"old portal", 2, nil, nativeui.EffectUnsupported},
		{"dismissed", 3, nil, nativeui.EffectCancelled},
		{"transfer cancelled", 3, nil, nativeui.EffectCancelled},
		{"two roots", 3, []string{"file:///one", "file:///two"}, nativeui.EffectFailed},
		{"remote", 3, []string{"file://remote/private"}, nativeui.EffectFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := t.Name()
			transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
			defer filebridge.Release(id)
			fake := newFakePortalRequest(":1.53")
			fake.onOpen = func(req *fakePortalRequest, expected string) {
				if tc.name == "transfer cancelled" {
					filebridge.Cancel(id)
					return
				}
				code := portalResponseSuccess
				if tc.uris == nil {
					code = portalResponseCancelled
				}
				req.responses <- portalResponse{Path: expected, Code: code, URIs: tc.uris, HasURIs: tc.uris != nil}
			}
			dialogs := buildPortalFileDialogs(t.Context(), tc.version, func(context.Context) (portalRequestClient, error) { return fake, nil })
			defer dialogs.close()
			w := newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), func(func() func()) { t.Fatal("unexpected copy") }, nil, dialogs, nil)
			var result nativeui.FileResult
			w.StreamFile(id, nativeui.FileRequest{FolderPick: pick}, func(r nativeui.FileResult) { result = r })
			w.fileWorkers.Wait()
			w.drain()
			mustErrIf(t, result.Status != tc.want || filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil, "result = %+v, want %s with no transfer", result, tc.want)
			if tc.version < 3 {
				mustErrIf(t, len(fake.events) != 0, "old portal events = %v", fake.events)
				return
			}
			if opts := fake.openOpts; !opts.Directory || opts.Multiple || !opts.Modal || len(opts.Filters) != 0 || fake.openTitle != pick.Title {
				t.Fatalf("folder picker = %q %+v", fake.openTitle, opts)
			}
			if tc.name == "transfer cancelled" && !slices.Equal(fake.closedRequests, []string{fake.expectedPath}) {
				t.Fatalf("closed requests = %v", fake.closedRequests)
			}
		})
	}
}

func TestPortalCancellationCallsRequestClose(t *testing.T) {
	runCancel := func(t *testing.T, ctx context.Context, unique, token, wantPath string, invoke func(*portalFileChooser) nativeui.EffectStatus, trigger func()) *fakePortalRequest {
		t.Helper()
		opened, done := make(chan struct{}), make(chan nativeui.EffectStatus, 1)
		fake := newFakePortalRequest(unique)
		fake.onOpen = func(*fakePortalRequest, string) { close(opened) }
		chooser := staticPortalChooser(ctx, fake, token)
		go func() { done <- invoke(chooser) }()
		awaitPortalChan(t, opened, 5*time.Second, "OpenFile was not called")
		trigger()
		if status := awaitPortalChan(t, done, 5*time.Second, "canceled portal dialog hung"); status != nativeui.EffectCancelled {
			t.Fatalf("status = %q, want cancelled", status)
		}
		fake.mu.Lock()
		closedReqs, unsub, closed := slices.Clone(fake.closedRequests), fake.unsubscribed, fake.closed
		fake.mu.Unlock()
		mustErrIf(t, !slices.Equal(closedReqs, []string{wantPath}) || !unsub || !closed, "closedRequests=%v (want [%s]) unsub=%t closed=%t", closedReqs, wantPath, unsub, closed)
		return fake
	}
	t.Run("window context cancel closes active request", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		runCancel(t, ctx, ":1.50", "tok_cancel", "/org/freedesktop/portal/desktop/request/1_50/tok_cancel", func(c *portalFileChooser) nativeui.EffectStatus {
			_, st := c.choose(nativeui.FileRequest{Pick: &files.Pick{Title: "Open", MaxBytes: 16}})
			return st
		}, cancel)
	})
	t.Run("filebridge ticket cancel closes active portal request", func(t *testing.T) {
		pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}
		id := t.Name()
		filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		runCancel(t, context.Background(), ":1.51", "tok_ticket", "/org/freedesktop/portal/desktop/request/1_51/tok_ticket", func(c *portalFileChooser) nativeui.EffectStatus {
			_, st := c.chooseMultiple(id, nativeui.FileRequest{MultiPick: pick})
			return st
		}, func() { filebridge.Cancel(id) })
	})
	t.Run("folder supersedes multi-import and releases on close", func(t *testing.T) {
		pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}
		first, second := t.Name()+"-first", t.Name()+"-second"
		for _, id := range []string{first, second} {
			filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
			defer filebridge.Release(id)
		}
		chooser := newPortalFileChooser(context.Background(), func(context.Context) (portalRequestClient, error) {
			fake := newFakePortalRequest(":1.52")
			fake.onOpen = func(req *fakePortalRequest, expected string) {
				req.responses <- portalResponse{Path: expected, Code: portalResponseCancelled}
			}
			return fake, nil
		})
		chooser.chooseMultiple(first, nativeui.FileRequest{MultiPick: pick})
		mustErrIf(t, filebridge.Check(first) != nil, "first ticket should remain live until replaced or closed")
		chooser.chooseStream(second, nativeui.FileRequest{FolderPick: &files.FolderPick{Title: "Choose folder", MaxFiles: pick.MaxFiles, MaxBytes: pick.MaxBytes, MaxTotalBytes: pick.MaxTotalBytes}})
		mustErrIf(t, filebridge.Check(first) == nil || filebridge.Check(second) != nil, "folder pick should revoke first ticket and keep second live")
		chooser.close()
		mustErrIf(t, filebridge.Check(second) == nil, "close should revoke tracked multi-import ticket")
		if _, status := chooser.chooseMultiple(second, nativeui.FileRequest{MultiPick: pick}); status != nativeui.EffectCancelled {
			t.Fatalf("closed chooser returned %q, want cancelled", status)
		}
	})
}

func checkFolderSnapshots(t *testing.T, dir string, want int) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	mustErr(t, err)
	count := len(entries)
	if runtime.GOOS == "linux" {
		fds, err := os.ReadDir("/proc/self/fd")
		mustErr(t, err)
		for _, fd := range fds {
			if target, _ := os.Readlink(filepath.Join("/proc/self/fd", fd.Name())); strings.HasPrefix(target, dir+"/") {
				count++
			}
		}
	} else if runtime.GOOS != "windows" {
		want = 0
	}
	mustErrIf(t, count != want, "scratch files or open descriptors = %d, want %d", count, want)
}

func TestPortalScreensEndToEndAndTeardown(t *testing.T) {
	inputDir, dataDir := t.TempDir(), t.TempDir()
	docPath, savePath := filepath.Join(inputDir, "note.txt"), filepath.Join(inputDir, "exported.txt")
	streamInPath, streamOutPath := filepath.Join(inputDir, "stream.bin"), filepath.Join(inputDir, "stream-out.bin")
	multiOne, multiTwo := filepath.Join(inputDir, "one.txt"), filepath.Join(inputDir, "two.txt")
	mustErr(t, os.Mkdir(filepath.Join(inputDir, "sub"), 0700))
	for p, content := range map[string]string{
		docPath: "hello portal", streamInPath: "streamed payload", multiOne: "first", multiTwo: "second",
		filepath.Join(inputDir, "a.css"): "first", filepath.Join(inputDir, "sub/b.c\u017fs"): "second",
	} {
		mustErr(t, os.WriteFile(p, []byte(content), 0o600))
	}
	virtualFiles := map[string]string{
		"/virtual/folder": inputDir, "/virtual/note.txt": docPath, "/virtual/exported.txt": savePath,
		"/virtual/stream.bin": streamInPath, "/virtual/stream-out.bin": streamOutPath,
		"/virtual/one.txt": multiOne, "/virtual/two.txt": multiTwo,
	}
	toURI := func(virtualPath string) string {
		parts := strings.Split(virtualPath, "/")
		for i, seg := range parts {
			parts[i] = url.PathEscape(seg)
		}
		return "file://" + strings.Join(parts, "/")
	}
	folderStarted, releaseFolder := make(chan struct{}), make(chan struct{})
	unblockFolder := sync.OnceFunc(func() { close(releaseFolder) })
	defer unblockFolder()
	folderDone := make(chan error, 1)
	var (
		folderNames, completions, multiNames, multiBodies, commandPayloads []string
		folderCalls                                                        int
		fileResultTimeout, timedOutTicket, timedOutRequest, streamedBody   string
		gotContract                                                        nativeui.Contract
		importedDoc                                                        *files.Document
	)
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			gotContract, _ = nativeui.RendererContract(ctx)
			return nativeui.Screen{
				Title: "Portal Files",
				Form:  &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"}}},
				Actions: []nativeui.Action{
					{ID: "pick", Label: "Open", Icon: nativeui.IconFile}, {ID: "export", Label: "Save"},
					{ID: "stream-in", Label: "Stream In"}, {ID: "stream-out", Label: "Stream Out"},
					{ID: "multi", Label: "Multi Import"}, {ID: "folder", Label: "Import folder"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "pick", Pick: &files.Pick{Title: "Open note", Extensions: []string{".txt"}, MaxBytes: 1024}}}, nil
			},
			"export": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "export", Export: &files.Document{Name: "exported.txt", MediaType: "text/plain", Data: []byte(req.Values["body"])}}}, nil
			},
			"stream-in": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "stream-in", StreamPick: &files.StreamPick{Title: "Stream open", Extensions: []string{".bin"}, MaxBytes: 1024}}}, nil
			},
			"stream-out": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				payload := []byte("stream:" + req.Values["body"])
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "stream-out", StreamExport: &files.StreamExport{
					Name: "stream-out.bin", MediaType: "application/octet-stream",
					Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(payload)), nil },
				}}}, nil
			},
			"folder": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "folder", Commit: true, FolderPick: &files.FolderPick{
					Title: "Choose folder", Extensions: []string{".css"}, Recursive: true, MaxFiles: 2, MaxBytes: 6, MaxTotalBytes: 11,
				}}}, nil
			},
			"multi": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "multi", MultiPick: &files.MultiPick{
					Title: "Multi open", Extensions: []string{".txt"}, MaxFiles: 3, MaxBytes: 1024, MaxTotalBytes: 2048,
				}}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"pick": func(_ context.Context, _ nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
				importedDoc = res.File
				return nativeui.Result{Announcement: "Opened"}, nil
			},
			"stream-in": func(_ context.Context, _ nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
				defer res.Handle.Close()
				r, err := res.Handle.Open()
				if err != nil {
					return nativeui.Result{}, err
				}
				data, err := io.ReadAll(r)
				r.Close()
				if err != nil {
					return nativeui.Result{}, err
				}
				streamedBody = string(data)
				return nativeui.Result{Announcement: "Streamed"}, nil
			},
			"folder": func(_ context.Context, _ nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
				folderCalls++
				if fileResultTimeout == "during dispatch" {
					close(folderStarted)
					<-releaseFolder
				}
				for _, h := range res.Handles {
					folderNames = append(folderNames, h.Info().Name)
					h.Close()
				}
				return nativeui.Result{Announcement: "Imported folder"}, nil
			},
			"multi": func(_ context.Context, _ nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
				for _, handle := range res.Handles {
					multiNames = append(multiNames, handle.Info().Name)
					r, err := handle.Open()
					if err != nil {
						handle.Close()
						return nativeui.Result{}, err
					}
					data, err := io.ReadAll(r)
					r.Close()
					handle.Close()
					if err != nil {
						return nativeui.Result{}, err
					}
					multiBodies = append(multiBodies, string(data))
				}
				return nativeui.Result{Announcement: "Multi imported"}, nil
			},
		},
	})
	mustErr(t, err)
	backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	binding := nativeframe.App{
		Name: "Portal", ID: "dev.example.portal", Root: app.Root,
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) {
			commandPayloads = append(commandPayloads, payload)
			var cmd nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &cmd))
			if cmd.Kind == "file-result" && fileResultTimeout != "" {
				mustErrIf(t, timedOutTicket != "" || cmd.FileResult.Status != nativeui.EffectCompleted || filebridge.Check(cmd.FileID) != nil,
					"expected one successful folder delivery attempt, got %+v", cmd)
				timedOutTicket, timedOutRequest = cmd.FileID, cmd.RequestID
				checkFolderSnapshots(t, dataDir, 2)
				switch fileResultTimeout {
				case "during dispatch":
					go func() { _, err := backend.CommandJSON(t.Context(), payload); folderDone <- err }()
					select {
					case <-folderStarted:
					case err := <-folderDone:
						t.Fatalf("file-result returned before the handler started: %v", err)
					}
				case "after dispatch":
					if _, err := backend.CommandJSON(t.Context(), payload); err != nil {
						t.Fatal(err)
					}
				}
				return "", context.DeadlineExceeded
			}
			if fileResultTimeout == "during dispatch" && timedOutTicket != "" && cmd.Kind != "render-media" {
				mustErrIf(t, cmd.Kind != "complete" || cmd.RequestID != timedOutRequest || cmd.FileID != timedOutTicket, "unexpected completion while settling folder result: %+v", cmd)
				result, err := backend.CommandJSON(context.Background(), payload)
				var reply nativeui.Reply
				mustErr(t, json.Unmarshal([]byte(result), &reply))
				code := "ok"
				if reply.Error != nil {
					code = reply.Error.Code
				}
				completions = append(completions, code)
				return result, err
			}
			return backend.CommandJSON(context.Background(), payload)
		},
	}
	var nextURIs []string
	chooser := newPortalFileChooser(context.Background(), func(context.Context) (portalRequestClient, error) {
		uris := slices.Clone(nextURIs)
		fake := newFakePortalRequest(":1.90")
		reply := func(req *fakePortalRequest, expected string) {
			req.responses <- portalResponse{Path: expected, Code: portalResponseSuccess, URIs: uris, HasURIs: true}
		}
		fake.onOpen, fake.onSave = reply, reply
		return fake, nil
	})
	chooser.resolvePath = func(decoded string) string {
		if realPath, ok := virtualFiles[path.Clean(decoded)]; ok {
			return realPath
		}
		return decoded
	}
	var retrySettlement func()
	noTimer := func(_ time.Duration, fire func()) func() bool {
		if fileResultTimeout == "during dispatch" {
			retrySettlement = fire
		}
		return func() bool { return true }
	}
	h := &screensHarness{t: t}
	h.w = newScreensWithFileDialogs(binding, dataDir, func(work func() func()) { work()() }, noTimer, chooser.dialogs(3), nil)
	t.Cleanup(func() { chooser.close(); _ = h.w.controller.Shutdown() })
	h.refresh()
	mustErrIf(t, gotContract.Capabilities[nativeui.CapabilityFiles] != nativeui.SupportAvailable ||
		gotContract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileStreamOperation) != nativeui.SupportAvailable ||
		gotContract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileMultiImportOperation) != nativeui.SupportAvailable ||
		gotContract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileFolderImportOperation) != nativeui.SupportAvailable,
		"portal capabilities missing: %+v", gotContract)
	runAction := func(actionID string, uris ...string) {
		t.Helper()
		nextURIs = uris
		h.w.controller.Action(0, actionID)
		h.w.fileWorkers.Wait()
		h.refresh()
		h.w.fileWorkers.Wait()
		h.refresh()
	}
	h.typeInto("pane0-field-body", "draft body")
	runAction("pick", toURI("/virtual/note.txt"))
	mustErrIf(t, importedDoc == nil || importedDoc.Name != "note.txt" || string(importedDoc.Data) != "hello portal", "bounded pick got %+v", importedDoc)
	runAction("export", toURI("/virtual/exported.txt"))
	if got, err := os.ReadFile(savePath); err != nil || string(got) != "draft body" {
		t.Fatalf("bounded export wrote %q (%v)", got, err)
	}
	runAction("stream-in", toURI("/virtual/stream.bin"))
	mustErrIf(t, streamedBody != "streamed payload", "stream import got %q", streamedBody)
	runAction("stream-out", toURI("/virtual/stream-out.bin"))
	if got, err := os.ReadFile(streamOutPath); err != nil || string(got) != "stream:draft body" {
		t.Fatalf("stream export wrote %q (%v)", got, err)
	}
	runAction("multi", toURI("/virtual/two.txt"), toURI("/virtual/one.txt"))
	mustErrIf(t, !slices.Equal(multiNames, []string{"two.txt", "one.txt"}) || !slices.Equal(multiBodies, []string{"second", "first"}),
		"multi-import got names=%v bodies=%v", multiNames, multiBodies)
	for _, timing := range []string{"before dispatch", "after dispatch", "during dispatch"} {
		folderCalls, folderNames, fileResultTimeout, timedOutTicket = 0, nil, timing, ""
		runAction("folder", "file://LOCALHOST/virtual/folder")
		if timing == "during dispatch" {
			controller := h.w.controller
			mustErrIf(t, timedOutTicket == "" || !controller.Busy() || retrySettlement == nil, "active folder result did not retain its completion")
			retrySettlement()
			h.refresh()
			retry := controller.Frame(false).Panes[0].Primary
			mustErrIf(t, retry == nil || retry.Label != "Check result", "missing action to check a pending file result: %+v", retry)
			controller.Action(0, retry.ID)
			unblockFolder()
			mustErr(t, <-folderDone)
			mustErrIf(t, !slices.Equal(completions, []string{"pending", "pending", "pending"}), "retry while the handler ran: %v", completions)
			controller.Complete()
			retrySettlement()
			h.refresh()
			controller.Complete()
			mustErrIf(t, !slices.Equal(completions, []string{"pending", "pending", "pending", "ok"}) || controller.Busy() || controller.Frame(false).Panes[0].Primary != nil,
				"settlement after the handler returned: %v", completions)
		}
		want := 1
		if timing == "before dispatch" {
			want = 0
		}
		mustErrIf(t, timedOutTicket == "" || filebridge.Check(timedOutTicket) == nil || folderCalls != want || len(folderNames) != 2*want,
			"timeout %s: ticket=%q, calls=%d, handles=%v", timing, timedOutTicket, folderCalls, folderNames)
		checkFolderSnapshots(t, dataDir, 0)
		fileResultTimeout, folderNames, importedDoc = "", nil, nil
		runAction("pick", toURI("/virtual/note.txt"))
		mustErrIf(t, importedDoc == nil || string(importedDoc.Data) != "hello portal", "ordinary picker after timeout %s: got %+v", timing, importedDoc)
		runAction("folder", "file://LOCALHOST/virtual/folder")
		mustErrIf(t, folderCalls != want+1 || !slices.Equal(folderNames, []string{"a.css", "sub/b.c\u017fs"}),
			"next picker after timeout %s: calls=%d, handles=%v", timing, folderCalls, folderNames)
		checkFolderSnapshots(t, dataDir, 0)
	}
	for _, payload := range commandPayloads {
		mustErrIf(t, strings.Contains(payload, inputDir) || strings.Contains(payload, "/virtual/") || strings.Contains(payload, "file://") || strings.Contains(payload, "a.css"),
			"host path leaked into command protocol: %s", payload)
	}
	if state, _ := h.w.controller.State(0); !state.Dirty || state.Values["body"] != "draft body" {
		t.Fatalf("editor draft was not preserved across portal operations: %+v", state)
	}
	if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 {
		t.Fatalf("scratch files left behind: %v, %v", entries, err)
	}
	nextURIs = []string{"file:///virtual/folder"}
	h.w.controller.Action(0, "folder")
	h.w.fileWorkers.Wait()
	var complete func()
	h.w.run = func(work func() func()) { complete = work() }
	h.w.drain()
	mustErrIf(t, complete == nil, "folder copy did not start")
	h.w.controller.Edit(0, "body", "new draft")
	complete()
	h.w.drain()
	mustErrIf(t, len(folderNames) != 2 || filebridge.Check(h.w.fileTransfer) == nil, "stale folder selection settled")
	if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 {
		t.Fatalf("stale snapshots = %v, %v", entries, err)
	}
	if state, _ := h.w.controller.State(0); state.Values["body"] != "new draft" {
		t.Fatal("stale folder replaced newer edits")
	}
	opened, closedReq := make(chan struct{}), make(chan string, 1)
	blockFake := newFakePortalRequest(":1.99")
	blockFake.onOpen = func(*fakePortalRequest, string) { close(opened) }
	blockFake.onClose = func(reqPath string) { closedReq <- reqPath }
	blockChooser := staticPortalChooser(context.Background(), blockFake, "tok_teardown")
	teardownScreen := newScreensWithFileDialogs(binding, t.TempDir(), nil, noTimer, blockChooser.dialogs(1), nil)
	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		runDone <- teardownScreen.runWindow(ctx, func(runCtx context.Context, view func() View, _ <-chan struct{}) error {
			view()
			teardownScreen.File(nativeui.FileRequest{Pick: &files.Pick{Title: "Open", MaxBytes: 16}}, func(nativeui.FileResult) {})
			<-opened
			<-runCtx.Done()
			return nil
		})
	}()
	awaitPortalChan(t, opened, 5*time.Second, "teardown test portal dialog did not open")
	cancel()
	mustErrf(t, awaitPortalChan(t, runDone, 5*time.Second, "runWindow hung while closing an active portal dialog"), "runWindow returned error")
	if reqPath := awaitPortalChan(t, closedReq, 2*time.Second, "runWindow teardown did not call org.freedesktop.portal.Request.Close"); reqPath != "/org/freedesktop/portal/desktop/request/1_99/tok_teardown" {
		t.Fatalf("CloseRequest path = %q", reqPath)
	}
}

func TestScreensAdvertiseMultiImportOnlyWithBothPickers(t *testing.T) {
	choose := func(nativeui.FileRequest) (string, nativeui.EffectStatus) { return "", nativeui.EffectCancelled }
	chooseMultiple := func(string, nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
		return nil, nativeui.EffectCancelled
	}
	for _, test := range []struct {
		name    string
		dialogs fileDialogs
		files   bool
		multi   bool
	}{
		{"both pickers", fileDialogs{choose: choose, chooseMultiple: chooseMultiple}, true, true},
		{"single-file picker", fileDialogs{choose: choose}, true, false},
		{"multi-file picker without a chooser", fileDialogs{chooseMultiple: chooseMultiple}, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := framefixture.New(t)
			var hello *nativeui.Hello
			app := nativeframe.App{Name: "Fixture", ID: "dev.example.fixture", Start: f.Start, Stop: f.Stop, Root: f.Root,
				Command: func(payload string) (string, error) {
					var command nativeui.Command
					mustErr(t, json.Unmarshal([]byte(payload), &command))
					if command.Kind == "hello" {
						hello = command.Hello
					}
					return f.Command(payload)
				}}
			inline := func(work func() func()) { work()() }
			noTimer := func(time.Duration, func()) func() bool { return func() bool { return true } }
			w := newScreensWithFileDialogs(app, t.TempDir(), inline, noTimer, test.dialogs, nil)
			t.Cleanup(func() { _ = w.controller.Shutdown() })
			w.view()
			mustErrIf(t, hello == nil, "no hello was sent")
			operations := hello.Operations[nativeui.CapabilityFiles]
			if got := slices.Contains(operations, nativeui.FileStreamOperation); got != test.files {
				t.Fatalf("stream advertised %t, want %t: %v", got, test.files, operations)
			}
			if got := slices.Contains(operations, nativeui.FileMultiImportOperation); got != test.multi {
				t.Fatalf("multi-import advertised %t, want %t: %v", got, test.multi, operations)
			}
		})
	}
}

func TestScreensMultiImportSettlesWithoutCopying(t *testing.T) {
	pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
	for _, test := range []struct {
		name      string
		picker    bool
		cancelled bool
		status    nativeui.EffectStatus
		opens     int
		want      nativeui.EffectStatus
	}{
		{"no multi-file picker", false, false, "", 0, nativeui.EffectUnsupported},
		{"transfer already cancelled", true, true, nativeui.EffectCompleted, 0, nativeui.EffectCancelled},
		{"Open dismissed", true, false, nativeui.EffectCancelled, 1, nativeui.EffectCancelled},
		{"Open failed", true, false, nativeui.EffectFailed, 1, nativeui.EffectFailed},
	} {
		t.Run(test.name, func(t *testing.T) {
			id := t.Name()
			transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
			defer filebridge.Release(id)
			if test.cancelled {
				filebridge.Cancel(id)
			}
			opens := 0
			dialogs := fileDialogs{choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
				t.Fatal("multi-file import used the single-file picker")
				return "", nativeui.EffectFailed
			}}
			if test.picker {
				dialogs.chooseMultiple = func(got string, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
					opens++
					mustErrIf(t, got != id || request.MultiPick != pick, "picker received %q and %+v", got, request)
					return []string{"selected.txt"}, test.status
				}
			}
			run := func(func() func()) { t.Fatal("an unfinished pick started a copy") }
			w := newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), run, nil, dialogs, nil)
			var statuses []nativeui.EffectStatus
			w.StreamFile(id, nativeui.FileRequest{MultiPick: pick}, func(result nativeui.FileResult) { statuses = append(statuses, result.Status) })
			if opens != test.opens || !slices.Equal(statuses, []nativeui.EffectStatus{test.want}) || w.presenting != nil {
				t.Fatalf("picker opened %d times, results %v, copy dialog %t", opens, statuses, w.presenting != nil)
			}
			mustErrIf(t, filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil || w.fileTransfer != id, "the unfinished pick left its transfer live")
		})
	}
}

func TestBuildWindowsFileDialogsRequiresChooserAndSubclass(t *testing.T) {
	choose := func(nativeui.FileRequest) (string, nativeui.EffectStatus) { return "", nativeui.EffectCancelled }
	chooseMultiple := func(string, nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
		return nil, nativeui.EffectCancelled
	}
	for _, test := range []struct {
		name      string
		chooser   bool
		subclass  bool
		wantPick  bool
		wantMulti bool
	}{
		{"no chooser", false, true, false, false},
		{"no subclass", true, false, true, false},
		{"chooser and subclass", true, true, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := buildWindowsFileDialogs(test.chooser, test.subclass, choose, chooseMultiple)
			mustErrIf(t, (got.choose != nil) != test.wantPick || (got.chooseMultiple != nil) != test.wantMulti, "got choose=%t chooseMultiple=%t, want %t %t",
				got.choose != nil, got.chooseMultiple != nil, test.wantPick, test.wantMulti)
		})
	}
}

func TestMultiFileOwnerBookTracksAndRevokesTickets(t *testing.T) {
	var book multiFileOwnerBook
	pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
	first, second := t.Name()+"-first", t.Name()+"-second"
	for _, id := range []string{first, second} {
		filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
	}
	const owner uintptr = 0x1234
	attaches, opens := 0, 0
	attachOK := func(got uintptr) bool {
		attaches++
		mustErrIf(t, got != owner, "attach received owner %#x", got)
		return true
	}
	choose := func(got uintptr, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
		opens++
		mustErrIf(t, got != owner || request.MultiPick != pick, "choose received owner %#x and %+v", got, request)
		return []string{"ok.txt"}, nativeui.EffectCompleted
	}
	if _, status := book.choose(0, first, nativeui.FileRequest{MultiPick: pick}, attachOK, choose); status != nativeui.EffectFailed || attaches != 0 || opens != 0 {
		t.Fatalf("missing owner returned %q (attaches=%d opens=%d)", status, attaches, opens)
	}
	if _, status := book.choose(owner, first, nativeui.FileRequest{MultiPick: pick}, func(uintptr) bool { return false }, choose); status != nativeui.EffectFailed || opens != 0 {
		t.Fatalf("failed attach returned %q (opens=%d)", status, opens)
	}
	if _, tracked := book.ticket(owner); tracked {
		t.Fatal("failed attach tracked an owner ticket")
	}
	for _, step := range []struct {
		id                    string
		firstLive, secondLive bool
	}{
		{first, true, true},
		{first, true, true},
		{second, false, true},
	} {
		paths, status := book.choose(owner, step.id, nativeui.FileRequest{MultiPick: pick}, attachOK, choose)
		if status != nativeui.EffectCompleted || !slices.Equal(paths, []string{"ok.txt"}) {
			t.Fatalf("choose(%q) returned %v, %q", step.id, paths, status)
		}
		if tracked, ok := book.ticket(owner); !ok || tracked != step.id {
			t.Fatalf("owner tracks %q (%t), want %q", tracked, ok, step.id)
		}
		if live := filebridge.Check(first) == nil; live != step.firstLive {
			t.Fatalf("after %q first ticket live=%t, want %t", step.id, live, step.firstLive)
		}
		if live := filebridge.Check(second) == nil; live != step.secondLive {
			t.Fatalf("after %q second ticket live=%t, want %t", step.id, live, step.secondLive)
		}
	}
	book.destroy(owner + 1)
	mustErrIf(t, filebridge.Check(second) != nil, "destroying another window revoked the active ticket")
	book.destroy(owner)
	if _, tracked := book.ticket(owner); tracked || filebridge.Check(second) == nil {
		t.Fatalf("destroying owner left tracked=%t secondLive=%t", tracked, filebridge.Check(second) == nil)
	}
}

func TestScreensMultiImportStreamFile(t *testing.T) {
	checkScratch := func(t *testing.T, dir string, want int) {
		t.Helper()
		entries, err := os.ReadDir(dir)
		mustErrIf(t, err != nil || len(entries) != want, "scratch directory has %d entries, want %d: %v", len(entries), want, err)
	}
	t.Run("copies ordered files", func(t *testing.T) {
		input, dir := t.TempDir(), t.TempDir()
		names, bodies := []string{"second.txt", "first.txt"}, []string{"two", "one"}
		paths := make([]string, len(names))
		for i, name := range names {
			paths[i] = filepath.Join(input, name)
			mustErr(t, os.WriteFile(paths[i], []byte(bodies[i]), 0o600))
		}
		pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		dialogs := fileDialogs{chooseMultiple: func(string, nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
			return paths, nativeui.EffectCompleted
		}}
		w := newScreensWithFileDialogs(nativeframe.App{}, dir, func(work func() func()) { work()() }, nil, dialogs, nil)
		var statuses []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{MultiPick: pick}, func(result nativeui.FileResult) { statuses = append(statuses, result.Status) })
		if !slices.Equal(statuses, []nativeui.EffectStatus{nativeui.EffectCompleted}) || w.presenting != nil {
			t.Fatalf("got statuses %v, copy dialog %t", statuses, w.presenting != nil)
		}
		handles := transfer.BorrowMultiImport()
		mustErrIf(t, len(handles) != len(names), "borrowed %d handles, want %d", len(handles), len(names))
		for i, handle := range handles {
			mustErr(t, os.Remove(paths[i]))
			if info := handle.Info(); info.Name != names[i] || info.Size != int64(len(bodies[i])) {
				t.Fatalf("handle %d metadata: %+v", i, info)
			}
			reader, err := handle.Open()
			mustErr(t, err)
			body, err := io.ReadAll(reader)
			reader.Close()
			mustErrIf(t, err != nil || string(body) != bodies[i], "handle %d body %q, err %v", i, body, err)
			handle.Close()
		}
		checkScratch(t, dir, 0)
	})
	t.Run("cleans scratch after a later file fails", func(t *testing.T) {
		input, dir := t.TempDir(), t.TempDir()
		first := filepath.Join(input, "first.txt")
		mustErr(t, os.WriteFile(first, []byte("one"), 0o600))
		pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		dialogs := fileDialogs{chooseMultiple: func(string, nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
			return []string{first, filepath.Join(input, "missing.txt")}, nativeui.EffectCompleted
		}}
		w := newScreensWithFileDialogs(nativeframe.App{}, dir, func(work func() func()) { work()() }, nil, dialogs, nil)
		var statuses []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{MultiPick: pick}, func(result nativeui.FileResult) { statuses = append(statuses, result.Status) })
		if !slices.Equal(statuses, []nativeui.EffectStatus{nativeui.EffectFailed}) || w.presenting != nil {
			t.Fatalf("got statuses %v, copy dialog %t", statuses, w.presenting != nil)
		}
		mustErrIf(t, filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil, "failed multi-import left transfer live")
		checkScratch(t, dir, 0)
	})
	t.Run("revoked while Open is showing", func(t *testing.T) {
		input, dir := t.TempDir(), t.TempDir()
		path := filepath.Join(input, "file.txt")
		mustErr(t, os.WriteFile(path, []byte("text"), 0o600))
		pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		dialogs := fileDialogs{chooseMultiple: func(got string, _ nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
			filebridge.Release(got)
			return []string{path}, nativeui.EffectCompleted
		}}
		run := func(func() func()) { t.Fatal("revocation during Open started a copy") }
		w := newScreensWithFileDialogs(nativeframe.App{}, dir, run, nil, dialogs, nil)
		var statuses []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{MultiPick: pick}, func(result nativeui.FileResult) { statuses = append(statuses, result.Status) })
		if !slices.Equal(statuses, []nativeui.EffectStatus{nativeui.EffectCancelled}) || w.presenting != nil {
			t.Fatalf("got statuses %v, copy dialog %t", statuses, w.presenting != nil)
		}
		mustErrIf(t, filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil, "revocation during Open left transfer live")
		checkScratch(t, dir, 0)
	})
	t.Run("revoked after copy before settlement", func(t *testing.T) {
		input, dir := t.TempDir(), t.TempDir()
		path := filepath.Join(input, "file.txt")
		mustErr(t, os.WriteFile(path, []byte("text"), 0o600))
		pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		dialogs := fileDialogs{chooseMultiple: func(string, nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
			return []string{path}, nativeui.EffectCompleted
		}}
		run := func(work func() func()) {
			done := work()
			mustErrIf(t, filebridge.Check(id) != nil, "copy did not leave transfer live before revocation")
			if runtime.GOOS == "windows" {
				checkScratch(t, dir, 1)
			}
			filebridge.Release(id)
			done()
		}
		w := newScreensWithFileDialogs(nativeframe.App{}, dir, run, nil, dialogs, nil)
		var statuses []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{MultiPick: pick}, func(result nativeui.FileResult) { statuses = append(statuses, result.Status) })
		if !slices.Equal(statuses, []nativeui.EffectStatus{nativeui.EffectCancelled}) || w.presenting != nil {
			t.Fatalf("got statuses %v, copy dialog %t", statuses, w.presenting != nil)
		}
		mustErrIf(t, filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil, "late revocation left transfer live")
		checkScratch(t, dir, 0)
	})
}

func TestGPUBookmarksOmittedWithoutHandlers(t *testing.T) {
	var advertised bool
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			contract, ok := nativeui.RendererContract(ctx)
			advertised = ok && contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileBookmarkOperation) == nativeui.SupportAvailable
			return nativeui.Screen{Title: "Docs", Text: "Home", Actions: []nativeui.Action{{ID: "list", Label: "List"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"list": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "list", ListBookmarks: &files.ListBookmarks{}}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"list": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
				t.Error("continuation ran without bookmark support")
				return nativeui.Result{}, nil
			},
		},
	})
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	binding := nativeframe.App{
		Name: "Docs", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	dialogs := fileDialogs{choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
		return "", nativeui.EffectCancelled
	}}
	inline := func(work func() func()) { work()() }
	h := &screensHarness{t: t}
	h.w = newScreensWithFileDialogs(binding, t.TempDir(), inline, nil, dialogs, nil)
	h.refresh()
	mustErrIf(t, advertised, "GPU without bookmark handlers advertised files/v1 bookmarks")
	h.w.controller.Action(0, "list")
	if len(h.w.alerts) == 0 || h.w.alerts[0] != "Persistent document bookmarks are unavailable in this renderer." {
		t.Fatalf("expected unsupported alert, got %v", h.w.alerts)
	}
}

func TestGPUBookmarkReopenCancelStopsTransfer(t *testing.T) {
	const id = "gpu-bookmark-reopen-cancel"
	reopen := &files.ReopenBookmark{BookmarkID: "bm-0123456789abcdef0123456789abcdef", MaxBytes: 64}
	task := filebridge.ClaimImport(id, reopen.MaxBytes, reopen.Accept)
	defer filebridge.Release(id)
	var w *screens
	run := func(work func() func()) {
		mustErrIf(t, w.presenting == nil || w.presenting.view.Title != "Opening bookmarked file", "reopen progress dialog was not shown")
		w.presenting.answer("cancel", nil)
		work()()
	}
	dialogs := fileDialogs{
		choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) { return "", nativeui.EffectCancelled },
		bookmarks: &bookmarkHandlers{
			reopen: func(_ context.Context, transferID, _, _ string, _ files.ReopenBookmark) nativeui.FileResult {
				if filebridge.Check(transferID) != nil {
					return nativeui.FileResult{Status: nativeui.EffectCancelled}
				}
				return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkActive}
			},
		},
	}
	w = newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), run, nil, dialogs, nil)
	var got nativeui.FileResult
	w.StreamFile(id, nativeui.FileRequest{ReopenBookmark: reopen}, func(res nativeui.FileResult) { got = res })
	w.fileWorkers.Wait()
	if got.Status != nativeui.EffectCancelled || got.GrantStatus != "" || task.TakeImport() != nil || w.presenting != nil {
		t.Fatalf("cancelled reopen result=%+v presenting=%v", got, w.presenting != nil)
	}
}

func TestGPUAsyncBookmarkPickShutdownRollsBack(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var forgotID string
	dialogs := fileDialogs{
		async: true,
		choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			close(entered)
			<-release
			return filepath.Join(t.TempDir(), "late.txt"), nativeui.EffectCompleted
		},
		close: func() { close(release) },
		bookmarks: &bookmarkHandlers{
			canAdd: func(string) bool { return true },
			create: func(context.Context, string, string, files.PickBookmark) nativeui.FileResult {
				return nativeui.FileResult{
					Status:      nativeui.EffectCompleted,
					GrantStatus: files.BookmarkActive,
					Bookmark:    &files.Bookmark{ID: "bm-11112222333344445555666677778888", Name: "late.txt", MediaType: "text/plain", Size: 4},
				}
			},
			forget: func(_ context.Context, _ string, f files.ForgetBookmark) nativeui.FileResult {
				forgotID = f.BookmarkID
				return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkRevoked}
			},
		},
	}
	w := newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), nil, nil, dialogs, nil)
	var got nativeui.FileResult
	err := w.runWindow(context.Background(), func(context.Context, func() View, <-chan struct{}) error {
		w.StreamFile("pick-id", nativeui.FileRequest{PickBookmark: &files.PickBookmark{Title: "Pin", MaxBytes: 64}}, func(res nativeui.FileResult) { got = res })
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("async chooser did not start")
		}
		return nil
	})
	mustErr(t, err)
	mustErrIf(t, got.Status != nativeui.EffectCancelled || forgotID != "", "late pick during shutdown: status=%q forgotID=%q", got.Status, forgotID)
	raw, _ := json.Marshal(got)
	mustErrIf(t, string(raw) != `{"status":"cancelled"}`, "unexpected cancelled wire payload: %s", raw)
}

func TestGPUBookmarkPickDroppedOnStopServicesRollsBack(t *testing.T) {
	t.Run("queued completion dropped by stopServices rolls back once", func(t *testing.T) {
		const createdID = "bm-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		created := make(chan struct{})
		var mu sync.Mutex
		var forgot []string
		dialogs := fileDialogs{
			choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
				return filepath.Join(t.TempDir(), "doc.txt"), nativeui.EffectCompleted
			},
			bookmarks: &bookmarkHandlers{
				canAdd: func(string) bool { return true },
				create: func(context.Context, string, string, files.PickBookmark) nativeui.FileResult {
					defer close(created)
					return nativeui.FileResult{
						Status:      nativeui.EffectCompleted,
						GrantStatus: files.BookmarkActive,
						Bookmark:    &files.Bookmark{ID: createdID, Name: "doc.txt", MediaType: "text/plain", Size: 4},
					}
				},
				forget: func(_ context.Context, _ string, f files.ForgetBookmark) nativeui.FileResult {
					mu.Lock()
					forgot = append(forgot, f.BookmarkID)
					mu.Unlock()
					return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkRevoked}
				},
			},
		}
		w := newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), nil, nil, dialogs, nil)
		var got nativeui.FileResult
		var answered atomic.Int32
		w.StreamFile("pick-id", nativeui.FileRequest{PickBookmark: &files.PickBookmark{Title: "Pin", MaxBytes: 64}}, func(res nativeui.FileResult) {
			got = res
			answered.Add(1)
		})
		select {
		case <-created:
		case <-time.After(2 * time.Second):
			t.Fatal("bookmark create worker did not complete")
		}
		w.fileWorkers.Wait()
		mustErr(t, w.stopServices())
		mu.Lock()
		gotForgot := append([]string(nil), forgot...)
		mu.Unlock()
		mustErrIf(t, len(gotForgot) != 1 || gotForgot[0] != createdID, "forgot = %v, want [%s]", gotForgot, createdID)
		if answered.Load() != 1 || got.Status != nativeui.EffectCancelled || got.Bookmark != nil {
			t.Fatalf("answered=%d got=%+v, want single cancelled result without bookmark", answered.Load(), got)
		}
	})
	t.Run("in-flight create racing with stopServices rolls back once", func(t *testing.T) {
		const createdID = "bm-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		entered := make(chan struct{})
		release := make(chan struct{})
		var mu sync.Mutex
		var forgot []string
		dialogs := fileDialogs{
			choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
				return filepath.Join(t.TempDir(), "doc.txt"), nativeui.EffectCompleted
			},
			bookmarks: &bookmarkHandlers{
				canAdd: func(string) bool { return true },
				create: func(context.Context, string, string, files.PickBookmark) nativeui.FileResult {
					close(entered)
					<-release
					return nativeui.FileResult{
						Status:      nativeui.EffectCompleted,
						GrantStatus: files.BookmarkActive,
						Bookmark:    &files.Bookmark{ID: createdID, Name: "doc.txt", MediaType: "text/plain", Size: 4},
					}
				},
				forget: func(_ context.Context, _ string, f files.ForgetBookmark) nativeui.FileResult {
					mu.Lock()
					forgot = append(forgot, f.BookmarkID)
					mu.Unlock()
					return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkRevoked}
				},
			},
		}
		w := newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), nil, nil, dialogs, nil)
		var got nativeui.FileResult
		var answered atomic.Int32
		w.StreamFile("pick-id", nativeui.FileRequest{PickBookmark: &files.PickBookmark{Title: "Pin", MaxBytes: 64}}, func(res nativeui.FileResult) {
			got = res
			answered.Add(1)
		})
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("bookmark create worker did not start")
		}
		stopDone := make(chan error, 1)
		go func() { stopDone <- w.stopServices() }()
		deadline := time.Now().Add(2 * time.Second)
		for !w.isClosed() && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		close(release)
		select {
		case err := <-stopDone:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("stopServices did not complete")
		}
		mu.Lock()
		gotForgot := append([]string(nil), forgot...)
		mu.Unlock()
		mustErrIf(t, len(gotForgot) != 1 || gotForgot[0] != createdID, "forgot = %v, want [%s]", gotForgot, createdID)
		if answered.Load() != 1 || got.Status != nativeui.EffectCancelled || got.Bookmark != nil {
			t.Fatalf("answered=%d got=%+v, want single cancelled result without bookmark", answered.Load(), got)
		}
	})
	t.Run("normal delivery does not roll back", func(t *testing.T) {
		const createdID = "bm-cccccccccccccccccccccccccccccccc"
		var forgotCalls atomic.Int32
		dialogs := fileDialogs{
			choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
				return filepath.Join(t.TempDir(), "doc.txt"), nativeui.EffectCompleted
			},
			bookmarks: &bookmarkHandlers{
				canAdd: func(string) bool { return true },
				create: func(context.Context, string, string, files.PickBookmark) nativeui.FileResult {
					return nativeui.FileResult{
						Status:      nativeui.EffectCompleted,
						GrantStatus: files.BookmarkActive,
						Bookmark:    &files.Bookmark{ID: createdID, Name: "doc.txt", MediaType: "text/plain", Size: 4},
					}
				},
				forget: func(_ context.Context, _ string, _ files.ForgetBookmark) nativeui.FileResult {
					forgotCalls.Add(1)
					return nativeui.FileResult{Status: nativeui.EffectCompleted, GrantStatus: files.BookmarkRevoked}
				},
			},
		}
		w := newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), nil, nil, dialogs, nil)
		var got nativeui.FileResult
		w.StreamFile("pick-id", nativeui.FileRequest{PickBookmark: &files.PickBookmark{Title: "Pin", MaxBytes: 64}}, func(res nativeui.FileResult) { got = res })
		w.fileWorkers.Wait()
		w.drain()
		mustErr(t, w.stopServices())
		mustErrIf(t, got.Status != nativeui.EffectCompleted || got.Bookmark == nil || got.Bookmark.ID != createdID, "normal delivery got = %+v", got)
		if forgotCalls.Load() != 0 {
			t.Fatalf("normal delivery unexpectedly rolled back %d times", forgotCalls.Load())
		}
	})
}

func TestScreenFolderImport(t *testing.T) {
	scratch := t.TempDir()
	goodDir := t.TempDir()
	emptyDir := t.TempDir()
	for rel, body := range map[string]string{
		"zeta.txt":    "last",
		"alpha.txt":   "first",
		"sub/mid.txt": "middle",
		"ignored.bin": "should-not-import",
	} {
		full := filepath.Join(goodDir, filepath.FromSlash(rel))
		mustErr(t, os.MkdirAll(filepath.Dir(full), 0o700))
		mustErr(t, os.WriteFile(full, []byte(body), 0o600))
	}
	var snapshots []*files.Handle
	var calls int
	var draft string
	var advertised bool
	defer func() {
		for _, h := range snapshots {
			h.Close()
		}
	}()
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			if contract, ok := nativeui.RendererContract(ctx); ok {
				advertised = contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileFolderImportOperation) == nativeui.SupportAvailable
			}
			return nativeui.Screen{
				Title: "Folder Import",
				Form: &nativeui.Form{Fields: []nativeui.Field{
					{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"},
				}},
				Actions: []nativeui.Action{{ID: "folder", Label: "Import folder", Icon: nativeui.IconFile}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"folder": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:         "folder",
					FolderPick: &files.FolderPick{Title: "Choose folder", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 64, Recursive: true},
				}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"folder": func(_ context.Context, request nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				calls++
				draft = request.Values["body"]
				snapshots = slices.Clone(result.Handles)
				return nativeui.Result{Announcement: "Imported folder"}, nil
			},
		},
	})
	mustErr(t, err)
	var outcomes []nativeui.EffectStatus
	var runtime *nativeui.Runtime
	binding := nativeframe.App{
		Name: "Files", ID: "dev.example.files", Root: app.Root,
		Start: func(string) error {
			var err error
			runtime, err = nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
			return err
		},
		Stop: func() error { return nil },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &cmd))
			if cmd.Kind == "file-result" {
				outcomes = append(outcomes, cmd.FileResult.Status)
				mustErrLogIf(t, strings.Contains(payload, goodDir) || strings.Contains(payload, "alpha.txt"), "folder path or filename crossed JSON wire: %s", payload)
			}
			return runtime.CommandJSON(context.Background(), payload)
		},
	}
	inline := func(work func() func()) { work()() }
	noTimer := func(time.Duration, func()) func() bool { return func() bool { return true } }
	h := &screensHarness{t: t}
	step := 0
	h.w = newScreens(binding, scratch, inline, noTimer, func(request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		mustErrIf(t, request.FolderPick == nil, "expected FolderPick request")
		step++
		switch step {
		case 1:
			return "", nativeui.EffectCancelled
		case 2:
			return emptyDir, nativeui.EffectCompleted
		default:
			return goodDir, nativeui.EffectCompleted
		}
	}, nil)
	h.refresh()
	mustErrIf(t, !advertised, "GPU screen with chooser did not advertise folder-import")
	h.typeInto("pane0-field-body", "unsaved draft")
	for range 3 {
		h.press("pane0-do-folder")
		state, _ := h.w.controller.State(0)
		mustErrIf(t, !state.Dirty || state.Values["body"] != "unsaved draft", "folder import disturbed draft: %+v", state)
	}
	wantOutcomes := []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectFailed, nativeui.EffectCompleted}
	mustErrIf(t, !slices.Equal(outcomes, wantOutcomes) || calls != 1 || draft != "unsaved draft", "outcomes=%v, calls=%d, draft=%q", outcomes, calls, draft)
	wantNames := []string{"alpha.txt", "sub/mid.txt", "zeta.txt"}
	wantBodies := []string{"first", "middle", "last"}
	mustErrIf(t, len(snapshots) != len(wantNames), "imported %d files, want %d", len(snapshots), len(wantNames))
	for i, h := range snapshots {
		if h.Info().Name != wantNames[i] {
			t.Fatalf("file %d = %q, want %q", i, h.Info().Name, wantNames[i])
		}
		r, err := h.Open()
		mustErr(t, err)
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil || string(data) != wantBodies[i] {
			t.Fatalf("file %d content = %q, want %q (%v)", i, data, wantBodies[i], err)
		}
		h.Close()
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Fatalf("scratch files survived Close: %v, %v", entries, err)
	}
	advertised = false
	h.w = newScreens(binding, scratch, inline, noTimer, nil, nil)
	h.refresh()
	mustErrIf(t, advertised, "GPU screen without a chooser advertised folder-import")
}

func TestStreamFolderCancelAndOwnerRelease(t *testing.T) {
	folder, scratch := t.TempDir(), t.TempDir()
	mustErr(t, os.WriteFile(filepath.Join(folder, "a.txt"), []byte("hello"), 0o600))
	pick := &files.FolderPick{Title: "Import", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}
	t.Run("progress dialog cancel stops import", func(t *testing.T) {
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		var w *screens
		run := func(work func() func()) {
			mustErrIf(t, w.presenting == nil, "expected Importing folder progress dialog")
			w.presenting.answer("cancel", nil)
			work()()
		}
		w = newScreens(nativeframe.App{}, scratch, run, nil, func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			return folder, nativeui.EffectCompleted
		}, nil)
		var got []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{FolderPick: pick}, func(res nativeui.FileResult) { got = append(got, res.Status) })
		w.fileWorkers.Wait()
		if !slices.Equal(got, []nativeui.EffectStatus{nativeui.EffectCancelled}) || transfer.BorrowMultiImport() != nil || w.presenting != nil {
			t.Fatalf("cancel result = %v, presenting = %v", got, w.presenting != nil)
		}
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("scratch files survived cancel: %v, %v", entries, err)
		}
	})
	t.Run("owner release during chooser cancels without running worker", func(t *testing.T) {
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		workerRan := false
		run := func(work func() func()) {
			workerRan = true
			work()()
		}
		w := newScreens(nativeframe.App{}, scratch, run, nil, func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			filebridge.Release(id)
			return folder, nativeui.EffectCompleted
		}, nil)
		var got []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{FolderPick: pick}, func(res nativeui.FileResult) { got = append(got, res.Status) })
		w.fileWorkers.Wait()
		mustErrIf(t, !slices.Equal(got, []nativeui.EffectStatus{nativeui.EffectCancelled}) || workerRan || transfer.BorrowMultiImport() != nil,
			"owner release during chooser: got=%v, workerRan=%t", got, workerRan)
	})
	t.Run("late cancel after copy before answer reports cancelled", func(t *testing.T) {
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		run := func(work func() func()) {
			done := work()
			filebridge.Cancel(id)
			done()
		}
		w := newScreens(nativeframe.App{}, scratch, run, nil, func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			return folder, nativeui.EffectCompleted
		}, nil)
		var got []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{FolderPick: pick}, func(res nativeui.FileResult) { got = append(got, res.Status) })
		w.fileWorkers.Wait()
		mustErrIf(t, !slices.Equal(got, []nativeui.EffectStatus{nativeui.EffectCancelled}) || transfer.BorrowMultiImport() != nil || filebridge.Check(id) == nil,
			"late cancel result = %v", got)
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("scratch files survived late cancel: %v, %v", entries, err)
		}
	})
}

func TestStreamExportPreservesDestinationUntilComplete(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "selected.bin")
	existing := []byte("existing file")
	mustErr(t, os.WriteFile(path, existing, 0600))
	large := bytes.Repeat([]byte{0x12, 0x89, 0xef}, files.MaxBytes/2)
	for _, succeeds := range []bool{false, true} {
		id := t.Name()
		filebridge.ClaimExport(id, func(context.Context) (io.ReadCloser, error) {
			var source io.Reader = bytes.NewReader(large)
			if !succeeds {
				source = io.MultiReader(source, failedSource{})
			}
			return io.NopCloser(source), nil
		})
		status := hostfiles.TransferStream(id, path, dir, nil, nil)
		filebridge.Release(id)
		want, wantStatus := existing, nativeui.EffectFailed
		if succeeds {
			want, wantStatus = large, nativeui.EffectCompleted
		}
		if got, err := os.ReadFile(path); status != wantStatus || err != nil || !bytes.Equal(got, want) {
			t.Fatalf("export succeeded=%t returned %s, file length %d: %v", succeeds, status, len(got), err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
			t.Fatalf("partial export survived: %v, %v", entries, err)
		}
	}
}

type failedSource struct{}

func (failedSource) Read([]byte) (int, error) { return 0, errors.New("source disconnected") }

func TestStreamImportRejectsUnsuitableInput(t *testing.T) {
	dir := t.TempDir()
	large := filepath.Join(dir, "large.bin")
	mustErr(t, os.WriteFile(large, []byte("12345"), 0o600))
	for path, limit := range map[string]int64{large: 4, t.TempDir(): 1 << 30} {
		id := t.Name()
		checked := 0
		filebridge.ClaimImport(id, limit, func(string, string) error { checked++; return nil })
		status := hostfiles.TransferStream(id, path, dir, &files.StreamPick{Title: "Import", MaxBytes: limit}, nil)
		filebridge.Release(id)
		if status != nativeui.EffectFailed || checked != 0 {
			t.Fatalf("%s: status %s, metadata checked %d times", filepath.Base(path), status, checked)
		}
	}
}

func TestStreamImportRejectsFileThatChangesSize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.bin")
	for _, change := range []string{"grow", "shrink"} {
		mustErr(t, os.WriteFile(path, []byte("12345678"), 0o600))
		id := t.Name()
		task := filebridge.ClaimImport(id, 1<<20, func(string, string) error {
			if change == "shrink" {
				return os.Truncate(path, 3)
			}
			file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			defer file.Close()
			_, err = file.Write([]byte("more"))
			return err
		})
		status := hostfiles.TransferStream(id, path, dir, &files.StreamPick{Title: "Import", MaxBytes: 1 << 20}, nil)
		handle := task.TakeImport()
		filebridge.Release(id)
		if status != nativeui.EffectFailed || handle != nil {
			handle.Close()
			t.Fatalf("%s: status %s, published %t", change, status, handle != nil)
		}
	}
}

var _ nativeframe.StreamFileSurface = (*screens)(nil)

type cancelOnClose struct {
	io.Reader
	id string
}

func (source cancelOnClose) Close() error {
	filebridge.Cancel(source.id)
	return nil
}

func TestStreamExportCancelledAtEOFKeepsDestination(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "selected.bin")
	mustErr(t, os.WriteFile(path, []byte("existing file"), 0o600))
	id := t.Name()
	filebridge.ClaimExport(id, func(context.Context) (io.ReadCloser, error) {
		return cancelOnClose{Reader: bytes.NewReader([]byte("replacement")), id: id}, nil
	})
	status := hostfiles.TransferStream(id, path, dir, nil, nil)
	filebridge.Release(id)
	if got, err := os.ReadFile(path); status != nativeui.EffectCancelled || err != nil || string(got) != "existing file" {
		t.Fatalf("cancelled export returned %s and left %q: %v", status, got, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("partial export survived: %v, %v", entries, err)
	}
}

func TestStreamFileReportsLateCancel(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.bin")
	mustErr(t, os.WriteFile(path, []byte("data"), 0o600))
	for _, cancelled := range []bool{false, true} {
		id := t.Name()
		task := filebridge.ClaimImport(id, 16, func(string, string) error { return nil })
		run := func(work func() func()) {
			done := work()
			if cancelled {
				filebridge.Cancel(id)
			}
			done()
		}
		w := newScreens(nativeframe.App{}, dir, run, nil, func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			return path, nativeui.EffectCompleted
		}, nil)
		var got []nativeui.EffectStatus
		w.StreamFile(id, nativeui.FileRequest{StreamPick: &files.StreamPick{Title: "Import", MaxBytes: 16}}, func(result nativeui.FileResult) { got = append(got, result.Status) })
		w.fileWorkers.Wait()
		if handle := task.TakeImport(); handle != nil {
			handle.Close()
		}
		filebridge.Release(id)
		want := nativeui.EffectCompleted
		if cancelled {
			want = nativeui.EffectCancelled
		}
		if len(got) != 1 || got[0] != want || w.presenting != nil {
			t.Fatalf("cancelled=%t: answered %v, progress shown %t", cancelled, got, w.presenting != nil)
		}
	}
}

func TestStreamFileProgressCancelStopsTransfer(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.bin")
	mustErr(t, os.WriteFile(path, []byte("data"), 0o600))
	id := t.Name()
	task := filebridge.ClaimImport(id, 16, func(string, string) error { return nil })
	defer filebridge.Release(id)
	var w *screens
	run := func(work func() func()) {
		mustErrIf(t, w.presenting == nil, "no progress dialog was shown")
		w.presenting.answer("cancel", nil)
		work()()
	}
	w = newScreens(nativeframe.App{}, dir, run, nil, func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
		return path, nativeui.EffectCompleted
	}, nil)
	var got []nativeui.EffectStatus
	w.StreamFile(id, nativeui.FileRequest{StreamPick: &files.StreamPick{Title: "Import", MaxBytes: 16}}, func(result nativeui.FileResult) { got = append(got, result.Status) })
	w.fileWorkers.Wait()
	if handle := task.TakeImport(); handle != nil {
		handle.Close()
		t.Fatal("a cancelled import was published")
	}
	mustErrIf(t, len(got) != 1 || got[0] != nativeui.EffectCancelled, "Cancel in the progress dialog answered %v", got)
}

func TestStreamFileDismissedChooserCopiesNothing(t *testing.T) {
	for i, request := range []nativeui.FileRequest{
		{StreamPick: &files.StreamPick{Title: "Import", MaxBytes: 16}},
		{StreamExport: &files.StreamExport{Name: "out.txt", MediaType: "text/plain"}},
	} {
		dir := t.TempDir()
		id := fmt.Sprintf("%s-%d", t.Name(), i)
		opened := false
		if request.StreamPick != nil {
			filebridge.ClaimImport(id, 16, func(string, string) error { opened = true; return nil })
		} else {
			filebridge.ClaimExport(id, func(context.Context) (io.ReadCloser, error) {
				opened = true
				return io.NopCloser(bytes.NewReader([]byte("data"))), nil
			})
		}
		ran := false
		run := func(work func() func()) { ran = true; work()() }
		w := newScreens(nativeframe.App{}, dir, run, nil, func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			return "", nativeui.EffectCancelled
		}, nil)
		var got []nativeui.EffectStatus
		w.StreamFile(id, request, func(result nativeui.FileResult) { got = append(got, result.Status) })
		w.fileWorkers.Wait()
		filebridge.Release(id)
		if len(got) != 1 || got[0] != nativeui.EffectCancelled || ran || opened || w.presenting != nil {
			t.Fatalf("dismissed chooser answered %v, worker ran %t, source opened %t, progress shown %t", got, ran, opened, w.presenting != nil)
		}
	}
}

func TestScreenFileActions(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input.TXT")
	big := filepath.Join(dir, "big.txt")
	output := filepath.Join(dir, "output.txt")
	for path, data := range map[string]string{input: "file", big: "too large", output: "old bytes"} {
		mustErr(t, os.WriteFile(path, []byte(data), 0o600))
	}
	var imported []string
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Files", Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"},
			}}, Actions: []nativeui.Action{
				{ID: "import", Label: "Import", Icon: nativeui.IconFile},
				{ID: "export", Label: "Export", Primary: true},
			}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "import", Commit: true,
					Pick: &files.Pick{Title: "Import text", Extensions: []string{".txt"}, MaxBytes: 4}}}, nil
			},
			"export": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "export",
					Export: &files.Document{Name: "output.txt", MediaType: "text/plain", Data: []byte(request.Values["body"])}}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"import": func(_ context.Context, request nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				imported = append(imported, request.Values["body"]+" "+result.File.Name+" "+string(result.File.Data))
				return nativeui.Result{Announcement: "Imported"}, nil
			},
		},
	})
	mustErr(t, err)
	var results []nativeui.Command
	var runtime *nativeui.Runtime
	binding := nativeframe.App{Name: "Files", ID: "dev.example.files", Root: app.Root,
		Start: func(string) error {
			var err error
			runtime, err = nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
			return err
		},
		Stop: func() error { return nil },
		Command: func(payload string) (string, error) {
			reply, err := runtime.CommandJSON(context.Background(), payload)
			var cmd nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &cmd))
			if cmd.Kind == "file-result" {
				results = append(results, cmd)
				if len(results) == 3 {
					return "", errors.New("lost reply after continuation")
				}
			}
			return reply, err
		},
	}
	inline := func(work func() func()) { work()() }
	noTimer := func(time.Duration, func()) func() bool { return func() bool { return true } }
	h := &screensHarness{t: t}
	var selected string
	h.w = newScreens(binding, dir, inline, noTimer, func(request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		if selected == "" {
			return "", nativeui.EffectCancelled
		}
		if request.Pick != nil && selected == input {
			h.w.controller.Edit(0, "body", "latest draft")
		}
		return selected, nativeui.EffectCompleted
	}, nil)
	h.refresh()
	initial, _ := h.w.controller.State(0)
	h.typeInto("pane0-field-body", "draft")
	h.press("pane0-do-import")
	if status := h.w.controller.Frame(true).Status; status != "File task cancelled" {
		t.Fatalf("status after cancelling: %q", status)
	}
	selected = big
	h.press("pane0-do-import")
	if status := h.w.controller.Frame(true).Status; status != "File access failed" {
		t.Fatalf("status after oversized selection: %q", status)
	}
	selected = input
	h.press("pane0-do-import")
	if !slices.Equal(imported, []string{"latest draft input.TXT file"}) || h.w.controller.Frame(true).Status != "Imported" {
		t.Fatalf("import received %v, status %q", imported, h.w.controller.Frame(true).Status)
	}
	selected = output
	h.press("pane0-do-export")
	data, err := os.ReadFile(output)
	if err != nil || string(data) != "latest draft" || h.w.controller.Frame(true).Status != "File saved" {
		t.Fatalf("export wrote %q (%v), status %q", data, err, h.w.controller.Frame(true).Status)
	}
	state, _ := h.w.controller.State(0)
	mustErrIf(t, state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != "latest draft", "editor after file operations: %+v", state)
	want := []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectFailed, nativeui.EffectCompleted, nativeui.EffectCompleted}
	mustErrIf(t, len(results) != len(want), "sent %d outcomes, want %d", len(results), len(want))
	fileIDs := map[string]bool{}
	for i, cmd := range results {
		mustErrIf(t, cmd.FileID == "" || fileIDs[cmd.FileID] || cmd.FileResult.Status != want[i] || (cmd.FileResult.File != nil) != (i == 2),
			"outcome %d: %+v, result %+v", i, cmd, cmd.FileResult)
		fileIDs[cmd.FileID] = true
	}
	h.w = newScreens(binding, dir, inline, noTimer, nil, nil)
	h.refresh()
	h.press("pane0-do-import")
	mustErrIf(t, h.w.controller.Frame(true).Panes[0].Form.Status != "File access is unavailable in this renderer." || len(results) != len(want),
		"GPU window without a chooser accepted a file request")
}

func TestAsyncFileDialogShutdownSettlesCancellation(t *testing.T) {
	t.Run("cancels in-flight chooser and drops post-shutdown work", func(t *testing.T) {
		entered := make(chan struct{})
		release := make(chan struct{})
		dialogs := fileDialogs{
			async: true,
			choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
				close(entered)
				<-release
				return "", nativeui.EffectCancelled
			},
			close: func() { close(release) },
		}
		w := newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), nil, nil, dialogs, nil)
		var result nativeui.FileResult
		var replies int
		var timerFired bool
		var latePostRan bool
		done := make(chan error, 1)
		go func() {
			done <- w.runWindow(context.Background(), func(context.Context, func() View, <-chan struct{}) error {
				w.After(20*time.Millisecond, func() { timerFired = true })
				w.File(nativeui.FileRequest{Pick: &files.Pick{Title: "Open", MaxBytes: 16}}, func(reply nativeui.FileResult) {
					result = reply
					replies++
				})
				<-entered
				return nil
			})
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("window shutdown hung waiting for async file dialog")
		}
		mustErrIf(t, result.Status != nativeui.EffectCancelled, "async file status = %q, want %q", result.Status, nativeui.EffectCancelled)
		w.post(func() { latePostRan = true })
		time.Sleep(40 * time.Millisecond)
		w.drain()
		mustErrIf(t, replies != 1, "async chooser settled %d times, want once", replies)
		mustErrIf(t, timerFired, "cancelled window timer fired after shutdown")
		mustErrIf(t, latePostRan, "post-shutdown callback ran after stopServices")
	})
	t.Run("completed chooser during shutdown downgrades to cancelled without starting transfer", func(t *testing.T) {
		entered := make(chan struct{})
		release := make(chan struct{})
		dialogs := fileDialogs{
			async: true,
			choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
				close(entered)
				<-release
				return filepath.Join(t.TempDir(), "late.txt"), nativeui.EffectCompleted
			},
			close: func() { close(release) },
		}
		startedTransfer := false
		run := func(work func() func()) {
			startedTransfer = true
			work()()
		}
		w := newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), run, nil, dialogs, nil)
		var result nativeui.FileResult
		err := w.runWindow(context.Background(), func(context.Context, func() View, <-chan struct{}) error {
			w.File(nativeui.FileRequest{Pick: &files.Pick{Title: "Open", MaxBytes: 16}}, func(reply nativeui.FileResult) { result = reply })
			<-entered
			return nil
		})
		mustErr(t, err)
		mustErrIf(t, result.Status != nativeui.EffectCancelled || startedTransfer, "late completion during shutdown: status=%q startedTransfer=%v", result.Status, startedTransfer)
	})
}

func TestDropRejectsInterveningDialogsAndEmptyInput(t *testing.T) {
	var admissions int
	var results []nativeui.EffectStatus
	app, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Files", Text: "Choose a file", FileDropAction: "import",
			Actions: []nativeui.Action{{ID: "import", Label: "Open"}}}, nil
	}, Actions: map[string]nativeui.Handle{"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
		admissions++
		return nativeui.Result{Files: &nativeui.FileRequest{ID: "import", StreamPick: &files.StreamPick{Title: "Open", MaxBytes: 16}}}, nil
	}}, Files: map[string]nativeui.FileRespond{"import": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
		return nativeui.Result{}, nil
	}}})
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	binding := nativeframe.App{Name: "Files", ID: "dev.example.drop", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(wire string) (string, error) {
			var command nativeui.Command
			if err := json.Unmarshal([]byte(wire), &command); err != nil {
				return "", err
			}
			if command.FileResult != nil {
				results = append(results, command.FileResult.Status)
			}
			return rt.CommandJSON(context.Background(), wire)
		}}
	inline := func(work func() func()) { work()() }
	dir := t.TempDir()
	w := newScreens(binding, dir, inline, nil, nil, nil)
	renderer := screensRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	renderer.FileDrop = true
	w.controller = nativeframe.NewController(renderer, binding, w, inline)
	w.controller.Start(dir)
	drop := w.dropFile(w.controller.Frame(true).Panes[0])
	mustErrIf(t, drop == nil, "no drop action")
	workers := 0
	w.run = func(work func() func()) {
		workers++
		inline(work)
	}
	for _, guard := range []string{"presenting", "asking", "alert"} {
		t.Run(guard, func(t *testing.T) {
			switch guard {
			case "presenting":
				w.presenting = &screensPresent{}
			case "asking":
				w.asking = &screensAsk{}
			case "alert":
				w.alerts = []string{"An alert"}
			}
			defer func() { w.presenting, w.asking, w.alerts = nil, nil, nil }()
			drop("")
			mustErrIf(t, admissions != 0 || len(results) != 0, "a drop ran under a dialog")
		})
	}
	drop("")
	mustErrIf(t, admissions != 1 || workers != 0 || !slices.Equal(results, []nativeui.EffectStatus{nativeui.EffectFailed}),
		"empty drop: admissions %d, workers %d, results %v", admissions, workers, results)
}

func TestSceneKeepsOnlyTheTopDialogDropArea(t *testing.T) {
	rootDrop, lowerDrop, topDrop := 0, 0, 0
	root := Heading("Files")
	root.dropFile = func(string) { rootDrop++ }
	lower := DialogLayer("lower", Dialog{Title: "Lower"}, root)
	lower.dropFile = func(string) { lowerDrop++ }
	top := DialogLayer("top", Dialog{Title: "Top"}, lower)
	top.dropFile = func(string) { topDrop++ }
	var s scene
	mustErr(t, s.set(top))
	s.layout(image.Pt(800, 600))
	mustErrIf(t, len(s.fileDrops) != 1, "laid out %d drop areas, want only the top dialog", len(s.fileDrops))
	s.fileDrops[0].drop("")
	mustErrIf(t, rootDrop != 0 || lowerDrop != 0 || topDrop != 1, "drop reached root=%d, lower=%d, top=%d", rootDrop, lowerDrop, topDrop)
}

func TestNonWindowsGPUOmitsStreamFileSharing(t *testing.T) {
	services := platformServices(nil)
	mustErrIf(t, runtime.GOOS != "windows" && services.ShareStreamFiles != nil, "non-Windows GPU (%s) unexpectedly installed ShareStreamFiles", runtime.GOOS)
	mustErrIf(t, runtime.GOOS == "windows" && services.ShareFiles != nil && services.ShareStreamFiles == nil, "Windows GPU omitted ShareStreamFiles while ShareFiles is available")
}

type fakeDropDirEntry struct {
	name    string
	dir     bool
	absPath string
}

func (e fakeDropDirEntry) Name() string { return e.name }
func (e fakeDropDirEntry) IsDir() bool  { return e.dir }
func (e fakeDropDirEntry) Type() fs.FileMode {
	if e.dir {
		return fs.ModeDir
	}
	return 0
}
func (e fakeDropDirEntry) Info() (fs.FileInfo, error) { return nil, errors.New("unsupported") }
func (e fakeDropDirEntry) AbsPath() string            { return e.absPath }

type plainDropDirEntry struct{ name string }

func (e plainDropDirEntry) Name() string               { return e.name }
func (e plainDropDirEntry) IsDir() bool                { return false }
func (e plainDropDirEntry) Type() fs.FileMode          { return 0 }
func (e plainDropDirEntry) Info() (fs.FileInfo, error) { return nil, errors.New("unsupported") }

type fakeDropFS struct {
	entries []fs.DirEntry
	err     error
}

func (f fakeDropFS) Open(string) (fs.File, error)          { return nil, fs.ErrNotExist }
func (f fakeDropFS) ReadDir(string) ([]fs.DirEntry, error) { return f.entries, f.err }

func TestEbitenFileDropDispatch(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "note.txt")
	cases := []struct {
		name    string
		dropped fs.FS
		want    string
	}{
		{"nil fs", nil, ""},
		{"single abs file", fakeDropFS{entries: []fs.DirEntry{fakeDropDirEntry{name: "note.txt", absPath: abs}}}, abs},
		{"multiple files", fakeDropFS{entries: []fs.DirEntry{
			fakeDropDirEntry{name: "a.txt", absPath: abs},
			fakeDropDirEntry{name: "b.txt", absPath: abs + ".2"},
		}}, ""},
		{"directory", fakeDropFS{entries: []fs.DirEntry{fakeDropDirEntry{name: "dir", dir: true, absPath: filepath.Dir(abs)}}}, ""},
		{"relative path", fakeDropFS{entries: []fs.DirEntry{fakeDropDirEntry{name: "note.txt", absPath: "relative/note.txt"}}}, ""},
		{"missing AbsPather", fakeDropFS{entries: []fs.DirEntry{plainDropDirEntry{name: "note.txt"}}}, ""},
		{"read error", fakeDropFS{err: errors.New("boom")}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := singleDroppedFilePath(tc.dropped); got != tc.want {
				t.Fatalf("singleDroppedFilePath = %q, want %q", got, tc.want)
			}
		})
	}

	var left, right []string
	areas := []fileDropArea{
		{box: image.Rect(0, 0, 200, 300), drop: func(p string) { left = append(left, p) }},
		{box: image.Rect(200, 0, 400, 300), drop: func(p string) { right = append(right, p) }},
	}
	single := fakeDropFS{entries: []fs.DirEntry{fakeDropDirEntry{name: "note.txt", absPath: abs}}}
	multi := fakeDropFS{entries: []fs.DirEntry{
		fakeDropDirEntry{name: "a.txt", absPath: abs},
		fakeDropDirEntry{name: "b.txt", absPath: abs + ".2"},
	}}
	mustErrIf(t, dispatchDroppedFiles(areas, image.Pt(10, 10), single, true), "blocked popup dispatched drop")
	mustErrIf(t, dispatchDroppedFiles(areas, image.Pt(450, 10), single, false), "out-of-bounds point dispatched drop")
	mustErrIf(t, !dispatchDroppedFiles(areas, image.Pt(250, 50), single, false), "in-bounds drop did not dispatch")
	mustErrIf(t, !dispatchDroppedFiles(areas, image.Pt(20, 50), multi, false), "multi-file drop inside target did not dispatch empty failure path")
	mustErrIf(t, !slices.Equal(right, []string{abs}) || !slices.Equal(left, []string{""}), "left=%v right=%v", left, right)
}

func TestMacFilePanelSpecAndChooser(t *testing.T) {
	specCases := []struct {
		name       string
		req        nativeui.FileRequest
		wantMode   macFilePanelMode
		wantStatus nativeui.EffectStatus
		wantExts   []string
	}{
		{"pick", nativeui.FileRequest{Pick: &files.Pick{Title: "Open", Extensions: []string{".TXT", ".md", ".txt"}, MaxBytes: 1024}}, macFileOpenSingle, nativeui.EffectCompleted, []string{"txt", "md"}},
		{"stream pick", nativeui.FileRequest{StreamPick: &files.StreamPick{Title: "Import", Extensions: []string{".pdf"}, MaxBytes: 2048}}, macFileOpenSingle, nativeui.EffectCompleted, []string{"pdf"}},
		{"multi pick", nativeui.FileRequest{MultiPick: &files.MultiPick{Title: "Import many", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 1024, MaxTotalBytes: 4096}}, macFileOpenMultiple, nativeui.EffectCompleted, []string{"txt"}},
		{"folder pick", nativeui.FileRequest{FolderPick: &files.FolderPick{Title: "Import folder", MaxFiles: 4, MaxBytes: 1024, MaxTotalBytes: 4096}}, macFileOpenFolder, nativeui.EffectCompleted, nil},
		{"export", nativeui.FileRequest{Export: &files.Document{Name: "report.PDF", MediaType: "application/pdf", Data: []byte("%PDF-")}}, macFileSave, nativeui.EffectCompleted, []string{"pdf"}},
		{"stream export", nativeui.FileRequest{StreamExport: &files.StreamExport{Name: "notes.txt"}}, macFileSave, nativeui.EffectCompleted, []string{"txt"}},
		{"invalid pick", nativeui.FileRequest{Pick: &files.Pick{Title: "", MaxBytes: 1024}}, 0, nativeui.EffectFailed, nil},
		{"unsupported bookmark", nativeui.FileRequest{ListBookmarks: &files.ListBookmarks{}}, 0, nativeui.EffectUnsupported, nil},
	}
	for _, tc := range specCases {
		t.Run(tc.name, func(t *testing.T) {
			spec, status := buildMacFilePanelSpec(tc.req)
			mustErrIf(t, status != tc.wantStatus || spec.mode != tc.wantMode || !slices.Equal(spec.extensions, tc.wantExts),
				"got (%+v, %s), want mode=%d status=%s exts=%v", spec, status, tc.wantMode, tc.wantStatus, tc.wantExts)
		})
	}

	tmp := t.TempDir()
	sample := filepath.Join(tmp, "sample.txt")
	mustErr(t, os.WriteFile(sample, []byte("hello mac"), 0o600))
	folder := filepath.Join(tmp, "folder")
	mustErr(t, os.Mkdir(folder, 0o700))
	mustErr(t, os.WriteFile(filepath.Join(folder, "a.txt"), []byte("folder item"), 0o600))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var lastSpec macFilePanelSpec
	var nextPaths []string
	nextStatus := nativeui.EffectCompleted
	chooser := newMacFileChooser(ctx, func(spec macFilePanelSpec) ([]string, nativeui.EffectStatus) {
		lastSpec = spec
		return nextPaths, nextStatus
	})
	dialogs := chooser.dialogs()
	mustErrIf(t, dialogs.choose == nil || dialogs.chooseStream == nil || dialogs.chooseMultiple == nil || dialogs.transferFolder == nil || dialogs.close == nil,
		"macFileChooser dialogs missing required handlers")

	nextPaths = []string{sample}
	gotPath, status := dialogs.choose(nativeui.FileRequest{Pick: &files.Pick{Title: "Open", Extensions: []string{".txt"}, MaxBytes: 1024}})
	mustErrIf(t, status != nativeui.EffectCompleted || gotPath != sample || lastSpec.mode != macFileOpenSingle, "pick=(%q, %s)", gotPath, status)

	nextPaths = []string{"relative.txt"}
	_, status = dialogs.choose(nativeui.FileRequest{Pick: &files.Pick{Title: "Open", MaxBytes: 1024}})
	mustErrIf(t, status != nativeui.EffectFailed, "relative path status=%s", status)

	multiPick := files.MultiPick{Title: "Many", MaxFiles: 2, MaxBytes: 1024, MaxTotalBytes: 2048}
	multiReq := nativeui.FileRequest{MultiPick: &multiPick}
	ticket1, ticket2 := "mac-multi-1", "mac-multi-2"
	filebridge.ClaimMultiImport(ticket1, multiPick.MaxFiles, multiPick.MaxBytes, multiPick.MaxTotalBytes, multiPick.Accept)
	defer filebridge.Release(ticket1)
	filebridge.ClaimMultiImport(ticket2, multiPick.MaxFiles, multiPick.MaxBytes, multiPick.MaxTotalBytes, multiPick.Accept)
	defer filebridge.Release(ticket2)
	nextPaths = []string{sample}
	paths, status := dialogs.chooseMultiple(ticket1, multiReq)
	mustErrIf(t, status != nativeui.EffectCompleted || !slices.Equal(paths, []string{sample}), "multi1=(%v, %s)", paths, status)
	nextPaths = []string{sample, sample, sample}
	_, status = dialogs.chooseMultiple(ticket2, multiReq)
	mustErrIf(t, status != nativeui.EffectFailed, "overflow multi status=%s", status)
	mustErrIf(t, filebridge.Check(ticket1) == nil, "superseded multi ticket was not released")

	folderPick := files.FolderPick{Title: "Folder", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 1024, MaxTotalBytes: 4096}
	folderTicket := "mac-folder-1"
	filebridge.ClaimMultiImport(folderTicket, folderPick.MaxFiles, folderPick.MaxBytes, folderPick.MaxTotalBytes, folderPick.Accept)
	defer filebridge.Release(folderTicket)
	folderStatus := dialogs.transferFolder(folderTicket, folder, tmp, folderPick)
	mustErrIf(t, folderStatus != nativeui.EffectCompleted, "folder transfer status=%s", folderStatus)

	dialogs.close()
	mustErrIf(t, filebridge.Check(ticket2) == nil, "close did not release active multi ticket")
	_, status = dialogs.choose(nativeui.FileRequest{Pick: &files.Pick{Title: "Open", MaxBytes: 1024}})
	mustErrIf(t, status != nativeui.EffectCancelled, "closed chooser status=%s", status)
}
